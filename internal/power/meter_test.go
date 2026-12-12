package power

import (
	"math"
	"testing"
)

func TestDecode(t *testing.T) {
	// 13.2 V = 10560 × 1.25 mV.
	if v := decodeBus(10560); math.Abs(v-13.2) > 1e-9 {
		t.Errorf("bus %v", v)
	}
	// 5 A through 2 mΩ = 10 mV = 4000 × 2.5 µV; charging reads negative.
	if a := decodeShunt(4000, 0.002); math.Abs(a-5) > 1e-9 {
		t.Errorf("shunt %v", a)
	}
	if a := decodeShunt(uint16(0x10000-2800), 0.002); math.Abs(a+3.5) > 1e-9 {
		t.Errorf("negative shunt %v", a)
	}
}

func TestIsINA226(t *testing.T) {
	for _, die := range []uint16{0x2260, 0x2261} {
		if !isINA226(0x5449, die) {
			t.Errorf("die %04x rejected", die)
		}
	}
	if isINA226(0x5449, 0x2270) || isINA226(0xffff, 0xffff) || isINA226(0, 0) {
		t.Error("another chip accepted")
	}
}

func TestParseTemp(t *testing.T) {
	for in, want := range map[string]float64{"21437\n": 21.4, "-1250": -1.3, "0": 0} {
		if got, ok := parseTemp(in); !ok || got != want {
			t.Errorf("%q → %v %v, want %v", in, got, ok, want)
		}
	}
	for _, bad := range []string{"85000", "", "x", "130000"} {
		if _, ok := parseTemp(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}
