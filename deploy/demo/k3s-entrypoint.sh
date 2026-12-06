#!/bin/sh
# Starts k3s in the demo containers so that system-upgrade-controller can upgrade it.
#
# Run as PID 1, k3s re-executes itself as a bare "k3s" process and k3s-upgrade cannot find
# the binary to replace. So Docker's init is PID 1 (init: true) and this script replaces
# itself with /bin/k3s. That loses k3s's own PID 1 setup, which is done here instead:
# with cgroup v2 the kubelet needs the root cgroup emptied and its controllers delegated.
set -e

if [ -f /sys/fs/cgroup/cgroup.controllers ]; then
  mkdir -p /sys/fs/cgroup/init
  # move every process out of the root cgroup (retry: processes may start meanwhile)
  until xargs -rn1 </sys/fs/cgroup/cgroup.procs >/sys/fs/cgroup/init/cgroup.procs 2>/dev/null; do :; done
  sed -e 's/ / +/g' -e 's/^/+/' </sys/fs/cgroup/cgroup.controllers >/sys/fs/cgroup/cgroup.subtree_control
fi

exec /bin/k3s "$@"
