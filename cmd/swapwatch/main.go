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

	"github.com/loudstil/swapwatch/internal/procfs"
	"github.com/loudstil/swapwatch/internal/sampler"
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
)

const (
	minInterval = 100 * time.Millisecond
	maxInterval = time.Minute
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("swapwatch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, `Usage: swapwatch --once [--json] [--group process|service|user] [--interval 2s]

Reports how Linux swap is used and which processes hold it. Read-only.

`)
		fs.PrintDefaults()
	}
	once := fs.Bool("once", false, "take one sample over --interval, print it and exit")
	asJSON := fs.Bool("json", false, "with --once: print JSON (schema 1) instead of text")
	group := fs.String("group", sampler.GroupProcess, "group rows by process, service or user")
	interval := fs.Duration("interval", 2*time.Second, "time between the two readings used for rates (100ms to 1m)")
	root := fs.String("root", "/", "read kernel files under this folder instead of / (for testing)")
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
	if !*once {
		return fail("the live screen is not built yet; use --once (see --help)")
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

func collect(f procfs.FS, group string, interval time.Duration) (sampler.Report, error) {
	o := sampler.DefaultOptions()
	o.Group = group
	o.EUID = geteuid()
	o.PageSize = pageSize()
	users, err := f.Users()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return sampler.Report{}, err
	}
	o.Users = users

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
