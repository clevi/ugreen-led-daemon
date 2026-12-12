//go:build unix

// Status tests that need Unix: real lock files and symlinks.

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStatusSeesARealDaemon(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0\n")
	deps.probeLock = probeLock
	release, err := acquireLock(deps.lockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = release() }()

	_, stdout, _ := runStatusCmd(t, deps, nil)
	if want := fmt.Sprintf("● Daemon: running (pid %d)\n", os.Getpid()); !strings.Contains(stdout, want) {
		t.Errorf("status stdout = %q, want it to contain %q", stdout, want)
	}
}

func TestStatusFollowsBinarySymlink(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0\n")
	target, err := deps.executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "ugreen-led-daemon")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	deps.executable = func() (string, error) { return link, nil }

	code, stdout, stderr := runStatusCmd(t, deps, nil)
	if code != 0 {
		t.Fatalf("status exit code = %d, want 0; stderr=%q", code, stderr)
	}
	if want := "Settings: " + filepath.Join(filepath.Dir(target), envFileName); !strings.Contains(stdout, want) {
		t.Errorf("status stdout = %q, want it to contain %q", stdout, want)
	}
}

func TestStatusDoesNotWriteLEDs(t *testing.T) {
	deps := statusDeps(t, "ULD_BAYS=A1\nULD_NET_IF=eth0\n")
	deps.newCLI = nil // Writing an LED would panic.
	deps.probeLock = probeLock
	deps.now = func() time.Time { return time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC) }

	if code, _, stderr := runStatusCmd(t, deps, nil); code != 0 {
		t.Fatalf("status exit code = %d, want 0; stderr=%q", code, stderr)
	}
	if _, err := os.Stat(deps.lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("status created the lock file %s (err=%v), want it untouched", deps.lockPath, err)
	}
}
