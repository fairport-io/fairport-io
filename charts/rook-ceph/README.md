# rook-ceph

Helm wrapper for the [Rook](https://rook.io) 1.21.3 operator, its CRDs, and the Ceph CSI operator. It creates no storage on its own. Install [rook-ceph-cluster](../rook-ceph-cluster/README.md) after it to get a Ceph cluster.

The operator pods run only on nodes labeled `fairport.io/rook-ceph=true`.

## Install

To enable the release through the Fairport chart, pass these values when installing or upgrading Fairport.

```yaml
values:
  rook-ceph:
    enabled: true
```

To install the published wrapper directly, use Helm.

```sh
helm upgrade --install rook-ceph oci://ghcr.io/fairport-io/charts/rook-ceph \
  --namespace rook-ceph --create-namespace --version 1.21.3 --wait
```
