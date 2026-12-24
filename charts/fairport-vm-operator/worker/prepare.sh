#!/bin/sh
# Run from trusted provisioning on a fresh Ubuntu worker before RKE2 registration.
set -eu
cd "$(dirname "$0")"
fail() { echo "$*" >&2; exit 1; }
[ "$(id -u)" = 0 ] || fail "Run as root"
[ "$#" = 2 ] || fail "Usage: prepare.sh POOL cpu|vfio|nvidia"
case "$2" in cpu|vfio|nvidia) ;; *) fail "Unknown worker mode" ;; esac
case "$1" in ""|*[!a-zA-Z0-9_.-]*|[_.-]*|*[_.-]) fail "Invalid VM pool" ;; esac
[ "${#1}" -le 63 ] || fail "Invalid VM pool"
[ ! -e /var/lib/rancher/rke2/agent ] && [ ! -e /var/lib/rancher/rke2/server ] || fail "Existing RKE2 data"
[ -c /dev/kvm ] || fail "KVM unavailable"
[ "$(wc -l </proc/swaps)" -eq 1 ] || fail "Disable swap before enrollment"
vgs fp_vm >/dev/null || fail "Provision the dedicated fp_vm volume group first"
modprobe dm_crypt
apparmor_parser -Q -T fp-virt
config=/etc/rancher/rke2/config.yaml.d/95-fairport-vm.yaml
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
{
  echo 'nonroot-devices: true'
  echo 'node-label+:'
  echo "  - fairport.ai/vm-qualified=$1"
  if [ "$2" != cpu ]; then
    for component in operands driver dcgm-dra dcgm-exporter-dra dra-driver dra-validator; do
      echo "  - nvidia.com/gpu.deploy.$component=false"
    done
  fi
  if [ "$2" = nvidia ]; then echo '  - fairport.io/vm=true'; fi
} >"$tmp"
for file in /etc/apparmor.d/fp-virt "$config"; do
  src=fp-virt
  if [ "$file" = "$config" ]; then src=$tmp; fi
  [ ! -e "$file" ] || cmp -s "$src" "$file" || fail "Conflicting $file"
done
install -D -m 0644 fp-virt /etc/apparmor.d/fp-virt
apparmor_parser -r /etc/apparmor.d/fp-virt
grep -Fx 'fp-virt (enforce)' /sys/kernel/security/apparmor/profiles >/dev/null
install -D -m 0644 "$tmp" "$config"
