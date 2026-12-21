FROM redhat/ubi10:latest AS builder
ARG VERSION
ARG TARGETPLATFORM
# A custom build sets these to a release of a Vector fork, for example
# VECTOR_VERSION=0.65.0.custom.7980f5c and
# VECTOR_RPM_BASE_URL=https://github.com/burmanm/vector/releases/download/v0.65.0.custom.7980f5c
ARG VECTOR_VERSION=0.64.0
ARG VECTOR_RPM_BASE_URL=https://github.com/vectordotdev/vector/releases/download/v${VECTOR_VERSION}

# Install Vector
RUN case ${TARGETPLATFORM} in \
         "linux/amd64")  VECTOR_ARCH=x86_64  ;; \
         "linux/arm64")  VECTOR_ARCH=aarch64  ;; \
    esac \
 && rpm -i ${VECTOR_RPM_BASE_URL}/vector-${VECTOR_VERSION}-1.${VECTOR_ARCH}.rpm

FROM redhat/ubi10-micro:latest

ARG VERSION
ARG TARGETPLATFORM

LABEL maintainer="DataStax, Inc <info@datastax.com>"
LABEL name="system-logger"
LABEL vendor="DataStax, Inc"
LABEL release="${VERSION}"
LABEL version="${VERSION}"
LABEL summary="Sidecar for DataStax Kubernetes Operator for Apache Cassandra "
LABEL description="Sidecar to output Cassandra system logs to stdout"

# Copy our configuration
COPY ./config/logger/vector_config.toml /etc/vector/vector.toml
COPY ./config/logger/openssl-tls13.cnf /etc/system-logger/openssl-tls13.cnf
COPY --from=builder /usr/lib64/libstdc++.so.6 /usr/lib64/libstdc++.so.6
COPY --from=builder /usr/lib64/libz.so.1 /usr/lib64/libz.so.1
COPY --from=builder /usr/bin/vector /usr/bin/vector

ADD https://raw.githubusercontent.com/vectordotdev/vector/master/LICENSE /licences/LICENSE
COPY ./LICENSE.txt /licenses/

# Non-root user, cassandra as default
USER cassandra
ENTRYPOINT ["/usr/bin/vector", "--config", "/etc/vector/vector.toml"]
