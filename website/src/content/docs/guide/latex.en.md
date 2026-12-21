---
icon: FileText
title: Compile LaTeX to PDF
description: Write a UTF-8 document, compile Chinese text and math with XeLaTeX and latexmk in Runbox, then download the PDF with the Python SDK.
---

Start the full image (`xy200303/runbox:v0.3.0`) using the [quick start](/en/guide/quickstart). Run `python -m pip install runbox-sdk` on the calling machine. Run the script below in the same shell. It replaces `report.tex` and `out/report.pdf` in the workspace and `report.pdf` locally.

## Build and download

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

`latexmk` runs XeLaTeX as many times as needed. Logs and auxiliary files stay in `.tmp/latex/`. A successful build copies the PDF into `out/`, where the SDK can stream it back over HTTP.

## Troubleshooting

If `latexmk` is missing, check your image tag. Only the full image includes TeX. On a failed build, use `client.read_text(".tmp/latex/report.log", start_line=1, end_line=80)` to inspect the log. Submit longer builds as [background jobs](/en/guide/agent#background-jobs). Use separate directories for concurrent builds.

`-norc` skips automatic latexmk configuration and `-no-shell-escape` disables TeX shell commands. Review [isolation limits](/en/guide/identity) before compiling untrusted inputs.
