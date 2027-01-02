<p align="center">
  <a href="https://runbox.xyun.dev"><img src="docs/assets/banner.svg" alt="Runbox — 为 AI 智能体提供持久的 Linux 工作区" width="100%"></a>
</p>

<p align="center">
  <a href="https://github.com/xy200303/runbox/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/xy200303/runbox?color=2455dc"></a>
  <a href="https://hub.docker.com/r/xy200303/runbox"><img alt="Docker Hub" src="https://img.shields.io/docker/pulls/xy200303/runbox?color=2455dc"></a>
  <a href="https://pypi.org/project/runbox-sdk/"><img alt="PyPI" src="https://img.shields.io/pypi/v/runbox-sdk?color=2455dc"></a>
  <a href="https://www.npmjs.com/package/runbox-sdk"><img alt="npm" src="https://img.shields.io/npm/v/runbox-sdk?color=2455dc"></a>
  <a href="LICENSE"><img alt="MIT" src="https://img.shields.io/badge/license-MIT-2455dc"></a>
</p>

<p align="center">
  <a href="https://runbox.xyun.dev">使用文档</a> ·
  <a href="examples/README.md">可运行示例</a> ·
  <a href="https://runbox.xyun.dev/guide/api">HTTP API</a> ·
  <a href="https://runbox.xyun.dev/guide/architecture">工作原理</a> ·
  <a href="CHANGELOG.md">更新日志</a> ·
  <a href="README.md">English</a>
</p>

# Runbox

**给每个智能体一个下次还能接着用的 Linux 工作区。** Runbox 是一个可自托管的沙箱服务。应用后端指定工作区，智能体就能在里面执行命令、编辑文件、打开交互终端。这次装好的工具、改到一半的代码，下次会话还能继续用。

| 应用场景 | Runbox 能做什么 |
| --- | --- |
| 编程助手 | 用 `rg` 搜索代码，修改文件，运行测试，实时读取输出。耗时的构建可以放到后台。 |
| 文档助手 | 为多个用户挂载只读模板，调用 Typst 或 LaTeX 编译，再通过签名链接让浏览器下载 PDF。 |
| 多租户平台 | 用命名空间区分租户，按分组设置镜像和资源上限，在 Admin 查看文件和任务。 |

## 在宿主机上安装

单机即可运行。Linux 使用 Docker Engine，macOS 和 Windows 可使用 Docker Desktop 运行 Linux 容器。[部署指南](docs/deployment.md) 包含环境要求、Gitee 镜像源和服务配置。

**Linux / macOS**

```bash
curl -fL https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && sudo sh install.sh
```

**Windows · PowerShell**

```powershell
Invoke-RestMethod https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.ps1 -OutFile install.ps1
.\install.ps1
```

