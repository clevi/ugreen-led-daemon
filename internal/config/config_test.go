package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/clevi/ugreen-led-daemon/internal/rules"
)

// required is the least a valid environment needs.
var required = []string{"ULD_BAYS=A1B2,C3D4,,E5F6", "ULD_NET_IF=enp4s0,enp9s0"}

func env(extra ...string) []string {
	return append(append([]string{"PATH=/bin", "ULDX=ignored"}, required...), extra...)
}

func mustParse(t *testing.T, environ []string, file string) Settings {
	t.Helper()
	s, err := Parse(environ, "test.env", []byte(file))
	if err != nil {
		t.Fatalf("Parse(%q, %q) returned error:\n%v", environ, file, err)
	}
	return s
}

func TestDefaults(t *testing.T) {
	s := mustParse(t, env(), "")

	if got, want := strings.Join(s.Bays, ","), "A1B2,C3D4,,E5F6"; got != want {
		t.Errorf("Bays = %q, want %q", got, want)
	}
	if got, want := strings.Join(s.NetIfs, ","), "enp4s0,enp9s0"; got != want {
		t.Errorf("NetIfs = %q, want %q", got, want)
	}
	if s.TempUnit != rules.Celsius || s.TempWarm != 45 || s.TempHot != 50 {
		t.Errorf("temperature = %v %d/%d, want C 45/50", s.TempUnit, s.TempWarm, s.TempHot)
	}
	for _, st := range rules.States() {
		if got, want := s.Styles[st], st.DefaultStyle(); got != want {
			t.Errorf("Styles[%v] = %v, want %v", st, got, want)
		}
	}
	wantActivity := rules.Activity{KeepColor: true, Effect: rules.ActivityBlink}
	if s.DiskActivity != wantActivity || s.NetActivity != wantActivity {
		t.Errorf("activity = %+v, %+v, want %+v for both", s.DiskActivity, s.NetActivity, wantActivity)
	}
	if s.CLI != "" {
		t.Errorf("CLI = %q, want empty", s.CLI)
	}
	if s.Brightness != 128 {
		t.Errorf("Brightness = %d, want 128", s.Brightness)
	}
	if s.ActivityInterval != 125*time.Millisecond || s.StatusInterval != time.Minute {
		t.Errorf("intervals = %v, %v, want 125ms, 1m", s.ActivityInterval, s.StatusInterval)
	}
	if want := (Period{500 * time.Millisecond, 500 * time.Millisecond}); s.Blink != want {
		t.Errorf("Blink = %v, want %v", s.Blink, want)
	}
	if want := (Period{2 * time.Second, 2 * time.Second}); s.Breath != want {
		t.Errorf("Breath = %v, want %v", s.Breath, want)
	}
	if s.Night.Enabled {
		t.Error("Night.Enabled = true, want false")
	}
	if s.NightBrightness != 16 || s.NightOverride != rules.LevelError {
		t.Errorf("night = %d, %v, want 16, error", s.NightBrightness, s.NightOverride)
	}
}

func TestFahrenheitDefaults(t *testing.T) {
	s := mustParse(t, env("ULD_TEMP_UNIT=F"), "")
	if s.TempWarm != 113 || s.TempHot != 122 {
		t.Errorf("F thresholds = %d/%d, want 113/122", s.TempWarm, s.TempHot)
	}
	s = mustParse(t, env("ULD_TEMP_UNIT=F", "ULD_TEMP_WARM=100"), "")
	if s.TempWarm != 100 || s.TempHot != 122 {
		t.Errorf("F thresholds = %d/%d, want 100/122", s.TempWarm, s.TempHot)
	}
}

