## Objective
Opt-in fresh worker OS layout. Preserve the legacy image path for all other hosts.

## Agent Plan
Use explicitly selected blank OS devices. Mirror boot and LVM on two disks,
support one disk, keep independent EFI loaders, size root at 100 GiB and var
at 95% of remaining extents. Validate the boot chain before reboot. Exercise
the installer with offline fixtures and render the chart. No live disk writes.

## Checks
Offline single-disk and mirror simulations, image build and chart tests passed.
No live disks or firmware tested. Require a disposable UEFI boot test before rollout.

## Agent Plan for named groups
Use explicit worker partition sizes and the os and data VG names. Only convert tagged data/data with existing release checks. Preserve fp_vm.

Offline image, chart, Go and conversion tests passed. Hardware boot and RAID failover remain unverified.

## Agent Plan for mirrored workers
Pin the updated worker installer and test the chart release. Preserve cache and legacy installer defaults.

Build and test targets passed, including both layout fixtures. Physical boot qualification is pending.

## Agent Plan for NUMA-capable HookOS
Offer the official x86 EFI variant alongside the default files. Check the archive digest, preserve existing cache defaults, and test both rendered modes. Select the variant through individual Tinkerbell Hardware records.

The optional cache validates the upstream release archive and only installs the two named alternate files. The chart build and tests passed with the default and opt-in values. A read-only Tinkerbell agent workflow completed on the alternate x86 EFI build. This does not qualify a destructive installation.

## Agent Plan for heterogeneous hosts
Cache all three upstream archives through HOOK_OS_RELEASES with verified digests. Preserve public boot defaults and custom release lists. Test rendered filenames and checksums.

Chart build and tests passed. Verified all three archive digests against upstream release metadata. No live deployments.
