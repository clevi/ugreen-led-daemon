// Package config loads the daemon's settings from the environment and an
// optional KEY=value file, fills in defaults and checks every value.
//
// The README's Configuration section is the reference for every setting;
// DESIGN.md's Validation section lists the rules checked here.
package config

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

// Prefix starts every setting name.
const Prefix = "ULD_"

const (
	// MaxBays is the most bays the LED controller has.
	MaxBays = 8
	// maxMillis is the longest timing allowed: one day.
	maxMillis = 24 * 60 * 60 * 1000
	// maxPeriodMillis is the longest total blink or breath cycle (on + off)
	// the controller's 16-bit timer can represent.
	maxPeriodMillis = 65535
)

// Settings is every setting, parsed and checked.
type Settings struct {
	// Bays holds a drive serial per bay, in bay order. "" is an empty bay.
	Bays []string
	// NetIfs are the network interfaces the netdev LED watches.
	NetIfs []string
	// CLI is an optional absolute path to ugreen_leds_cli. "" writes
	// directly over I2C.
	CLI string

	// TempUnit is the unit of TempWarm and TempHot.
	TempUnit rules.TempUnit
	// TempWarm and TempHot are the WARM and HOT thresholds in TempUnit.
	TempWarm, TempHot int

	// Styles holds the color and effect of every state.
	Styles map[rules.State]rules.Style
	// DiskActivity and NetActivity say how I/O shows.
	DiskActivity, NetActivity rules.Activity

	// Brightness is every LED's brightness, 0 to 255.
	Brightness uint8
	// ActivityInterval is how often disk and network counters are read.
	ActivityInterval time.Duration
	// StatusInterval is how often ZFS health and temperatures are checked.
	StatusInterval time.Duration
	// Blink and Breath are the on and off (or fade-in and fade-out) times
	// of the blink and breath effects.
	Blink, Breath Period

	// Night is the night window. It is disabled when neither end is set.
	Night NightWindow
	// NightBrightness is the brightness at night of states below
	// NightOverride.
	NightBrightness uint8
	// NightOverride is the lowest level that keeps Brightness at night.
	// rules.LevelNone means every state is dimmed.
	NightOverride rules.Level
}

// Period is a pair of times, such as a blink's on and off times.
type Period struct {
	On, Off time.Duration
}

// setting is one setting: its name, its default ("" if required or unset
// by default) and how to apply its value to Settings.
type setting struct {
	name  string
	def   string
	apply func(s *Settings, value string) error
}

// settings lists every setting, in the order they are applied.
func settings() []setting {
	list := []setting{
		{"BAYS", "", applyBays},
		{"NET_IF", "", applyNetIfs},
		{"CLI", "", func(s *Settings, v string) error {
			if !filepath.IsAbs(v) {
				return errors.New("want an absolute path")
			}
			s.CLI = v
			return nil
		}},
		{"TEMP_UNIT", "C", func(s *Settings, v string) (err error) {
			s.TempUnit, err = rules.ParseTempUnit(v)
			return err
		}},
		{"TEMP_WARM", "", func(s *Settings, v string) (err error) {
			s.TempWarm, err = parseTemp(v)
			return err
		}},
		{"TEMP_HOT", "", func(s *Settings, v string) (err error) {
			s.TempHot, err = parseTemp(v)
			return err
		}},
	}
	for _, st := range rules.States() {
		list = append(list,
			setting{st.String() + "_COLOR", "", func(s *Settings, v string) error {
				c, err := rules.ParseColor(v)
				if err == nil {
					style := s.Styles[st]
					style.Color = c
					s.Styles[st] = style
				}
				return err
			}},
			setting{st.String() + "_EFFECT", "", func(s *Settings, v string) error {
				e, err := rules.ParseEffect(v)
				if err == nil {
					style := s.Styles[st]
					style.Effect = e
					s.Styles[st] = style
				}
				return err
			}},
		)
	}
	for _, a := range []struct {
		group string
		dst   func(*Settings) *rules.Activity
	}{
		{"DISK", func(s *Settings) *rules.Activity { return &s.DiskActivity }},
		{"NET", func(s *Settings) *rules.Activity { return &s.NetActivity }},
	} {
		list = append(list,
			setting{a.group + "_ACTIVITY_COLOR", "state", func(s *Settings, v string) error {
				act := a.dst(s)
				if v == "state" {
					act.KeepColor, act.Color = true, rules.Off
					return nil
				}
				c, err := rules.ParseColor(v)
				if err != nil {
					return fmt.Errorf("%w, or state", err)
				}
				act.KeepColor, act.Color = false, c
				return nil
			}},
			setting{a.group + "_ACTIVITY_EFFECT", "blink", func(s *Settings, v string) (err error) {
				a.dst(s).Effect, err = rules.ParseActivityEffect(v)
				return err
			}},
		)
	}
	list = append(list,
		setting{"BRIGHTNESS", "128", func(s *Settings, v string) (err error) {
			s.Brightness, err = parseBrightness(v)
			return err
		}},
		setting{"ACTIVITY_MS", "125", func(s *Settings, v string) (err error) {
			s.ActivityInterval, err = parseMillis(v)
			return err
		}},
		setting{"STATUS_MS", "60000", func(s *Settings, v string) (err error) {
			s.StatusInterval, err = parseMillis(v)
			return err
		}},
		setting{"BLINK_MS", "500,500", func(s *Settings, v string) (err error) {
			s.Blink, err = parsePeriod(v)
			return err
		}},
		setting{"BREATH_MS", "2000,2000", func(s *Settings, v string) (err error) {
			s.Breath, err = parsePeriod(v)
			return err
		}},
		setting{"NIGHT_START", "", func(s *Settings, v string) (err error) {
			s.Night.Start, err = parseClock(v)
			return err
		}},
		setting{"NIGHT_END", "", func(s *Settings, v string) (err error) {
			s.Night.End, err = parseClock(v)
			return err
		}},
		setting{"NIGHT_BRIGHTNESS", "16", func(s *Settings, v string) (err error) {
			s.NightBrightness, err = parseBrightness(v)
			return err
		}},
		setting{"NIGHT_OVERRIDE_LEVEL", "error", func(s *Settings, v string) (err error) {
			s.NightOverride, err = rules.ParseLevel(v)
			return err
		}},
	)
	for i := range list {
		list[i].name = Prefix + list[i].name
	}
	return list
}

