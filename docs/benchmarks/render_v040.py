# Compiled from the retained samples. Keep the historical edition independent.
"""Generate Runbox v0.4.0 chart PDFs and table rows using the original report style."""
import hashlib
import json
from pathlib import Path
import re
from math import ceil
from statistics import median

import matplotlib
matplotlib.use("Agg")
from matplotlib import pyplot as plt
from matplotlib.ticker import PercentFormatter

ROOT = Path(__file__).resolve().parent
DATA = ROOT / "data" / "v0.4.0"
FIG = ROOT / "figures" / "v0.4.0"
FIG.mkdir(parents=True, exist_ok=True)


def load(name):
    return json.loads((DATA / f"{name}.json").read_text(encoding="utf-8"))


def table(name, rows):
    with (DATA / f"{name}.tex").open("w", encoding="utf-8", newline="\n") as out:
        for row in rows:
            print(" & ".join(map(str, row)) + r" \\", file=out)


summary, probe = load("summary"), load("report_probe")
lat = summary["latency_ms"]
load_stats = {k: dict(v) for k, v in summary["load"].items()}
for key, record in load_stats.items():
    rates = [len(r["success_ms"]) / r["elapsed_s"] for r in probe["concurrency"]
             if f'{r["slots"]}-{r["clients"]}' == key and not r["shared"]]
    if rates:
        assert len(rates) == 5 and median(rates) == record["median_rps"]
        record.update(min_rps=min(rates), max_rps=max(rates))
transfer = {}
rates = []
for size in (1, 8, 16):
    trials = [r for r in probe["transfers"] if r["mib"] == size]
    assert len(trials) == 10 and all(r["matched"] for r in trials)
    transfer[size] = {}
    for metric in ("upload", "download", "range"):
        samples = [r[f"{metric}_ms"] for r in trials]
        transfer[size][metric] = dict(p50=median(samples), mib_s=median(
            (1 if metric == "range" else size) * 1000 / t for t in samples))
    # The probe retains a trial only after the digest and range both match.
    passed = f"{sum(r['matched'] for r in trials)} / {len(trials)}"
    rates.append([size, len(trials), *[f"{c['mib_s']:.2f}" for c in transfer[size].values()], passed, passed])
table("rates", rates)
table("hashes", [[r"\term{" + file + "}", r"\scriptsize\ttfamily " + hashlib.sha256(
    (DATA / file).read_bytes()).hexdigest()] for file in (
        "report_probe.json", "workspace_scale.json", "gateway_parallel.json", "route_latency.json", "soak.jsonl", "interaction.json")])

