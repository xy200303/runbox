"""Check the published v0.4.0 report's navigation, figures, tables and data."""
import hashlib
from pathlib import Path
import re
import sys

from pypdf import PdfReader


def check(path):
    doc = PdfReader(path)
    assert len(doc.pages) == 15, "unexpected page count"
    pages = [page.extract_text() for page in doc.pages]
    assert "目录" in "".join(pages[2].split()), "missing contents page"
    destinations = doc.named_destinations
    links = [a.get_object()["/A"] for a in doc.pages[2]["/Annots"]]
    targets = [doc.get_destination_page_number(destinations[a["/D"]]) for a in links]
    assert len(targets) == 38 and set(targets) == set(range(15)) - {2}, "broken contents links"
    assert sum(len(item) if isinstance(item, list) else 1 for item in doc.outline) == 38
    for label, count in (("图", 8), ("表", 18)):
        actual = [int(n) for page in pages for n in re.findall(rf"^{label}\s*(\d+)", page, re.M)]
        assert actual == list(range(1, count + 1)), f"check caption sequence for {label}"
    data = Path(__file__).resolve().parent / "data" / "v0.4.0"
    appendix = "".join(pages[-1].split())
    for name in ("report_probe.json", "workspace_scale.json", "gateway_parallel.json",
                 "route_latency.json", "soak.jsonl"):
        digest = hashlib.sha256((data / name).read_bytes()).hexdigest()
        assert digest in appendix, f"stale or missing sample digest for {name}"
    print("Verified 15 pages, 38 links, 38 bookmarks, 8 figures, 18 tables and 5 sample digests.")


if __name__ == "__main__":
    check(sys.argv[1] if len(sys.argv) > 1 else Path(__file__).parent / "build" / "runbox_v040.pdf")
