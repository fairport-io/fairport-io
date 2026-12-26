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

## Agent Plan for automated reimage
Use udev on the live installer, derive dracut identifiers from the installed
arrays, validate mirrored EFI and allow background initial synchronization.
Exercise the actual boot path on a disposable worker and test refusal paths.

Build and test targets passed, including both layout fixtures. Physical boot qualification is pending.

## Agent Plan for media sanitization
Bundle nvme-cli for explicit guard actions. Verify the executable in the image without accessing any hardware.

Tools build, nvme version and installer fixtures passed. No physical hardware was exercised.
