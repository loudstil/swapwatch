package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/loudstil/swapwatch/internal/config"
	"github.com/loudstil/swapwatch/internal/procfs"
	"github.com/loudstil/swapwatch/internal/recorder"
	"github.com/loudstil/swapwatch/internal/sampler"
	"github.com/loudstil/swapwatch/internal/store"
)

// recordContext ends on SIGINT or SIGTERM. Replaced in tests.
var recordContext = func() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// record runs "swapwatch record": the background recorder, normally started
// by systemd.
func record(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("swapwatch record", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: swapwatch record [--db PATH] [--interval 10s] [--keep 168h] [--top 20] [--config PATH]

Records swap use and the processes behind it to a SQLite file, so the screen
can show peaks from when nobody was watching. Runs until stopped.
Settings are read from /etc/swapwatch/config.toml; flags override them.

`)
		fs.PrintDefaults()
	}
	db := fs.String("db", store.DefaultPath, "history database to write")
	interval := fs.Duration("interval", recorder.DefaultInterval, "time between samples (1s to 10m; default: the settings file's)")
	keep := fs.Duration("keep", recorder.DefaultKeep, "how long to keep history (1h to 2160h; default: the settings file's keep_days)")
	top := fs.Int("top", recorder.DefaultTop, "swap holders to store per sample (1 to 100; default: the settings file's)")
	configPath := fs.String("config", systemConfigPath, "settings file")
	root := fs.String("root", "/", "read kernel files under this folder instead of / (for testing)")

	fail := func(format string, a ...any) int {
		_, _ = fmt.Fprintf(stderr, "swapwatch record: "+format+"\n", a...)
		return 1
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return fail("%v", err)
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !set["interval"] {
		*interval = time.Duration(cfg.Recorder.Interval)
	}
	if !set["keep"] {
		*keep = cfg.Recorder.Keep()
	}
	if !set["top"] {
		*top = cfg.Recorder.TopProcesses
	}
	switch {
	case fs.NArg() > 0:
		return fail("unexpected argument %q", fs.Arg(0))
	case *interval < time.Second || *interval > 10*time.Minute:
		return fail("--interval must be between 1s and 10m, not %v", *interval)
	case *keep < time.Hour || *keep > 90*24*time.Hour:
		return fail("--keep must be between 1h and 2160h, not %v", *keep)
	case *top < 1 || *top > 100:
		return fail("--top must be between 1 and 100, not %d", *top)
	}

	f := procfs.New(*root)
	o, err := options(f, sampler.GroupProcess, cfg.Status)
	if err != nil {
		return fail("%v", err)
	}
	if _, err := sampler.Take(f, now()); err != nil {
		return fail("%v (swapwatch runs on Linux only)", err)
	}
	host, _ := hostname()
	ctx, stop := recordContext()
	defer stop()
	err = recorder.Run(ctx, recorder.Config{
		FS: f, DB: *db, Interval: *interval, Keep: *keep, Top: *top,
		Options: o, Host: host, Log: log.New(stderr, "", 0),
	})
	if err != nil {
		return fail("%v", err)
	}
	return 0
}
