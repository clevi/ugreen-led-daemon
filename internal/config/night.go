package config

import (
	"errors"
	"time"
)

// NightWindow is the time of day when night mode dims the LEDs. Start is
// inside the window and End isn't. The window can cross midnight.
type NightWindow struct {
	// Enabled is whether night mode is on at all.
	Enabled bool
	// Start and End are times of day, as time since midnight.
	Start, End time.Duration

	hasStart, hasEnd bool
}

// Contains reports whether t, in its own location, is inside the window.
func (w NightWindow) Contains(t time.Time) bool {
	if !w.Enabled {
		return false
	}
	h, m, s := t.Clock()
	now := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(s)*time.Second
	if w.Start < w.End {
		return w.Start <= now && now < w.End
	}
	return now >= w.Start || now < w.End
}

// parseClock parses a 24-hour "HH:MM" into time since midnight.
func parseClock(v string) (time.Duration, error) {
	errClock := errors.New("want a 24-hour time, HH:MM")
	if len(v) != 5 || v[2] != ':' {
		return 0, errClock
	}
	h, ok1 := twoDigits(v[0:2])
	m, ok2 := twoDigits(v[3:5])
	if !ok1 || !ok2 || h > 23 || m > 59 {
		return 0, errClock
	}
	return time.Duration(h)*time.Hour + time.Duration(m)*time.Minute, nil
}

func twoDigits(s string) (int, bool) {
	if s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' {
		return 0, false
	}
	return int(s[0]-'0')*10 + int(s[1]-'0'), true
}
