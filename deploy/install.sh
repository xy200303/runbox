#!/bin/sh
# Runbox Linux host installer (.deb / .rpm) with real-time download progress,
# mainland China Gitee CDN + Aliyun Docker mirror support, automatic port
# conflict detection, and interactive bilingual setup wizard.
#
# Mainland China one-line install (Gitee domestic CDN with progress bar):
#   curl -fL --progress-bar https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.sh -o install.sh && sudo sh install.sh
#
# Global one-line install (GitHub):
#   curl -fL --progress-bar https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && sudo sh install.sh
#
# Unattended automation examples:
#   sudo sh install.sh -y --mirror cn --with-docker --port 18099
#   sudo sh install.sh -y --role primary --advertise https://box1.example.com:8099
#   sudo sh install.sh -y --controller https://box1.example.com:8099 --join-token rbj_... --advertise https://box2.example.com:8099
set -eu

DEFAULT_VERSION="v0.5.1"
REPO="${RUNBOX_GITHUB_REPO:-xy200303/runbox}"
GITEE_REPO="${RUNBOX_GITEE_REPO:-xiaoyun2003/runbox}"
TTY_PATH="${RUNBOX_INSTALL_TTY:-/dev/tty}"

INTERACTIVE="auto"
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
EXPLICIT_AUTOMATION="false"

usage() {
  cat <<'EOF'
Usage: install.sh [options]

Running without mode flags in a terminal installs the system package and opens
the interactive `runbox setup` wizard (language -> deployment mode -> ports & image).

Options:
  -i, --interactive          Force interactive setup wizard after package install
  -y, --non-interactive      Run unattended without prompts
      --lang zh|en           Pre-select wizard language
      --mirror auto|cn|global  Select package/Docker download source (default: auto)
      --china-mirror         Use mainland China mirrors (Gitee + Aliyun Docker + Hub mirrors)
      --port PORT_OR_ADDR    Business API port or host:port (default: :8099, e.g. 18099)
      --admin-port PORT      Admin UI port or host:port (default: 127.0.0.1:8100)
      --version v0.5.1       Install a specific Release version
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
    --mirror)
      MIRROR_MODE="$2"; shift 2 ;;
    --china-mirror)
      MIRROR_MODE="cn"; CHINA_MIRROR="true"; shift 1 ;;
    --port|--addr)
      PORT_OR_ADDR="$2"; shift 2 ;;
    --admin-port|--admin-addr)
      ADMIN_PORT_OR_ADDR="$2"; shift 2 ;;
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
  echo "Please run install.sh as root (e.g. sudo sh install.sh)." >&2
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

PROGRESS_OUT="/dev/stderr"
if tty_ready; then
  PROGRESS_OUT="$TTY_PATH"
fi

say() {
  printf '%s\n' "$*" >"$PROGRESS_OUT"
}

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
elif [ "$INTERACTIVE" = "auto" ] && [ "$EXPLICIT_AUTOMATION" = "false" ] && tty_ready; then
  USE_WIZARD="true"
fi

if [ "$USE_WIZARD" = "true" ] && [ -z "$UI_LANG" ]; then
  say ""
  say "============================================================"
  say "  Runbox Installer / Runbox 安装向导"
  say "============================================================"
  say "请选择语言 / Select language:"
  say "  1) 简体中文 [默认 / Default]"
  say "  2) English"
  while :; do
    printf '请输入编号 / Enter choice [1-2, default 1]: ' >"$TTY_PATH"
    if ! IFS= read -r l_ans <"$TTY_PATH"; then
      l_ans="1"
    fi
    l_ans="$(printf '%s' "$l_ans" | tr -d ' \t\r\n')"
    case "$l_ans" in
      ""|1|zh|ZH|zh-CN) UI_LANG="zh"; break ;;
      2|en|EN)          UI_LANG="en"; break ;;
      *) say "  请输入 1 或 2 / Please enter 1 or 2." ;;
    esac
  done
fi

if [ -z "$UI_LANG" ]; then
  case "${LANG:-}" in
    zh*|ZH*) UI_LANG="zh" ;;
    *)       UI_LANG="en" ;;
  esac
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