func TestSettings(t *testing.T) {
	tests := []struct {
		name  string
		extra []string
		check func(t *testing.T, s Settings)
	}{
		{"bays with spaces and a trailing empty bay", []string{"ULD_BAYS= A1 , ,B2,"}, func(t *testing.T, s Settings) {
			if got, want := strings.Join(s.Bays, "|"), "A1||B2|"; got != want {
				t.Errorf("Bays = %q, want %q", got, want)
			}
		}},
		{"eight bays", []string{"ULD_BAYS=1,2,3,4,5,6,7,8"}, func(t *testing.T, s Settings) {
			if len(s.Bays) != 8 {
				t.Errorf("len(Bays) = %d, want 8", len(s.Bays))
			}
		}},
		{"cli path", []string{"ULD_CLI=/usr/local/bin/ugreen_leds_cli"}, func(t *testing.T, s Settings) {
			if s.CLI != "/usr/local/bin/ugreen_leds_cli" {
				t.Errorf("CLI = %q, want /usr/local/bin/ugreen_leds_cli", s.CLI)
			}
		}},
		{"one bay", []string{"ULD_BAYS=A1"}, func(t *testing.T, s Settings) {
			if len(s.Bays) != 1 {
				t.Errorf("len(Bays) = %d, want 1", len(s.Bays))
			}
		}},
		{"thresholds", []string{"ULD_TEMP_WARM=40", "ULD_TEMP_HOT=55"}, func(t *testing.T, s Settings) {
			if s.TempWarm != 40 || s.TempHot != 55 {
				t.Errorf("thresholds = %d/%d, want 40/55", s.TempWarm, s.TempHot)
			}
		}},
		{"state colors and effects", []string{"ULD_DISK_FAULT_COLOR=magenta", "ULD_DISK_WARM_COLOR=#ff8800", "ULD_POWER_SCRUB_EFFECT=solid"}, func(t *testing.T, s Settings) {
			if got, want := s.Styles[rules.DiskFault], (rules.Style{Color: rules.Color{R: 255, B: 255}, Effect: rules.Blink}); got != want {
				t.Errorf("DISK_FAULT = %v, want %v", got, want)
			}
			if got, want := s.Styles[rules.DiskWarm], (rules.Style{Color: rules.Color{R: 255, G: 136}, Effect: rules.Solid}); got != want {
				t.Errorf("DISK_WARM = %v, want %v", got, want)
			}
			if got, want := s.Styles[rules.PowerScrub], (rules.Style{Color: rules.Color{R: 255, G: 255, B: 255}, Effect: rules.Solid}); got != want {
				t.Errorf("POWER_SCRUB = %v, want %v", got, want)
			}
		}},
		{"activity", []string{"ULD_DISK_ACTIVITY_COLOR=cyan", "ULD_DISK_ACTIVITY_EFFECT=flicker", "ULD_NET_ACTIVITY_EFFECT=off"}, func(t *testing.T, s Settings) {
			if want := (rules.Activity{Color: rules.Color{G: 255, B: 255}, Effect: rules.ActivityFlicker}); s.DiskActivity != want {
				t.Errorf("DiskActivity = %+v, want %+v", s.DiskActivity, want)
			}
			if want := (rules.Activity{KeepColor: true, Effect: rules.ActivityOff}); s.NetActivity != want {
				t.Errorf("NetActivity = %+v, want %+v", s.NetActivity, want)
			}
		}},
		{"brightness and timing", []string{"ULD_BRIGHTNESS=0", "ULD_ACTIVITY_MS=1", "ULD_STATUS_MS=86400000", "ULD_BLINK_MS=100, 900", "ULD_BREATH_MS=1,1"}, func(t *testing.T, s Settings) {
			if s.Brightness != 0 {
				t.Errorf("Brightness = %d, want 0", s.Brightness)
			}
			if s.ActivityInterval != time.Millisecond || s.StatusInterval != 24*time.Hour {
				t.Errorf("intervals = %v, %v, want 1ms, 24h", s.ActivityInterval, s.StatusInterval)
			}
			if want := (Period{100 * time.Millisecond, 900 * time.Millisecond}); s.Blink != want {
				t.Errorf("Blink = %v, want %v", s.Blink, want)
			}
		}},
		{"night", []string{"ULD_NIGHT_START=23:00", "ULD_NIGHT_END=07:30", "ULD_NIGHT_BRIGHTNESS=255", "ULD_NIGHT_OVERRIDE_LEVEL=none"}, func(t *testing.T, s Settings) {
			if want := (NightWindow{Enabled: true, Start: 23 * time.Hour, End: 7*time.Hour + 30*time.Minute}); s.Night != want {
				t.Errorf("Night = %+v, want %+v", s.Night, want)
			}
			if s.NightBrightness != 255 || s.NightOverride != rules.LevelNone {
				t.Errorf("night = %d, %v, want 255, none", s.NightBrightness, s.NightOverride)
			}
		}},
		{"empty value means unset", []string{"ULD_BRIGHTNESS=", "ULD_NIGHT_START=", "ULD_NIGHT_END="}, func(t *testing.T, s Settings) {
			if s.Brightness != 128 || s.Night.Enabled {
				t.Errorf("Brightness = %d, Night.Enabled = %v, want 128, false", s.Brightness, s.Night.Enabled)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.check(t, mustParse(t, env(tc.extra...), ""))
		})
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name    string
		environ []string
		file    string
		want    []string // Substrings of the error, one per problem.
	}{
		{"nothing set", nil, "", []string{"ULD_BAYS is required", "ULD_NET_IF is required"}},
		{"too many bays", env("ULD_BAYS=1,2,3,4,5,6,7,8,9"), "", []string{"ULD_BAYS=", "9 bays, want 1 to 8"}},
		{"all bays empty", env("ULD_BAYS=,,"), "", []string{"at least one drive serial"}},
		{"serial twice", env("ULD_BAYS=A1,B2,A1"), "", []string{"serial A1 is listed twice"}},
		{"empty interface", env("ULD_NET_IF=eth0,"), "", []string{"empty interface name"}},
		{"interface traversal", env("ULD_NET_IF=../eth0"), "", []string{`ULD_NET_IF="../eth0"`, "invalid interface name"}},
		{"interface with slash", env("ULD_NET_IF=eth0/master"), "", []string{`ULD_NET_IF="eth0/master"`, "invalid interface name"}},
		{"interface with backslash", env(`ULD_NET_IF=eth0\master`), "", []string{"invalid interface name"}},
		{"interface dot", env("ULD_NET_IF=."), "", []string{"invalid interface name"}},
		{"interface dotdot", env("ULD_NET_IF=.."), "", []string{"invalid interface name"}},
		{"interface twice", env("ULD_NET_IF=eth0,eth0"), "", []string{"interface eth0 is listed twice"}},
		{"bare cli path", env("ULD_CLI=ugreen_leds_cli"), "", []string{`ULD_CLI="ugreen_leds_cli"`, "want an absolute path"}},
		{"relative cli path", env("ULD_CLI=./ugreen_leds_cli"), "", []string{`ULD_CLI="./ugreen_leds_cli"`, "want an absolute path"}},
		{"bad unit", env("ULD_TEMP_UNIT=K"), "", []string{`ULD_TEMP_UNIT="K"`, "want C or F"}},
		{"bad temperature", env("ULD_TEMP_HOT=hot"), "", []string{`ULD_TEMP_HOT="hot"`, "whole number"}},
		{"warm not below hot", env("ULD_TEMP_WARM=50"), "", []string{"ULD_TEMP_WARM (50) must be below ULD_TEMP_HOT (50)"}},
		{"C thresholds with F unit", env("ULD_TEMP_UNIT=F", "ULD_TEMP_WARM=130"), "", []string{"ULD_TEMP_WARM (130) must be below ULD_TEMP_HOT (122)"}},
		{"bad color", env("ULD_DISK_OK_COLOR=pink"), "", []string{`ULD_DISK_OK_COLOR="pink"`, "#rrggbb or one of off"}},
		{"bad effect", env("ULD_NET_UP_EFFECT=flicker"), "", []string{`ULD_NET_UP_EFFECT="flicker"`, "solid, blink or breath"}},
		{"bad activity color", env("ULD_NET_ACTIVITY_COLOR=nope"), "", []string{"or state"}},
		{"bad activity effect", env("ULD_DISK_ACTIVITY_EFFECT=breath"), "", []string{"blink, flicker or off"}},
		{"brightness too high", env("ULD_BRIGHTNESS=256"), "", []string{"0 to 255"}},
		{"negative brightness", env("ULD_NIGHT_BRIGHTNESS=-1"), "", []string{"0 to 255"}},
		{"zero interval", env("ULD_ACTIVITY_MS=0"), "", []string{"from 1 to 86400000"}},
		{"interval too long", env("ULD_STATUS_MS=86400001"), "", []string{"from 1 to 86400000"}},
		{"fractional interval", env("ULD_STATUS_MS=1.5"), "", []string{"from 1 to 86400000"}},
		{"one blink time", env("ULD_BLINK_MS=500"), "", []string{"on,off"}},
		{"bad second blink time", env("ULD_BLINK_MS=100,0"), "", []string{"from 1 to"}},
		{"too many blink parts", env("ULD_BLINK_MS=100,200,300"), "", []string{"from 1 to"}},
		{"zero breath time", env("ULD_BREATH_MS=0,100"), "", []string{"from 1 to"}},
		{"only night start", env("ULD_NIGHT_START=23:00"), "", []string{"both be set, or neither"}},
		{"only night end", env("ULD_NIGHT_END=07:00"), "", []string{"both be set, or neither"}},
		{"night start equals end", env("ULD_NIGHT_START=23:00", "ULD_NIGHT_END=23:00"), "", []string{"must be different"}},
		{"bad night time", env("ULD_NIGHT_START=7:00", "ULD_NIGHT_END=24:00"), "", []string{`ULD_NIGHT_START="7:00"`, `ULD_NIGHT_END="24:00"`}},
		{"bad override level", env("ULD_NIGHT_OVERRIDE_LEVEL=info"), "", []string{"error, warning, notice, ok or none"}},
		{"unknown env setting", env("ULD_BRIGHTNES=10"), "", []string{"environment: unknown setting ULD_BRIGHTNES"}},
		{"unknown file setting", env(), "ULD_COLOUR=red\n", []string{"test.env:1: unknown setting ULD_COLOUR"}},
		{"non-ULD key in file", env(), "\n# comment\nPATH=/bin\n", []string{"test.env:3: unknown setting PATH"}},
		{"line without =", env(), "ULD_BRIGHTNESS\n", []string{"test.env:1: want KEY=value"}},
		{"empty key in file", env(), "=foo\n", []string{"test.env:1: want KEY=value"}},
		{"key twice in file", env(), "ULD_BRIGHTNESS=1\nULD_BRIGHTNESS=2\n", []string{"test.env:2: ULD_BRIGHTNESS is set twice"}},
		{"several problems at once", env("ULD_BRIGHTNESS=x", "ULD_TEMP_UNIT=x"), "", []string{"ULD_BRIGHTNESS", "ULD_TEMP_UNIT"}},
		{"errors across all stages", []string{"ULD_BOGUS=1", "ULD_BRIGHTNESS=999", "ULD_NET_IF=eth0"}, "", []string{"unknown setting ULD_BOGUS", `ULD_BRIGHTNESS="999"`, "ULD_BAYS is required"}},
		{"file error, bad value, and missing required", []string{"ULD_NET_IF=eth0", "ULD_BRIGHTNESS=bad"}, "ULD_COLOUR=red\n", []string{"test.env:1: unknown setting ULD_COLOUR", `ULD_BRIGHTNESS="bad"`, "ULD_BAYS is required"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.environ, "test.env", []byte(tc.file))
			if err == nil {
				t.Fatalf("Parse(%q, %q) returned no error, want one mentioning %q", tc.environ, tc.file, tc.want)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("Parse(%q, %q) error:\n%v\nwant it to mention %q", tc.environ, tc.file, err, w)
				}
			}
		})
	}
}

