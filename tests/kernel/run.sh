#!/bin/sh
# Run from the repository root. No elevated host privileges, network or disk attached.
set -eu
: "${KERNEL_IMAGE:?Set KERNEL_IMAGE to a Linux x86_64 bzImage}"
: "${BPF_OBJECT:?Set BPF_OBJECT to the compiled policy.bpf.o}"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
guest="$work/guest"
mkdir -p "$guest/bin" "$guest/proc" "$guest/sys" "$guest/dev" "$guest/tmp"
cp "${BUSYBOX:-$(command -v busybox)}" "$guest/bin/busybox"
cp tests/kernel/init.sh "$guest/init"
: > "$guest/runbox-test-guest"
cp "$BPF_OBJECT" "$guest/policy.bpf.o"
if [ -n "${RESOURCE_TEST:-}" ]; then
    cp "$RESOURCE_TEST" "$guest/resource.test"
else
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -trimpath -ldflags='-s -w' -o "$guest/resource.test" ./internal/resource
fi
chmod 755 "$guest/init" "$guest/bin/busybox" "$guest/resource.test"
chmod 444 "$guest/policy.bpf.o"
(cd "$guest" && find . -print0 | cpio --quiet --null -o --format=newc --owner=0:0) > "$work/initrd"
(cd "$guest" && sha256sum resource.test policy.bpf.o bin/busybox)
sha256sum "$KERNEL_IMAGE" | awk '{print $1 "  vmlinuz"}'
qemu-system-x86_64 --version | head -n 1
set -- -machine pc,accel=tcg -cpu max -smp 2 -m 512 -nodefaults -no-reboot \
    -nic none -serial stdio -monitor none -display none \
    -kernel "$KERNEL_IMAGE" -initrd "$work/initrd" \
    -append 'console=ttyS0 panic=-1 loglevel=3 random.trust_cpu=on'
if [ -n "${QEMU_DATA:-}" ]; then set -- "$@" -L "$QEMU_DATA"; fi
if [ -n "${QEMU_BIOS:-}" ]; then set -- "$@" -bios "$QEMU_BIOS"; fi
status=0
timeout 100 qemu-system-x86_64 "$@" >"$work/boot.log" 2>&1 || status=$?
tr -d '\r' <"$work/boot.log"
[ "$status" = 0 ] || exit "$status"
grep -q '^RUNBOX_KERNEL_OK' "$work/boot.log"
for name in IdentityGroup ResourcePressure Network; do
    grep -q "^--- PASS: TestDelegated$name " "$work/boot.log"
done
