// Command swapwatch shows how Linux swap is used, which processes hold it,
// and when it peaked. See docs/swapwatch blueprint.md.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/loudstil/swapwatch/internal/config"
	"github.com/loudstil/swapwatch/internal/procfs"
	"github.com/loudstil/swapwatch/internal/sampler"
	"github.com/loudstil/swapwatch/internal/store"
	"github.com/loudstil/swapwatch/internal/ui"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// Replaced in tests.
var (
	now      = time.Now
	sleep    = time.Sleep
	hostname = os.Hostname
	geteuid  = os.Geteuid
	pageSize = func() uint64 { return uint64(os.Getpagesize()) }

	userConfigPath   = config.UserPath
	systemConfigPath = config.SystemPath

	runScreen  = ui.Run
	isTerminal = func(w io.Writer) bool {
		f, ok := w.(*os.File)
		return ok && term.IsTerminal(f.Fd())
	}
)

const (
	minInterval = 100 * time.Millisecond
	maxInterval = time.Minute
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "record" {
		return record(args[1:], stderr)
	}
	fs := flag.NewFlagSet("swapwatch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: swapwatch [--group process|service|user] [--interval 2s] [--db PATH] [--config PATH]
       swapwatch --once [--json] [--group ...] [--interval 2s] [--config PATH]
       swapwatch record [--db PATH] [--interval 10s] [--keep 168h] [--top 20] [--config PATH]

Shows how Linux swap is used and which processes hold it. Read-only.
Without --once it opens a live screen; press q to quit, "," for settings.
Settings are read from ~/.config/swapwatch/config.toml; flags override them.

`)
		fs.PrintDefaults()
	}
	once := fs.Bool("once", false, "take one sample over --interval, print it and exit")
	asJSON := fs.Bool("json", false, "with --once: print JSON (schema 1) instead of text")
	group := fs.String("group", sampler.GroupProcess, "group rows by process, service or user (default: the settings file's)")
	interval := fs.Duration("interval", 2*time.Second, "time between readings: the screen's refresh (default: the settings file's), or --once's sample (100ms to 1m)")
	configPath := fs.String("config", "", "settings file (default ~/.config/swapwatch/config.toml)")
	root := fs.String("root", "/", "read kernel files under this folder instead of / (for testing)")
	db := fs.String("db", store.DefaultPath, "the recorder's history, read by the screen (read-only)")
	showVersion := fs.Bool("version", false, "print the version and exit")

	// Nothing useful can be done if writing the error to stderr fails.
	fail := func(format string, a ...any) int {
		_, _ = fmt.Fprintf(stderr, "swapwatch: "+format+"\n", a...)
		return 1
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	if *showVersion {
		if _, err := fmt.Fprintf(stdout, "swapwatch %s\n", version); err != nil {
			return fail("%v", err)
		}
		return 0
	}
	if fs.NArg() > 0 {
		return fail("unexpected argument %q", fs.Arg(0))
	}
	switch *group {
	case sampler.GroupProcess, sampler.GroupService, sampler.GroupUser:
	default:
		return fail("--group must be process, service or user, not %q", *group)
	}
	if *interval < minInterval || *interval > maxInterval {
		return fail("--interval must be between %v and %v, not %v", minInterval, maxInterval, *interval)
	}
	if *asJSON && !*once {
		return fail("--json needs --once")
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	// The settings file. With no home folder the screen still works, and
	// its settings last for the session.
	path, note := *configPath, ""
	if path == "" {
		var err error
		if path, err = userConfigPath(); err != nil {
			path, note = "", err.Error()
		}
	}
	cfg, err := config.Load(path)
	if err != nil {
		return fail("%v", err)
	}

	if !*once {
		s := screenSettings{file: cfg, path: path, note: note, db: *db}
		s.group, s.refresh = cfg.Screen.Group, time.Duration(cfg.Screen.Refresh)
		if set["group"] {
			s.group = *group
		}
		if set["interval"] {
			s.refresh = *interval
		}
		return screen(procfs.New(*root), s, stdout, fail)
	}

	// --once takes only the thresholds from the file: its group and sample
	// time come from flags, so scripts get the same report everywhere.
	r, err := collect(procfs.New(*root), *group, cfg.Status, *interval)
	if err != nil {
		return fail("%v (swapwatch runs on Linux only)", err)
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(r); err != nil {
			return fail("%v", err)
		}
		return 0
	}
	if err := writeText(stdout, r); err != nil {
		return fail("%v", err)
	}
	return 0
}

// options are the report settings shared by --once, the screen and the
// recorder.
func options(f procfs.FS, group string, st config.Status) (sampler.Options, error) {
	o := sampler.DefaultOptions()
	o.Group = group
	o.WarnPercent, o.CritPercent, o.WarnPressure = st.WarnPercent, st.CritPercent, st.WarnPressure
	o.EUID = geteuid()
	o.PageSize = pageSize()
	users, err := f.Users()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return o, err
	}
	o.Users = users
	return o, nil
}

// screenSettings is what the screen starts with: the settings file, with
// --group and --interval applied when given.
type screenSettings struct {
	file    config.Config
	path    string // where the settings screen saves; empty: nowhere
	note    string // why there is no path
	db      string
	group   string
	refresh time.Duration
}

// screen opens the live screen after checking that it can work: output is
// a terminal and the kernel files can be read.
func screen(f procfs.FS, s screenSettings, stdout io.Writer, fail func(string, ...any) int) int {
	if !isTerminal(stdout) {
		return fail("the live screen needs a terminal; use --once for scripts and pipes")
	}
	o, err := options(f, s.group, s.file.Status)
	if err != nil {
		return fail("%v", err)
	}
	if _, err := sampler.Take(f, now()); err != nil {
		return fail("%v (swapwatch runs on Linux only)", err)
	}
	host, _ := hostname()
	// The recorder's settings are shown on the settings screen. Its file
	// is readable by everyone; a problem with it is shown there, not fatal.
	rec, recErr := config.Load(systemConfigPath)
	cfg := ui.Config{
		FS: f, Host: host, Refresh: s.refresh, Options: o, MinSwap: uint64(s.file.Screen.MinSwap), DB: s.db,
		Sort: s.file.Screen.Sort, Theme: s.file.Screen.Theme,
		Saved: s.file, SettingsFile: s.path, SettingsNote: s.note,
		Recorder: rec.Recorder, RecorderErr: recErr,
	}
	if err := runScreen(cfg); err != nil {
		return fail("%v", err)
	}
	return 0
}

func collect(f procfs.FS, group string, st config.Status, interval time.Duration) (sampler.Report, error) {
	o, err := options(f, group, st)
	if err != nil {
		return sampler.Report{}, err
	}

	prev, err := sampler.Take(f, now())
	if err != nil {
		return sampler.Report{}, err
	}
	sleep(interval)
	cur, err := sampler.Take(f, now())
	if err != nil {
		return sampler.Report{}, err
	}
	r := sampler.Build(prev, cur, o)
	r.Version = version
	r.Host, _ = hostname()
	return r, nil
}
