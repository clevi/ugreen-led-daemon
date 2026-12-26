package rules

import "fmt"

// Group is a kind of LED. Each group has its own states.
type Group int

// LED groups.
const (
	// GroupDisk is the bay LEDs, disk1 to disk8.
	GroupDisk Group = iota
	// GroupNet is the netdev LED.
	GroupNet
	// GroupPower is the power LED.
	GroupPower
)

// String returns the group's name as it appears in setting names: DISK,
// NET or POWER.
func (g Group) String() string {
	switch g {
	case GroupDisk:
		return "DISK"
	case GroupNet:
		return "NET"
	case GroupPower:
		return "POWER"
	}
	return fmt.Sprintf("Group(%d)", int(g))
}

// State is what one LED shows. Within a group, states are declared in
// priority order: the first whose condition holds wins.
type State int

// States, by group, highest priority first. The README's state tables list
// the same states in the same order.
const (
	DiskEmpty State = iota
	DiskFault
	DiskHot
	DiskWarm
	DiskUnused
	DiskOK

	NetDown
	NetDegraded
	NetUp

	PowerFault
	PowerResilver
	PowerScrub
	PowerOK

	numStates
)

type stateInfo struct {
	group    Group
	name     string
	level    Level
	style    Style
	activity bool
}

var white = Color{255, 255, 255}

// stateInfos is the README's state tables: level, default color and effect,
// and whether activity shows on top.
var stateInfos = [numStates]stateInfo{
	DiskEmpty:  {GroupDisk, "EMPTY", LevelNone, Style{Off, Solid}, false},
	DiskFault:  {GroupDisk, "FAULT", LevelError, Style{Color{255, 0, 0}, Blink}, false},
	DiskHot:    {GroupDisk, "HOT", LevelWarning, Style{Color{255, 128, 0}, Solid}, true},
	DiskWarm:   {GroupDisk, "WARM", LevelNotice, Style{Color{255, 255, 0}, Solid}, true},
	DiskUnused: {GroupDisk, "UNUSED", LevelNotice, Style{Color{0, 0, 255}, Solid}, true},
	DiskOK:     {GroupDisk, "OK", LevelOK, Style{Color{0, 255, 0}, Solid}, true},

	NetDown:     {GroupNet, "DOWN", LevelError, Style{Color{255, 0, 0}, Blink}, false},
	NetDegraded: {GroupNet, "DEGRADED", LevelWarning, Style{Color{255, 128, 0}, Solid}, true},
	NetUp:       {GroupNet, "UP", LevelOK, Style{white, Solid}, true},

	PowerFault:    {GroupPower, "FAULT", LevelError, Style{Color{255, 0, 0}, Blink}, false},
	PowerResilver: {GroupPower, "RESILVER", LevelWarning, Style{Color{255, 255, 0}, Breath}, false},
	PowerScrub:    {GroupPower, "SCRUB", LevelNotice, Style{white, Breath}, false},
	PowerOK:       {GroupPower, "OK", LevelOK, Style{white, Solid}, false},
}

// States returns every state, grouped by LED group, each group highest
// priority first.
func States() []State {
	all := make([]State, numStates)
	for i := range all {
		all[i] = State(i)
	}
	return all
}

func (s State) info() stateInfo {
	if s < 0 || s >= numStates {
		panic(fmt.Sprintf("rules: invalid State(%d)", int(s)))
	}
	return stateInfos[s]
}

// Group returns the LED group s belongs to.
func (s State) Group() Group { return s.info().group }

// Name returns the state's name within its group, such as "FAULT".
func (s State) Name() string { return s.info().name }

// Level returns the state's level.
func (s State) Level() Level { return s.info().level }

// DefaultStyle returns the state's color and effect when no setting
// changes them.
func (s State) DefaultStyle() Style { return s.info().style }

// ShowsActivity reports whether I/O shows on top of this state. It never
// does on a fault, an empty bay, a down link or the power LED.
func (s State) ShowsActivity() bool { return s.info().activity }

// String returns "<GROUP>_<NAME>", such as "DISK_FAULT", the middle of the
// state's setting names.
func (s State) String() string {
	if s < 0 || s >= numStates {
		return fmt.Sprintf("State(%d)", int(s))
	}
	return s.Group().String() + "_" + s.Name()
}
