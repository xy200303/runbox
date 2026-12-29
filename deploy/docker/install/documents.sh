#!/bin/sh
# Full image only. Download and unpack inside a temporary build mount.
set -eu

typst=0.15.1
case "$(dpkg --print-architecture)" in
    amd64)
        arch=x86_64
        digest=a6d077d0a95eed5a2eba715b2dae06be954f624ccbf85758a03f389ded33118c
        ;;
    arm64)
        arch=aarch64
        digest=5aa8d74a3d906e60ea12a66ac2f37f8eef1b14cbad7182a745e393a10c23dcee
        ;;
    *) echo "Unsupported Typst architecture" >&2; exit 1 ;;
esac

fetch() {
    curl --proto '=https' -fsSL --retry 5 --connect-timeout 30 "$3" -o "$1"
    printf '%s  %s\n' "$2" "$1" | sha256sum --check
}

dist="typst-$arch-unknown-linux-musl"
fetch "$dist.tar.xz" "$digest" "https://github.com/typst/typst/releases/download/v$typst/$dist.tar.xz"
tar --no-same-owner -xJf "$dist.tar.xz" "$dist/typst" "$dist/LICENSE" "$dist/NOTICE"
install -m 0755 "$dist/typst" /usr/local/bin/typst
install -d /usr/local/share/doc/typst
install -m 0644 "$dist/LICENSE" "$dist/NOTICE" /usr/local/share/doc/typst/
typst --version | grep -F "typst $typst "

# Expose the TeX Live files to Fontconfig and Typst without copying them.
fonts=/usr/local/share/fonts
install -d "$fonts/fandol"
for family in Hei Song Kai Fang; do
    file="Fandol$family-Regular.otf"
    ln -s "$(kpsewhich "$file")" "$fonts/fandol/$file"
done

source_url=https://raw.githubusercontent.com/google/fonts/88994e41c56fb2a58df938b5748df30f8b982fa2/ofl/longcang
fetch LongCang-Regular.ttf e5bf2c3f24ef2327c6f136d8f73e2f9dfdf44896fdbeb35a9515f44777bb91bc "$source_url/LongCang-Regular.ttf"
fetch OFL.txt 603546b7219a94bb59bf8294458194a5010119486354092b66a09a3fd61aeacc "$source_url/OFL.txt"
install -Dm 0644 LongCang-Regular.ttf "$fonts/long-cang/LongCang-Regular.ttf"
install -Dm 0644 OFL.txt /usr/local/share/doc/long-cang/OFL.txt
fc-cache -f
typst fonts > families
for family in 'FandolFang R' FandolKai 'Long Cang'; do
    grep -Fx "$family" families
done
