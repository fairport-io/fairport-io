"""Run in the drained worker's mount namespace. Never accept a caller-supplied path."""
import fcntl
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import tempfile

DISK = "/dev/fp_data/data"
FSTAB = Path("/etc/fstab")


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def run(*cmd):
    return subprocess.check_output(cmd, stdin=subprocess.DEVNULL, text=True).strip()


def report(tool, fields):
    return json.loads(run(tool, *(["-a"] if tool == "lvs" else []), "--reportformat", "json", "--units", "b", "--nosuffix",
                          "-o", fields))["report"][0][tool[:-1]]


def pool():
    matches = [v for v in report("vgs", "vg_name,vg_tags,vg_missing_pv_count,lv_count")
               if v["vg_name"] in ("fp_data", "fp_vm")]
    require(len(matches) == 1 and int(matches[0]["vg_missing_pv_count"]) == 0, "Missing or conflicting pool")
    group = matches[0]
    tags = set(group["vg_tags"].split(","))
    require("fairport_burnin" in tags, "Not a provisioned burn-in pool")
    return group["vg_name"], tags, int(group["lv_count"])


def volume(release):
    rows = [v for v in report("lvs", "vg_name,lv_name,lv_uuid,lv_attr,lv_size,lv_kernel_major,lv_kernel_minor")
            if v["vg_name"] == "fp_data"]
    require(len(rows) == 1, "Unexpected logical volumes")
    lv = rows[0]
    require(lv["lv_name"] == "data" and lv["lv_uuid"] == release and lv["lv_attr"].startswith("-wi-a"),
            "Burn-in LV identity or type mismatch")
    dev = os.stat(DISK)
    device = f'{lv["lv_kernel_major"]}:{lv["lv_kernel_minor"]}'
    require(stat.S_ISBLK(dev.st_mode) and device == f"{os.major(dev.st_rdev)}:{os.minor(dev.st_rdev)}",
            "Unexpected block device")
    require(not list(Path("/sys/dev/block", device, "holders").iterdir()), "Device has holders")
    return device, int(lv["lv_size"])


def wipe(device, length):
    # An exclusive block open fails for other mounts, including other mount namespaces.
    fd = os.open(DISK, os.O_RDWR | os.O_EXCL)
    try:
        dev = os.fstat(fd).st_rdev
        zeros = bytes(4 * 1024 * 1024)
        require(device == f"{os.major(dev)}:{os.minor(dev)}" and length > 0 and length % len(zeros) == 0
                and os.lseek(fd, 0, os.SEEK_END) == length, "Device changed before wipe")
        os.lseek(fd, 0, os.SEEK_SET)
        for _ in range(length // len(zeros)):
            require(os.write(fd, zeros) == len(zeros), "Short burn-in wipe")
        os.fsync(fd)
        os.posix_fadvise(fd, 0, length, os.POSIX_FADV_DONTNEED)
        os.lseek(fd, 0, os.SEEK_SET)
        for _ in range(length // len(zeros)):
            require(os.read(fd, len(zeros)) == zeros, "Burn-in wipe verification failed")
    finally:
        os.close(fd)


def detach(release, marker, started, device):
    require(os.path.realpath("/var/data") == "/var/data", "Refusing a redirected mountpoint")
    lines = FSTAB.read_text().splitlines(keepends=True)
    entries = [line for line in lines if not line.lstrip().startswith("#") and line.split()[1:2] == ["/var/data"]]
    mounts = [line.split() for line in Path("/proc/self/mountinfo").read_text().splitlines()]
    consumers = [m for m in mounts if m[2] == device or m[4] == "/var/data" or m[4].startswith("/var/data/")]
    if consumers or entries or not started:
        uuid = run("blkid", "-s", "UUID", "-o", "value", DISK)
        require(uuid and len(entries) == 1 and entries[0].split() ==
                ["UUID="+uuid, "/var/data", "ext4", "defaults", "0", "2"], "Unexpected /var/data fstab")
        require(run("blkid", "-s", "TYPE", "-o", "value", DISK) == "ext4", "Unexpected filesystem")
        if consumers or not started:
            require(len(consumers) == 1 and consumers[0][2:5] == [device, "/", "/var/data"],
                    "Unexpected mount or bind mount")
        if not started:
            run("vgchange", "--addtag", marker, "fp_data")
        if consumers:
            run("umount", "/var/data")  # No lazy or forced unmount. Busy files stop conversion.
        with tempfile.NamedTemporaryFile(mode="w", dir=FSTAB.parent, delete=False) as tmp:
            tmp.writelines(line for line in lines if line != entries[0])
            tmp.flush()
            shutil.copystat(FSTAB, tmp.name)
            os.fsync(tmp.fileno())
        require(FSTAB.read_text().splitlines(keepends=True) == lines, "fstab changed during conversion")
        os.replace(tmp.name, FSTAB)
        directory = os.open(FSTAB.parent, os.O_RDONLY | os.O_DIRECTORY)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    run("systemctl", "daemon-reload")
    # Do not leave a writable fallback on the OS filesystem. Never recurse.
    try:
        os.rmdir("/var/data")
    except FileNotFoundError:
        if not started:
            raise
    require(volume(release)[0] == device and run("dmsetup", "info", "-c", "--noheadings", "-o", "open", DISK) == "0",
            "Device still in use")


def convert(release):
    require(re.fullmatch(r"[A-Za-z0-9]{6}(?:-[A-Za-z0-9]{4}){5}-[A-Za-z0-9]{6}", release),
            "Invalid release UUID")
    marker = "release_" + release
    group, tags, count = pool()
    require(not any(t.startswith("release_") and t != marker for t in tags), "Different release in progress")
    if group == "fp_vm":
        require({marker, "fairport_verified", "fairport_vm"} <= tags and count == 0, "Unrelated or occupied VM pool")
        return
    if count:
        require(count == 1 and "fairport_vm" not in tags, "Unexpected volumes")
        device, length = volume(release)
        detach(release, marker, marker in tags, device)
        wipe(device, length)
        require(volume(release) == (device, length), "LV changed during wipe")
        if "fairport_verified" not in tags:
            run("vgchange", "--addtag", "fairport_verified", "fp_data")
            tags.add("fairport_verified")
        run("lvremove", "--yes", DISK)
    require("fairport_verified" in tags and pool() == ("fp_data", tags | {marker}, 0), "Missing release marker or unexpected LV")
    if "fairport_vm" not in tags:
        run("vgchange", "--addtag", "fairport_vm", "fp_data")
    run("vgrename", "fp_data", "fp_vm")
    require(pool() == ("fp_vm", tags | {marker, "fairport_vm"}, 0), "VM pool not ready")


if __name__ == "__main__":
    with FSTAB.open() as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        convert(sys.argv[1])
