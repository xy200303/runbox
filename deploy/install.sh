#!/bin/sh
# Runbox Unix (Linux .deb/.rpm + macOS Intel/Apple Silicon .tar.gz) installer
# and in-place upgrader with mainland China Gitee CDN chunks, SHA-256 checks,
# automatic existing-installation detection, and Charm TUI setup wizard.
#
# Mainland China one-line install or upgrade (Linux & macOS):
#   curl -fL --progress-bar https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.sh -o install.sh && sudo sh install.sh
#
# Global one-line install or upgrade (Linux & macOS):
#   curl -fL --progress-bar https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && sudo sh install.sh
set -eu

DEFAULT_VERSION="v0.6.0"
REPO="${RUNBOX_GITHUB_REPO:-xy200303/runbox}"
GITEE_REPO="${RUNBOX_GITEE_REPO:-xiaoyun2003/runbox}"
TTY_PATH="${RUNBOX_INSTALL_TTY:-/dev/tty}"

INTERACTIVE="auto"
RECONFIGURE="false"
FORCE_REINSTALL="false"
UI_LANG=""
VERSION=""
MIRROR_MODE="${RUNBOX_MIRROR:-auto}" # auto | cn | global
CHINA_MIRROR="false"
PORT_OR_ADDR=""
ADMIN_PORT_OR_ADDR=""
ROLE=""
IMAGE_VARIANT=""
CONTROLLER_URL=""
JOIN_TOKEN=""
ADVERTISE_URL=""
ALLOW_HTTP="false"
WITH_DOCKER="false"
EXPLICIT_CONFIG="false"

usage() {
  cat <<'EOF'
Usage: install.sh [options]

Fresh hosts install Runbox and open the Charm TUI `runbox setup` wizard.
Hosts with an older Runbox installation perform a lossless in-place upgrade
preserving /etc/runbox/runboxd.env, tokens, ports and workspaces.

Options:
  -i, --interactive          Force interactive setup wizard
      --reconfigure          Re-open setup wizard even after an in-place upgrade
      --force                Re-download and reinstall even if already on latest version
  -y, --non-interactive      Run unattended without interactive prompts
      --lang zh|en           Pre-select UI language
      --mirror auto|cn|global  Select download mirror (default: auto)
      --china-mirror         Prefer mainland China download mirror & fallback
      --port PORT_OR_ADDR    Unified API & /admin port or host:port (default: :8099)
      --admin-port PORT      Optional separate Admin UI port or host:port
      --version v0.6.0       Install or upgrade to a specific Release version
      --role MODE            server (default) | worker
      --image VARIANT        full (default) | toolbox | minimal | custom-image:tag
      --controller URL       Cluster Server URL (for worker mode)
      --join-token TOKEN     Cluster Join Token (rbj_...) (for worker mode)
      --advertise URL        Reachable URL of this host
      --allow-http           Allow internal HTTP cluster URLs
      --with-docker          Install and start Docker Engine automatically on Linux
  -h, --help                 Show this help
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    -i|--interactive)
      INTERACTIVE="true"; shift 1 ;;
    --reconfigure)
      RECONFIGURE="true"; INTERACTIVE="true"; shift 1 ;;
    --force)
      FORCE_REINSTALL="true"; shift 1 ;;
    -y|--non-interactive)
      INTERACTIVE="false"; shift 1 ;;
    --lang)
      UI_LANG="$2"; shift 2 ;;
    --mirror)
      MIRROR_MODE="$2"; shift 2 ;;
    --china-mirror)
      MIRROR_MODE="cn"; CHINA_MIRROR="true"; shift 1 ;;
    --port|--addr)
      PORT_OR_ADDR="$2"; EXPLICIT_CONFIG="true"; shift 2 ;;
    --admin-port|--admin-addr)
      ADMIN_PORT_OR_ADDR="$2"; EXPLICIT_CONFIG="true"; shift 2 ;;
    --version)
      VERSION="$2"; shift 2 ;;
    --role)
      ROLE="$2"; EXPLICIT_CONFIG="true"; shift 2 ;;
    --image)
      IMAGE_VARIANT="$2"; EXPLICIT_CONFIG="true"; shift 2 ;;
    --controller)
      CONTROLLER_URL="$2"; EXPLICIT_CONFIG="true"; shift 2 ;;
    --join-token)
      JOIN_TOKEN="$2"; EXPLICIT_CONFIG="true"; shift 2 ;;
    --advertise)
      ADVERTISE_URL="$2"; EXPLICIT_CONFIG="true"; shift 2 ;;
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

