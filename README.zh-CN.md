<p align="center">
  <a href="https://runbox.xyun.dev/"><img src="docs/assets/banner.svg" alt="Runbox — 为 AI Agent 提供持久的 Linux 工作区" width="100%"></a>
</p>

<p align="center">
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

Runbox 是一个可自托管的 **AI Agent 代码沙箱**。只需一个 Docker 容器，智能体就能写脚本、跑测试、编译 PDF，断开连接后再回到同一个 Linux 工作区取回结果。每个身份有自己的 UID、文件、包安装目录和用量配额，工作区和 SQLite 状态放在同一个数据卷里。

适合内部编程助手、文档生成和半可信的自动化任务。**各身份共享宿主机内核及容器命名空间。** 如果要运行互不信任的租户提交的代码，请使用额外的强隔离层。[查看安全边界](docs/security.md)

## 快速开始

准备好支持 Linux 容器的 Docker、Bash、OpenSSL 和 curl。下面的命令启动 full 镜像，仅监听本机回环地址。请在同一个终端继续操作。

```bash
export RUNBOX_API_KEY="$(openssl rand -hex 32)"

docker run -d --name runbox \
  --read-only \
  --tmpfs /tmp:rw,exec,nosuid,size=512m \
  --cap-drop ALL \
  --cap-add CHOWN --cap-add FOWNER --cap-add SETUID \
  --cap-add SETGID --cap-add DAC_OVERRIDE --cap-add KILL \
  --security-opt no-new-privileges:true \
  -p 127.0.0.1:8099:8099 \
  -e RUNBOX_API_KEY="$RUNBOX_API_KEY" \
  -v runbox-data:/workspace \
  xy200303/runbox:v0.3.0

curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8099/ready
```

用 `alice` 身份运行 Python，再发起一次独立请求读取文件。第一条响应中的 `exit_code` 应为 `0`，第二条命令会打印 `42`。

```bash
curl -fsS http://127.0.0.1:8099/v1/exec \
  -H "Authorization: Bearer $RUNBOX_API_KEY" \
  -H "X-Runbox-Identity: alice" \
  -H "Content-Type: application/json" \
  -d '{"command":"mkdir -p out && python3 -c \"print(6 * 7)\" > out/answer.txt"}'

curl -fsS "http://127.0.0.1:8099/v1/path?path=out/answer.txt" \
  -H "Authorization: Bearer $RUNBOX_API_KEY" \
  -H "X-Runbox-Identity: alice"
```

`RUNBOX_API_KEY` 应保存在服务端。持有密钥的调用方可以选择任意身份。对外提供服务时，网关应去掉客户端传入的身份头，按认证会话写入身份。[部署与加固](https://runbox.xyun.dev/guide/deploy)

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

```python
import os
from runbox import Client, Identity

client = Client(
    "http://127.0.0.1:8099",
    api_key=os.environ["RUNBOX_API_KEY"],
    identity=Identity(token="alice"),
)
client.write_text("hello.py", "print('hello')\n")
client.edit_text("hello.py", [
    {"old_text": "hello", "new_text": "Runbox", "start_line": 1}
])
print(client.exec("python3 hello.py")["stdout"])  # Runbox
```

Python 接入 MCP 时安装 `python -m pip install 'runbox-sdk[mcp]'`。通过 `GET /v1/capabilities` 检查服务端能力。[三种 SDK 方法对照](docs/agent-api.md) · [运行示例](examples/) · [文件读写与命令执行](docs/agent-file-operations.zh-CN.md)

## 选择镜像

| 版本 | 固定标签 | 适合 |
| --- | --- | --- |
| minimal | `xy200303/runbox:v0.3.0-minimal` | Python、Node.js、Git、ripgrep 和 PDF 文本提取 |
| toolbox | `xy200303/runbox:v0.3.0-toolbox` | 原生编译、测试、代码检查和 TypeScript 开发 |
| full | `xy200303/runbox:v0.3.0` | [中文 LaTeX 和 PDF 生成](https://runbox.xyun.dev/guide/latex)、LibreOffice、Pandoc 和科学计算 |

三个版本使用相同接口。对应的滚动标签为 `latest-minimal`、`latest-toolbox` 和 `latest`。[工具清单](docs/toolchain.md) · [从源码构建](docs/deployment.md)

## 性能与使用边界

在 2 CPU、2 GiB 内存的 Linux 容器里，使用回环网络和 tmpfs，预热后各测 60 次。短命令的中位耗时为 **3.99 ms**。增加一万个空文件后，同一命令耗时 **75.51 ms**，在这个大工作区直接读取 4 KiB 文本耗时 **0.63 ms**。

用量配额在执行前检查，正在运行的命令仍可能超额。硬容量上限应设在数据卷上，出站访问应在网络层控制。后台任务和日志保存在内存里，服务重启后会清除。

[测试结果与局限](https://runbox.xyun.dev/validation) · [13 页 PDF 报告](https://runbox.xyun.dev/reports/runbox_benchmark_report.pdf) · [原始数据与复现步骤](docs/benchmarks/) · [上线检查清单](docs/production.md)

## 参与开发

Go 服务入口在 [cmd/runboxd](cmd/runboxd)，执行与存储逻辑在 [internal](internal)，镜像构建文件在 [deploy](deploy)，中英文 Fumapress 官网在 [website](website)。提交 PR 前请运行 `make check`。

[架构设计](docs/architecture.md) · [工程文档](docs/README.md) · [贡献指南](CONTRIBUTING.md) · [报告安全问题](SECURITY.md) · [MIT 许可证](LICENSE)
