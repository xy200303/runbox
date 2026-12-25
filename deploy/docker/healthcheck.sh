#!/bin/sh
set -eu

listen=${RUNBOX_ADDR:-:8099}
port=${listen##*:}
case "$port" in ''|*[!0-9]*) exit 1 ;; esac

# Always probe this container. Use the advertised name only for TLS and Host.
if [ -n "${RUNBOX_TLS_CERT:-}" ]; then
    origin=${RUNBOX_HEALTH_ORIGIN:-${RUNBOX_ADVERTISE_URL:-${RUNBOX_CONTROLLER_URL:-https://127.0.0.1}}}
    case "$origin" in https://*) ;; *) exit 1 ;; esac
    set -- --proto '=https'
else
    origin=http://127.0.0.1
    set -- --proto '=http'
fi
exec curl -q -fsS --noproxy '*' --max-time 4 --output /dev/null \
    --connect-to "::127.0.0.1:$port" "$@" "${origin%/}/ready"
