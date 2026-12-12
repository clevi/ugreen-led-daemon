// The status command: a one-off report, for people, of what every LED shows
// right now and why.

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/clevi/ugreen-led-daemon/internal/config"
	"github.com/clevi/ugreen-led-daemon/internal/leds"
	"github.com/clevi/ugreen-led-daemon/internal/rules"
	"github.com/clevi/ugreen-led-daemon/internal/sources"
)

// envFileName is the settings file the status command reads from the
// binary's own folder when --config isn't given.
const envFileName = "ugreen-led-daemon.env"

// statusUsage is the status command's help text, before its flags.
const statusUsage = `Usage: ugreen-led-daemon status [--config FILE] [--no-color]

Checks drive health, temperatures, pools and links once, and prints what
every LED shows and why. It never touches the LEDs, so it is safe to run
while the daemon is running. Run it as root (sudo) so it can read drive
temperatures.

Settings come from the environment and --config FILE. Without --config, it
reads ` + envFileName + ` from the binary's folder, if there is one.

Exit status: 0 when the report was printed, 1 when interrupted, 2 for bad
arguments or settings.

Flags:
`

// ledRow is one LED's line in the status report.
type ledRow struct {
	led   leds.LED
	state rules.State
	look  rules.Look
	// dimmed is whether night mode dims this LED, and nightOff whether it
	// turns it off.
	dimmed   bool
	nightOff bool
	details  []string
}

// statusReport is everything the status command prints.
type statusReport struct {
	host       string
	version    string
	at         time.Time
	configPath string
	daemon     daemonStatus
	night      bool
	nightLevel uint8
	rows       []ledRow
	// problems are checks that failed, so some details are missing.
	problems []string
	// hints are things the reader could do next.
	hints []string
}

// daemonStatus is whether a daemon is driving the LEDs.
type daemonStatus struct {
	known   bool
	running bool
	pid     int
}

// runStatus runs the status command and returns its exit status: 0 when
// the report was printed, 1 when interrupted or it can't print, 2 for bad
// arguments or settings.
func runStatus(ctx context.Context, args, environ []string, stdout, stderr io.Writer, deps runtimeDeps) int {
	flags := flag.NewFlagSet("ugreen-led-daemon status", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprint(stderr, statusUsage)
		flags.PrintDefaults()
	}
	configPath := flags.String("config", "", "read KEY=value settings from `file`; environment variables win")
	noColor := flags.Bool("no-color", false, "print without colors (also off when NO_COLOR is set or output isn't a terminal)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(stderr, "ugreen-led-daemon status: unexpected arguments: %v\n", flags.Args())
		flags.Usage()
		return 2
	}

	path := *configPath
	if path == "" {
		path = defaultEnvFile(deps.executable)
	}
	cfg, err := config.Load(environ, path)
	if err != nil {
		printSettingsError(stderr, err)
		if path == "" && !hasSettingsEnv(environ) {
			fmt.Fprintf(stderr, "No settings file found. Pass --config FILE, or put %s next to the binary.\n", envFileName)
		}
		return 2
	}

	now := time.Now
	if deps.now != nil {
		now = deps.now
	}
	d := newDaemon(cfg, nil, deps, newLogger(io.Discard, now))
	snap := d.collectStatus(ctx)
	if ctx.Err() != nil {
		// Interrupted (Ctrl+C): the checks were cut short, so a report
		// would show failures that aren't real.
		fmt.Fprintln(stderr, "ugreen-led-daemon status: interrupted")
		return 1
	}
	d.mergeStatus(snap)

	report := buildReport(cfg, d, snap, now())
	report.version = versionString(version, debug.ReadBuildInfo)
	report.configPath = path
	report.host = hostname(deps.hostname)
	var daemonErr error
	report.daemon, daemonErr = checkDaemon(deps.probeLock, deps.lockPath)
	if daemonErr != nil {
		report.problems = append(report.problems, fmt.Sprintf("Checking whether the daemon is running failed: %v", daemonErr))
	}
	report.addHints(snap, deps.euid)

	p := painter{on: !*noColor && deps.stdoutTTY && !hasEnv(environ, "NO_COLOR") && envValue(environ, "TERM") != "dumb"}
	if _, err := io.WriteString(stdout, report.render(p)); err != nil {
		fmt.Fprintf(stderr, "ugreen-led-daemon status: %v\n", err)
		return 1
	}
	return 0
}

// defaultEnvFile returns the path of envFileName in the folder of the
// running binary, or "" if there's no such file.
func defaultEnvFile(executable func() (string, error)) string {
	if executable == nil {
		return ""
	}
	exe, err := executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	path := filepath.Join(filepath.Dir(exe), envFileName)
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return ""
	}
	return path
}

