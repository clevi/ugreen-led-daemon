// Tests for the status command, against fake drives, pools and links.

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// statusDeps returns fake host deps for the status command: drives A1 (sda)
// and B2 (sdb) in pool tank, eth0 up, 34 °C, run as root, on host nas1, no
// daemon running, with the binary in a temp folder that holds envFile if
// it's not "".
func statusDeps(t *testing.T, envFile string) runtimeDeps {
	t.Helper()
	deps := fakeHostDeps(t, nil)
	dir := t.TempDir()
	if envFile != "" {
		if err := os.WriteFile(filepath.Join(dir, envFileName), []byte(envFile), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	deps.executable = func() (string, error) { return filepath.Join(dir, "ugreen-led-daemon"), nil }
	deps.hostname = func() (string, error) { return "nas1", nil }
	deps.euid = func() int { return 0 }
	deps.probeLock = func(string) (bool, int, error) { return false, 0, nil }
	return deps
}

// runStatusCmd runs "ugreen-led-daemon status" with args and environ.
func runStatusCmd(t *testing.T, deps runtimeDeps, environ []string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(context.Background(), append([]string{"status"}, args...), environ, &out, &errOut, deps)
	return code, out.String(), errOut.String()
}

func TestStatusHealthy(t *testing.T) {
	setVersion(t, "v1.2.3")
	deps := statusDeps(t, "ULD_BAYS=A1,B2,\nULD_NET_IF=eth0\n")
	exe, err := deps.executable()
	if err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(filepath.Dir(exe), envFileName)

	code, stdout, stderr := runStatusCmd(t, deps, nil)
	if code != 0 {
		t.Fatalf("status exit code = %d, want 0; stderr=%q", code, stderr)
	}
	want := `UGREEN LEDs on nas1  14:00:00  ugreen-led-daemon v1.2.3
○ Daemon: not running

  ●  power   OK     white solid  tank ONLINE
  ●  netdev  UP     white solid  eth0 up
  ●  disk1   OK     green solid  A1 · sda · ONLINE · 34°C
  ●  disk2   OK     green solid  B2 · sdb · ONLINE · 34°C
  ○  disk3   EMPTY  off          no drive set in ULD_BAYS

✓ All OK
→ The daemon isn't running, so the LEDs may not show this. Check it with: systemctl status ugreen-led-daemon
Settings: ` + envPath + "\n"
	if stdout != want {
		t.Errorf("status stdout =\n%s\nwant\n%s", stdout, want)
	}
	if stderr != "" {
		t.Errorf("status stderr = %q, want empty", stderr)
	}
}

func TestStatusDaemonRunning(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0\n")
	deps.probeLock = func(path string) (bool, int, error) {
		if path != deps.lockPath {
			t.Errorf("probeLock(%q), want %q", path, deps.lockPath)
		}
		return true, 4242, nil
	}

	code, stdout, _ := runStatusCmd(t, deps, nil)
	if code != 0 {
		t.Fatalf("status exit code = %d, want 0", code)
	}
	want := "● Daemon: running (pid 4242)\n"
	if !strings.Contains(stdout, want) {
		t.Errorf("status stdout = %q, want it to contain %q", stdout, want)
	}
	if strings.Contains(stdout, "isn't running") {
		t.Errorf("status stdout = %q, want no not-running hint", stdout)
	}
}

func TestStatusProblems(t *testing.T) {
	deps := statusDeps(t, "")
	deps.netFS = fstest.MapFS{
		"eth0/operstate":             &fstest.MapFile{Data: []byte("down\n")},
		"eth0/statistics/rx_packets": &fstest.MapFile{Data: []byte("0\n")},
		"eth0/statistics/tx_packets": &fstest.MapFile{Data: []byte("0\n")},
	}
	deps.runner = func(_ context.Context, name string, args ...string) ([]byte, error) {
		switch name {
		case "lsblk":
			return []byte(`{"blockdevices":[
				{"name":"sda","pkname":null,"type":"disk","serial":"A1"},
				{"name":"sda1","pkname":"sda","type":"part","serial":null},
				{"name":"sdb","pkname":null,"type":"disk","serial":"B2"},
				{"name":"sdb1","pkname":"sdb","type":"part","serial":null},
				{"name":"sdc","pkname":null,"type":"disk","serial":"C3"},
				{"name":"sdd","pkname":null,"type":"disk","serial":"D4"},
				{"name":"sdd1","pkname":"sdd","type":"part","serial":null}
			]}`), nil
		case "zpool":
			return []byte(`  pool: tank
 state: DEGRADED
  scan: resilver in progress since Fri Dec 11 10:00:00 2026
config:
	NAME        STATE     READ WRITE CKSUM
	tank        DEGRADED     0     0     0
	  mirror-0  DEGRADED     0     0     0
	    /dev/sda1  ONLINE    0     0     0
	    /dev/sdb1  FAULTED   0     0     0
	    /dev/sdd1  ONLINE    0     0     0
errors: No known data errors
`), nil
		case "smartctl":
			switch args[len(args)-1] {
			case "/dev/sda":
				return []byte(`{"temperature":{"current":51}}`), nil
			case "/dev/sdd":
				return nil, errors.New("permission denied")
			}
			return []byte(`{"temperature":{"current":30}}`), nil
		}
		return nil, errors.New("unexpected command: " + name)
	}
	deps.euid = func() int { return 1000 }
	environ := []string{"ULD_BAYS=A1,B2,C3,D4,E5", "ULD_NET_IF=eth0"}

	code, stdout, _ := runStatusCmd(t, deps, environ)
	if code != 0 {
		t.Fatalf("status exit code = %d, want 0", code)
	}
	for _, want := range []string{
		"●  power   FAULT   red blink     tank DEGRADED, resilvering\n",
		"●  netdev  DOWN    red blink     eth0 down\n",
		"●  disk1   HOT     orange solid  A1 · sda · ONLINE · 51°C (hot from 50°C)\n",
		"●  disk2   FAULT   red blink     B2 · sdb · FAULTED · 30°C\n",
		"●  disk3   UNUSED  blue solid    C3 · sdc · not in a pool · 30°C\n",
		"●  disk4   OK      green solid   D4 · sdd · ONLINE · temperature unknown\n",
		"●  disk5   FAULT   red blink     E5 · not found\n",
		"✗ Needs attention: power FAULT, netdev DOWN, disk1 HOT, disk2 FAULT, disk5 FAULT  (also: disk3 UNUSED)\n",
		"! Reading sdd's temperature failed: running smartctl on sdd: permission denied\n",
		"→ Drive temperatures need root: run it again with sudo.\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("status stdout =\n%s\nwant it to contain %q", stdout, want)
		}
	}
	if strings.Contains(stdout, "Settings:") {
		t.Errorf("status stdout = %q, want no Settings line without a settings file", stdout)
	}
}

func TestStatusAsRootHasNoSudoHint(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0\n")
	deps.runner = failingSmartctl(deps.runner)

	_, stdout, _ := runStatusCmd(t, deps, nil)
	if !strings.Contains(stdout, "temperature unknown") {
		t.Errorf("status stdout = %q, want temperature unknown", stdout)
	}
	if strings.Contains(stdout, "sudo") {
		t.Errorf("status stdout = %q, want no sudo hint when run as root", stdout)
	}
}

// failingSmartctl wraps run so smartctl always fails.
func failingSmartctl(run func(context.Context, string, ...string) ([]byte, error)) func(context.Context, string, ...string) ([]byte, error) {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "smartctl" {
			return nil, errors.New("exit status 2")
		}
		return run(ctx, name, args...)
	}
}

