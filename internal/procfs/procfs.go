// Package procfs reads and parses the kernel files swapwatch depends on:
// /proc/meminfo, /proc/swaps, /proc/vmstat, /proc/pressure/memory,
// /proc/PID/{status,stat,cgroup,smaps_rollup} and the cgroup memory files.
//
// Every path is resolved under a configurable root, so tests run against
// saved snapshots in testdata/fixtures instead of the live system.
package procfs

import "path/filepath"

// FS reads kernel files below Root. The live system uses Root "/".
type FS struct {
	Root string
}

// New returns an FS rooted at root. An empty root means "/".
func New(root string) FS {
	if root == "" {
		root = "/"
	}
	return FS{Root: root}
}

// Path joins elems under the root, e.g. Path("proc", "meminfo").
func (f FS) Path(elem ...string) string {
	return filepath.Join(append([]string{f.Root}, elem...)...)
}
