package rules

import (
	"bufio"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// readmeRow is one row of a state table in README.md.
type readmeRow struct {
	priority                    int
	state, level, color, effect string
}

// readmeStateTables parses the state tables under the README's "### Bays",
// "### Network" and "### Power" headings.
func readmeStateTables(t *testing.T) map[Group][]readmeRow {
	t.Helper()
	f, err := os.Open("../../README.md")
	if err != nil {
		t.Fatalf("opening README: %v", err)
	}
	defer f.Close()

	headings := map[string]Group{"### Bays": GroupDisk, "### Network": GroupNet, "### Power": GroupPower}
	tables := make(map[Group][]readmeRow)
	var group Group
	inTable := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") {
			inTable = false
			for prefix, g := range headings {
				if strings.HasPrefix(line, prefix) {
					group, inTable = g, true
				}
			}
			continue
		}
		if !inTable || !strings.HasPrefix(line, "| ") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.Trim(strings.TrimSpace(cells[i]), "`")
		}
		priority, err := strconv.Atoi(cells[0])
		if err != nil {
			continue // Header or separator row.
		}
		if len(cells) != 6 {
			t.Fatalf("README state row has %d cells, want 6: %q", len(cells), line)
		}
		tables[group] = append(tables[group], readmeRow{priority, cells[1], cells[3], cells[4], cells[5]})
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("reading README: %v", err)
	}
	return tables
}

// TestStatesMatchREADME keeps the state table in code and the README's
// tables in step: names, priority order, levels, default colors and
// effects.
func TestStatesMatchREADME(t *testing.T) {
	tables := readmeStateTables(t)
	byGroup := make(map[Group][]State)
	for _, s := range States() {
		byGroup[s.Group()] = append(byGroup[s.Group()], s)
	}
	for _, g := range []Group{GroupDisk, GroupNet, GroupPower} {
		rows, states := tables[g], byGroup[g]
		if len(rows) != len(states) {
			t.Errorf("group %v: README has %d states, code has %d", g, len(rows), len(states))
			continue
		}
		for i, row := range rows {
			s := states[i]
			if row.priority != i+1 {
				t.Errorf("group %v: README row %d has priority %d, want %d", g, i, row.priority, i+1)
			}
			if row.state != s.Name() {
				t.Errorf("group %v priority %d: README says %s, code says %s", g, i+1, row.state, s.Name())
				continue
			}
			if got := s.Level().String(); got != row.level {
				t.Errorf("%v level = %s, README says %s", s, got, row.level)
			}
			wantColor, err := ParseColor(row.color)
			if err != nil {
				t.Errorf("%v: README color: %v", s, err)
			} else if got := s.DefaultStyle().Color; got != wantColor {
				t.Errorf("%v default color = %v, README says %s", s, got, row.color)
			}
			if got := s.DefaultStyle().Effect.String(); got != row.effect {
				t.Errorf("%v default effect = %s, README says %s", s, got, row.effect)
			}
		}
	}
}

func TestShowsActivity(t *testing.T) {
	// The README: activity shows only on bay OK, WARM, HOT and UNUSED and
	// network DEGRADED and UP.
	want := map[State]bool{DiskOK: true, DiskWarm: true, DiskHot: true, DiskUnused: true, NetDegraded: true, NetUp: true}
	for _, s := range States() {
		if got := s.ShowsActivity(); got != want[s] {
			t.Errorf("%v.ShowsActivity() = %v, want %v", s, got, want[s])
		}
	}
}

func TestStateString(t *testing.T) {
	tests := map[State]string{
		DiskEmpty:     "DISK_EMPTY",
		DiskOK:        "DISK_OK",
		NetDown:       "NET_DOWN",
		PowerResilver: "POWER_RESILVER",
		State(-1):     "State(-1)",
		numStates:     "State(13)",
	}
	for s, want := range tests {
		if got := s.String(); got != want {
			t.Errorf("State(%d).String() = %q, want %q", int(s), got, want)
		}
	}
}

func TestStatesUniqueNames(t *testing.T) {
	seen := make(map[string]bool)
	for _, s := range States() {
		if seen[s.String()] {
			t.Errorf("state %v appears twice", s)
		}
		seen[s.String()] = true
	}
}

