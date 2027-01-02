"""Validate the version shared by the service, clients, admin and docs."""

import argparse
import json
from pathlib import Path
import re
import tomllib

ROOT = Path(__file__).resolve().parents[1]


def content(path):
    return (ROOT / path).read_text(encoding="utf-8")


def match(path, pattern):
    found = re.search(pattern, content(path), re.MULTILINE)
    if not found:
        raise ValueError(f"missing version in {path}")
    return found.group(1)


def version_for_release(tag=None):
    version = match("sdk/go/runbox/doc.go", r'^\s*SDKVersion = "([^"]+)"$')
    if not re.fullmatch(r"\d+\.\d+\.\d+", version):
        raise ValueError(f"invalid Go version {version!r}")
    checks = {
        "go.mod": match("go.mod", r"^\s*github\.com/xy200303/runbox/sdk/go v(\S+)$"),
        "sdk/python/pyproject.toml": tomllib.loads(content("sdk/python/pyproject.toml"))["project"]["version"],
        "sdk/python/src/runbox/_version.py": match("sdk/python/src/runbox/_version.py", r'^__version__ = "([^"]+)"$'),
        "sdk/node/src/http.ts": match("sdk/node/src/http.ts", r"^export const VERSION = '([^']+)'$"),
        "website/src/site.ts": match("website/src/site.ts", r"^export const version = '([^']+)'$"),
        "deploy/install.sh": match("deploy/install.sh", r'^DEFAULT_VERSION="v([^"]+)"$'),
        "deploy/install.ps1": match("deploy/install.ps1", r'^\$DefaultVersion = "v([^"]+)"$'),
        "CHANGELOG.md": match("CHANGELOG.md", r"^## (\d+\.\d+\.\d+)(?:\s|$)"),
    }
    for readme in ("README.md", "README.zh-CN.md"):
        for suffix in ("-minimal", "-toolbox", ""):
            pattern = rf"`xy200303/runbox:v(\d+\.\d+\.\d+){suffix}`"
            checks[f"{readme} ({suffix.lstrip('-') or 'full'})"] = match(readme, pattern)
    for directory in ("admin", "sdk/node"):
        package = f"{directory}/package.json"
        lock = f"{directory}/package-lock.json"
        data = json.loads(content(lock))
        checks[package] = json.loads(content(package))["version"]
        checks[lock] = data["version"]
        checks[f"{lock} root package"] = data["packages"][""]["version"]
    for source, actual in checks.items():
        if actual != version:
            raise ValueError(f"{source} has {actual!r}, expected {version!r}")
    if tag is not None and tag != "v" + version:
        raise ValueError(f"tag {tag!r} does not match v{version}")
    return version


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--tag", help="require this release tag, including the v prefix")
    args = parser.parse_args()
    try:
        print(version_for_release(args.tag))
    except (OSError, KeyError, ValueError) as exc:
        parser.error(str(exc))
