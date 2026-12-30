# Reproducing an encrypted guest

The pilot used a prepared host, local controller image, offline disk copy and
guest driver fixes. An operator restart on that host proves only the lifecycle
of that disk. A clean install still needs the steps below.

## Worker provisioning

For joined workers follow [operator preparation](README.md#prepare-a-joined-worker).
It requires a drained, cordoned worker and an administrator-approved VMProfile.
Do not combine it with the pre-join script or the NVIDIA binder.

### Legacy pre-join configuration

Run the packaged `worker/prepare.sh` from trusted PXE or first-boot automation
as root on an approved, idle Ubuntu worker with AppArmor ABI 4, before RKE2
creates its data directories. Use the files from the same reviewed chart
archive. The installer never runs from the controller or a tenant pod.

```sh
sh worker/prepare.sh cpu-small cpu
```

The first argument registers the approved `fairport.ai/vm-qualified` pool at initial
join. Passing it authorizes scheduling. Use separate CPU and GPU pools. The
second argument determines first-registration labels.

| Mode | Device ownership |
| --- | --- |
| `cpu` | No device binding or GPU Operator changes |
| `nvidia` | Excludes GPU Operator operands, driver and DRA components. Sets `fairport.io/vm=true` for the [KubeVirt NVIDIA binder](../kubevirt/README.md). This requests binding **every** supported GPU and switch on the host. |
| `vfio` | Same exclusions. Imaging handles binding, and the administrator supplies KubeVirt device mappings. No NVIDIA binder label. |

The script checks KVM, swap and the existing `fp_vm` VG, loads dm-crypt,
installs and checks the `fp-virt` AppArmor profile, and writes RKE2's
`95-fairport-vm.yaml` drop-in. It rejects conflicting destination files.
Provision the OS packages, disks and RKE2 separately. Keep later RKE2
drop-ins from replacing the node labels or disabling non-root device access.
Verify the final containerd setting and node labels before admitting guests.
Changing the script on a joined node does not reconcile registration labels.

## Cluster and tenant enrollment

Install the dependencies listed in the [chart guide](README.md#prerequisites).
Use [example-values.yaml](example-values.yaml) with the standalone release.
In the platform chart, place that file's contents under
`values.fairport-vm-operator` alongside the release-level `enabled: true`.
Keep the operator disabled globally unless deploying it.

- `createStorageClass` defaults to true. Helm creates a missing `fp-vm-lvm`,
  keeps managing its own class and reuses a compatible external class without
  claiming it. Incompatible settings fail the release. Helm needs permission
  to read StorageClasses. Offline rendering cannot see external classes.
  Set this to false before installation for externally managed manifests.
  Switching it off after Helm creates the class can delete the class.
- `profiles` and `tenants` map names to VMProfile and VMTenant specs. Only
  administrators may edit them. Use a fresh namespace name and wait for
  the tenant Ready condition before creating bootstrap Secrets or VMs.
  The controller creates the namespace and binds its existing ServiceAccount.
- Leave existing externally managed objects out of these maps. Never remove a
  tenant, profile, binding or class until its VMs and disk finalizers are gone.
  Enabled chart upgrades validate and patch existing VM CRDs before rollout.

## Remaining deployment checks

| Dependency | Required evidence |
| --- | --- |
| Firmware, isolation and CPU policy | Qualify BIOS, IOMMU groups, host resource margin and full PCI enumeration after cold boot. Select static CPU Manager only for dedicated placement. Verify any confidential mode separately. |
| Physical storage | Provision an exclusive thick VG on approved physical disks with the image pipeline. Check capacity for guest size plus 1 GiB. Never select a disk by guessing. The pilot's loop file and boot service are excluded. |
| GPU and fabric | Inspect `fpvmhost`, node allocatable counts and driver ownership after reboot. Match approved resource names and counts in `spec.accelerators`. For manually prepared workers using native KubeVirt PCI resources, configure the full allowlist in [KubeVirt values](../kubevirt/values.yaml). Review shared IDs with NICs. Never grant a NIC by model ID alone. Verify the binder supports the specific switch hardware. |
| Domain hooks | Enable HostDevices and, for aperture or interleave, Sidecar in the KubeVirt release. Restrict native VM, pod and ConfigMap writes to trusted admins. No manual CPU affinity adjustments. |
| Controller and credentials | Publish the release image and charts. Confirm a fresh pull without local image imports, deployment patches or extra Roles. Check etcd Secret encryption and backup access. Replace test SSH keys and use an immutable per-guest bootstrap Secret. |
| Guest image | Pin a tested QCOW2 URL and SHA-256. Bake matching GPU driver, configuration library, Fabric Manager and benchmark tools into the GPU image. The CPU example has no GPU stack. Verify all GPU links, services and NCCL after restart. |
| Legacy disks | Migrate offline and verify content. Track and retire plaintext rollback copies separately. The operator never imports or wipes those copies automatically. |
| Tenant readiness | Verify frontend isolation, SSH, disk cleanup and key removal. Keep unqualified RDMA and attestation-dependent workloads disabled. Validate performance against matched bare metal. |

## Pilot differences to retire

- BIOS ACS and CPU encryption settings required cold boots. One boot lost a
  PCI branch. Verify the complete device inventory after every firmware change.
  Track NIC firmware and link-mode changes separately from the guest lifecycle.
- Workers needed service restarts after live configuration changes. An early
  launch needed temporary CPU affinity adjustments. A later start used the
  operator's NUMA option with no manual pinning but logged transient timeouts.
- The pilot used manual VFIO bindings, a live KubeVirt allowlist, worker
  labels and file-backed storage. A worker reboot with physical LVM and the
  published driver configuration has not been tested.
- Replace the locally imported manager, pull policy and forced node selector
  with published chart settings. Verify CRDs and tenant permissions before
  retiring temporary RoleBindings. Retire any test SSH key on both ends
  and track the plaintext source disk until its approved disposal.

## Acceptance test still required

Reimage a disposable worker, install from published artifacts and provision a
fresh guest using only the approved values, bootstrap Secret and FairportVM.
Verify SSH, GPU topology and disk identity, stop to verify the mapping closes,
then start and verify data and key identity. Test reboot recovery with a stopped, reserved guest.
Confirm the reservation, disk and key remain unchanged after startup.
Destroy the disposable VM and verify wipe completion and release of the key,
claims and reservation. Any host SSH fix, live patch or local image import
means the unattended test failed.
