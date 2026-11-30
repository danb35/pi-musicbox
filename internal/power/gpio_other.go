//go:build !linux

package power

import "errors"

// GPIOSwitch is only available on Linux.
type GPIOSwitch struct{}

// OpenGPIO always fails off Linux.
func OpenGPIO(chip string, offset int) (*GPIOSwitch, error) {
	return nil, errors.New("GPIO is only supported on Linux")
}

func (*GPIOSwitch) Set(bool) error { return errors.New("GPIO is only supported on Linux") }
func (*GPIOSwitch) Close() error   { return nil }
