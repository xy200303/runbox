#!/bin/sh
set -eu

# Runbox switches to a dedicated UID per workspace. tini reaps orphaned
# processes when a timed-out command is killed.
if [ "${APT_MIRROR:-deb.debian.org}" != "deb.debian.org" ]; then
    sed -i "s|deb.debian.org|$APT_MIRROR|g" /etc/apt/sources.list.d/debian.sources
fi

apt-get update
apt-get install -y --no-install-recommends \
    tini ca-certificates openssl curl wget git openssh-client jq ripgrep fd-find bat tree file less nano \
    coreutils findutils grep sed mawk diffutils patch universal-ctags \
    sqlite3 unzip zip xz-utils tar gzip procps psmisc util-linux iproute2 lsof tzdata \
    python3 python-is-python3 python3-pip python3-venv python3-requests python3-yaml python3-chardet \
    nodejs npm poppler-utils fonts-dejavu-core
rm -rf /var/lib/apt/lists/*

# Keep the directory traversable by workspace UIDs. The BPF object is read-only.
install -d -m 0755 /usr/local/lib/runbox
ln -s /usr/bin/tini /usr/local/bin/tini
ln -s /usr/bin/fdfind /usr/local/bin/fd
ln -s /usr/bin/batcat /usr/local/bin/bat

# Commands use a fresh environment. Set default mirrors in the tools' own
# config files so RUNBOX_PIP_INDEX and RUNBOX_NPM_REGISTRY can override them.
printf '[global]\nindex-url = %s\ndisable-pip-version-check = true\n' \
    "${PIP_MIRROR:-https://pypi.tuna.tsinghua.edu.cn/simple}" > /etc/pip.conf
printf 'registry=%s\nfund=false\naudit=false\n' \
    "${NPM_MIRROR:-https://registry.npmmirror.com}" > /etc/npmrc