func TestFile(t *testing.T) {
	file := `
# Cole's NAS
ULD_BAYS=A1,B2
  ULD_NET_IF = eth0
ULD_BRIGHTNESS=64
ULD_DISK_WARM_COLOR=#ff8800
`
	s := mustParse(t, []string{"ULD_BRIGHTNESS=200"}, file)
	if got, want := strings.Join(s.Bays, ","), "A1,B2"; got != want {
		t.Errorf("Bays = %q, want %q", got, want)
	}
	if got, want := strings.Join(s.NetIfs, ","), "eth0"; got != want {
		t.Errorf("NetIfs = %q, want %q", got, want)
	}
	if s.Brightness != 200 {
		t.Errorf("Brightness = %d, want 200 (the environment wins over the file)", s.Brightness)
	}
	if got := s.Styles[rules.DiskWarm].Color; got != (rules.Color{R: 255, G: 136}) {
		t.Errorf("DISK_WARM color = %v, want #ff8800", got)
	}
}

func TestEmptyEnvKeepsFileValue(t *testing.T) {
	file := `
ULD_BAYS=A1,B2
ULD_NET_IF=eth0
ULD_TEMP_UNIT=F
ULD_TEMP_WARM=113
ULD_TEMP_HOT=122
`
	s := mustParse(t, []string{"ULD_TEMP_UNIT=", "ULD_BAYS="}, file)
	if s.TempUnit != rules.Fahrenheit || s.TempWarm != 113 || s.TempHot != 122 {
		t.Errorf("temperature = %v %d/%d, want F 113/122", s.TempUnit, s.TempWarm, s.TempHot)
	}
	if got, want := strings.Join(s.Bays, ","), "A1,B2"; got != want {
		t.Errorf("Bays = %q, want %q", got, want)
	}
}

