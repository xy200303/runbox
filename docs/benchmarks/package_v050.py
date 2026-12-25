"""Publish the verified v0.5.0 report, web figures, and reproducible evidence archive."""
from pathlib import Path
from shutil import copyfile
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

from verify_v050 import check

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
REPORTS = ROOT / "website/public/reports"
WEB_SVGS = ("sessions", "text_pages", "queries", "outputs", "dual_channel", "pool_tiers")
SOURCES = (
    "LICENSE", "Makefile", "admin/test/*.mjs", "deploy/Dockerfile.*",
    "deploy/install.sh", "deploy/install/*.sh", "deploy/packaging/*", "deploy/network/policy.bpf.c",
    "docs/architecture.md", "docs/deployment.md", "docs/security.md", "docs/migration.md",
    "docs/benchmarks/README.md", "docs/benchmarks/*_v050.py", "docs/benchmarks/report-style.tex",
    "docs/benchmarks/runbox_v050.tex", "docs/benchmarks/data/v0.5.0/*",
    "docs/benchmarks/figures/v0.5.0/*.pdf", "docs/benchmarks/figures/v0.5.0/*.svg",
    "internal/resource/groups_linux_test.go", "internal/resource/guest_linux_test.go",
    "tests/integration/*.py", "tests/integration/*.go", "tests/integration/*.mjs",
    "tests/kernel/*.sh", "validation/report_probe.py", "validation/interaction_probe.py",
    "validation/gateway_parallel.py", "validation/workspace_scale.py", "validation/v050_pool_probe.py",
)


def publish():
    pdf = HERE / "build/runbox_v050.pdf"
    check(pdf)
    (REPORTS / "figures").mkdir(parents=True, exist_ok=True)
    copyfile(pdf, REPORTS / "runbox_benchmark_report.pdf")
    for name in WEB_SVGS:
        copyfile(HERE / f"figures/v0.5.0/{name}.svg", REPORTS / f"figures/{name}.svg")
    paths = sorted({p for pattern in SOURCES for p in ROOT.glob(pattern) if p.is_file()})
    with ZipFile(REPORTS / "runbox_benchmark_sources.zip", "w") as archive:
        for p in paths:
            entry = ZipInfo(p.relative_to(ROOT).as_posix(), (2026, 12, 25, 0, 0, 0))
            data = p.read_bytes()
            archive.writestr(entry, data, compress_type=ZIP_DEFLATED)
    print(f"Packaged {pdf.name}, {len(WEB_SVGS)} SVGs, and {len(paths)} archive files into {REPORTS}.")


if __name__ == "__main__":
    publish()
