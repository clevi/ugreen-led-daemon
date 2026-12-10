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
	for _, want := range []ActivityEffect{ActivityBlink, ActivityFlicker, ActivityOff} {
		got, err := ParseActivityEffect(want.String())
		if err != nil || got != want {
			t.Errorf("ParseActivityEffect(%q) = %v, %v, want %v, nil", want.String(), got, err, want)
		}
	}
	for _, in := range []string{"", "solid", "breath", "Blink"} {
		if got, err := ParseActivityEffect(in); err == nil {
			t.Errorf("ParseActivityEffect(%q) = %v, want error", in, got)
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
