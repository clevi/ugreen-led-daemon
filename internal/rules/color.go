package rules

import (
	"fmt"
	"strconv"
	"strings"
)

// Color is an LED color. The zero Color is off.
type Color struct {
	R, G, B uint8
}

// Off is the color of an LED that is off.
var Off = Color{}

// colorNames are the named colors, in the order the README lists them.
var colorNames = []struct {
	name  string
	color Color
}{
	{"off", Off},
	{"white", Color{255, 255, 255}},
	{"red", Color{255, 0, 0}},
	{"green", Color{0, 255, 0}},
	{"blue", Color{0, 0, 255}},
	{"yellow", Color{255, 255, 0}},
	{"orange", Color{255, 128, 0}},
	{"purple", Color{128, 0, 255}},
	{"cyan", Color{0, 255, 255}},
	{"magenta", Color{255, 0, 255}},
}

// ColorNames returns the names ParseColor accepts, in README order.
func ColorNames() []string {
	names := make([]string, len(colorNames))
	for i, c := range colorNames {
		names[i] = c.name
	}
	return names
}

// ParseColor parses "#rrggbb", "rrggbb" or one of ColorNames.
func ParseColor(s string) (Color, error) {
	for _, c := range colorNames {
		if s == c.name {
			return c.color, nil
		}
	}
	hex := strings.TrimPrefix(s, "#")
	if len(hex) == 6 {
		if v, err := strconv.ParseUint(hex, 16, 32); err == nil {
			return Color{uint8(v >> 16), uint8(v >> 8), uint8(v)}, nil
		}
	}
	return Off, fmt.Errorf("color %q: want #rrggbb or one of %s", s, strings.Join(ColorNames(), ", "))
}

// IsOff reports whether c is off (#000000).
func (c Color) IsOff() bool {
	return c == Off
}

// String returns c as "#rrggbb".
func (c Color) String() string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}
