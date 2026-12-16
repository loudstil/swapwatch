package sampler

import (
	"errors"
	"io/fs"
	"time"

	"github.com/loudstil/swapwatch/internal/procfs"
)

// Key identifies a process across samples: Linux reuses PIDs, so the start
// time is part of the identity.
type Key struct {
	PID   int
	Start uint64
}

// Snapshot is everything read in one tick.
type Snapshot struct {
	Time     time.Time
	Mem      procfs.Meminfo
	VM       procfs.Vmstat
	Pressure *procfs.Pressure // nil when the kernel does not track it
	Swaps    []procfs.SwapDevice
	Procs    map[Key]procfs.Process

	CgroupVersion int
	// Cgroups holds the kernel's swap figure per cgroup path, for the
	// cgroups of processes that hold swap.
	Cgroups map[string]procfs.CgroupSwap

	HidePID bool
	// Unreadable counts processes skipped for lack of permission.
	Unreadable int
}

// Take reads one snapshot. Processes that exit mid-read are skipped.
func Take(f procfs.FS, now time.Time) (Snapshot, error) {
	s := Snapshot{Time: now, Procs: map[Key]procfs.Process{}, Cgroups: map[string]procfs.CgroupSwap{}}
	var err error
	if s.Mem, err = f.Meminfo(); err != nil {
		return s, err
	}
	if s.VM, err = f.Vmstat(); err != nil {
		return s, err
	}
	if s.Swaps, err = f.Swaps(); err != nil {
		return s, err
	}
	if s.Pressure, err = f.Pressure(); err != nil {
		return s, err
	}
	if s.HidePID, err = f.HidePID(); err != nil {
		return s, err
	}
	s.CgroupVersion = f.CgroupVersion()

	pids, err := f.PIDs()
	if err != nil {
		return s, err
	}
	for _, pid := range pids {
		p, err := f.Process(pid)
		switch {
		case errors.Is(err, procfs.ErrGone):
			continue
		case errors.Is(err, fs.ErrPermission):
			s.Unreadable++
			continue
		case err != nil:
			// A malformed file for one process should not stop the report.
			continue
		}
		s.Procs[Key{p.PID, p.StartTicks}] = p
		if p.Swap > 0 && p.Cgroup != "" {
			if _, done := s.Cgroups[p.Cgroup]; !done {
				if cs, ok := f.CgroupSwap(p.Cgroup, s.CgroupVersion); ok {
					s.Cgroups[p.Cgroup] = cs
				}
			}
		}
	}
	return s, nil
}
