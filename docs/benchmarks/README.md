# Runbox 历史性能与安全测试报告

[如何评测 Runbox](evaluation.md) 介绍了当前的 Sandbox Bench、Harbor 和 Inspect AI 接入及复现步骤。

本页保存历史报告。复跑旧版服务、探针和打包脚本时，请使用对应版本的源码及目录结构。
下文中的旧脚本可在[归档提交](https://github.com/xy200303/runbox/tree/025485c99a45e6fdafd0a559f6bbc2fd921a16d7/scripts/benchmarks)查阅，早期版本中的目录名为 `validation`。

## v0.5.0 测量与复现

2026-12-25 在 Linux amd64（Docker Desktop WSL2，2 CPU / 2 GiB）上对 `v0.5.0` 正式版二进制（`runboxd` 与 `runbox-exec`）完成全量基准与三态容器池实测，原始记录位于 [data/v0.5.0](data/v0.5.0)，独立 Linux 6.8 QEMU 内核隔离日志采自发版流水线（Run `#51761621522`）。报告源码为 [runbox_v050.tex](runbox_v050.tex)，共 25 页、14 张统计与流向图、29 张表及 7 份原始样本 SHA-256 证据索引。

在本目录执行以下命令可从保存的原始样本重算统计表、重绘全部 PDF/SVG 矢量图、编译三轮 XeLaTeX、校验目录书签与摘要，并同步打包更新官网报告与源码压缩包：

```powershell
python -X utf8 summarize_v050.py
python -X utf8 render_v050.py
python ../../tests/integration/verify_soak.py data/v0.5.0/soak.jsonl
New-Item -ItemType Directory -Force -Path build | Out-Null
1..3 | ForEach-Object {
  xelatex -interaction=nonstopmode -halt-on-error -no-shell-escape -output-directory=build runbox_v050.tex
  if ($LASTEXITCODE) { throw "XeLaTeX failed" }
}
python -X utf8 package_v050.py
```

宿主机三态容器池、裸盘预签名直传（含休眠 `dedicated` 容器零唤醒）、`ephemeral` 待命预热池加速与内置 SQLite 主从在线流式热迁移探针位于 `scripts/benchmarks/v050_pool_probe.py`，历史 `v0.4.0` 样本与脚本完整保留在 `data/v0.4.0/` 与 `*_v040.py` 中以便独立对照。

---

## v0.4.0 测量与复现

2026-12-22 至 23 日在本地 Linux 开发镜像上挂载同一个服务程序，记录见 [data/v0.4.0](data/v0.4.0)。性能统计来自该开发构建。镜像构建与工具清单在 [CI](https://github.com/xy200303/runbox/actions/workflows/ci.yml) 中单独核验。`environment.json` 区分开发镜像与实际执行的二进制。报告源码为 [runbox_v040.tex](runbox_v040.tex)，沿用历史版的双语摘要、两级目录、`report-style.tex` 和证据附录。报告包含 11 张统计图、1 张数据流向图和 25 张表。`render_v040.py` 根据保存的样本重绘统计图，数据流向图由 TikZ 绘制。

在本目录执行以下命令生成统计、矢量图和报告。请准备 Python 3.11、Matplotlib 3.10.8、含 ctex、TikZ、tcolorbox 的 XeLaTeX，以及 Windows 中文字体（含 SimHei）、Times New Roman 和 Cascadia Mono。

```powershell
python -X utf8 summarize_v040.py
python -X utf8 render_v040.py
New-Item -ItemType Directory -Force -Path build | Out-Null
1..3 | ForEach-Object {
  xelatex -interaction=nonstopmode -halt-on-error -no-shell-escape -output-directory=build runbox_v040.tex
  if ($LASTEXITCODE) { throw "XeLaTeX failed" }
}
python ../../tests/integration/verify_soak.py data/v0.4.0/soak.jsonl
```

运行 `python -X utf8 verify_v040.py` 可检查重编后的 PDF。需要安装 `pypdf` 6.x。脚本核对 20 页正文与附录、53 个目录跳转和书签、12 个图题、25 个表题与 6 份样本摘要。也可将待检查 PDF 的文件路径作为参数传给脚本。

运行 `python -X utf8 package_v040.py` 可在仓库中更新官网 PDF、4 张增补图和源文件包。下载源码包的读者只需要前面的编译和验证步骤。归档内集成脚本随当前源码维护，新增的预签名链接测试与 Admin 命名调整发生在采样之后，不改变报告中的原始记录。

## 增补测试

12 月 23 日沿用原服务二进制，`scripts/benchmarks/interaction_probe.py` 记录会话、文本分页、产物扫描、连接复用和 Admin 查询的逐次耗时。用 `data/v0.4.0/interaction.json` 中的镜像与二进制摘要核对环境。下例在仓库根目录的 Bash 运行，先设置本地开发镜像名 `IMAGE` 和服务程序绝对路径 `BINARY`。新样本写到独立文件，避免覆盖历史数据。

```bash
docker run --rm --network none --read-only --cpus=2 --memory=2g --pids-limit=256 \
  --security-opt no-new-privileges:true --tmpfs /tmp:rw,exec,nosuid,size=1024m,nr_inodes=600000 \
  -e BENCHMARK_IMAGE="$(docker image inspect --format '{{.Id}}' "$IMAGE")" \
  -e PYTHONDONTWRITEBYTECODE=1 -v "$PWD/validation:/v:ro" \
  -v "$BINARY:/usr/local/bin/runboxd:ro" --entrypoint /usr/local/bin/tini \
  "$IMAGE" -- python3 /v/interaction_probe.py > interaction-new.json
```

复跑性能测量时，按[单机指南](https://github.com/xy200303/runbox/blob/228df19cef3410abaec0b76d6157008eb29610ee/docs/standalone-v0.4.0.zh-CN.md#复现实测)的 Linux 容器参数，使用 tini 启动 `python3 /v/workspace_scale.py`、`python3 /v/report_probe.py` 和 `python3 /v/gateway_parallel.py --clients 8 --compare-outputs`。各脚本标准输出是对应同名 JSON。每次使用新容器，保留 2 CPU、2 GiB、1 GiB tmpfs 和 600000 inode 设置。先另存历史数据。协议、策略、集群和浏览器验证见 `tests/integration`。短测仅用于验证本轮操作的完整性及资源回收。

本轮单机集成在开发镜像上只读挂载服务和 BPF 对象，运行 16 项用例，包含完整工具清单和中文编译。三份 Dockerfile 已用 `docker build --check` 验证。正式镜像构建后，运行 `make test-integration TEST_IMAGE=runbox:ci-full TEST_VARIANT=full` 核对工具清单，并分别替换为相应的 `minimal` 与 `toolbox` 镜像和参数。详情见 [image-checks.txt](data/v0.4.0/image-checks.txt)。

## 冷启动和路由缓存

在仓库根目录安装本地 Python SDK，并按[集群联调指南](https://github.com/xy200303/runbox/blob/228df19cef3410abaec0b76d6157008eb29610ee/docs/cluster-v0.4.0.zh-CN.md)准备镜像。执行 `TEST_IMAGE=runbox:ci PYTHONPATH=sdk/python/src python tests/integration/route_latency.py`。脚本新建双 Worker 集群并在结束后移除测试资源。以开发镜像复测时可以传入 `RUNBOX_TEST_BINARY` 对应的 Linux 服务程序路径。程序会记录该文件的 SHA-256，使用镜像内程序时该值为空，归档前应核对实际构建产物。

[本轮记录](data/v0.4.0/route_latency.json)包括一次冷启动和四组独立计时，每组 32 次。冷启动从创建集群测试资源开始，包含临时证书、数据库、Redis、Controller 和两台 Worker 的初始化。Python SDK 使用同一连接池，依次解析并访问 32 个新身份，再重复访问相同身份。命令计时从显式解析后开始，包含 Worker 响应。缓存命中耗时只计算 SDK 的本地查找。Controller 的解析计数两轮分别增加 32 和 0。每组 32 个样本的 P99 对应最大值。

## 在独立 Linux 内核复核资源限制

在完整仓库根目录运行下列命令。需要 Linux x86_64、Go 1.26、QEMU、静态 BusyBox、GNU cpio、Clang、libbpf 头文件及支持 cgroup v2 和 BPF 的可读内核镜像。可执行文件均在本地生成，源码压缩包只提供测试和测量材料。`KERNEL_IMAGE` 指向 Linux bzImage 文件，CI 在临时目录解包 Ubuntu 的内核软件包。

```sh
mkdir -p output/v040-linux
clang -O2 -g -target bpfel -I/usr/include/$(uname -m)-linux-gnu \
  -c deploy/network/policy.bpf.c -o output/v040-linux/policy.bpf.o
BPF_OBJECT="$PWD/output/v040-linux/policy.bpf.o" \
  KERNEL_IMAGE="$KERNEL_IMAGE" sh tests/kernel/run.sh
```

[内核记录](data/v0.4.0/kernel.txt)来自 QEMU 8.2.2、Linux 6.8.0-155、2 个虚拟 CPU 和 512 MiB 内存。来宾无外部网卡、宿主机目录和持久磁盘。测试把两个普通 UID 的进程放入独立资源组。先核对 CPU 节流和 PID 拒绝，再单测 16 MiB 硬上限下的 32 MiB 读取。首次试运行叠加了 CPU 与内存软限制，命令先到超时，未用该次退出推断 OOM。最终用例要求实际观测到 `memory.events` 的 OOM 终止，且对照身份命令继续成功。

网络测试将 `192.0.2.1` 路由到来宾回环设备。每项仅发送 128 个 1200 字节的 UDP 载荷。eBPF 计数包含报文头。开放与允许列表放行该地址，禁网与仅公网拒绝该地址。单独对每个方向施加 512 B/s 与 64 KiB 突发额度，校验接收、丢弃及限速计数。每次测量的丢包和 CPU 节流时间会变化。脚本要求全部测试组通过且输出 `RUNBOX_KERNEL_OK`。

## v0.4.0 开发版混合负载

先按[集群联调指南](https://github.com/xy200303/runbox/blob/228df19cef3410abaec0b76d6157008eb29610ee/docs/cluster-v0.4.0.zh-CN.md)准备 Linux 测试镜像、PostgreSQL 17 与 Redis 7。测试使用独立容器、临时证书和临时卷。每个 Runbox 容器限制为 1 核、384 MiB 和 160 个进程。日志按容器轮转，产物写入仓库的 `output/v040-linux/soak-*.jsonl`。运行期间保持主机唤醒和 Docker 可用。

```sh
make test-soak TEST_IMAGE=runbox:dev-040
```

默认运行 45 秒，集群启动和退出检查单独计时。每 5 秒由两个命名空间下的四个身份并发向两个 Worker 发送请求。每轮上传 1、16 或 64 KiB，执行命令核对摘要并逐字节核对下载。按轮次交错创建和取消任务。测试期间重新解析访问凭据，核对归属未变。采样时用管理端检查任务与排队，分别记录进程常驻内存、文件描述符、容器内存峰值、子进程和僵尸进程。窗口时延包括本地 HTTPS 建连。该负载用来发现资源累积问题，吞吐能力需要独立测量。

执行 `python tests/integration/verify_soak.py output/v040-linux/soak-时间戳.jsonl` 核对窗口连续性、请求总数和资源变化。该命令拒绝缺少完成记录、采样缺失或时长未达到请求值的记录。

验收时核对镜像摘要、持续时间和最后一行的 `event=complete`。复查每个采样窗口的延迟与资源变化，比较停止请求 23 秒后的 `drained` 与 `baseline`。测试退出前清理本次创建的容器与卷。进程重启、内存耗尽导致进程被杀、僵尸进程、空闲后残留的用户进程、请求错误或超过 120 秒的轮次间隔都会导致失败。[本轮短测](data/v0.4.0/soak.jsonl)覆盖 9 轮、116 次数据请求。两台 Worker 的文件描述符均从 12 增至 18，空闲后恢复为 12。该结果仅描述短测期间的表现。

## 编译 2026-12-21 的历史报告

2026-12-21 的结果来自含未提交修改的工作区。PDF 使用 XeLaTeX 排版，章节结构和排版样式参照 TideGraph 技术报告。测量值来自 Runbox 自身的测试，未引入其他项目或历史版本的数据。

旧版资料留在仓库中。请在仓库根目录执行以下命令。需要含 ctex、TikZ、tcolorbox 的 XeLaTeX 环境，以及 Windows 中文字体（含 SimHei）、Times New Roman 和 Cascadia Mono。图表已随源码提供。

```powershell
Set-Location docs/benchmarks
New-Item -ItemType Directory -Force -Path build | Out-Null
xelatex -interaction=nonstopmode -halt-on-error -output-directory=build runbox_benchmark_report.tex
xelatex -interaction=nonstopmode -halt-on-error -output-directory=build runbox_benchmark_report.tex
```

结果位于 `build/runbox_benchmark_report.pdf`。若需从数据重新生成 4 个矢量图和 `data/summary.json`，在此目录执行 `python -X utf8 render.py`。本次使用 Python 3.11 和 Matplotlib 3.10.8。正文、表格及结论为本次实测的固定快照。换用新结果后要同步更新这些内容。

## 复跑早期版本的测试

以下命令针对本节报告生成时的源码，使用该版本中的 `validation/` 路径。在当前版本验证服务和 SDK，请改用[集成测试步骤](evaluation.md)。

必须在完整 Runbox 仓库中运行。报告源码包只包含报告、绘图程序、测量脚本和数据，不包含完整服务源码或 Docker 镜像。需要 Go 及支持竞态检测的 C 编译器、Python、Node.js、Docker、已安装依赖的 Python 和 Node.js SDK，以及本地 Runbox 完整工具镜像。以仓库根目录为起点，两个阶段顺序执行。先归档现有 `docs/benchmarks/data` 以免覆盖。

```powershell
python -X utf8 validation/report_suite.py suite --base runbox:agent-dev
python -X utf8 validation/report_suite.py measure --base runbox:agent-dev
python -X utf8 docs/benchmarks/render.py
```

- `suite` 在宿主机运行 Go 竞态测试、覆盖率统计、静态与格式检查和 SDK 单元测试。在 Linux 容器内运行 7 个内部包与镜像集成测试，然后通过宿主机的回环地址进行 Python 和 Node.js 联调。
- `measure` 先运行独立扫描微基准，再用 `validation/report_probe.py` 在隔离容器内依次检查访问控制、测量单次延迟、文件往返、中文编译和并发吞吐。容器使用独立的临时文件系统，覆盖入口时保留 tini。执行需要镜像中包含 `/usr/local/bin/tini` 和完整开发工具。
- 测试脚本会用当前源码交叉编译 Linux 服务，校验镜像中的可执行文件。若二者不同，脚本以指定本地镜像为基础构建替换服务二进制的临时镜像。镜像 ID、服务摘要和代码指纹写入每份环境记录。
- 代码指纹由 `validation/report_suite.py` 的 `fingerprint()` 生成。输入为 `cmd`、`internal`、`sdk`、`go.mod`、`go.sum`、`tests/integration` 和 `deploy` 下受 Git 跟踪或未忽略的现有文件。按路径排序后，依次拼接 UTF-8 路径、空字节和文件的二进制 SHA-256 摘要，再对结果计算 SHA-256。换行符和测试夹具也会影响它。

## 留存的证据

| 文件 | 用途 |
| --- | --- |
| `data/suite.json` | 最后一轮的逐项结果、覆盖率、退出状态和 SDK 测试输出。Go 顶层用例按包和测试名去重，子测试不重复相加 |
| `data/before_fixture.json` | 首次 Linux runner 测试的 10 项失败和诊断摘录 |
| `data/before_init.json` | 调整临时目录后、恢复 tini 前的 1 项失败和诊断摘录 |
| `data/probe.json` | 安全控制项期望值与实测值、逐次延迟、文件摘要和逐轮并发数据。原始字段 `bounded_bytes` 由 Python 的 `len(str)` 采集，记录 Unicode 字符数，不能当作编码后的字节数 |
| `data/scans.json` | 两种目录规模各 5 轮的 Go 微基准输出 |
| `data/summary.json` | 从最终测量值重新计算的分位数、成功吞吐、拒绝率和文件传输结果 |

安全检查使用临时身份与随机密钥，记录未保存密钥和实际任务 ID。覆盖范围限于报告列出的方法和输入。两份早期失败记录用于追踪测试环境修正，不纳入最终通过数量。
