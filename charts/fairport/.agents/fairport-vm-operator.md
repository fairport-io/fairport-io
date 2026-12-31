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

## Agent Plan for controller scheduling

Pin the scheduling update and verify the operator stays opt-in.

The platform build and release enablement tests passed.

## Agent Plan for encrypted GPU guests

Use profile-controlled GPU topology and a fixed PCI aperture hook with the
existing encrypted volume lifecycle. Test shared CPU placement, whole-device
allocation, chart packaging and a stopped-disk migration with rollback.

App and chart builds and tests, go vet and envtest passed. A hardware pilot
booted an offline copy verified byte for byte, passed eight-GPU NCCL checks
and closed and reopened the LUKS mapping through the operator.

## Agent Plan for release version

Preserve the released monitoring update and give the GPU operator upgrade
its own platform version. Verify the packaged release and enablement test.

The 1.1.16 platform build and release enablement checks passed.

## Agent Plan for opt-in worker preparation

- [x] Limit preparation to approved idle workers and preserve existing installs.
- [x] Verify discovery, GPU exclusions, VFIO, PCI registration, AppArmor and non-root disk access without changing the runtime.
- [x] Test release artifacts and document physical qualification gaps.

Offline worker and lifecycle tests cover enrollment and device ownership.
A disposable containerd CRI test with ownership overrides off verified UID
107 read/write and QCOW2 conversion using the block device group. Physical
GPU rebinding, host AppArmor loading and a complete encrypted guest on a
fresh worker still need hardware qualification.

## Agent Plan for qualification recovery
Pin the patched operator release and verify the default and enabled builds.

Release build and test targets passed.

## Agent Plan for VM frontend isolation
Pin the VM chart at 0.5.4 and keep operator opt-in unchanged in 1.1.22.

Both chart build and test targets passed.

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
Pin the operator chart with automatic CRD upgrades and verify the platform package remains opt-in.

Platform build and opt-in tests passed with operator chart and image 0.6.1.

## Agent plan for worker recovery

Pin the KubeVirt chart that lets virt-handler start during VM worker recovery. Verify the platform package keeps virtualization opt-in.

The platform build and opt-in checks passed with KubeVirt chart 1.9.2. Upstream images are unchanged.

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
