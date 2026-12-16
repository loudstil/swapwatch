package procfs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixturesDir = "../../testdata/fixtures"

// TestFixturesComplete checks that every fixture holds the system-wide files
// the collector needs, and that each process directory is readable.
// It guards the fixtures themselves until real parsers land in step 1.
func TestFixturesComplete(t *testing.T) {
	entries, err := os.ReadDir(fixturesDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no fixtures found")
	}
	required := []string{"proc/meminfo", "proc/swaps", "proc/vmstat", "proc/mounts", "proc/stat", "proc/uptime", "etc/passwd"}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		t.Run(e.Name(), func(t *testing.T) {
			fs := New(filepath.Join(fixturesDir, e.Name()))
			for _, r := range required {
				if _, err := os.Stat(fs.Path(strings.Split(r, "/")...)); err != nil {
					t.Errorf("missing %s", r)
				}
			}
			pids, _ := filepath.Glob(fs.Path("proc", "[0-9]*"))
			if len(pids) == 0 {
				t.Error("no process directories")
			}
			for _, p := range pids {
				for _, f := range []string{"status", "stat", "cgroup", "cmdline"} {
					if _, err := os.Stat(filepath.Join(p, f)); err != nil {
						t.Errorf("%s: missing %s", filepath.Base(p), f)
					}
				}
			}
		})
	}
}

func TestPath(t *testing.T) {
	if got := New("").Path("proc", "meminfo"); got != "/proc/meminfo" {
		t.Errorf("live root: got %q", got)
	}
	if got := New("testdata/x").Path("proc", "1", "status"); got != "testdata/x/proc/1/status" {
		t.Errorf("fixture root: got %q", got)
	}
}
