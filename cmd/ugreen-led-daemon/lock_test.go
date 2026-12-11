//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clevi/ugreen-led-daemon/internal/leds"
)

func TestAcquireLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ugreen-led-daemon.lock")

	release, err := acquireLock(path)
	if err != nil {
		t.Fatalf("first acquireLock failed: %v", err)
	}

	if _, err := acquireLock(path); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Errorf("second acquireLock error = %v, want already running", err)
	}

	if err := release(); err != nil {
		t.Fatalf("release failed: %v", err)
	}

	release2, err := acquireLock(path)
	if err != nil {
		t.Fatalf("acquireLock after release failed: %v", err)
	}
	if err := release2(); err != nil {
		t.Fatalf("second release failed: %v", err)
	}
}

func TestProbeLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ugreen-led-daemon.lock")

	if held, _, err := probeLock(path); held || err != nil {
		t.Errorf("probeLock(missing file) = %v, %v, want false, nil", held, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("probeLock created %s (err=%v), want no file", path, err)
	}

	release, err := acquireLock(path)
	if err != nil {
		t.Fatal(err)
	}
	held, pid, err := probeLock(path)
	if !held || pid != os.Getpid() || err != nil {
		t.Errorf("probeLock(held) = %v, %d, %v, want true, %d, nil", held, pid, err, os.Getpid())
	}
	// Probing must not take the lock away from the daemon.
	if _, err := acquireLock(path); err == nil {
		t.Error("acquireLock after probeLock succeeded, want the daemon to still hold the lock")
	}

	if err := release(); err != nil {
		t.Fatal(err)
	}
	if held, _, err := probeLock(path); held || err != nil {
		t.Errorf("probeLock(released) = %v, %v, want false, nil", held, err)
	}
	// Probing must not leave a lock behind that blocks a new daemon.
	release, err = acquireLock(path)
	if err != nil {
		t.Fatalf("acquireLock after probeLock failed: %v", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}

func TestRunLockContention(t *testing.T) {
	validEnv := []string{"ULD_BAYS=A1,B2", "ULD_NET_IF=eth0"}
	var fake leds.Fake
	deps := fakeHostDeps(t, &fake)

	// Holding the lock blocks a normal run, but --dry-run still works.
	release, err := acquireLock(deps.lockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = release() }()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--once"}, validEnv, &stdout, &stderr, deps)
	if code != 1 || !strings.Contains(stderr.String(), "already running") {
		t.Errorf("run(--once) while locked: code=%d stderr=%q", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), []string{"--once", "--dry-run"}, validEnv, &stdout, &stderr, deps)
	if code != 0 {
		t.Errorf("run(--once --dry-run) while locked: code=%d stderr=%q", code, stderr.String())
	}
}