func hostname(get func() (string, error)) string {
	if get == nil {
		return ""
	}
	name, err := get()
	if err != nil {
		return ""
	}
	return name
}

// checkDaemon reports whether a daemon holds the lock file at lockPath.
func checkDaemon(probe func(string) (bool, int, error), lockPath string) (daemonStatus, error) {
	if probe == nil || lockPath == "" {
		return daemonStatus{}, nil
	}
	held, pid, err := probe(lockPath)
	if err != nil {
		return daemonStatus{}, err
	}
	return daemonStatus{known: true, running: held, pid: pid}, nil
}

// hasSettingsEnv reports whether environ sets any daemon setting.
func hasSettingsEnv(environ []string) bool {
	for _, kv := range environ {
		if strings.HasPrefix(kv, config.Prefix) {
			return true
		}
	}
	return false
}

// hasEnv reports whether key is set to a non-empty value in environ.
func hasEnv(environ []string, key string) bool {
	return envValue(environ, key) != ""
}

// envValue returns key's value in environ: the last one, as config.Load
// reads settings.
func envValue(environ []string, key string) string {
	value := ""
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			value = v
		}
	}
	return value
}

// buildReport works out every LED's state from d, which has merged snap,
// and why it is in that state.
func buildReport(cfg config.Settings, d *daemon, snap statusSnapshot, now time.Time) statusReport {
	r := statusReport{
		at:         now,
		night:      cfg.Night.Contains(now),
		nightLevel: min(cfg.Brightness, cfg.NightBrightness),
	}
	params := cfg.LookParams()
	thresh := cfg.Thresholds()
	temps := make(map[string]tempResult, len(snap.temps))
	for _, t := range snap.temps {
		temps[t.serial] = t
	}

	bay := 0
	for _, u := range d.updates(now) {
		row := ledRow{
			led:   u.led,
			state: u.state,
			// Activity isn't measured by a one-off check.
			look: params.Look(u.state, rules.Moment{Night: r.night}),
		}
		if r.night {
			day := params.Look(u.state, rules.Moment{})
			row.nightOff = row.look == (rules.Look{}) && day != (rules.Look{})
			row.dimmed = row.look != (rules.Look{}) && row.look.Brightness < day.Brightness
		}
		switch u.led {
		case leds.Power:
			row.details = powerDetails(snap)
		case leds.Netdev:
			row.details = netDetails(snap, d.netFS)
		default:
			row.details = bayDetails(cfg.Bays[bay], u.state, snap, temps, thresh)
			bay++
		}
		r.rows = append(r.rows, row)
	}

	if snap.drivesErr != nil {
		r.problems = append(r.problems, fmt.Sprintf("Listing drives failed: %v", snap.drivesErr))
	}
	if snap.zpoolErr != nil {
		r.problems = append(r.problems, fmt.Sprintf("Reading pool health failed: %v", snap.zpoolErr))
	}
	for _, t := range snap.temps {
		if t.err != nil {
			r.problems = append(r.problems, fmt.Sprintf("Reading %s's temperature failed: %v", t.disk, t.err))
		}
	}
	for _, l := range snap.links {
		switch {
		case l.err != nil:
			r.problems = append(r.problems, fmt.Sprintf("Reading %s's link failed: %v", l.iface, l.err))
		case !sources.InterfaceExists(d.netFS, l.iface):
			r.problems = append(r.problems, fmt.Sprintf("Interface %s in %sNET_IF doesn't exist, so the daemon won't start.", l.iface, config.Prefix))
		}
	}
	return r
}

// addHints adds next steps for problems a reader can fix.
func (r *statusReport) addHints(snap statusSnapshot, euid func() int) {
	if euid != nil && euid() != 0 {
		for _, t := range snap.temps {
			if t.err != nil {
				r.hints = append(r.hints, "Drive temperatures need root: run it again with sudo.")
				break
			}
		}
	}
	if r.daemon.known && !r.daemon.running {
		r.hints = append(r.hints, "The daemon isn't running, so the LEDs may not show this. Check it with: systemctl status ugreen-led-daemon")
	}
}

func powerDetails(snap statusSnapshot) []string {
	if snap.zpoolErr != nil {
		return []string{"pool health unknown"}
	}
	if len(snap.zpool.Pools) == 0 {
		return []string{"no pools"}
	}
	details := make([]string, 0, len(snap.zpool.Pools))
	for _, pool := range snap.zpool.Pools {
		s := pool.Name + " " + pool.State
		switch {
		case pool.Resilvering:
			s += ", resilvering"
		case pool.Scrubbing:
			s += ", scrubbing"
		}
		if pool.HasErrors {
			s += ", data errors"
		}
		details = append(details, s)
	}
	return details
}

