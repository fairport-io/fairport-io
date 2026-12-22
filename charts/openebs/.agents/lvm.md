# LVM LocalPV

## Agent Plan

Use the stable OpenEBS bundle with the standalone snapshot controller
switch. Keep HostPath enabled and avoid installing a second controller
alongside RKE2. Test the driver and check both chart renders.

## Agent Implementation Details

The pinned 4.4.0 bundle uses LVM 1.8.0 which unconditionally deploys a
snapshot controller. OpenEBS 4.6.2 includes LVM 1.10.1 with a native switch.
The HostPath StorageClass rendered identically. Raw block provisioning,
expansion, persistence and deletion passed on disposable storage.
