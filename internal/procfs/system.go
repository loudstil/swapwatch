package procfs

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Meminfo holds the /proc/meminfo fields swapwatch uses, in bytes.
type Meminfo struct {
	MemTotal     uint64
	MemAvailable uint64
	SwapTotal    uint64
	SwapFree     uint64
	SwapCached   uint64
	Shmem        uint64
	// Zswap and Zswapped are nil on kernels that do not report them.
	Zswap    *uint64
	Zswapped *uint64
}

// SwapUsed is SwapTotal - SwapFree, the figure free(1) shows as used.
func (m Meminfo) SwapUsed() uint64 {
	if m.SwapFree > m.SwapTotal {
		return 0
	}
	return m.SwapTotal - m.SwapFree
}

// Meminfo reads /proc/meminfo.
func (f FS) Meminfo() (Meminfo, error) {
	var m Meminfo
	seen := 0
	err := f.eachLine(f.Path("proc", "meminfo"), func(line string) {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			return
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			return
		}
		v, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return
		}
		if len(fields) > 1 && fields[1] == "kB" {
			v *= 1024
		}
		switch key {
		case "MemTotal":
			m.MemTotal = v
			seen++
		case "MemAvailable":
			m.MemAvailable = v
		case "SwapTotal":
			m.SwapTotal = v
			seen++
		case "SwapFree":
			m.SwapFree = v
			seen++
		case "SwapCached":
			m.SwapCached = v
		case "Shmem":
			m.Shmem = v
		case "Zswap":
			m.Zswap = &v
		case "Zswapped":
			m.Zswapped = &v
		}
	})
	if err != nil {
		return m, err
	}
	if seen != 3 {
		return m, fmt.Errorf("%s: missing MemTotal, SwapTotal or SwapFree", f.Path("proc", "meminfo"))
	}
	return m, nil
}

// SwapDevice is one line of /proc/swaps. Sizes are in bytes.
type SwapDevice struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Size     uint64 `json:"size_bytes"`
	Used     uint64 `json:"used_bytes"`
	Priority int    `json:"priority"`
	// Zram is true when the device is compressed RAM rather than disk.
	Zram bool `json:"zram"`
}

// Swaps reads /proc/swaps.
func (f FS) Swaps() ([]SwapDevice, error) {
	var devs []SwapDevice
	first := true
	err := f.eachLine(f.Path("proc", "swaps"), func(line string) {
		if first { // header
			first = false
			return
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return
		}
		size, err1 := strconv.ParseUint(fields[2], 10, 64)
		used, err2 := strconv.ParseUint(fields[3], 10, 64)
		prio, err3 := strconv.Atoi(fields[4])
		if err1 != nil || err2 != nil || err3 != nil {
			return
		}
		name := unescapeOctal(fields[0])
		devs = append(devs, SwapDevice{
			Name:     name,
			Type:     fields[1],
			Size:     size * 1024,
			Used:     used * 1024,
			Priority: prio,
			Zram:     strings.HasPrefix(filepath.Base(name), "zram"),
		})
	})
	return devs, err
}

// Vmstat holds the swap counters from /proc/vmstat, in pages since boot.
type Vmstat struct {
	PswpIn  uint64
	PswpOut uint64
}

// Vmstat reads /proc/vmstat.
func (f FS) Vmstat() (Vmstat, error) {
	var v Vmstat
	seen := 0
	err := f.eachLine(f.Path("proc", "vmstat"), func(line string) {
		key, val, ok := strings.Cut(line, " ")
		if !ok || (key != "pswpin" && key != "pswpout") {
			return
		}
		n, err := strconv.ParseUint(strings.TrimSpace(val), 10, 64)
		if err != nil {
			return
		}
		seen++
		if key == "pswpin" {
			v.PswpIn = n
		} else {
			v.PswpOut = n
		}
	})
	if err == nil && seen != 2 {
		err = fmt.Errorf("%s: missing pswpin or pswpout", f.Path("proc", "vmstat"))
	}
	return v, err
}

// Pressure holds memory pressure (PSI) 10-second averages, in percent.
type Pressure struct {
	SomeAvg10 float64
	FullAvg10 float64
}

// Pressure reads /proc/pressure/memory. It returns nil, nil when the kernel
// does not track pressure: the file is missing, or PSI is compiled in but
// disabled (RHEL without psi=1), which makes reads fail with EOPNOTSUPP.
func (f FS) Pressure() (*Pressure, error) {
	var p Pressure
	seen := 0
	err := f.eachLine(f.Path("proc", "pressure", "memory"), func(line string) {
		kind, rest, _ := strings.Cut(line, " ")
		for _, kv := range strings.Fields(rest) {
			k, v, _ := strings.Cut(kv, "=")
			if k != "avg10" {
				continue
			}
			x, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return
			}
			switch kind {
			case "some":
				p.SomeAvg10 = x
				seen++
			case "full":
				p.FullAvg10 = x
			}
		}
	})
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.EOPNOTSUPP) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if seen == 0 {
		return nil, fmt.Errorf("%s: no \"some avg10\" value", f.Path("proc", "pressure", "memory"))
	}
	return &p, nil
}

// HidePID reports whether /proc is mounted with hidepid, which hides other
// users' processes from anyone but root.
func (f FS) HidePID() (bool, error) {
	hidden := false
	err := f.eachLine(f.Path("proc", "mounts"), func(line string) {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[1] != "/proc" || fields[2] != "proc" {
			return
		}
		hidden = false // the last /proc mount wins
		for _, o := range strings.Split(fields[3], ",") {
			if v, ok := strings.CutPrefix(o, "hidepid="); ok && v != "0" && v != "off" {
				hidden = true
			}
		}
	})
	return hidden, err
}

// CgroupVersion returns 2 for the unified hierarchy, 1 when a v1 memory
// controller is mounted, and 0 when neither is found.
func (f FS) CgroupVersion() int {
	if _, err := os.Stat(f.Path("sys", "fs", "cgroup", "cgroup.controllers")); err == nil {
		return 2
	}
	if _, err := os.Stat(f.Path("sys", "fs", "cgroup", "memory")); err == nil {
		return 1
	}
	return 0
}

// Users reads /etc/passwd into a uid-to-name map. LDAP and SSSD users are not
// in it; callers show those as numbers.
func (f FS) Users() (map[uint32]string, error) {
	users := map[uint32]string{}
	err := f.eachLine(f.Path("etc", "passwd"), func(line string) {
		parts := strings.Split(line, ":")
		if len(parts) < 3 {
			return
		}
		uid, err := strconv.ParseUint(parts[2], 10, 32)
		if err != nil {
			return
		}
		if _, dup := users[uint32(uid)]; !dup {
			users[uint32(uid)] = parts[0]
		}
	})
	return users, err
}

// eachLine reads the whole file first (kernel files are small and report
// size 0), then calls fn for each line.
func (f FS) eachLine(path string, fn func(string)) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		fn(sc.Text())
	}
	return sc.Err()
}

// unescapeOctal undoes the \ooo escaping the kernel applies to spaces, tabs
// and backslashes in /proc/swaps and /proc/mounts.
func unescapeOctal(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