OS_RAW="$(uname -s)"
case "$OS_RAW" in
  Linux)  HOST_OS="linux" ;;
  Darwin) HOST_OS="darwin" ;;
  *)
    echo "Unsupported OS: $OS_RAW (use deploy/install.ps1 on Windows)" >&2
    exit 1 ;;
esac

if [ "$HOST_OS" = "linux" ] && [ "$(id -u)" -ne 0 ]; then
  echo "Please run install.sh as root on Linux (e.g. sudo sh install.sh)." >&2
  exit 1
fi

ARCH_RAW="$(uname -m)"
case "$ARCH_RAW" in
  x86_64|amd64)
    GO_ARCH="amd64"
    DEB_ARCH="amd64"
    RPM_ARCH="x86_64"
    ;;
  aarch64|arm64)
    GO_ARCH="arm64"
    DEB_ARCH="arm64"
    RPM_ARCH="aarch64"
    ;;
  *)
    echo "Unsupported CPU architecture: $ARCH_RAW" >&2
    exit 1 ;;
esac

tty_ready() {
  [ -r "$TTY_PATH" ] && [ -w "$TTY_PATH" ] && ( : <"$TTY_PATH" >"$TTY_PATH" ) 2>/dev/null
}

PROGRESS_OUT="/dev/stderr"
C_BLUE=""
C_GREEN=""
C_YELLOW=""
C_DIM=""
C_RESET=""
if tty_ready; then
  PROGRESS_OUT="$TTY_PATH"
  if [ -z "${NO_COLOR:-}" ]; then
    C_BLUE="$(printf '\033[1;34m')"
    C_GREEN="$(printf '\033[1;32m')"
    C_YELLOW="$(printf '\033[1;33m')"
    C_DIM="$(printf '\033[2m')"
    C_RESET="$(printf '\033[0m')"
  fi
fi

say()    { printf '%s\n' "$*" >"$PROGRESS_OUT"; }
step()   { printf '\n%s==>%s %s\n' "$C_BLUE" "$C_RESET" "$*" >"$PROGRESS_OUT"; }
ok()     { printf '  %s✓%s %s\n' "$C_GREEN" "$C_RESET" "$*" >"$PROGRESS_OUT"; }
warn()   { printf '  %s!%s %s\n' "$C_YELLOW" "$C_RESET" "$*" >"$PROGRESS_OUT"; }

# Detect existing installation paths & saved language preference.
if [ "$HOST_OS" = "darwin" ] && [ "$(id -u)" -ne 0 ]; then
  ENV_FILE="${HOME}/Library/Application Support/Runbox/runboxd.env"
  MAC_BIN_DIR="${HOME}/.local/bin"
else
  ENV_FILE="/etc/runbox/runboxd.env"
  MAC_BIN_DIR="/usr/local/bin"
fi

EXISTING_BIN=""
for cand in /usr/bin/runbox /usr/local/bin/runbox "${HOME:-/root}/.local/bin/runbox"; do
  if [ -x "$cand" ]; then
    EXISTING_BIN="$cand"
    break
  fi
done
if [ -z "$EXISTING_BIN" ] && command -v runbox >/dev/null 2>&1; then
  EXISTING_BIN="$(command -v runbox)"
fi

INSTALLED_VER=""
if [ -n "$EXISTING_BIN" ]; then
  INSTALLED_VER="$("$EXISTING_BIN" version 2>/dev/null | tr -d ' \t\r\n' || true)"
  INSTALLED_VER="${INSTALLED_VER#v}"
fi

SAVED_LANG=""
if [ -f "$ENV_FILE" ]; then
  SAVED_LANG="$(sed -n 's/^RUNBOX_LANG=\(.*\)/\1/p' "$ENV_FILE" | head -n 1 | tr -d ' "\r\n' || true)"
