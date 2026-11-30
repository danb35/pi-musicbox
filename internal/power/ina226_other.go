//go:build !linux

package power

// INA226 is only available on Linux.
type INA226 struct{}

// OpenINA226 always fails off Linux.
func OpenINA226(bus int, addr uint16, shuntOhms float64, invert bool) (*INA226, error) {
	return nil, ErrNoMeter
}

func (*INA226) Read() (Reading, error) { return Reading{}, ErrNoMeter }
func (*INA226) Close() error           { return nil }
