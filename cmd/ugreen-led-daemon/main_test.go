package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/clevi/ugreen-led-daemon/internal/config"
	"github.com/clevi/ugreen-led-daemon/internal/leds"
)

// setVersion sets the linker version for one test.
func setVersion(t *testing.T, v string) {
	t.Helper()
	orig := version
	version = v
	t.Cleanup(func() { version = orig })
}

func fakeHostDeps(t *testing.T, writer leds.Writer) runtimeDeps {
	t.Helper()
	lsblkJSON := `{"blockdevices":[
		{"name":"sda","pkname":null,"type":"disk","serial":"A1"},
		{"name":"sda1","pkname":"sda","type":"part","serial":null},
		{"name":"sdb","pkname":null,"type":"disk","serial":"B2"},
		{"name":"sdb1","pkname":"sdb","type":"part","serial":null}
	]}`
	zpoolOut := `  pool: tank
 state: ONLINE
  scan: none requested
config:
	NAME        STATE     READ WRITE CKSUM
	tank        ONLINE       0     0     0
	  mirror-0  ONLINE       0     0     0
	    /dev/sda1  ONLINE    0     0     0
	    /dev/sdb1  ONLINE    0     0     0
`
	smartOut := `{"temperature":{"current":34}}`

	return runtimeDeps{
		procFS: fstest.MapFS{
			"diskstats": &fstest.MapFile{Data: []byte(
				"   8       0 sda 10 0 0 0 20 0 0 0 0 0 0\n" +
					"   8      16 sdb 5 0 0 0 5 0 0 0 0 0 0\n",
			)},
		},
		netFS: fstest.MapFS{
			"eth0/operstate":             &fstest.MapFile{Data: []byte("up\n")},
			"eth0/statistics/rx_packets": &fstest.MapFile{Data: []byte("100\n")},
			"eth0/statistics/tx_packets": &fstest.MapFile{Data: []byte("50\n")},
		},
		runner: func(_ context.Context, name string, _ ...string) ([]byte, error) {
			switch name {
			case "lsblk":
				return []byte(lsblkJSON), nil
			case "zpool":
				return []byte(zpoolOut), nil
			case "smartctl":
				return []byte(smartOut), nil
			default:
				return nil, errors.New("unexpected command: " + name)
			}
		},
		lockPath: filepath.Join(t.TempDir(), "ugreen-led-daemon.lock"),
		now:      func() time.Time { return time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC) },
		newCLI: func(context.Context, config.Settings) (leds.Writer, error) {
			return writer, nil
		},
	}
}

