# Fairport VM operator

Opt-in pilot. See [the API, lifecycle and tests](../../apps/fairport-vm-operator/README.md).
Deploy only to an isolated, operator-managed cluster. Never grant customers
access to the operator namespace, Kubernetes credentials, CRDs, Jobs, PVs or
pod creation. The deployment runs unprivileged but can provision PVs and launch
privileged worker helpers. Treat its image and service account as administrator
assets. The tenant role includes access to Secrets in that namespace.

Only trusted administrators may write VMTenants. The controller can create namespaces and RoleBindings,
with explicit bind permission scoped to its tenant ClusterRole. It checks
the namespace UID and exact subject. Existing release-managed grants remain
with Helm. A matching pre-existing binding named after the release or
`operator` allows an already enrolled namespace to keep external ownership.
Other existing namespaces are refused.

Delete guests first. Tenant deletion waits for all FairportVMs, including
stopped and terminating guests, then revokes only its own binding. The
namespace remains for administrative review. A new tenant cannot reuse
the previous tenant's namespace UID label.

The controller prefers control-plane nodes and tolerates their standard
`NoSchedule` taint. It can run on eligible workers. Discovery and disk helpers
stay on the hosts they serve. To clear the preference, set
`fairport-vm-operator.affinity.nodeAffinity.preferredDuringSchedulingIgnoredDuringExecution`
to `[]`. Set `fairport-vm-operator.tolerations` to `[]` to remove the toleration.

See the [fresh-cluster checklist](FRESH-CLUSTER.md) for pre-join worker setup,
declarative tenant enrollment and remaining hardware and image dependencies.
A successful pilot restart does not establish clean-install readiness.

## Prerequisites

- Install KubeVirt in `kubevirt`, Cilium enforcing CiliumNetworkPolicy and OpenEBS
  LVM LocalPV. The operator stores each LUKS disk key in a Kubernetes Secret.
  Enable Secret encryption at rest on the API servers and protect etcd backups.
  Without it, a readable etcd snapshot can expose disk keys. The operator
  neither configures nor checks cluster encryption.
