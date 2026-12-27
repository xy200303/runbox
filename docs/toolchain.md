# Linux tools in Runbox

Build the full image with `docker build -f deploy/docker/Dockerfile.full -t runbox:agent-dev .`.
Run shell commands through `POST /v1/exec` in the caller's workspace. The
examples use the tools' own flags, output and exit codes.

| Target | Installed tools |
|---|---|
| `minimal` | GNU coreutils, sed, awk, grep, Git, ripgrep, fd, bat, ctags, diff, patch, jq, SQLite, Python 3 with requests and PyYAML, Node, npm, Poppler |
| `toolbox` | Everything in minimal plus native build tools, Git LFS, ShellCheck, shfmt, pytest, Black, Pyflakes, TypeScript and Prettier |
| `full` | Everything in toolbox plus LibreOffice, Pandoc, Chinese fonts, TeX Live, document libraries, NumPy, pandas, SciPy, SymPy and Matplotlib |

## Discover tools

Use `GET /v1/capabilities` to check the image at startup, or `command -v`
to check the PATH available to the current command. The image provides
`fd` and `bat` alongside the Debian names `fdfind` and `batcat`.

```sh
for tool in rg fd bat grep sed awk diff patch; do command -v "$tool"; done
rg --help
```

## Search, read and edit

```sh
mkdir -p src
cat > src/example.py <<'PY'
def answer():
    return 41
PY

fd -e py src
rg -n 'return' src
nl -ba src/example.py | sed -n '1,20p'
cp src/example.py .tmp/before.py
sed -i 's/return 41$/return 42/' src/example.py
diff -u .tmp/before.py src/example.py
```

`>` creates or truncates a file. Use `>>` to append and quote the heredoc
delimiter to preserve dollar signs and backslashes. Use `git apply --check`
before `git apply` for changes that depend on surrounding lines. A `diff`
exit code of 1 means the files differ.

## Check code

```sh
python -m pytest -q
black --check src
pyflakes3 src
shellcheck scripts/*.sh
shfmt -d scripts/
tsc --noEmit -p tsconfig.json
prettier --check src
```

Run the checks appropriate to the project. The full image includes `xlsx`,
`csv-parse` and `dayjs` for Node scripts. Local project dependencies take priority.

## Compile a Chinese or English PDF

```sh
mkdir -p src .tmp/latex
cat > src/report.tex <<'TEX'
\documentclass[fontset=fandol]{ctexart}
\begin{document}
中文示例：$E=mc^2$
\end{document}
TEX
latexmk -norc -xelatex -interaction=nonstopmode -halt-on-error \
  -file-line-error -no-shell-escape -outdir=.tmp/latex src/report.tex &&
  cp .tmp/latex/report.pdf out/ &&
  pdfinfo out/report.pdf
```

This keeps auxiliary files in `.tmp/latex` and publishes just the PDF in
`out/`. Download it through `GET /v1/path?path=out/report.pdf`. Direct
`xelatex`, `lualatex` and `pdflatex` commands are also available.

### Extended typesetting in the full preview

Use `xy200303/runbox:edge` or build from `main` for these additions. The
`v0.6.7` release and its `latest` alias still use the previous toolchain.

- Compile Chinese `ctexart` documents with LuaLaTeX via `luatexja`. XeLaTeX
  can use the supplied Zapf Dingbats metrics (`pzdr.tfm`) with `hyperref`.
- Choose `algorithm2e` on its own, or combine `algorithm` with one of
  `algpseudocode` and `algorithmic`. Use `siunitx` for quantities and units.
- Select Noto CJK weights, AR PL UKai, TeX Gyre and its math fonts, EB Garamond,
  Linux Libertine, Inter, JetBrains Mono, Fira Code, Carlito or Caladea by
  [font family](https://runbox.xyun.dev/en/guide/latex).

```sh
fc-list : family | sort -u
fc-match 'Noto Serif CJK SC:style=SemiBold'
kpsewhich algpseudocode.sty
pdffonts out/report.pdf
```

## Verify a local build

```sh
make test-integration TEST_IMAGE=runbox:agent-dev TEST_VARIANT=full
```

The integration suite runs offline with a read-only root and temporary
workspaces. It checks standard commands, identity persistence, archive
limits and shutdown. On the full image it also imports the preinstalled
libraries and compiles a Chinese PDF.