func TestStatusChecksFail(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0,eth9\n")
	deps.runner = func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("command not found")
	}

	code, stdout, _ := runStatusCmd(t, deps, nil)
	if code != 0 {
		t.Fatalf("status exit code = %d, want 0", code)
	}
	for _, want := range []string{
		"power   FAULT     red blink     pool health unknown\n",
		"netdev  DEGRADED  orange solid  eth0 up · eth9 missing\n",
		"disk1   FAULT     red blink     A1 · drive list unavailable\n",
		"! Listing drives failed: running lsblk: command not found\n",
		"! Reading pool health failed: running zpool status: command not found\n",
		"! Interface eth9 in ULD_NET_IF doesn't exist, so the daemon won't start.\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("status stdout =\n%s\nwant it to contain %q", stdout, want)
		}
	}
}

func TestStatusOneLinkDown(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0,eth1\n")
	deps.netFS = fstest.MapFS{
		"eth0/operstate":             &fstest.MapFile{Data: []byte("up\n")},
		"eth0/statistics/rx_packets": &fstest.MapFile{Data: []byte("100\n")},
		"eth0/statistics/tx_packets": &fstest.MapFile{Data: []byte("50\n")},
		"eth1/operstate":             &fstest.MapFile{Data: []byte("down\n")},
		"eth1/statistics/rx_packets": &fstest.MapFile{Data: []byte("0\n")},
		"eth1/statistics/tx_packets": &fstest.MapFile{Data: []byte("0\n")},
	}

	code, stdout, _ := runStatusCmd(t, deps, nil)
	if code != 0 {
		t.Fatalf("status exit code = %d, want 0", code)
	}
	for _, want := range []string{
		"●  netdev  DEGRADED  orange solid  eth0 up · eth1 down\n",
		"✗ Needs attention: netdev DEGRADED\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("status stdout =\n%s\nwant it to contain %q", stdout, want)
		}
	}
}