func TestRun(t *testing.T) {
	setVersion(t, "v1.2.3")
	validEnv := []string{"ULD_BAYS=A1,B2", "ULD_NET_IF=eth0", "HOME=/root"}
	configFile := filepath.Join(t.TempDir(), "uld.env")
	if err := os.WriteFile(configFile, []byte("ULD_BAYS=A1\nULD_NET_IF=eth0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name           string
		args           []string
		environ        []string
		wantCode       int
		wantStdout     string
		wantStderrPart string
	}{
		{
			name:       "double-dash version",
			args:       []string{"--version"},
			wantCode:   0,
			wantStdout: "ugreen-led-daemon v1.2.3\n",
		},
		{
			name:       "single-dash version",
			args:       []string{"-version"},
			wantCode:   0,
			wantStdout: "ugreen-led-daemon v1.2.3\n",
		},
		{
			name:           "help flag",
			args:           []string{"--help"},
			wantCode:       0,
			wantStderrPart: "-dry-run",
		},
		{
			name:           "help mentions the status command",
			args:           []string{"--help"},
			wantCode:       0,
			wantStderrPart: "ugreen-led-daemon status [--config FILE]",
		},
		{
			name:           "help flag config placeholder",
			args:           []string{"--help"},
			wantCode:       0,
			wantStderrPart: "-config file",
		},
		{
			name:           "unknown flag",
			args:           []string{"--unknown"},
			wantCode:       2,
			wantStderrPart: "flag provided but not defined",
		},
		{
			name:           "unexpected positional argument",
			args:           []string{"extra"},
			wantCode:       2,
			wantStderrPart: "unexpected arguments",
		},
		{
			name:           "version with unexpected positional argument",
			args:           []string{"--version", "extra"},
			wantCode:       2,
			wantStderrPart: "unexpected arguments",
		},
		{
			name:           "once dry-run from env",
			args:           []string{"--once", "--dry-run"},
			environ:        validEnv,
			wantCode:       0,
			wantStdout:     "power: #ffffff solid 128\nnetdev: #ffffff solid 128\ndisk1: #00ff00 solid 128\ndisk2: #00ff00 solid 128\n",
			wantStderrPart: "starting",
		},
		{
			name:           "once dry-run from config file",
			args:           []string{"--config", configFile, "--once", "--dry-run"},
			wantCode:       0,
			wantStdout:     "power: #ffffff solid 128\nnetdev: #ffffff solid 128\ndisk1: #00ff00 solid 128\n",
			wantStderrPart: "starting",
		},
		{
			name:           "missing config file",
			args:           []string{"--config", filepath.Join(t.TempDir(), "missing.env")},
			wantCode:       2,
			wantStderrPart: "reading config file",
		},
		{
			name:           "missing required settings",
			args:           nil,
			wantCode:       2,
			wantStderrPart: "  ULD_BAYS is required",
		},
		{
			name:           "invalid setting",
			args:           nil,
			environ:        append(validEnv, "ULD_BRIGHTNESS=300"),
			wantCode:       2,
			wantStderrPart: "ULD_BRIGHTNESS=\"300\"",
		},
		{
			name:           "nonexistent network interfaces fail at startup",
			args:           []string{"--once", "--dry-run"},
			environ:        []string{"ULD_BAYS=A1", "ULD_NET_IF=nope0,nope1"},
			wantCode:       2,
			wantStderrPart: "ULD_NET_IF: interface \"nope1\" does not exist",
		},
		{
			name:       "version skips settings",
			args:       []string{"--version"},
			environ:    []string{"ULD_BOGUS=1"},
			wantCode:   0,
			wantStdout: "ugreen-led-daemon v1.2.3\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var fake leds.Fake
			deps := fakeHostDeps(t, &fake)
			var stdout, stderr bytes.Buffer
			gotCode := run(context.Background(), tc.args, tc.environ, &stdout, &stderr, deps)

			if gotCode != tc.wantCode {
				t.Errorf("run(%v) code = %d, want %d (stderr=%q)", tc.args, gotCode, tc.wantCode, stderr.String())
			}
			if got := stdout.String(); got != tc.wantStdout {
				t.Errorf("run(%v) stdout = %q, want %q", tc.args, got, tc.wantStdout)
			}
			if tc.wantStderrPart == "" {
				if got := stderr.String(); got != "" {
					t.Errorf("run(%v) stderr = %q, want empty", tc.args, got)
				}
			} else if got := stderr.String(); !strings.Contains(got, tc.wantStderrPart) {
				t.Errorf("run(%v) stderr = %q, want substring %q", tc.args, got, tc.wantStderrPart)
			}
		})
	}
}

func TestRunOnceHardware(t *testing.T) {
	validEnv := []string{"ULD_BAYS=A1,B2", "ULD_NET_IF=eth0"}
	var fake leds.Fake
	deps := fakeHostDeps(t, &fake)

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--once"}, validEnv, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("run(--once) = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	if fake.Writes() != 4 {
		t.Errorf("writes = %d, want 4", fake.Writes())
	}

	// Failing writer returns exit code 1 under --once.
	fake.Err = errors.New("i2c bus error")
	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), []string{"--once"}, validEnv, &stdout, &stderr, deps)
	if code != 1 {
		t.Errorf("run(--once) with failing writer = %d, want 1", code)
	}
}

