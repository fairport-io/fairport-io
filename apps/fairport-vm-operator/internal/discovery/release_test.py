"""Run against temporary files and a synthetic volume only."""
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import release as r

UUID = "abcdef-1234-ABCD-efgh-4567-ijkl-mn8901"


class ReleaseTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.fstab = Path(tmp.name, "fstab")
        self.fstab.write_text("os / ext4 defaults 0 1\nUUID=fs /var/data ext4 defaults 0 2\n")
        self.mounts = Path(tmp.name, "mountinfo")
        self.mounts.write_text("1 0 253:1 / /var/data rw - ext4 /dev/dm-1 rw\n")
        self.real_rmdir = os.rmdir
        self.mountpoint = Path(tmp.name, "data")
        self.mountpoint.mkdir()
        self.tags = {"fairport_burnin"}
        self.group = "data"
        self.count = 1
        self.busy = self.fail_wipe = False
        self.calls = []
        for mock in [patch.object(r, "FSTAB", self.fstab), patch.object(r, "run", self.command),
                     patch.object(r, "pool", lambda: (self.group, self.tags.copy(), self.count)),
                     patch.object(r, "volume", self.volume), patch.object(r, "wipe", self.wipe),
                     patch.object(r, "Path", lambda path: self.mounts if path == "/proc/self/mountinfo" else None),
                     patch.object(os.path, "realpath", side_effect=lambda path: path),
                     patch.object(os, "rmdir", self.remove_mountpoint)]:
            mock.start()
            self.addCleanup(mock.stop)

    def remove_mountpoint(self, path):
        self.assertEqual(path, "/var/data")
        self.assertFalse(self.mounts.read_text())
        self.real_rmdir(self.mountpoint)

    def command(self, *args):
        self.calls.append(args[0])
        if args[0] == "blkid":
            return "fs" if args[2] == "UUID" else "ext4"
        if args[0] == "vgchange":
            self.tags.add(args[2])
        elif args[0] == "umount":
            self.assertEqual(args[1:], ("/var/data",))
            if self.busy:
                raise RuntimeError("busy")
            self.mounts.write_text("")
        elif args[0] == "dmsetup":
            return "0"
        elif args[0] == "lvremove":
            self.assertIn("fairport_verified", self.tags)
            self.assertEqual(args[-1], "/dev/data/data")
            self.count = 0
        elif args[0] == "vgrename":
            self.assertEqual(self.count, 0)
            self.assertEqual(args[1:], ("data", "fp_vm"))
            self.group = args[2]
        else:
            self.assertEqual(args[0], "systemctl")

    def volume(self, value):
        r.require(value == UUID, "wrong LV")
        return "253:1", 123

    def wipe(self, *args):
        self.assertFalse(self.mounts.read_text())
        self.assertNotIn("/var/data", self.fstab.read_text())
        self.calls.append("wipe")
        if self.fail_wipe:
            raise RuntimeError("readback")

    def test_retry(self):
        self.busy = True
        with self.assertRaisesRegex(RuntimeError, "busy"):
            r.convert(UUID)
        self.assertIn("/var/data", self.fstab.read_text())
        self.assertNotIn("wipe", self.calls)
        self.busy = False
        self.fail_wipe = True
        with self.assertRaisesRegex(RuntimeError, "readback"):
            r.convert(UUID)
        self.assertEqual(self.count, 1)
        self.assertNotIn("lvremove", self.calls)
        self.fail_wipe = False
        r.convert(UUID)
        r.convert(UUID)
        self.assertEqual(self.group, "fp_vm")
        self.assertEqual(self.fstab.read_text(), "os / ext4 defaults 0 1\n")
        self.assertEqual(self.calls.count("lvremove"), 1)

    def test_mount_guard(self):
        with patch.object(os.path, "realpath", return_value="/elsewhere"), self.assertRaises(RuntimeError):
            r.convert(UUID)
        original = self.mounts.read_text()
        self.mounts.write_text(original + "2 1 8:1 / /var/data/child rw - ext4 /dev/dm-2 rw\n")
        with self.assertRaises(RuntimeError):
            r.convert(UUID)
        self.assertNotIn("umount", self.calls)
        self.mounts.write_text(original)
        (self.mountpoint / "unexpected").touch()
        with self.assertRaises(OSError):
            r.convert(UUID)
        self.assertNotIn("wipe", self.calls)
        self.assertTrue((self.mountpoint / "unexpected").exists())

    def test_refusal(self):
        for bad in ("true", UUID[::-1]):
            with self.assertRaises(RuntimeError):
                r.convert(bad)
        self.count = 2
        with self.assertRaises(RuntimeError):
            r.convert(UUID)
        self.count = 1
        self.mounts.write_text(self.mounts.read_text().replace("/var/data", "/var"))
        with self.assertRaises(RuntimeError):
            r.convert(UUID)
        self.assertNotIn("umount", self.calls)
        self.assertNotIn("wipe", self.calls)


class PoolTest(unittest.TestCase):
    def test_ownership(self):
        data = dict(vg_name="data", vg_tags="fairport_burnin", vg_missing_pv_count=0, lv_count=1)
        with patch.object(r, "report", return_value=[data]) as report:
            self.assertEqual(r.pool(), ("data", {"fairport_burnin"}, 1))
            for rows in ([dict(data, vg_tags="")], [dict(data, vg_missing_pv_count=1)],
                         [dict(data, vg_name="os")], [data, dict(data, vg_name="fp_vm")]):
                report.return_value = rows
                with self.assertRaises(RuntimeError):
                    r.pool()


class WipeTest(unittest.TestCase):
    def test_wipe(self):
        with tempfile.NamedTemporaryFile() as f, patch.object(r, "DISK", f.name), patch.object(
                os, "posix_fadvise", create=True), patch.object(os, "POSIX_FADV_DONTNEED", 4, create=True):
            f.write(b"x" * (4 * 1024 * 1024))
            f.flush()
            length = f.tell()
            r.wipe("0:0", length)
            f.seek(0)
            self.assertEqual(f.read(), bytes(length))
            with patch.object(os, "read", return_value=b"bad"), self.assertRaises(RuntimeError):
                r.wipe("0:0", length)


if __name__ == "__main__":
    unittest.main()