fi

if [ -z "$UI_LANG" ]; then
  if [ -n "$SAVED_LANG" ]; then
    UI_LANG="$SAVED_LANG"
  else
    case "${LANG:-}${LC_ALL:-}" in
      zh*|ZH*) UI_LANG="zh" ;;
      *)
        if [ "$MIRROR_MODE" = "cn" ]; then
          UI_LANG="zh"
        else
          UI_LANG="zh"
        fi
        ;;
    esac
  fi
fi

tr_msg() {
  if [ "$UI_LANG" = "en" ]; then
    printf '%s' "$2"
  else
    printf '%s' "$1"
  fi
}

USE_WIZARD="false"
if [ "$INTERACTIVE" = "true" ]; then
  if ! tty_ready; then
    echo "Interactive mode requested, but terminal ${TTY_PATH} is not available." >&2
    exit 1
  fi
  USE_WIZARD="true"
elif [ "$INTERACTIVE" = "auto" ] && [ "$EXPLICIT_CONFIG" = "false" ] && tty_ready; then
  USE_WIZARD="true"
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

detect_mirror_and_version() {
  step "$(tr_msg "[1/4] 检测网络下载源与最新发行版" "[1/4] Checking download mirror and latest release")"
  if [ "$MIRROR_MODE" = "auto" ]; then
    if gitee_ver="$(curl -fsSL --connect-timeout 3 --max-time 5 "https://gitee.com/${GITEE_REPO}/raw/packages/latest.txt" 2>/dev/null | tr -d ' \t\r\n')" && [ -n "$gitee_ver" ]; then
      MIRROR_MODE="cn"
      [ -z "$VERSION" ] && VERSION="$gitee_ver"
    elif gh_ver="$(curl -fsSL --connect-timeout 3 --max-time 5 "https://api.github.com/repos/${REPO}/releases/latest" 2>/dev/null | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)" && [ -n "$gh_ver" ]; then
      MIRROR_MODE="global"
      [ -z "$VERSION" ] && VERSION="$gh_ver"
    else
      MIRROR_MODE="cn"
    fi
  elif [ "$MIRROR_MODE" = "cn" ] && [ -z "$VERSION" ]; then
    gitee_ver="$(curl -fsSL --connect-timeout 4 --max-time 6 "https://gitee.com/${GITEE_REPO}/raw/packages/latest.txt" 2>/dev/null | tr -d ' \t\r\n' || true)"
    [ -n "$gitee_ver" ] && VERSION="$gitee_ver"
  elif [ "$MIRROR_MODE" = "global" ] && [ -z "$VERSION" ]; then
    gh_ver="$(curl -fsSL --connect-timeout 4 --max-time 6 "https://api.github.com/repos/${REPO}/releases/latest" 2>/dev/null | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1 || true)"
    [ -n "$gh_ver" ] && VERSION="$gh_ver"
  fi
  if [ -z "$VERSION" ]; then
    VERSION="$DEFAULT_VERSION"
  fi
}

detect_mirror_and_version
VER_NUM="${VERSION#v}"
TAG="v${VER_NUM}"

if [ "$MIRROR_MODE" = "cn" ]; then
  ok "$(tr_msg "国内高速源已就绪 (Gitee CDN · 目标版本 ${TAG})" "Mainland China mirror active (Gitee CDN · target ${TAG})")"
else
  ok "$(tr_msg "全球源已就绪 (GitHub Release · 目标版本 ${TAG})" "Global mirror active (GitHub Release · target ${TAG})")"
fi

PORT_ARGS=""
[ -n "$PORT_OR_ADDR" ] && PORT_ARGS="${PORT_ARGS} --port ${PORT_OR_ADDR}"
[ -n "$ADMIN_PORT_OR_ADDR" ] && PORT_ARGS="${PORT_ARGS} --admin-port ${ADMIN_PORT_OR_ADDR}"

