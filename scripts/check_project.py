"""Check local documentation targets and derive smaller Dockerfiles from full."""
import argparse
import re
import subprocess
from pathlib import Path
from urllib.parse import unquote, urlsplit

ROOT = Path(__file__).resolve().parents[1]


def dockerfiles(write=False):
    folder = ROOT / "deploy/docker"
    full = (folder / "Dockerfile.full").read_text(encoding="utf-8")
    footer = full[full.index("WORKDIR /workspace\n"):]
    for variant, end in (("minimal", "FROM minimal AS toolbox"), ("toolbox", "FROM toolbox AS full")):
        target = folder / f"Dockerfile.{variant}"
        expected = full[:full.index(end)] + footer
        if write:
            target.write_text(expected, encoding="utf-8", newline="\n")
        elif target.read_text(encoding="utf-8") != expected:
            yield f"{target.name} differs from full. Run python scripts/check_project.py --write-dockerfiles"


def links():
    paths = subprocess.check_output(
        ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", "*.md", "*.mdx"],
        cwd=ROOT,
    )
    for filename in paths.decode().split("\0"):
        path = ROOT / filename
        if not path.is_file():
            continue
        fenced = False
        for line_no, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
            if line.lstrip().startswith(("```", "~~~")):
                fenced = not fenced
            if fenced:
                continue
            for ref in re.findall(r"\]\(([^)\s]+)\)", line):
                url = urlsplit(ref)
                if url.scheme or not url.path or url.path.startswith("/"):
                    continue
                if not (path.parent / unquote(url.path)).exists():
                    yield f"{filename}:{line_no} missing {url.path}"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write-dockerfiles", action="store_true")
    args = parser.parse_args()
    errors = [*dockerfiles(args.write_dockerfiles), *links()]
    if errors:
        raise SystemExit("\n".join(errors))
    print("Docker stages and local documentation links passed.")
