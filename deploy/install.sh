#!/bin/sh
# Runbox Linux host installer (.deb / .rpm) with interactive bilingual wizard.
#
# Interactive setup (prompts for language -> deployment mode -> parameters):
#   curl -fsSL https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh | sudo sh
#
# Unattended automation examples:
#   curl -fsSL .../install.sh | sudo sh -s -- -y --with-docker
#   curl -fsSL .../install.sh | sudo sh -s -- -y --role primary --advertise https://box1.example.com:8099
#   curl -fsSL .../install.sh | sudo sh -s -- -y --controller https://box1.example.com:8099 --join-token rbj_... --advertise https://box2.example.com:8099
set -eu

REPO="${RUNBOX_GITHUB_REPO:-xy200303/runbox}"
TTY_PATH="${RUNBOX_INSTALL_TTY:-/dev/tty}"

INTERACTIVE="auto"
UI_LANG=""
VERSION=""
ROLE=""
IMAGE_VARIANT=""
CONTROLLER_URL=""
JOIN_TOKEN=""
ADVERTISE_URL=""
ALLOW_HTTP="false"
WITH_DOCKER="false"
EXPLICIT_AUTOMATION="false"

usage() {
  cat <<'EOF'
Usage: install.sh [options]

Running without mode flags in a terminal installs the system package and opens
the interactive `runbox setup` wizard (language -> deployment mode -> config).

Options:
  -i, --interactive          Force interactive setup wizard after package install
  -y, --non-interactive      Run unattended without prompts
      --lang zh|en           Pre-select wizard language
      --version v0.5.0       Install a specific GitHub Release version
      --role MODE            standalone (default) | primary | worker | controller
      --image VARIANT        full (default) | toolbox | minimal | custom-image:tag
      --controller URL       Primary / Controller URL (for worker mode)
      --join-token TOKEN     Cluster Join Token (rbj_...) (for worker mode)
      --advertise URL        Reachable URL of this host (for primary/worker/controller)
      --allow-http           Allow internal HTTP cluster URLs
      --with-docker          Install and start Docker Engine automatically if missing
  -h, --help                 Show this help
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    -i|--interactive)
      INTERACTIVE="true"; shift 1 ;;
    -y|--non-interactive)
      INTERACTIVE="false"; shift 1 ;;
    --lang)
      UI_LANG="$2"; shift 2 ;;
    --version)
      VERSION="$2"; shift 2 ;;
    --role)
      ROLE="$2"; EXPLICIT_AUTOMATION="true"; shift 2 ;;
    --image)
      IMAGE_VARIANT="$2"; shift 2 ;;
    --controller)
      CONTROLLER_URL="$2"; EXPLICIT_AUTOMATION="true"; shift 2 ;;
    --join-token)
      JOIN_TOKEN="$2"; EXPLICIT_AUTOMATION="true"; shift 2 ;;
    --advertise)
      ADVERTISE_URL="$2"; shift 2 ;;
    --allow-http)
      ALLOW_HTTP="true"; shift 1 ;;
    --with-docker)
      WITH_DOCKER="true"; shift 1 ;;
    -h|--help)
      usage; exit 0 ;;
    *)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 1 ;;
  esac
done

if [ "$(id -u)" -ne 0 ]; then
  echo "Please run install.sh as root (e.g. curl -fsSL ... | sudo sh)." >&2
  exit 1
fi

ARCH_RAW="$(uname -m)"
case "$ARCH_RAW" in
  x86_64|amd64)
    DEB_ARCH="amd64"
    RPM_ARCH="x86_64"
    ;;
  aarch64|arm64)
    DEB_ARCH="arm64"
    RPM_ARCH="aarch64"
    ;;
  *)
    echo "Unsupported CPU architecture: $ARCH_RAW" >&2
    exit 1
    ;;
esac

