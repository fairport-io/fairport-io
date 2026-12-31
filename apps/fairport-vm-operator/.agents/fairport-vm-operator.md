# Fairport VM operator
Implement an opt-in, portable operator for encrypted KubeVirt guests. Keep customer
and site configuration outside the repository. Reserve hardware hooks for later.

## Agent Plan
- [x] Build typed profile, tenant and VM resources with a tested Go reconciler.
- [x] Package CRDs, controller and permissions in a standalone chart.
- [x] Wire a disabled release into the platform and verify existing defaults.
- [x] Document tests and hardware qualification remaining.

## Agent results
Local controller-runtime envtest passed the encrypted lifecycle state transitions
with simulated workload controllers. All three component builds and tests passed.
The CRDs and Deployment passed a Kubernetes server dry run. Physical storage,
networking and GPU passthrough still require a dedicated pilot worker.

## Agent Plan for guest SSH
Add opt-in private TCP/22 Services keyed to the VM UID. Exercise enable,
disable, deletion, and login with the controller stopped. Keep keys and
cluster configuration out of source. Allow a CPU-only unpinned test profile.

The CPU pilot booted Ubuntu on encrypted loop-backed storage. Guest SSH and
sudo worked. A fresh SSH session succeeded after the controller stopped.
An allowed tenant peer reached the Service. Dedicated storage and GPU
qualification remain outstanding.

## Agent Plan for portable host discovery

- Collect read-only PCI, IOMMU and RDMA inventory on qualified nodes without API credentials.
- Publish node-owned FairportVMHost status. Match fresh identity-bound reports against administrator-approved profiles and KubeVirt resources before GPU placement.
- Keep authorization, driver binding and tenant networking separate. Preserve CPU guests and cleanup.
- Test mixed hardware, spoofed or stale reports, replacement nodes, Helm opt-in and upgrade behavior.

## Portable discovery results

Scanner fixtures, device isolation and identity checks, a mock pod log API,
envtest lifecycle, go vet, packaged chart and umbrella checks passed.
The packaged scanner returned a report without network access, capabilities
or host mounts. Physical deployments still require driver and device
qualification. Upgrade the inventory CRD before upgrading an existing release.

## Agent Plan for operator startup

Remove the Secret encryption acknowledgment from Helm and manager startup.
Keep disk encryption, key handling and the operator opt-in unchanged. Test
a clean installation and upgrades with existing values.

The app and both chart builds and tests passed, including envtest and
go vet. Omitting the old flag or supplying either legacy value rendered
the same deployment. No changes to key generation or LUKS storage.

## Agent Plan for encrypted GPU guests

Use profile-controlled GPU topology and a fixed PCI aperture hook with the
existing encrypted volume lifecycle. Test shared CPU placement, whole-device
allocation, chart packaging and a stopped-disk migration with rollback.

App and chart builds and tests, go vet and envtest passed. A hardware pilot
booted an offline copy verified byte for byte, passed eight-GPU NCCL checks
and closed and reopened the LUKS mapping through the operator.

## Agent Plan for fresh clusters

Package opt-in storage, profiles and scoped tenant enrollment. Supply reusable
Ubuntu worker setup before RKE2 starts. Validate the storage binding mode,
test upgrade defaults and record remaining host and image dependencies.

App and both chart builds and tests, go vet and envtest passed. The lifecycle
suite also passed with rendered enrollment resources. Worker fixtures use
mock host tools. Fresh physical provisioning and reboot remain untested.

## Agent Plan for opt-in worker preparation

- [x] Limit preparation to approved idle workers and preserve existing installs.
- [x] Verify discovery, GPU exclusions, VFIO, PCI registration, AppArmor and non-root disk access without changing the runtime.
- [x] Test release artifacts and document physical qualification gaps.

Offline worker and lifecycle tests cover enrollment and device ownership.
A disposable containerd CRI test with ownership overrides off verified UID
107 read/write and QCOW2 conversion using the block device group. Physical
GPU rebinding, host AppArmor loading and a complete encrypted guest on a
fresh worker still need hardware qualification.

## Agent Plan for boolean enrollment

- [x] Match profiles, available hardware and OpenEBS storage without per-node profile labels.
- [x] Gate initial enrollment, withdrawal, GPU consumers and boot recovery with reservations.
- [x] Verify disabled upgrades, mixed hardware, active workloads and failure paths.

Simulated workers passed profile ambiguity, capacity, exclusion, reboot with
an existing reservation, disk-helper ownership and withdrawal tests. Live
reboot, GPU handoff and encrypted guest recovery remain unqualified.

## Agent Plan for confidential CPU launches

Add opt-in Auto, TDX and SEV-SNP to the guest API and generated CRD.
Require a matching KubeVirt capability and launch configuration. Test
selection, drift and unchanged default guests. Attestation is separate.

Go unit tests, vet, envtest, app and chart builds and tests passed.
Guest attestation and confidential accelerator operation remain unverified.

## Agent Plan for administrative enrollment and API naming

Remove the separate preparation setting. Require the protected node label
and retain idle checks and the manual CPU-only discovery opt-out. Regenerate
the compute.fairport.ai API, manifests and RBAC. Refuse Helm upgrades across
API groups while the earlier API is served. Verify both render modes and
the simulated encrypted lifecycle.

Go tests, vet, envtest, all three build and test targets and the Helm
legacy API refusal passed. Live API migration remains separate.

## Agent Plan for post-burn-in storage
Require an explicit, protected release of a single provisioned LV on a drained,
unreserved worker. Verify ownership and mounts, wipe and verify before removal,
then expose the pool to the existing OpenEBS class. Test fail-closed retries,
controller scheduling and host steps offline. No live conversion.