# Check if Runbox is ALREADY installed on this machine!
IS_UPGRADE="false"
if [ -n "$EXISTING_BIN" ] && [ -n "$INSTALLED_VER" ] && [ -f "$ENV_FILE" ]; then
  if [ "$INSTALLED_VER" = "$VER_NUM" ] && [ "$FORCE_REINSTALL" != "true" ]; then
    if [ "$EXPLICIT_CONFIG" = "true" ]; then
      ok "$(tr_msg "检测到已安装最新 Runbox v${INSTALLED_VER}，正在应用新配置参数..." "Runbox v${INSTALLED_VER} is already installed; applying updated parameters...")"
      RUNBOX_BIN="$EXISTING_BIN"
    elif [ "$USE_WIZARD" = "true" ] && [ "$RECONFIGURE" != "true" ]; then
      # Launch Charm TUI "already installed" menu directly without redundant 21 MB download!
      # shellcheck disable=SC2086
      RUNBOX_INSTALL_TTY="$TTY_PATH" "$EXISTING_BIN" setup --already-installed --env-file "$ENV_FILE" $PORT_ARGS >"$TTY_PATH" 2>&1
      exit 0
    elif [ "$RECONFIGURE" = "true" ]; then
      # shellcheck disable=SC2086
      RUNBOX_INSTALL_TTY="$TTY_PATH" "$EXISTING_BIN" setup --env-file "$ENV_FILE" $PORT_ARGS >"$TTY_PATH" 2>&1
      exit 0
    else
      ok "$(tr_msg "已安装最新版本 Runbox v${INSTALLED_VER}，无需重复升级（传入 --force 可强制重装）。" "Runbox v${INSTALLED_VER} is already up to date (pass --force to reinstall).")"
      exit 0
    fi
  else
    IS_UPGRADE="true"
    ok "$(tr_msg "检测到已安装 Runbox v${INSTALLED_VER} -> 进入无损升级模式（保留 ${ENV_FILE} 与全部工作区）" "Detected Runbox v${INSTALLED_VER} -> performing lossless upgrade to ${TAG}")"
  fi
fi

install_docker_aliyun_apt() {
  dist_id="ubuntu"
  if [ -r /etc/os-release ]; then
    # shellcheck disable=SC1091
    . /etc/os-release
    case "${ID:-}" in
      debian) dist_id="debian" ;;
      ubuntu) dist_id="ubuntu" ;;
      *)
        case "${ID_LIKE:-}" in
          *debian*) dist_id="debian" ;;
        esac ;;
    esac
  fi
  DEBIAN_FRONTEND=noninteractive apt-get update -y
  DEBIAN_FRONTEND=noninteractive apt-get install -y ca-certificates curl gnupg
  install -m 0755 -d /etc/apt/keyrings
  curl -fL --progress-bar --connect-timeout 8 --max-time 30 \
    "https://mirrors.aliyun.com/docker-ce/linux/${dist_id}/gpg" -o "${TMP_DIR}/docker.gpg" 2>"$PROGRESS_OUT"
  gpg --dearmor --yes -o /etc/apt/keyrings/docker.gpg "${TMP_DIR}/docker.gpg"
  chmod a+r /etc/apt/keyrings/docker.gpg
  codename=""
  if [ -r /etc/os-release ]; then
    # shellcheck disable=SC1091
    . /etc/os-release
    codename="${VERSION_CODENAME:-}"
  fi
  if [ -z "$codename" ] && command -v lsb_release >/dev/null 2>&1; then
    codename="$(lsb_release -cs)"
  fi
  [ -n "$codename" ] || return 1
  printf 'deb [arch=%s signed-by=/etc/apt/keyrings/docker.gpg] https://mirrors.aliyun.com/docker-ce/linux/%s %s stable\n' \
    "$DEB_ARCH" "$dist_id" "$codename" > /etc/apt/sources.list.d/docker.list
  DEBIAN_FRONTEND=noninteractive apt-get update -y
  DEBIAN_FRONTEND=noninteractive apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
}

install_docker_aliyun_rpm() {
  pkg_mgr="$1"
  curl -fL --progress-bar --connect-timeout 8 --max-time 30 \
    "https://mirrors.aliyun.com/docker-ce/linux/centos/docker-ce.repo" -o /etc/yum.repos.d/docker-ce.repo 2>"$PROGRESS_OUT"
  sed -i 's+https://download.docker.com+https://mirrors.aliyun.com/docker-ce+g' /etc/yum.repos.d/docker-ce.repo || true
  "$pkg_mgr" install -y docker-ce docker-ce-cli containerd.io
}

