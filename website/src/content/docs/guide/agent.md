---
icon: Bot
title: Agent 接入
description: 如何通过 HTTP、WebSocket 和 MCP 使用文件编辑、流式命令、后台任务与交互式终端。
---

以下操作需要 Runbox 0.4.0 或更高版本。先用 `GET /v1/capabilities` 查看服务端的 `features`，再按[快速开始](/guide/quickstart#4-用-sdk)创建下文使用的 Python 客户端 `sandbox`。接入时使用[相同的身份头](/guide/identity)，将业务 Token 保存在服务端。

## 选择执行方式

| 任务 | 调用方式 | 连接断开后 |
| --- | --- | --- |
| 执行脚本，等待结果 | `POST /v1/exec` | 取消命令 |
| 持续查看构建输出 | `POST /v1/exec/stream` | 取消命令 |
| 提交耗时测试 | `POST /v1/jobs` | 已受理的任务继续运行 |
| 调试交互式程序 | `GET /v1/terminal` 升级为 WebSocket | 关闭终端 |

Go、Python 和 Node.js SDK 均支持这些操作。文件上传下载继续走 [HTTP 流式传输](/guide/api#上传与下载)。

## 搜索和编辑文件

用 `exec` 运行原生命令。例如按名称找 Python 文件，用 `rg --files -g '*.py'`。用 `rg -n` 定位代码，或用 `rg --json` 取得结构化结果。ripgrep 的退出码 1 表示没有匹配。

```python
sandbox.write_text("hello.py", "print('hello')\n")
print(sandbox.exec("rg -n -F -- hello hello.py")["stdout"])
print(sandbox.read_text("hello.py", start_line=1, end_line=1)["content"])
sandbox.edit_text("hello.py", [
    {"old_text": "hello", "new_text": "Runbox", "start_line": 1}
])
```

`PUT /v1/text?path=hello.py` 接受完整的 UTF-8 文本。`PATCH /v1/text` 接受精确替换，出现重复匹配时可指定起始行。写入不需要版本号，多个调用方要自行协调写入顺序。多文件修改使用 `POST /v1/patch` 提交 Git 统一差异补丁。传入 `check: true` 只做检查。

## 流式执行

`POST /v1/exec/stream` 逐行返回 NDJSON。代理需要关闭响应缓冲。标准输出和错误输出分开返回，每条记录可能只包含一行的一部分。

```python
for event in sandbox.exec_stream("python3 -u hello.py"):
    if event["type"] in ("stdout", "stderr"):
        print(event["data"], end="")
    elif event["type"] == "exit":
        print(event["result"]["exit_code"])
    elif event["type"] == "error":
        print(event["error"])
```

## 后台任务

```python
job = sandbox.start_job("python3 -m unittest discover", timeout=120)
offset = 0
while True:
    page = sandbox.job_output(job["id"], offset=offset, wait_ms=10000)
    if page["dropped_bytes"]:
        print("早期日志已滚动")
    print(page["output"], end="")
    if page["done"]:
        break
    offset = page["next_offset"]
print(sandbox.job(job["id"])["status"])
```

用 `sandbox.jobs()` 列出任务，`sandbox.stop_job(job["id"])` 主动停止。日志最多保留 1 MiB，还受标准输出上限约束。需要完整日志时，把命令输出重定向到工作区文件。任务状态和日志在服务重启时清除。

## WebSocket 终端

交互式 Linux PTY 在同一连接内保留 Shell 状态。使用 `input` 输入，`resize` 改变窗口尺寸，`interrupt` 发送 Ctrl+C。服务端在握手时读取认证头与身份头，浏览器应通过受信任的后端代理连接。

```python
with sandbox.terminal() as term:
    term.send("resize", cols=120, rows=36)
    term.send("input", data="pwd\nexit\n")
    while True:
        event = term.receive()
        if event["type"] == "output":
            print(event["data"], end="")
        if event["type"] in ("error", "exit"):
            break
```

## MCP 工具

使用 Streamable HTTP 连接 `/mcp`。每次请求都携带认证和身份头，工具参数中无需传入身份。通过 `tools/list` 获取当前工具和输入结构。

| 用途 | 工具 |
| --- | --- |
| 命令与目录 | `execute_command`、`list_directory` |
| 文本与补丁 | `read_file`、`write_file`、`edit_file`、`apply_patch` |
| 后台任务 | `start_job`、`list_jobs`、`get_job`、`job_output`、`stop_job` |

运行 `python -m pip install 'runbox-sdk[mcp]'` 安装含 MCP 的 Python 客户端。

```python
async def inspect(sandbox):
    async with sandbox.mcp() as session:
        return await session.call_tool(
            "execute_command", {"command": "rg --files"}
        )
```

参阅 [Go、Python 和 Node.js 的接口对照表](https://github.com/xy200303/runbox/blob/main/docs/agent-api.md)。

## 复用解释器进程

选择 `shell`、`python` 或 `node`，可跨请求保留变量、工作目录和导入的包。用打印语句输出结果。同一个解释器按顺序处理代码，多个会话和普通命令通过同一资源网关并行执行。执行超时会关闭会话，需要断线后继续执行时选后台任务。

```python
session = sandbox.create_session("python", idle_timeout_seconds=30, lifetime_seconds=120)
try:
    sandbox.exec_session(session["id"], "values = [12, 30]")
    print(sandbox.exec_session(session["id"], "print(sum(values))")["stdout"])
finally:
    sandbox.close_session(session["id"])
```

MCP · `create_session`, `list_sessions`, `get_session`, `exec_session`, `close_session`.
