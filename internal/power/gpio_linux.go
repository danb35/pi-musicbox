package power

import (
	"fmt"

	"github.com/warthog618/go-gpiocdev"
)

// GPIOSwitch drives the amp switch from a GPIO: high = amp on. That's the
// P-MOSFET high-side switch on the amp's supply (or an enable pin such as
// SDZ), which defaults to off, so the amp is off whenever the line isn't
// actively driven high (DESIGN.md §9.2).
type GPIOSwitch struct {
	line *gpiocdev.Line
}

// OpenGPIO claims the line as an output, driven low (amp off).
func OpenGPIO(chip string, offset int) (*GPIOSwitch, error) {
	l, err := gpiocdev.RequestLine(chip, offset, gpiocdev.AsOutput(0), gpiocdev.WithConsumer("musicboxd-amp"))
	if err != nil {
		return nil, fmt.Errorf("amp GPIO %s:%d: %w", chip, offset, err)
	}
	return &GPIOSwitch{l}, nil
}

func (g *GPIOSwitch) Set(on bool) error {
	v := 0
	if on {
		v = 1
	}
	return g.line.SetValue(v)
}

// Close drives the line low, then leaves it as an input with the internal
// pull-down on, so the amp stays off after the daemon exits.
func (g *GPIOSwitch) Close() error {
	err := g.line.SetValue(0)
	if rerr := g.line.Reconfigure(gpiocdev.AsInput, gpiocdev.WithPullDown); err == nil {
		err = rerr
	}
	if cerr := g.line.Close(); err == nil {
		err = cerr
	}
	return err
}
