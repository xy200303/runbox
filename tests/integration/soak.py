"""Timed, low-rate mixed load in a private two-worker HTTPS cluster."""

import argparse
import concurrent.futures
import contextlib
import hashlib
import json
import math
import os
import time
from collections import defaultdict
from datetime import datetime, timezone
from pathlib import Path

from test_cluster import BUSINESS, IMAGE, Cluster, eventually
from test_storage import docker

DAY = 24 * 60 * 60
SERVICES = ("controller", "alpha", "beta")
# The sampler runs after each measured batch. Only aggregate counters leave
# the test container. Idle UID helpers should exit after 20 seconds.
PROBE = r"""
set -eu
for p in /proc/[0-9]*; do
  test -r "$p/status" || continue
  test "$p" != "/proc/$$" || continue
  awk -v pid="${p##*/}" '
    /^Name:/ { name=$2 }
    /^State:/ { state=$2 }
    /^Uid:/ { uid=$2 }
    /^VmRSS:/ { rss=$2 }
    END {
      if (state == "Z") print "zombie"
      if (uid != 0) print "child"
      if (uid == 0 && name == "runboxd") print "server",pid,rss
    }' "$p/status" 2>/dev/null || continue
done
for f in memory.current memory.peak pids.current; do
  if test -r "/sys/fs/cgroup/$f"; then
    echo "$f" "$(cat "/sys/fs/cgroup/$f")"
  fi
done
if test -r /sys/fs/cgroup/memory.events; then
  awk '$1=="oom_kill" {print "oom_kill",$2}' /sys/fs/cgroup/memory.events
fi
"""


class SoakCluster(Cluster):
    def run(self, name, env, *args, **kwargs):
        return super().run(name, env, "--log-driver=local", "--log-opt=max-size=4m",
                           "--log-opt=max-file=2", *args, **kwargs)


def observe(c, service):
    cid = c.services[service]
    readings = {"zombies": 0, "children": 0}
    for row in docker("exec", cid, "sh", "-ec", PROBE).splitlines():
        label, *values = row.split()
        if label in ("zombie", "child"):
            readings["zombies" if label == "zombie" else "children"] += 1
        elif label == "server":
            pid, rss = map(int, values)
            assert "pid" not in readings
            # Count the service's descriptors, excluding the sampling process.
            fds = docker("exec", cid, "sh", "-ec", f'set -- /proc/{pid}/fd/*; echo "$#"')
            readings.update(pid=pid, rss_kib=rss, descriptors=int(fds))
        else:
            readings[label] = int(values[0])
    assert readings.get("descriptors", 0) > 1, (service, "missing server descriptor count")
    return readings


def batch(c, worker, token, actor, iteration):
    timings = {}
    data = os.urandom((1024, 16384, 65536)[(actor + iteration) % 3])
    path = "/v1/path?path=project/sample.bin"

    def call(label, method, url, expected=200, body=None):
        started = time.perf_counter()
        result = c.call(worker, method, url, token, expected, body)
        timings[label] = (time.perf_counter() - started) * 1000
        return result

    call("upload", "PUT", path, 201 if iteration == 0 else 200, data)
    command = {"command": "sha256sum project/sample.bin", "skip_outputs": True}
    result = call("exec", "POST", "/v1/exec", body=command)
    assert result["stdout"].split()[0] == hashlib.sha256(data).hexdigest()
    assert call("download", "GET", path) == data
    if iteration % 12 == actor:
        job = call("start_job", "POST", "/v1/jobs", (200, 201, 202), {"command": "sleep 30"})
        stopped = call("cancel_job", "DELETE", "/v1/jobs/" + job["id"])
        assert stopped["status"] == "canceled"
    return timings


def latency(samples):
    values = sorted(samples)
    return {"count": len(values), **{
        f"p{p}_ms": round(values[math.ceil(len(values) * p / 100) - 1], 3)
        for p in (50, 95, 99)
    }}


