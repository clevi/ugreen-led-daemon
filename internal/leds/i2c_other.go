//go:build !linux

package leds

import "errors"

func openLinuxI2C(string, uint16) (smbus, error) {
	return nil, errors.New("direct I2C is only supported on Linux")
}
