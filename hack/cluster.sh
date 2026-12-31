#!/bin/sh
set -o errexit

usage() {
  cat <<'EOF'
Usage: hack/cluster.sh [ipv4|ipv6|dual]

Creates a kind cluster with an optional networking mode.
EOF
}

IP_FAMILY="${1:-ipv4}"
case "${IP_FAMILY}" in
  ipv4|ipv6|dual)
    ;;
  -h|--help)
    usage
    exit 0
    ;;
  *)
    usage
    exit 1
    ;;
esac

NETWORKING_CONFIG=""
if [ "${IP_FAMILY}" != "ipv4" ]; then
  NETWORKING_CONFIG="networking:
  ipFamily: ${IP_FAMILY}"
  if [ "$(uname -s)" = "Darwin" ]; then
    NETWORKING_CONFIG="${NETWORKING_CONFIG}
  apiServerAddress: 127.0.0.1"
  fi
fi

# Kind otherwise creates a dual-stack Docker network even for IPv6 clusters.
# Keep IPv4 loopback available, but give the nodes only IPv6 connectivity.
if [ "${IP_FAMILY}" = "ipv6" ]; then
  if docker network inspect kind >/dev/null 2>&1; then
    if [ "$(docker network inspect -f '{{.EnableIPv4}} {{.EnableIPv6}}' kind)" != 'false true' ]; then
      echo 'The existing kind network is not IPv6-only. Remove unused clusters and the kind network before retrying.' >&2
      exit 1
    fi
  else
    docker network create --ipv6 --ipv4=false kind
  fi
fi

# 1. Create registry container unless it already exists and wait until it serves requests
reg_name='kind-registry'
reg_port='5001'
start_registry() {
  if docker inspect "${reg_name}" >/dev/null 2>&1; then
    docker start "${reg_name}" >/dev/null
  else
    docker run \
      -d --restart=always -p "127.0.0.1:${reg_port}:5000" --network bridge --name "${reg_name}" \
      registry:3
  fi
}

retries=10
until start_registry && curl -fs -o /dev/null "http://127.0.0.1:${reg_port}/v2/"; do
  retries=$((retries - 1))
  if [ "${retries}" -eq 0 ]; then
    echo "The registry ${reg_name} is not serving requests on port ${reg_port}." >&2
    exit 1
  fi
  sleep 3
done

# 2. Create kind cluster with containerd registry config dir enabled
# TODO: kind will eventually enable this by default and this patch will
# be unnecessary.
#
# See:
# https://github.com/kubernetes-sigs/kind/issues/2875
# https://github.com/containerd/containerd/blob/main/docs/cri/config.md#registry-configuration
# See: https://github.com/containerd/containerd/blob/main/docs/hosts.md
set --
if [ -n "${KIND_NODE_IMAGE:-}" ]; then
  set -- --image "${KIND_NODE_IMAGE}"
fi
cat <<EOF | kind create cluster --retain --config=- "$@"
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
containerdConfigPatches:
- |-
  [plugins."io.containerd.grpc.v1.cri".registry]
    config_path = "/etc/containerd/certs.d"
$(if [ -n "${NETWORKING_CONFIG}" ]; then printf '%s\n' "${NETWORKING_CONFIG}"; fi)
nodes:
- role: control-plane
- role: worker
- role: worker
- role: worker
- role: worker
- role: worker
- role: worker
- role: worker
EOF

# 3. Add the registry config to the nodes
#
# This is necessary because localhost resolves to loopback addresses that are
# network-namespace local.
# In other words: localhost in the container is not localhost on the host.
#
# We want a consistent name that works from both ends, so we tell containerd to
# alias localhost:${reg_port} to the registry container when pulling images
REGISTRY_DIR="/etc/containerd/certs.d/localhost:${reg_port}"
for node in $(kind get nodes); do
  docker exec "${node}" mkdir -p "${REGISTRY_DIR}"
  cat <<EOF | docker exec -i "${node}" cp /dev/stdin "${REGISTRY_DIR}/hosts.toml"
[host."http://${reg_name}:5000"]
EOF
done

# 4. Connect the registry to the cluster network if not already connected
# This allows kind to bootstrap the network but ensures they're on the same network
if [ "$(docker inspect -f='{{json .NetworkSettings.Networks.kind}}' "${reg_name}")" = 'null' ]; then
  docker network connect "kind" "${reg_name}"
fi

# 5. Document the local registry
# https://github.com/kubernetes/enhancements/tree/master/keps/sig-cluster-lifecycle/generic/1755-communicating-a-local-registry
cat <<EOF | kubectl apply -f -
apiVersion: v1
kind: ConfigMap
metadata:
  name: local-registry-hosting
  namespace: kube-public
data:
  localRegistryHosting.v1: |
    host: "localhost:${reg_port}"
    help: "https://kind.sigs.k8s.io/docs/user/local-registry/"
EOF
