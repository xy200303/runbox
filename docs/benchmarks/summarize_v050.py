"""Derive the v0.5.0 site and paper tables from the retained v0.5.0 measurements."""
from collections import defaultdict
import json
from math import ceil
from pathlib import Path
from statistics import median

root = Path(__file__).resolve().parent / 'data' / 'v0.5.0'


def read(name):
    return json.loads((root / (name + '.json')).read_text(encoding='utf-8'))


def quantiles(values):
    seq = sorted(values)
    n = len(seq)
    return dict(n=n, p50=median(seq), p95=seq[ceil(.95 * n) - 1], p99=seq[ceil(.99 * n) - 1])


def summarize(rows):
    ok = [t for row in rows for t in row['success_ms']]
    busy = sum(len(row['busy_ms']) for row in rows)
    assert len(rows) == 5 and len(ok) + busy == 16 * len(rows) * rows[0]['clients']
    return dict(median_rps=median(len(r['success_ms']) / r['elapsed_s'] for r in rows),
                denied_pct=100 * busy / (busy + len(ok)), busy=busy, **quantiles(ok))


env, scale, unlimited, probe, arch = map(
    read, ('environment', 'workspace_scale', 'gateway_parallel', 'report_probe', 'v050_architecture')
)
assert env['binary_sha256'] == scale['binary_sha256'] == unlimited['binary_sha256'] == arch['runboxd_sha256']
assert len(probe['controls']) == 29 and all(c['passed'] for c in probe['controls'])
assert len(probe['transfers']) == 30 and all(c['matched'] for c in probe['transfers'])

latency = {name: quantiles(seq) for name, seq in probe['latency_ms'].items()}
sizes = {}
for n, row in scale['results'].items():
    assert row['out_files'] == 0 and len(row['exec_ms']) == len(row['write_ms']) == 100
    sizes[n] = {key: quantiles(row[key]) for key in ('exec_ms', 'write_ms')}

groups = defaultdict(list)
for sample in probe['concurrency'] + unlimited['trials']:
    key = str(sample['slots']) + '-' + str(sample['clients'])
    key += '-shared' if sample['shared'] else ''
    key += '-skip' if sample['skip_outputs'] else ''
    groups[key].append(sample)
load = {key: summarize(group) for key, group in groups.items()}

transfers = {}
for mib in (1, 8, 16):
    trials = [r for r in probe['transfers'] if r['mib'] == mib]
    transfers[mib] = {col: quantiles([r[col] for r in trials])
                      for col in ('upload_ms', 'download_ms', 'range_ms')}

routes = read('route_latency')
assert routes['binary_sha256'] == env['binary_sha256']
assert routes['controller_resolutions'] == {'first': 32, 'cached': 0}
assert len(routes['workers']) == 2 and sum(routes['workers'].values()) == 32
route_ms = {name: quantiles(row['samples']) for name, row in routes['latency_ms'].items()}
assert all(row['n'] == 32 for row in route_ms.values())

summary = dict(
    latency_ms=latency,
    scale=sizes,
    load=load,
    transfers=transfers,
    route_ms=route_ms,
    v050_architecture=arch,
)
(root / 'summary.json').write_text(json.dumps(summary, indent=2) + '\n', encoding='utf-8', newline='\n')


def write_table(name, lines):
    with (root / (name + '.tex')).open('w', encoding='utf-8', newline='\n') as f:
        for fields in lines:
            print(' & '.join(str(s) if not isinstance(s, float) else f'{s:.2f}'
                             for s in fields) + r' \\', file=f)


def metrics(data):
    return [data[k] for k in ('p50', 'p95', 'p99')]


labels = {'ready': '就绪检查', 'shell': 'Shell 短命令', 'read': '按行读 4 KiB', 'write': '写入 4 KiB',
          'rg': 'ripgrep 搜索', 'python': 'Python 启动并输出', 'node': 'Node.js 启动并输出',
          'first': '流式首段输出', 'stream': '流式命令结束', 'submit': '后台任务提交',
          'done': '后台任务完成并读取结果', 'xelatex': '中文文档编译'}
write_table('routes', [[label, route_ms[k]['n'], *[f'{v:.3f}' for v in metrics(route_ms[k])]]
                       for k, label in [('first_route', '首次分配与授权'), ('cached_route', 'SDK 本地路由命中'),
                                        ('first_exec', '首次命令'), ('repeat_exec', '第二次命令')]])
