package recorder

import (
	"bytes"
	"context"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loudstil/swapwatch/internal/procfs"
	"github.com/loudstil/swapwatch/internal/sampler"
	"github.com/loudstil/swapwatch/internal/store"
)

var t0 = time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

// clock is a fake time the test moves forward between ticks.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type harness struct {
	cfg    Config
	clock  *clock
	ticks  chan time.Time
	logs   *bytes.Buffer
	cancel context.CancelFunc
	done   chan error
}

func start(t *testing.T, fixture string, keep time.Duration) *harness {
	t.Helper()
	return startFS(t, procfs.New(filepath.Join("../../testdata/fixtures", fixture)), keep)
}

// startFS runs a recorder over f with a fake clock and ticks. The config is
// complete before the goroutine starts, so nothing races with it.
func startFS(t *testing.T, f procfs.FS, keep time.Duration) *harness {
	t.Helper()
	h := &harness{clock: &clock{t: t0}, ticks: make(chan time.Time), logs: &bytes.Buffer{}, done: make(chan error, 1)}
	o := sampler.DefaultOptions()
	o.EUID = 1000
	o.Users, _ = f.Users()
	h.cfg = Config{
		FS: f, DB: filepath.Join(t.TempDir(), "history.db"), Interval: 10 * time.Second, Keep: keep,
		Top: 3, Options: o, Host: "web-01", Log: log.New(&syncWriter{w: h.logs}, "", 0),
		Now: h.clock.now, Ticks: h.ticks,
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	cfg := h.cfg
	go func() { h.done <- Run(ctx, cfg) }()
	return h
}

// tick advances the clock and delivers one tick; it returns once the
// recorder has taken it.
func (h *harness) tick(d time.Duration) {
	h.clock.add(d)
	h.ticks <- h.clock.now()
}

func (h *harness) stop(t *testing.T) {
	t.Helper()
	h.tick(0) // the unbuffered send above returns before the step ends; this one waits for it
	h.cancel()
	if err := <-h.done; err != nil {
		t.Fatal(err)
	}
}

type syncWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func TestRecords(t *testing.T) {
	h := start(t, "rhel9", DefaultKeep)
	for i := 0; i < 5; i++ {
		h.tick(10 * time.Second)
	}
	h.stop(t)

	r, err := store.Open(h.cfg.DB)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	info, err := r.Info()
	if err != nil {
		t.Fatal(err)
	}
	// The first step only primes the rates; then one sample per tick,
	// counting the extra tick stop sends.
	if !info.First.Equal(t0.Add(10*time.Second)) || !info.Last.Equal(t0.Add(50*time.Second)) || info.Interval != 10*time.Second {
		t.Errorf("info: %+v", info)
	}
	ref, ok, err := r.Max(t0, t0.Add(time.Hour))
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	p, err := r.Peak(ref.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Holders) != 3 || p.Holders[0].Name != "java" || p.Holders[0].User != "app" {
		t.Errorf("holders: %+v", p.Holders)
	}
	if !strings.Contains(h.logs.String(), "recording every 10s") || !strings.Contains(h.logs.String(), "not running as root") {
		t.Errorf("log: %q", h.logs.String())
	}
}

func TestPrunes(t *testing.T) {
	h := start(t, "rhel9", 30*time.Minute)
	for i := 0; i < 6; i++ {
		h.tick(20 * time.Minute)
	}
	h.stop(t)
	r, err := store.Open(h.cfg.DB)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	info, _ := r.Info()
	if span := info.Last.Sub(info.First); span > time.Hour {
		t.Errorf("kept %v of history with keep=30m and an hourly prune", span)
	}
	if !strings.Contains(h.logs.String(), "deleted") {
		t.Errorf("log should mention pruning: %q", h.logs.String())
	}
}

func TestSecondRecorderFails(t *testing.T) {
	h := start(t, "rhel9", DefaultKeep)
	h.tick(10 * time.Second)
	cfg := h.cfg
	cfg.Ticks = make(chan time.Time)
	if err := Run(context.Background(), cfg); !errors.Is(err, store.ErrLocked) {
		t.Errorf("second recorder: %v, want ErrLocked", err)
	}
	h.stop(t)
}

func TestSamplingErrorsAreLoggedOnce(t *testing.T) {
	// A missing /proc: errors are logged, not fatal, and not repeated on
	// every tick.
	h := startFS(t, procfs.New(t.TempDir()), DefaultKeep)
	for i := 0; i < 5; i++ {
		h.tick(10 * time.Second)
	}
	h.stop(t)
	if n := strings.Count(h.logs.String(), "sample:"); n != 1 {
		t.Errorf("sample error logged %d times, want once:\n%s", n, h.logs.String())
	}
}
