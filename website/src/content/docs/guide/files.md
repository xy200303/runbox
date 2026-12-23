---
icon: Files
title: 文件读写与编辑
description: 流式上传代码、执行后下载结果，按行预览、按字节分页和精确替换。解释 out 目录和同名文件写入。
---

## 从上传脚本到拿回结果

先按 [SDK 初始化](/guide/clients)创建 Python 客户端 `sandbox`。下例上传一个小程序，执行后把沙箱里的 `out/answer.txt` 下载到调用方当前目录。打开本地 `answer.txt` 应看到 `42`。

```python
from io import BytesIO

source = BytesIO(b"print(6 * 7)\n")
sandbox.upload_stream("project/main.py", source)
result = sandbox.exec("mkdir -p out && python3 project/main.py > out/answer.txt")
if result["exit_code"] != 0:
    raise RuntimeError(result["stderr"])
sandbox.download_path("out/answer.txt", "answer.txt")
```

`BytesIO` 只是为了让示例可以直接运行。对接网站时，把上游请求中的二进制文件流交给 `upload_stream`，用 `download_path_to` 写到响应流。SDK 不要求先落临时文件。需要浏览器直接访问 Worker 时，参阅[网页直传](/guide/transfers)。

## 路径由谁决定

- 第一个路径相对当前身份的工作区。可写 `project/main.py`、`data/输入.csv` 或 `out/report.pdf`。不传宿主机路径、绝对路径、反斜杠或 `..`。
- `out/` 用于自动列出产物。知道具体路径时可以从其他目录下载。积累大量产物后，纯命令可以使用 `sandbox.exec("pwd", skip_outputs=True)` [省掉扫描](/validation)。
- 命令与文件操作使用同一身份的 Linux 权限。多个调用同时写入同一路径时由调用方协调。并行构建建议分别写到 `out/job-1/`、`out/job-2/`。

## 读取指定行或完整文本

`sandbox.read_text("project/main.py", start_line=1, end_line=1)["content"]` 只读第一行。读取长文本时使用服务端给出的下一个字节位置。中文字符可能占多个字节，用字符数推算位置容易重复或跳过内容。

```python
parts, offset = [], 0
while True:
    page = sandbox.read_text("project/main.py", offset=offset)
    parts.append(page["content"])
    if "next_byte" not in page:
        break
    offset = page["next_byte"]
print("".join(parts))
```

文件在翻页时可能发生变化。需要完整的大文件或二进制文件时用下载接口，查看文件开头一段字节可用 HTTP Range。

## 从 42 改成 49

```python
sandbox.edit_text("project/main.py", [
    {"old_text": "6 * 7", "new_text": "7 * 7", "start_line": 1}
])
print(sandbox.exec("python3 project/main.py")["stdout"])  # 49
```

整份覆盖使用 `write_text`。精确替换应给足上下文，重名时再指定起始行。涉及多个文件时可以用 `sandbox.apply_patch(diff, check=True)` 先检查统一差异补丁，再用 `sandbox.apply_patch(diff)` 应用。两次请求间的修改由调用方协调。更多例子见 [Agent 接入](/guide/agent)。
