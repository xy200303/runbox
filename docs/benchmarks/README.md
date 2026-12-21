# Runbox 性能与安全测试报告

2026-12-21 的结果来自含未提交修改的工作区。PDF 使用 XeLaTeX 排版，章节结构和排版样式参照 TideGraph 技术报告。测量值来自 Runbox 自身的测试，未引入其他项目或历史版本的数据。

## 只编译本次报告

在仓库根目录或源码包解压后的根目录中执行以下命令。需要含 ctex、TikZ、tcolorbox 的 XeLaTeX 环境，以及 Windows 中文字体、Times New Roman 和 Cascadia Mono。图表已随源码提供。

```powershell
Set-Location docs/benchmarks
New-Item -ItemType Directory -Force -Path build | Out-Null
xelatex -interaction=nonstopmode -halt-on-error -output-directory=build runbox_benchmark_report.tex
xelatex -interaction=nonstopmode -halt-on-error -output-directory=build runbox_benchmark_report.tex
```

结果位于 `build/runbox_benchmark_report.pdf`。若需从数据重新生成 4 个矢量图和 `data/summary.json`，在此目录执行 `python -X utf8 render.py`。本次使用 Python 3.11 和 Matplotlib 3.10.8。正文、表格及结论为本次实测的固定快照。换用新结果后要同步更新这些内容。

## 复跑测试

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
