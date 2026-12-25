#!/bin/sh
set -eu

# Debian passes "remove"/"upgrade"; RPM passes 0 on uninstall and 1 on upgrade.
ACTION="${1:-remove}"
if [ "$ACTION" = "remove" ] || [ "$ACTION" = "0" ]; then
  if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
    systemctl stop runboxd.service >/dev/null 2>&1 || true
    systemctl disable runboxd.service >/dev/null 2>&1 || true
  fi
fi