ensure_docker_ready() {
  step "$(tr_msg "[2/4] 检查容器运行时 (Docker Engine)" "[2/4] Checking Docker container runtime")"
  if command -v docker >/dev/null 2>&1; then
    ok "$(tr_msg "已检测到本机 Docker 服务" "Local Docker Engine detected")"
    return 0
  fi
  if [ "$HOST_OS" = "darwin" ]; then
    warn "$(tr_msg "未检测到 docker 命令，请确保已安装并启动 Docker Desktop、OrbStack 或 Colima。" "Docker CLI not found; ensure Docker Desktop, OrbStack, or Colima is running.")"
    return 0
  fi
  if [ "$USE_WIZARD" = "true" ] && [ "$WITH_DOCKER" != "true" ]; then
    printf '  %s?%s %s ' "$C_BLUE" "$C_RESET" "$(tr_msg "当前主机未检测到 Docker，是否自动安装并启动 Docker Engine? [Y/n]:" "Docker Engine not detected. Install and start automatically? [Y/n]:")" >"$TTY_PATH"
    if ! IFS= read -r d_ans <"$TTY_PATH"; then
      d_ans="Y"
    fi
    case "$d_ans" in
      ""|Y|y|yes|YES|是) WITH_DOCKER="true" ;;
    esac
  fi
  if [ "$WITH_DOCKER" != "true" ]; then
    warn "$(tr_msg "跳过自动安装 Docker，稍后请手动启动 Docker Engine。" "Skipping automatic Docker installation.")"
    return 0
  fi

  installed="false"
  if [ "$MIRROR_MODE" = "cn" ]; then
    if command -v apt-get >/dev/null 2>&1 && [ -f /etc/debian_version ]; then
      install_docker_aliyun_apt && installed="true"
    elif command -v dnf >/dev/null 2>&1; then
      install_docker_aliyun_rpm dnf && installed="true"
    elif command -v yum >/dev/null 2>&1; then
      install_docker_aliyun_rpm yum && installed="true"
    fi
  fi
  if [ "$installed" != "true" ]; then
    if curl -fL --progress-bar --connect-timeout 8 --max-time 45 "https://get.docker.com" -o "${TMP_DIR}/get-docker.sh" 2>"$PROGRESS_OUT"; then
      if [ "$MIRROR_MODE" = "cn" ]; then
        sh "${TMP_DIR}/get-docker.sh" --mirror Aliyun
      else
        sh "${TMP_DIR}/get-docker.sh"
      fi
      installed="true"
    fi
  fi
  if command -v systemctl >/dev/null 2>&1; then
    systemctl enable --now docker || true
  fi
}

verify_pkg_file() {
  file_path="$1"
  pkg_kind="$2"
  [ -s "$file_path" ] || return 1
  file_size="$(wc -c <"$file_path" | tr -d ' ')"
  [ "$file_size" -gt 100000 ] || return 1
  if [ "$pkg_kind" = "deb" ]; then
    magic="$(dd if="$file_path" bs=1 count=7 2>/dev/null || true)"
    [ "$magic" = "!<arch>" ] || return 1
  elif [ "$pkg_kind" = "rpm" ] && command -v od >/dev/null 2>&1; then
    magic="$(dd if="$file_path" bs=1 count=4 2>/dev/null | od -An -tx1 | tr -d ' \t\r\n')"
    [ "$magic" = "edabeedb" ] || return 1
  elif [ "$pkg_kind" = "targz" ] && command -v od >/dev/null 2>&1; then
    magic="$(dd if="$file_path" bs=1 count=2 2>/dev/null | od -An -tx1 | tr -d ' \t\r\n')"
    [ "$magic" = "1f8b" ] || return 1
  fi
  return 0
}

verify_sha256_if_available() {
  sums_file="$1"
  target_file="$2"
  pkg_base="$3"
  [ -s "$sums_file" ] || return 0
  expected="$(awk -v f="$pkg_base" '$2 == f { print $1; exit }' "$sums_file")"
  [ -n "$expected" ] || return 0
  actual=""
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$target_file" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "$target_file" | awk '{print $1}')"
  fi
  if [ -n "$actual" ] && [ "$actual" != "$expected" ]; then
    warn "SHA-256 mismatch for ${pkg_base}: expected ${expected}, got ${actual}"
    return 1
  fi
  return 0
}

