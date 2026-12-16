#!/usr/bin/env bash
# Captures the kernel files swapwatch reads from a real Linux machine into a
# tarball that can be unpacked under testdata/fixtures/<name>.
#
# Read-only: it only reads /proc, /sys/fs/cgroup and /etc/passwd.
# The tarball contains process names, command lines, users and service names.
# Review it before copying it off the machine or committing it.
#
# Usage: scripts/capture-fixture.sh NAME      (writes NAME.tar.gz in the current folder)
set -euo pipefail

name=${1:?usage: capture-fixture.sh NAME}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
dst="$tmp/$name"

# copy SRC: read with cat, because /proc files report size 0.
copy() {
	[ -r "$1" ] || return 0
	mkdir -p "$dst$(dirname "$1")"
	cat "$1" >"$dst$1" 2>/dev/null || rm -f "$dst$1"
}

for f in /proc/meminfo /proc/swaps /proc/vmstat /proc/pressure/memory /proc/mounts \
	/proc/stat /proc/uptime /etc/passwd; do
	copy "$f"
done

for d in /proc/[0-9]*; do
	for f in status stat cgroup cmdline; do copy "$d/$f"; done
done
# Detailed swap for one example process: the largest VmSwap holder.
top=$(grep -s VmSwap /proc/[0-9]*/status | sort -k2 -n | tail -1 | cut -d/ -f3 || true)
[ -n "$top" ] && copy "/proc/$top/smaps_rollup"

copy /sys/fs/cgroup/cgroup.controllers
while IFS= read -r f; do copy "$f"; done < <(
	find /sys/fs/cgroup -name 'memory.swap.current' -o -name 'memory.swap.peak' \
		-o -path '/sys/fs/cgroup/memory/*' -name 'memory.stat' 2>/dev/null
)

tar -C "$tmp" -czf "$name.tar.gz" "$name"
echo "wrote $name.tar.gz ($(uname -r), $(stat -fc %T /sys/fs/cgroup))"
