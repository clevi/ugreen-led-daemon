//go:build unix

package main

import (
	"bytes"
	"context"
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