download_from_gitee_chunks() {
  pkg_name="$1"
  pkg_kind="$2"
  dest_path="$3"
  base_url="https://gitee.com/${GITEE_REPO}/raw/packages/${TAG}"
  parts_file="${TMP_DIR}/${pkg_name}.parts"
  sums_file="${TMP_DIR}/SHA256SUMS"

  curl -fsSL --connect-timeout 6 --max-time 12 "${base_url}/${pkg_name}.parts" -o "$parts_file" 2>/dev/null || return 1
  curl -fsSL --connect-timeout 6 --max-time 12 "${base_url}/SHA256SUMS" -o "$sums_file" 2>/dev/null || true

  total_parts="$(grep -c '[^[:space:]]' "$parts_file" || true)"
  [ "$total_parts" -gt 0 ] || return 1

  : > "$dest_path"
  idx=0
  while IFS= read -r part_name; do
    part_name="$(printf '%s' "$part_name" | tr -d ' \t\r\n')"
    [ -n "$part_name" ] || continue
    idx=$((idx + 1))
    say "  ${C_DIM}[${idx}/${total_parts}] ${part_name}${C_RESET}"
    part_tmp="${TMP_DIR}/${part_name}"
    if ! curl -fL --progress-bar --connect-timeout 8 --speed-limit 10240 --speed-time 20 --retry 2 \
      -o "$part_tmp" "${base_url}/${part_name}" 2>"$PROGRESS_OUT"; then
      return 1
    fi
    cat "$part_tmp" >> "$dest_path"
    rm -f "$part_tmp"
  done < "$parts_file"

  verify_sha256_if_available "$sums_file" "$dest_path" "$pkg_name" || return 1
  verify_pkg_file "$dest_path" "$pkg_kind" || return 1
  return 0
}

download_from_github_release() {
  pkg_name="$1"
  pkg_kind="$2"
  dest_path="$3"
  gh_url="https://github.com/${REPO}/releases/download/${TAG}/${pkg_name}"
  say "  ${C_DIM}${gh_url}${C_RESET}"
  curl -fL --progress-bar --connect-timeout 8 --speed-limit 10240 --speed-time 20 --retry 2 \
    -o "$dest_path" "$gh_url" 2>"$PROGRESS_OUT" || return 1
  verify_pkg_file "$dest_path" "$pkg_kind" || return 1
  return 0
}

download_package() {
  pkg_name="$1"
  pkg_kind="$2"
  dest_path="${TMP_DIR}/${pkg_name}"

  step "$(tr_msg "[3/4] 下载发行包 ${pkg_name}" "[3/4] Downloading package ${pkg_name}")"
  if [ "$MIRROR_MODE" = "cn" ]; then
    if download_from_gitee_chunks "$pkg_name" "$pkg_kind" "$dest_path"; then
      ok "$(tr_msg "安装包下载并 SHA-256 校验通过" "Package downloaded and SHA-256 verified")"
      return 0
    fi
    warn "$(tr_msg "Gitee 分片源暂不可用，自动切换 GitHub Release..." "Gitee mirror unavailable; falling back to GitHub Release...")"
    if download_from_github_release "$pkg_name" "$pkg_kind" "$dest_path"; then
      return 0
    fi
  else
    if download_from_github_release "$pkg_name" "$pkg_kind" "$dest_path"; then
      return 0
    fi
    warn "$(tr_msg "GitHub 下载超时，自动切换 Gitee 国内源..." "GitHub download failed; falling back to Gitee mirror...")"
    if download_from_gitee_chunks "$pkg_name" "$pkg_kind" "$dest_path"; then
      MIRROR_MODE="cn"
      return 0
    fi
  fi
  echo "Error: failed to download ${pkg_name} from both Gitee and GitHub." >&2
  exit 1
}

