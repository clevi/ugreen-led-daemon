package rules

import "testing"

var (
	red   = Color{255, 0, 0}
	green = Color{0, 255, 0}
	cyan  = Color{0, 255, 255}
)

// defaults is Params with the README's defaults.
func defaults() Params {
	return Params{
		DiskActivity:    Activity{KeepColor: true, Effect: ActivityBlink},
		NetActivity:     Activity{KeepColor: true, Effect: ActivityBlink},
		Brightness:      128,
		NightBrightness: 16,
		NightOverride:   LevelError,
	}
}

func TestLookDefaults(t *testing.T) {
	p := defaults()
	for _, s := range States() {
		style := s.DefaultStyle()
		want := Look{Color: style.Color, Effect: style.Effect, Brightness: 128}
		if style.Color.IsOff() {
			want = Look{}
		}
		if got := p.Look(s, Moment{}); got != want {
			t.Errorf("Look(%v, idle) = %v, want %v", s, got, want)
		}
	}
}

func TestLookStyles(t *testing.T) {
	p := defaults()
	p.Styles = map[State]Style{DiskOK: {Color: cyan, Effect: Breath}}
	if got, want := p.Look(DiskOK, Moment{}), (Look{cyan, Breath, 128}); got != want {
		t.Errorf("Look(DiskOK) with a style = %v, want %v", got, want)
	}
	if got, want := p.Look(DiskWarm, Moment{}), (Look{Color{255, 255, 0}, Solid, 128}); got != want {
		t.Errorf("Look(DiskWarm) missing from Styles = %v, want the default %v", got, want)
	}
}

func TestLookActivity(t *testing.T) {
	busy := Moment{BusyTicks: 1}
	tests := []struct {
		name  string
		act   Activity
		state State
		m     Moment
		want  Look
	}{
		{"blink keeps the state's color", Activity{KeepColor: true, Effect: ActivityBlink}, DiskOK, busy, Look{green, Blink, 128}},
		{"blink with its own color", Activity{Color: cyan, Effect: ActivityBlink}, DiskWarm, busy, Look{cyan, Blink, 128}},
		{"blink on HOT", Activity{KeepColor: true, Effect: ActivityBlink}, DiskHot, Moment{BusyTicks: 7}, Look{red, Blink, 128}},
		{"idle shows the state", Activity{Color: cyan, Effect: ActivityBlink}, DiskOK, Moment{}, Look{green, Solid, 128}},
		{"off doesn't show I/O", Activity{Color: cyan, Effect: ActivityOff}, DiskOK, busy, Look{green, Solid, 128}},
		{"flicker: first busy tick is dark", Activity{KeepColor: true, Effect: ActivityFlicker}, DiskOK, busy, Look{}},
		{"flicker: second busy tick is lit", Activity{Color: cyan, Effect: ActivityFlicker}, DiskOK, Moment{BusyTicks: 2}, Look{cyan, Solid, 128}},
		{"flicker: third busy tick is dark", Activity{Color: cyan, Effect: ActivityFlicker}, DiskOK, Moment{BusyTicks: 3}, Look{}},
		{"flicker: lit tick keeps state color", Activity{KeepColor: true, Effect: ActivityFlicker}, DiskUnused, Moment{BusyTicks: 4}, Look{Color{0, 0, 255}, Solid, 128}},

		// Activity never shows on a fault, an empty bay, a down link or
		// the power LED.
		{"not on FAULT", Activity{Color: cyan, Effect: ActivityBlink}, DiskFault, busy, Look{red, Blink, 128}},
		{"not on EMPTY", Activity{Color: cyan, Effect: ActivityBlink}, DiskEmpty, busy, Look{}},
		{"not on DOWN", Activity{Color: cyan, Effect: ActivityFlicker}, NetDown, busy, Look{red, Blink, 128}},
		{"not on power", Activity{Color: cyan, Effect: ActivityBlink}, PowerOK, busy, Look{Color{255, 255, 255}, Solid, 128}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := defaults()
			p.DiskActivity, p.NetActivity = tc.act, tc.act
			if got := p.Look(tc.state, tc.m); got != tc.want {
				t.Errorf("Look(%v, %+v) with %+v = %v, want %v", tc.state, tc.m, tc.act, got, tc.want)
			}
		})
	}
}

