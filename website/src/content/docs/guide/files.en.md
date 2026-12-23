---
icon: Files
title: Read, write and edit files
description: Stream a script into a workspace, download a result, page through text and apply targeted edits or patches.
---

## Upload, execute and download

Create the Python `sandbox` instance from [SDK initialization](/en/guide/clients). This example writes a program and downloads its result. The local file `answer.txt` should contain `42`.

```python
from io import BytesIO

source = BytesIO(b"print(6 * 7)\n")
sandbox.upload_stream("project/main.py", source)
result = sandbox.exec("mkdir -p out && python3 project/main.py > out/answer.txt")
if result["exit_code"] != 0:
    raise RuntimeError(result["stderr"])
sandbox.download_path("out/answer.txt", "answer.txt")
```

`BytesIO` keeps the example self-contained. In a web service, pass the incoming binary file stream to `upload_stream` and write results to a response stream with `download_path_to`. No temporary file is required. See [browser transfers](/en/guide/transfers) for a direct route to the Worker.

## Choose paths

- Use paths relative to the identity's workspace, such as `project/main.py` or `data/input.csv`. Avoid host paths, absolute paths, backslashes and `..`.
- `out/` enables automatic artifact discovery. Other directories are downloadable by path. When artifacts accumulate, use `sandbox.exec("pwd", skip_outputs=True)` to [skip the scan](/en/validation).
- File operations and commands use the same Linux identity. Coordinate writes to a shared path in the caller. Give parallel builds separate paths such as `out/job-1/` and `out/job-2/`.

## Preview lines and read complete text

`sandbox.read_text("project/main.py", start_line=1, end_line=1)["content"]` returns the first line. Follow the returned byte offset for long text. Counting characters can skip or repeat multibyte content.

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

Files can change between reads. Download large or binary files directly. HTTP Range can retrieve a byte window.

## Change 42 to 49

```python
sandbox.edit_text("project/main.py", [
    {"old_text": "6 * 7", "new_text": "7 * 7", "start_line": 1}
])
print(sandbox.exec("python3 project/main.py")["stdout"])  # 49
```

Use `write_text` for complete replacement. Give an edit sufficient context and add a starting line for repeated matches. For multiple files, check a unified diff with `sandbox.apply_patch(diff, check=True)` before calling `sandbox.apply_patch(diff)`. Coordinate intervening writes in your application. See [agent workflows](/en/guide/agent).
