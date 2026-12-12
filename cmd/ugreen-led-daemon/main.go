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
// When it is empty, versionString falls back to the VCS or module
// version Go records in build info, then to "dev".
var version string

// runtimeDeps holds the host interfaces the daemon talks to; tests swap them
// for fakes so no test touches /proc, /sys, /dev/i2c-* or real commands.
type runtimeDeps struct {
	procFS   fs.FS
	netFS    fs.FS
	runner   sources.Runner
	lockPath string
	now      func() time.Time
	newCLI   func(ctx context.Context, cfg config.Settings) (leds.Writer, error)

	// Used only by the status command.
	hostname   func() (string, error)
	executable func() (string, error)
	euid       func() int
	stdoutTTY  bool
	// probeLock reports whether a daemon holds the lock file, and its pid.
	probeLock func(path string) (held bool, pid int, err error)
}

func defaultDeps() runtimeDeps {
	return runtimeDeps{
		procFS:   os.DirFS("/proc"),
		netFS:    os.DirFS("/sys/class/net"),
		runner:   sources.Exec,
		lockPath: defaultLockPath,
		now:      time.Now,
		newCLI:   realCLIWriter,

		hostname:   os.Hostname,
		executable: os.Executable,
		euid:       os.Geteuid,
		stdoutTTY:  isTerminal(os.Stdout),
		probeLock:  probeLock,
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
	if cfg.CLI != "" {
		cliPath, err := leds.EnsureCLI(ctx, cfg.CLI, "")
		if err != nil {
			return nil, err
		}
		return leds.NewCLI(cliPath, cfg.Blink, cfg.Breath), nil
	}
	return leds.OpenI2C(cfg.Blink, cfg.Breath)
}

// usage is the daemon's help text, before its flags.
const usage = `Usage: ugreen-led-daemon [flags]
       ugreen-led-daemon status [--config FILE]

Drives the front-panel LEDs from disk and network activity, ZFS health and
drive temperature. "ugreen-led-daemon status" prints what every LED shows
and why; see "ugreen-led-daemon status --help".

Flags:
`

// run runs the daemon, or the status command when args start with
// "status", with the given arguments and environment, and returns the exit
// status: 0 for success, 2 for bad arguments or settings, 1 for anything
// else.
func run(ctx context.Context, args, environ []string, stdout, stderr io.Writer, deps runtimeDeps) int {
	if len(args) > 0 && args[0] == "status" {
		return runStatus(ctx, args[1:], environ, stdout, stderr, deps)
	}

	flags := flag.NewFlagSet("ugreen-led-daemon", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprint(stderr, usage)
		flags.PrintDefaults()
	}

	showVersion := flags.Bool("version", false, "print the version and exit")
	configPath := flags.String("config", "", "read KEY=value settings from `file`; environment variables win")
	once := flags.Bool("once", false, "run one status check, set the LEDs, and exit")
	dryRun := flags.Bool("dry-run", false, "print LED changes to stdout instead of writing to hardware")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(stderr, "ugreen-led-daemon: unexpected arguments: %v\n", flags.Args())
		flags.Usage()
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
	backend := "dry-run"
	if *dryRun {
		writer = &leds.Printer{Out: stdout}
	} else {
		writer, err = deps.newCLI(ctx, cfg)
		if err != nil {
			fmt.Fprintf(stderr, "ugreen-led-daemon: %v\n", err)
			return 1
		}
		if closer, ok := writer.(io.Closer); ok {
			defer func() { _ = closer.Close() }()
		}
		switch w := writer.(type) {
		case *leds.I2C:
			backend = "i2c:" + w.Device
		case *leds.CLI:
			backend = "cli:" + w.Path
		default:
			backend = "custom"
		}
	}

	log := newLogger(stderr, deps.now)
	log.Info("%s starting (bays=%d, net=%s, backend=%s, dry-run=%v, once=%v)",
		ver, len(cfg.Bays), strings.Join(cfg.NetIfs, ","), backend, *dryRun, *once)

	d := newDaemon(cfg, writer, deps, log)
	if *once {
		if err := d.runOnce(ctx); err != nil {
			return 1
		}
		return 0
	}
	d.runLoop(ctx)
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
