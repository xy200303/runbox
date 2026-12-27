import hashlib
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from urllib.error import HTTPError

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

    @patch.dict(os.environ, GITEE_REPO="owner/runbox", GITHUB_REPOSITORY="org/runbox", GITHUB_SHA="a" * 40)
    def test_release_lookup(self):
        base = "https://gitee.com/api/v5/repos/owner/runbox/releases"
        tag = "v1.2.3"
        release = {"id": 42, "tag_name": tag, "target_commitish": tag}
        for missing in (None, HTTPError(base, 404, "Not Found", {}, None)):
            with self.subTest(missing=missing), patch.object(
                sync_gitee, "api", side_effect=[missing, release, release]
            ) as api:
                for _ in range(2):
                    self.assertEqual(sync_gitee.release_url(tag), f"{base}/42/attach_files")
                self.assertEqual(api.call_count, 3)
                self.assertEqual(api.call_args_list[1].args[1]["target_commitish"], tag)

        with patch.object(sync_gitee, "api", side_effect=HTTPError(base, 503, "Unavailable", {}, None)) as api:
            with self.assertRaises(HTTPError):
                sync_gitee.release_url(tag)
            api.assert_called_once()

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