func TestStatusNight(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0\nULD_NIGHT_START=13:00\nULD_NIGHT_END=15:00\nULD_NIGHT_BRIGHTNESS=8\n")

	_, stdout, _ := runStatusCmd(t, deps, nil)
	for _, want := range []string{
		"☾ Night mode: on, dimmed LEDs at brightness 8\n",
		"disk1   OK  green solid (dim)  A1",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("status stdout =\n%s\nwant it to contain %q", stdout, want)
		}
	}
}

func TestStatusFahrenheit(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0\nULD_TEMP_UNIT=F\nULD_TEMP_WARM=90\nULD_TEMP_HOT=100\n")

	_, stdout, _ := runStatusCmd(t, deps, nil)
	if want := "A1 · sda · ONLINE · 93°F (warm from 90°F)\n"; !strings.Contains(stdout, want) {
		t.Errorf("status stdout =\n%s\nwant it to contain %q", stdout, want)
	}
}

func TestStatusColor(t *testing.T) {
	const greenDot = "\x1b[38;2;0;255;0m●\x1b[0m"
	tests := []struct {
		name      string
		tty       bool
		environ   []string
		args      []string
		wantColor bool
	}{
		{name: "terminal", tty: true, wantColor: true},
		{name: "not a terminal", tty: false},
		{name: "NO_COLOR", tty: true, environ: []string{"NO_COLOR=1"}},
		{name: "empty NO_COLOR keeps color", tty: true, environ: []string{"NO_COLOR="}, wantColor: true},
		{name: "dumb terminal", tty: true, environ: []string{"TERM=dumb"}},
		{name: "--no-color", tty: true, args: []string{"--no-color"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0\n")
			deps.stdoutTTY = tt.tty

			_, stdout, _ := runStatusCmd(t, deps, tt.environ, tt.args...)
			if got := strings.Contains(stdout, greenDot); got != tt.wantColor {
				t.Errorf("status stdout has green dot = %v, want %v; stdout=%q", got, tt.wantColor, stdout)
			}
			if !tt.wantColor && strings.Contains(stdout, "\x1b[") {
				t.Errorf("status stdout = %q, want no escape codes", stdout)
			}
		})
	}
}

