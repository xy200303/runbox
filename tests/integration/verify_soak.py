"""Verify a completed soak log, including sample continuity and request accounting."""

import argparse
import json
from collections import Counter
from datetime import datetime
from pathlib import Path


def check(condition, reason):
    if not condition:
        raise ValueError(reason)


def summarize(rows):
    events = [r["event"] for r in rows]
    check(len(events) >= 5 and events[:2] == ["start", "baseline"] and
          events[-3:] == ["load_end", "drained", "complete"] and
          all(e == "window" for e in events[2:-3]), "incomplete or failed run")
    start, base, *windows, end, drained, result = rows
    duration = result["duration_s"]
    full = start["requested_s"] == 86400 and duration >= 86400
    check(full == result["full_day"] and duration >= start["requested_s"], "duration mismatch")
    check(0 < result["max_batch_gap_s"] < 120 and result["rounds"] > 0, "load interruption")
    check(result["resolutions"] % 4 == 0 and result["resolutions"] >= (8 if full else 4),
          "missing route observations")
    services = {"controller", "alpha", "beta"}
    measurements = [base, *windows, end, drained]
    counts = Counter()
    previous = 0
    for sample in measurements:
        check(not any(sample[k] for k in ("running", "running_jobs", "queued")), "active after batch")
        check(sample["rounds"] >= previous, "rounds went backwards")
        previous = sample["rounds"]
        check(set(sample["nodes"]) == services, "missing node")
        for name, status in sample["nodes"].items():
            check(status["pid"] == base["nodes"][name]["pid"], "server restarted")
            check(not status["zombies"] and not status.get("oom_kill"), "zombie or OOM kill")
        for op, value in sample["latency"].items():
            check(0 <= value["p50_ms"] <= value["p95_ms"] <= value["p99_ms"], "latency order")
            counts[op] += value["count"]
        check(sum(counts.values()) == sample["requests"], "missing request samples")
    for a, b in zip(measurements, measurements[1:]):
        seconds = (datetime.fromisoformat(b["utc"]) - datetime.fromisoformat(a["utc"])).total_seconds()
        check(0 <= seconds < 420, "gap or time reversal in observations")
    for name in ("requests", "resolutions", "rounds"):
        check(result[name] == end[name] == drained[name], "summary mismatch")
    for op in ("upload", "exec", "download"):
        check(counts[op] == 4 * result["rounds"], "incomplete round")
    check(counts["start_job"] == counts["cancel_job"] > 0, "missing job cancellation")
    summary = {}
    for name in sorted(services):
        before, after = base["nodes"][name], drained["nodes"][name]
        check(not after["children"], "remaining user process")
        summary[name] = dict(rss_kib_before=before["rss_kib"], rss_kib_after=after["rss_kib"],
                             max_rss_kib=max(r["nodes"][name]["rss_kib"] for r in measurements),
                             descriptors_before=before["descriptors"], descriptors_after=after["descriptors"],
                             max_descriptors=max(r["nodes"][name]["descriptors"] for r in measurements))
    return dict(full_day=full, duration_s=duration, requests=counts, resources=summary, image=start["image"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("file", type=Path)
    args = parser.parse_args()
    try:
        rows = [json.loads(line) for line in args.file.read_text(encoding="utf-8").splitlines()]
        summary = summarize(rows)
    except (KeyError, TypeError, ValueError) as error:
        parser.error(str(error))
    print(json.dumps(summary, indent=2))


if __name__ == "__main__":
    main()
