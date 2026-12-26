# tinkerbell-tools

A container to help with tinkerbell related actions like disk provisioning.

## Docs

https://github.com/tinkerbell/tinkerbell/blob/main/helm/tinkerbell/values.yaml

## Fresh worker OS

The provisioning action runs `worker-os install` and `worker-os finish` around
its chroot hooks. Use a trusted standalone Ubuntu amd64 UEFI cloud QCOW2 with
ext4 root, separate ext4 boot and an EFI system partition. HookOS must provide
loop partition scanning, ext4, vfat, device mapper and RAID1 for two disks.
Allow scratch space for the downloaded image and a sparse raw copy.

Only explicitly named whole disks without recognized signatures are eligible.
Verify identities and sanitize used media separately. Unsigned data can be lost.
A failed partial install needs inspection before retrying. EFI files are copied
to both disks at install time. Keep the secondary ESP in sync after bootloader
updates and test the firmware fallback path before relying on redundancy.
The image includes nvme-cli for explicit maintenance actions. The default installer never invokes NVMe sanitize.