func TestLookActivityPerGroup(t *testing.T) {
	p := defaults()
	p.DiskActivity = Activity{Color: cyan, Effect: ActivityBlink}
	p.NetActivity = Activity{KeepColor: true, Effect: ActivityOff}
	busy := Moment{BusyTicks: 1}
	if got, want := p.Look(DiskOK, busy), (Look{cyan, Blink, 128}); got != want {
		t.Errorf("Look(DiskOK, busy) = %v, want %v", got, want)
	}
	if got, want := p.Look(NetUp, busy), (Look{Color{255, 255, 255}, Solid, 128}); got != want {
		t.Errorf("Look(NetUp, busy) = %v, want %v", got, want)
	}
}

func TestLookNight(t *testing.T) {
	night := Moment{Night: true}
	tests := []struct {
		name     string
		override Level
		nightB   uint8
		state    State
		m        Moment
		want     Look
	}{
		{"day is full brightness", LevelError, 16, DiskOK, Moment{}, Look{green, Solid, 128}},
		{"ok is dimmed", LevelError, 16, DiskOK, night, Look{green, Solid, 16}},
		{"warning is dimmed below error", LevelError, 16, DiskHot, night, Look{red, Solid, 16}},
		{"error keeps brightness", LevelError, 16, DiskFault, night, Look{red, Blink, 128}},
		{"net DOWN keeps brightness", LevelError, 16, NetDown, night, Look{red, Blink, 128}},
		{"power FAULT keeps brightness", LevelError, 16, PowerFault, night, Look{red, Blink, 128}},
		{"warning override keeps warning", LevelWarning, 16, DiskHot, night, Look{red, Solid, 128}},
		{"warning override dims notice", LevelWarning, 16, PowerScrub, night, Look{Color{255, 255, 255}, Breath, 16}},
		{"ok override keeps ok", LevelOK, 16, DiskOK, night, Look{green, Solid, 128}},
		{"none dims errors too", LevelNone, 16, DiskFault, night, Look{red, Blink, 16}},
		{"night brightness 0 turns LEDs off", LevelError, 0, DiskOK, night, Look{}},
		{"night brightness 0 still shows errors", LevelError, 0, DiskFault, night, Look{red, Blink, 128}},
		{"activity is dimmed with its state", LevelError, 16, DiskOK, Moment{Night: true, BusyTicks: 1}, Look{green, Blink, 16}},
		{"activity at brightness 0 stays off", LevelError, 0, DiskOK, Moment{Night: true, BusyTicks: 2}, Look{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := defaults()
			p.NightOverride, p.NightBrightness = tc.override, tc.nightB
			if got := p.Look(tc.state, tc.m); got != tc.want {
				t.Errorf("Look(%v, %+v) with override %v, night brightness %d = %v, want %v", tc.state, tc.m, tc.override, tc.nightB, got, tc.want)
			}
		})
	}
}

func TestLookOffIsCanonical(t *testing.T) {
	p := defaults()
	p.Brightness = 0
	if got := p.Look(DiskFault, Moment{}); got != (Look{}) {
		t.Errorf("Look at brightness 0 = %v, want off", got)
	}
	p = defaults()
	p.Styles = map[State]Style{DiskOK: {Color: Off, Effect: Blink}}
	if got := p.Look(DiskOK, Moment{}); got != (Look{}) {
		t.Errorf("Look with color off and effect blink = %v, want off", got)
	}
}

func TestLookString(t *testing.T) {
	if got, want := (Look{}).String(), "off"; got != want {
		t.Errorf("Look{}.String() = %q, want %q", got, want)
	}
	if got, want := (Look{green, Blink, 128}).String(), "#00ff00 blink 128"; got != want {
		t.Errorf("Look.String() = %q, want %q", got, want)
	}
}
