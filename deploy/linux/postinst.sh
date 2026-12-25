#!/bin/sh
set -eu

ENV_FILE="/etc/runbox/runboxd.env"

mkdir -p /etc/runbox /var/lib/runbox/state /var/lib/runbox/workspaces /run/runbox/pods
chmod 0750 /etc/runbox
chmod 0755 /var/lib/runbox
chmod 0700 /var/lib/runbox/state /run/runbox/pods
chmod 0711 /var/lib/runbox/workspaces

gen_hex32() {
  od -An -N32 -tx1 /dev/urandom | tr -d ' \n'
}

set_if_empty() {
  key="$1"
  if [ ! -f "$ENV_FILE" ]; then
    return 0
  fi
  current="$(sed -n "s/^${key}=//p" "$ENV_FILE" | head -n 1 | tr -d ' \r\n')"
  if [ -z "$current" ]; then
    secret="$(gen_hex32)"
    if grep -q "^${key}=" "$ENV_FILE"; then
      tmp="${ENV_FILE}.tmp.$$"
      sed "s|^${key}=.*|${key}=${secret}|" "$ENV_FILE" > "$tmp"
      mv "$tmp" "$ENV_FILE"
    else
      printf '\n%s=%s\n' "$key" "$secret" >> "$ENV_FILE"
    fi
  fi
}

if [ -f "$ENV_FILE" ]; then
  cur_role="$(sed -n 's/^RUNBOX_ROLE=//p' "$ENV_FILE" | head -n 1 | tr -d ' \r\n' || true)"
  if [ "$cur_role" != "worker" ]; then
    set_if_empty "RUNBOX_TOKEN"
  fi
  chmod 0600 "$ENV_FILE"
fi

if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload || true
  systemctl enable runboxd.service >/dev/null 2>&1 || true
  if [ "${RUNBOX_SKIP_POSTINST_START:-0}" != "1" ]; then
    if [ -S /var/run/docker.sock ]; then
      systemctl restart runboxd.service || true
    else
      echo "runbox: Docker socket /var/run/docker.sock not found yet; start Docker and run 'sudo runbox start'." >&2
    fi
  fi
fi

if [ "${RUNBOX_SKIP_POSTINST_START:-0}" != "1" ]; then
  echo "runbox installed (server :8099 ready). Reconfigure or manage tokens: sudo runbox setup | sudo runbox status | sudo runbox token"
fi