func TestRunOnceCheckErrors(t *testing.T) {
	validEnv := []string{"ULD_BAYS=A1,B2", "ULD_NET_IF=eth0"}

	t.Run("zpool failure fails loud and exits non-zero", func(t *testing.T) {
		var fake leds.Fake
		deps := fakeHostDeps(t, &fake)
		origRunner := deps.runner
		deps.runner = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "zpool" {
				return nil, errors.New("zpool broken")
			}
			return origRunner(ctx, name, args...)
		}

		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--once", "--dry-run"}, validEnv, &stdout, &stderr, deps)
		if code != 1 {
			t.Errorf("run(--once --dry-run) with failing zpool = %d, want 1", code)
		}
		wantStdout := "power: #ff0000 blink 128\nnetdev: #ffffff solid 128\ndisk1: #ff0000 blink 128\ndisk2: #ff0000 blink 128\n"
		if got := stdout.String(); got != wantStdout {
			t.Errorf("stdout = %q, want %q", got, wantStdout)
		}
		if !strings.Contains(stderr.String(), "zpool") {
			t.Errorf("stderr = %q, want zpool error", stderr.String())
		}
	})

	t.Run("lsblk failure exits non-zero", func(t *testing.T) {
		var fake leds.Fake
		deps := fakeHostDeps(t, &fake)
		origRunner := deps.runner
		deps.runner = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "lsblk" {
				return nil, errors.New("lsblk broken")
			}
			return origRunner(ctx, name, args...)
		}

		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--once", "--dry-run"}, validEnv, &stdout, &stderr, deps)
		if code != 1 {
			t.Errorf("run(--once --dry-run) with failing lsblk = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "lsblk") {
			t.Errorf("stderr = %q, want lsblk error", stderr.String())
		}
	})
}

func TestEnsureSbinInPath(t *testing.T) {
	sep := string(os.PathListSeparator)
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "adds missing sbin dirs",
			in:   strings.Join([]string{"/usr/bin", "/bin"}, sep),
			want: strings.Join([]string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"}, sep),
		},
		{
			name: "does not duplicate already present dir",
			in:   strings.Join([]string{"/usr/sbin", "/usr/bin"}, sep),
			want: strings.Join([]string{"/usr/sbin", "/usr/bin", "/sbin"}, sep),
		},
		{
			name: "both already present unchanged",
			in:   strings.Join([]string{"/usr/bin", "/usr/sbin", "/sbin"}, sep),
			want: strings.Join([]string{"/usr/bin", "/usr/sbin", "/sbin"}, sep),
		},
		{
			name: "empty path",
			in:   "",
			want: strings.Join([]string{"/usr/sbin", "/sbin"}, sep),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", tc.in)
			ensureSbinInPath()
			if got := os.Getenv("PATH"); got != tc.want {
				t.Errorf("PATH = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestVersionString(t *testing.T) {
	withVersion := func(v string) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) {
			return &debug.BuildInfo{Main: debug.Module{Version: v}}, true
		}
	}
	noInfo := func() (*debug.BuildInfo, bool) { return nil, false }

	tests := []struct {
		name          string
		linked        string
		readBuildInfo func() (*debug.BuildInfo, bool)
		want          string
	}{
		{"linker version wins", "v0.1.0", withVersion("v0.0.9"), "v0.1.0"},
		{"go install version", "", withVersion("v0.2.0"), "v0.2.0"},
		{"dirty VCS pseudo-version", "", withVersion("v0.0.0-20261211061304-17da932719c0+dirty"), "v0.0.0-20261211061304-17da932719c0+dirty"},
		{"devel build", "", withVersion("(devel)"), "dev"},
		{"empty module version", "", withVersion(""), "dev"},
		{"no build info", "", noInfo, "dev"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := versionString(tc.linked, tc.readBuildInfo); got != tc.want {
				t.Errorf("versionString(%q, ...) = %q, want %q", tc.linked, got, tc.want)
			}
		})
	}
}
