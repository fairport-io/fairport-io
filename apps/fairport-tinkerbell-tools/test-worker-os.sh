#!/bin/bash
source "${1:-./worker-os}"
# No external disk utilities may run in this fixture.
PATH=/nonexistent
block() { return 0; }
readlink() { echo "/dev/${2##*/}"; }
lsblk() { if [[ $3 == TYPE ]]; then echo disk; fi; }
blockdev() { if [[ $1 == --getro ]]; then echo 0; else echo 960000000000; fi; }
wipefs() { echo "${signature:-}"; }
vgs() { :; }
sgdisk() { echo "sgdisk $*"; }
partprobe() { :; }
mdadm() { echo "mdadm $*"; }
vgcreate() { echo "vgcreate $*"; }
lvcreate() { echo "lvcreate $*"; }
FP_EFI_MIB=1024 FP_BOOT_MIB=3072 FP_ROOT_MIB=102400 FP_VAR_PERCENT=95
a=/dev/disk/by-id/nvme0n1
b=/dev/disk/by-id/nvme1n1
if (validate "$a" "$a"); then exit 1; fi
if (signature=gpt; validate "$a"); then exit 1; fi
validate "$a"
single=$(partition)
[[ $single == *"os /dev/nvme0n1p3"* && $single != *mdadm* ]]
validate "$a" "$b"
mirror=$(partition)
[[ $mirror == *"os /dev/md/fpos"* && $mirror == *"/dev/nvme0n1p2 /dev/nvme1n1p2"* && $mirror == *"/dev/nvme0n1p3 /dev/nvme1n1p3"* ]]
for result in "$single" "$mirror"; do
  [[ $result == *"+1024M"* && $result == *"+3072M"* ]]
  [[ $result == *"-L 102400M -n root os"* && $result == *"-l 95%FREE -n var os"* ]]
done
