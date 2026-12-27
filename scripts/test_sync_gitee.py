import hashlib
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts import sync_gitee


class MirrorTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.folder = Path(tmp.name)
        self.packages = [
            "runbox-1.2.3-1.aarch64.rpm",
            "runbox-1.2.3-1.x86_64.rpm",
            "runbox_1.2.3_amd64.deb",
            "runbox_1.2.3_arm64.deb",
            "runbox_1.2.3_darwin_amd64.tar.gz",
            "runbox_1.2.3_darwin_arm64.tar.gz",
            "runbox_1.2.3_windows_amd64.zip",
            "runbox_1.2.3_windows_arm64.zip",
        ]
        for name in self.packages + [
            "install.sh",
            "install.ps1",
            "runbox_benchmark_sources.zip",
        ]:
            (self.folder / name).write_bytes(b"test")
        digest = hashlib.sha256(b"test").hexdigest()
        self.sums = self.folder / "SHA256SUMS"
        self.sums.write_text("".join(f"{digest}  {name}\n" for name in self.packages))

    def test_partial_release_and_retry(self):
        remote = [{"name": self.packages[0], "size": 4}]

        def upload(url, path):
            remote.append({"name": path.name, "size": path.stat().st_size})

        with (
            patch.object(sync_gitee, "release_url", return_value="test"),
            patch.object(sync_gitee, "api", return_value=remote),
            patch.object(sync_gitee, "upload", side_effect=upload) as send,
        ):
            sync_gitee.sync("v1.2.3", self.folder)
            sync_gitee.sync("v1.2.3", self.folder)
            self.assertEqual(send.call_count, 10)
            self.assertCountEqual(
                [item["name"] for item in remote],
                self.packages + ["install.sh", "install.ps1", "SHA256SUMS"],
            )
            remote[0]["size"] = 1
            with self.assertRaisesRegex(ValueError, "size mismatch"):
                sync_gitee.sync("v1.2.3", self.folder)

    def test_exclude_unexpected_files_and_reject_corruption(self):
        with patch.object(sync_gitee, "release_url") as release:
            (self.folder / self.packages[0]).write_bytes(b"corrupt")
            with self.assertRaisesRegex(ValueError, "Checksum mismatch"):
                sync_gitee.sync("v1.2.3", self.folder)
            self.sums.write_text("abcd  runbox_benchmark_sources.zip\n")
            with self.assertRaisesRegex(ValueError, "Unexpected"):
                sync_gitee.sync("v1.2.3", self.folder)
            release.assert_not_called()
