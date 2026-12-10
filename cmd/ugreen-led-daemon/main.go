// Command ugreen-led-daemon drives UGREEN NAS front-panel LEDs.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"

	"github.com/clevi/ugreen-led-daemon/internal/config"
)

// version is set at build time with -ldflags "-X main.version=vX.Y.Z".
// When it isn't, versionString falls back to the module version that
// `go install` records, then to "dev".
var version = ""

func main() {
	os.Exit(run(os.Args[1:], os.Environ(), os.Stdout, os.Stderr))
}

// run runs the daemon with the given arguments and environment, and returns
// the exit status: 0 for success, 2 for bad arguments or settings, 1 for
// anything else.
func run(args, environ []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ugreen-led-daemon", flag.ContinueOnError)
	fs.SetOutput(stderr)

	showVersion := fs.Bool("version", false, "print the version and exit")
	configPath := fs.String("config", "", "read `KEY=value` settings from this file; environment variables win")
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

	if _, err := config.Load(environ, *configPath); err != nil {
		fmt.Fprintln(stderr, "ugreen-led-daemon: invalid settings:")
		for _, line := range strings.Split(err.Error(), "\n") {
			fmt.Fprintf(stderr, "  %s\n", line)
		}
		return 2
	}

	fmt.Fprintln(stderr, "ugreen-led-daemon: daemon loop is not implemented yet")
	return 1
}

// versionString returns the version to print: the linker-set version if
// there is one, else the main module's version from the build info, else
// "dev".
func versionString(linked string, readBuildInfo func() (*debug.BuildInfo, bool)) string {
	if linked != "" {
		return linked
	}
	if info, ok := readBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
