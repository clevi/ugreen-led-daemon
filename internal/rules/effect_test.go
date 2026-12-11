package rules

import "testing"

func TestParseEffect(t *testing.T) {
	for _, want := range []Effect{Solid, Blink, Breath} {
		got, err := ParseEffect(want.String())
		if err != nil || got != want {
			t.Errorf("ParseEffect(%q) = %v, %v, want %v, nil", want.String(), got, err, want)
		}
	}
	for _, in := range []string{"", "flicker", "off", "Solid"} {
		if got, err := ParseEffect(in); err == nil {
			t.Errorf("ParseEffect(%q) = %v, want error", in, got)
		}
	}
}

func TestParseActivityEffect(t *testing.T) {
	var zero Activity
	if zero.Effect != ActivityOff {
		t.Errorf("zero Activity.Effect = %v, want ActivityOff", zero.Effect)
	}
	tests := []struct {
		in   string
		want ActivityEffect
	}{
		{"blink", ActivityBlink},
		{"flicker", ActivityFlicker},
		{"off", ActivityOff},
	}
	for _, tc := range tests {
		got, err := ParseActivityEffect(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseActivityEffect(%q) = %v, %v, want %v, nil", tc.in, got, err, tc.want)
			continue
		}
		if got.String() != tc.in {
			t.Errorf("%v.String() = %q, want %q", got, got.String(), tc.in)
		}
	}
	for _, in := range []string{"", "solid", "breath", "Blink", "Flicker", "OFF"} {
		if got, err := ParseActivityEffect(in); err == nil {
			t.Errorf("ParseActivityEffect(%q) = %v, want error", in, got)
		} else if got != ActivityOff {
			t.Errorf("ParseActivityEffect(%q) = %v on error, want ActivityOff", in, got)
		}
	}
}

func TestParseLevel(t *testing.T) {
	for _, want := range []Level{LevelNone, LevelOK, LevelNotice, LevelWarning, LevelError} {
		got, err := ParseLevel(want.String())
		if err != nil || got != want {
			t.Errorf("ParseLevel(%q) = %v, %v, want %v, nil", want.String(), got, err, want)
		}
	}
	for _, in := range []string{"", "info", "ERROR"} {
		if got, err := ParseLevel(in); err == nil {
			t.Errorf("ParseLevel(%q) = %v, want error", in, got)
		}
	}
}

func TestLevelOrder(t *testing.T) {
	// The README: error > warning > notice > ok.
	if !(LevelError > LevelWarning && LevelWarning > LevelNotice && LevelNotice > LevelOK && LevelOK > LevelNone) {
		t.Error("levels are not ordered error > warning > notice > ok > none")
	}
}

func TestTempUnit(t *testing.T) {
	for _, want := range []TempUnit{Celsius, Fahrenheit} {
		got, err := ParseTempUnit(want.String())
		if err != nil || got != want {
			t.Errorf("ParseTempUnit(%q) = %v, %v, want %v, nil", want.String(), got, err, want)
		}
	}
	for _, in := range []string{"", "c", "K", "celsius"} {
		if got, err := ParseTempUnit(in); err == nil {
			t.Errorf("ParseTempUnit(%q) = %v, want error", in, got)
		}
	}
	tests := []struct {
		unit TempUnit
		c    float64
		want float64
	}{
		{Celsius, 45, 45},
		{Fahrenheit, 45, 113},
		{Fahrenheit, 50, 122},
		{Fahrenheit, 0, 32},
		{Fahrenheit, -40, -40},
	}
	for _, tc := range tests {
		if got := tc.unit.FromCelsius(tc.c); got != tc.want {
			t.Errorf("%v.FromCelsius(%v) = %v, want %v", tc.unit, tc.c, got, tc.want)
		}
	}
}
