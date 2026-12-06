# SeaweedFS

SeaweedFS 4.56 provides replicated storage through an authenticated S3 gateway and the SeaweedFS CSI driver. Use three schedulable Linux nodes and the `openebs-hostpath` StorageClass, which Fairport installs by default. The CSI node and mount pods need FUSE and permission to run privileged containers.

Three Raft masters and three volume servers are spread across nodes. Replication `001` puts two copies of new volume data on separate nodes in the same SeaweedFS rack. The chart requests 100 GiB per volume server. Size and back those claims with disks appropriate for your workload.

The single filer uses a persistent LevelDB2 store so S3 and CSI clients share one metadata view. This filer is a single point of failure. Back up its metadata, which holds the encryption keys for data chunks on the volume servers. To run multiple filers with consistent metadata, configure a shared filer database first. See the [upstream filer replication documentation](https://github.com/seaweedfs/seaweedfs/wiki/Filer-Store-Replication).

## Install

To enable the release through the Fairport chart, pass these values when installing or upgrading Fairport.

```yaml
values:
  seaweedfs:
    enabled: true
```

To install the published wrapper directly, use Helm.

```sh
helm upgrade --install seaweedfs oci://ghcr.io/fairport-io/charts/seaweedfs \
  --namespace seaweedfs --create-namespace --version 0.1.0 --wait
```

For the checked-out sources, run `helm dependency update charts/seaweedfs` and use `./charts/seaweedfs` as the chart path.

## S3

The in-cluster endpoint is `http://seaweedfs-s3.seaweedfs.svc:8333`. The chart generates admin and read-only keys in the `seaweedfs-s3-secret` Secret. Helm reuses the existing keys on upgrade and retains the Secret on uninstall. Keep the namespace and Secret when reinstalling with the same credentials.

```sh
export AWS_ACCESS_KEY_ID="$(kubectl -n seaweedfs get secret seaweedfs-s3-secret -o jsonpath='{.data.admin_access_key_id}' | base64 -d)"
export AWS_SECRET_ACCESS_KEY="$(kubectl -n seaweedfs get secret seaweedfs-s3-secret -o jsonpath='{.data.admin_secret_access_key}' | base64 -d)"
```

For local access, run `kubectl -n seaweedfs port-forward svc/seaweedfs-s3 8333:8333` and use `aws --endpoint-url http://127.0.0.1:8333 s3 ls`. Use TLS when exposing the S3 gateway outside the cluster. Protect the SeaweedFS namespace so application users cannot create pods that match the internal NetworkPolicy selectors.

## Persistent volume claims

Use `storageClassName: seaweedfs-storage` for workload PVCs. The class supports `ReadWriteMany` and uses the Kubernetes `Delete` reclaim policy. Keep a copy of needed data before deleting a claim. If the cluster uses a nonstandard kubelet directory, set the corresponding paths under `seaweedfs-csi-driver.node.volumes`.

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: shared-data
spec:
  storageClassName: seaweedfs-storage
  accessModes: [ReadWriteMany]
  resources:
    requests:
      storage: 10Gi
```