func TestDefaultsDistinctFromFault(t *testing.T) {
	faultByGroup := make(map[Group]State)
	for _, s := range States() {
		if s.Level() == LevelError {
			faultByGroup[s.Group()] = s
		}
	}
	for _, s := range States() {
		fault, ok := faultByGroup[s.Group()]
		if !ok || s == fault {
			continue
		}
		if s.DefaultStyle() == fault.DefaultStyle() {
			t.Errorf("%v default style %v equals fault state %v", s, s.DefaultStyle(), fault)
		}
		if s.ShowsActivity() {
			// Default activity keeps the state's color and blinks.
			active := Style{Color: s.DefaultStyle().Color, Effect: Blink}
			if active == fault.DefaultStyle() {
				t.Errorf("%v with default activity (%v) equals fault state %v", s, active, fault)
			}
		}
	}
}

// readmeColorNames parses the named color list from the README's Colors
// bullet.
func readmeColorNames(t *testing.T) []string {
	t.Helper()
	f, err := os.Open("../../README.md")
	if err != nil {
		t.Fatalf("opening README: %v", err)
	}
	defer f.Close()

	var bullet strings.Builder
	inBullet := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !inBullet {
			if strings.HasPrefix(line, "- **Colors:**") {
				inBullet = true
				bullet.WriteString(line)
			}
			continue
		}
		if !strings.HasPrefix(line, "  ") {
			break
		}
		bullet.WriteByte(' ')
		bullet.WriteString(strings.TrimSpace(line))
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("reading README: %v", err)
	}
	if !inBullet {
		t.Fatal("README Colors bullet not found")
	}

	const marker = "or one of "
	text := bullet.String()
	_, after, ok := strings.Cut(text, marker)
	if !ok {
		t.Fatalf("README Colors bullet missing %q: %q", marker, text)
	}
	list, _, ok := strings.Cut(after, ".")
	if !ok {
		t.Fatalf("README Colors bullet missing sentence terminator: %q", after)
	}
	var names []string
	for _, item := range strings.Split(list, ",") {
		name := strings.Trim(strings.TrimSpace(item), "`")
		if name == "" {
			t.Fatalf("empty color name in README Colors bullet: %q", list)
		}
		names = append(names, name)
	}
	return names
}

func TestColorNamesMatchREADME(t *testing.T) {
	want := readmeColorNames(t)
	got := ColorNames()
	if !slices.Equal(got, want) {
		t.Errorf("ColorNames() = %v, README Colors bullet = %v", got, want)
	}
}

// readmeActivityEffects parses the effect names from the README's
// "### Activity" table.
func readmeActivityEffects(t *testing.T) []string {
	t.Helper()
	f, err := os.Open("../../README.md")
	if err != nil {
		t.Fatalf("opening README: %v", err)
	}
	defer f.Close()

	var effects []string
	inSection := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") {
			inSection = strings.HasPrefix(line, "### Activity")
			continue
		}
		if !inSection || !strings.HasPrefix(line, "| ") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.Trim(strings.TrimSpace(cells[i]), "`")
		}
		if len(cells) != 2 {
			t.Fatalf("README Activity row has %d cells, want 2: %q", len(cells), line)
		}
		if cells[0] == "Effect" || strings.HasPrefix(cells[0], "---") {
			continue
		}
		effects = append(effects, cells[0])
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("reading README: %v", err)
	}
	return effects
}

func TestActivityEffectsMatchREADME(t *testing.T) {
	want := readmeActivityEffects(t)
	if len(want) == 0 {
		t.Fatal("no activity effects found in README")
	}
	seen := make(map[string]bool, len(want))
	for _, name := range want {
		if seen[name] {
			t.Errorf("README Activity table lists %q twice", name)
		}
		seen[name] = true
		e, err := ParseActivityEffect(name)
		if err != nil {
			t.Errorf("README activity effect %q: %v", name, err)
			continue
		}
		if got := activityEffectNames[e]; got != name {
			t.Errorf("activityEffectNames[%v] = %q, README says %q", e, got, name)
		}
	}
	for e, name := range activityEffectNames {
		if !seen[name] {
			t.Errorf("activityEffectNames[%v] = %q is missing from README Activity table", e, name)
		}
	}
}
