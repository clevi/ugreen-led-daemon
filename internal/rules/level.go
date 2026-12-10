package rules

import "fmt"

// Level ranks states across all LEDs, like log levels. Higher is more
// serious.
type Level int

// Levels, lowest first.
const (
	// LevelNone is no level. EMPTY has it. As a night override level it
	// means no state keeps full brightness.
	LevelNone Level = iota
	LevelOK
	LevelNotice
	LevelWarning
	LevelError
)

var levelNames = map[Level]string{
	LevelNone:    "none",
	LevelOK:      "ok",
	LevelNotice:  "notice",
	LevelWarning: "warning",
	LevelError:   "error",
}

// ParseLevel parses "error", "warning", "notice", "ok" or "none".
func ParseLevel(s string) (Level, error) {
	for l, name := range levelNames {
		if s == name {
			return l, nil
		}
	}
	return LevelNone, fmt.Errorf("level %q: want error, warning, notice, ok or none", s)
}

// String returns the level's name, as ParseLevel accepts it.
func (l Level) String() string {
	if name, ok := levelNames[l]; ok {
		return name
	}
	return fmt.Sprintf("Level(%d)", int(l))
}
