#!/bin/bash
set -euo pipefail
cd /work
curl -fsSL --proto '=https' --proto-redir '=https' --retry 3 "$URL" -o ubuntu.img
echo "$SHA256  ubuntu.img" | sha256sum --check
# Initialize the entire plaintext address space, including space beyond the image.
size=$(blockdev --getsize64 /dev/target)
[[ $size -eq $((GIB * 1024 * 1024 * 1024)) ]]
dd if=/dev/zero of=/dev/target bs=4M count=$((GIB * 256)) oflag=direct conv=fsync status=none
qemu-img convert -n -t none -f qcow2 -O raw -S 0 ubuntu.img /dev/target
