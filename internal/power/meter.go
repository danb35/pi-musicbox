package power

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Reading is one battery measurement. Amps > 0 means the battery is
// discharging (load), < 0 charging (solar), with the INA226 in the
// battery + lead (§3.1).
type Reading struct {
	Volts float64
	Amps  float64
}

// Meter reads the battery monitor (§9.3).
type Meter interface {
	Read() (Reading, error)
	Close() error
}

// INA226 registers and scaling (TI datasheet SBOS547).
const (
	inaConfig = 0x00
	inaShunt  = 0x01 // signed, 2.5 µV/bit
	inaBus    = 0x02 // 1.25 mV/bit
	inaMfgID  = 0xFE // 0x5449 "TI"
	inaDieID  = 0xFF // 0x226 and a 4-bit revision
	inaMfgTI  = 0x5449
	inaDie226 = 0x226
	shuntLSB  = 2.5e-6
	busLSB    = 1.25e-3
	// Averaging 128 samples, 1.1 ms conversions for bus and shunt,
	// continuous: a reading every ~280 ms that smooths out the amp's
	// audio-rate current ripple.
	inaConfigValue = 0b0100_1001_0010_0111
)

// DefaultINA226Addr is the module's address with A0/A1 open.
const DefaultINA226Addr = 0x40

// DefaultShuntOhms is the module's onboard R002 shunt (§3).
const DefaultShuntOhms = 0.002

// isINA226 checks the chip's ID registers, ignoring the die revision.
func isINA226(mfg, die uint16) bool { return mfg == inaMfgTI && die>>4 == inaDie226 }

func decodeBus(raw uint16) float64 { return float64(raw) * busLSB }

func decodeShunt(raw uint16, ohms float64) float64 {
	return float64(int16(raw)) * shuntLSB / ohms
}

// ErrNoMeter means no INA226 answered.
var ErrNoMeter = errors.New("no INA226 battery monitor found")

// ReadBatteryTemp returns the DS18B20's temperature in °C (§9.5). ok is
// false if no sensor is fitted or the reading is invalid. Only family 28
// (DS18B20) devices count; a 1-Wire bus with no pull-up or sensor lists
// phantom devices.
func ReadBatteryTemp() (celsius float64, ok bool) {
	paths, _ := filepath.Glob("/sys/bus/w1/devices/28-*/temperature")
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if c, ok := parseTemp(string(b)); ok {
			return c, true
		}
	}
	return 0, false
}

func parseTemp(s string) (float64, bool) {
	m, err := strconv.Atoi(strings.TrimSpace(s))
	// 85 °C is the power-on value read before the first conversion;
	// anything outside the sensor's range is a bad read.
	if err != nil || m == 85000 || m < -55000 || m > 125000 {
		return 0, false
	}
	return math.Round(float64(m)/100) / 10, true
}