if [ -z "${RUNBOX_BIN:-}" ]; then
  ensure_docker_ready
  export RUNBOX_SKIP_POSTINST_START="1"

  if [ "$HOST_OS" = "darwin" ]; then
    PKG_FILE="runbox_${VER_NUM}_darwin_${GO_ARCH}.tar.gz"
    download_package "$PKG_FILE" "targz"
    step "$(tr_msg "[4/4] 部署 macOS 服务程序到 ${MAC_BIN_DIR}" "[4/4] Installing macOS binaries to ${MAC_BIN_DIR}")"
    mkdir -p "$MAC_BIN_DIR" "$(dirname "$ENV_FILE")"
    tar -xzf "${TMP_DIR}/${PKG_FILE}" -C "${TMP_DIR}"
    install -m 0755 "${TMP_DIR}/runbox" "${MAC_BIN_DIR}/runbox"
    install -m 0755 "${TMP_DIR}/runboxd" "${MAC_BIN_DIR}/runboxd"
    if [ ! -f "$ENV_FILE" ] && [ -f "${TMP_DIR}/runboxd.env.example" ]; then
      install -m 0600 "${TMP_DIR}/runboxd.env.example" "$ENV_FILE"
    fi
    RUNBOX_BIN="${MAC_BIN_DIR}/runbox"
  elif command -v apt-get >/dev/null 2>&1 && [ -f /etc/debian_version ]; then
    PKG_FILE="runbox_${VER_NUM}_${DEB_ARCH}.deb"
    download_package "$PKG_FILE" "deb"
    step "$(tr_msg "[4/4] 通过 apt 安装系统服务包" "[4/4] Installing .deb package via apt")"
    DEBIAN_FRONTEND=noninteractive apt-get update -qq || true
    DEBIAN_FRONTEND=noninteractive apt-get install -y "${TMP_DIR}/${PKG_FILE}"
    RUNBOX_BIN="/usr/bin/runbox"
  elif command -v dnf >/dev/null 2>&1; then
    PKG_FILE="runbox-${VER_NUM}-1.${RPM_ARCH}.rpm"
    download_package "$PKG_FILE" "rpm"
    step "$(tr_msg "[4/4] 通过 dnf 安装系统服务包" "[4/4] Installing .rpm package via dnf")"
    dnf install -y "${TMP_DIR}/${PKG_FILE}"
    RUNBOX_BIN="/usr/bin/runbox"
  elif command -v yum >/dev/null 2>&1; then
    PKG_FILE="runbox-${VER_NUM}-1.${RPM_ARCH}.rpm"
    download_package "$PKG_FILE" "rpm"
    step "$(tr_msg "[4/4] 通过 yum 安装系统服务包" "[4/4] Installing .rpm package via yum")"
    yum localinstall -y "${TMP_DIR}/${PKG_FILE}"
    RUNBOX_BIN="/usr/bin/runbox"
  else
    echo "Unsupported package manager (expected macOS tar, apt-get, dnf, or yum)." >&2
    exit 1
  fi
fi

set_env() {
  k="$1"; v="$2"
  mkdir -p "$(dirname "$ENV_FILE")"
  [ -f "$ENV_FILE" ] || : > "$ENV_FILE"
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
  chmod 0600 "$ENV_FILE"
}

if [ -n "$IMAGE_VARIANT" ]; then
  case "$IMAGE_VARIANT" in
    full) set_env "RUNBOX_POOL_IMAGE" "xy200303/runbox:${TAG}" ;;
    minimal|toolbox) set_env "RUNBOX_POOL_IMAGE" "xy200303/runbox:${TAG}-${IMAGE_VARIANT}" ;;
    *) set_env "RUNBOX_POOL_IMAGE" "$IMAGE_VARIANT" ;;
  esac
fi

