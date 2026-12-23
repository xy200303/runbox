"""Publish the verified report, web figures, and a reproducible evidence archive."""
from pathlib import Path
from shutil import copyfile
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

from verify_v040 import check


HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
REPORTS = ROOT / "website/public/reports"
SOURCES = (
    "LICENSE", "Makefile", "admin/test/*.mjs", "deploy/Dockerfile.*",
    "deploy/install/*.sh", "deploy/network/policy.bpf.c",
    "docs/*-v0.4.0.zh-CN.md", "docs/benchmarks/README.md",
    "docs/benchmarks/*_v040.py", "docs/benchmarks/report-style.tex",
    "docs/benchmarks/runbox_v040.tex", "docs/benchmarks/data/v0.4.0/*",
    "docs/benchmarks/figures/v0.4.0/*.pdf", "docs/benchmarks/figures/v0.4.0/*.svg",
    "internal/resource/groups_linux_test.go", "internal/resource/guest_linux_test.go",
    "tests/integration/*.py", "tests/integration/*.go", "tests/integration/*.mjs",
    "tests/kernel/*.sh", "validation/report_probe.py", "validation/interaction_probe.py",
    "validation/gateway_parallel.py", "validation/workspace_scale.py",
)


def publish():
    pdf = HERE / "build/runbox_v040.pdf"
    check(pdf)
    (REPORTS / "figures").mkdir(parents=True, exist_ok=True)
    copyfile(pdf, REPORTS / "runbox_benchmark_report.pdf")
    for name in ("sessions", "text_pages", "queries", "outputs"):
        copyfile(HERE / f"figures/v0.4.0/{name}.svg", REPORTS / f"figures/{name}.svg")
    paths = sorted({p for pattern in SOURCES for p in ROOT.glob(pattern) if p.is_file()})
    with ZipFile(REPORTS / "runbox_benchmark_sources.zip", "w") as archive:
        for p in paths:
            entry = ZipInfo(p.relative_to(ROOT).as_posix(), (2026, 12, 23, 0, 0, 0))
            data = p.read_bytes()
            if p == HERE / "README.md":
                data = data.split("## 编译 2026".encode())[0]
            archive.writestr(entry, data, compress_type=ZIP_DEFLATED)


if __name__ == "__main__":
    publish()
