"""Check the published v0.5.0 report's navigation, figures, tables and sample digests."""
import hashlib
from pathlib import Path
import re
import sys

from pypdf import PdfReader

EXPECTED_FIGURES = 14
EXPECTED_TABLES = 29
EVIDENCE_FILES = (
    "report_probe.json",
    "workspace_scale.json",
    "gateway_parallel.json",
    "route_latency.json",
    "soak.jsonl",
    "interaction.json",
    "v050_architecture.json",
)


def check(path):
    doc = PdfReader(path)
    total_pages = len(doc.pages)
    assert total_pages >= 20, f"unexpected page count: {total_pages}"
    pages = [page.extract_text() for page in doc.pages]
    assert "目录" in "".join(pages[2].split()), "missing contents page"
    destinations = doc.named_destinations
    links = [a.get_object()["/A"] for a in doc.pages[2]["/Annots"]]
    targets = [doc.get_destination_page_number(destinations[a["/D"]]) for a in links]
    assert len(targets) >= 50 and set(targets) <= set(range(total_pages)) - {2}, "broken contents links"
    bookmarks = [doc.get_destination_page_number(entry) for item in doc.outline
                 for entry in (item if isinstance(item, list) else [item])]
    assert targets == bookmarks == sorted(targets), "contents and bookmarks disagree"
    for label, count in (("图", EXPECTED_FIGURES), ("表", EXPECTED_TABLES)):
        actual = [int(n) for page in pages for n in re.findall(rf"^{label}\s*(\d+)", page, re.M)]
        assert actual == list(range(1, count + 1)), f"check caption sequence for {label}: got {actual}, expected 1..{count}"
    data = Path(__file__).resolve().parent / "data" / "v0.5.0"
    appendix = "".join("".join(pages[-2:]).split())
    for name in EVIDENCE_FILES:
        digest = hashlib.sha256((data / name).read_bytes()).hexdigest()
        assert digest in appendix, f"stale or missing sample digest for {name}"
    print(
        f"Verified {total_pages} pages, {len(targets)} links, {len(bookmarks)} bookmarks, "
        f"{EXPECTED_FIGURES} figures, {EXPECTED_TABLES} tables and {len(EVIDENCE_FILES)} sample digests."
    )


if __name__ == "__main__":
    check(sys.argv[1] if len(sys.argv) > 1 else Path(__file__).parent / "build" / "runbox_v050.pdf")