func TestFailedApplySkipsDependentChecks(t *testing.T) {
	tests := []struct {
		name    string
		environ []string
		want    string
		forbid  string
	}{
		{"bad bays", env("ULD_BAYS=,,"), "at least one drive serial", "ULD_BAYS is required"},
		{"bad temp hot", env("ULD_TEMP_HOT=hot"), `ULD_TEMP_HOT="hot"`, "must be below"},
		{"bad night start", env("ULD_NIGHT_START=bad"), `ULD_NIGHT_START="bad"`, "both be set"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.environ, "test.env", nil)
			if err == nil {
				t.Fatalf("Parse(%q) returned nil, want error mentioning %q", tc.environ, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Parse(%q) error = %v, want substring %q", tc.environ, err, tc.want)
			}
			if strings.Contains(err.Error(), tc.forbid) {
				t.Errorf("Parse(%q) error = %v, should not mention %q", tc.environ, err, tc.forbid)
			}
		})
	}
}

func TestFileValueNotUnquoted(t *testing.T) {
	tests := []struct {
		name string
		file string
		want string
	}{
		{"double-quoted bays", "ULD_BAYS=\"A1,B2\"\nULD_NET_IF=eth0\n", "test.env:1: ULD_BAYS: values aren't quoted"},
		{"single-quoted bays", "ULD_BAYS='A1,B2'\nULD_NET_IF=eth0\n", "test.env:1: ULD_BAYS: values aren't quoted"},
		{"double-quoted color", "ULD_BAYS=A1\nULD_NET_IF=eth0\nULD_DISK_OK_COLOR=\"red\"\n", "test.env:3: ULD_DISK_OK_COLOR: values aren't quoted"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(nil, "test.env", []byte(tc.file))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Parse(%q) error = %v, want %q", tc.file, err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "is required") {
				t.Errorf("Parse(%q) error = %v, should not also claim setting is required", tc.file, err)
			}
		})
	}
}

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "uld.env")
	if err := os.WriteFile(path, []byte("ULD_BAYS=A1\nULD_NET_IF=eth0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(nil, path); err != nil {
		t.Errorf("Load(nil, %q) returned error: %v", path, err)
	}
	if _, err := Load(env(), ""); err != nil {
		t.Errorf("Load(env, \"\") returned error: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing.env")
	if _, err := Load(env(), missing); err == nil || !strings.Contains(err.Error(), "reading config file") {
		t.Errorf("Load(env, %q) error = %v, want a read error", missing, err)
	}
}

func TestPeriodMax16Bit(t *testing.T) {
	if _, err := Parse(env("ULD_BLINK_MS=32767,32768", "ULD_BREATH_MS=65534,1"), "", nil); err != nil {
		t.Errorf("max 16-bit period failed: %v", err)
	}
	for _, kv := range []string{"ULD_BLINK_MS=40000,40000", "ULD_BREATH_MS=32768,32768"} {
		if _, err := Parse(env(kv), "", nil); err == nil || !strings.Contains(err.Error(), "65535") {
			t.Errorf("Parse(%s) error = %v, want 65535 limit error", kv, err)
		}
	}
}

// TestNamesMatchREADME checks that every setting the README names exists,
// and that every setting outside the per-state pattern is in the README.
func TestNamesMatchREADME(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatalf("reading README: %v", err)
	}
	documented := make(map[string]bool)
	for _, m := range regexp.MustCompile("`(ULD_[A-Z_]+)`").FindAllStringSubmatch(string(readme), -1) {
		documented[m[1]] = true
	}
	names := make(map[string]bool)
	for _, n := range Names() {
		names[n] = true
	}
	for n := range documented {
		if !names[n] {
			t.Errorf("README documents %s, but there is no such setting", n)
		}
	}
	perState := regexp.MustCompile(`^ULD_(DISK|NET|POWER)_[A-Z]+_(COLOR|EFFECT)$`)
	for n := range names {
		if !documented[n] && !(perState.MatchString(n) && !strings.Contains(n, "_ACTIVITY_")) {
			t.Errorf("setting %s isn't in the README", n)
		}
	}
	// 6 hardware and temperature, 24 per-state, 4 activity, 5 timing, 4
	// night.
	if got, want := len(names), 43; got != want {
		t.Errorf("len(Names()) = %d, want %d", got, want)
	}
}