func TestStatusBlinkingDot(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=Z9\nULD_NET_IF=eth0\n")
	deps.stdoutTTY = true

	_, stdout, _ := runStatusCmd(t, deps, nil)
	if want := "\x1b[38;2;255;0;0;5m●\x1b[0m"; !strings.Contains(stdout, want) {
		t.Errorf("status stdout = %q, want a blinking red dot %q", stdout, want)
	}
}

func TestStatusSettings(t *testing.T) {
	explicit := filepath.Join(t.TempDir(), "other.env")
	if err := os.WriteFile(explicit, []byte("ULD_BAYS=B2\nULD_NET_IF=eth0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name           string
		envFile        string
		environ        []string
		args           []string
		wantCode       int
		wantStdoutPart string
		wantStderrPart string
		// notStderrPart must not be in stderr, if set.
		notStderrPart string
	}{
		{
			name:           "env file next to the binary",
			envFile:        "ULD_BAYS=A1\nULD_NET_IF=eth0\n",
			wantStdoutPart: "disk1   OK  green solid  A1",
		},
		{
			name:           "environment wins over the env file",
			envFile:        "ULD_BAYS=A1\nULD_NET_IF=eth0\n",
			environ:        []string{"ULD_BAYS=B2"},
			wantStdoutPart: "disk1   OK  green solid  B2",
		},
		{
			name:           "--config replaces the env file",
			envFile:        "ULD_BAYS=A1\nULD_NET_IF=eth0\n",
			args:           []string{"--config", explicit},
			wantStdoutPart: "Settings: " + explicit,
		},
		{
			name:           "environment only",
			environ:        []string{"ULD_BAYS=A1", "ULD_NET_IF=eth0"},
			wantStdoutPart: "disk1   OK  green solid  A1",
		},
		{
			name:           "no settings anywhere",
			wantCode:       2,
			wantStderrPart: "comma-separated\nNo settings file found. Pass --config FILE, or put ugreen-led-daemon.env next to the binary.\n",
		},
		{
			name:           "invalid setting",
			envFile:        "ULD_BAYS=A1\nULD_NET_IF=eth0\nULD_BRIGHTNESS=300\n",
			wantCode:       2,
			wantStderrPart: "ULD_BRIGHTNESS",
		},
		{
			name:           "invalid setting in the environment only",
			environ:        []string{"ULD_BAYS=A1", "ULD_NET_IF=eth0", "ULD_BRIGHTNESS=300"},
			wantCode:       2,
			wantStderrPart: "ULD_BRIGHTNESS",
			notStderrPart:  "No settings file found",
		},
		{
			name:           "unexpected argument",
			envFile:        "ULD_BAYS=A1\nULD_NET_IF=eth0\n",
			args:           []string{"extra"},
			wantCode:       2,
			wantStderrPart: "unexpected arguments: [extra]",
		},
		{
			name:           "help",
			args:           []string{"--help"},
			wantCode:       0,
			wantStderrPart: "Usage: ugreen-led-daemon status [--config FILE] [--no-color]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := statusDeps(t, tt.envFile)
			code, stdout, stderr := runStatusCmd(t, deps, tt.environ, tt.args...)
			if code != tt.wantCode {
				t.Errorf("status exit code = %d, want %d; stderr=%q", code, tt.wantCode, stderr)
			}
			if !strings.Contains(stdout, tt.wantStdoutPart) {
				t.Errorf("status stdout =\n%s\nwant it to contain %q", stdout, tt.wantStdoutPart)
			}
			if !strings.Contains(stderr, tt.wantStderrPart) {
				t.Errorf("status stderr =\n%s\nwant it to contain %q", stderr, tt.wantStderrPart)
			}
			if tt.notStderrPart != "" && strings.Contains(stderr, tt.notStderrPart) {
				t.Errorf("status stderr =\n%s\nwant it not to contain %q", stderr, tt.notStderrPart)
			}
		})
	}
}

