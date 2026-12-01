//go:build !linux

package panel

import "errors"

var errNoGPIO = errors.New("GPIO is only supported on Linux")

// Line is a claimed GPIO line (Linux only).
type Line struct{}

func OpenButton(string, int, func(bool)) (*Line, error)  { return nil, errNoGPIO }
func OpenOutput(string, int, string) (*Line, error)      { return nil, errNoGPIO }
func OpenInputPullUp(string, int, string) (*Line, error) { return nil, errNoGPIO }
func (*Line) Set(bool) error                             { return errNoGPIO }
func (*Line) High() (bool, error)                        { return true, errNoGPIO }
func (*Line) Close() error                               { return nil }
