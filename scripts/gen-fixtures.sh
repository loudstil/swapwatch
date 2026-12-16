#!/usr/bin/env bash
# Generates the synthetic kernel snapshots in testdata/fixtures.
#
# Each fixture is a fake root filesystem holding only the files swapwatch
# reads. Values are made up but internally consistent (e.g. per-process
# VmSwap sums to less than used swap, so the "Shared / unattributed" gap is
# positive). Real snapshots captured with scripts/capture-fixture.sh go next
# to these, under their own names.
#
# Usage: scripts/gen-fixtures.sh   (rewrites testdata/fixtures/{rhel8,rhel9,noswap,zram,hidepid})
set -euo pipefail

OUT="$(cd "$(dirname "$0")/.." && pwd)/testdata/fixtures"
BTIME=1765700000      # boot time, Unix seconds
UPTIME=259200         # 3 days
HZ=100                # USER_HZ, used for starttime in /proc/PID/stat

root="" # current fixture root, set by fixture()

fixture() {
	root="$OUT/$1"
	rm -rf "$root"
	mkdir -p "$root/proc" "$root/etc"
	cat >"$root/etc/passwd" <<'EOF'
root:x:0:0:root:/root:/bin/bash
postgres:x:26:26:PostgreSQL Server:/var/lib/pgsql:/bin/bash
nginx:x:993:990:Nginx web server:/var/lib/nginx:/sbin/nologin
dan:x:1000:1000:Dan:/home/dan:/bin/bash
app:x:1001:1001::/home/app:/sbin/nologin
EOF
	printf '%s.00 %s.00\n' "$UPTIME" "$((UPTIME * 3))" >"$root/proc/uptime"
	cat >"$root/proc/stat" <<EOF
cpu  1823411 2210 602144 51022310 40120 0 21533 0 0 0
intr 0
ctxt 912334112
btime $BTIME
processes 88213
procs_running 2
procs_blocked 0
EOF
}

# mounts PROC_OPTIONS CGROUP_LINES
mounts() {
	{
		echo "proc /proc proc $1 0 0"
		echo "sysfs /sys sysfs rw,nosuid,nodev,noexec,relatime 0 0"
		printf '%b' "$2"
	} >"$root/proc/mounts"
}

# meminfo MEMTOTAL MEMAVAIL SWAPTOTAL SWAPFREE SWAPCACHED SHMEM [extra lines]
meminfo() {
	local free=$(($2 / 3))
	cat >"$root/proc/meminfo" <<EOF
MemTotal:       $1 kB
MemFree:        $free kB
MemAvailable:   $2 kB
Buffers:          102400 kB
Cached:          2048000 kB
SwapCached:       $5 kB
Active:          9216000 kB
Inactive:        4096000 kB
SwapTotal:      $3 kB
SwapFree:       $4 kB
Dirty:               412 kB
Writeback:             0 kB
AnonPages:       9830400 kB
Mapped:           512000 kB
Shmem:            $6 kB
${7:-}KReclaimable:     204800 kB
Slab:             409600 kB
CommitLimit:    16777216 kB
Committed_AS:   20971520 kB
HugePages_Total:       0
Hugepagesize:       2048 kB
EOF
}

# vmstat PSWPIN PSWPOUT
vmstat() {
	cat >"$root/proc/vmstat" <<EOF
nr_free_pages 1048576
nr_anon_pages 2457600
nr_swapcached 25600
pgpgin 8812344
pgpgout 22113420
pswpin $1
pswpout $2
pgfault 912334455
pgmajfault 220133
oom_kill 0
EOF
}

# pressure SOME_AVG10 FULL_AVG10
pressure() {
	mkdir -p "$root/proc/pressure"
	cat >"$root/proc/pressure/memory" <<EOF
some avg10=$1 avg60=$(awk "BEGIN{print $1/2}") avg300=0.40 total=81234567
full avg10=$2 avg60=$(awk "BEGIN{print $2/2}") avg300=0.10 total=30123456
EOF
}

