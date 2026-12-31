# Fairport VM operator

Operator-only alpha. The Go controller uses controller-runtime and the KubeVirt API.
The [chart](../../charts/fairport-vm-operator) installs five CRDs. Individual VMs
are Kubernetes objects. See the [fresh-cluster checklist](../../charts/fairport-vm-operator/FRESH-CLUSTER.md)
for worker preparation, image requirements and the unattended acceptance test.

## API

| Object | Scope | Purpose |
| --- | --- | --- |
| FairportVMHost (fpvmhost) | Cluster | Read-only inventory owned by the Kubernetes Node |
| VMProfile | Cluster | Approved image URL and digest, placement constraints and resource ceilings |
| VMTenant | Cluster | Name equals the enrolled namespace, profile allowlist and frontend policy |
| TenantNetwork | Cluster | Operator-owned, immutable reservation for 16 dual-plane RoCE VLANs |
| FairportVM (fpvm) | Namespace | One guest, bootstrap Secret reference, overrides and desired state |

Create VMTenant first and wait for `kubectl wait vmtenant/example-tenant --for=condition=Ready --timeout=2m`
before writing namespaced objects. The controller creates a dedicated namespace
and scopes its existing service account to it. Tenant removal waits for guest
cleanup and retains the namespace. See the [chart upgrade notes](../../charts/fairport-vm-operator/README.md).

Start with [the CPU profile and tenant](examples/cpu.yaml) and [guest](examples/vm.yaml).
The API accepts the following fields in `spec`.

| Field | Default or rule |
| --- | --- |
| profile | Required, present in the tenant allowlist |
| cloudInit.userDataSecretRef.name | Required immutable Secret in the guest namespace with a `userdata` key |
| runStrategy | Always or Halted, defaults to Always |
| reimageGeneration | 0, increase explicitly on a stopped VM to wipe and replace its root |
| nodeSelector | Merge with profile, conflicting labels rejected |
| affinity, tolerations | Inherit profile unless supplied, mandatory anti-affinity is appended |
| domain.resources.requests and limits | cpu, memory and gpu. One side implies the other. Whole CPUs, no overcommit |
| storage.rootDisk.size | Inherit profile or 128Gi. Whole GiB from 8 to 65536, one extra GiB for LUKS2 |

The scheduler reserves an available Ready node matching the profile's
`fairport.ai/vm-qualified` selector. The hostname label must equal its Kubernetes name.
Required node affinity and taints are checked during selection. Kubernetes evaluates
pod affinity and available capacity when scheduling. Prefer explicit hostname selection
for a canary. A reservation survives a stop. A replacement node UID blocks reuse.

Profiles can set `spec.accelerators.gpuResource`, `fabricResource` and `fabricCount`
alongside the template's GPU count. A positive count must match the entire advertised
device pool. The operator maps all approved devices, boots with EFI and keeps
requests equal to limits. The profile administrator may configure these fields
under `spec.accelerators` after qualifying the host:

| Field | Default and behavior |
| --- | --- |
| `sockets`, `threads` | Omit both to use the KubeVirt defaults. Set both for an explicit topology. The vCPU count must divide evenly by their product. |
| `pciHole64GiB` | Zero uses firmware defaults. A power of two reserves a 64-bit PCI aperture for large BAR devices. |
| `interleaveNUMA` | False. On shared CPUs, request memory interleaving across online NUMA nodes. Recheck locality and performance with RDMA. |

