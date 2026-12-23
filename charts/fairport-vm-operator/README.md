# Fairport VM operator

Opt-in pilot. See [the API, lifecycle and tests](../../apps/fairport-vm-operator/README.md).
Deploy only to an isolated, operator-managed cluster. Never grant customers
access to the operator namespace, Kubernetes credentials, CRDs, Jobs, PVs or
pod creation. The deployment runs unprivileged but can provision PVs and launch
privileged worker helpers. Treat its image and service account as administrator
assets. The tenant role includes access to Secrets in that namespace.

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
  `kubevirt.io/cpumanager=true`. On RKE2 set `nonroot-devices: true` on VM
  workers before starting the agent. Verify the generated containerd config
  has `device_ownership_from_security_context = true`.
  Helm never formats disks or labels nodes. The optional worker installer sets registration labels before first join.
- Verify the approved HTTPS image URL and SHA-256. Allow the importer to fetch
  the image. Use a trusted image reference available in the operator and tenant
  namespaces. The release image must exist before enabling this chart.

Before enabling GPU topology or domain hooks on an upgrade to 0.3, update
the VMProfile CRD from `crds/compute.fp.ai_vmprofiles.yaml` and upgrade the
operator chart. Check for the new fields with `kubectl explain vmprofile.spec.accelerators`.
Only grant the operator access to trusted tenant namespaces.

## Inspect a worker

Discovery is enabled with the operator. On an upgrade from 0.1, install the new
inventory CRD first. Helm skips new files under `crds/` on upgrade.

```sh
kubectl apply --server-side -f charts/fairport-vm-operator/crds/compute.fp.ai_fairportvmhosts.yaml
```

Existing `fp.ai/vm-qualified` workers need no discovery label. To inspect
another worker without reserving it or changing its drivers, run these commands
after installing the chart.

```sh
kubectl label node "${WORKER:?set the Kubernetes node name}" compute.fp.ai/discovery=true
kubectl get fpvmhost -w
kubectl get fpvmhost "$WORKER" -o yaml
```

Compare the PCI inventory against the worker's allocatable resources. Approve
only isolated devices through KubeVirt or a trusted device plugin. Match the
profile's GPU and fabric resource names and counts to those advertised by the
node. The scanner never binds a driver, edits KubeVirt or grants tenant access.
The separate KubeVirt chart's `fairport.io/vm` label can bind devices, so
do not use it for inspection.

After validating the worker, set `fp.ai/vm-qualified` to the value selected
by its approved VMProfile. This is the scheduling boundary for dedicated VMs.
Remove the optional inspection label with `kubectl label node "$WORKER" compute.fp.ai/discovery-`.
For CPU-only environments that disallow UID 0 containers, set
`fairport-vm-operator.discovery.enabled=false`. This removes discovery and
its additional GPU placement checks.

## Install a disposable CPU guest

From the repository root, review the example files and select a qualified worker.
The example is isolated from external guest traffic by default. To allow IPv4
internet egress, configure `spec.internetAccess: true` and the site's excluded
IPv4 ranges in `spec.excludedCIDRs` on VMTenant before the first VM. Review all
other policies and host exceptions. Changing an existing policy requires review.

```sh
# Fresh cluster only. Provision the cpu-small worker first and use an isolated namespace.
kubectl create namespace example-tenant
helm upgrade --install fairport-vm-operator charts/fairport-vm-operator \
  -n fp-vm-system --create-namespace \
  -f charts/fairport-vm-operator/example-values.yaml \
  --set-string fairport-vm-operator.image="${OPERATOR_IMAGE:?set a trusted image reference}"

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
controller is disabled. Review CRD changes and apply them separately before
upgrading. Finish deleting all managed VMs before disabling or uninstalling
the operator. Never remove an enrolled tenant's RoleBinding before cleanup.
Logical overwrite cannot sanitize remapped SSD blocks or backups. Host
administrators can access unlocked disks. No production hardware has been
qualified with this operator.
