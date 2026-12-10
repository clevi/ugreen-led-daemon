package rules

import "fmt"

// TempUnit is the unit every temperature setting uses.
type TempUnit int

// Temperature units.
const (
	Celsius TempUnit = iota
	Fahrenheit
)

// ParseTempUnit parses "C" or "F".
func ParseTempUnit(s string) (TempUnit, error) {
	switch s {
	case "C":
		return Celsius, nil
	case "F":
		return Fahrenheit, nil
	}
	return Celsius, fmt.Errorf("temperature unit %q: want C or F", s)
}

// String returns "C" or "F".
func (u TempUnit) String() string {
	switch u {
	case Celsius:
		return "C"
	case Fahrenheit:
		return "F"
	}
	return fmt.Sprintf("TempUnit(%d)", int(u))
}

// FromCelsius converts a temperature in °C to u.
func (u TempUnit) FromCelsius(c float64) float64 {
	if u == Fahrenheit {
		return c*9/5 + 32
	}
	return c
}
