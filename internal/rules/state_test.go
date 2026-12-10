package rules

import (
	"bufio"
	"os"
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
			wantLevel := row.level
			if wantLevel == "none" {
				wantLevel = LevelNone.String()
			}
			if got := s.Level().String(); got != wantLevel {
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
	// network UP.
	want := map[State]bool{DiskOK: true, DiskWarm: true, DiskHot: true, DiskUnused: true, NetUp: true}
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
		numStates:     "State(12)",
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
