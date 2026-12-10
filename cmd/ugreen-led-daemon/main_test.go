package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name           string
		args           []string
		wantCode       int
		wantStdout     string
		wantStderrPart string
	}{
		{
			name:       "double-dash version",
			args:       []string{"--version"},
			wantCode:   0,
			wantStdout: "ugreen-led-daemon dev\n",
		},
		{
			name:       "single-dash version",
			args:       []string{"-version"},
			wantCode:   0,
			wantStdout: "ugreen-led-daemon dev\n",
		},
		{
			name:           "help flag",
			args:           []string{"--help"},
			wantCode:       0,
			wantStderrPart: "-version",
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
			name:           "no flags returns not implemented",
			args:           nil,
			wantCode:       1,
			wantStderrPart: "not implemented",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			gotCode := run(tc.args, &stdout, &stderr)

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

func TestRunVersionOverride(t *testing.T) {
	orig := version
	version = "v0.1.0"
	t.Cleanup(func() { version = orig })

	var stdout, stderr bytes.Buffer
	gotCode := run([]string{"--version"}, &stdout, &stderr)

	if gotCode != 0 {
		t.Fatalf("run(--version) code = %d, want 0 (stderr=%q)", gotCode, stderr.String())
	}
	want := "ugreen-led-daemon v0.1.0\n"
	if got := stdout.String(); got != want {
		t.Errorf("run(--version) stdout = %q, want %q", got, want)
	}
	if got := stderr.String(); got != "" {
		t.Errorf("run(--version) stderr = %q, want empty", got)
	}
}