// Names returns the name of every setting, sorted.
func Names() []string {
	var names []string
	for _, st := range settings() {
		names = append(names, st.name)
	}
	sort.Strings(names)
	return names
}

// Load reads settings from environ (as os.Environ returns it) and, if path
// isn't empty, from the KEY=value file at path. Environment variables win
// over the file. Every problem found is returned, joined into one error.
func Load(environ []string, path string) (Settings, error) {
	var file []byte
	if path != "" {
		var err error
		if file, err = os.ReadFile(path); err != nil {
			return Settings{}, fmt.Errorf("reading config file: %w", err)
		}
	}
	return Parse(environ, path, file)
}

// Parse is Load with the file's contents already read. name is the file's
// name for error messages.
func Parse(environ []string, name string, file []byte) (Settings, error) {
	known := make(map[string]bool)
	for _, n := range Names() {
		known[n] = true
	}

	values, failed, errs := parseFile(name, file, known)
	for _, kv := range environ {
		key, value, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(key, Prefix) {
			continue
		}
		if !known[key] {
			errs = append(errs, fmt.Errorf("environment: unknown setting %s", key))
			continue
		}
		if value == "" {
			continue
		}
		delete(failed, key)
		values[key] = value
	}

	s := Settings{Styles: make(map[rules.State]rules.Style)}
	for _, st := range rules.States() {
		s.Styles[st] = st.DefaultStyle()
	}
	for _, st := range settings() {
		v := values[st.name]
		if v == "" {
			v = st.def
		}
		if v == "" {
			continue
		}
		if err := st.apply(&s, v); err != nil {
			errs = append(errs, fmt.Errorf("%s=%q: %w", st.name, v, err))
			failed[st.name] = true
		}
	}
	errs = append(errs, checkSettings(&s, values, failed)...)
	if len(errs) > 0 {
		return Settings{}, errors.Join(errs...)
	}
	return s, nil
}

// parseFile parses KEY=value lines. Blank lines and lines starting with #
// are skipped. Quoted values are rejected so the file behaves the same as
// a systemd EnvironmentFile.
func parseFile(name string, file []byte, known map[string]bool) (map[string]string, map[string]bool, []error) {
	values := make(map[string]string)
	failed := make(map[string]bool)
	seen := make(map[string]bool)
	var errs []error
	sc := bufio.NewScanner(bytes.NewReader(file))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch {
		case !ok || key == "":
			errs = append(errs, fmt.Errorf("%s:%d: want KEY=value", name, n))
		case !known[key]:
			errs = append(errs, fmt.Errorf("%s:%d: unknown setting %s", name, n, key))
		case isQuoted(value):
			if seen[key] {
				errs = append(errs, fmt.Errorf("%s:%d: %s is set twice", name, n, key))
			}
			seen[key] = true
			failed[key] = true
			errs = append(errs, fmt.Errorf("%s:%d: %s: values aren't quoted", name, n, key))
		default:
			if seen[key] {
				errs = append(errs, fmt.Errorf("%s:%d: %s is set twice", name, n, key))
			}
			seen[key] = true
			delete(failed, key)
			values[key] = value
		}
	}
	if err := sc.Err(); err != nil {
		errs = append(errs, fmt.Errorf("%s: %w", name, err))
	}
	return values, failed, errs
}

func isQuoted(v string) bool {
	return len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\''))
}

