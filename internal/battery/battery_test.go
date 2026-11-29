package battery

import (
	"errors"
	"testing"
	"time"
)

func regs(m map[byte]uint16) words {
	return func(reg byte) (uint16, error) {
		v, ok := m[reg]
		if !ok {
			return 0, errors.New("no such register")
		}
		return v, nil
	}
}

// The values a Portable on its charger answered on 2026-11-29.
func TestDecodeOnMainsFull(t *testing.T) {
	r, err := decode(regs(map[byte]uint16{
		regTemperature: 0x0b84, regVoltage: 0x2fc9, regCurrent: 0, regRelativeCharge: 0x5f,
		regRunTimeToEmpty: 0xffff, regBatteryStatus: 0x40e0,
	}), time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	if r.Percent != 95 || r.OnBattery || r.Charging || !r.Full || r.MinutesLeft != 0 {
		t.Fatalf("reading = %+v", r)
	}
	if r.VoltageMV != 12233 || r.TempC < 21.5 || r.TempC > 21.7 {
		t.Fatalf("voltage/temperature = %d mV, %.1f C", r.VoltageMV, r.TempC)
	}
	if r.State() != "mains" {
		t.Fatalf("state = %q", r.State())
	}
}

func TestDecodeDischarging(t *testing.T) {
	r, err := decode(regs(map[byte]uint16{
		regTemperature: 2982, regVoltage: 10900, regCurrent: 0xfe0c, regRelativeCharge: 18,
		regRunTimeToEmpty: 47, regBatteryStatus: 0x00c0,
	}), time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !r.OnBattery || r.Charging || r.CurrentMA != -500 || r.MinutesLeft != 47 || r.State() != "battery" {
		t.Fatalf("reading = %+v", r)
	}
}

func TestDecodeCharging(t *testing.T) {
	r, err := decode(regs(map[byte]uint16{
		regVoltage: 12000, regCurrent: 800, regRelativeCharge: 40, regRunTimeToEmpty: 0xffff,
	}), time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	if r.OnBattery || !r.Charging || r.State() != "charging" || r.MinutesLeft != 0 {
		t.Fatalf("reading = %+v", r)
	}
}

// A bus that answers 0xffff everywhere (no battery fitted) is not 65535 %.
func TestDecodeRefusesNonsense(t *testing.T) {
	if _, err := decode(func(byte) (uint16, error) { return 0xffff, nil }, time.Unix(1, 0)); err == nil {
		t.Fatal("a charge above 100 must be refused")
	}
	if _, err := decode(regs(map[byte]uint16{}), time.Unix(1, 0)); err == nil {
		t.Fatal("a failed transfer must be an error")
	}
}