# Resolve fastest mirror source (cn = Gitee CDN + Aliyun, global = GitHub).
detect_mirror_and_version() {
  say ""
  say "$(tr_msg "[1/4] 正在检测网络环境与最新发行版本..." "[1/4] Detecting network source and release version...")"

  if [ "$MIRROR_MODE" = "auto" ]; then
    if [ "$UI_LANG" = "zh" ]; then
      # Probe Gitee domestic mirror first when Chinese locale/language is selected.
      if gitee_ver="$(curl -fsSL --connect-timeout 3 --max-time 5 "https://gitee.com/${GITEE_REPO}/raw/packages/latest.txt" 2>/dev/null | tr -d ' \t\r\n')" && [ -n "$gitee_ver" ]; then
        MIRROR_MODE="cn"
        [ -z "$VERSION" ] && VERSION="$gitee_ver"
      fi
    fi
    if [ "$MIRROR_MODE" = "auto" ]; then
      if gh_ver="$(curl -fsSL --connect-timeout 3 --max-time 5 "https://api.github.com/repos/${REPO}/releases/latest" 2>/dev/null | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)" && [ -n "$gh_ver" ]; then
        MIRROR_MODE="global"
        [ -z "$VERSION" ] && VERSION="$gh_ver"
      elif gitee_ver="$(curl -fsSL --connect-timeout 4 --max-time 6 "https://gitee.com/${GITEE_REPO}/raw/packages/latest.txt" 2>/dev/null | tr -d ' \t\r\n')" && [ -n "$gitee_ver" ]; then
        MIRROR_MODE="cn"
        [ -z "$VERSION" ] && VERSION="$gitee_ver"
      else
        if [ "$UI_LANG" = "zh" ]; then
          MIRROR_MODE="cn"
        else
          MIRROR_MODE="global"
        fi
      fi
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
  say "$(tr_msg "  已启用国内高速下载源 (Gitee CDN · 版本 ${TAG})" "  Using mainland China mirror (Gitee CDN · version ${TAG})")"
else
  say "$(tr_msg "  已选择全球下载源 (GitHub Release · 版本 ${TAG})" "  Using global release mirror (GitHub Release · version ${TAG})")"
fi

# Install Docker Engine with Aliyun mirror support on mainland China networks.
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
        esac
        ;;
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
  if [ -z "$codename" ]; then
    return 1
  fi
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

install_docker_engine() {
  say ""
  say "$(tr_msg "[2/4] 正在安装并启动 Docker Engine..." "[2/4] Installing and starting Docker Engine...")"
  installed="false"
  if [ "$MIRROR_MODE" = "cn" ]; then
    if command -v apt-get >/dev/null 2>&1 && [ -f /etc/debian_version ]; then
      if install_docker_aliyun_apt; then
        installed="true"
      fi
    elif command -v dnf >/dev/null 2>&1; then
      if install_docker_aliyun_rpm dnf; then
        installed="true"
      fi
    elif command -v yum >/dev/null 2>&1; then
      if install_docker_aliyun_rpm yum; then
        installed="true"
      fi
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
  if [ "$installed" != "true" ] && ! command -v docker >/dev/null 2>&1; then
    say "$(tr_msg "Docker 自动安装失败，请先手动安装 Docker Engine 后重试。" "Automatic Docker installation failed; please install Docker Engine manually and retry.")"
    exit 1
  fi
  if command -v systemctl >/dev/null 2>&1; then
    systemctl enable --now docker || true
  fi
}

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
  install_docker_engine
else
  say ""
  say "$(tr_msg "[2/4] 环境检查: Docker Engine 已就绪" "[2/4] Environment check: Docker Engine detected")"
fi

verify_pkg_file() {
  file_path="$1"
  pkg_kind="$2"
  [ -s "$file_path" ] || return 1
  file_size="$(wc -c <"$file_path" | tr -d ' ')"
  [ "$file_size" -gt 100000 ] || return 1
  if [ "$pkg_kind" = "deb" ]; then
    magic="$(dd if="$file_path" bs=1 count=7 2>/dev/null || true)"
    [ "$magic" = "!<arch>" ] || return 1
  elif [ "$pkg_kind" = "rpm" ]; then
    if command -v od >/dev/null 2>&1; then
      magic="$(dd if="$file_path" bs=1 count=4 2>/dev/null | od -An -tx1 | tr -d ' \t\r\n')"
      [ "$magic" = "edabeedb" ] || return 1
    fi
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
    say "  SHA-256 mismatch for ${pkg_base}: expected ${expected}, got ${actual}"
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
    say "$(tr_msg "  -> 下载分片 [${idx}/${total_parts}] ${part_name}" "  -> Downloading chunk [${idx}/${total_parts}] ${part_name}")"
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
  say "  -> ${gh_url}"
  curl -fL --progress-bar --connect-timeout 8 --speed-limit 10240 --speed-time 20 --retry 2 \
    -o "$dest_path" "$gh_url" 2>"$PROGRESS_OUT" || return 1
  verify_pkg_file "$dest_path" "$pkg_kind" || return 1
  return 0
}

download_package() {
  pkg_name="$1"
  pkg_kind="$2"
  dest_path="${TMP_DIR}/${pkg_name}"

  say ""
  say "$(tr_msg "[3/4] 正在下载安装包 ${pkg_name}..." "[3/4] Downloading host package ${pkg_name}...")"

  if [ "$MIRROR_MODE" = "cn" ]; then
    if download_from_gitee_chunks "$pkg_name" "$pkg_kind" "$dest_path"; then
      return 0
    fi
    say "$(tr_msg "  Gitee 分片源暂不可用，正在自动回退至 GitHub Release..." "  Gitee mirror unavailable; falling back to GitHub Release...")"
    if download_from_github_release "$pkg_name" "$pkg_kind" "$dest_path"; then
      return 0
    fi
  else
    if download_from_github_release "$pkg_name" "$pkg_kind" "$dest_path"; then
      return 0
    fi
    say "$(tr_msg "  GitHub 下载超时，正在自动切换至 Gitee 国内源..." "  GitHub download failed; falling back to Gitee mirror...")"
    if download_from_gitee_chunks "$pkg_name" "$pkg_kind" "$dest_path"; then
      MIRROR_MODE="cn"
      return 0
    fi
  fi

  say "$(tr_msg "错误: 无法下载安装包 ${pkg_name}，请检查网络连接或传入 --version ${DEFAULT_VERSION}。" "Error: failed to download ${pkg_name} from both Gitee and GitHub.")"
  exit 1
}

# Defer service startup until wizard or unattended role configuration completes.
export RUNBOX_SKIP_POSTINST_START="1"

if command -v apt-get >/dev/null 2>&1 && [ -f /etc/debian_version ]; then
  PKG_FILE="runbox_${VER_NUM}_${DEB_ARCH}.deb"
  download_package "$PKG_FILE" "deb"
  say "$(tr_msg "[4/4] 正在通过 apt 安装系统服务包..." "[4/4] Installing .deb system package via apt...")"
  DEBIAN_FRONTEND=noninteractive apt-get update -qq || true
  DEBIAN_FRONTEND=noninteractive apt-get install -y "${TMP_DIR}/${PKG_FILE}"
elif command -v dnf >/dev/null 2>&1; then
  PKG_FILE="runbox-${VER_NUM}-1.${RPM_ARCH}.rpm"
  download_package "$PKG_FILE" "rpm"
  say "$(tr_msg "[4/4] 正在通过 dnf 安装系统服务包..." "[4/4] Installing .rpm system package via dnf...")"
  dnf install -y "${TMP_DIR}/${PKG_FILE}"
elif command -v yum >/dev/null 2>&1; then
  PKG_FILE="runbox-${VER_NUM}-1.${RPM_ARCH}.rpm"
  download_package "$PKG_FILE" "rpm"
  say "$(tr_msg "[4/4] 正在通过 yum 安装系统服务包..." "[4/4] Installing .rpm system package via yum...")"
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

if [ "$USE_WIZARD" = "true" ] && [ "$MIRROR_MODE" = "cn" ] && [ "$CHINA_MIRROR" != "true" ]; then
  if [ "$UI_LANG" = "en" ]; then
    printf '\nConfigure mainland China Docker Hub registry mirrors in /etc/docker/daemon.json? [Y/n]: ' >"$TTY_PATH"
  else
    printf '\n是否配置国内 Docker Hub 镜像加速源（写入 /etc/docker/daemon.json，防止拉取沙箱镜像卡死）? [Y/n]: ' >"$TTY_PATH"
  fi
  if ! IFS= read -r m_ans <"$TTY_PATH"; then
    m_ans="Y"
  fi
  case "$m_ans" in
    ""|Y|y|yes|YES|是) CHINA_MIRROR="true" ;;
  esac