func TestNightWindow(t *testing.T) {
	at := func(hhmmss string) time.Time {
		layout := "15:04"
		if len(hhmmss) == 8 {
			layout = "15:04:05"
		}
		tm, err := time.Parse(layout, hhmmss)
		if err != nil {
			t.Fatal(err)
		}
		return tm
	}
	overnight := NightWindow{Enabled: true, Start: 23 * time.Hour, End: 7 * time.Hour}
	daytime := NightWindow{Enabled: true, Start: 13 * time.Hour, End: 14 * time.Hour}
	startMidnight := NightWindow{Enabled: true, Start: 0, End: 7 * time.Hour}
	endMidnight := NightWindow{Enabled: true, Start: 23 * time.Hour, End: 0}
	degenerate := NightWindow{Enabled: true, Start: 12 * time.Hour, End: 12 * time.Hour}
	tests := []struct {
		w    NightWindow
		t    string
		want bool
	}{
		{overnight, "22:59", false},
		{overnight, "22:59:59", false},
		{overnight, "23:00", true},
		{overnight, "23:00:01", true},
		{overnight, "00:00", true},
		{overnight, "06:59", true},
		{overnight, "06:59:59", true},
		{overnight, "07:00", false},
		{overnight, "07:00:01", false},
		{overnight, "12:00", false},
		{daytime, "12:59:59", false},
		{daytime, "13:00", true},
		{daytime, "13:59:59", true},
		{daytime, "14:00", false},
		{daytime, "14:00:01", false},
		{startMidnight, "23:59:59", false},
		{startMidnight, "00:00:00", true},
		{startMidnight, "06:59:59", true},
		{startMidnight, "07:00:00", false},
		{endMidnight, "22:59:59", false},
		{endMidnight, "23:00:00", true},
		{endMidnight, "23:59:59", true},
		{endMidnight, "00:00:00", false},
		{endMidnight, "00:00:01", false},
		{degenerate, "12:00:00", false},
		{degenerate, "00:00:00", false},
		{NightWindow{Enabled: true}, "00:00:00", false},
		{NightWindow{}, "00:00", false},
	}
	for _, tc := range tests {
		if got := tc.w.Contains(at(tc.t)); got != tc.want {
			t.Errorf("%+v.Contains(%s) = %v, want %v", tc.w, tc.t, got, tc.want)
		}
	}
}

