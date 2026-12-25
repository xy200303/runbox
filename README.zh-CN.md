<p align="center">
  <a href="https://runbox.xyun.dev/"><img src="docs/assets/banner.svg" alt="Runbox — 为 AI Agent 提供持久的 Linux 工作区" width="100%"></a>
</p>

<p align="center">
  <a href="#一键安装">一键安装</a> ·
  <a href="#快速开始">快速开始</a> ·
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

Runbox 是一个可自托管的 **AI Agent 代码沙箱**。宿主机运行 `runboxd` 守护服务，在本地磁盘直接处理高速文件上传下载与浏览器预签名直传，并通过本机 Unix 域套接字（Unix Domain Socket，`exec.sock`）驱动容器内的无状态执行器 `runbox-exec`。每个身份拥有独立 Linux UID、`0700` 私有目录和包安装空间。默认使用 `shared` 常驻容器，也可按策略或单次请求切换为 `dedicated`（每用户独立容器，空闲自动回收，来流量自动唤醒）或 `ephemeral`（一次性断网容器，可选 gVisor `runsc` 与空白预热池）。单机与中小集群直接用内置 SQLite 就能运行，无需额外部署外部数据库。

`shared` 模式适合内部编程助手、文档生成和半可信任务。运行互不信任的代码时，请开启 `ephemeral` 模式并配置 `runsc` 运行时。[查看安全边界](docs/security.md)