# proc PID COMM UID RSS_KB SWAP_KB START_SEC CGROUP_TEXT CMDLINE...
# RSS_KB "-" makes a kernel thread: no Vm* lines and an empty cmdline.
proc() {
	local pid=$1 comm=$2 uid=$3 rss=$4 swap=$5 start=$6 cg=$7
	shift 7
	local d="$root/proc/$pid"
	mkdir -p "$d"
	{
		printf 'Name:\t%s\nUmask:\t0022\nState:\tS (sleeping)\nTgid:\t%s\nNgid:\t0\nPid:\t%s\nPPid:\t1\nTracerPid:\t0\n' "$comm" "$pid" "$pid"
		printf 'Uid:\t%s\t%s\t%s\t%s\nGid:\t%s\t%s\t%s\t%s\nFDSize:\t64\nGroups:\t\n' "$uid" "$uid" "$uid" "$uid" "$uid" "$uid" "$uid" "$uid"
		if [ "$rss" != "-" ]; then
			printf 'VmPeak:\t%8d kB\nVmSize:\t%8d kB\nVmLck:\t       0 kB\nVmPin:\t       0 kB\nVmHWM:\t%8d kB\nVmRSS:\t%8d kB\n' \
				$((rss * 3)) $((rss * 2 + swap)) $((rss + swap)) "$rss"
			printf 'RssAnon:\t%8d kB\nRssFile:\t%8d kB\nRssShmem:\t       0 kB\nVmData:\t%8d kB\nVmStk:\t     132 kB\nVmExe:\t     200 kB\nVmLib:\t    9000 kB\nVmPTE:\t     400 kB\nVmSwap:\t%8d kB\n' \
				$((rss * 9 / 10)) $((rss / 10)) $((rss + swap)) "$swap"
			printf 'HugetlbPages:\t       0 kB\n'
		fi
		printf 'Threads:\t4\nSigQ:\t0/63000\nCpus_allowed_list:\t0-3\nvoluntary_ctxt_switches:\t1000\nnonvoluntary_ctxt_switches:\t10\n'
	} >"$d/status"
	# Fields 3..52 of stat; field 22 (starttime) is in clock ticks since boot.
	local f=(S 1 "$pid" "$pid" 0 -1 4194560 1000 0 10 0 500 200 0 0 20 0 4 0 $((start * HZ)) 1000000 "$([ "$rss" = - ] && echo 0 || echo $((rss / 4)))")
	f+=(18446744073709551615 1 1 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0)
	printf '%s (%s) %s\n' "$pid" "$comm" "${f[*]}" >"$d/stat"
	printf '%s\n' "$cg" >"$d/cgroup"
	if [ $# -gt 0 ]; then printf '%s\0' "$@" >"$d/cmdline"; else : >"$d/cmdline"; fi
}

# smaps_rollup PID RSS_KB SWAP_KB SWAPPSS_KB
smaps_rollup() {
	cat >"$root/proc/$1/smaps_rollup" <<EOF
55d4c0000000-7ffd2c3ff000 ---p 00000000 00:00 0                          [rollup]
Rss:            $2 kB
Pss:            $(($2 - 2000)) kB
Shared_Clean:       9000 kB
Shared_Dirty:          0 kB
Private_Clean:      1000 kB
Private_Dirty:  $(($2 - 10000)) kB
Referenced:     $2 kB
Anonymous:      $(($2 - 9000)) kB
Swap:           $3 kB
SwapPss:        $4 kB
Locked:                0 kB
EOF
}

# cg2 PATH SWAP_BYTES [PEAK_BYTES]   (cgroup v2)
cg2() {
	local d="$root/sys/fs/cgroup/$1"
	mkdir -p "$d"
	echo "$2" >"$d/memory.swap.current"
	if [ -n "${3:-}" ]; then echo "$3" >"$d/memory.swap.peak"; fi
}

# cg1 PATH SWAP_BYTES   (cgroup v1, memory controller)
cg1() {
	local d="$root/sys/fs/cgroup/memory/$1"
	mkdir -p "$d"
	cat >"$d/memory.stat" <<EOF
cache 104857600
rss 1073741824
swap $2
total_cache 104857600
total_rss 1073741824
total_swap $2
EOF
}

v2() { printf '0::%s\n' "$1"; }
v1() { printf '12:memory:%s\n11:cpu,cpuacct:%s\n1:name=systemd:%s\n' "$1" "$1" "$1"; }
KB=1024

# ---------------------------------------------------------------- rhel9
# RHEL 9: cgroup v2, PSI on, kernel provides memory.swap.peak.
fixture rhel9
mounts "rw,nosuid,nodev,noexec,relatime" "cgroup2 /sys/fs/cgroup cgroup2 rw,nosuid,nodev,noexec,relatime,nsdelegate,memory_recursiveprot 0 0\n"
mkdir -p "$root/sys/fs/cgroup"
echo "cpuset cpu io memory hugetlb pids rdma misc" >"$root/sys/fs/cgroup/cgroup.controllers"
meminfo 16252928 3145728 8388604 4194300 102400 409600
vmstat 1203344 5501231
pressure 3.40 1.10
proc 1 systemd 0 12000 1200 1 "$(v2 /init.scope)" /usr/lib/systemd/systemd --switched-root --system --deserialize 31
proc 2 kthreadd 0 - 0 1 "$(v2 /)"
proc 412 systemd-journal 0 60000 18432 2 "$(v2 /system.slice/systemd-journald.service)" /usr/lib/systemd/systemd-journald
proc 981 postgres 26 1153434 819200 30 "$(v2 /system.slice/postgresql.service)" /usr/bin/postmaster -D /var/lib/pgsql/data
proc 982 postgres 26 204800 102400 31 "$(v2 /system.slice/postgresql.service)" "postgres: checkpointer"
proc 2211 java 1001 3355443 1992294 120 "$(v2 /system.slice/orders.service)" java -Xmx4g -jar /opt/orders/orders.jar
proc 3301 nginx 993 38912 12288 45 "$(v2 /system.slice/nginx.service)" "nginx: worker process"
proc 5120 "(sd-pam)" 1000 4096 2048 3600 "$(v2 /user.slice/user-1000.slice/user@1000.service/init.scope)" "(sd-pam)"
proc 5200 "tmux: server" 1000 8192 4096 3700 "$(v2 /user.slice/user-1000.slice/session-3.scope)" tmux new -s main
smaps_rollup 2211 3355443 1992294 1990000
cg2 system.slice/orders.service $((1992294 * KB)) 2500000000
cg2 system.slice/postgresql.service $(((819200 + 102400) * KB)) 1100000000
cg2 system.slice/nginx.service $((12288 * KB)) 20000000
cg2 system.slice/systemd-journald.service $((18432 * KB)) 19000000
cg2 user.slice/user-1000.slice/session-3.scope $((4096 * KB)) 5000000

# ---------------------------------------------------------------- rhel8
# RHEL 8: cgroup v1, no PSI (psi=1 not set), no kernel swap peak.
fixture rhel8
mounts "rw,nosuid,nodev,noexec,relatime" "tmpfs /sys/fs/cgroup tmpfs ro,nosuid,nodev,noexec,mode=755 0 0\ncgroup /sys/fs/cgroup/memory cgroup rw,nosuid,nodev,noexec,relatime,memory 0 0\ncgroup /sys/fs/cgroup/systemd cgroup rw,nosuid,nodev,noexec,relatime,xattr,name=systemd 0 0\n"
meminfo 16252928 3145728 8388604 5242876 81920 307200
vmstat 803344 3301231
proc 1 systemd 0 12000 900 1 "$(v1 /init.scope)" /usr/lib/systemd/systemd --switched-root --system --deserialize 17
proc 2 kthreadd 0 - 0 1 "$(v1 /)"
proc 981 postgres 26 1153434 614400 30 "$(v1 /system.slice/postgresql.service)" /usr/bin/postmaster -D /var/lib/pgsql/data
proc 2211 java 1001 3355443 1572864 120 "$(v1 /system.slice/orders.service)" java -Xmx4g -jar /opt/orders/orders.jar
proc 3301 nginx 993 38912 12288 45 "$(v1 /system.slice/nginx.service)" "nginx: worker process"
proc 5200 "tmux: server" 1000 8192 4096 3700 "$(v1 /user.slice/user-1000.slice/session-3.scope)" tmux new -s main
cg1 system.slice/orders.service $((1572864 * KB))
cg1 system.slice/postgresql.service $((614400 * KB))
cg1 system.slice/nginx.service $((12288 * KB))

# ---------------------------------------------------------------- noswap
# No swap configured: status must say NONE and still show RAM and pressure.
fixture noswap
mounts "rw,nosuid,nodev,noexec,relatime" "cgroup2 /sys/fs/cgroup cgroup2 rw,nosuid,nodev,noexec,relatime 0 0\n"
mkdir -p "$root/sys/fs/cgroup"
echo "cpuset cpu io memory pids" >"$root/sys/fs/cgroup/cgroup.controllers"
meminfo 16252928 2621440 0 0 0 204800
vmstat 0 0
pressure 0.40 0.00
printf 'Filename\t\t\t\tType\t\tSize\t\tUsed\t\tPriority\n' >"$root/proc/swaps"
proc 1 systemd 0 12000 0 1 "$(v2 /init.scope)" /usr/lib/systemd/systemd
proc 2211 java 1001 3355443 0 120 "$(v2 /system.slice/orders.service)" java -jar /opt/orders/orders.jar

# ---------------------------------------------------------------- zram
# zram swap ("swap" is compressed RAM) plus zswap counters in meminfo.
fixture zram
mounts "rw,nosuid,nodev,noexec,relatime" "cgroup2 /sys/fs/cgroup cgroup2 rw,nosuid,nodev,noexec,relatime 0 0\n"
mkdir -p "$root/sys/fs/cgroup"
echo "cpuset cpu io memory pids" >"$root/sys/fs/cgroup/cgroup.controllers"
meminfo 8126464 1048576 8388604 7340028 20480 102400 $'Zswap:             0 kB\nZswapped:          0 kB\n'
vmstat 40211 99120
pressure 0.90 0.20
proc 1 systemd 0 12000 512 1 "$(v2 /init.scope)" /usr/lib/systemd/systemd
proc 4410 report-worker 1001 317440 46080 600 "$(v2 /system.slice/reports.service)" report-worker --queue=pdf
proc 4411 report-worker 1001 296960 46080 601 "$(v2 /system.slice/reports.service)" report-worker --queue=csv
cg2 system.slice/reports.service $((92160 * KB)) 120000000

# ---------------------------------------------------------------- hidepid
# /proc mounted with hidepid: a normal user (uid 1000) sees only their own
# processes. Totals still come from meminfo, so the gap is large and the
# screen must say "Partial view".
fixture hidepid
mounts "rw,nosuid,nodev,noexec,relatime,hidepid=invisible" "cgroup2 /sys/fs/cgroup cgroup2 rw,nosuid,nodev,noexec,relatime 0 0\n"
mkdir -p "$root/sys/fs/cgroup"
echo "cpuset cpu io memory pids" >"$root/sys/fs/cgroup/cgroup.controllers"
meminfo 16252928 3145728 8388604 4194300 102400 409600
vmstat 1203344 5501231
pressure 3.40 1.10
proc 5120 "(sd-pam)" 1000 4096 2048 3600 "$(v2 /user.slice/user-1000.slice/user@1000.service/init.scope)" "(sd-pam)"
proc 5200 "tmux: server" 1000 8192 4096 3700 "$(v2 /user.slice/user-1000.slice/session-3.scope)" tmux new -s main

# /proc/swaps for the fixtures that have swap, written last so they can
# reference each fixture's totals.
swaps() {
	printf 'Filename\t\t\t\tType\t\tSize\t\tUsed\t\tPriority\n%s\n' "$2" >"$OUT/$1/proc/swaps"
}
swaps rhel9 "/dev/dm-1                               partition	8388604		4194304		-2"
swaps rhel8 "/dev/dm-1                               partition	8388604		3145728		-2"
swaps hidepid "/dev/dm-1                               partition	8388604		4194304		-2"
swaps zram "/dev/zram0                              partition	8388604		1048576		100"

echo "fixtures written to $OUT"
