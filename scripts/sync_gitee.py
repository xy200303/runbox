"""Mirror Runbox host packages from a published GitHub Release to Gitee."""

import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
from urllib.error import HTTPError
from urllib.parse import urlencode
from urllib.request import Request, urlopen


def installers(tag, directory):
    if not re.fullmatch(r"v\d+\.\d+\.\d+", tag):
        raise ValueError(f"Invalid release tag: {tag}")
    version = tag[1:]
    expected = {f"runbox-{version}-1.{arch}.rpm" for arch in ("aarch64", "x86_64")}
    for arch in ("amd64", "arm64"):
        expected.update(
            (
                f"runbox_{version}_{arch}.deb",
                f"runbox_{version}_darwin_{arch}.tar.gz",
                f"runbox_{version}_windows_{arch}.zip",
            )
        )
    sums = directory / "SHA256SUMS"
    files = [sums, directory / "install.sh", directory / "install.ps1"]
    for line in sums.read_text(encoding="utf-8").splitlines():
        digest, name = line.split()
        if name not in expected:
            raise ValueError(f"Unexpected or duplicate host package: {name}")
        expected.remove(name)
        path = directory / name
        if hashlib.sha256(path.read_bytes()).hexdigest() != digest:
            raise ValueError(f"Checksum mismatch: {name}")
        files.append(path)
    if expected:
        raise ValueError(f"Missing packages: {sorted(expected)}")
    return files


def api(url, payload=None):
    token = os.environ["GITEE_TOKEN"]
    if payload is None:
        req = Request(url + "?" + urlencode({"access_token": token}))
    else:
        body = json.dumps(dict(payload, access_token=token)).encode()
        req = Request(url, data=body, headers={"Content-Type": "application/json"})
    with urlopen(req, timeout=30) as response:
        return json.load(response)


def release_url(tag):
    base = f"https://gitee.com/api/v5/repos/{os.environ['GITEE_REPO']}/releases"
    try:
        release = api(f"{base}/tags/{tag}")
    except HTTPError as exc:
        if exc.code != 404:
            raise
        release = None
    # Gitee can also return HTTP 200 with JSON null for a tag without a release.
    if release is None:
        notes = (
            f"https://github.com/{os.environ['GITHUB_REPOSITORY']}/releases/tag/{tag}"
        )
        release = api(
            base,
            {
                "tag_name": tag,
                "name": f"Runbox {tag}",
                "target_commitish": tag,
                "body": f"Runbox {tag} 安装包与校验文件。\n\n[完整发布说明]({notes})",
            },
        )
    if release["tag_name"] != tag or release["target_commitish"] not in (
        tag,
        os.environ["GITHUB_SHA"],
    ):
        raise ValueError(f"Gitee release does not match the selected commit for {tag}")
    return f"{base}/{release['id']}/attach_files"


def upload(url, path):
    # Keep the token out of command-line arguments and send the file directly from disk.
    result = subprocess.run(
        [
            "curl",
            "-sS",
            "--connect-timeout",
            "20",
            "--max-time",
            "2400",
            "--fail-with-body",
            "-F",
            "access_token=<-",
            "-F",
            f"file=@{path}",
            url,
        ],
        input=os.environ["GITEE_TOKEN"].encode(),
        stdout=subprocess.PIPE,
    )
    if result.returncode:
        message = f"curl exit {result.returncode}"
        try:
            message = json.loads(result.stdout).get("message", message)
        except (ValueError, AttributeError):
            pass
        raise RuntimeError(f"Gitee upload failed for {path.name}: {message}")
    print(f"Uploaded {path.name}", flush=True)


def missing(url, files):
    existing = {item["name"]: item["size"] for item in api(url)}
    pending = []
    for path in files:
        size = path.stat().st_size
        if path.name not in existing:
            pending.append(path)
        elif existing[path.name] != size:
            raise ValueError(f"Gitee attachment size mismatch: {path.name}")
    return pending


def sync(tag, directory):
    files = installers(tag, directory)
    url = release_url(tag)
    pending = missing(url, files)
    if pending:
        with ThreadPoolExecutor(max_workers=3) as pool:
            list(pool.map(lambda path: upload(url, path), pending))
        remaining = missing(url, files)
        if remaining:
            raise RuntimeError(
                f"Missing Gitee attachments: {[path.name for path in remaining]}"
            )
    print(f"Gitee {tag}: {len(files)} installer files present, {len(pending)} added.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag")
    parser.add_argument("directory", type=Path)
    args = parser.parse_args()
    sync(args.tag, args.directory)