func TestStatusPoolsAndColors(t *testing.T) {
	tests := []struct {
		name     string
		zpool    string
		envExtra string
		// wantPower are the power row's columns, in order.
		wantPower []string
	}{
		{
			name:      "scrub with data errors",
			zpool:     "  pool: tank\n state: ONLINE\n  scan: scrub in progress since Fri\nconfig:\n\tNAME STATE READ WRITE CKSUM\n\ttank ONLINE 0 0 0\n\t  /dev/sda1 ONLINE 0 0 0\nerrors: 2 data errors, use '-v' for a list\n",
			wantPower: []string{"FAULT", "red blink", "tank ONLINE, scrubbing, data errors"},
		},
		{
			name:      "no pools",
			zpool:     "no pools available\n",
			wantPower: []string{"OK", "white solid", "no pools"},
		},
		{
			name:      "custom color shows as hex",
			zpool:     "no pools available\n",
			envExtra:  "ULD_POWER_OK_COLOR=#123456\n",
			wantPower: []string{"OK", "#123456 solid", "no pools"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0\n"+tt.envExtra)
			run := deps.runner
			deps.runner = func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if name == "zpool" {
					return []byte(tt.zpool), nil
				}
				return run(ctx, name, args...)
			}

			_, stdout, _ := runStatusCmd(t, deps, nil)
			if got := columns(stdout, "power"); !slices.Equal(got, tt.wantPower) {
				t.Errorf("power row columns = %q, want %q; stdout=\n%s", got, tt.wantPower, stdout)
			}
		})
	}
}

// columns returns the columns after the dot and LED name in led's row of a
// plain status report, split on runs of two or more spaces.
func columns(report, led string) []string {
	for _, line := range strings.Split(report, "\n") {
		f := regexp.MustCompile(`\s{2,}`).Split(strings.TrimSpace(line), -1)
		if len(f) > 2 && f[1] == led {
			return f[2:]
		}
	}
	return nil
}

func TestIsTerminal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Error("isTerminal(regular file) = true, want false")
	}
}

func TestStatusDaemonCheckFails(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0\n")
	deps.probeLock = func(string) (bool, int, error) {
		return false, 0, errors.New("opening lock file: permission denied")
	}

	code, stdout, _ := runStatusCmd(t, deps, nil)
	if code != 0 {
		t.Fatalf("status exit code = %d, want 0", code)
	}
	for _, want := range []string{
		"? Daemon: unknown\n",
		"! Checking whether the daemon is running failed: opening lock file: permission denied\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("status stdout =\n%s\nwant it to contain %q", stdout, want)
		}
	}
	if strings.Contains(stdout, "isn't running") {
		t.Errorf("status stdout = %q, want no not-running hint when it can't tell", stdout)
	}
}

func TestStatusInterrupted(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0\n")
	ctx, cancel := context.WithCancel(context.Background())
	run := deps.runner
	deps.runner = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "zpool" {
			cancel() // Ctrl+C while a check runs.
			return nil, ctx.Err()
		}
		return run(ctx, name, args...)
	}

	var stdout, stderr bytes.Buffer
	code := runStatus(ctx, nil, nil, &stdout, &stderr, deps)
	if code != 1 {
		t.Errorf("status exit code = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("status stdout = %q, want no report after an interrupt", stdout.String())
	}
	if want := "ugreen-led-daemon status: interrupted\n"; stderr.String() != want {
		t.Errorf("status stderr = %q, want %q", stderr.String(), want)
	}
}

