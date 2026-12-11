package main

import (
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/clevi/ugreen-led-daemon/internal/leds"
	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

const errSummaryInterval = 10 * time.Minute

type errRecord struct {
	msg        string
	suppressed int
	lastLogged time.Time
}

// logger writes startup messages, LED state changes and deduplicated errors
// to stderr. It is owned by the daemon's main goroutine.
type logger struct {
	out      io.Writer
	now      func() time.Time
	interval time.Duration
	active   map[string]*errRecord
}

func newLogger(out io.Writer, now func() time.Time) *logger {
	if now == nil {
		now = time.Now
	}
	return &logger{
		out:      out,
		now:      now,
		interval: errSummaryInterval,
		active:   make(map[string]*errRecord),
	}
}

func (l *logger) Info(format string, args ...any) {
	fmt.Fprintf(l.out, "ugreen-led-daemon: "+format+"\n", args...)
}

func (l *logger) StateChange(led leds.LED, prev rules.State, hasPrev bool, next rules.State) {
	if !hasPrev {
		l.Info("%s: %s", led, next.Name())
		return
	}
	if prev != next {
		l.Info("%s: %s -> %s", led, prev.Name(), next.Name())
	}
}

func (l *logger) logRepeated(key, msg string, count int) {
	if count == 1 {
		l.Info("%s: %s (repeated 1 time)", key, msg)
		return
	}
	l.Info("%s: %s (repeated %d times)", key, msg, count)
}

// Error logs err under key the first time it occurs, then summarizes
// identical repeats at most once per summary interval.
func (l *logger) Error(key string, err error) {
	if err == nil {
		return
	}
	msg := err.Error()
	now := l.now()
	rec, ok := l.active[key]
	if !ok {
		l.Info("%s: %s", key, msg)
		l.active[key] = &errRecord{msg: msg, lastLogged: now}
		return
	}
	if rec.msg != msg {
		if rec.suppressed > 0 {
			l.logRepeated(key, rec.msg, rec.suppressed)
		}
		l.Info("%s: %s", key, msg)
		rec.msg = msg
		rec.suppressed = 0
		rec.lastLogged = now
		return
	}
	rec.suppressed++
	if now.Sub(rec.lastLogged) >= l.interval {
		l.logRepeated(key, rec.msg, rec.suppressed)
		rec.suppressed = 0
		rec.lastLogged = now
	}
}

// Clear marks key as healthy again, flushing any suppressed repeat count.
func (l *logger) Clear(key string) {
	rec, ok := l.active[key]
	if !ok {
		return
	}
	if rec.suppressed > 0 {
		l.logRepeated(key, rec.msg, rec.suppressed)
	}
	delete(l.active, key)
}

// Flush writes any pending repeat summaries in deterministic key order.
func (l *logger) Flush() {
	keys := make([]string, 0, len(l.active))
	for k, rec := range l.active {
		if rec.suppressed > 0 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		rec := l.active[k]
		l.logRepeated(k, rec.msg, rec.suppressed)
		rec.suppressed = 0
	}
}