fi

PORT_ARGS=""
if [ -n "$PORT_OR_ADDR" ]; then
  PORT_ARGS="${PORT_ARGS} --port ${PORT_OR_ADDR}"
fi
if [ -n "$ADMIN_PORT_OR_ADDR" ]; then
  PORT_ARGS="${PORT_ARGS} --admin-port ${ADMIN_PORT_OR_ADDR}"
fi
MIRROR_ARGS=""
if [ "$CHINA_MIRROR" = "true" ] || [ "$MIRROR_MODE" = "cn" ]; then
  if [ "$CHINA_MIRROR" = "true" ]; then
    MIRROR_ARGS="--china-mirror"
  fi
fi

if [ "$USE_WIZARD" = "true" ]; then
  LANG_ARGS=""
  if [ -n "$UI_LANG" ]; then
    LANG_ARGS="--lang ${UI_LANG}"
  fi
  # shellcheck disable=SC2086
  RUNBOX_INSTALL_TTY="$TTY_PATH" /usr/bin/runbox setup $LANG_ARGS $PORT_ARGS $MIRROR_ARGS >"$TTY_PATH" 2>&1
  /usr/bin/runbox doctor >"$TTY_PATH" 2>&1 || true
  exit 0
fi

if [ "$CHINA_MIRROR" = "true" ]; then
  /usr/bin/runbox mirror --reload || true