- Qualify an idle worker with KVM, reserved host resources, a dedicated thick `fp_vm` volume group, LVM2,
  dm-crypt and cryptsetup, no swap, the approved `fp-virt` AppArmor profile
  and non-root block device access. Reserve the worker for this pilot.
  Dedicated placement requires static CPU Manager and
  `kubevirt.io/cpumanager=true`. For the legacy pre-join path set `nonroot-devices: true` on RKE2
  workers before starting the agent. Verify the generated containerd config
  has `device_ownership_from_security_context = true`.
  The [opt-in worker Job](#prepare-a-joined-worker) leaves RKE2 unchanged. Both paths require a pre-existing volume group.
- Verify the approved HTTPS image URL and SHA-256. Allow the importer to fetch
  the image. Use a trusted image reference available in the operator and tenant
  namespaces. The release image must exist before enabling this chart.

## API migration

This release uses `compute.fairport.ai/v1alpha1`. Kubernetes assigns new UIDs
when moving between API groups. Helm refuses to enable this controller while
the previous API is served. Keep the previous controller and its RBAC active
until all guests and encrypted disks have been migrated or retired. Reapplying
a guest manifest creates a different VM. Never delete CRDs or strip finalizers
to bypass the guard. Preserve the original keys and verify restored data first.
Reconcile old PCI resource names and pool labels before enrolling workers.

## Prepare a joined worker

Use this on a dedicated, drained Ubuntu worker with AppArmor ABI 4, KVM,
swap disabled, a dedicated thick `fp_vm` VG or the burn-in layout below, LVM2, kmod, procps, psmisc
and a working IOMMU. Require NodeRestriction admission and restrict node
edits and VMProfiles to administrators. Create the approved VMProfiles first.
Keep `fairport.ai/vm-qualified` in each profile's node selector. The controller
sets this pool label on the node after preparation. No operator enrollment
labels should be set by the kubelet.

```yaml
fairport-vm-operator:
  enabled: true
```

With discovery enabled (the default), only the protected VM host label
authorizes preparation. The manager can list pods and profiles, read OpenEBS LVMNodes,
verify disk helper ReplicaSets, patch nodes and patch KubeVirt in its namespace. Review the cluster-wide
PCI allowlist impact first. Do not run another binder or a GitOps writer
that resets the same array. Keep the node cordoned throughout preparation.

```sh
kubectl cordon "$WORKER"
# Drain workloads and stop any host GPU consumers before enrollment.
kubectl label node "$WORKER" fairport.ai.node-restriction.kubernetes.io/vm-host=true
kubectl get fpvmhost "$WORKER" -w
# Only after the reason is Prepared, review the devices and uncordon.
kubectl uncordon "$WORKER"
kubectl wait --for=jsonpath='{.status.ready}'=true "fpvmhost/$WORKER" --timeout=3m
```

Only the exact value `"true"` enrolls a worker. Leave `fairport.io/vm=true`
for the legacy binder on separate workers. Using both prevents preparation.

The operator checks selectors, required affinity, taints, CPU and memory,
dedicated CPU policy, GPU and fabric counts, isolation and PCI mappings.
It reads `fp_vm` capacity from the worker's LVMNode in `openebs`, including
1 GiB for encryption. Equivalent profiles can share a pool. Conflicting
pools or mappings yield `AmbiguousProfiles`. No match yields
`NoCompatibleProfile`. On first registration, a resource name alone
cannot identify a model. To distinguish same-count models before a mapping
exists, set the VMProfile annotation `compute.fairport.ai/gpu-selector` to the
GPU selector from the inventory or use a stable hardware node selector.

The scanner remains read-only. The manager checks reservations and pods,
removes the DRA monitoring consumers before excluding their driver, then starts
one privileged Job with host root mounted and no service account token.
On GPU workers the Job refuses active NVIDIA compute processes and stops
host DCGM, Fabric Manager and Persistence services if running. It leaves
their boot enablement unchanged. Restart them when returning to host use.
It checks the boot ID, installs the packaged AppArmor profile, refuses
conflicting files, checks for busy devices and rechecks PCI topology before
binding by address. Only unbound devices, existing VFIO, NVIDIA GPUs and
VPD-identified management bridges on mlx5_core without a netdev qualify.
Shared IOMMU groups, unknown VFIO functions and unsupported drivers block
preparation. Never share a PCI selector with unrelated VFIO devices in
the cluster. KubeVirt permissions are cluster-wide even though VFIO binding
is local. The manager appends missing mappings, rejects conflicts and waits
for exact allocatable counts before setting the pool label.

Import and resize run as UID 107 with the worker's disk group, no capabilities
and just the assigned block device. This requires group read/write access
on both LV and decrypted device and a runtime that preserves it. Verify a
disposable guest before admitting customers. No runtime files are modified.

### Release a burn-in worker

A trusted provider can provision a dedicated `data` VG tagged
`fairport_burnin` with a single thick ext4 LV named `data` mounted by UUID
at /var/data with defaults and fsck pass 2. Mount it directly without a symlink. Keep /var and the OS off that VG.
Use a systemd worker with Python 3, LVM2, util-linux and nsenter.
The discovery controller reports `WaitingForStorageRelease` when this pool
is present without a release. Existing `fp_vm` workers need no release.

**This permanently erases the burn-in volume.** Use only after successful
burn-in on trusted machines that have never been handed to a customer.
Cordon and drain first. Stop all /var/data consumers. Confirm the disk identity
and retrieve the exact LV UUID on that worker with
`sudo lvs --noheadings -o lv_uuid data/data`. An administrator sets
the release label once, certifying burn-in completion and authorizing
destruction of that UUID. Never configure this label at registration.

```sh
kubectl label node "$WORKER" \
  fairport.ai.node-restriction.kubernetes.io/vm-host=true \
  fairport.ai.node-restriction.kubernetes.io/release-data="${LV_UUID:?review the burn-in LV first}"
kubectl get fpvmhost "$WORKER" -w
```

Keep the node cordoned until Prepared. GPU preparation and storage release
Jobs use the host PID namespace. Only the protected release label authorizes
storage conversion. The release Job verifies the LV and
mount, unmounts without force, removes its fstab entry and empty mountpoint, overwrites the full
LV and reads it back before removal. It renames the empty VG to `fp_vm`.
The controller waits for OpenEBS to report capacity and consumes the release
label at preparation completion. An existing reservation blocks release.
A failed Job blocks qualification. Inspect its logs and resolve conflicts
before deleting only that failed preparation Job for a retry with the same
UUID. Do not change labels, tags or mounts during conversion. Removing a
label cannot undo an accepted wipe. This logical overwrite does not
sanitize SSD spare blocks or qualify a machine for customer reassignment.

### Reboots and withdrawal

After a reboot, the operator compares the hardware with the prior enrollment
and checks any reservation against the VM UID, node UID and profile. It uses
a temporary NoSchedule taint on an uncordoned worker while restoring the
same configuration. It leaves an administrator's cordon intact. It waits for
competing GPU DaemonSets and blocks on active workloads. Host processes get
two minutes to release devices. A failed Job can leave partial changes.
Inspect the Job and host before deleting the failed Job to retry.

```sh
kubectl label node "$WORKER" fairport.ai.node-restriction.kubernetes.io/vm-host-
```

Removal or `"false"` prevents new placements. Existing guests stay in place
and can be stopped or deleted. Release their reservations through the normal
VM lifecycle to finish withdrawal. The operator removes its qualification
labels and leaves VFIO, GPU exclusions, AppArmor and shared PCI mappings in
place. Restore host drivers in a separate maintenance window. Retire managed
workers before disabling discovery. The operator never drains, uncordons
or reboots a node.

## Inspect a worker

Existing `fairport.ai/vm-qualified` workers need no discovery label. To inspect
another worker without reserving it or changing its drivers, run these commands
after installing the chart.

```sh
kubectl label node "${WORKER:?set the Kubernetes node name}" compute.fairport.ai/discovery=true
kubectl get fpvmhost -w
kubectl get fpvmhost "$WORKER" -o yaml
```

Compare the PCI inventory against the worker's allocatable resources. Approve
only isolated devices through KubeVirt or a trusted device plugin. Match the
profile's GPU and fabric resource names and counts to those advertised by the
node. The scanner never binds a driver, edits KubeVirt or grants tenant access.
The separate KubeVirt chart's `fairport.io/vm` label can bind devices, so
do not use it for inspection.

After validating the worker, set `fairport.ai/vm-qualified` to the value selected
by its approved VMProfile. This is the scheduling boundary for dedicated VMs.
Remove the optional inspection label with `kubectl label node "$WORKER" compute.fairport.ai/discovery-`.
For CPU-only environments that disallow UID 0 containers, set
`fairport-vm-operator.discovery.enabled=false`. This disables automated preparation and
GPU discovery. Use only manually qualified CPU workers in that mode.

## Tenant RoCE networks

By default VMs have just the Cilium frontend. To enable the optional backend
set `fairport-vm-operator.rdmaVLANRange` to an inclusive range reserved for
this cluster across every switch. Start at a positive multiple of 20.
Keep the pool stable. Incomplete trailing blocks stay unused.

On each enrolled worker configure Multus, SR-IOV CNI and one isolated
VFIO Ethernet VF per port. Use the same physical order on all workers.
The device plugin must advertise exactly one of each resource from
`fairport.ai/be0a`, `fairport.ai/be0b` through `fairport.ai/be7b`.
Verify ACS, IOMMU groups, MTU 9000 and switch isolation before applying
the administrative label `fairport.ai.node-restriction.kubernetes.io/rdma=true`.
Keep physical functions on the host. Restrict Node, Pod, KubeVirt,
attachment and network object writes to the infrastructure operators.

Create a new VMTenant with `spec.rdma: true` and an approved accelerator
profile. The operator allocates the lowest available block with one atomic
TenantNetwork create. For every 20 IDs, plane A takes offsets
1–8 and plane B takes 11–18 in card order. The other IDs stay reserved.
VFs have spoof checking enabled and trust disabled.
Each guest requests all 16 resources directly. No injector webhook is needed.
Cloud-init matches each interface by MAC and configures separate IPv4 /24s
for the two planes. Reserve the corresponding subnets inside 10.128.0.0/12 for backend use. No backend gateway is installed.
Each tenant supports up to 254 guest addresses per port.

Use `kubectl get tenantnetworks` and `kubectl get vmtenant NAME -o yaml`
to inspect the allocation. Adding another VM to the same tenant keeps all
16 VLANs. Stopping or deleting individual guests keeps the reservation.
Delete the VMTenant explicitly after the guests are removed to release it.
Keep the network finalizer intact and fence unreachable hosts before
removing launcher pods. Verify the hardware VLAN, trust and spoof state
on each PF, positive and negative traffic tests, and GPUDirect on the fabric
before customer use. Cilium policies govern the frontend only.

## Install a disposable CPU guest

From the repository root, review the example files and select a qualified worker.
Guests can reach other guest endpoints in their own tenant namespace.
Set `spec.internetAccess: true` on VMTenant to allow public IPv4 egress.
The operator denies private, shared and link-local networks, nodes, the API
server and other tenants. Add any public management ranges to the optional
`spec.excludedCIDRs`. Keep guest labels and policy writes administrator-only.

The operator creates `fairport-frontend-deny` before checking the existing
`fairport-frontend` allow policy. Existing guests receive the additional policy
on reconciliation. Review both policies before changing tenant settings.
Verify Cilium enforcement and host exceptions before admitting workloads.

```sh
# Fresh cluster only. Provision the cpu-small worker first and use an isolated namespace.
helm upgrade --install fairport-vm-operator charts/fairport-vm-operator \
  -n fp-vm-system --create-namespace \
  -f charts/fairport-vm-operator/example-values.yaml \
  --set-string fairport-vm-operator.image="${OPERATOR_IMAGE:?set a trusted image reference}"

kubectl wait vmtenant/example-tenant --for=condition=Ready --timeout=2m
examples=apps/fairport-vm-operator/examples
```

Copy `examples/cloud-init.yaml` outside Git. Replace the placeholder with an SSH
public key. Point USER_DATA at the edited file, then create the immutable Secret.

```sh
kubectl -n example-tenant create secret generic userdata-default \
  --from-file=userdata="${USER_DATA:?set the edited cloud-init file}" --dry-run=client -o yaml | \
  kubectl patch --local -f - --type=merge -p '{"immutable":true}' -o yaml | kubectl create -f -
kubectl apply --validate=strict -f "$examples/vm.yaml"
kubectl -n example-tenant get fpvm -w
```

The umbrella chart leaves the release uninstalled. After publishing both
artifacts, the equivalent opt-in under the Fairport chart is:

```yaml
values:
  fairport-vm-operator:
    enabled: true
    fairport-vm-operator:
      enabled: true
```

Helm installs CRDs from `crds/` on initial install even if the standalone
controller is disabled. Starting with chart 0.6.1, enabled upgrades run a
pre-upgrade Job using the same operator image. Starting with 0.7.0 a
preceding hook installs the TenantNetwork CRD if missing and retains it
across upgrades. The `/manager upgrade-crds`
command dry-runs all packaged schemas against the API server before patching
them. It rejects version removal and changes made since validation.
Its separate service account can only get and patch
the named VM CRDs. A missing CRD or rejected patch blocks the upgrade.
Inspect the failure and retry after correcting it. Patches apply individually
and Helm rollback does not revert CRD changes. Review schema compatibility
before upgrading.

Finish deleting all managed VMs before disabling or uninstalling
the operator. Never remove an enrolled tenant's RoleBinding before cleanup.
Logical overwrite cannot sanitize remapped SSD blocks or backups. Host
administrators can access unlocked disks. No production hardware has been
qualified with this operator.
