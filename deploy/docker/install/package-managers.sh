#!/bin/sh
# Run in a BuildKit cache mount. Verify every archive before extraction,
# including cache hits. Only the installed tools are part of the image.
set -eu

uv=0.14.0
pixi=0.87.0
mise=2026.12.21
pnpm=10.34.10

case "$(dpkg --print-architecture)" in
    amd64)
        arch=x86_64
        mise_arch=x64
        uv_sha=5ef099434875a9c9178db4c6d058b829f9b0619aaf9258ee38dec848acc216b9
        pixi_sha=8b101f60fcd7a3792e5788f92477f9e5d77ab7aa57f30ab25e244fbf7bac6aa7
        mise_sha=f3abfb0ad0145a7667a3bdba59ea03057177b6fefe5eee896fd3c145efa187cc
        ;;
    arm64)
        arch=aarch64
        mise_arch=arm64
        uv_sha=8c02faed8eca1fba99194a9ee56c4795ff78d894bb28559cc2898257d7a88fef
        pixi_sha=d30d089b12d00802d01cb5c87a5a74b2259feee045b4fef75956249910c08f34
        mise_sha=1f112a5b07f1973e08531bdaab3509e63bdbbe1c6295ef94f2236b55f6b55a69
        ;;
    *) echo "Unsupported package manager architecture" >&2; exit 1 ;;
esac

fetch() {
    if ! printf '%s  %s\n' "$2" "$1" | sha256sum --check --status 2>/dev/null; then
        curl --proto '=https' -fsSL --retry 5 --connect-timeout 30 "$3" -o "$1"
        printf '%s  %s\n' "$2" "$1" | sha256sum --check
    fi
}

bin=/usr/local/bin
uv_dir="uv-$arch-unknown-linux-gnu"
fetch "uv-$uv-$arch.tar.gz" "$uv_sha" "https://github.com/astral-sh/uv/releases/download/$uv/$uv_dir.tar.gz"
tar --no-same-owner -xzf "uv-$uv-$arch.tar.gz" -C "$bin" --strip-components=1 "$uv_dir/uv" "$uv_dir/uvx"

fetch "pixi-$pixi-$arch.tar.gz" "$pixi_sha" "https://github.com/prefix-dev/pixi/releases/download/v$pixi/pixi-$arch-unknown-linux-musl.tar.gz"
tar --no-same-owner -xzf "pixi-$pixi-$arch.tar.gz" -C "$bin" pixi

archive="mise-v$mise-linux-$mise_arch-musl.tar.xz"
fetch "$archive" "$mise_sha" "https://github.com/jdx/mise/releases/download/v$mise/$archive"
tar --no-same-owner -xJf "$archive" -C "$bin" --strip-components=2 mise/bin/mise

# pnpm 10 supports Debian bookworm's Node 18. Install the bundled distribution
# directly so no package lifecycle scripts run during the image build.
fetch "pnpm-$pnpm.tgz" e1e379211d52c551571212c14ec5def5de6634ca3833e522088ae0ef9b796bc9 "https://registry.npmjs.org/pnpm/-/pnpm-$pnpm.tgz"
install -d /usr/local/lib/pnpm
tar --no-same-owner -xzf "pnpm-$pnpm.tgz" -C /usr/local/lib/pnpm --strip-components=1
for name in pnpm pnpx; do
    ln -s "/usr/local/lib/pnpm/bin/$name.cjs" "$bin/$name"
done
