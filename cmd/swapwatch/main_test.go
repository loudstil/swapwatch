package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/loudstil/swapwatch/internal/store"
	"github.com/loudstil/swapwatch/internal/ui"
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
		{"screen needs a terminal", nil, 1, "", "needs a terminal; use --once"},
		{"json without once", []string{"--json"}, 1, "", "--json needs --once"},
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

// The screen starts when stdout is a terminal, with the group and refresh
// from the flags.
func TestScreenStarts(t *testing.T) {
	fake(t, 1000)
	oldRun, oldTerm := runScreen, isTerminal
	t.Cleanup(func() { runScreen, isTerminal = oldRun, oldTerm })
	isTerminal = func(io.Writer) bool { return true }
	var got ui.Config
	runScreen = func(c ui.Config) error { got = c; return nil }

	var out, errOut bytes.Buffer
	code := run([]string{"--root", filepath.Join(fixtures, "rhel9"), "--group", "service", "--interval", "5s", "--db", "/x/h.db"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if got.Options.Group != "service" || got.Refresh != 5*time.Second || got.Host != "web-01" || got.Options.Users[1001] != "app" || got.DB != "/x/h.db" {
		t.Errorf("config: %+v", got)
	}

	errOut.Reset()
	if code := run([]string{"--root", "/nonexistent"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "Linux only") {
		t.Errorf("not linux: exit %d, %q", code, errOut.String())
	}
}

func TestRecordArgs(t *testing.T) {
	fake(t, 1000)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--interval", "100ms"}, "--interval must be between 1s and 10m"},
		{[]string{"--keep", "10m"}, "--keep must be between 1h and 2160h"},
		{[]string{"--top", "0"}, "--top must be between 1 and 100"},
		{[]string{"extra"}, "unexpected argument"},
		{[]string{"--root", "/nonexistent", "--db", filepath.Join(t.TempDir(), "h.db")}, "Linux only"},
	} {
		var out, errOut bytes.Buffer
		if code := run(append([]string{"record"}, tt.args...), &out, &errOut); code != 1 || !strings.Contains(errOut.String(), tt.want) {
			t.Errorf("%v: exit %d, %q; want %q", tt.args, code, errOut.String(), tt.want)
		}
	}
}

// TestRecordWrites runs the real recorder for a moment against a fixture.
func TestRecordWrites(t *testing.T) {
	fake(t, 1000)
	now = time.Now // the recorder's ticker runs on real time
	old := recordContext
	t.Cleanup(func() { recordContext = old })
	recordContext = func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 1500*time.Millisecond)
	}
	db := filepath.Join(t.TempDir(), "history.db")
	var out, errOut bytes.Buffer
	code := run([]string{"record", "--root", filepath.Join(fixtures, "rhel9"), "--db", db, "--interval", "1s"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "recording every 1s") || !strings.Contains(errOut.String(), "stopped") {
		t.Errorf("log: %q", errOut.String())
	}
	r, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if info, _ := r.Info(); info.First.IsZero() || info.Host != "web-01" {
		t.Errorf("no sample recorded: %+v", info)
	}
}
