"""Regenerate paper figures and derived statistics from the retained JSON samples."""
import json
import math
from pathlib import Path
import re
from statistics import median

import matplotlib
matplotlib.use("Agg")
from matplotlib import pyplot as plt
from matplotlib.ticker import PercentFormatter

ROOT = Path(__file__).resolve().parent
DATA = ROOT / "data"
FIG = ROOT / "figures"
FIG.mkdir(exist_ok=True)


def load(name):
    return json.loads((DATA / f"{name}.json").read_text(encoding="utf8"))


def stats(series):
    ordered = sorted(series)
    n = len(ordered)
    return dict(n=n, p50=median(ordered), p95=ordered[math.ceil(n * .95) - 1], maximum=ordered[-1])


def ensure(value, message):
    if not value:
        raise ValueError(message)


suite, scans, probe = (load(name) for name in ("suite", "scans", "probe"))
for k in ("source", "image", "binary"):
    ensure(len({r["environment"][k] for r in [suite, scans, probe]}) == 1, "Mismatched " + k)
checks = suite["checks"]
ensure(all(v["exit"] == 0 and not v.get("failed") for v in checks.values()), "Failed test suite")
ensure(len(probe["controls"]) == 29 and all(c["passed"] for c in probe["controls"]), "Control mismatch")
ensure(len(probe["transfers"]) == 30 and all(c["matched"] for c in probe["transfers"]), "File mismatch")
tests = [e for e in checks["race"]["tests"] if e["test"] and "/" not in e["test"]]
linux = [(k[6:], name) for k, v in checks.items() if k.startswith("linux_")
         for outcome, name in v["tests"] if outcome == "PASS" and "/" not in name]
windows = [(e["package"].split("/")[-1], e["test"]) for e in tests if e["outcome"] == "pass"]
skipped = [(e["package"].split("/")[-1], e["test"]) for e in tests if e["outcome"] == "skip"]
ensure(set(skipped) <= set(linux), "Missing Linux substitute")
counts = dict(windows=len(windows), skipped=len(skipped), linux=len(linux), distinct=len(set(windows + linux)))
coverage = {}
for line in checks["race"]["coverage"]:
    entry = re.search(r"runbox/(.*?)\t.*coverage: ([0-9.]+)%", line)
    if entry:
        coverage[entry[1]] = float(entry[2])
lat = {k: stats(v) for k, v in probe["latency_ms"].items()}
table = {}
for row in probe["concurrency"]:
    key = f"{row['slots']}-{row['clients']}" + ("-shared" if row["shared"] else "")
    table.setdefault(key, []).append(row)
load_stats = {}
for key, rows in table.items():
    good = [v for r in rows for v in r["success_ms"]]
    denied = [v for r in rows for v in r["busy_ms"]]
    ensure(len(rows) == 5 and len(good + denied) == rows[0]["clients"] * 80, "Incomplete workload")
    rates = [len(r["success_ms"]) / r["elapsed_s"] for r in rows]
    load_stats[key] = dict(ok=len(good), busy=len(denied), denied_pct=len(denied) * 100 / len(good + denied),
                           median_rps=median(rates), min_rps=min(rates), max_rps=max(rates), **stats(good))

transfer = {}
for size in (1, 8, 16):
    group = [e for e in probe["transfers"] if e["mib"] == size]
    transfer[size] = {}
    for label in ("upload", "download", "range"):
        values = [e[label + "_ms"] for e in group]
        transfer[size][label] = dict(mib_s=median([(1 if label == "range" else size) * 1000 / v for v in values]),
                                     **stats(values))

scan = {}
for size in (100, 10000):
    series = [line.split() for line in scans["log"] if f"/{size}_files/" in line and "ns/op" in line]
    ensure(len(series) == 5, "Missing benchmark")
    scan[size] = dict(ms=median(float(f[2]) / 1e6 for f in series), bytes=median(int(f[4]) for f in series),
                      allocations=median(int(f[6]) for f in series))
summary = dict(counts=counts, coverage=coverage, latency_ms=lat, load=load_stats, files=transfer, scans=scan)
(DATA / "summary.json").write_text(json.dumps(summary, indent=2) + "\n", encoding="utf8")

blue, teal, red, violet, ink, muted = "#245A81", "#247D78", "#B24E44", "#76639B", "#243447", "#596879"
plt.rcParams.update({"font.family": "DejaVu Sans", "font.size": 9.5, "pdf.fonttype": 42, "text.color": ink,
                     "axes.labelcolor": muted, "xtick.color": muted, "ytick.color": muted,
                     "axes.spines.top": False, "axes.spines.right": False, "axes.edgecolor": "#b7c7d2",
                     "axes.spines.left": False, "axes.titlelocation": "left", "axes.titleweight": "bold",
                     "axes.titlesize": 10.5, "axes.titlepad": 10, "axes.axisbelow": True})


