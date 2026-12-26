package rules

import "fmt"

// Look is everything written to one LED. The zero Look is off: a Look is
// always Look{} when its color is off or its brightness is 0, so two looks
// that both mean "off" compare equal and don't cause a write.
type Look struct {
	Color      Color
	Effect     Effect
	Brightness uint8
}

// String returns the look for logs, such as "#00ff00 solid 128" or "off".
func (l Look) String() string {
	if l == (Look{}) {
		return "off"
	}
	return fmt.Sprintf("%v %v %d", l.Color, l.Effect, l.Brightness)
}

// Params are the settings that decide a look.
type Params struct {
	// Styles holds each state's color and effect. A state missing from it
	// uses its default.
	Styles map[State]Style
	// DiskActivity and NetActivity say how I/O shows on each group.
	DiskActivity, NetActivity Activity
	// Brightness is every LED's brightness.
	Brightness uint8
	// NightBrightness is the brightness at night of states below
	// NightOverride, capped at Brightness.
	NightBrightness uint8
	// NightOverride is the lowest level that keeps Brightness at night.
	// LevelNone dims every state.
	NightOverride Level
}

// Moment is what changes between activity ticks for one LED.
type Moment struct {
	// BusyTicks is how many activity ticks in a row, up to and including
	// this one, saw I/O on this LED. 0 means no I/O this tick.
	BusyTicks int
	// Night is whether night mode is on.
	Night bool
}

// Look returns what an LED in state s should look like at moment m.
func (p Params) Look(s State, m Moment) Look {
	style, ok := p.Styles[s]
	if !ok {
		style = s.DefaultStyle()
	}
	if m.BusyTicks > 0 && s.ShowsActivity() {
		activity := p.activity(s.Group())
		if s == NetDegraded {
			// Another activity color would paint over the warning.
			activity.KeepColor = true
		}
		style = activity.apply(style, m.BusyTicks)
	}

	brightness := p.Brightness
	if m.Night && !p.keepsBrightnessAtNight(s) {
		brightness = min(p.Brightness, p.NightBrightness)
	}
	if style.Color.IsOff() || brightness == 0 {
		return Look{}
	}
	return Look{Color: style.Color, Effect: style.Effect, Brightness: brightness}
}

func (p Params) activity(g Group) Activity {
	if g == GroupNet {
		return p.NetActivity
	}
	return p.DiskActivity
}

// keepsBrightnessAtNight reports whether s is at or above the night
// override level.
func (p Params) keepsBrightnessAtNight(s State) bool {
	return p.NightOverride != LevelNone && s.Level() != LevelNone && s.Level() >= p.NightOverride
}

// apply puts activity on top of a state's style, on the busyTicks-th busy
// tick in a row.
func (a Activity) apply(state Style, busyTicks int) Style {
	color := a.Color
	if a.KeepColor {
		color = state.Color
	}
	switch a.Effect {
	case ActivityBlink:
		return Style{Color: color, Effect: Blink}
	case ActivityFlicker:
		// Dark on the 1st, 3rd, ... busy tick and lit on the others, so
		// even a single tick of I/O shows as a short dark flash.
		if busyTicks%2 == 1 {
			return Style{Color: Off, Effect: Solid}
		}
		return Style{Color: color, Effect: Solid}
	}
	return state
}