tty_ready() {
  [ -r "$TTY_PATH" ] && [ -w "$TTY_PATH" ] && ( : <"$TTY_PATH" >"$TTY_PATH" ) 2>/dev/null
}

USE_WIZARD="false"
if [ "$INTERACTIVE" = "true" ]; then
  if ! tty_ready; then
    echo "Interactive mode requested, but terminal ${TTY_PATH} is not available." >&2
    exit 1
  fi
  USE_WIZARD="true"
elif [ "$INTERACTIVE" = "auto" ] && [ "$EXPLICIT_AUTOMATION" = "false" ] && tty_ready; then
  USE_WIZARD="true"
fi

# In interactive mode, ask language early only if Docker is missing so we can offer
# automatic Docker installation in the user's preferred language before apt/dnf runs.
if [ "$USE_WIZARD" = "true" ] && [ -z "$UI_LANG" ]; then
  printf '\n============================================================\n' >"$TTY_PATH"
  printf '  Runbox Installer / Runbox 安装向导\n' >"$TTY_PATH"
  printf '============================================================\n' >"$TTY_PATH"
  printf '请选择语言 / Select language:\n  1) 简体中文 [默认 / Default]\n  2) English\n' >"$TTY_PATH"
  while :; do
    printf '请输入编号 / Enter choice [1-2, default 1]: ' >"$TTY_PATH"
    if ! IFS= read -r l_ans <"$TTY_PATH"; then
      l_ans="1"
    fi
    l_ans="$(printf '%s' "$l_ans" | tr -d ' \t\r\n')"
    case "$l_ans" in
      ""|1|zh|ZH|zh-CN) UI_LANG="zh"; break ;;
      2|en|EN)          UI_LANG="en"; break ;;
      *) printf '  请输入 1 或 2 / Please enter 1 or 2.\n' >"$TTY_PATH" ;;
    esac
  done
fi

if [ "$USE_WIZARD" = "true" ] && [ "$WITH_DOCKER" != "true" ] && ! command -v docker >/dev/null 2>&1; then
  if [ "$UI_LANG" = "en" ]; then
    printf '\nDocker Engine was not detected. Install and start Docker automatically? [Y/n]: ' >"$TTY_PATH"
  else
    printf '\n当前主机未检测到 Docker，是否自动安装并启动 Docker Engine? [Y/n]: ' >"$TTY_PATH"
  fi
  if ! IFS= read -r d_ans <"$TTY_PATH"; then
    d_ans="Y"
  fi
  case "$d_ans" in
    ""|Y|y|yes|YES|是) WITH_DOCKER="true" ;;
  esac
fi

if [ "$WITH_DOCKER" = "true" ] && ! command -v docker >/dev/null 2>&1; then
  if [ "$UI_LANG" = "en" ]; then
    echo "Installing Docker Engine..."
  else
    echo "正在安装并启动 Docker Engine..."
  fi
  curl -fsSL https://get.docker.com | sh
  if command -v systemctl >/dev/null 2>&1; then
    systemctl enable --now docker || true
  fi
fi

if [ -z "$VERSION" ]; then
  VERSION="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
fi
if [ -z "$VERSION" ]; then
  echo "Could not detect latest release version; pass --version v0.5.0 explicitly." >&2
  exit 1
fi
VER_NUM="${VERSION#v}"
TAG="v${VER_NUM}"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

# Defer service startup until wizard or unattended role configuration completes.
export RUNBOX_SKIP_POSTINST_START="1"

if command -v apt-get >/dev/null 2>&1 && [ -f /etc/debian_version ]; then
  PKG_FILE="runbox_${VER_NUM}_${DEB_ARCH}.deb"
  URL="https://github.com/${REPO}/releases/download/${TAG}/${PKG_FILE}"
  echo "Downloading ${URL}..."
  curl -fL --retry 3 -o "${TMP_DIR}/${PKG_FILE}" "$URL"
  DEBIAN_FRONTEND=noninteractive apt-get update -qq
  DEBIAN_FRONTEND=noninteractive apt-get install -y "${TMP_DIR}/${PKG_FILE}"
