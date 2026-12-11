package main

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/clevi/ugreen-led-daemon/internal/leds"
	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

func TestLoggerErrorSummary(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	l := newLogger(&buf, func() time.Time { return now })

	errBoom := errors.New("smartctl failed")
	// First error is logged immediately.
	l.Error("smartctl:sda", errBoom)
	// Repeats within 10 minutes are suppressed.
	now = now.Add(3 * time.Minute)
	l.Error("smartctl:sda", errBoom)
	now = now.Add(3 * time.Minute)
	l.Error("smartctl:sda", errBoom)

	want := "ugreen-led-daemon: smartctl:sda: smartctl failed\n"
	if got := buf.String(); got != want {
		t.Fatalf("after 6m got:\n%s\nwant:\n%s", got, want)
	}

	// At 10 minutes, the summary is logged with the repeat count (3).
	now = now.Add(4 * time.Minute)
	l.Error("smartctl:sda", errBoom)
	want += "ugreen-led-daemon: smartctl:sda: smartctl failed (repeated 3 times)\n"
	if got := buf.String(); got != want {
		t.Fatalf("after 10m got:\n%s\nwant:\n%s", got, want)
	}

	// Another repeat followed by recovery flushes the pending count.
	now = now.Add(1 * time.Minute)
	l.Error("smartctl:sda", errBoom)
	l.Clear("smartctl:sda")
	want += "ugreen-led-daemon: smartctl:sda: smartctl failed (repeated 1 times)\n"
	if got := buf.String(); got != want {
		t.Fatalf("after clear got:\n%s\nwant:\n%s", got, want)
	}

	// After recovery, the next error logs immediately again.
	l.Error("smartctl:sda", errBoom)
	want += "ugreen-led-daemon: smartctl:sda: smartctl failed\n"
	if got := buf.String(); got != want {
		t.Fatalf("after second failure got:\n%s\nwant:\n%s", got, want)
	}
}

func TestLoggerChangedErrorAndFlush(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	l := newLogger(&buf, func() time.Time { return now })

	l.Error("zpool", errors.New("err A"))
	l.Error("zpool", errors.New("err A"))
	l.Error("zpool", errors.New("err B"))
	l.Error("zpool", errors.New("err B"))
	l.Flush()

	want := "" +
		"ugreen-led-daemon: zpool: err A\n" +
		"ugreen-led-daemon: zpool: err A (repeated 1 times)\n" +
		"ugreen-led-daemon: zpool: err B\n" +
		"ugreen-led-daemon: zpool: err B (repeated 1 times)\n"
	if got := buf.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestLoggerStateChange(t *testing.T) {
	var buf bytes.Buffer
	l := newLogger(&buf, nil)

	l.StateChange(leds.Disk(1), 0, false, rules.DiskOK)
	l.StateChange(leds.Disk(1), rules.DiskOK, true, rules.DiskOK)
	l.StateChange(leds.Disk(1), rules.DiskOK, true, rules.DiskWarm)

	want := "" +
		"ugreen-led-daemon: disk1: OK\n" +
		"ugreen-led-daemon: disk1: OK -> WARM\n"
	if got := buf.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
