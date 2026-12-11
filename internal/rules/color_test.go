package rules

import "testing"

func TestParseColor(t *testing.T) {
	tests := []struct {
		in   string
		want Color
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
		{"#ff8800", Color{255, 136, 0}},
		{"ff8800", Color{255, 136, 0}},
		{"#FF8800", Color{255, 136, 0}},
		{"#000000", Off},
		{"#010203", Color{1, 2, 3}},
	}
	for _, tc := range tests {
		got, err := ParseColor(tc.in)
		if err != nil {
			t.Errorf("ParseColor(%q) returned error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseColor(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestParseColorErrors(t *testing.T) {
	for _, in := range []string{"", "#", "Red", "pink", "#fff", "#ff88000", "#gg8800", "0xff8800", "+f8800", "#-f8800", " red"} {
		if got, err := ParseColor(in); err == nil {
			t.Errorf("ParseColor(%q) = %v, want error", in, got)
		}
	}
}

func TestColorString(t *testing.T) {
	if got, want := (Color{255, 136, 0}).String(), "#ff8800"; got != want {
		t.Errorf("Color.String() = %q, want %q", got, want)
	}
}

func TestColorIsOff(t *testing.T) {
	if !Off.IsOff() {
		t.Error("Off.IsOff() = false, want true")
	}
	if (Color{0, 0, 1}).IsOff() {
		t.Error("Color{0, 0, 1}.IsOff() = true, want false")
	}
}
