# rook-ceph-cluster

Helm wrapper for the [Rook](https://rook.io) 1.21.3 Ceph cluster chart. It provides replicated block volumes and an S3 gateway, encrypted at rest and in transit. It needs the [rook-ceph](../rook-ceph/README.md) operator release in the same namespace.

## Requirements

- At least three nodes labeled `fairport.io/rook-ceph=true`. The install fails with fewer. See [Single node](#single-node) for a one-node setup.
- At least one empty raw disk on each labeled node. Ceph claims every empty raw disk it finds on those nodes.
- Linux 5.11 or later on every node that mounts a volume, for in-transit encryption.

```sh
kubectl label node <node> fairport.io/rook-ceph=true
```

## Layout

| Component | Count | Placement |
| - | - | - |
| Monitors | 3 | Labeled nodes, one per node |
| Managers | 2 | Labeled nodes, one per node |
| OSDs | One per disk | Labeled nodes |
| S3 gateways | 2 | Labeled nodes, one per node |
| CSI drivers | Every node | Not restricted, so pods on any node can mount volumes |

Block and S3 pools keep three copies of the data, each on a different node.

## Single node

A single node works for testing or a lab. It gives no protection against losing the node, and with one disk it keeps only one copy of the data. Encryption works the same way.

Each setting to change is marked `Single node:` in [values.yaml](values.yaml).

| Setting | Default | Single node |
| - | - | - |
| `minNodes` | 3 | 1 |
| `cephClusterSpec.mon.count` | 3 | 1 |
| `cephClusterSpec.mgr.count` | 2 | 1 |
| `configOverride` | unset | `osd_crush_chooseleaf_type = 0` under `[global]` |
| Pool `failureDomain` | `host` | `osd` |
| Pool `replicated.size` | 3 | Number of disks, up to 3 |
| `gateway.instances` | 2 | 1 |

`minNodes` sits at the top level of the values. Everything else sits under `rook-ceph-cluster`.

The pool settings apply to the block pool and to both object store pools. With one disk, a size of 1 also needs `requireSafeReplicaSize: false` on the pool and `osd_pool_default_size = 1` in `configOverride`.

Helm replaces lists instead of merging them. To change a pool from another values file, copy the whole `cephBlockPools` or `cephObjectStores` entry from [values.yaml](values.yaml) and edit the copy.

Set these before the first install. `configOverride` only shapes the cluster when it is created, and moving a running cluster between layouts means changing the pools by hand.

## Encryption

Every OSD disk is encrypted with dm-crypt. The keys are stored as Secrets in the release namespace, so restrict access to that namespace. Traffic between Ceph daemons and to clients is encrypted. Monitor data under `/var/lib/rook` on each node is not encrypted by this chart.

Enabling disk encryption later does not convert existing OSDs.

## Install

To enable the releases through the Fairport chart, pass these values when installing or upgrading Fairport.

```yaml
values:
  rook-ceph:
    enabled: true
  rook-ceph-cluster:
    enabled: true
```

To install the published wrapper directly, use Helm after the operator release is ready.

```sh
helm upgrade --install rook-ceph-cluster oci://ghcr.io/fairport-io/charts/rook-ceph-cluster \
  --namespace rook-ceph --version 1.21.3
```

## Block volumes

Use `storageClassName: ceph-block` for workload PVCs. The class supports `ReadWriteOnce` and is not the cluster default.

## S3

The in-cluster endpoint is `http://rook-ceph-rgw-ceph-objectstore.rook-ceph.svc`. Use TLS when exposing it outside the cluster. Create a bucket and its credentials with an `ObjectBucketClaim`.

```yaml
apiVersion: objectbucket.io/v1alpha1
kind: ObjectBucketClaim
metadata:
  name: my-bucket
spec:
  generateBucketName: my-bucket
  storageClassName: ceph-bucket
```

Rook creates a Secret and a ConfigMap with the claim's name, holding the access keys and the bucket endpoint.

## Uninstall

Deleting the release does not wipe the disks or `/var/lib/rook`. Follow the [upstream cleanup guide](https://rook.io/docs/rook/latest/Getting-Started/ceph-teardown/) before reusing the nodes.
