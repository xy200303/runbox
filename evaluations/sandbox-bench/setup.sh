#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
revision=557626f34979363aa833b6be2d31f1cbf7fd7293
if [[ ! -d .upstream/.git ]]; then
  git init -q .upstream
  git -C .upstream config core.autocrlf false
fi
if ! git -C .upstream rev-parse --verify --quiet HEAD >/dev/null; then
  git -C .upstream fetch --depth=1 https://github.com/polishedsh/sandbox-sdk.git "$revision"
  git -C .upstream checkout -q --detach "$revision"
fi
[[ "$(git -C .upstream rev-parse HEAD)" == "$revision" ]] || {
  echo 'Expected the pinned Sandbox Bench checkout in .upstream' >&2
  exit 1
}
for patch in ../connection.patch ../offline.patch; do
  if ! git -C .upstream apply --unidiff-zero --check --reverse "$patch" 2>/dev/null; then
    git -C .upstream apply --unidiff-zero "$patch"
  fi
done
bun install --frozen-lockfile --ignore-scripts
