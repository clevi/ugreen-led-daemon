// Command ugreen-led-daemon drives UGREEN NAS front-panel LEDs.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
)

// version is set at build time with -ldflags "-X main.version=vX.Y.Z".
// When it is empty, versionString falls back to the VCS or module
// version Go records in build info, then to "dev".
var version string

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
		fmt.Fprintf(stdout, "ugreen-led-daemon %s\n", versionString(version, debug.ReadBuildInfo))
		return 0
	}

	fmt.Fprintln(stderr, "ugreen-led-daemon: daemon loop is not implemented yet")
	return 1
}

// versionString returns the version to print: the linker-set version if
// there is one, else the VCS or module version Go records, else "dev".
func versionString(linked string, readBuildInfo func() (*debug.BuildInfo, bool)) string {
	if linked != "" {
		return linked
	}
	if info, ok := readBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
