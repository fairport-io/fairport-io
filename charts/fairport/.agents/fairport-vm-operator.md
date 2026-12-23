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