[Runbox 的工作原理](https://runbox.xyun.dev/guide/architecture) · 图解单机与集群架构、请求流程和故障恢复。

## 一键安装

在 Debian/Ubuntu（`.deb`）或 RHEL/Rocky/AlmaLinux/Fedora（`.rpm`）宿主机上执行一键脚本，自动安装 `runbox` 运维工具与 `runboxd.service` 守护服务。首次启动会在 `/etc/runbox/runboxd.env`（权限 `0600`）生成访问密钥，并在后台自动拉取 `xy200303/runbox:v0.5.0` 全功能沙箱镜像。

```bash
# 单机一键安装（宿主机已安装 Docker）
curl -fsSL https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh | sudo sh

# 裸机一键安装（宿主机未装 Docker 时自动安装并启动 Docker Engine）
curl -fsSL https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh | sudo sh -s -- --with-docker

# 查看服务、三态容器池与镜像就绪状态
sudo runbox status
sudo runbox doctor
```

传入脚本参数可直接初始化内置 SQLite 主从集群，或指定更轻量的默认池镜像：

```bash
# 1. 在首台机器一键安装主节点（内置 SQLite，默认同时参与本机任务调度）
curl -fsSL https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh | \
  sudo sh -s -- --role primary --advertise https://node1.example.com:8099

# 2. 在新增计算宿主机一键安装并自动加入主节点
curl -fsSL https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh | \
  sudo sh -s -- \
  --controller https://node1.example.com:8099 \
  --join-token rbj_... \
  --advertise https://node2.example.com:8099
```

| 脚本参数 | 作用 |
| --- | --- |
| `--with-docker` | 宿主机缺少 `docker` 时自动安装并启动 Docker Engine |
| `--image full\|minimal\|toolbox` | 预设容器池默认拉取的镜像版本（默认 `full`） |
| `--role standalone\|primary\|worker` | 写入 `/etc/runbox/runboxd.env` 中的 `RUNBOX_ROLE` 并重启服务 |
| `--controller <url> --join-token <tok> --advertise <url>` | 安装完成后立即调用 `runbox join` 加入指定主节点 |
| `--version v0.5.0` | 安装指定版本（省略时自动获取最新 Release） |

也可以直接下载 `.deb` 或 `.rpm` 安装包，用系统包管理器安装：

```bash
# Debian / Ubuntu（ARM64 机器将 amd64 换为 arm64）
curl -fLO https://github.com/xy200303/runbox/releases/download/v0.5.0/runbox_0.5.0_amd64.deb
sudo apt-get install -y ./runbox_0.5.0_amd64.deb

# RHEL / Rocky / AlmaLinux / Fedora（ARM64 机器将 x86_64 换为 aarch64）
curl -fLO https://github.com/xy200303/runbox/releases/download/v0.5.0/runbox-0.5.0-1.x86_64.rpm
sudo dnf install -y ./runbox-0.5.0-1.x86_64.rpm
```

## 快速开始

如果已通过上面的一键脚本完成宿主机安装，先在当前终端读取自动生成的业务密钥：

```bash
export RUNBOX_TOKEN="$(sudo sed -n 's/^RUNBOX_TOKEN=//p' /etc/runbox/runboxd.env)"
curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8099/ready
```

如果在本地开发机（如 macOS 或 Windows Docker Desktop）直接试用单容器模式，请运行以下命令：

```bash
export RUNBOX_TOKEN="$(openssl rand -hex 32)"

docker run -d --name runbox \
  --read-only \
  --tmpfs /tmp:rw,exec,nosuid,size=512m \
  --cap-drop ALL \
  --cap-add CHOWN --cap-add FOWNER --cap-add SETUID \
  --cap-add SETGID --cap-add DAC_OVERRIDE --cap-add KILL \
  --security-opt no-new-privileges:true \
  -p 127.0.0.1:8099:8099 \
  --cpus 2 --memory 2g --pids-limit 256 \
  -e RUNBOX_TOKEN \
  -v runbox-050-data:/workspace \
  xy200303/runbox:v0.5.0

curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8099/ready
```

用 `alice` 身份运行 Python，再发起一次独立请求读取文件。第一条响应中的 `exit_code` 应为 `0`，第二条命令会打印 `42`。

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

`RUNBOX_TOKEN` 应保存在服务端。业务 Token 可在授权的命名空间内选择身份。对外提供服务时，网关应去掉客户端传入的身份头，按认证会话写入身份。[部署与加固](https://runbox.xyun.dev/guide/deploy)

## 接入 Agent

| 任务 | 调用方式 |
| --- | --- |
| 搜索和阅读代码 | 通过执行接口运行 `rg -n`、`rg --json` 或 `git diff`，再用 `GET /v1/text` 按行读取 |
| 编辑文件 | 写入 UTF-8、精确替换文本，或通过 `POST /v1/patch` 检查并应用多文件 Git 补丁 |
| 跟踪构建 | 用 `POST /v1/exec/stream` 读取 NDJSON 事件，断线后仍要继续运行的任务用 `POST /v1/jobs` |
| 交互调试 | 通过 `/v1/terminal` 建立 WebSocket 连接，操作 Linux PTY |
| 使用 MCP | 连接 `/mcp` 的 Streamable HTTP 服务，通过 `tools/list` 获取工具 |
| 传输文件 | 通过 HTTP 流式上传、分段下载文件，或把目录打包成 tar 下载 |

### SDK

| 语言 | 安装 | 流式上传 / 下载 |
| --- | --- | --- |
| [Python](sdk/python) | `python -m pip install runbox-sdk` | `upload_stream` / `open_path` |
| [Node.js](sdk/node) | `npm install runbox-sdk` | `uploadStream` / `openPath` |
| [Go](sdk/go) | `go get github.com/xy200303/runbox/sdk/go` | `Upload` / `OpenPath` |

下面用 Python 客户端修改一行代码并执行。写入无需提供版本号，并发修改同一个文件时由调用方协调顺序。

执行命令和读写文件用 `Client`，默认连接 8099。管理设置和授权用 `AdminClient`，默认连接 8100。[三种语言的初始化示例](https://runbox.xyun.dev/guide/clients) · [选择 Token](https://runbox.xyun.dev/guide/tokens) · [网页直传流程图](https://runbox.xyun.dev/guide/transfers)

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

Python 接入 MCP 时安装 `python -m pip install 'runbox-sdk[mcp]'`。通过 `GET /v1/capabilities` 检查服务端能力。[三种 SDK 方法对照](docs/agent-api.md) · [运行示例](examples/) · [文件读写与命令执行](docs/agent-file-operations.zh-CN.md)

## 选择镜像

| 版本 | 固定标签 | 适合 |
| --- | --- | --- |
| minimal | `xy200303/runbox:v0.5.0-minimal` | Python、Node.js、Git、ripgrep 和 PDF 文本提取 |
| toolbox | `xy200303/runbox:v0.5.0-toolbox` | 原生编译、测试、代码检查和 TypeScript 开发 |
| full | `xy200303/runbox:v0.5.0` | [中文 LaTeX 和 PDF 生成](https://runbox.xyun.dev/guide/latex)、LibreOffice、Pandoc 和科学计算 |

三个版本使用相同接口。对应的滚动标签为 `latest-minimal`、`latest-toolbox` 和 `latest`。宿主机可随时执行 `sudo runbox pull minimal --save` 切换默认池镜像。[工具清单](docs/toolchain.md) · [安装与构建](docs/deployment.md)

## 运维与扩容

宿主机 `runboxd` 通过 `:8099` 单端口同时承载本地裸盘文件流与本机 `exec.sock` 执行转发，并在 `127.0.0.1:8100` 提供独立的 [Admin](https://runbox.xyun.dev/guide/operations) 管理端。将主节点设为 `RUNBOX_ROLE=primary` 即可基于内置 SQLite 组建集群，主节点默认同时参与本机调度。新机器执行 `sudo runbox join <primary-url> --token <join-token> --advertise <worker-url> --restart` 加入集群，维护时可用 `runbox relocate` 在宿主机之间在线流式迁移工作区。需要多主双活时可切换 PostgreSQL 与 Redis。[集群部署](https://runbox.xyun.dev/guide/cluster)让 SDK 直连归属宿主机，数据流不经主节点转发。

## 性能与使用边界

在 2 CPU、2 GiB 内存、回环网络与 tmpfs 的 Linux 开发容器内，预热后测量 60 次短命令，中位耗时为 **3.09 ms**。另一次规模测试保持产物目录为空，1 万个源文件时中位耗时为 **3.61 ms**，30 万个文件时为 **3.78 ms**。

默认由调用方协调并发，可在线配置节点和身份预算、磁盘余量和 inode 低水位。磁盘硬上限由数据卷提供。后台任务、内存日志和解释器会话在重启时结束。

[测试结果与局限](https://runbox.xyun.dev/validation) · [13 页 PDF 报告](https://runbox.xyun.dev/reports/runbox_benchmark_report.pdf) · [原始数据与复现步骤](docs/benchmarks/) · [上线检查清单](docs/production.md)

## 参与开发

宿主机服务入口在 [cmd/runboxd](cmd/runboxd)，运维命令在 [cmd/runbox](cmd/runbox)，容器内无状态执行器在 [cmd/runbox-exec](cmd/runbox-exec)。容器池、执行与存储逻辑在 [internal](internal)，镜像与 `.deb`/`.rpm` 打包在 [deploy](deploy)，中英文 Fumapress 官网在 [website](website)。提交 PR 前请运行 `make check`。

[架构设计](docs/architecture.md) · [工程文档](docs/README.md) · [贡献指南](CONTRIBUTING.md) · [报告安全问题](SECURITY.md) · [MIT 许可证](LICENSE)
