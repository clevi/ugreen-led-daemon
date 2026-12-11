package rules

import "fmt"

// Effect is how an LED shows its color.
type Effect int

// Effects a state can use.
const (
	// Solid is steadily on.
	Solid Effect = iota
	// Blink is the controller's hardware blink.
	Blink
	// Breath is the controller's hardware fade in and out.
	Breath
)

var effectNames = map[Effect]string{
	Solid:  "solid",
	Blink:  "blink",
	Breath: "breath",
}

// ParseEffect parses "solid", "blink" or "breath".
func ParseEffect(s string) (Effect, error) {
	for e, name := range effectNames {
		if s == name {
			return e, nil
		}
	}
	return Solid, fmt.Errorf("effect %q: want solid, blink or breath", s)
}

// String returns the effect's name, as ParseEffect accepts it.
func (e Effect) String() string {
	if name, ok := effectNames[e]; ok {
		return name
	}
	return fmt.Sprintf("Effect(%d)", int(e))
}

// ActivityEffect is how I/O shows on top of a state.
type ActivityEffect int

// Activity effects. The zero value is ActivityOff so a zero Activity{} is
// inert.
const (
	// ActivityOff doesn't show I/O.
	ActivityOff ActivityEffect = iota
	// ActivityBlink sets the LED to hardware blink while there is I/O.
	ActivityBlink
	// ActivityFlicker alternates dark and lit on consecutive busy ticks,
	// starting dark, and shows the state when idle.
	ActivityFlicker
)

var activityEffectNames = map[ActivityEffect]string{
	ActivityOff:     "off",
	ActivityBlink:   "blink",
	ActivityFlicker: "flicker",
}

// ParseActivityEffect parses "blink", "flicker" or "off".
func ParseActivityEffect(s string) (ActivityEffect, error) {
	for e, name := range activityEffectNames {
		if s == name {
			return e, nil
		}
	}
	return ActivityOff, fmt.Errorf("activity effect %q: want blink, flicker or off", s)
}

// String returns the activity effect's name, as ParseActivityEffect accepts
// it.
func (e ActivityEffect) String() string {
	if name, ok := activityEffectNames[e]; ok {
		return name
	}
	return fmt.Sprintf("ActivityEffect(%d)", int(e))
}

// Style is a color and an effect: what a state looks like before
// brightness.
type Style struct {
	Color  Color
	Effect Effect
}

// Activity says how I/O shows on one LED group.
type Activity struct {
	// KeepColor keeps the state's color; Color is then ignored. It is what
	// the setting value "state" means.
	KeepColor bool
	Color     Color
	Effect    ActivityEffect
}
