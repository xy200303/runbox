#!/bin/busybox sh
# PID 1 of the disposable guest only.
[ "$$" = 1 ] && [ -f /runbox-test-guest ] || exit 2
export PATH=/bin
/bin/busybox --install -s /bin
exec >/dev/console 2>&1
set -eu
trap 'poweroff -f' EXIT
mount -t proc proc /proc
mount -t sysfs sys /sys
mount -t devtmpfs dev /dev
mount -t cgroup2 none /sys/fs/cgroup
echo "Linux $(uname -r) $(uname -m)"
echo "Controllers $(cat /sys/fs/cgroup/cgroup.controllers)"
export RUNBOX_TEST_CGROUP_ROOT=/sys/fs/cgroup/runbox-test
export RUNBOX_TEST_NETWORK_BPF_OBJECT=/policy.bpf.o
echo '+cpu +memory +pids' >/sys/fs/cgroup/cgroup.subtree_control
mkdir "$RUNBOX_TEST_CGROUP_ROOT"
echo '+cpu +memory +pids' >"$RUNBOX_TEST_CGROUP_ROOT/cgroup.subtree_control"
ip link set lo up
# Reserved documentation addresses terminate inside this guest on loopback.
ip route add local 192.0.2.0/24 dev lo
ip route get 192.0.2.1
export RUNBOX_TEST_GUEST=1
/resource.test -test.v -test.timeout=55s -test.run '^TestDelegated'
echo RUNBOX_KERNEL_OK
