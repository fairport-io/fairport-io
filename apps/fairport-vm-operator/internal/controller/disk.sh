#!/bin/bash
# Only the operator's storage pod can see "$disk", host devices and this key.
set -euo pipefail
disk=/dev/fp_vm/$PV
key=/key/passphrase
name=fp-$UUID
target=/dev/mapper/$name
read -r major minor < <(stat -Lc '%t %T' "$disk")
dev=$((16#$major)):$((16#$minor))
[[ -b "$disk" && $(cat /sys/dev/block/$dev/dm/name) == "fp_vm-${PV//-/--}" ]]
check() {
    [[ $(cryptsetup luksUUID "$disk") == "$UUID" ]]
    cryptsetup open --test-passphrase --key-file "$key" "$disk"
}
mapped() {
    [[ -b $target && $(dmsetup info -c --noheadings -o uuid "$name") == "CRYPT-LUKS2-${UUID//-/}-$name" ]]
    read -r a b < <(stat -Lc '%t %T' "$target")
    [[ $(cat /sys/dev/block/$((16#$a)):$((16#$b))/slaves/*/dev) == "$dev" ]]
}
case "$1" in
    format)
        # A previous attempt or foreign header must never be reformatted on retry.
        ! cryptsetup isLuks "$disk" || exit 1
        cryptsetup luksFormat --batch-mode --type luks2 --uuid "$UUID" --offset 2097152 \
            --key-file "$key" "$disk"
        check
        ;;
    open)
        check
        if [[ ! -b $target ]]; then
            cryptsetup open --key-file "$key" "$disk" "$name"
        fi
        mapped
        touch /tmp/ready
        exec sleep infinity
        ;;
    close|wipe)
        if [[ -b $target ]]; then
            mapped
            cryptsetup close "$name"
        fi
        ! dmsetup info "$name" 2>/dev/null || exit 1
        if [[ $1 == wipe ]]; then
            # Overwrite the entire allocated LV, including both LUKS headers.
            size=$(blockdev --getsize64 "$disk")
            [[ $size -gt 0 && $((size % 4194304)) == 0 ]]
            dd if=/dev/zero of="$disk" bs=4M count=$((size / 4194304)) oflag=direct conv=fsync status=none
            dd if="$disk" bs=4M iflag=direct status=none | cmp -n "$size" /dev/zero -
        fi
        ;;
    *) exit 2 ;;
esac
