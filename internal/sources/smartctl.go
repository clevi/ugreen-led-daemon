package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// SmartctlArgs returns the arguments ReadTemp passes to smartctl for disk
// (sda): JSON output of the SMART attributes, without waking a drive that
// is in standby or asleep.
func SmartctlArgs(disk string) []string {
	return []string{"--nocheck=standby", "--json", "--attributes", "/dev/" + disk}
}

// Temp is a drive's temperature reading.
type Temp struct {
	// Asleep is whether the drive was in standby or asleep, so smartctl
	// skipped it and there is no reading.
	Asleep bool
	// Celsius is the temperature when Asleep is false.
	Celsius float64
}

// asleepMessage is what smartctl says when --nocheck skips a drive in
// standby, such as "Device is in STANDBY mode, exit(2)" or "Device is in
// STANDBY_Z mode, exit(2)". smartctl prints "Device is in SLEEP mode" when
// CHECK POWER MODE fails, so SLEEP is intentionally not matched here.
var asleepMessage = regexp.MustCompile(`^Device is in STANDBY[A-Z0-9_ ()]* mode`)

// ParseSmartctl parses the output of smartctl with SmartctlArgs.
func ParseSmartctl(data []byte) (Temp, error) {
	var out struct {
		Smartctl struct {
			Messages []struct {
				String string `json:"string"`
			} `json:"messages"`
		} `json:"smartctl"`
		Temperature *struct {
			Current *float64 `json:"current"`
		} `json:"temperature"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return Temp{}, fmt.Errorf("parsing smartctl output: %w", err)
	}
	if out.Temperature != nil && out.Temperature.Current != nil {
		return Temp{Celsius: *out.Temperature.Current}, nil
	}
	var problems []string
	for _, m := range out.Smartctl.Messages {
		if asleepMessage.MatchString(m.String) {
			return Temp{Asleep: true}, nil
		}
		problems = append(problems, m.String)
	}
	if len(problems) > 0 {
		return Temp{}, fmt.Errorf("smartctl reported no temperature: %s", strings.Join(problems, "; "))
	}
	return Temp{}, errors.New("smartctl reported no temperature")
}

// ReadTemp runs smartctl for disk (sda) and parses its output. smartctl's
// exit status is a bit mask that is often non-zero for a healthy drive, so
// it only matters when the output has no temperature.
func ReadTemp(ctx context.Context, run Runner, disk string) (Temp, error) {
	out, runErr := run(ctx, "smartctl", SmartctlArgs(disk)...)
	if len(out) == 0 && runErr != nil {
		return Temp{}, fmt.Errorf("running smartctl on %s: %w", disk, runErr)
	}
	t, err := ParseSmartctl(out)
	if err != nil && runErr != nil {
		return Temp{}, fmt.Errorf("running smartctl on %s: %w (%v)", disk, runErr, err)
	}
	if err != nil {
		return Temp{}, fmt.Errorf("smartctl on %s: %w", disk, err)
	}
	return t, nil
}