func netDetails(snap statusSnapshot, netFS fs.FS) []string {
	details := make([]string, 0, len(snap.links))
	for _, l := range snap.links {
		switch {
		case l.err != nil:
			details = append(details, l.iface+" unreadable")
		case !sources.InterfaceExists(netFS, l.iface):
			details = append(details, l.iface+" missing")
		case l.link.Up:
			details = append(details, l.iface+" up")
		default:
			details = append(details, l.iface+" down")
		}
	}
	return details
}

func bayDetails(serial string, state rules.State, snap statusSnapshot, temps map[string]tempResult, thresh rules.Thresholds) []string {
	if serial == "" {
		return []string{"no drive set in ULD_BAYS"}
	}
	if snap.drivesErr != nil {
		return []string{serial, "drive list unavailable"}
	}
	disk, present := snap.drives.BySerial[serial]
	if !present {
		return []string{serial, "not found"}
	}

	details := []string{serial, disk}
	switch {
	case snap.zpoolErr != nil:
		details = append(details, "ZFS unknown")
	default:
		if zfs := diskZFSStates(snap.zpool, snap.drives, disk); zfs != "" {
			details = append(details, zfs)
		} else if state == rules.DiskFault {
			details = append(details, "not in a pool, and ZFS has a device it can't find")
		} else {
			details = append(details, "not in a pool")
		}
	}

	t, ok := temps[serial]
	switch {
	case !ok:
	case t.err != nil:
		details = append(details, "temperature unknown")
	case t.temp.Asleep:
		details = append(details, "asleep")
	default:
		temp := formatTemp(thresh.Unit.FromCelsius(t.temp.Celsius), thresh.Unit)
		switch state {
		case rules.DiskHot:
			temp += fmt.Sprintf(" (hot from %d°%v)", thresh.Hot, thresh.Unit)
		case rules.DiskWarm:
			temp += fmt.Sprintf(" (warm from %d°%v)", thresh.Warm, thresh.Unit)
		}
		details = append(details, temp)
	}
	return details
}

// diskZFSStates returns the ZFS states of disk's partitions, such as
// "ONLINE" or "FAULTED", or "" if none is in a pool.
func diskZFSStates(z sources.Zpool, drives sources.Drives, disk string) string {
	seen := make(map[string]bool)
	var states []string
	for path, state := range z.Devices {
		if drives.DiskOf[strings.TrimPrefix(path, "/dev/")] != disk || seen[state] {
			continue
		}
		seen[state] = true
		states = append(states, state)
	}
	sort.Strings(states)
	return strings.Join(states, ", ")
}

func formatTemp(t float64, unit rules.TempUnit) string {
	return fmt.Sprintf("%.0f°%v", t, unit)
}

// colorName returns c's name from the README's list, or "#rrggbb".
func colorName(c rules.Color) string {
	for _, name := range rules.ColorNames() {
		if named, err := rules.ParseColor(name); err == nil && named == c {
			return name
		}
	}
	return c.String()
}

// lookText describes a look in words, such as "green solid" or "off".
func lookText(l rules.Look) string {
	if l == (rules.Look{}) {
		return "off"
	}
	return colorName(l.Color) + " " + l.Effect.String()
}

