<p align="center">
  <a href="https://runbox.xyun.dev/"><img src="docs/assets/banner.svg" alt="Runbox — 为 AI Agent 提供持久的 Linux 工作区" width="100%"></a>
</p>

<p align="center">
  <a href="#一键安装">一键安装</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#多业务空间隔离">业务空间</a> ·
  <a href="https://runbox.xyun.dev/guide/agent">Agent 接入</a> ·
  <a href="https://runbox.xyun.dev/guide/api">HTTP API</a> ·
  <a href="https://runbox.xyun.dev/validation">测试报告</a> ·
  <a href="https://hub.docker.com/r/xy200303/runbox/tags">Docker Hub</a> ·
  <a href="README.md">English</a>
</p>

<p align="center">
  <a href="https://github.com/xy200303/runbox/actions/workflows/ci.yml"><img src="https://github.com/xy200303/runbox/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/xy200303/runbox/releases/latest"><img src="https://img.shields.io/github/v/release/xy200303/runbox?color=1c50f6" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-1c50f6" alt="MIT"></a>
</p>

# Runbox

Runbox 是一个可自托管的 AI Agent 代码沙箱，支持 Linux、macOS 与 Windows 三端宿主机部署。宿主机运行 `runboxd` 服务，通过单一端口 `:8099` 同时提供裸盘高速文件传输、`/mcp` 工具流、命令执行与 `/admin` 网页管理台。容器内无状态执行器 `runbox-exec` 不监听任何 TCP 端口，仅监听 `0700` 权限的 `exec.sock`（Linux 直连宿主机挂载套接字，macOS 与 Windows 直接复用 Docker 管道 `vsock` 长连接流）。