如果希望 Ubuntu 独立运行 Docker Engine，把最后一行换成 `.\install.ps1 -WSL2`。[WSL2 模式](docs/deployment.md#optional-windows-installation-in-wsl2) 的访问地址是 `http://127.0.0.1:38099`。

## 运行第一个程序

在宿主机执行 `runbox doctor` 检查服务，用 `runbox token` 显示的凭据登录 [Admin](http://127.0.0.1:8099/admin/)。为测试分组创建一个 `group_runner` 令牌，在后端环境中设置 `RUNBOX_TOKEN`，然后执行 `python -m pip install runbox-sdk`。如果服务地址不同，再设置 `RUNBOX_URL`。

在应用后端运行下面的 Python 代码。它在 `runbox-demo` 工作区写入程序，交给 Linux 沙箱执行，再发一次请求读取结果。重复运行会覆盖该工作区的 `answer.py` 和 `answer.txt`。

```python
import os
from runbox import Client

with Client(
    os.getenv("RUNBOX_URL", "http://127.0.0.1:8099"),
    token=os.environ["RUNBOX_TOKEN"],
    identity="runbox-demo",
) as client:
    client.write_text("answer.py", "print(6 * 7)\n")
    result = client.exec("python3 answer.py > answer.txt", timeout=30)
    if result["exit_code"] != 0:
        raise SystemExit(result["stdout"] or "answer.py failed")
    print(client.read_text("answer.txt")["content"].strip())  # 42
```

终端应打印 `42`。在 Admin 打开同一工作区就能看到这两个文件。文件可以放在工作区内任意可写的相对路径。

| SDK | 在应用中安装 | 可运行示例 |
| --- | --- | --- |
| [Python](sdk/python) | `python -m pip install runbox-sdk` | [quickstart.py](examples/python/quickstart.py) |
| [Node.js](sdk/node) | `npm install runbox-sdk` | [quickstart.mjs](examples/node/quickstart.mjs) |
| [Go](sdk/go) | `go get github.com/xy200303/runbox/sdk/go@latest` | [main.go](examples/go/main.go) |
| HTTP | curl | [curl.sh](examples/curl.sh) |

使用 `Client` 执行命令和操作文件，使用 `AdminClient` 管理分组、策略和令牌。[智能体接入指南](docs/agent-api.md) 介绍了 HTTP、WebSocket 和 MCP。

## 工作区与请求路由

**分组 + 可选的命名空间 + 身份标识** 共同确定工作区。例如，`billing / acme / alice` 与 `billing / beta / alice` 分别保存文件。轮换令牌后仍能访问原工作区。浏览器直传使用[单次签名链接](https://runbox.xyun.dev/guide/transfers)，服务令牌和 Worker 凭据只留在后端。

```mermaid
flowchart LR
    A["应用后端 + SDK"] -->|"查询工作区位置"| S["Server"]
    S -->|"返回节点地址和授权"| A
    A -->|"命令与文件流"| W["Worker"]
    W --> F["工作区文件"]
    W --> E["runbox-exec"]
```

单机时一台主机就能完成这些操作。集群模式下，SDK 通过 HTTPS 自动发现路由，把命令和文件直接发到对应的 Worker。详见[请求流程](docs/architecture.md)和[生产部署清单](docs/production.md)。

`shared` 复用运行中的容器，`dedicated` 为工作区分配独立容器，`ephemeral` 用于一次性执行。运行不受信任的代码前，请先阅读[安全模型](docs/security.md)。通过[共享目录](docs/shared-directories.md)可以让内置的只读技能和用户自己安装的技能出现在同一个目录下。

## 选择运行镜像

| 镜像 | [Docker Hub](https://hub.docker.com/r/xy200303/runbox/tags) | 常用工具 |
| --- | --- | --- |
| minimal | `xy200303/runbox:v0.6.18-minimal` | Python, Node.js, Git, ripgrep, Poppler |
| toolbox | `xy200303/runbox:v0.6.18-toolbox` | 包含 minimal，增加原生编译工具、代码检查工具和 TypeScript |
| full | `xy200303/runbox:v0.6.18` | 包含 toolbox，增加 Typst、LaTeX、中日韩字体、Inkscape、LibreOffice 和 FFmpeg |

通过 `GET /v1/capabilities` 查看当前环境能力。详见[工具清单与免 root 安装](docs/toolchain.md)和[排版示例](https://runbox.xyun.dev/guide/latex)。

## 评测与参与开发

[在本机运行 Sandbox Bench、Harbor 和 Inspect AI](docs/benchmarks/evaluation.md)。用临时 Runbox 实例测量首条命令和文件往返耗时，再分别用标准答案和空操作验证任务评分。

- [测试报告与原始数据](docs/benchmarks/README.md)覆盖 **v0.5.0 及更早的版本**。请结合各报告的硬件配置、负载与复现步骤解读数据。
- 从[源码地图](docs/architecture.md#source-map)、[贡献指南](CONTRIBUTING.md)和 `make help` 开始。
- [反馈问题](https://github.com/xy200303/runbox/issues/new/choose) · [私下报告安全问题](SECURITY.md) · [MIT](LICENSE)