The aperture and interleaving options require KubeVirt's Sidecar feature gate
and a Python-capable sidecar shim. The operator creates an immutable, VM-owned
ConfigMap from a fixed script. Keep write access to these ConfigMaps and direct
KubeVirt VM creation restricted to administrators. The tenant API accepts no
hook code. Qualify NUMA, firmware, GPU drivers and performance on each host
type. Hardware attestation remains unsupported. See the [RoCE requirements](../../charts/fairport-vm-operator/README.md#tenant-roce-networks) before enabling RDMA.

## Confidential CPU launch

On a new VM set `spec.confidentialComputing: {enabled: true, provider: Auto}`.
Auto requires exactly one KubeVirt capability label, `kubevirt.io/tdx=true`
or `kubevirt.io/sev-snp=true`. Pin `TDX` or `SEV-SNP` to require one
technology. Use compatible host firmware, KVM, guest EFI and KubeVirt
feature gates. Never set capability labels by hand.

Upgrade the controller and CRD before submitting requests. Use strict field
validation and confirm the stored request. An old CRD can prune unknown fields.
Omitting the block keeps ordinary guests unchanged. Changing an existing
disk's launch provider requires a stopped, destructive reimage. Check the
resolved mode with `kubectl get vmi NAME -o jsonpath='{.spec.domain.launchSecurity}'`.

The controller checks the KubeVirt launch request and instance placement.
This does not attest the guest, protect host-managed disk keys from host
administrators, or enable GPU confidential mode. Keep secrets out of bootstrap
data and qualify device passthrough separately.

## Host discovery

Discovery runs automatically on qualified Linux nodes. To inspect another worker
without making it available to VMs, follow the [discovery guide](../../charts/fairport-vm-operator/README.md#inspect-a-worker).
The agent prints a report every 30 seconds. It runs as UID 0 to read PCI vital
product data, drops all capabilities and has no host mounts or Kubernetes token.
The controller reads the latest report from the operator's DaemonSet pod in its
own namespace. Keep access to pod creation and logs in that namespace restricted.

The host record contains node allocatable resources, PCI addresses, NUMA nodes,
IOMMU groups, drivers, visible RDMA devices and permitted resource names.
Inventory readiness describes hardware checks. Profile approval, KubeVirt
device permissions and scheduler capacity still apply. An observed GPU class
or management marker is not hardware attestation. Unknown VFIO functions and
shared groups block GPU placement. Network devices are never added to a guest
by discovery. RDMA partitioning and GPUDirect require separate qualification.

GPU placement checks the Node UID, report age (under 90 seconds), isolation and
whole-host GPU and fabric counts against the approved profile. Stale inventory
blocks further GPU reconciliation without evicting a guest or bypassing deletion
and disk cleanup. Manually qualified CPU-only workers do not need discovery.
[Operator-prepared workers](../../charts/fairport-vm-operator/README.md#prepare-a-joined-worker)
require a fresh report and matching boot identity for every profile. The
privileged preparation Job is separate from the read-only scanner.

## Lifecycle

Use a dedicated cluster and follow the [install guide](../../charts/fairport-vm-operator/README.md).
Each allocation gets a fresh immutable 32-byte key in the operator namespace.
OpenEBS owns the raw encrypted PVC. The tenant receives a UID-bound block
claim backed by a local decrypted device. The unprivileged importer verifies the
image digest in memory and writes every sector of the source image, including
zeros. Space beyond the image is left untouched. Reading it through the new
LUKS mapping can return arbitrary bytes until the guest writes there.
A worker Deployment reopens the device after a restart.
Only the privileged format and unlock containers mount the key.

```sh
kubectl get fpvm -A
kubectl -n example-tenant describe fpvm guest
kubectl -n example-tenant patch fpvm guest --type=merge -p '{"spec":{"runStrategy":"Halted"}}'
kubectl -n example-tenant wait fpvm/guest --for=jsonpath='{.status.phase}'=Stopped --timeout=10m
kubectl -n example-tenant patch fpvm guest --type=merge -p '{"spec":{"storage":{"rootDisk":{"size":"20Gi"}}}}'
kubectl -n example-tenant wait fpvm/guest --for=jsonpath='{.status.capacityGiB}'=20 --timeout=10m
kubectl -n example-tenant patch fpvm guest --type=merge -p '{"spec":{"runStrategy":"Always"}}'
```

Verify guest filesystem growth separately. `Running` means KubeVirt reported ready.
Check SSH and cloud-init inside the guest. For permanent replacement, first halt
and wait for Stopped. Increment `spec.reimageGeneration` once and wait for the
new disk to reach Stopped. This destroys data and rotates the key. A new image or
bootstrap Secret requires a planned reimage. Keep profiles versioned and stable.

Deletion and reimage verify the original immutable Secret, LUKS2 UUID and
passphrase after closing the mapping. The operator erases all keyslots,
overwrites and verifies the reserved first GiB, then confirms the old
passphrase cannot open the disk. It deletes the Secret before releasing the
backing claim. The encrypted payload remains. A saved header and matching
passphrase could restore access. Protect backups and etcd snapshots.
Incomplete imports and full wipes already in progress retain full overwrite
and readback. A failed wipe blocks
deletion. Investigate the named Job and underlying device before retrying a
failed Job. Never delete a finalizer, key, namespace, PVC or node to bypass
cleanup. Never remove a live import or format Job. Keep the tenant binding
until all guest finalizers have completed. Tenant networking persists after deletion.

## Development

From this directory with Go 1.25.14 or a compatible container, run
`./dev.sh test`, `./dev.sh integration` and `./dev.sh generate` after API changes.
The integration test loads the chart CRDs and example requests into envtest
with real etcd and kube-apiserver. KubeVirt and Cilium use stub CRDs. The test
simulates CSI, garbage collection, Job completion and VM readiness. No VM boots.
It checks contention, recovery without in-memory state, stop/start, expansion,
reimage, key rotation and cleanup with an injected wipe failure.

For incremental edits use a persistent disposable builder from the repository root.

```sh
docker run -d --name fpvm-dev -v "$PWD:/repo" -w /repo/apps/fairport-vm-operator golang:1.25-bookworm sleep infinity
docker exec fpvm-dev ./dev.sh test
docker exec fpvm-dev ./dev.sh integration
docker rm -f fpvm-dev
```

Use `make build && make test` in the app and both chart directories for packaging.
For local controller debugging, `./dev.sh run` uses the active kubeconfig and
requires `POD_NAMESPACE`, `HELPER_IMAGE`, `RELEASE_NAME` and `SERVICE_ACCOUNT` matching the installed release.
Only use an isolated pilot cluster. The process performs real writes.

## Ubuntu 24.04 B300 bootstrap

Use [cloud-init-b300.yaml](examples/cloud-init-b300.yaml) on a fresh amd64
Ubuntu 24.04 cloud image with all eight B300s, four switch management
functions and public IPv4 egress. Use a unique key for the default
`ubuntu` account. Keep the private key outside Kubernetes.

```sh
set -eo pipefail
namespace=example-tenant
ssh-keygen -lf ./guest.pub >&2
key=$(awk 'NR==1 && $1=="ssh-ed25519" {print $1, $2}' ./guest.pub)
test -n "$key"
sed "s|REPLACE_WITH_PUBLIC_KEY|$key|" examples/cloud-init-b300.yaml > user-data.yaml
kubectl -n "$namespace" create secret generic b300-bootstrap \
    --from-file=userdata=user-data.yaml --dry-run=client -o yaml |
  kubectl patch --local -f - --type=merge -p '{"immutable":true}' -o yaml |
  kubectl create -f -
```

Reference `b300-bootstrap` in `spec.cloudInit.userDataSecretRef.name`.
Use a current cloud image with matching headers and extra modules still
available in the Ubuntu archives. The script tracks the NVIDIA 595 branch
and installs the open driver, Fabric Manager, NVLSM, Docker and NVIDIA
Container Toolkit. It checks eight fabric registrations and eight
visible GPUs inside an isolated container. Allow time for kernel modules
to build. Inspect `cloud-init status --wait --long` and
`/var/log/cloud-init-output.log` inside the guest before using it.
The example does not partition disks, open public ports or register a
marketplace host.

## Private guest SSH

Set `spec.access.ssh.enabled: true` as in [the example](examples/vm.yaml).
Default is false. The controller creates a ClusterIP Service for TCP/22
selecting the guest's launcher by the FairportVM UID. It reports the private
DNS name under `status.sshHost`. The Service survives stop/start and reimage.
Disabling the option removes the Service, without disabling sshd in the guest
or changing the tenant's peer traffic. The SSH username and public key come
from the user's cloud-init. Never put private keys in user data.

For an operator test with the example's guest account, use two terminals.

```sh
kubectl -n example-tenant port-forward --address 127.0.0.1 service/ssh-guest 2222:22
ssh -o HostKeyAlias=guest.example-tenant -p 2222 guest@127.0.0.1
```

Verify the guest's SSH host key on first use and again after reimaging. This
administrative tunnel requires Kubernetes permissions. An enrolled bastion
can later connect to the Service DNS name on port 22 after the platform
authorizes its specific source identity in the tenant ingress policy. The
Service alone grants no cross-tenant policy exception or public ingress.

CPU placement defaults to dedicated. For a qualified shared-CPU worker,
the administrator can set `VMProfile.spec.dedicatedCPUPlacement: false` and
omit the CPU Manager selector. Host passthrough, exclusive host reservation,
GPU isolation checks and matching resource requests and limits still apply.

## Worker storage
Existing VM pools use fp_vm. For a trusted worker with a dedicated data
burn-in volume see [one-way release after burn-in](../../charts/fairport-vm-operator/README.md#release-a-burn-in-worker).
The protected VM host label alone never authorizes wiping the volume.

### Disk sanitization history

After the cleanup Job verifies header erasure or a full overwrite, the operator
records the result before releasing the claim, key or reservation. Each physical
host needs a unique, stable Kubernetes SystemUUID. An invalid UUID, malformed
history or failed write blocks cleanup. Repair the cause and let reconciliation retry.

In the operator namespace, `sanitization-<lowercase-system-uuid>` holds the two
latest verified events in `data["history.json"]`, newest first, shared with
compatible bare-metal installers. A disk ID is recorded once across retries.
The method distinguishes `luks2-header-erase-verify` from `luks2-overwrite-verify`. It does not certify
physical media, backups or subsequent key deletion. Admins can modify or
delete these ConfigMaps. Restrict access to the operator namespace.

```sh
kubectl -n fp-vm-system get cm -l fairport.ai/sanitization=true -o json |
  jq '.items[] | {name: .metadata.name, history: (.data["history.json"] | fromjson)}'
```