elif command -v dnf >/dev/null 2>&1; then
  PKG_FILE="runbox-${VER_NUM}-1.${RPM_ARCH}.rpm"
  URL="https://github.com/${REPO}/releases/download/${TAG}/${PKG_FILE}"
  echo "Downloading ${URL}..."
  curl -fL --retry 3 -o "${TMP_DIR}/${PKG_FILE}" "$URL"
  dnf install -y "${TMP_DIR}/${PKG_FILE}"
elif command -v yum >/dev/null 2>&1; then
  PKG_FILE="runbox-${VER_NUM}-1.${RPM_ARCH}.rpm"
  URL="https://github.com/${REPO}/releases/download/${TAG}/${PKG_FILE}"
  echo "Downloading ${URL}..."
  curl -fL --retry 3 -o "${TMP_DIR}/${PKG_FILE}" "$URL"
  yum localinstall -y "${TMP_DIR}/${PKG_FILE}"
else
  echo "Unsupported Linux package manager (expected apt-get, dnf, or yum)." >&2
  exit 1
fi

ENV_FILE="/etc/runbox/runboxd.env"
set_env() {
  k="$1"; v="$2"
  if grep -q "^${k}=" "$ENV_FILE"; then
    tmp_env="${ENV_FILE}.tmp.$$"
    awk -v key="$k" -v val="$v" '
      index($0, key "=") == 1 { print key "=" val; next }
      { print }
    ' "$ENV_FILE" > "$tmp_env"
    mv "$tmp_env" "$ENV_FILE"
  else
    printf '\n%s=%s\n' "$k" "$v" >> "$ENV_FILE"
  fi
}

if [ -n "$IMAGE_VARIANT" ]; then
  case "$IMAGE_VARIANT" in
    full) set_env "RUNBOX_POOL_IMAGE" "xy200303/runbox:${TAG}" ;;
    minimal|toolbox) set_env "RUNBOX_POOL_IMAGE" "xy200303/runbox:${TAG}-${IMAGE_VARIANT}" ;;
    *) set_env "RUNBOX_POOL_IMAGE" "$IMAGE_VARIANT" ;;
  esac
  chmod 0600 "$ENV_FILE"
fi

if [ "$USE_WIZARD" = "true" ]; then
  LANG_ARGS=""
  if [ -n "$UI_LANG" ]; then
    LANG_ARGS="--lang ${UI_LANG}"
  fi
  # shellcheck disable=SC2086
  RUNBOX_INSTALL_TTY="$TTY_PATH" /usr/bin/runbox setup $LANG_ARGS >"$TTY_PATH" 2>&1
  /usr/bin/runbox doctor || true
  exit 0
fi

ALLOW_FLAG=""
if [ "$ALLOW_HTTP" = "true" ]; then
  ALLOW_FLAG="--allow-http"
fi

if [ "$ROLE" = "worker" ] || { [ -n "$CONTROLLER_URL" ] && [ -n "$JOIN_TOKEN" ] && [ -n "$ADVERTISE_URL" ]; }; then
  # shellcheck disable=SC2086
  /usr/bin/runbox join "$CONTROLLER_URL" --token "$JOIN_TOKEN" --advertise "$ADVERTISE_URL" $ALLOW_FLAG --restart
elif [ "$ROLE" = "primary" ]; then
  # shellcheck disable=SC2086
  /usr/bin/runbox cluster init --advertise "$ADVERTISE_URL" $ALLOW_FLAG --restart
elif [ "$ROLE" = "controller" ]; then
  # shellcheck disable=SC2086
  /usr/bin/runbox mode controller --advertise "${ADVERTISE_URL:-$CONTROLLER_URL}" $ALLOW_FLAG --restart
else
  /usr/bin/runbox mode standalone --restart
fi

/usr/bin/runbox doctor || true
