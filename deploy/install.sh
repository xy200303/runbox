#!/bin/sh
# One-line Runbox host installer for Debian/Ubuntu (.deb) and RHEL/Rocky/Fedora (.rpm).
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh | sudo sh
#   curl -fsSL .../install.sh | sudo sh -s -- --role primary --advertise https://node1.example.com:8099
#   curl -fsSL .../install.sh | sudo sh -s -- --controller https://node1.example.com:8099 --join-token rbj_... --advertise https://node2.example.com:8099
set -eu

REPO="${RUNBOX_GITHUB_REPO:-xy200303/runbox}"
VERSION=""
ROLE=""
IMAGE_VARIANT=""
CONTROLLER_URL=""
JOIN_TOKEN=""
ADVERTISE_URL=""
ALLOW_HTTP="false"
WITH_DOCKER="false"

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      VERSION="$2"; shift 2 ;;
    --role)
      ROLE="$2"; shift 2 ;;
    --image)
      IMAGE_VARIANT="$2"; shift 2 ;;
    --controller)
      CONTROLLER_URL="$2"; shift 2 ;;
    --join-token)
      JOIN_TOKEN="$2"; shift 2 ;;
    --advertise)
      ADVERTISE_URL="$2"; shift 2 ;;
    --allow-http)
      ALLOW_HTTP="true"; shift 1 ;;
    --with-docker)
      WITH_DOCKER="true"; shift 1 ;;
    -h|--help)
      echo "Usage: install.sh [--version v0.5.0] [--role standalone|primary|worker] [--image full|minimal|toolbox] [--controller URL --join-token TOK --advertise URL] [--with-docker]"
      exit 0 ;;
    *)
      echo "Unknown option: $1" >&2; exit 1 ;;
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

if [ "$WITH_DOCKER" = "true" ] && ! command -v docker >/dev/null 2>&1; then
  echo "Installing Docker Engine..."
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
    sed -i "s|^${k}=.*|${k}=${v}|" "$ENV_FILE"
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
fi

if [ -n "$CONTROLLER_URL" ] && [ -n "$JOIN_TOKEN" ] && [ -n "$ADVERTISE_URL" ]; then
  EXTRA_FLAGS="--restart"
  if [ "$ALLOW_HTTP" = "true" ]; then
    EXTRA_FLAGS="--allow-http --restart"
  fi
  # shellcheck disable=SC2086
  /usr/bin/runbox join "$CONTROLLER_URL" --token "$JOIN_TOKEN" --advertise "$ADVERTISE_URL" $EXTRA_FLAGS
elif [ -n "$ROLE" ]; then
  set_env "RUNBOX_ROLE" "$ROLE"
  if [ -n "$ADVERTISE_URL" ]; then
    set_env "RUNBOX_ADVERTISE_URL" "$ADVERTISE_URL"
    set_env "RUNBOX_CONTROLLER_URL" "$ADVERTISE_URL"
  fi
  if [ "$ALLOW_HTTP" = "true" ]; then
    set_env "RUNBOX_ALLOW_HTTP_CLUSTER" "true"
  fi
  if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    systemctl restart runboxd.service || true
  fi
fi

/usr/bin/runbox doctor || true
