package procfs

import (
	"os"
	"path"
	"strconv"
	"strings"
)

// CgroupSwap is the kernel's own swap figure for a cgroup, in bytes. Unlike
// per-process VmSwap it includes shared memory and tmpfs charged to the group.
type CgroupSwap struct {
	Current uint64
	// Peak is nil unless the kernel provides memory.swap.peak (cgroup v2 on
	// recent kernels or RHEL 9 kernels with the backport).
	Peak *uint64
}

// CgroupSwap reads swap for the cgroup at cgPath, e.g.
// /system.slice/nginx.service. version is 1 or 2, from CgroupVersion.
// ok is false when the figure is not available.
func (f FS) CgroupSwap(cgPath string, version int) (s CgroupSwap, ok bool) {
	rel := strings.Split(path.Clean("/" + cgPath)[1:], "/")
	switch version {
	case 2:
		dir := append([]string{"sys", "fs", "cgroup"}, rel...)
		cur, err := readUint(f.Path(append(dir, "memory.swap.current")...))
		if err != nil {
			return s, false
		}
		s.Current = cur
		if peak, err := readUint(f.Path(append(dir, "memory.swap.peak")...)); err == nil {
			s.Peak = &peak
		}
		return s, true
	case 1:
		dir := append([]string{"sys", "fs", "cgroup", "memory"}, rel...)
		found := false
		_ = f.eachLine(f.Path(append(dir, "memory.stat")...), func(line string) {
			if v, ok := strings.CutPrefix(line, "total_swap "); ok {
				if n, err := strconv.ParseUint(v, 10, 64); err == nil {
					s.Current, found = n, true
				}
			}
		})
		return s, found
	}
	return s, false
}

func readUint(p string) (uint64, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
}

// ServiceName turns a cgroup path into the name a person knows: the last
// element, e.g. nginx.service or docker-<id>.scope. A trailing init.scope
// is replaced by its parent (user@1000.service), and the root is "-".
func ServiceName(cgPath string) string {
	p := path.Clean("/" + cgPath)
	if p == "/" {
		return "-"
	}
	base := path.Base(p)
	if base == "init.scope" && path.Dir(p) != "/" {
		return path.Base(path.Dir(p))
	}
	return base
}
