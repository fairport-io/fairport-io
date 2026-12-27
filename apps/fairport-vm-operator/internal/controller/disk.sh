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
    close|wipe|erase)
        if [[ -b $target ]]; then
            mapped
            cryptsetup close "$name"
        fi
        ! dmsetup info "$name" 2>/dev/null || exit 1
        if [[ $1 != close ]]; then
            size=$(blockdev --getsize64 "$disk")
            [[ $size -gt 0 && $((size % 4194304)) == 0 ]]
            if [[ $1 == erase ]]; then
                # luksFormat reserves the first GiB for LUKS2 metadata and keyslots.
                [[ $size -gt 1073741824 ]]
                cryptsetup isLuks --type luks2 "$disk"
                check
                cryptsetup luksErase --batch-mode "$disk"
                size=1073741824
            fi
            dd if=/dev/zero of="$disk" bs=4M count=$((size / 4194304)) oflag=direct conv=notrunc,fsync status=none
            dd if="$disk" bs=4M count=$((size / 4194304)) iflag=direct status=none | cmp -n "$size" /dev/zero -
            if [[ $1 == erase ]]; then
                if cryptsetup open --type luks2 --test-passphrase --key-file "$key" "$disk"; then
                    exit 1
                else
                    [[ $? == 1 ]]
                fi
            fi
        fi
        ;;
    *) exit 2 ;;
esac
