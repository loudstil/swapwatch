package procfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// ErrGone means the process exited while it was being read. Callers skip it.
var ErrGone = errors.New("process exited")

// Process is what swapwatch reads for one process. Sizes are in bytes.
type Process struct {
	PID int
	// StartTicks is the start time in clock ticks since boot. PID plus
	// StartTicks identifies a process, because Linux reuses PIDs.
	StartTicks uint64
	Name       string
	UID        uint32
	RSS        uint64
	Swap       uint64
	// HasMemory is false for kernel threads and zombies, which have no
	// Vm* lines in their status file.
	HasMemory bool
	// Cgroup is the memory cgroup path, e.g. /system.slice/nginx.service.
	Cgroup string
}

// PIDs lists the numeric entries of /proc.
func (f FS) PIDs() ([]int, error) {
	entries, err := os.ReadDir(f.Path("proc"))
	if err != nil {
		return nil, err
	}
	pids := make([]int, 0, len(entries))
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

// Process reads /proc/PID/{stat,status,cgroup}. It returns ErrGone if the
// process exits midway, and a permission error if it may not be read.
func (f FS) Process(pid int) (Process, error) {
	p := Process{PID: pid}
	dir := strconv.Itoa(pid)

	stat, err := readProcFile(f.Path("proc", dir, "stat"))
	if err != nil {
		return p, err
	}
	if p.StartTicks, err = parseStartTicks(stat); err != nil {
		return p, fmt.Errorf("pid %d: %w", pid, err)
	}

	status, err := readProcFile(f.Path("proc", dir, "status"))
	if err != nil {
		return p, err
	}
	for _, line := range strings.Split(status, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch key {
		case "Name":
			p.Name = val
		case "Uid":
			fields := strings.Fields(val)
			if len(fields) > 0 {
				uid, _ := strconv.ParseUint(fields[0], 10, 32)
				p.UID = uint32(uid)
			}
		case "VmRSS":
			p.RSS = parseKB(val)
			p.HasMemory = true
		case "VmSwap":
			p.Swap = parseKB(val)
			p.HasMemory = true
		}
	}

	cg, err := readProcFile(f.Path("proc", dir, "cgroup"))
	if err != nil {
		return p, err
	}
	p.Cgroup = memoryCgroup(cg)
	return p, nil
}

// readProcFile reads a per-process file, mapping "the process went away"
// errors to ErrGone.
func readProcFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return "", ErrGone
	}
	return string(data), err
}

// parseStartTicks returns field 22 of /proc/PID/stat. The command name in
// field 2 may contain spaces and parentheses, so parsing starts after the
// last ')'.
func parseStartTicks(stat string) (uint64, error) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 || i+2 > len(stat) {
		return 0, errors.New("malformed stat")
	}
	fields := strings.Fields(stat[i+1:])
	// fields[0] is field 3 (state), so field 22 is fields[19].
	if len(fields) < 20 {
		return 0, errors.New("short stat")
	}
	return strconv.ParseUint(fields[19], 10, 64)
}

// memoryCgroup picks the memory controller's path from /proc/PID/cgroup:
// the v1 "memory" line if present, else the v2 "0::" line, else the systemd
// named hierarchy.
func memoryCgroup(s string) string {
	var unified, systemd string
	for _, line := range strings.Split(s, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		switch {
		case parts[0] == "0" && parts[1] == "":
			unified = parts[2]
		case parts[1] == "name=systemd":
			systemd = parts[2]
		default:
			for _, c := range strings.Split(parts[1], ",") {
				if c == "memory" {
					return parts[2]
				}
			}
		}
	}
	if unified != "" {
		return unified
	}
	return systemd
}

func parseKB(s string) uint64 {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0
	}
	n, _ := strconv.ParseUint(fields[0], 10, 64)
	return n * 1024
}

// Cmdline reads /proc/PID/cmdline with its NUL separators turned into
// spaces. Kernel threads have an empty command line.
func (f FS) Cmdline(pid int) (string, error) {
	s, err := readProcFile(f.Path("proc", strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(strings.ReplaceAll(s, "\x00", " ")), nil
}

// SmapsRollup holds detailed memory figures for one process, in bytes.
// Unlike VmSwap, SwapPSS splits shared swapped pages between the processes
// that share them.
type SmapsRollup struct {
	RSS     uint64
	PSS     uint64
	Swap    uint64
	SwapPSS uint64
}

// SmapsRollup reads /proc/PID/smaps_rollup. It is slower than status and
// needs ptrace access (root, or the process's own user), so swapwatch reads
// it only for the process a person selects.
func (f FS) SmapsRollup(pid int) (SmapsRollup, error) {
	var r SmapsRollup
	s, err := readProcFile(f.Path("proc", strconv.Itoa(pid), "smaps_rollup"))
	if err != nil {
		return r, err
	}
	seen := false
	for _, line := range strings.Split(s, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch key {
		case "Rss":
			r.RSS, seen = parseKB(val), true
		case "Pss":
			r.PSS = parseKB(val)
		case "Swap":
			r.Swap = parseKB(val)
		case "SwapPss":
			r.SwapPSS = parseKB(val)
		}
	}
	if !seen {
		return r, fmt.Errorf("pid %d: smaps_rollup has no Rss line", pid)
	}
	return r, nil
}
