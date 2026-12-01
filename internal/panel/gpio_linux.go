package panel

import (
	"fmt"
	"time"

	"github.com/warthog618/go-gpiocdev"
)

// Line is a claimed GPIO line.
type Line struct{ l *gpiocdev.Line }

// OpenButton watches an active-low button with the internal pull-up and
// calls edge(pressed) on debounced changes.
func OpenButton(chip string, offset int, edge func(pressed bool)) (*Line, error) {
	l, err := gpiocdev.RequestLine(chip, offset, gpiocdev.AsInput, gpiocdev.WithPullUp,
		gpiocdev.WithBothEdges, gpiocdev.WithDebounce(30*time.Millisecond), gpiocdev.WithConsumer("musicboxd-button"),
		gpiocdev.WithEventHandler(func(e gpiocdev.LineEvent) {
			edge(e.Type == gpiocdev.LineEventFallingEdge)
		}))
	if err != nil {
		return nil, fmt.Errorf("button GPIO %s:%d: %w", chip, offset, err)
	}
	return &Line{l}, nil
}

// OpenOutput claims an output, low.
func OpenOutput(chip string, offset int, consumer string) (*Line, error) {
	l, err := gpiocdev.RequestLine(chip, offset, gpiocdev.AsOutput(0), gpiocdev.WithConsumer(consumer))
	if err != nil {
		return nil, fmt.Errorf("GPIO %s:%d: %w", chip, offset, err)
	}
	return &Line{l}, nil
}

// OpenInputPullUp claims an input with the internal pull-up.
func OpenInputPullUp(chip string, offset int, consumer string) (*Line, error) {
	l, err := gpiocdev.RequestLine(chip, offset, gpiocdev.AsInput, gpiocdev.WithPullUp, gpiocdev.WithConsumer(consumer))
	if err != nil {
		return nil, fmt.Errorf("GPIO %s:%d: %w", chip, offset, err)
	}
	return &Line{l}, nil
}

// Set drives an output.
func (l *Line) Set(on bool) error {
	v := 0
	if on {
		v = 1
	}
	return l.l.SetValue(v)
}

// High reads an input.
func (l *Line) High() (bool, error) {
	v, err := l.l.Value()
	return v == 1, err
}

// Close releases the line.
func (l *Line) Close() error { return l.l.Close() }
