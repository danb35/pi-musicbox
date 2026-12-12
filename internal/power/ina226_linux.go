package power

import (
	"encoding/binary"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

const i2cSlave = 0x0703 // ioctl: set the target address

// INA226 reads an INA226 over Linux's I2C character device.
type INA226 struct {
	f    *os.File
	ohms float64
	sign float64
}

// OpenINA226 opens /dev/i2c-<bus>, checks that an INA226 answers at addr,
// and configures it. invert flips the current's sign if the module is
// wired the other way round (§3.1, "Polarity").
func OpenINA226(bus int, addr uint16, shuntOhms float64, invert bool) (*INA226, error) {
	f, err := os.OpenFile(fmt.Sprintf("/dev/i2c-%d", bus), os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoMeter, err)
	}
	if err := unix.IoctlSetInt(int(f.Fd()), i2cSlave, int(addr)); err != nil {
		f.Close()
		return nil, fmt.Errorf("%w: %v", ErrNoMeter, err)
	}
	d := &INA226{f: f, ohms: shuntOhms, sign: 1}
	if invert {
		d.sign = -1
	}
	mfg, err := d.read(inaMfgID)
	var die uint16
	if err == nil {
		die, err = d.read(inaDieID)
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("%w at 0x%02x on i2c-%d: no answer: %v", ErrNoMeter, addr, bus, err)
	}
	if !isINA226(mfg, die) {
		f.Close()
		return nil, fmt.Errorf("%w at 0x%02x on i2c-%d: another chip answered (IDs %04x %04x)", ErrNoMeter, addr, bus, mfg, die)
	}
	if err := d.write(inaConfig, inaConfigValue); err != nil {
		f.Close()
		return nil, err
	}
	return d, nil
}

func (d *INA226) read(reg byte) (uint16, error) {
	if _, err := d.f.Write([]byte{reg}); err != nil {
		return 0, err
	}
	var b [2]byte
	if _, err := d.f.Read(b[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(b[:]), nil
}

func (d *INA226) write(reg byte, v uint16) error {
	_, err := d.f.Write([]byte{reg, byte(v >> 8), byte(v)})
	return err
}

// Read returns the bus voltage and the current through the shunt.
func (d *INA226) Read() (Reading, error) {
	bus, err := d.read(inaBus)
	if err != nil {
		return Reading{}, err
	}
	sh, err := d.read(inaShunt)
	if err != nil {
		return Reading{}, err
	}
	return Reading{Volts: decodeBus(bus), Amps: d.sign * decodeShunt(sh, d.ohms)}, nil
}

// Close releases the device.
func (d *INA226) Close() error { return d.f.Close() }
