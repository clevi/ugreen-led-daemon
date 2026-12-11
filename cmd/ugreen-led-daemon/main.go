// Command ugreen-led-daemon drives UGREEN NAS front-panel LEDs.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/clevi/ugreen-led-daemon/internal/config"
	"github.com/clevi/ugreen-led-daemon/internal/leds"
	"github.com/clevi/ugreen-led-daemon/internal/sources"
)

const defaultLockPath = "/run/ugreen-led-daemon.lock"

// version is set at build time with -ldflags "-X main.version=vX.Y.Z".
// When it isn't, versionString falls back to the module version that
// `go install` records, then to "dev".
var version = ""

// runtimeDeps holds the host interfaces the daemon talks to; tests swap them
// for fakes so no test touches /proc, /sys, /dev/i2c-* or real commands.
type runtimeDeps struct {
	procFS   fs.FS
	netFS    fs.FS
	runner   sources.Runner
	lockPath string
	now      func() time.Time
	newCLI   func(ctx context.Context, cfg config.Settings) (leds.Writer, error)
}

func defaultDeps() runtimeDeps {
	return runtimeDeps{
		procFS:   os.DirFS("/proc"),
		netFS:    os.DirFS("/sys/class/net"),
		runner:   sources.Exec,
		lockPath: defaultLockPath,
		now:      time.Now,
		newCLI:   realCLIWriter,
	}
}

func main() {
	ensureSbinInPath()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Environ(), os.Stdout, os.Stderr, defaultDeps()))
}

// ensureSbinInPath appends /usr/sbin and /sbin if missing, since systemd or
// cron environments on TrueNAS may omit them where zpool, smartctl and
// modprobe live.
func ensureSbinInPath() {
	pathVal := os.Getenv("PATH")
	parts := filepath.SplitList(pathVal)
	seen := make(map[string]bool, len(parts))
	for _, p := range parts {
		seen[p] = true
	}
	for _, dir := range []string{"/usr/sbin", "/sbin"} {
		if !seen[dir] {
			parts = append(parts, dir)
		}
	}
	_ = os.Setenv("PATH", strings.Join(parts, string(os.PathListSeparator)))
}

func realCLIWriter(ctx context.Context, cfg config.Settings) (leds.Writer, error) {
	if err := leds.EnsureI2C(ctx); err != nil {
		return nil, err
	}
	dir, err := executableDir()
	if err != nil {
		return nil, err
	}
	cliPath, err := leds.EnsureCLI(ctx, cfg.CLI, dir)
	if err != nil {
		return nil, err
	}
	return leds.NewCLI(cliPath, cfg.Blink, cfg.Breath), nil
}

func executableDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locating daemon binary: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Dir(exe), nil
}

// run runs the daemon with the given arguments and environment, and returns
// the exit status: 0 for success, 2 for bad arguments or settings, 1 for
// anything else.
func run(ctx context.Context, args, environ []string, stdout, stderr io.Writer, deps runtimeDeps) int {
	fs := flag.NewFlagSet("ugreen-led-daemon", flag.ContinueOnError)
	fs.SetOutput(stderr)

	showVersion := fs.Bool("version", false, "print the version and exit")
	configPath := fs.String("config", "", "read `KEY=value` settings from this file; environment variables win")
	once := fs.Bool("once", false, "run one status check, set the LEDs, and exit")
	dryRun := fs.Bool("dry-run", false, "print LED changes to stdout instead of writing to hardware")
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

	ver := versionString(version, debug.ReadBuildInfo)
	if *showVersion {
		fmt.Fprintf(stdout, "ugreen-led-daemon %s\n", ver)
		return 0
	}

	cfg, err := config.Load(environ, *configPath)
	if err != nil {
		printSettingsError(stderr, err)
		return 2
	}

	if err := checkInterfaces(deps.netFS, cfg.NetIfs); err != nil {
		printSettingsError(stderr, err)
		return 2
	}

	if !*dryRun && deps.lockPath != "" {
		release, err := acquireLock(deps.lockPath)
		if err != nil {
			fmt.Fprintf(stderr, "ugreen-led-daemon: %v\n", err)
			return 1
		}
		defer func() { _ = release() }()
	}

	var writer leds.Writer
	if *dryRun {
		writer = &leds.Printer{Out: stdout}
	} else {
		writer, err = deps.newCLI(ctx, cfg)
		if err != nil {
			fmt.Fprintf(stderr, "ugreen-led-daemon: %v\n", err)
			return 1
		}
	}

	log := newLogger(stderr, deps.now)
	log.Info("%s starting (bays=%d, net=%s, dry-run=%v, once=%v)",
		ver, len(cfg.Bays), strings.Join(cfg.NetIfs, ","), *dryRun, *once)

	d := newDaemon(cfg, writer, deps, log)
	if *once {
		if err := d.runOnce(ctx); err != nil {
			return 1
		}
		return 0
	}
	if err := d.runLoop(ctx); err != nil {
		fmt.Fprintf(stderr, "ugreen-led-daemon: %v\n", err)
		return 1
	}
	return 0
}

func checkInterfaces(netFS fs.FS, ifaces []string) error {
	var errs []error
	for _, iface := range ifaces {
		if !sources.InterfaceExists(netFS, iface) {
			errs = append(errs, fmt.Errorf("%sNET_IF: interface %q does not exist", config.Prefix, iface))
		}
	}
	return errors.Join(errs...)
}

func printSettingsError(stderr io.Writer, err error) {
	fmt.Fprintln(stderr, "ugreen-led-daemon: invalid settings:")
	for _, line := range strings.Split(err.Error(), "\n") {
		fmt.Fprintf(stderr, "  %s\n", line)
	}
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