func TestStatusSummary(t *testing.T) {
	tests := []struct {
		name    string
		environ []string
		// smartctlFails makes every temperature read fail.
		smartctlFails bool
		want          string
	}{
		{
			name:    "all OK",
			environ: []string{"ULD_BAYS=A1,B2", "ULD_NET_IF=eth0"},
			want:    "✓ All OK\n",
		},
		{
			name:    "notices only",
			environ: []string{"ULD_BAYS=A1", "ULD_NET_IF=eth0", "ULD_TEMP_WARM=30"},
			want:    "✓ All OK  (notices: disk1 WARM)\n",
		},
		{
			name:          "failed checks",
			environ:       []string{"ULD_BAYS=A1", "ULD_NET_IF=eth0"},
			smartctlFails: true,
			want:          "! Some checks failed, so this may be incomplete: see below\n",
		},
		{
			name:          "attention wins over failed checks",
			environ:       []string{"ULD_BAYS=A1,Z9", "ULD_NET_IF=eth0"},
			smartctlFails: true,
			want:          "✗ Needs attention: disk2 FAULT\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := statusDeps(t, "")
			if tt.smartctlFails {
				deps.runner = failingSmartctl(deps.runner)
			}

			_, stdout, _ := runStatusCmd(t, deps, tt.environ)
			if !strings.Contains(stdout, "\n"+tt.want) {
				t.Errorf("status stdout =\n%s\nwant the summary %q", stdout, tt.want)
			}
		})
	}
}

func TestStatusDriveDetails(t *testing.T) {
	tests := []struct {
		name     string
		smartctl string
		zpool    string
		// wantDisk1 are disk1's row columns, in order.
		wantDisk1 []string
	}{
		{
			name:      "asleep",
			smartctl:  `{"smartctl":{"messages":[{"string":"Device is in STANDBY mode, exit(2)"}]}}`,
			wantDisk1: []string{"OK", "green solid", "A1 · sda · ONLINE · asleep"},
		},
		{
			name:     "a ZFS device that matches no disk",
			smartctl: `{"temperature":{"current":34}}`,
			zpool: `  pool: tank
 state: DEGRADED
config:
	NAME                    STATE     READ WRITE CKSUM
	tank                    DEGRADED     0     0     0
	  mirror-0              DEGRADED     0     0     0
	    /dev/sdb1           ONLINE       0     0     0
	    123456789012345678  UNAVAIL      0     0     0
errors: No known data errors
`,
			wantDisk1: []string{"FAULT", "red blink", "A1 · sda · not in a pool, and ZFS has a device it can't find · 34°C"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0\n")
			run := deps.runner
			deps.runner = func(ctx context.Context, name string, args ...string) ([]byte, error) {
				switch {
				case name == "smartctl":
					return []byte(tt.smartctl), nil
				case name == "zpool" && tt.zpool != "":
					return []byte(tt.zpool), nil
				}
				return run(ctx, name, args...)
			}

			_, stdout, _ := runStatusCmd(t, deps, nil)
			if got := columns(stdout, "disk1"); !slices.Equal(got, tt.wantDisk1) {
				t.Errorf("disk1 row columns = %q, want %q; stdout=\n%s", got, tt.wantDisk1, stdout)
			}
		})
	}
}

func TestStatusNightOff(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=A1,Z9\nULD_NET_IF=eth0\nULD_NIGHT_START=13:00\nULD_NIGHT_END=15:00\nULD_NIGHT_BRIGHTNESS=0\n")

	_, stdout, _ := runStatusCmd(t, deps, nil)
	if want := "☾ Night mode: on, dimmed LEDs are off\n"; !strings.Contains(stdout, want) {
		t.Errorf("status stdout =\n%s\nwant it to contain %q", stdout, want)
	}
	for led, want := range map[string][]string{
		"disk1": {"OK", "off (night)", "A1 · sda · ONLINE · 34°C"},
		// FAULT is at the default override level, error, so it stays bright.
		"disk2": {"FAULT", "red blink", "Z9 · not found"},
	} {
		if got := columns(stdout, led); !slices.Equal(got, want) {
			t.Errorf("%s row columns = %q, want %q; stdout=\n%s", led, got, want, stdout)
		}
	}
}