Release uses the protected LV UUID label and a single worker preparation Job.
Offline tests cover busy devices, wrong identities, wipe verification, interrupted
conversion, reservation refusal, capacity refresh, label consumption and reboot.
Go unit tests, vet, envtest, chart and app builds and tests passed. No physical
worker conversion or live rollout was attempted.

## Agent Plan for the customer mount
Match only the direct /var/data mount. Reject aliases, unrelated and nested mounts,
preserve the parent and remove only an empty mountpoint after unmount. Test retries.

Release fixtures, Go tests, vet, envtest and all three builds and tests passed. No physical conversion.

## Agent Plan for named groups
Use explicit worker partition sizes and the os and data VG names. Only convert tagged data/data with existing release checks. Preserve fp_vm.

Offline image, chart, Go and conversion tests passed. Hardware boot and RAID failover remain unverified.

## Agent Plan for qualification recovery
Restore a missing pool label only after worker and profile checks pass.
Test persisted recovery, repeat reconciliation, conflicts and ambiguity.

The regression reproduced PoolConflict before the fix. Go tests, vet, envtest,
and builds and tests for the app and both charts passed. No live rollout.

## Agent Plan for VM frontend isolation
Preserve the same-namespace guest allow policy. Add explicit egress denies
for private networks, other tenants and infrastructure. Make additional site
exclusions optional. Test default isolation, opt-in internet and upgrade safety.

Unit tests, vet, envtest and all three builds and tests passed. Disposable
Cilium endpoints verified deny precedence and opt-in egress. An Ubuntu guest
using the rendered policies reached guest-labelled peers across nodes and
public HTTPS. Cilium reported drops for management, node, API and cross-tenant
traffic. This exercised the policies without deploying a new controller.

## Agent Plan for GPU guest bootstrap
Provide key-only Ubuntu 24.04 B300 cloud-init with matching driver and fabric
packages, Docker and NVIDIA Container Toolkit. Test inside a disposable guest
without host edits, marketplace registration or public inbound access.

The guest test exposed a Fabric Manager package startup race and missing
bridge modules on the next cloud kernel. Install the generic kernel and
load the drivers before installing Fabric Manager. Verified eight CUDA
contexts, NV18 topology, container visibility and a repeat bootstrap on
a disposable guest. The original run needed intervention. No marketplace
software, credentials or inbound access are included.

## Agent Plan for worker handoff
Ensure host LVM and udev share IPC. Order DRA consumer and driver exclusions
without disturbing busy workers. Test eligibility and retries.

Go tests, vet, envtest, storage fixtures, and app and chart builds passed. Physical handoff remains unverified.

## Agent Plan for recovery after boot
Stop only known host monitoring, fabric and persistence services on a drained
GPU worker before VFIO. Fail if compute is active. Preserve the device busy
check and service enablement policy. Exercise with mocked host tools.

Mocked monitoring, compute refusal, Go tests, vet, integration and container tests passed. Hardware test pending.

## Agent Plan for bounded sanitization history
Record verified LV wipes before storage release. Test retry, retention and failure behavior and scope ConfigMap writes to the operator namespace.

Operator unit tests, vet, envtest lifecycle and both chart builds and tests passed. No live storage was touched.

## Agent Plan for encrypted disk retirement
Verify disk and key before erasing LUKS metadata. Preserve full overwrite for incomplete imports, fail closed on errors and test cleanup ordering and packaging.

Go vet, unit tests, envtest and all three build and test targets passed. A disposable LUKS2 file rejected a wrong key and UUID, lost its header and retained a marker in the payload. Full overwrite fallback passed. No production rollout or physical sanitization claim.

## Agent plan for VMTenant enrollment
Create a dedicated namespace and scoped operator binding per tenant. Publish readiness, refuse unrelated namespaces, retain access through VM finalization, and test retries and upgrades. Keep shared namespaces and service accounts intact.

Unit tests, vet, envtest and all three build/test targets passed. A disposable API server verified enrollment and retirement using the rendered service account permissions. No live rollout.

## Agent plan for CRD upgrades

Add a one-shot upgrade-crds command to the operator image. Validate all packaged schemas with server dry runs and reuse the validated patches with resource version checks. Test refusal and retry without controller permissions.

Unit tests, vet, envtest and the image build passed. A temporary Helm release used the operator binary for invalid, successful and repeated upgrades. The fixture tenant retained its UID and profile list.

## Agent plan for GPU reboot recovery

Verify GPU preparation can reach host systemd after reboot without authorizing storage release. Keep CPU-only preparation isolated and check release pins.

Reproduced the regression before the fix. Unit tests, vet, envtest and all three builds and test targets passed. Physical reboot with the packaged release remains pending.

## Agent plan for encrypted imports

Write the full source image without initializing unused capacity on fresh encrypted disks. Verify image holes, release pins and guest filesystem growth.

Go tests, vet, envtest and all three builds and test targets passed. QEMU wrote image holes and preserved a marker beyond the image. Two disposable imports used the exact candidate script with the previous controller. Both grew the root filesystem on reused extents with distinct keys and passed guest, isolation and verified erasure checks. The new release has not been deployed.

## Agent plan for tenant RoCE rails

Allocate 16 distinct VLANs atomically per opted-in tenant. Use independent VFIO
resources per port and tenant-scoped Multus definitions. Verify lifecycle,
collision handling, VF isolation and unchanged frontend-only guests. Check
generated schemas, operator tests and release packaging.

Operator tests, envtest, vet and all three build and test targets passed.
The live candidate allocated independent blocks, reclaimed a free block
and kept the original allocation when adding a second guest. Verified
hardware tags, spoof checks, trust settings and jumbo isolation on the test
fabric. No paired GPU workload ran after handoff. The packaged upgrade
remains to be rolled out.
