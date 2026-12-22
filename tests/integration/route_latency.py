"""Measure first placement, cached routing and first vs repeated commands over HTTPS."""

import json
import hashlib
from pathlib import Path
import math
import os
import statistics
import time
from collections import Counter
from contextlib import ExitStack
from datetime import datetime, timezone

from runbox import Client, Identity
from test_cluster import BUSINESS, Cluster, eventually

SAMPLES = 32


def summarize(samples):
    ordered = sorted(samples)
    return {
        "p50": statistics.median(ordered),
        "p95": ordered[math.ceil(len(samples) * 0.95) - 1],
        "p99": ordered[math.ceil(len(samples) * 0.99) - 1],
        "samples": samples,
    }


def measure():
    started = time.perf_counter_ns()

    def elapsed(before):
        return round((time.perf_counter_ns() - before) / 1e6, 6)

    with ExitStack() as stack:
        c = Cluster(stack)
        c.start("controller")
        c.admin("PATCH", "cluster/join", body={"approval": "auto"})
        workers = ("alpha", "beta")
        for name in workers:
            c.start(name)
        eventually(lambda: len(c.nodes()) == 2 and all(n["status"] == "ready" for n in c.nodes()))
        boot = elapsed(started)
        os.environ["SSL_CERT_FILE"] = str(c.cert_file)
        client = stack.enter_context(Client(c.url("controller"), BUSINESS, cluster=True))
        def totals():
            return int(c.metrics("controller", BUSINESS)["runbox_routes_resolved_total"])

        baseline = totals()
        owners = Counter()
        identities = [Identity(f"sample-{i}", "latency") for i in range(SAMPLES)]
        timings = {k: [] for k in ("first_route", "first_exec", "cached_route", "repeat_exec")}

        def sample(phase, fn, *args, **kwargs):
            t0 = time.perf_counter_ns()
            result = fn(*args, **kwargs)
            timings[phase].append(elapsed(t0))
            return result

        def command(phase, subject):
            reply = sample(phase, client.exec, "printf ok", identity=subject, skip_outputs=True)
            assert reply["stdout"] == "ok" and reply["exit_code"] == 0

        allocation = {}
        for subject in identities:
            route = sample("first_route", client.resolve, subject)
            owner = next(n for n in workers if c.url(n) == route["endpoint"])
            owners[owner] += 1
            allocation[subject.canonical_key()] = route["node_id"]
            command("first_exec", subject)
        first = totals()
        assert first - baseline == SAMPLES and len(owners) == 2
        for subject in identities:
            cached = sample("cached_route", client.resolve, subject)
            assert cached["node_id"] == allocation[subject.canonical_key()]
            command("repeat_exec", subject)
        last = totals()
        assert last == first, "cached operations unexpectedly resolved at the Controller"
        binary = os.environ.get("RUNBOX_TEST_BINARY")
        return {
            "binary_sha256": hashlib.sha256(Path(binary).read_bytes()).hexdigest() if binary else None,
            "utc": datetime.now(timezone.utc).isoformat(),
            "cluster_start_ms": boot,
            "samples_per_phase": SAMPLES,
            "workers": dict(owners),
            "controller_resolutions": {"first": first - baseline, "cached": last - first},
            "latency_ms": {k: summarize(v) for k, v in timings.items()},
        }


if __name__ == "__main__":
    print(json.dumps(measure(), indent=2))
