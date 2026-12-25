# Runbox documentation

## Integrate an agent

- [HTTP API](api.md) and [agent protocols and SDKs](agent-api.md)
- [Agent 文件读写与命令执行](agent-file-operations.zh-CN.md)
- [Linux tools and image variants](toolchain.md)
- [SDKs](../sdk/README.md) and [runnable examples](../examples/)

## Deploy and operate

- [Build and deploy](deployment.md)
- [Production checklist](production.md)
- [Security model](security.md)
- [Migration](migration.md)

## v0.5.0 verification status

The [December 25 v0.5.0 report](benchmarks/README.md) measures the released v0.5.0 `runboxd` and `runbox-exec` Linux binaries across single-port dual-channel I/O, 3-tier host container pools, 300,000-file workspaces, two-node clusters and Linux 6.8 QEMU kernel limits. See [environment.json](benchmarks/data/v0.5.0/environment.json) and the [25-page PDF](https://runbox.xyun.dev/reports/runbox_benchmark_report.pdf) (14 figures, 29 tables and 7 SHA-256 sample digests). Historical v0.4.0 data remains under `benchmarks/data/v0.4.0/`.

| Area | Evidence and outstanding checks |
| --- | --- |
| Workspaces and files | [16 integration checks](benchmarks/data/v0.4.0/integration.txt) include namespace separation, UID permissions, ACLs, concurrent commands, sessions and Chinese XeLaTeX. [29 functional and isolation checks](benchmarks/data/v0.4.0/report_probe.json) cover the documented inputs. |
| Performance | [Workspace sizes](benchmarks/data/v0.4.0/workspace_scale.json) span 100 to 300,000 source files with an empty output directory. [Concurrency measurements](benchmarks/data/v0.4.0/gateway_parallel.json) record admission and throughput. |
| Clients and cluster | [Standalone clients](benchmarks/data/v0.4.0/sdk.txt) and [two-Worker integration](benchmarks/data/v0.4.0/sdk-cluster.txt) cover direct transfers, placement, token changes, service outages and cold relocation on one host. [Cold start and cache measurements](benchmarks/data/v0.4.0/route_latency.json) cover 32 fresh identities. |
| Administration | [Browser flows](benchmarks/data/v0.4.0/browser.txt) cover permissions, join commands and settings. [Policy tests](benchmarks/data/v0.4.0/policy.txt) verify inheritance, persistence and rejection on unsupported hosts. |
| Short workload | [45 seconds and 116 requests](benchmarks/data/v0.4.0/soak.jsonl). Both Workers returned to 12 open descriptors. The Controller ended with two more than at startup. |
| Kernel controls | [Linux 6.8 guest](benchmarks/data/v0.4.0/kernel.txt) verified CPU throttling, PID rejection, memory enforcement, peer availability and bidirectional BPF limits. Check [delegation on each target host](resource-policies-v0.4.0.zh-CN.md). |
| Packaging | [Dockerfile and Compose checks](benchmarks/data/v0.4.0/image-checks.txt) passed. Local image builds stopped during base-layer download. [GitHub Actions](https://github.com/xy200303/runbox/actions/workflows/ci.yml) builds all three variants and checks their installed tools, including Chinese XeLaTeX in `full`. |

## Understand the implementation

- [Architecture](architecture.md)
- [Runbox v0.4.0 设计方案（Token 鉴权、单标识与多租户）](design-v0.4.0.zh-CN.md)
- [v0.4.0 单机验证指南](standalone-v0.4.0.zh-CN.md)
- [v0.4.0 Admin](admin-v0.4.0.zh-CN.md)
- [v0.4.0 分级资源策略与内核能力](resource-policies-v0.4.0.zh-CN.md)
- [v0.4.0 集群接入与双 Worker 联调](cluster-v0.4.0.zh-CN.md)
- [Design comparisons](comparison.md)
- [依赖选型与性能测试](library-evaluation.zh-CN.md)
- [Performance and security report](https://runbox.xyun.dev/validation), [PDF](../website/public/reports/runbox_benchmark_report.pdf) and [reproduction steps](benchmarks/README.md)
- [Historical validation](validation.md) and [earlier test scripts](../validation/README.md)

See the [website guide](../website/README.md) to edit the public site.
