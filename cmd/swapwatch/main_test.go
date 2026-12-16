package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite golden files")

const fixtures = "../../testdata/fixtures"

// fake replaces the clock, host and user so output is reproducible.
func fake(t *testing.T, euid int) {
	t.Helper()
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	oldNow, oldSleep, oldHost, oldEUID, oldPage, oldVersion := now, sleep, hostname, geteuid, pageSize, version
	now = func() time.Time { return at }
	sleep = func(d time.Duration) { at = at.Add(d) }
	hostname = func() (string, error) { return "web-01", nil }
	geteuid = func() int { return euid }
	pageSize = func() uint64 { return 4096 }
	version = "0.1.0"
	t.Cleanup(func() {
		now, sleep, hostname, geteuid, pageSize, version = oldNow, oldSleep, oldHost, oldEUID, oldPage, oldVersion
	})
}

func TestArgs(t *testing.T) {
	fake(t, 1000)
	tests := []struct {
		name     string
		args     []string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{"version", []string{"--version"}, 0, "swapwatch 0.1.0\n", ""},
		{"no args", nil, 1, "", "live screen is not built yet"},
		{"bad group", []string{"--once", "--group", "x"}, 1, "", "--group must be process, service or user"},
		{"tiny interval", []string{"--once", "--interval", "1ms"}, 1, "", "--interval must be between"},
		{"huge interval", []string{"--once", "--interval", "2m"}, 1, "", "--interval must be between"},
		{"stray arg", []string{"--once", "extra"}, 1, "", "unexpected argument"},
		{"unknown flag", []string{"--nope"}, 1, "", "flag provided but not defined"},
		{"not linux", []string{"--once", "--root", "/nonexistent"}, 1, "", "runs on Linux only"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := run(tt.args, &out, &errOut); code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if out.String() != tt.wantOut {
				t.Errorf("stdout = %q, want %q", out.String(), tt.wantOut)
			}
			if !strings.Contains(errOut.String(), tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", errOut.String(), tt.wantErr)
			}
		})
	}
}

// TestGolden runs --once against each fixture and compares with
// testdata/*.golden. Run `go test ./cmd/swapwatch -update` after an
// intended output change, and review the diff.
func TestGolden(t *testing.T) {
	cases := []struct {
		name string
		euid int
		args []string
	}{
		{"rhel9", 1000, nil},
		{"rhel9", 1000, []string{"--group", "service"}},
		{"rhel9", 1000, []string{"--group", "user"}},
		{"rhel9", 1000, []string{"--json"}},
		{"rhel9", 1000, []string{"--json", "--group", "service"}},
		{"rhel8", 1000, []string{"--group", "service"}},
		{"rhel8", 1000, []string{"--json"}},
		{"noswap", 1000, nil},
		{"noswap", 1000, []string{"--json"}},
		{"zram", 1000, nil},
		{"hidepid", 1000, nil},
		{"hidepid", 0, nil},
	}
	for _, c := range cases {
		file := c.name + strings.ReplaceAll(strings.Join(c.args, ""), "--", "_")
		if c.euid == 0 {
			file += "_root"
		}
		t.Run(file, func(t *testing.T) {
			fake(t, c.euid)
			args := append([]string{"--once", "--root", filepath.Join(fixtures, c.name)}, c.args...)
			var out, errOut bytes.Buffer
			if code := run(args, &out, &errOut); code != 0 {
				t.Fatalf("exit %d: %s", code, errOut.String())
			}
			if strings.Contains(file, "json") {
				var v map[string]any
				if err := json.Unmarshal(out.Bytes(), &v); err != nil {
					t.Fatalf("invalid JSON: %v", err)
				}
				if v["schema"] != float64(1) {
					t.Errorf("schema = %v, want 1", v["schema"])
				}
			}
			golden := filepath.Join("testdata", file+".golden")
			if *update {
				if err := os.MkdirAll("testdata", 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(golden, out.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run with -update to create it)", err)
			}
			if out.String() != string(want) {
				t.Errorf("output differs from %s:\n--- got\n%s\n--- want\n%s", golden, out.String(), want)
			}
		})
	}
}

func TestSize(t *testing.T) {
	for in, want := range map[uint64]string{0: "0", 512: "512 B", 22 << 10: "22 KB", 355 << 20: "355 MB", 1 << 30: "1.0 GB", 4398046511: "4.1 GB"} {
		if got := size(in); got != want {
			t.Errorf("size(%d) = %q, want %q", in, got, want)
		}
	}
	if got := change(-5 << 20); got != "-5 MB" {
		t.Errorf("change = %q", got)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// A failed write to stdout (closed pipe, full disk) must not exit 0.
func TestWriteFailureExits1(t *testing.T) {
	fake(t, 1000)
	root := filepath.Join(fixtures, "rhel9")
	for _, args := range [][]string{{"--version"}, {"--once", "--root", root}, {"--once", "--json", "--root", root}} {
		var errOut bytes.Buffer
		if code := run(args, brokenWriter{}, &errOut); code != 1 || !strings.Contains(errOut.String(), "broken pipe") {
			t.Errorf("%v: exit %d, stderr %q", args, code, errOut.String())
		}
	}
}
