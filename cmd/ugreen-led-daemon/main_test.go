package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

// setVersion sets the linker version for one test.
func setVersion(t *testing.T, v string) {
	t.Helper()
	orig := version
	version = v
	t.Cleanup(func() { version = orig })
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
			wantStderrPart: "-version",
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
			name:           "valid settings, but the loop isn't built yet",
			args:           nil,
			environ:        validEnv,
			wantCode:       1,
			wantStderrPart: "not implemented",
		},
		{
			name:           "settings from a config file",
			args:           []string{"--config", configFile},
			wantCode:       1,
			wantStderrPart: "not implemented",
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
			name:       "version skips settings",
			args:       []string{"--version"},
			environ:    []string{"ULD_BOGUS=1"},
			wantCode:   0,
			wantStdout: "ugreen-led-daemon v1.2.3\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			gotCode := run(tc.args, tc.environ, &stdout, &stderr)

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
