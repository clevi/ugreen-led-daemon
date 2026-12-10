// Command ugreen-led-daemon drives UGREEN NAS front-panel LEDs.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

// version is overridden at build time via -ldflags "-X main.version=vX.Y.Z".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ugreen-led-daemon", flag.ContinueOnError)
	fs.SetOutput(stderr)

	showVersion := fs.Bool("version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "ugreen-led-daemon: unexpected arguments: %v\n", fs.Args())
		fs.Usage()
		return 2
	}

	if *showVersion {
		fmt.Fprintf(stdout, "ugreen-led-daemon %s\n", version)
		return 0
	}

	fmt.Fprintln(stderr, "ugreen-led-daemon: daemon loop is not implemented yet")
	return 1
}
