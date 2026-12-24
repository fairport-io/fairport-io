#!/bin/sh
# Redirect all host paths into a disposable fixture in the chart test container.
set -eu
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
mkdir -p "$root"/proc "$root"/sys/kernel/security/apparmor "$root"/dev
cp worker/fp-virt "$root/"
sed -e "s|/etc/|$root/etc/|g;s|/sys/|$root/sys/|g;s|/var/lib/|$root/var/lib/|g;s|/proc/|$root/proc/|g;s|/dev/kvm|/dev/null|g" worker/prepare.sh >"$root/prepare.sh"
printf 'header\n' > "$root/proc/swaps"
echo 'fp-virt (enforce)' > "$root/sys/kernel/security/apparmor/profiles"
for cmd in vgs modprobe apparmor_parser; do printf "#!/bin/sh\nexit 0\n" >"$root/$cmd"; chmod +x "$root/$cmd"; done
export PATH="$root:$PATH"
config="$root/etc/rancher/rke2/config.yaml.d/95-fairport-vm.yaml"
prepare() { sh "$root/prepare.sh" "$@"; }
if prepare invalid/label cpu; then exit 1; fi
prepare small cpu
grep -qx 'nonroot-devices: true' "$config"
grep -q 'fairport.ai/vm-qualified=small' "$config"
if grep -q 'nvidia' "$config"; then exit 1; fi
if prepare small nvidia; then exit 1; fi
rm "$config"
prepare large vfio
grep -q 'gpu.deploy.driver=false' "$config"
if grep -q 'fairport.io/vm=' "$config"; then exit 1; fi
rm "$config"
prepare large nvidia
prepare large nvidia
grep -q 'fairport.io/vm=true' "$config"
mkdir -p "$root/var/lib/rancher/rke2/agent"
if prepare large nvidia; then exit 1; fi
