# Agent 怎样使用 Runbox 读写代码

外层 Agent 可以通过 `GET /v1/capabilities` 检查 `features.text_api`。值为 `true` 时，可以调用 [HTTP 文本接口](api.md#text-files)。这些接口直接操作当前身份的工作区。镜像内仍按原名使用 `rg`、`git apply`、`diff` 和其他 [Linux 工具](toolchain.md)。

## 从其他 Agent 借鉴了什么

| 参考实现 | 对 Runbox 的影响 |
|---|---|
| [DeepSeek Harness 文件工具](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/fs/tool-fs/README.zh.md) | 单次写入完整发布，调用方自行协调多次写入的顺序。 |
| [Pi 的编辑工具](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/tools/edit.ts)与[替换实现](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/tools/edit-diff.ts) | 一次请求内的所有位置都按同一份原文计算，任何两处重叠就整批拒绝。Runbox 只做严格匹配，未涉及的 BOM 和换行符保持原样。 |
| [Kimi Code 的 Read、Edit 和 Grep](https://github.com/MoonshotAI/kimi-code/blob/main/docs/en/reference/tools.md) | 优先返回整行。遇到超长单行时给出可继续读取的位置。Runbox 使用 UTF-8 字节位置，便于外层用同一接口接入不同模型。 |
| [Gemini CLI 读取工具](https://github.com/google-gemini/gemini-cli/blob/main/packages/core/src/tools/read-file.ts) | 允许明确指定起止行。外层可以只读取搜索结果附近的内容。 |
| [Aider 的编辑格式](https://aider.chat/docs/more/edit-formats.html)与 [Codex 的上下文定位](https://github.com/openai/codex/blob/main/codex-rs/apply-patch/src/seek_sequence.rs) | 由外层选择模型擅长的格式。能表示为精确文本替换的单文件操作可以映射为 `edits`。多文件修改可以直接向 `POST /v1/patch` 发送 Git 统一差异补丁。 |

## 一次典型调用

假设 `src/main.py` 第 8 行和第 32 行都出现了 `return 0`，只想修改后者。以下示例省略了每次请求都需要的认证和身份请求头。

1. 用 `GET /v1/text?path=src/main.py&start_line=28&end_line=36` 查看附近代码。若返回 `next_byte`，下一页用 `offset` 代替 `start_line`，保留原来的 `end_line`。
2. 已知要替换的原文时，可以直接提交修改。

```http
PATCH /v1/text?path=src/main.py
Content-Type: application/json

{"edits":[{"start_line":32,"old_text":"return 0","new_text":"return result"}]}
```

3. 需要验证程序行为时，使用 `POST /v1/exec` 运行项目自己的测试。单文件最多提交 64 处替换，整份文本上限为 2 MiB，实际还受上传限额约束。
4. 新建或覆盖文件只需向 `PUT /v1/text?path=src/main.py` 发送 `Content-Type: text/plain` 的完整内容。无需先读取，空请求体会清空文件。大文件和二进制继续使用原有传输接口。

| 结果 | Agent 如何处理 |
|---|---|
| `409 ambiguous_match` | 给出匹配起始行，或加入相邻的唯一文本。 |
| `409 no_match` | 重新读取目标区间，检查缩进和换行符。 |
| `409 overlapping_edits` | 合并修改同一段代码的操作，再一次提交。 |

同一路径的多个 `PUT` 可以全部成功，最终内容取决于最后一次实际写入。调用方负责协调写入顺序和并发冲突，包括同一 Agent 并行发出的请求。每次分页读取都以当时的文件为准。`PATCH` 针对执行时的文本做精确匹配，当前只接受文本替换，不能直接提交 Codex 补丁、Unified Diff 或 LSP 范围对象。

## 本机性能抽样

在 Linux amd64 本地开发镜像内，用 HTTP/1.1 复用同一条回环连接，启用默认软配额。临时工作区保存在 tmpfs，目标文件为 6 字节的 `hello\n`。预热 5 次后依次测量请求到读完响应体的耗时。每种场景还交错进行了等量的新连接请求，下表仅展示复用连接的中位数。

| 工作区 | 每种请求采样数 | `GET /v1/text` | `GET /v1/path` | `POST /v1/exec` 执行 `cat` |
|---|---:|---:|---:|---:|
| 只有目标文件和默认目录 | 100 | 0.52 ms | 0.53 ms | 5.60 ms |
| 额外创建 3,000 个空文件 | 60 | 0.50 ms | 0.61 ms | 28.01 ms |

读取接口省去了启动 Shell 和命令前的工作区扫描。按行读取时会载入整份受大小限制的文件，以统计行数并定位请求区间。完整覆盖只需要获取旧文件的元数据。写入使文件增长时会检查配额。结果不代表公网、TLS、大文件或并发负载下的延迟。

## 用命令搜索

直接用 `POST /v1/exec`、MCP 的 `execute_command` 或对应 SDK 的命令执行方法。查文件名可以用 `rg --files -g '*.py' src` 或 `find src -name '*.py'`。查内容可以用下面的请求。

```json
{"command":"rg -n -F -- 'return 0' src/main.py"}
```

需要结构化结果时改用 `rg --json`。退出码 1 表示没有匹配。大量结果可以通过 `POST /v1/exec/stream` 增量接收，或重定向到工作区文件再下载。拼接动态搜索词和路径时，调用方要按 Shell 语法正确转义。

## 多文件修改

`POST /v1/patch` 接受 `{"diff":"…","check":true}`，用工作区身份运行 `git apply --check`。省略 `check` 便会直接应用补丁。检查不会锁定文件，后续写入顺序由外层协调。详见[补丁格式和示例](agent-api.md#multi-file-patches)。

## 耗时命令与终端

- 一次性运行用 `POST /v1/exec`。想边执行边看标准输出和错误流，用 `POST /v1/exec/stream`。两者都会在请求取消时停止命令。
- 测试等耗时任务可以通过 `POST /v1/jobs` 提交。拿到任务 ID 后即使断开连接，任务也会继续运行，直至退出、超时或被停止。
- 用 `GET /v1/jobs/{id}/output?offset=0&wait_ms=10000` 取首批日志，下一次传回 `next_offset`，直到 `done` 为真。`dropped_bytes` 说明已经丢弃的字节数。完整日志可由命令重定向到文件。
- 用 `GET /v1/jobs` 列出任务、`GET /v1/jobs/{id}` 查询状态、`DELETE /v1/jobs/{id}` 停止任务。任务状态和增量日志保存在内存中，服务重启后丢失。
- 需要维持交互式 Shell 时，通过 WebSocket 连接 `/v1/terminal`。终端支持输入、调整窗口大小和 Ctrl+C。连接关闭时会结束会话。

这些调用沿用同一工作区身份。可参考 [DSH 的后台任务](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/shell/tool-bash/README.zh.md)和 [Kimi Code 的 TaskOutput](https://github.com/MoonshotAI/kimi-code/blob/main/docs/en/reference/tools.md)。各接口、MCP 工具和三种 SDK 的对应关系见[协议与 SDK 对照表](agent-api.md)。