# In-place upgrade path: preserve existing runboxd.env, update pinned official image tag,
# pre-pull via local Docker service, and smoothly restart runboxd without re-asking setup!
if [ "$IS_UPGRADE" = "true" ] && [ "$EXPLICIT_CONFIG" = "false" ] && [ "$RECONFIGURE" != "true" ]; then
  cur_role="$(sed -n 's/^RUNBOX_ROLE=\(.*\)/\1/p' "$ENV_FILE" | head -n 1 | tr -d ' "\r\n' || true)"
  cur_pool="$(sed -n 's/^RUNBOX_POOL_ENABLED=\(.*\)/\1/p' "$ENV_FILE" | head -n 1 | tr -d ' "\r\n' || true)"
  cur_img="$(sed -n 's/^RUNBOX_POOL_IMAGE=\(.*\)/\1/p' "$ENV_FILE" | head -n 1 | tr -d ' "\r\n' || true)"

  if [ "$cur_pool" != "false" ] && command -v docker >/dev/null 2>&1; then
    case "$cur_img" in
      "")
        "$RUNBOX_BIN" pull full --env-file "$ENV_FILE" || true ;;
      xy200303/runbox:v*-minimal)
        "$RUNBOX_BIN" pull minimal --save --env-file "$ENV_FILE" || true ;;
      xy200303/runbox:v*-toolbox)
        "$RUNBOX_BIN" pull toolbox --save --env-file "$ENV_FILE" || true ;;
      xy200303/runbox:v*)
        "$RUNBOX_BIN" pull full --save --env-file "$ENV_FILE" || true ;;
    esac
  fi

  "$RUNBOX_BIN" restart --env-file "$ENV_FILE" || true
  ok "$(tr_msg "Runbox 已从 v${INSTALLED_VER} 平滑升级至 ${TAG}（原有配置、端口、密钥与工作区完整保留）" "Upgraded Runbox from v${INSTALLED_VER} to ${TAG} (configuration and workspaces preserved)")"
  "$RUNBOX_BIN" status --env-file "$ENV_FILE" >"$PROGRESS_OUT" 2>&1 || true
  exit 0
fi

MIRROR_ARGS=""
[ "$CHINA_MIRROR" = "true" ] && MIRROR_ARGS="--china-mirror"

if [ "$USE_WIZARD" = "true" ]; then
  LANG_ARGS=""
  # Only pass --lang if explicitly requested on CLI so fresh installs let user pick in TUI!
  if [ -n "$SAVED_LANG" ]; then
    LANG_ARGS="--lang ${SAVED_LANG}"
  fi
  # shellcheck disable=SC2086
  RUNBOX_INSTALL_TTY="$TTY_PATH" "$RUNBOX_BIN" setup --env-file "$ENV_FILE" $LANG_ARGS $PORT_ARGS $MIRROR_ARGS >"$TTY_PATH" 2>&1
  "$RUNBOX_BIN" doctor --env-file "$ENV_FILE" >"$TTY_PATH" 2>&1 || true
  exit 0
fi

if [ "$CHINA_MIRROR" = "true" ]; then
  "$RUNBOX_BIN" mirror --env-file "$ENV_FILE" --env-only || true
fi

if command -v docker >/dev/null 2>&1; then
  PULL_TIER="${IMAGE_VARIANT:-full}"
  "$RUNBOX_BIN" pull "$PULL_TIER" --save --env-file "$ENV_FILE" || true
fi

ALLOW_FLAG=""
[ "$ALLOW_HTTP" = "true" ] && ALLOW_FLAG="--allow-http"

if [ "$ROLE" = "worker" ] || { [ -n "$CONTROLLER_URL" ] && [ -n "$JOIN_TOKEN" ] && [ -n "$ADVERTISE_URL" ]; }; then
  # shellcheck disable=SC2086
  "$RUNBOX_BIN" join "$CONTROLLER_URL" --token "$JOIN_TOKEN" --advertise "$ADVERTISE_URL" --env-file "$ENV_FILE" $PORT_ARGS $ALLOW_FLAG --restart
elif [ "$ROLE" = "primary" ] || { [ "$ROLE" != "worker" ] && [ -n "$ADVERTISE_URL" ]; }; then
  # shellcheck disable=SC2086
  "$RUNBOX_BIN" cluster init --advertise "$ADVERTISE_URL" --env-file "$ENV_FILE" $PORT_ARGS $ALLOW_FLAG --restart
else
  # shellcheck disable=SC2086
  "$RUNBOX_BIN" mode server --env-file "$ENV_FILE" $PORT_ARGS --restart
fi

"$RUNBOX_BIN" doctor --env-file "$ENV_FILE" || true