def panels(titles, height=2.85):
    f, axs = plt.subplots(1, len(titles), figsize=(8.2, height), squeeze=False, layout="constrained")
    for ax, title in zip(axs[0], titles):
        ax.set_title(title)
        ax.grid(axis="y", color="#dde6ef", lw=.6)
        ax.tick_params(length=0, pad=5)
    return f, axs[0]


def save(f, name):
    f.savefig(FIG / f"{name}.pdf", metadata={"CreationDate": None, "ModDate": None})
    plt.close(f)


def compare(ax, keys, labels):
    for i, (k, color) in enumerate([("p50", blue), ("p95", teal)]):
        bars = ax.bar([j + (i - .5) * .33 for j in range(len(keys))],
                      [lat[key][k] for key in keys], width=.32, color=color, label=k.upper())
        values = [f"{value:.2f}" if value < 10 else f"{value:.1f}" if value < 100 else f"{value:.0f}"
                  for value in bars.datavalues]
        ax.bar_label(bars, labels=values, fontsize=8, padding=3)
    ax.set_xticks(range(len(keys)), labels)
    ax.set_ylim(0, max(lat[key]["p95"] for key in keys) * 1.42)
    ax.legend(loc="upper left", frameon=False, ncols=2, fontsize=8)


fig, ax = panels(["(a) HTTP round trip  /  ms", "(b) Command completion  /  ms"])
compare(ax[0], ["ready", "read", "write"], ["Ready", "Read", "Write"])
compare(ax[1], ["shell", "rg", "python", "node"], ["Shell", "rg", "Python", "Node"])
save(fig, "latency")

fig, ax = panels(["(a) Successful executions  /  s", "(b) Rejected requests  /  %"])
clients = [1, 2, 4, 8, 16]
for slots, color in ((2, blue), (8, teal)):
    rows = [load_stats[f"{slots}-{n}"] for n in clients]
    for a, metric in zip(ax, ("median_rps", "denied_pct")):
        a.plot(range(5), [r[metric] for r in rows], color=color, marker="o" if slots == 2 else "s",
               lw=2.1, label=f"{slots} slots", ms=5)
        a.set_xticks(range(5), clients)
        a.set_xlabel("Concurrent clients")
        a.set_ylim(bottom=0)
    ax[0].fill_between(range(5), [r["min_rps"] for r in rows], [r["max_rps"] for r in rows], color=color, alpha=.12)
ax[1].set_ylim(-3, 103)
ax[1].yaxis.set_major_formatter(PercentFormatter(100, decimals=0))
ax[1].legend(loc="upper left", frameon=False)
save(fig, "concurrency")

fig, ax = panels(["(a) Shell command  /  ms", "(b) Read 4 KiB  /  ms"], 2.6)
for a, key in zip(ax, ("shell", "read")):
    rows = [lat[key + suffix] for suffix in ("", "_100", "_1000", "_10000")]
    for metric, color in (("p50", blue), ("p95", violet)):
        a.plot(range(4), [r[metric] for r in rows], color=color, marker="o", label=metric.upper(), lw=2)
    a.set_xticks(range(4), ["0", "100", "1,000", "10,000"])
    a.set_xlabel("Extra files in src/")
    a.set_ylim(bottom=0)
    a.legend(loc="best", frameon=False, ncols=2, fontsize=8)
save(fig, "workspace")

fig, ax = panels(["(a) Median transfer rate  /  MiB per second", "(b) Median time  /  ms"], 2.85)
for i, name in enumerate(("upload", "download", "range")):
    values = [transfer[n][name] for n in (1, 8, 16)]
    color = (blue, teal, violet)[i]
    if name != "range":
        bars = ax[0].bar([j + (i - .5) * .34 for j in range(3)], [v["mib_s"] for v in values],
                         .32, color=color, label=name.title())
        ax[0].bar_label(bars, fmt="%.0f", fontsize=8, padding=2)
    ax[1].plot(range(3), [v["p50"] for v in values], marker="o", color=color,
               lw=2, label=name.title() if i != 2 else "Last 1 MiB")
for a in ax:
    a.set_xticks(range(3), ["1 MiB", "8 MiB", "16 MiB"])
    a.set_ylim(0, a.get_ylim()[1] * 1.35)
    a.legend(frameon=False, ncols=3, fontsize=8, loc="upper left")
save(fig, "transfers")
