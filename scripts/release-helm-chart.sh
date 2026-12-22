#!/usr/bin/env bash
set -euo pipefail

if [[ ! $0 == scripts/* ]]; then
    echo "This script must be run from the root directory"
    exit 1
fi

if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
    echo "Usage: scripts/release-helm-chart.sh version [chartDir]"
    echo ""
    echo "Updates the generated parts of the Helm chart in chartDir from config/. The version is the"
    echo "cass-operator version without the v prefix, for example 1.34.0, and is set as the appVersion."
    echo "The chart version is from charts/cass-operator/Chart.yaml, with the pre-release part of the"
    echo "cass-operator version, if it has one."
    echo ""
    echo "Without chartDir, the tag of the version is checked out and the chart in ../k8ssandra is updated"
    exit 1
fi

# Includes here to get all the updates even if we swap to an older branch
. scripts/lib.sh

VERSION=$1
CHART_HOME=${2:-../k8ssandra/charts/cass-operator}
KUSTOMIZE=${KUSTOMIZE:-kustomize}

if [ ! -f "$CHART_HOME/Chart.yaml" ]; then
    echo "No Helm chart found in $CHART_HOME"
    exit 1
fi

if [ "$#" -eq 1 ]; then
    git checkout "v$VERSION"
fi

if [ -f charts/cass-operator/Chart.yaml ]; then
    CHART_VERSION=$(yq '.version' charts/cass-operator/Chart.yaml)
    if [[ $VERSION == *-* ]]; then
        CHART_VERSION=$CHART_VERSION-${VERSION#*-}
    fi
else
    # Tags from before the chart was moved to this repository
    CURRENT_VERSION=$(yq '.version' "$CHART_HOME/Chart.yaml")
    next_minor_version
    CHART_VERSION=$NEXT_VERSION
fi

IMAGE_CONFIG=config/imageconfig/image_config.yaml
ROLES=config/rbac/role.yaml

echo "Updating CRDs"
CRD_TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/crd.XXXXXX")
trap 'rm -rf "$CRD_TMP_DIR"' EXIT
"$KUSTOMIZE" build config/crd --output "$CRD_TMP_DIR"
mkdir -p "$CHART_HOME/crds"
for f in "$CRD_TMP_DIR"/*.yaml; do
    mv "$f" "$CHART_HOME/crds/$(yq '.spec.names.plural' "$f").yaml"
done

# When clusterScoped is set, the ClusterRole has the rules from both the ClusterRole and the Role
echo "Updating role.yaml"
{
    cat <<'EOF'
{{- /*
This is generated file from cass-operator/scripts/release-helm-chart.sh
*/ -}}
{{- if .Values.global.clusterScopedResources }}
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: {{ include "k8ssandra-common.fullname" . }}
  labels: {{ include "k8ssandra-common.labels" . | indent 4 }}
  {{- with include "k8ssandra-common.annotations" . }}
  annotations:
    {{- . | nindent 4 }}
  {{- end }}
{{- if .Values.global.clusterScoped }}
EOF
    yq -N eval-all '[.] | {"rules": .[0].rules + .[1].rules}' "$ROLES"
    echo '{{- else }}'
    yq -N 'select(.kind == "ClusterRole") | {"rules": .rules}' "$ROLES"
    cat <<'EOF'
{{- end }}
{{- end }}
{{- if (not .Values.global.clusterScoped) }}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: {{ template "k8ssandra-common.fullname" . }}
  labels: {{ include "k8ssandra-common.labels" . | indent 4 }}
  {{- with include "k8ssandra-common.annotations" . }}
  annotations:
    {{- . | nindent 4 }}
  {{- end }}
EOF
    yq -N 'select(.kind == "Role") | {"rules": .rules}' "$ROLES"
    echo '{{- end }}'
} > "$CHART_HOME/templates/role.yaml"

# The per-image registries are only for the Kustomize deployment from master, in the chart
# global.imageConfig.defaults.registry must apply to them.
echo "Updating image settings"
export IMAGE_CONFIG IMAGE_TAG="v$VERSION"
yq -i '
  .image.tag = strenv(IMAGE_TAG) |
  .global.imageConfig.images = (load(strenv(IMAGE_CONFIG)) | .images) |
  .global.imageConfig.types = (load(strenv(IMAGE_CONFIG)) | .types) |
  .global.imageConfig.defaults = (load(strenv(IMAGE_CONFIG)) | .defaults) |
  .global.imageConfig.images.system-logger.tag = strenv(IMAGE_TAG) |
  del(.global.imageConfig.images.system-logger.registry) |
  del(.global.imageConfig.types.cassandra.registry)
' "$CHART_HOME/values.yaml"

echo "Setting chart version to $CHART_VERSION and appVersion to $VERSION"
CHART_VERSION=$CHART_VERSION VERSION=$VERSION yq -i '
  .version = strenv(CHART_VERSION) | .appVersion = strenv(VERSION)
' "$CHART_HOME/Chart.yaml"