blue, teal, red, violet, ink, muted = "#245A81", "#247D78", "#B24E44", "#76639B", "#243447", "#596879"
plt.rcParams.update({"font.family": ["DejaVu Sans", "SimHei"], "svg.hashsalt": "runbox-040", "font.size": 9.5, "pdf.fonttype": 42, "text.color": ink,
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
    if name in {"sessions", "outputs", "text_pages", "queries"}:
        svg = FIG / f"{name}.svg"
        f.savefig(svg, metadata={"Date": None})
        content = re.sub(r"[ \t]+$", "", svg.read_text(encoding="utf-8"), flags=re.M)
        svg.write_text(content, encoding="utf-8", newline="\n")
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


fig, ax = panels(["(a) 就绪检查与文本读写  /  ms", "(b) 命令完成时间  /  ms"])
compare(ax[0], ["ready", "read", "write"], ["就绪检查", "读 4 KiB", "写 4 KiB"])
compare(ax[1], ["shell", "rg", "python", "node"], ["Shell", "rg", "Python", "Node"])
save(fig, "latency")

fig, ax = panels(["(a) 每秒成功执行次数", "(b) 请求拒绝率"])
clients = [1, 2, 4, 8, 16]
for slots, color in ((2, blue), (8, teal)):
    rows = [load_stats[f"{slots}-{n}"] for n in clients]
    for a, metric in zip(ax, ("median_rps", "denied_pct")):
        a.plot(range(5), [r[metric] for r in rows], color=color, marker="o" if slots == 2 else "s",
               lw=2.1, label=f"{slots} 个槽位", ms=5)
        a.set_xticks(range(5), clients)
        a.set_xlabel("同时发起请求的客户端数")
        a.set_ylim(bottom=0)
    ax[0].fill_between(range(5), [r["min_rps"] for r in rows], [r["max_rps"] for r in rows], color=color, alpha=.12)
ax[0].set_ylim(0, max(row.get("max_rps", 0) for row in load_stats.values()) * 1.08)
ax[1].set_ylim(-3, 103)
ax[1].yaxis.set_major_formatter(PercentFormatter(100, decimals=0))
ax[1].legend(loc="upper left", frameon=False)
save(fig, "concurrency")

fig, ax = panels(["(a) 传输速率中位数  /  MiB/s", "(b) 耗时中位数  /  ms"], 2.85)
for i, name in enumerate(("upload", "download", "range")):
    values = [transfer[n][name] for n in (1, 8, 16)]
    color = (blue, teal, violet)[i]
    if name != "range":
        bars = ax[0].bar([j + (i - .5) * .34 for j in range(3)], [v["mib_s"] for v in values],
                         .32, color=color, label=("上传", "下载", "区间读取")[i])
        ax[0].bar_label(bars, fmt="%.0f", fontsize=8, padding=2)
    ax[1].plot(range(3), [v["p50"] for v in values], marker="o", color=color,
               lw=2, label=("上传", "下载", "区间读取")[i] if i != 2 else "末尾 1 MiB")
for a in ax:
    a.set_xticks(range(3), ["1 MiB", "8 MiB", "16 MiB"])
    a.set_ylim(0, a.get_ylim()[1] * 1.35)
    a.legend(frameon=False, ncols=3, fontsize=8, loc="upper left")
save(fig, "transfers")

counts = ["100", "10000", "100000", "300000"]
fig, ax = panels(["(a) 短命令  /  ms", "(b) 覆盖写入 4 字节  /  ms"], 2.8)
for a, key in zip(ax, ("exec_ms", "write_ms")):
    rows = [summary["scale"][n][key] for n in counts]
    for metric, color, symbol in (("p50", blue, "o"), ("p95", violet, "s")):
        a.plot(range(4), [r[metric] for r in rows], color=color, marker=symbol,
               label=metric.upper(), lw=2)
    a.set_xticks(range(4), ["100", "10,000", "100,000", "300,000"])
    a.set_xlabel("源目录中的文件数（产物目录为空）")
    a.set_ylim(0, max(r["p95"] for r in rows) * 1.36)
    a.legend(loc="upper left", frameon=False, ncols=2, fontsize=8)
save(fig, "workspace")

fig, ax = panels(["(a) 路由查找  /  ms（对数刻度）", "(b) 命令完成时间  /  ms"], 2.65)
for i, (a, keys, labels) in enumerate(zip(ax, [("first_route", "cached_route"), ("first_exec", "repeat_exec")],
                                            [("首次分配", "本地缓存"), ("首次命令", "再次执行")])):
    for k, c, marker in (("p50", blue, "o"), ("p95", teal, "s")):
        data = [summary["route_ms"][key][k] for key in keys]
        a.plot([0, 1], data, marker=marker, color=c, lw=1.9, label=k.upper(), ms=6)
    a.set_xticks([0, 1], labels)
    a.set_xlim(-.2, 1.2)
    if not i:
        a.set_yscale("log")
        a.minorticks_off()
        a.set_yticks([.01, .1, 1, 10, 100], ["0.01", "0.1", "1", "10", "100"])
        a.set_ylim(.01, 110)
    else:
        a.set_ylim(0, 80)
    a.legend(loc="upper right", frameon=False, ncols=2, fontsize=8)
save(fig, "routes")

snapshots = [row for row in (json.loads(s) for s in (DATA / "soak.jsonl").read_text(encoding="utf-8").splitlines()) if "nodes" in row]
fig, ax = panels(["(a) 常驻内存  /  MiB", "(b) 已打开的文件描述符数"], 2.75)
for a, key, div in zip(ax, ("rss_kib", "descriptors"), (1024, 1)):
    for node, caption, color, marker, style in (
        ("controller", "Controller", blue, "o", "-"), ("alpha", "Worker A", teal, "s", "-"),
        ("beta", "Worker B", violet, "x", "--")):
        a.plot([s["elapsed_s"] for s in snapshots], [s["nodes"][node][key]/div for s in snapshots],
               label=caption, color=color, marker=marker, ls=style, ms=5, lw=1.6)
    a.set_xlabel("经过时间（秒）")
    a.set_xticks([s["elapsed_s"] for s in snapshots], [str(round(s["elapsed_s"])) for s in snapshots])
    a.legend(loc="upper center", frameon=False, ncols=3, columnspacing=.8, handlelength=1.4, fontsize=8)
ax[0].set_ylim(26, 34)
ax[1].set_ylim(11, 21)
ax[1].set_yticks([12, 14, 16, 18, 20])
save(fig, "resources")

kernel = (DATA / "kernel.txt").read_text(encoding="utf-8")
entries = re.findall(r"=== RUN\s+TestDelegatedNetwork/([\w-]+)\s+.*?bytes in/out (\d+)/(\d+), rejected (\d+)/(\d+), throttled (\d+)/(\d+)", kernel)
assert len(entries) == 6 and "RUNBOX_KERNEL_OK" in kernel
rows = {r[0]: list(map(int, r[1:])) for r in entries}
names = ["open", "disabled", "allowlist", "public-only", "ingress", "egress"]
table("network", [[label, *[f"{n:,}" for n in rows[name]]] for name, label in
                 zip(names, ["开放", "禁网", "允许列表", "仅公网", "仅限制入站", "仅限制出站"])])
fig, ax = panels(["(a) 入站流量  /  KiB", "(b) 出站流量  /  KiB"], 2.45)
for direction, a in enumerate(ax):
    keys = ["open", "ingress", "egress"]
    admitted = [rows[k][direction] / 1024 for k in keys]
    dropped = [rows[k][direction + 2] / 1024 for k in keys]
    a.bar(range(3), admitted, width=.55, color=teal, label="放行")
    a.bar(range(3), dropped, width=.55, bottom=admitted, color=red, label="丢弃")
    a.set_xticks(range(3), ["不限制", "限制入站", "限制出站"])
    a.set_ylim(0, 204)
    a.legend(loc="upper left", frameon=False, ncols=2, fontsize=8)
save(fig, "network")

# Supplementary experiments pair requests on the same host and binary.
extra = load("interaction")
env = load("environment")
assert extra["image"] == env["images"]["runbox:agent-dev"]
assert extra["binary_sha256"] == env["binary_sha256"]
assert extra["units"] == "ms" and extra["warmup"] == 5


def pair(samples, count):
    assert len(samples) == count and min(samples) > 0
    return median(samples), sorted(samples)[ceil(.95 * count) - 1]


def format_ms(row):
    return [f"{v:.2f}" for v in row]


def bars(axis, labels, series):
    for i, (label, values) in enumerate(series):
        axis.bar([x + (i - .5) * .34 for x in range(len(labels))], values, .32,
                 label=label, color=(blue, teal)[i])
    axis.set_xticks(range(len(labels)), labels)
    axis.set_ylim(0, max(max(values) for _, values in series) * 1.35)
    axis.legend(ncols=2, fontsize=8, frameon=False, loc="upper left")


def distribution(axis, groups):
    for i, (label, values) in enumerate(groups):
        axis.plot(sorted(values), [100 * (k + 1) / len(values) for k in range(len(values))],
                  color=(blue, teal, violet)[i], label=label, drawstyle="steps-post", lw=1.6)
    axis.set_ylim(0, 108)
    axis.yaxis.set_major_formatter(PercentFormatter(100, decimals=0))
    axis.legend(frameon=False, fontsize=8, loc="lower right")


sessions = extra["sessions"]
runtimes = ["shell", "python", "node"]
labels = ["Shell", "Python", "Node.js"]
table("sessions", [[label, *format_ms(v for k in ("exec", "start_first", "reuse")
                                      for v in pair(sessions[key][k], 30))]
                   for label, key in zip(labels, runtimes)])
table("lifecycle", [[label, *format_ms(v for k in ("start", "first", "close")
                                       for v in pair(sessions[key][k], 30))]
                    for label, key in zip(labels, runtimes)])
fig, ax = panels(["(a) 第一次拿到结果  /  ms", "(b) 在原会话中再次执行  /  ms"])
bars(ax[0], labels, [(name, [median(sessions[k][metric]) for k in runtimes])
                     for name, metric in (("单次命令 P50", "exec"), ("新建会话并执行 P50", "start_first"))])
bars(ax[1], labels, [(name, [pair(sessions[k]["reuse"], 30)[i] for k in runtimes])
                     for i, name in enumerate(("P50", "P95"))])
save(fig, "sessions")

outputs = extra["outputs"]
counts = [0, 100, 1000, 10000]
table("outputs", [[f"{n:,}", *format_ms(v for mode in ("scan", "skip")
                                         for v in pair(outputs[f"{n}-{mode}"], 30)),
                   f"{median(outputs[f'{n}-scan']) - median(outputs[f'{n}-skip']):.2f}"]
                  for n in counts])
fig, ax = panels(["(a) 自动发现产物  /  ms", "(b) 跳过产物扫描  /  ms"])
for a, mode in zip(ax, ["scan", "skip"]):
    bars(a, [f"{n:,}" for n in counts],
         [(label, [pair(outputs[f"{n}-{mode}"], 30)[i] for n in counts]) for i, label in enumerate(("P50", "P95"))])
    a.set_xlabel("out/ 中的文件数")
save(fig, "outputs")

sizes = ["256", "4096", "65536", "262144"]
labels = ["256 B", "4 KiB", "64 KiB", "256 KiB"]
texts = extra["text"]
table("text_pages", [[label, *format_ms(v for method in ("get", "put")
                                        for v in pair(texts[k][method], 40))]
                     for label, k in zip(labels, sizes)])
fig, ax = panels(["(a) 读完整份文本  /  ms", "(b) 覆盖写入  /  ms"])
for a, method in zip(ax, ("get", "put")):
    bars(a, labels, [(label, [pair(texts[k][method], 40)[i] for k in sizes])
                     for i, label in enumerate(("P50", "P95"))])
save(fig, "text_pages")

conn, admin = extra["connections"], extra["admin"]
groups = [("复用连接", conn["keep"]), ("新建连接", conn["new"])]
queries = [("运行概览", admin["overview"]), ("资源设置", admin["settings"]), ("接口定义", admin["openapi.json"])]
table("queries", [[label, len(data), *format_ms(pair(data, total)), f"{max(data):.2f}"]
                  for rows, total in ((groups, 100), (queries, 50)) for label, data in rows])
fig, ax = panels(["(a) 就绪检查的累计完成比例", "(b) Admin 查询的累计完成比例"])
for a, data in zip(ax, (groups, queries)):
    distribution(a, data)
    a.set_xlabel("请求耗时  /  ms")
save(fig, "queries")