elif [ "$MIRROR_MODE" = "cn" ]; then
  /usr/bin/runbox mirror --env-only || true
fi

if [ "$ROLE" != "controller" ] && command -v docker >/dev/null 2>&1; then
  PULL_TIER="${IMAGE_VARIANT:-full}"
  if [ "$MIRROR_MODE" = "cn" ]; then
    /usr/bin/runbox pull "$PULL_TIER" --china-mirror --save || true
  else
    /usr/bin/runbox pull "$PULL_TIER" --save || true
  fi
fi

ALLOW_FLAG=""
if [ "$ALLOW_HTTP" = "true" ]; then
  ALLOW_FLAG="--allow-http"
fi

if [ "$ROLE" = "worker" ] || { [ -n "$CONTROLLER_URL" ] && [ -n "$JOIN_TOKEN" ] && [ -n "$ADVERTISE_URL" ]; }; then
  # shellcheck disable=SC2086
  /usr/bin/runbox join "$CONTROLLER_URL" --token "$JOIN_TOKEN" --advertise "$ADVERTISE_URL" $PORT_ARGS $ALLOW_FLAG --restart
elif [ "$ROLE" = "primary" ]; then
  # shellcheck disable=SC2086
  /usr/bin/runbox cluster init --advertise "$ADVERTISE_URL" $PORT_ARGS $ALLOW_FLAG --restart
elif [ "$ROLE" = "controller" ]; then
  # shellcheck disable=SC2086
  /usr/bin/runbox mode controller --advertise "${ADVERTISE_URL:-$CONTROLLER_URL}" $PORT_ARGS $ALLOW_FLAG --restart
else
  # shellcheck disable=SC2086
  /usr/bin/runbox mode standalone $PORT_ARGS --restart
fi

/usr/bin/runbox doctor || true