// checkSettings applies the rules that involve more than one setting, and
// the defaults that depend on another setting. Checks whose inputs failed
// to parse are skipped so they don't add noise.
func checkSettings(s *Settings, values map[string]string, failed map[string]bool) []error {
	var errs []error
	if s.Bays == nil && !failed[Prefix+"BAYS"] {
		errs = append(errs, errors.New(Prefix+"BAYS is required: drive serial numbers in bay order, comma-separated"))
	}
	if s.NetIfs == nil && !failed[Prefix+"NET_IF"] {
		errs = append(errs, errors.New(Prefix+"NET_IF is required: network interfaces, comma-separated"))
	}

	if !failed[Prefix+"TEMP_UNIT"] && !failed[Prefix+"TEMP_WARM"] && !failed[Prefix+"TEMP_HOT"] {
		if values[Prefix+"TEMP_WARM"] == "" {
			s.TempWarm = defaultTemp(s.TempUnit, 45)
		}
		if values[Prefix+"TEMP_HOT"] == "" {
			s.TempHot = defaultTemp(s.TempUnit, 50)
		}
		if s.TempWarm >= s.TempHot {
			errs = append(errs, fmt.Errorf("%sTEMP_WARM (%d) must be below %sTEMP_HOT (%d)", Prefix, s.TempWarm, Prefix, s.TempHot))
		}
	}

	if !failed[Prefix+"NIGHT_START"] && !failed[Prefix+"NIGHT_END"] {
		hasStart := values[Prefix+"NIGHT_START"] != ""
		hasEnd := values[Prefix+"NIGHT_END"] != ""
		if hasStart != hasEnd {
			errs = append(errs, fmt.Errorf("%sNIGHT_START and %sNIGHT_END must both be set, or neither", Prefix, Prefix))
		} else if hasStart && s.Night.Start == s.Night.End {
			errs = append(errs, fmt.Errorf("%sNIGHT_START and %sNIGHT_END must be different", Prefix, Prefix))
		}
		s.Night.Enabled = hasStart && hasEnd && s.Night.Start != s.Night.End
	}
	return errs
}

// defaultTemp returns a default threshold, given in °C, in unit.
func defaultTemp(unit rules.TempUnit, celsius int) int {
	return int(unit.FromCelsius(float64(celsius)))
}

func applyBays(s *Settings, v string) error {
	bays := splitList(v)
	if len(bays) > MaxBays {
		return fmt.Errorf("%d bays, want 1 to %d", len(bays), MaxBays)
	}
	seen := make(map[string]bool)
	for _, serial := range bays {
		if serial == "" {
			continue
		}
		if seen[serial] {
			return fmt.Errorf("serial %s is listed twice", serial)
		}
		seen[serial] = true
	}
	if len(seen) == 0 {
		return errors.New("want at least one drive serial")
	}
	s.Bays = bays
	return nil
}

func applyNetIfs(s *Settings, v string) error {
	ifs := splitList(v)
	seen := make(map[string]bool)
	for _, name := range ifs {
		if name == "" {
			return errors.New("empty interface name")
		}
		if name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			return fmt.Errorf("invalid interface name %q", name)
		}
		if seen[name] {
			return fmt.Errorf("interface %s is listed twice", name)
		}
		seen[name] = true
	}
	s.NetIfs = ifs
	return nil
}

// splitList splits a comma-separated list and trims spaces from each entry.
func splitList(v string) []string {
	parts := strings.Split(v, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func parseTemp(v string) (int, error) {
	t, err := strconv.Atoi(v)
	if err != nil {
		return 0, errors.New("want a whole number")
	}
	return t, nil
}

func parseBrightness(v string) (uint8, error) {
	b, err := strconv.Atoi(v)
	if err != nil || b < 0 || b > 255 {
		return 0, errors.New("want a whole number from 0 to 255")
	}
	return uint8(b), nil
}

func parseMillis(v string) (time.Duration, error) {
	ms, err := strconv.Atoi(v)
	if err != nil || ms < 1 || ms > maxMillis {
		return 0, fmt.Errorf("want a whole number of milliseconds from 1 to %d", maxMillis)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

func parsePeriod(v string) (Period, error) {
	on, off, ok := strings.Cut(v, ",")
	if !ok {
		return Period{}, errors.New("want two times in milliseconds, comma-separated: on,off")
	}
	onD, err := parseMillis(strings.TrimSpace(on))
	if err != nil {
		return Period{}, err
	}
	offD, err := parseMillis(strings.TrimSpace(off))
	if err != nil {
		return Period{}, err
	}
	if onD.Milliseconds()+offD.Milliseconds() > maxPeriodMillis {
		return Period{}, fmt.Errorf("on + off must be at most %d ms", maxPeriodMillis)
	}
	return Period{onD, offD}, nil
}

// LookParams returns the settings that decide each LED's look.
func (s Settings) LookParams() rules.Params {
	return rules.Params{
		Styles:          s.Styles,
		DiskActivity:    s.DiskActivity,
		NetActivity:     s.NetActivity,
		Brightness:      s.Brightness,
		NightBrightness: s.NightBrightness,
		NightOverride:   s.NightOverride,
	}
}

// Thresholds returns the WARM and HOT temperatures.
func (s Settings) Thresholds() rules.Thresholds {
	return rules.Thresholds{Unit: s.TempUnit, Warm: s.TempWarm, Hot: s.TempHot}
}
