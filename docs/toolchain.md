# Linux tools in Runbox

Build the full image with `docker build -f deploy/docker/Dockerfile.full -t runbox:agent-dev .`.
Run shell commands through `POST /v1/exec` in the caller's workspace. The
examples use the tools' own flags, output and exit codes.

The table describes v0.6.16. For older or custom images, check their capabilities before selecting a tool.

| Target | Installed tools |
|---|---|
| `minimal` | GNU coreutils, sed, awk, grep, Git, ripgrep, fd, bat, ctags, diff, patch, jq, SQLite, Python 3 with requests and PyYAML, Node, pip, uv, uvx, npm, pnpm, Pixi, mise, Poppler |
| `toolbox` | Everything in minimal plus native build tools, Git LFS, ShellCheck, shfmt, pytest, Black, Pyflakes, TypeScript and Prettier |
| `full` | Everything in toolbox plus Typst 0.15.1, Inkscape, ImageMagick, LibreOffice, FFmpeg, ffprobe, Pandoc, Chinese fonts, TeX Live, document libraries, NumPy, pandas, SciPy, SymPy and Matplotlib |

## Discover tools

Use `GET /v1/capabilities` to check the image at startup, or `command -v`
to check the PATH available to the current command. The image provides
`fd` and `bat` alongside the Debian names `fdfind` and `batcat`.

```sh
for tool in rg fd bat grep sed awk diff patch; do command -v "$tool"; done
rg --help
```

## Install tools without root

Run these commands in a sandbox that can reach the relevant package registries.
Choose the manager for the tool you need. The examples are independent.

| Command in the sandbox | Use in a later command | Where the command is found |
| --- | --- | --- |
| `python -m pip install httpie` | `http --version` | `~/.local/bin` |
| `uv tool install ruff` | `ruff --version` | `~/.local/bin` |
| `npm install -g prettier` | `prettier --version` | `~/.npm-global/bin` |
| `pnpm add -g typescript` | `tsc --version` | `~/.local/share/pnpm` |
| `pixi global install just` | `just --version` | `~/.pixi/bin` |
| `mise use -g node@22` | `node --version` | `~/.local/share/mise/shims` |

Runbox sets `HOME` to the workspace and includes these directories on `PATH`
for every command, job and terminal. A global install here belongs to this
workspace. Reuse the same Group, Namespace and Identity and retain the
workspace storage. No shell activation is required for the commands above.
Deleting or expiring a workspace removes its tools. Reinstall native binaries
if you move to an incompatible architecture or runtime.

For a project-specific Python dependency, use `python -m venv .venv` and
`.venv/bin/python -m pip install requests`. Start that project's scripts with
`.venv/bin/python`. Local Node dependencies stay in the project.

Installation scripts run with the workspace UID and can read or modify the
user's files. Install trusted packages and keep secrets out of install commands.
Network policy, execution limits and disk accounting still apply. An offline
workspace needs local packages and all their dependencies. Changes to system
directories belong in an administrator-built image.

## Convert a document and compose video

The full image provides LibreOffice, FFmpeg and ffprobe to every workspace.
For example, run the following in a workspace containing `report.docx`,
`left.mp4` and `right.mp4`. The input videos must have the same height.

```sh
mkdir -p out
libreoffice --headless --convert-to pdf --outdir out report.docx
ffmpeg -nostdin -i left.mp4 -i right.mp4 -filter_complex hstack=inputs=2:shortest=1 out/pair.mp4
ffprobe -v error -show_entries stream=width,height out/pair.mp4
```

The PDF and side-by-side video are saved under `out/` for collection.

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

## Typeset documents and process graphics

Run Typst 0.15.1 through the usual command interface. This example runs offline.
Supply any additional fonts, images or packages locally before compiling.

```sh
mkdir -p out
printf '%s\n' '#set text(font: ("EB Garamond 12", "Noto Sans CJK SC"))' \
  'Runbox 中文混排' '#metadata("ok") <probe>' > note.typ
for format in pdf svg png; do typst compile note.typ "out/note.$format"; done
typst query note.typ '<probe>' --field value --one
pdffonts out/note.pdf
inkscape out/note.svg --export-filename=out/preview.png
convert out/preview.png -thumbnail 320x320 out/thumb.png
identify out/thumb.png
python3 -c 'import pymupdf, PIL, cairosvg, fontTools'
```

Typst 0.15.1 prints a deprecation warning for `typst query` on standard error. It still returns the result on standard output. New scripts can use `typst eval 'query(<probe>).first().value' --in note.typ` to get the same `"ok"` result for this example.

Use `fc-list`, `fc-match` and `typst fonts` to discover families. Typst lists
`FandolKai`, `FandolFang R` and `Long Cang` for regular script, imitation Song
and handwriting. To use a workspace font, upload a TTF or OTF to `fonts/`,
check `typst fonts --font-path ./fonts` and use that name in the source.
Pass `--font-path ./fonts` to `typst compile` and `typst query` for each call.
See the [typesetting guide](https://runbox.xyun.dev/en/guide/latex) for examples.

The Long Cang license is in `/usr/local/share/doc/long-cang/OFL.txt`.
Debian font package notices stay in `/usr/share/doc/<package>/copyright`.
The image retains the upstream Typst LICENSE and NOTICE in `/usr/local/share/doc/typst/`.
See the [Typst release](https://github.com/typst/typst/releases/tag/v0.15.1),
[Long Cang font and license](https://github.com/google/fonts/tree/88994e41c56fb2a58df938b5748df30f8b982fa2/ofl/longcang)
and [PyMuPDF 1.28.2 source distribution](https://pypi.org/project/PyMuPDF/1.28.2/#files)
for the versions used in `full`. PyMuPDF ships under the GNU AGPL v3 or a commercial license.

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

### Extended typesetting in the full image

Use `xy200303/runbox:v0.6.16` to pin the full image with these packages and fonts.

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
libraries, compiles Chinese documents with TeX and Typst, checks embedded fonts,
and tests SVG and PNG conversions.
