# openebs

Helm wrapper for [OpenEBS](https://openebs.io) to provide Kubernetes-native container-attached storage including local PV (LVM, ZFS, rawfile) and replicated storage via Mayastor.

HostPath and LVM LocalPV are enabled. RKE2 supplies the snapshot controller.
Existing HostPath claims stay on HostPath. LVM requires a separately prepared
volume group and StorageClass. Enabling the driver does not encrypt disks.
For non-root CDI imports into raw block volumes on RKE2, configure
`nonroot-devices: true` on the VM workers before provisioning.


