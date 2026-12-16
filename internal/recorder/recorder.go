// Package recorder samples swap in the background and writes it to the
// history database, so peaks are known even when nobody was watching. It
// uses the same sampler and the same one-minute window as the screen, so
// both report the same numbers.
package recorder

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/loudstil/swapwatch/internal/procfs"
	"github.com/loudstil/swapwatch/internal/sampler"
	"github.com/loudstil/swapwatch/internal/store"
)

// Defaults from the blueprint.
const (
	DefaultInterval = 10 * time.Second
	DefaultKeep     = 7 * 24 * time.Hour
	DefaultTop      = 20
	Growers         = 5
)

// pruneEvery is how often expired samples are deleted.
const pruneEvery = time.Hour

// quietFor is how long a repeated error stays out of the log.
const quietFor = 10 * time.Minute

// Config is what Run needs.
type Config struct {
	FS       procfs.FS
	DB       string
	Interval time.Duration
	Keep     time.Duration
	Top      int
	Options  sampler.Options // users, euid, page size, thresholds
	Host     string
	Log      *log.Logger

	// For tests. Now defaults to time.Now; Ticks, when set, replaces the
	// interval ticker.
	Now   func() time.Time
	Ticks <-chan time.Time
}

// Run records until ctx is cancelled. It fails at once if the database
// cannot be opened or another recorder holds it; after that, sampling and
// write errors are logged and recording goes on.
func Run(ctx context.Context, c Config) error {
	if c.Now == nil {
		c.Now = time.Now
	}
	w, err := store.Create(c.DB, store.Meta{Interval: c.Interval, Keep: c.Keep, Host: c.Host})
	if err != nil {
		return err
	}
	defer func() { _ = w.Close() }()

	c.Log.Printf("recording every %s to %s, keeping %s", c.Interval, c.DB, c.Keep)
	if c.Options.EUID != 0 {
		c.Log.Printf("not running as root: other users' processes may be hidden")
	}

	ticks := c.Ticks
	if ticks == nil {
		t := time.NewTicker(c.Interval)
		defer t.Stop()
		ticks = t.C
	}

	o := c.Options
	o.Group = sampler.GroupProcess
	var (
		history   []sampler.Snapshot
		lastPrune time.Time
		quiet     = map[string]time.Time{}
	)
	report := func(what string, err error) {
		now := c.Now()
		if last, ok := quiet[what]; ok && now.Sub(last) < quietFor {
			return
		}
		quiet[what] = now
		c.Log.Printf("%s: %v", what, err)
	}

	step := func() {
		now := c.Now()
		if now.Sub(lastPrune) >= pruneEvery {
			if n, err := w.Prune(now.Add(-c.Keep)); err != nil {
				report("prune", err)
			} else if n > 0 {
				c.Log.Printf("deleted %d samples older than %s", n, c.Keep)
			}
			lastPrune = now
		}
		snap, err := sampler.Take(c.FS, now)
		if err != nil {
			report("sample", err)
			return
		}
		delete(quiet, "sample")
		history = sampler.AppendWindow(history, snap, sampler.ChangeWindow)
		if len(history) < 2 {
			return // rates need two samples
		}
		tick, win := sampler.Reports(history, o)
		if err := w.Write(store.NewSample(tick, win, snap, c.Top, Growers)); err != nil {
			report("write", err)
			return
		}
		delete(quiet, "write")
	}

	step()
	for {
		select {
		case <-ctx.Done():
			c.Log.Printf("stopped")
			return nil
		case <-ticks:
			step()
		}
	}
}

// DefaultLogger writes to stderr without timestamps: journald adds them.
func DefaultLogger() *log.Logger { return log.New(os.Stderr, "", 0) }
