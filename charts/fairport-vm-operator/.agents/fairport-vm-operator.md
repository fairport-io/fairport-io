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
Generate updated schemas and limit Service permissions to enrolled namespaces.

The tenant-scoped binding provisioned the private Service on the pilot.

## Agent Plan for controller scheduling

Prefer control-plane nodes for the manager. Verify worker fallback, overrides
and unchanged discovery placement in the packaged chart.

Packaged chart tests passed. An upgrade render changed only the controller
affinity and tolerations. Explicit empty lists cleared both defaults.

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

## Agent Plan for StorageClass ownership

Default to creating the VM class with the operator. Keep rendering a
class owned by this release, reuse compatible external classes and fail
on incompatible settings. Exercise repeat upgrades and explicit opt-out.

Packaged tests and real Helm operations against a disposable Kubernetes
API passed. Two upgrades retained the class UID. External classes were
unchanged and a mismatched volume group was rejected.

## Agent Plan for named groups
Use explicit worker partition sizes and the os and data VG names. Only convert tagged data/data with existing release checks. Preserve fp_vm.

Offline image, chart, Go and conversion tests passed. Hardware boot and RAID failover remain unverified.

## Agent Plan for qualification recovery
Pin the patched operator release and verify the default and enabled builds.

Release build and test targets passed.

## Agent Plan for VM frontend isolation
Document mandatory private-network isolation and optional site restrictions.

Operator and platform chart builds and tests passed. No RBAC or schema change.

## Agent Plan for worker handoff
Pin the operator with ordered monitoring exclusions and host IPC for storage release. Verify both charts.

Go tests, vet, envtest, storage fixtures, and app and chart builds passed. Physical handoff remains unverified.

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
Use the packaged CRDs in a pre-upgrade Job with separate name-scoped permissions. Test disabled and enabled releases, schema migration, repeat upgrades and refusal on errors.

App and chart builds, unit tests, envtest and packaged upgrade checks passed. A disposable Helm release preserved a tenant across the schema change and retries. Invalid schema validation blocked all writes. Confirmed temporary permissions were removed.

Run the hook with the controller image and remove the separate kubectl image. Verify the packaged chart and repeat the isolated upgrade tests.

Chart tests verified the image override and command. Kubernetes events confirmed all three local upgrade Jobs ran the operator image. Temporary permissions and test resources were removed.

## Agent plan for GPU reboot recovery

Verify GPU preparation can reach host systemd after reboot without authorizing storage release. Keep CPU-only preparation isolated and check release pins.

Reproduced the regression before the fix. Unit tests, vet, envtest and all three builds and test targets passed. Physical reboot with the packaged release remains pending.

## Agent plan for encrypted imports

Write the full source image without initializing unused capacity on fresh encrypted disks. Verify image holes, release pins and guest filesystem growth.

Both chart builds and tests passed, including opt-in rendering. Verified the image and dependency pins match operator 0.6.3.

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
