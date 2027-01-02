<p align="center">
  <a href="https://runbox.xyun.dev/"><img src="docs/assets/banner.svg" alt="Runbox — 为 AI Agent 提供持久的 Linux 工作区" width="100%"></a>
</p>

<p align="center">
  <a href="#解决现有代码沙箱的六个痛点">核心优势</a> ·
  <a href="#一键安装">一键安装</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#业务分组与多租户隔离">分组与多租户</a> ·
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

每个调用身份拥有独立 Linux UID、`0700` 私有工作目录与包安装空间。默认使用 `shared` 常驻容器，也可按业务分组或单次请求切换为 `dedicated`（按需启动、空闲休眠、流量自动唤醒）或 `ephemeral`（一次性断网容器，支持 gVisor `runsc` 与预热池）。单机与中小集群直接使用内置 SQLite 运行，无需额外部署外部数据库。[查看安全边界](docs/security.md) · [工作原理图解](https://runbox.xyun.dev/guide/architecture)

## 解决现有代码沙箱的六个痛点

| 开发者常见痛点 | 其他沙箱的做法 | Runbox 的原生做法 |
| --- | --- | --- |
| **多把静态密钥难管，换密码必须重启** | 环境变量堆多把明文密码，吊销或改权限得重启服务打断任务；或套重型 RBAC 解释器拖慢热路径 | **1 把主密钥 + 在线签发 `rb_<8位卡号>_<密钥>` 子令牌**。内存无锁位掩码（`< 15 ns`）+ `glob` 通配校验，支持**宽限期零停机轮换**与秒级作废；同时兼容 `RUNBOX_READONLY_TOKEN` 与独立入群令牌 `rbj_...` |
| **多业务与 SaaS 多租户绑死在一锅** | 整台机器只能跑同一套镜像与配额；或把 Token 死绑单一租户，上百个客户就要管上百把密钥 | **`Group -> Namespace -> Identity` 三层解耦**。不同业务按 `Group` 物理隔离容器池、镜像与目录（同 `Group` 即共享容器）；组内 SaaS 多租户自由传 `Namespace` 不受令牌限制；单机升集群 SDK 参数零改动 |
| **API Key 留在容器环境或被日志泄露** | 密钥写进容器环境变量长期驻留，Agent 跑一句 `env` 或报错栈就会把明文打印回前端和日志 | **单次执行级临时内存 `secrets` + 输出自动脱敏**。密钥只注入当次子进程内存、不落盘不驻留；`stdout`、流式事件与后台任务日志一旦出现密钥明文自动抹除为 `***` |
| **断网没法调模型，开网又打穿内网与云元数据** | `--network=none` 连外部 API 和包源都访问不了；普通桥接开网又让容器能扫内网数据库与 `169.254.169.254` 云凭据 | **默认 `public_only` 安全出网**。容器启动时由内核路由直接封锁 `RFC1918` 私有网段与 `169.254.0.0/16` 云元数据，并在就绪前永久卸载 `CAP_NET_ADMIN`；按分组可切 `public_only` / `none` / `full` |
| **跑 PyTorch / 浏览器莫名崩溃，被杀只给 `exit 137`** | Docker 默认 `64 MiB` `/dev/shm` 直接爆共享内存；NumPy / OpenBLAS 按宿主机总核数抢线程互卡；被杀分不清超时还是 OOM | **AI 负载开箱调优 + 结构化死因诊断**。按容器内存自动扩容 `/dev/shm`、默认收敛科学计算库线程数、挂载 `/proc` `hidepid=2` 防跨用户窥探，直接返回 `termination_reason`（`oom_killed` / `timeout` / `pids_limit` / `canceled`） |
| **云沙箱按秒计费贵，自建又要搭 K8s / microVM 全家桶** | 公有云沙箱冷启动慢、大文件反复走公网且数据出境难；自建方案强依赖裸金属 KVM、K8s 与外部数据库 | **单二进制三端自托管 + 裸盘直传双通道**。Linux / macOS / Windows 一条命令装好即带内置 SQLite 与 `/admin/` 管理台；热容器短命令中位 **3.09 ms**，大文件直写宿主机裸盘（单流下载 **1047.5 MiB/s**）且不唤醒休眠容器 |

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

**可选的 WSL2 模式**。只执行上面的 `irm` 下载脚本，然后运行 `.\install.ps1 -WSL2`，安装程序会在专用 Ubuntu 发行版里部署独立的 Docker Engine 和 Runbox。Windows 客户端访问 `http://127.0.0.1:38099`。不传该参数时，仍走原来的 Windows 安装流程。[安装与管理说明](docs/deployment.md#optional-windows-installation-in-wsl2)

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

## 业务分组与多租户隔离

同一台服务器既要接入多套不同后端系统，单个 SaaS 系统内部又有成百上千个企业租户时，Runbox 按 `Group -> Namespace -> Identity` 三层边界处理：

- **按 `Group`（业务分组）隔离不同系统**：每个分组拥有独立的容器池、镜像（`full` / `toolbox` / `minimal`）、CPU/内存配额、工作目录与出网策略（默认 `public_only`）。多个后端服务指定同一个 `Group` 即共享容器池；访问未创建的分组统一返回 `404 group_not_found`。
- **按 `Namespace`（多租户空间）隔离组内客户**：令牌不会硬锁死 `namespace`。多租户 SaaS 后端只需持有一把该分组的 `rb_<8位卡号>_<密钥>` 令牌，每次请求按租户传入 `namespace="tenant_a"` 与 `identity="user_42"` 即可隔离工作区。
- **在线签发、分级授权与零停机轮换**：通过 `/admin/` 网页管理台、`AdminClient` 或 CLI 按四种内置角色（`superadmin`、`group_admin`、`group_runner`、`group_viewer`）签发令牌；轮换时可指定 `grace_seconds` 宽限期，新旧令牌并行生效直至后端滚动更新完成：

```python
from runbox import AdminClient, Client, GroupNetworkMode, TokenRole

admin = AdminClient("http://127.0.0.1:8099", token=MASTER_TOKEN)

# 1. 创建独立容器池分组（默认 public_only 拦截内网与云元数据）
admin.create_group("uni-agent", image="full", cpus=4, memory_mb=4096,
                   network_mode=GroupNetworkMode.PUBLIC_ONLY)

# 2. 签发最小权限生产后端令牌（仅允许调用该分组数据接口，禁止登录后台）
issued = admin.create_role_token(TokenRole.GROUP_RUNNER, groups=["uni-agent"], label="prod-backend")

# 3. 组内自由切换多租户 namespace，并注入单次执行内存级脱敏密钥
agent_box = Client("http://127.0.0.1:8099", token=issued["token"],
                   namespace="tenant_acme", identity="user_42")
res = agent_box.exec("python3 run_task.py", secrets={"OPENAI_API_KEY": "sk-live-..."})

# 4. 保留 1 小时宽限期平滑轮换令牌（零停机切换）
rotated = admin.rotate_token(issued["id"], grace_seconds=3600)
```

### 给整个分组共享内置技能

进入 **Admin → 分组与令牌 → 业务分组 → 共享目录**。把 `builtin` 挂到 `skills`，选择“只挂载一级子目录”。用户能读取共享的 `skills/report`，也能在旁边创建自己的技能。平台可以通过 `AdminClient` 自动配置。参见[配置步骤与三套 SDK 示例](docs/shared-directories.md)。启用挂载前，请将服务端、Worker、运行镜像和 SDK 一起升级到 v0.6.12 或更高版本。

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

## 查看运行情况和管理文件

打开 `/admin/` 查看执行历史、排查失败原因和检查节点资源。进入**工作区管理**，点击**查看文件**，即可逐级浏览目录、用 Monaco 编辑文本，或批量复制、移动和删除文件。集群中的上传和下载由浏览器直连工作区所属的 Worker，遵循当前资源策略。[管理端使用指南](https://runbox.xyun.dev/guide/operations) · [AdminClient 接口](https://runbox.xyun.dev/guide/admin-api)

## 选择镜像

| 版本 | 固定标签 | 适用场景 |
| --- | --- | --- |
| minimal | `xy200303/runbox:v0.6.17-minimal` | Python、Node.js、Git、ripgrep 和 PDF 文本提取 |
| toolbox | `xy200303/runbox:v0.6.17-toolbox` | 原生编译、测试、代码检查和 TypeScript 开发 |
| full | `xy200303/runbox:v0.6.17` | [Typst、中文 LaTeX 和矢量图处理](https://runbox.xyun.dev/guide/latex)、LibreOffice、FFmpeg、Pandoc 和科学计算 |

三个版本使用相同 HTTP 与 MCP 接口，滚动标签为 `latest-minimal`、`latest-toolbox` 和 `latest`。[工具清单](docs/toolchain.md) · [部署与加固](https://runbox.xyun.dev/guide/deploy)

三种镜像都可用 pip、uv、npm、pnpm、Pixi 和 mise。比如在允许联网的工作区执行 `uv tool install ruff`，下次进入同一工作区就能直接运行 `ruff --version`。full 还为所有用户预装了 LibreOffice、FFmpeg 和 ffprobe。[查看安装示例](docs/toolchain.md#install-tools-without-root)

在 `full` 镜像的工作区内，运行 `typst compile note.typ note.pdf`，把输出扩展名换成 `.svg` 或 `.png` 即可导出图片。内置的 Typst 0.15.1 支持离线排版和 `typst query`，可用 `typst fonts --font-path ./fonts` 查看工作区字体。图形和文档处理还可使用 Inkscape、ImageMagick、PyMuPDF、Pillow、CairoSVG 和 fontTools。

从 `v0.6.8` 起，full 镜像支持用 LuaLaTeX 编译中文论文，并内置伪代码宏包、科学计量单位和多种专业字体。[字体清单与排版示例](https://runbox.xyun.dev/guide/latex)

## 运维与集群扩容

Runbox 只有 `server`（主节点）和 `worker`（计算从节点）两种角色。装好默认是单机 `server`，需要横向扩容时执行 `runbox cluster init --advertise https://box1.example.com:8099 --restart` 即可开启从节点接入，主节点不想跑容器可执行 `runbox schedule off`。计算机器通过 `runbox join` 加入后，业务端只需提供主节点的 HTTPS 地址、Token 和身份。SDK 自动识别集群，直连工作区归属节点上传文件、执行命令和下载结果。维护机器时可用 `runbox relocate` 在节点间在线流式热迁移工作区。[集群部署指南](https://runbox.xyun.dev/guide/cluster)

## 性能与使用边界

在 2 CPU、2 GiB 内存、回环网络与 tmpfs 的 Linux 容器内，预热后测量 60 次短命令，中位耗时为 **3.09 ms**。保持产物目录为空时，1 万个源文件下中位耗时为 **3.61 ms**，30 万个源文件下为 **3.78 ms**。在腾讯云 Ubuntu 24.04（2 vCPU / 2 GiB）宿主机实测中，`exec.sock` 代理附加中位开销为 **0.46 ms**，宿主机裸盘单连接上传与下载吞吐分别达到 **456.8 MiB/s** 与 **1047.5 MiB/s**。

[测试结果与局限](https://runbox.xyun.dev/validation) · [25 页基准测试 PDF 报告](https://runbox.xyun.dev/reports/runbox_benchmark_report.pdf) · [原始数据与复现脚本](docs/benchmarks/) · [上线检查清单](docs/production.md)

## 参与开发

宿主机服务入口在 [cmd/runboxd](cmd/runboxd)，运维命令在 [cmd/runbox](cmd/runbox)，容器内执行器在 [cmd/runbox-exec](cmd/runbox-exec)。核心代码按 `internal/{daemon,executor,cli,shared}` 分层，三端服务适配位于 `internal/cli/platform/{linux,darwin,windows}`，独立多语言 SDK 在 [sdk](sdk)，三端打包器在 [scripts/pkgbuild](scripts/pkgbuild)，官网在 [website](website)。提交代码前请运行 `make check`。

[架构设计](docs/architecture.md) · [工程文档](docs/README.md) · [贡献指南](CONTRIBUTING.md) · [报告安全问题](SECURITY.md) · [MIT 许可证](LICENSE)