def run(c, seconds, emit):
    c.start("controller")
    c.admin("PATCH", "cluster/join", body={"approval": "auto"})
    for name in SERVICES[1:]:
        c.start(name)
    eventually(lambda: len(c.nodes()) == 2 and all(n["status"] == "ready" for n in c.nodes()))
    owners = {}
    tokens = {}
    samples = defaultdict(list)
    rounds = refreshes = total = 0
    started = time.monotonic()
    max_gap = 0
    interval = 300 if seconds >= DAY else max(5, seconds / 3)
    baseline = {}

    def inspect(phase):
        stats = {s: observe(c, s) for s in SERVICES}
        elapsed = time.monotonic() - started
        overview = c.admin("GET", "overview")
        emit(phase, elapsed_s=round(elapsed, 3), rounds=rounds, resolutions=refreshes,
             requests=total, nodes=stats, latency={k: latency(v) for k, v in samples.items()},
             running=overview["running"], running_jobs=overview["running_jobs"],
             queued=overview["queued"], max_batch_gap_s=round(max_gap, 3))
        for node, reading in stats.items():
            assert not reading.get("oom_kill") and not reading["zombies"], (node, reading)
            assert reading["pid"] == baseline.setdefault(node, reading)["pid"]
            if phase == "drained":
                assert not reading["children"], (node, reading)
        assert not overview.get("partial") and not overview["running_jobs"] and not overview["queued"]
        assert not overview["running"]
        samples.clear()

    inspect("baseline")
    started = last = renew_at = time.monotonic()
    until, sample_at = started + seconds, started + interval
    with concurrent.futures.ThreadPoolExecutor(max_workers=4) as pool:
        while time.monotonic() < until:
            now = time.monotonic()
            max_gap = max(max_gap, now - last)
            if max_gap >= 120:
                raise RuntimeError("long gap in mixed workload")
            last = now
            if now >= renew_at:
                for i in range(4):
                    headers = {"X-Runbox-Namespace": ("acme", "other")[i // 2],
                               "X-Runbox-Identity": ("alice", "bob")[i % 2]}
                    route = c.call("controller", "POST", "/v1/routes/resolve", BUSINESS, headers=headers)
                    owner = next(n for n in SERVICES[1:] if c.url(n) == route["endpoint"])
                    assert owners.setdefault(i, owner) == owner
                    tokens[i] = route["access_token"]
                    refreshes += 1
                assert len(set(owners.values())) == 2
                renew_at = now + min(600, max(10, seconds / 3))
            tasks = [pool.submit(batch, c, owners[i], tokens[i], i, rounds) for i in range(4)]
            for future in tasks:
                for op, ms in future.result().items():
                    samples[op].append(ms)
                    total += 1
            rounds += 1
            if time.monotonic() >= sample_at:
                inspect("window")
                sample_at = time.monotonic() + interval
            time.sleep(max(0, min(now + 5, until) - time.monotonic()))
    ended = time.monotonic()
    elapsed = ended - started
    max_gap = max(max_gap, ended - last)
    inspect("load_end")
    time.sleep(23)
    inspect("drained")
    assert rounds > 0 and max_gap < 120, "long gap in mixed workload"
    return dict(duration_s=round(elapsed, 3), rounds=rounds, requests=total, resolutions=refreshes,
                max_batch_gap_s=round(max_gap, 3), full_day=seconds >= DAY and elapsed >= DAY)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--seconds", type=int, default=45)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    if not __debug__ or not 10 <= args.seconds <= DAY:
        parser.error("run with assertions enabled for 10 to 86400 seconds")
    stamp = datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%SZ")
    path = args.output or Path("output/v040-linux") / f"soak-{stamp}.jsonl"
    path.parent.mkdir(parents=True, exist_ok=True)
    print("Recording", path, flush=True)
    with path.open("x", encoding="utf-8") as log:
        def emit(event, **fields):
            row = dict(event=event, utc=datetime.now(timezone.utc).isoformat(), **fields)
            print(json.dumps(row, separators=(",", ":")), file=log, flush=True)
            print(event, fields.get("rounds", 0), "rounds", flush=True)
        emit("start", requested_s=args.seconds, image=docker("image", "inspect", IMAGE, "--format", "{{.Id}}"))
        try:
            with contextlib.ExitStack() as stack:
                report = run(SoakCluster(stack), args.seconds, emit)
        except BaseException as error:
            emit("failed", reason=type(error).__name__)
            raise
        emit("complete", **report)


if __name__ == "__main__":
    main()
