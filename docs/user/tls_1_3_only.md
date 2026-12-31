# Restricting TLS connections to TLS 1.3

By default every TLS endpoint that cass-operator serves or connects to accepts TLS 1.2 and TLS 1.3. This page lists the settings that make each of them refuse TLS 1.2. Each one is set separately; none of them changes the others.

| Connection | Setting |
|---|---|
| Operator webhook and metrics servers | `--tls-min-version=VersionTLS13` on the operator |
| Operator client to the Management API, probes and preStop hook | `spec.managementApiAuth.manual.tlsMinVersion: "1.3"` |
| Management API server in the Cassandra pod | `spec.managementApiAuth.manual.tlsMinVersion: "1.3"` with an image that supports `MGMT_API_TLS_ACCEPTED_PROTOCOLS`; otherwise the workaround below |
| Cassandra internode and native protocol | `protocol: TLSv1.3` in `cassandra-yaml` |
| JMX over TLS | `-Dcom.sun.management.jmxremote.ssl.enabled.protocols=TLSv1.3` |

The connection from the operator to the Kubernetes API server follows the API server's own `--tls-min-version`.

## Operator webhook and metrics servers

The `--tls-min-version` flag sets the minimum TLS version of the validating webhook server and of the metrics server when it serves HTTPS (`--metrics-secure`, the default). It accepts `VersionTLS12` (default) and `VersionTLS13`, the names Kubernetes components use.

The manager Deployment in `config/manager/manager.yaml` passes `--tls-min-version=VersionTLS12` explicitly; change that argument to `--tls-min-version=VersionTLS13`. With the Helm chart, set `tlsMinVersion: VersionTLS13` in the values. The flag applies only to the operator's own servers: it does not change the Management API settings below.

## Management API

The Management API uses TLS only with `managementApiAuth.manual` (mutual TLS). Set `tlsMinVersion` there:

```yaml
spec:
  managementApiAuth:
    manual:
      clientSecretName: mgmt-api-client-credentials
      serverSecretName: mgmt-api-server-credentials
      tlsMinVersion: "1.3"
```

With `"1.3"`:

- the operator's client to the Management API refuses TLS 1.2;
- the liveness, readiness and preStop `curl` commands pass `--tlsv1.3`;
- the `cassandra` container gets `MGMT_API_TLS_ACCEPTED_PROTOCOLS=TLSv1.3`, which makes the Management API server refuse TLS 1.2 from every client. This variable follows [management-api#849](https://github.com/k8ssandra/management-api-for-apache-cassandra/pull/849), which is not released yet, and may change to match its final design.

`"1.2"` states the default explicitly: it sets `MGMT_API_TLS_ACCEPTED_PROTOCOLS=TLSv1.2,TLSv1.3` and leaves the `curl` commands unchanged.

`tlsMinVersion` cannot be used with `managementApiAuth.insecure`.

### Turning it on or off for an existing datacenter

Upgrading the operator does not change the pods of a datacenter that does not set `tlsMinVersion`. Setting, changing or removing `tlsMinVersion` changes the pod template, so the operator restarts the pods of the datacenter one at a time, as for any other configuration change.

During that rolling restart, the operator's client already uses the new setting while some pods still run the previous one. This works in both directions because the Management API server accepts TLS 1.3 (it runs on Java 11 or newer in the Cassandra 4.0, 4.1 and 5.0 images): with `"1.3"` the client connects with TLS 1.3 to pods that still accept TLS 1.2 as well, and after removing it the client still negotiates TLS 1.3 with pods that accept only TLS 1.3.

### Management API images without `MGMT_API_TLS_ACCEPTED_PROTOCOLS`

Older Management API images ignore `MGMT_API_TLS_ACCEPTED_PROTOCOLS` and keep accepting TLS 1.2 from other clients; the operator's own connections still use TLS 1.3. For those images, set this JVM option on the Management API server through `podTemplateSpec`:

```yaml
spec:
  podTemplateSpec:
    spec:
      containers:
        - name: cassandra
          env:
            - name: MGMT_API_JAVA_OPTS
              value: "-Djdk.tls.client.protocols=TLSv1.3"
```

`-Djdk.tls.server.protocols=TLSv1.3` does not work here: the Management API server is built on Netty, which takes its enabled protocols from `jdk.tls.client.protocols`.

## Cassandra internode and native protocol

Cassandra's own encryption is configured in `cassandra-yaml`. Set `protocol: TLSv1.3` in both `server_encryption_options` (internode) and `client_encryption_options` (native protocol):

```yaml
spec:
  config:
    cassandra-yaml:
      server_encryption_options:
        internode_encryption: all
        protocol: TLSv1.3
        keystore: /etc/encryption/node-keystore.jks
        keystore_password: dc1
        truststore: /etc/encryption/node-keystore.jks
        truststore_password: dc1
      client_encryption_options:
        enabled: true
        optional: false
        protocol: TLSv1.3
        keystore: /etc/encryption/node-keystore.jks
        keystore_password: dc1
```

This works on Cassandra 4.0, 4.1 and 5.0 with both the OpenSSL and the JDK TLS provider. `accepted_protocols: [TLSv1.3]` has the same effect on Cassandra 4.1 and newer, but prefer `protocol`, which the configuration builder for Cassandra 4.0 also supports. If both are set, Cassandra uses `accepted_protocols`.

JVM-wide properties such as `jdk.tls.client.protocols` do not restrict these listeners while Cassandra uses the OpenSSL provider, so set it in `cassandra-yaml`.

If you set `cipher_suites`, include TLS 1.3 suites (for example `TLS_AES_128_GCM_SHA256` and `TLS_AES_256_GCM_SHA384`), or TLS 1.3 handshakes can fail.

When `tlsMinVersion` is `"1.3"` on a `cassandra` or `hcd` datacenter, the validating webhook warns if an enabled `server_encryption_options` or `client_encryption_options` still allows TLS 1.2, or if its `cipher_suites` has no TLS 1.3 suite. The warnings do not block the change.

Clients such as `nodetool --ssl`, `cqlsh --ssl` and `sstableloader` work with TLS 1.3 only. `sstableloader` also needs `-f /opt/cassandra/conf/cassandra.yaml`, or its streaming connections do not use TLS.

## JMX

Remote JMX over TLS is off by default. When you turn it on with `jmx-remote-ssl`, add the protocol to `jmx-remote-ssl-opts` (see [JVM server configuration](jvm_server_configuration.md)):

```
-Dcom.sun.management.jmxremote.ssl.enabled.protocols=TLSv1.3
```

## Not covered here

- The metrics endpoint of the Management API agent (port 9000) cannot be restricted by configuration yet.
- The `server-system-logger` container (Vector) does not support TLS 1.3 on its TLS sources in the current image.
