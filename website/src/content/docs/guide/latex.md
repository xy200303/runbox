---
icon: FileText
title: 编译中文 LaTeX
description: 用 Runbox full 镜像和 Python SDK 写入 UTF-8 源文件，通过 latexmk、XeLaTeX 与中文字体生成 PDF，按工作区路径下载。
---

按[快速开始](/guide/quickstart)启动 `xy200303/runbox:v0.3.0`（full）。在调用方安装 `python -m pip install runbox-sdk`，并在同一终端中运行下面的 Python 脚本。示例会覆盖工作区里的 `report.tex`、`out/report.pdf` 和本地的 `report.pdf`。

## 从源文件到 PDF

```python
import os
from runbox import Client, Identity

client = Client(
    "http://127.0.0.1:8099",
    api_key=os.environ["RUNBOX_API_KEY"],
    identity=Identity(token="alice"),
)
client.write_text("report.tex", r"""
\documentclass[UTF8,fontset=fandol]{ctexart}
\begin{document}
你好，Runbox！ $E = mc^2$
\end{document}
""")
result = client.exec(
    "mkdir -p .tmp/latex out && "
    "latexmk -norc -xelatex -interaction=nonstopmode -halt-on-error "
    "-file-line-error -no-shell-escape -outdir=.tmp/latex report.tex && "
    "cp .tmp/latex/report.pdf out/report.pdf",
    timeout=120,
)
if result["exit_code"] != 0:
    raise RuntimeError(result.get("stdout", "") + result.get("stderr", ""))
client.download_path("out/report.pdf", "report.pdf")
```

`latexmk` 负责按需重复运行 XeLaTeX。辅助文件和日志在 `.tmp/latex/` 中，只有编译成功才把 PDF 复制到 `out/`。调用方通过 HTTP 流式下载文件。

## 排查编译错误

- 如果找不到 `latexmk`，检查是否启动了 full 镜像。minimal 和 toolbox 不含 TeX 工具链。
- 用 `client.read_text(".tmp/latex/report.log", start_line=1, end_line=80)` 读取日志，也可执行 `rg -n -F '!' .tmp/latex/report.log` 查找错误。
- 长文档可用[后台任务](/guide/agent#后台任务)编译，任务成功后再取回文件。并发编译多个项目时请使用不同的工作目录。

`-norc` 跳过自动加载的 latexmk 配置，`-no-shell-escape` 关闭 TeX 的外部命令执行。编译不可信源文件前，请先阅读[隔离边界](/guide/identity#隔离边界)。