// render returns the report as text, colored if p is on.
func (r *statusReport) render(p painter) string {
	var b strings.Builder

	title := "UGREEN LEDs"
	if r.host != "" {
		title += " on " + r.host
	}
	fmt.Fprintf(&b, "%s  %s\n", p.paint(title, ansiBold), p.paint(r.at.Format("15:04:05")+"  ugreen-led-daemon "+r.version, ansiDim))

	switch {
	case !r.daemon.known:
		fmt.Fprintf(&b, "%s Daemon: unknown\n", p.paint("?", ansiDim))
	case r.daemon.running && r.daemon.pid > 0:
		fmt.Fprintf(&b, "%s Daemon: running (pid %d)\n", p.paint("●", ansiGreen), r.daemon.pid)
	case r.daemon.running:
		fmt.Fprintf(&b, "%s Daemon: running\n", p.paint("●", ansiGreen))
	default:
		fmt.Fprintf(&b, "%s Daemon: not running\n", p.paint("○", ansiYellow))
	}
	switch {
	case r.night && r.nightLevel == 0:
		fmt.Fprintf(&b, "%s Night mode: on, dimmed LEDs are off\n", p.paint("☾", ansiBlue))
	case r.night:
		fmt.Fprintf(&b, "%s Night mode: on, dimmed LEDs at brightness %d\n", p.paint("☾", ansiBlue), r.nightLevel)
	}
	b.WriteString("\n")

	ledWidth, stateWidth, lookWidth := 0, 0, 0
	for _, row := range r.rows {
		ledWidth = max(ledWidth, utf8.RuneCountInString(string(row.led)))
		stateWidth = max(stateWidth, utf8.RuneCountInString(row.state.Name()))
		lookWidth = max(lookWidth, utf8.RuneCountInString(rowLookText(row)))
	}
	for _, row := range r.rows {
		fmt.Fprintf(&b, "  %s  %s  %s  %s  %s\n",
			p.dot(row.look),
			pad(string(row.led), ledWidth),
			p.paint(pad(row.state.Name(), stateWidth), levelCodes(row.state.Level())...),
			p.paint(pad(rowLookText(row), lookWidth), ansiDim),
			strings.Join(row.details, " · "),
		)
	}
	b.WriteString("\n")
	b.WriteString(r.summary(p))
	b.WriteString("\n")

	for _, problem := range r.problems {
		fmt.Fprintf(&b, "%s %s\n", p.paint("!", ansiYellow, ansiBold), problem)
	}
	for _, hint := range r.hints {
		fmt.Fprintf(&b, "%s %s\n", p.paint("→", ansiCyan), hint)
	}
	if r.configPath != "" {
		fmt.Fprintf(&b, "%s\n", p.paint("Settings: "+r.configPath, ansiDim))
	}
	return b.String()
}

func rowLookText(row ledRow) string {
	text := lookText(row.look)
	switch {
	case row.nightOff:
		text += " (night)"
	case row.dimmed:
		text += " (dim)"
	}
	return text
}

// summary is one line: which LEDs need attention, "All OK", or that some
// checks failed, so the LEDs may hide a problem.
func (r *statusReport) summary(p painter) string {
	var attention, notices []string
	for _, row := range r.rows {
		item := string(row.led) + " " + row.state.Name()
		switch row.state.Level() {
		case rules.LevelError, rules.LevelWarning:
			attention = append(attention, item)
		case rules.LevelNotice:
			notices = append(notices, item)
		}
	}
	if len(attention) > 0 {
		line := p.paint("✗ Needs attention:", ansiRed, ansiBold) + " " + strings.Join(attention, ", ")
		if len(notices) > 0 {
			line += p.paint("  (also: "+strings.Join(notices, ", ")+")", ansiDim)
		}
		return line
	}
	line := p.paint("✓ All OK", ansiGreen, ansiBold)
	if len(r.problems) > 0 {
		line = p.paint("! Some checks failed, so this may be incomplete:", ansiYellow, ansiBold) + " see below"
	}
	if len(notices) > 0 {
		line += p.paint("  (notices: "+strings.Join(notices, ", ")+")", ansiDim)
	}
	return line
}

// pad left-aligns s in a field of width runes.
func pad(s string, width int) string {
	if n := utf8.RuneCountInString(s); n < width {
		return s + strings.Repeat(" ", width-n)
	}
	return s
}

// ANSI SGR codes used by painter.
const (
	ansiBold   = "1"
	ansiDim    = "2"
	ansiBlink  = "5"
	ansiRed    = "31"
	ansiGreen  = "32"
	ansiYellow = "33"
	ansiBlue   = "34"
	ansiCyan   = "36"
)

// painter adds ANSI colors to text when on, and leaves it plain when off.
type painter struct {
	on bool
}

func (p painter) paint(s string, codes ...string) string {
	if !p.on || len(codes) == 0 {
		return s
	}
	return "\x1b[" + strings.Join(codes, ";") + "m" + s + "\x1b[0m"
}

// dot is a filled circle in the LED's own color, blinking when the LED
// blinks, or an empty circle when the LED is off.
func (p painter) dot(l rules.Look) string {
	if l == (rules.Look{}) {
		return p.paint("○", ansiDim)
	}
	codes := []string{fmt.Sprintf("38;2;%d;%d;%d", l.Color.R, l.Color.G, l.Color.B)}
	if l.Effect == rules.Blink {
		codes = append(codes, ansiBlink)
	}
	return p.paint("●", codes...)
}

func levelCodes(l rules.Level) []string {
	switch l {
	case rules.LevelError:
		return []string{ansiRed, ansiBold}
	case rules.LevelWarning:
		return []string{ansiYellow, ansiBold}
	case rules.LevelNotice:
		return []string{ansiCyan}
	case rules.LevelOK:
		return []string{ansiGreen}
	}
	return []string{ansiDim}
}

// isTerminal reports whether f is a terminal (a character device).
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&fs.ModeCharDevice != 0
}