每个调用身份拥有独立 Linux UID、`0700` 私有工作目录与包安装空间。默认使用 `shared` 常驻容器，也可按业务空间或单次请求切换为 `dedicated`（按需启动、空闲休眠、流量自动唤醒）或 `ephemeral`（一次性断网容器，支持 gVisor `runsc` 与预热池）。单机与中小集群直接使用内置 SQLite 运行，无需额外部署外部数据库。[查看安全边界](docs/security.md) · [工作原理图解](https://runbox.xyun.dev/guide/architecture)

## 一键安装

重跑安装脚本会自动识别已安装版本并保留配置文件、全部密钥与工作区无损升级；安装时自动复用系统 Docker 已配置的镜像加速源。

**Linux（`.deb` / `.rpm`）与 macOS（Intel / Apple Silicon）**：

```bash
# 国内高速源（Gitee Release CDN）
curl -fL --progress-bar https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.sh -o install.sh && sudo sh install.sh

# 海外源（GitHub）
curl -fL --progress-bar https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && sudo sh install.sh
```

**Windows（x64 / ARM64，PowerShell）**：

```powershell
# 国内高速源（Gitee）
irm https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.ps1 -OutFile install.ps1; .\install.ps1

# 海外源（GitHub）
irm https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.ps1 -OutFile install.ps1; .\install.ps1
```

安装完成后，服务启停、业务空间密钥、镜像切换与集群扩容均通过 `runbox` 命令或 `http://127.0.0.1:8099/admin/` 网页管理台完成：

| 常用命令 | 作用 |
| --- | --- |
| `runbox setup` / `runbox upgrade` | 打开交互式配置向导，或原地升级宿主机程序与沙箱镜像 |
| `runbox start` / `stop` / `restart` | 启动、停止、重启后台服务（`systemd` / `launchd` / Windows Service） |
| `runbox status` / `runbox doctor` | 查看运行健康度、容器池状态与 Docker 镜像加速源诊断 |
| `runbox token` / `runbox token --raw` | 查看主密钥与 `/admin/` 管理台地址，或输出纯文本供环境变量引用 |
| `runbox token create bi --dir /data/bi --isolated` | 新建独立业务空间的 `RUNBOX_TOKEN`（独立目录与专属容器） |
| `runbox cluster init --advertise <url> --restart` | 将单机无损开启为内置 SQLite 集群主节点，历史工作区保留在本机 |
| `runbox join-command` / `runbox join` | 在主节点生成从节点加入命令，或将新机器作为 `worker` 接入集群 |
| `runbox pull [full\|toolbox\|minimal] --save` | 拉取并切换默认沙箱镜像 |

## 快速开始

导出本机自动生成的主密钥并验证服务就绪：

```bash
export RUNBOX_TOKEN="$(sudo runbox token --raw)"
curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8099/ready
```

用 `alice` 身份运行 Python 生成文件，再通过宿主机高速通道直接读取结果：

```bash
curl -fsS http://127.0.0.1:8099/v1/exec \
  -H "Authorization: Bearer $RUNBOX_TOKEN" \
  -H "X-Runbox-Identity: alice" \
  -H "Content-Type: application/json" \
  -d '{"command":"mkdir -p out && python3 -c \"print(6 * 7)\" > out/answer.txt"}'

curl -fsS "http://127.0.0.1:8099/v1/path?path=out/answer.txt" \
  -H "Authorization: Bearer $RUNBOX_TOKEN" \
  -H "X-Runbox-Identity: alice"
```

## 多业务空间隔离

同一台服务器接入多个后端业务时，Runbox 直接用不同的 `RUNBOX_TOKEN` 代表不同的业务空间，调用端无需传额外的分组请求头：

- **多个业务共用环境**：让它们配置同一把 `RUNBOX_TOKEN`，各自传入用户 `identity` 即可按 UID 隔离。
- **业务之间物理隔离**：新建一把业务专属 `RUNBOX_TOKEN`，绑定独立宿主机目录、镜像与容器配额（业务密钥仅能访问自身空间的数据接口，无法访问 `/admin`）：

```bash
# 为 BI 业务创建独立目录与 4C4G 专属 full 容器
sudo runbox token create bi --dir /data/bi --isolated --image full --cpus 4 --memory 4096

# 为办公业务创建共享目录与 minimal 轻量容器
sudo runbox token create office --dir /data/office --image minimal

# 查看、在线调整配额或吊销空间密钥
sudo runbox token list
sudo runbox token update bi --memory 8192 --idle-ttl 30m
sudo runbox token revoke office
```

## 接入 Agent 与 SDK

| 语言 | 安装 | 流式上传 / 下载 |
| --- | --- | --- |
| [Python](sdk/python) | `python -m pip install runbox-sdk` | `upload_stream` / `open_path` |
| [Node.js](sdk/node) | `npm install runbox-sdk` | `uploadStream` / `openPath` |
| [Go](sdk/go) | `go get github.com/xy200303/runbox/sdk/go@latest` | `Upload` / `OpenPath` |

`Client` 与 `AdminClient` 默认均连接 `8099` 单一端口。[初始化示例](https://runbox.xyun.dev/guide/clients) · [空间与密钥说明](https://runbox.xyun.dev/guide/tokens) · [浏览器预签名直传](https://runbox.xyun.dev/guide/transfers)

```python
import os
from runbox import Client

sandbox = Client(
    base_url="http://127.0.0.1:8099",
    token=os.environ["RUNBOX_TOKEN"],
    identity="alice",
)
sandbox.write_text("hello.py", "print('hello')\n")
sandbox.edit_text("hello.py", [
    {"old_text": "hello", "new_text": "Runbox", "start_line": 1}
])
print(sandbox.exec("python3 hello.py")["stdout"])  # Runbox
```

Python 接入 MCP 时安装 `python -m pip install 'runbox-sdk[mcp]'`。[SDK 方法对照](docs/agent-api.md) · [代码示例](examples/)

## 选择镜像

| 版本 | 固定标签 | 适用场景 |
| --- | --- | --- |
| minimal | `xy200303/runbox:v0.6.0-minimal` | Python、Node.js、Git、ripgrep 和 PDF 文本提取 |
| toolbox | `xy200303/runbox:v0.6.0-toolbox` | 原生编译、测试、代码检查和 TypeScript 开发 |
| full | `xy200303/runbox:v0.6.0` | [中文 LaTeX 和 PDF 生成](https://runbox.xyun.dev/guide/latex)、LibreOffice、Pandoc 和科学计算 |

三个版本使用相同 HTTP 与 MCP 接口，滚动标签为 `latest-minimal`、`latest-toolbox` 和 `latest`。[工具清单](docs/toolchain.md) · [部署与加固](https://runbox.xyun.dev/guide/deploy)

## 运维与集群扩容

Runbox 只有 `server`（主节点）和 `worker`（计算从节点）两种角色。装好默认是单机 `server`，需要横向扩容时执行 `runbox cluster init --advertise https://box1.example.com:8099 --restart` 即可开启从节点接入，主节点不想跑容器可执行 `runbox schedule off`。计算机器通过 `runbox join` 加入后，SDK 会直接与归属节点传输文件与执行流；维护机器时可用 `runbox relocate` 在节点间在线流式热迁移工作区。[集群部署指南](https://runbox.xyun.dev/guide/cluster)

## 性能与使用边界

在 2 CPU、2 GiB 内存、回环网络与 tmpfs 的 Linux 容器内，预热后测量 60 次短命令，中位耗时为 **3.09 ms**。保持产物目录为空时，1 万个源文件下中位耗时为 **3.61 ms**，30 万个源文件下为 **3.78 ms**。在腾讯云 Ubuntu 24.04（2 vCPU / 2 GiB）宿主机实测中，`exec.sock` 代理附加中位开销为 **0.46 ms**，宿主机裸盘单连接上传与下载吞吐分别达到 **456.8 MiB/s** 与 **1047.5 MiB/s**。

[测试结果与局限](https://runbox.xyun.dev/validation) · [25 页基准测试 PDF 报告](https://runbox.xyun.dev/reports/runbox_benchmark_report.pdf) · [原始数据与复现脚本](docs/benchmarks/) · [上线检查清单](docs/production.md)

## 参与开发

宿主机服务入口在 [cmd/runboxd](cmd/runboxd)，运维命令在 [cmd/runbox](cmd/runbox)，容器内执行器在 [cmd/runbox-exec](cmd/runbox-exec)。核心代码按 `internal/{daemon,executor,cli,shared}` 分层，三端服务适配位于 `internal/cli/platform/{linux,darwin,windows}`，独立多语言 SDK 在 [sdk](sdk)，三端打包器在 [scripts/pkgbuild](scripts/pkgbuild)，官网在 [website](website)。提交代码前请运行 `make check`。

[架构设计](docs/architecture.md) · [工程文档](docs/README.md) · [贡献指南](CONTRIBUTING.md) · [报告安全问题](SECURITY.md) · [MIT 许可证](LICENSE)
