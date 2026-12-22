# Helm chart

The sources of the Helm chart are in `charts/cass-operator`. That directory is not installable as such, `make helm-chart` creates the complete chart to `build/helm/cass-operator` by adding:

* CRDs from `config/crd`
* RBAC rules from `config/rbac/role.yaml`
* Default images from `config/imageconfig/image_config.yaml`
* The image tags of cass-operator and system-logger, and the pre-release part of the versions

Changes to those must be made in `config/`, not in the chart.

The chart has its own version in `charts/cass-operator/Chart.yaml`, continuing from the versions in k8ssandra/k8ssandra, and `appVersion` is the cass-operator version. Both have the next version to be released and `scripts/post-release-process.sh` updates them together with the `VERSION` in the Makefile: a minor release of cass-operator is a minor release of the chart, and a patch release is a patch release.

## Published versions

The chart is pushed to `oci://ghcr.io/k8ssandra/charts/cass-operator` after the images it uses have been published:

| Source | Chart version | appVersion |
|--------|---------------|------------|
| Tag `v1.34.0` | `0.69.0` | `1.34.0` |
| Commit to master | `0.69.0-dev.<commit>-<date>` | `1.34.0-dev.<commit>-<date>` |
| Commit to `release/1.33.x` or `1.33.x` | `0.68.3-stable.<commit>-<date>` | `1.33.3-stable.<commit>-<date>` |

Development versions are pre-releases in SemVer, so Helm only installs them when the exact version is given. Do not use a version range to get the newest one, as the commit hash makes the order random. The version is shown in the output of the `Publish Helm chart` job. A chart built locally can have a different one, since the date and the length of the commit hash depend on where it is run.

The images for the development versions are only built for amd64.

## Testing a development version in k8ssandra-operator

Change the dependency in `charts/k8ssandra-operator/Chart.yaml` and run `helm dependency update charts/k8ssandra-operator`:

```yaml
  - name: cass-operator
    version: 0.69.0-dev.<commit>-<date>
    repository: oci://ghcr.io/k8ssandra/charts
```

## Make targets

* `make helm-chart` creates the installable chart
* `make helm-lint` and `make helm-unittest` verify it. The latter requires the [helm-unittest](https://github.com/helm-unittest/helm-unittest) plugin
* `make helm-package` creates `build/helm/cass-operator-<version>.tgz`
* `make helm-push` pushes the package. Use `HELM_REPOSITORY=oci://<registry>/<path>` to push to another registry
