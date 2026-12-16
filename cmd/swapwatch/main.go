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

	runScreen  = ui.Run
	isTerminal = func(w io.Writer) bool {
		f, ok := w.(*os.File)
		return ok && term.IsTerminal(f.Fd())
	}
)

// minSwap hides processes holding less than 1 MB on the screen, the
// blueprint's min_swap default until the settings screen arrives.
const minSwap = 1 << 20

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
		_, _ = fmt.Fprint(stderr, `Usage: swapwatch [--group process|service|user] [--interval 2s] [--db PATH]
       swapwatch --once [--json] [--group ...] [--interval 2s]
       swapwatch record [--db PATH] [--interval 10s] [--keep 168h] [--top 20]

Shows how Linux swap is used and which processes hold it. Read-only.
Without --once it opens a live screen; press q to quit.

`)
		fs.PrintDefaults()
	}
	once := fs.Bool("once", false, "take one sample over --interval, print it and exit")
	asJSON := fs.Bool("json", false, "with --once: print JSON (schema 1) instead of text")
	group := fs.String("group", sampler.GroupProcess, "group rows by process, service or user")
	interval := fs.Duration("interval", 2*time.Second, "time between readings: the screen's refresh, or --once's sample (100ms to 1m)")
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
	if !*once {
		return screen(procfs.New(*root), *group, *interval, *db, stdout, fail)
	}

	r, err := collect(procfs.New(*root), *group, *interval)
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

// options are the report settings shared by --once and the screen.
func options(f procfs.FS, group string) (sampler.Options, error) {
	o := sampler.DefaultOptions()
	o.Group = group
	o.EUID = geteuid()
	o.PageSize = pageSize()
	users, err := f.Users()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return o, err
	}
	o.Users = users
	return o, nil
}

// screen opens the live screen after checking that it can work: output is
// a terminal and the kernel files can be read.
func screen(f procfs.FS, group string, refresh time.Duration, db string, stdout io.Writer, fail func(string, ...any) int) int {
	if !isTerminal(stdout) {
		return fail("the live screen needs a terminal; use --once for scripts and pipes")
	}
	o, err := options(f, group)
	if err != nil {
		return fail("%v", err)
	}
	if _, err := sampler.Take(f, now()); err != nil {
		return fail("%v (swapwatch runs on Linux only)", err)
	}
	host, _ := hostname()
	cfg := ui.Config{FS: f, Host: host, Refresh: refresh, Options: o, MinSwap: minSwap, DB: db}
	if err := runScreen(cfg); err != nil {
		return fail("%v", err)
	}
	return 0
}

func collect(f procfs.FS, group string, interval time.Duration) (sampler.Report, error) {
	o, err := options(f, group)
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