write_table('latencies', [[label, latency[k]['n'], *metrics(latency[k])] for k, label in labels.items()])
write_table('sizes', [[f'{int(n):,}', *metrics(v['exec_ms']), *metrics(v['write_ms'])]
                      for n, v in sizes.items()])
write_table('files', [[mib, *[r[c][q] for c in r for q in ('p50', 'p95')]] for mib, r in transfers.items()])
write_table('capacity', [[n, *[load[f'{slot}-{n}'][m] for slot in (2, 8)
                               for m in ('median_rps', 'denied_pct', 'p95')]]
                         for n in (1, 2, 4, 8, 16)])
write_table('parallel', [[label, v['n'], v['busy'], v['median_rps'], *metrics(v)]
                         for key, label in [('8-8-shared', '8 槽位，同身份'), ('8-8', '8 槽位，独立身份'),
                                            ('0-8-shared', '默认，同身份'), ('0-8', '默认，独立身份'),
                                            ('0-8-shared-skip', '跳过产物，同身份'), ('0-8-skip', '跳过产物，独立身份')]
                         for v in [load[key]]])

# v0.5.0 specific LaTeX tables
dc = arch['dual_channel']
ec = dc['exec_comparison']
write_table('exec_uds', [
    ['单容器进程内直调（基线）', ec['direct_inproc_ms']['n'], *metrics(ec['direct_inproc_ms'])],
    ['宿主机 runboxd → UDS exec.sock → shared 容器', ec['host_uds_shared_ms']['n'], *metrics(ec['host_uds_shared_ms'])],
])

htx = dc['host_bare_disk_transfers']
write_table('bare_disk', [
    [f'{sz} MiB',
     htx[sz]['put']['p50'], htx[sz]['put']['median_mib_s'],
     htx[sz]['get']['p50'], htx[sz]['get']['median_mib_s'],
     htx[sz]['presign_put']['p50'], htx[sz]['presign_put']['median_mib_s'],
     htx[sz]['presign_get']['p50'], htx[sz]['presign_get']['median_mib_s']]
    for sz in ('1', '8', '16')
])

tt = arch['three_tiers']
write_table('pool_tiers', [
    ['shared 常驻容器（热执行）', tt['shared_warm_ms']['n'], *metrics(tt['shared_warm_ms'])],
    ['dedicated 专属容器（热执行）', tt['dedicated_warm_ms']['n'], *metrics(tt['dedicated_warm_ms'])],
    ['dedicated 首次按需建容器（冷启动）', tt['dedicated_cold_ms']['n'], *metrics(tt['dedicated_cold_ms'])],
    ['dedicated 空闲回收后流量唤醒（Wake-on-Traffic）', tt['dedicated_wake_on_traffic_ms']['n'], *metrics(tt['dedicated_wake_on_traffic_ms'])],
    ['ephemeral 一次性断网容器（预热待命池命中）', tt['ephemeral_warm_standby_hit_ms']['n'], *metrics(tt['ephemeral_warm_standby_hit_ms'])],
    ['ephemeral 一次性断网容器（无预热冷启动）', tt['ephemeral_cold_net_none_ms']['n'], *metrics(tt['ephemeral_cold_net_none_ms'])],
])

scm = arch['sqlite_cluster_and_migration']
write_table('sqlite_cluster', [
    ['内置 SQLite Primary 首次路由分配', scm['sqlite_route_resolve_ms']['n'], *metrics(scm['sqlite_route_resolve_ms'])],
    ['集群节点首次执行（UDS 容器池）', scm['sqlite_first_exec_ms']['n'], *metrics(scm['sqlite_first_exec_ms'])],
    ['集群节点缓存命中再次执行', scm['sqlite_repeat_exec_ms']['n'], *metrics(scm['sqlite_repeat_exec_ms'])],
    ['在线流式热迁移（1 MiB 工作区 + 原子切路由）', scm['live_migration']['workspace_1mib']['n'], *metrics(scm['live_migration']['workspace_1mib'])],
    ['在线流式热迁移（8 MiB 工作区 + 原子切路由）', scm['live_migration']['workspace_8mib']['n'], *metrics(scm['live_migration']['workspace_8mib'])],
])
