// Command swapwatch shows how Linux swap is used, which processes hold it,
// and when it peaked. See docs/swapwatch blueprint.md.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("swapwatch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *showVersion {
		fmt.Fprintf(stdout, "swapwatch %s\n", version)
		return 0
	}
	fmt.Fprintln(stderr, "swapwatch: not built yet; only --version works in this build")
	return 1
}
