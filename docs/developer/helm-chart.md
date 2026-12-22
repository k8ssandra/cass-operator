# Helm chart

The sources of the Helm chart are in `charts/cass-operator`. That directory is not installable as such, `make helm-chart` creates the complete chart to `build/helm/cass-operator` by adding:

* CRDs from `config/crd`
* RBAC rules from `config/rbac/role.yaml`
* Default images from `config/imageconfig/image_config.yaml`
* The chart version, appVersion and the image tags of cass-operator and system-logger

Changes to those must be made in `config/`, not in the chart.

## Published versions

The chart is pushed to `oci://ghcr.io/k8ssandra/charts/cass-operator` after the images it uses have been published:

| Source | Chart version |
|--------|---------------|
| Tag `v1.34.0` | `1.34.0` |
| Commit to master | `1.34.0-dev.<commit>-<date>` |
| Commit to `release/1.33.x` or `1.33.x` | `1.33.3-stable.<commit>-<date>` |

Development versions are pre-releases in SemVer, so Helm only installs them when the exact version is given. Do not use a version range to get the newest one, as the commit hash makes the order random. The version is shown in the output of the `Publish Helm chart` job. A local `make version` can differ from it, since the date and the length of the commit hash depend on where it is run.

The images for the development versions are only built for amd64.

## Testing a development version in k8ssandra-operator

Change the dependency in `charts/k8ssandra-operator/Chart.yaml` and run `helm dependency update charts/k8ssandra-operator`:

```yaml
  - name: cass-operator
    version: 1.34.0-dev.<commit>-<date>
    repository: oci://ghcr.io/k8ssandra/charts
```

## Make targets

* `make helm-chart` creates the installable chart
* `make helm-lint` and `make helm-unittest` verify it. The latter requires the [helm-unittest](https://github.com/helm-unittest/helm-unittest) plugin
* `make helm-package` creates `build/helm/cass-operator-<version>.tgz`
* `make helm-push` pushes the package. Use `HELM_REPOSITORY=oci://<registry>/<path>` to push to another registry
