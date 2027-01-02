"""Regression checks for local cleanup and release metadata."""

from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from scripts import verify_release


class ProjectTests(unittest.TestCase):
    def test_clean_preserves_state(self):
        make = shutil.which("make") or shutil.which("mingw32-make")
        if not make or not shutil.which("rm"):
            self.skipTest("requires Make and a POSIX rm")
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            keep = [".runbox/workspaces/demo/input", "tmp.env", "output/log", "dist/backup/file",
                    "bin/other", "admin/assets/README.txt"]
            generated = ["bin/runboxd", "bin/runbox.exe", "output/server.out", "dist/packages/file",
                         "admin/assets/dist/index.html", "website/dist/index.html", "sdk/node/dist/index.js"]
            for name in keep + generated:
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(b"fixture")
            shutil.copyfile(verify_release.ROOT / "Makefile", root / "Makefile")
            subprocess.run([make, "clean", "VERSION=test", "EXE="], cwd=root, check=True,
                           stdout=subprocess.PIPE)
            for name in keep:
                self.assertEqual((root / name).read_bytes(), b"fixture", name)
            for name in generated:
                self.assertFalse((root / name).exists(), name)

    def test_release_rejects_stale_versions(self):
        version = verify_release.version_for_release()
        read = verify_release.content
        for target in ("go.mod", "README.md", "README.zh-CN.md"):
            with self.subTest(target=target):
                def stale(path):
                    value = read(path)
                    return value.replace(f"v{version}", "v0.0.0") if path == target else value

                with patch.object(verify_release, "content", stale):
                    with self.assertRaisesRegex(ValueError, target):
                        verify_release.version_for_release()