func TestParseClock(t *testing.T) {
	good := map[string]time.Duration{"00:00": 0, "07:05": 7*time.Hour + 5*time.Minute, "23:59": 23*time.Hour + 59*time.Minute}
	for in, want := range good {
		if got, err := parseClock(in); err != nil || got != want {
			t.Errorf("parseClock(%q) = %v, %v, want %v, nil", in, got, err, want)
		}
	}
	for _, in := range []string{"", "7:00", "07:0", "24:00", "12:60", "12-00", "ab:cd", " 7:00", "07:00:00"} {
		if got, err := parseClock(in); err == nil {
			t.Errorf("parseClock(%q) = %v, want error", in, got)
		}
	}
}

func TestLookParamsAndThresholds(t *testing.T) {
	s := mustParse(t, env("ULD_TEMP_UNIT=F", "ULD_BRIGHTNESS=200", "ULD_NIGHT_BRIGHTNESS=0", "ULD_NIGHT_OVERRIDE_LEVEL=warning", "ULD_NET_ACTIVITY_EFFECT=flicker", "ULD_DISK_OK_COLOR=cyan"), "")
	p := s.LookParams()
	if p.Brightness != 200 || p.NightBrightness != 0 || p.NightOverride != rules.LevelWarning {
		t.Errorf("LookParams() brightness = %d/%d/%v, want 200/0/warning", p.Brightness, p.NightBrightness, p.NightOverride)
	}
	if p.NetActivity.Effect != rules.ActivityFlicker || p.DiskActivity.Effect != rules.ActivityBlink {
		t.Errorf("LookParams() activity = %v/%v, want blink/flicker", p.DiskActivity.Effect, p.NetActivity.Effect)
	}
	if got := p.Styles[rules.DiskOK].Color; got != (rules.Color{G: 255, B: 255}) {
		t.Errorf("LookParams().Styles[DiskOK].Color = %v, want cyan", got)
	}
	if got, want := s.Thresholds(), (rules.Thresholds{Unit: rules.Fahrenheit, Warm: 113, Hot: 122}); got != want {
		t.Errorf("Thresholds() = %+v, want %+v", got, want)
	}
}
