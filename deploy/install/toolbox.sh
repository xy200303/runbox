#!/bin/sh
set -eu

apt-get update
apt-get install -y --no-install-recommends \
    build-essential python3-dev libpq-dev libxml2-dev libxslt1-dev \
    libssl-dev libffi-dev zlib1g-dev libjpeg-dev libmagic-dev \
    git-lfs shellcheck shfmt python3-pytest black pyflakes3
rm -rf /var/lib/apt/lists/*

# Both require() and ESM look up ancestor node_modules. A project's own
# dependencies take precedence over the image defaults.
npm install -g --registry="$NPM_REGISTRY" --fetch-retries=5 typescript@5 prettier@3
ln -s "$(npm root -g)" /node_modules
npm cache clean --force
