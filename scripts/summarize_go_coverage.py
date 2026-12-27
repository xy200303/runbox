"""Summarize fresh Go coverage profiles by module, counting shared blocks once."""
import argparse
from pathlib import Path

MODULE = "github.com/xy200303/runbox/"


def blocks(path):
    result = {}
    with path.open(encoding="utf-8") as stream:
        if not stream.readline().startswith("mode: "):
            raise ValueError(f"Invalid Go coverage profile {path}")
        for line in stream:
            span, statements, count = line.rstrip().rsplit(" ", 2)
            key = span.removeprefix(MODULE)
            size = int(statements)
            previous_size, covered = result.get(key, (size, False))
            if previous_size != size:
                raise ValueError(f"Inconsistent coverage at {key}. Rerun with -count=1")
            result[key] = size, covered or int(count) > 0
    return result


def summarize(profile, prefix, label):
    total = hit = 0
    for span, (size, covered) in profile.items():
        if span.startswith(prefix):
            total += size
            if covered:
                hit += size
    if not total:
        raise ValueError(f"No statements for {label}")
    print(f"{label:20} {hit:6,} / {total:6,}  {hit / total:6.1%}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    parser.add_argument("sdk", type=Path)
    args = parser.parse_args()
    root, sdk = blocks(args.root), blocks(args.sdk)
    summarize(root, ("internal/", "cmd/", "admin/"), "Runbox")
    for name in ("auth", "cluster", "policy", "pool", "transfer"):
        summarize(root, f"internal/daemon/module/{name}/", name)
    summarize(sdk, "sdk/go/runbox/", "Go SDK")
    summarize(sdk, "sdk/go/runbox/admin.go:", "Go SDK admin.go")
