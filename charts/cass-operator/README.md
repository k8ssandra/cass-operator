# cass-operator

Kubernetes operator which handles the provisioning and management of Apache Cassandra clusters.

```console
helm install cass-operator oci://ghcr.io/k8ssandra/charts/cass-operator --version <version> -n cass-operator --create-namespace
```

The configurable settings are documented in the chart's `values.yaml`:

```console
helm show values oci://ghcr.io/k8ssandra/charts/cass-operator --version <version>
```

See [UPGRADE.md](UPGRADE.md) for changes that require action when upgrading.
