// Package battery reads the SoundTouch Portable's battery.
//
// The Portable carries a smart battery (SBS, the standard register set) on
// I2C bus 0 at address 0x0b. Bose's own BatteryMonitor reads it, but on a
// speaker without the Bose cloud that process hangs at start
// (cmd/agent/boseapp_recovery.go), so the firmware's /powerManagement answers
// a fixed 50 % whatever the battery holds (measured 2026-11-29: 50 % there,
// 95 % in the battery). STR therefore asks the battery itself.
//
// Reading is all this package does: no register is ever written, the charger
// is not touched. One read is six two-byte transfers.
package battery

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// SBS registers STR reads (Smart Battery Data Specification 1.1).
const (
	regTemperature     = 0x08 // 0.1 K
	regVoltage         = 0x09 // mV
	regCurrent         = 0x0a // mA, signed: above 0 charging, below 0 discharging
	regRelativeCharge  = 0x0d // percent of the full capacity
	regRunTimeToEmpty  = 0x12 // minutes, 0xffff when not discharging
	regBatteryStatus   = 0x16
	statusFullyCharged = 0x0020
	noRunTime          = 0xffff
)

// ErrUnsupported is returned on a speaker without a battery STR can read.
var ErrUnsupported = errors.New("battery: this speaker has no battery STR can read")

// ErrNoAnswer matches (errors.Is) a read the battery did not acknowledge at
// all: the bus reached its address and nobody answered (the kernel's
// EREMOTEIO or ENXIO). That is the signature of a battery pack whose gauge is
// dead or cut off, as opposed to a busy or garbled bus (EIO, EAGAIN, a
// timeout), which says nothing about the pack. The speaker-fault rule
// (internal/webui/speakerfaults.go) counts only these.
var ErrNoAnswer = errors.New("battery: no answer")

// noAnswerError is a read the battery did not acknowledge. Its text is the
// plain transfer error ("battery: read register 0x0d: remote I/O error"),
// unchanged, so the agent log reads as it always did.
type noAnswerError struct {
	reg   byte
	cause error
}

func (e *noAnswerError) Error() string {
	return fmt.Sprintf("battery: read register 0x%02x: %v", e.reg, e.cause)
}

func (e *noAnswerError) Unwrap() error { return e.cause }

func (e *noAnswerError) Is(target error) bool { return target == ErrNoAnswer }

// NoAnswer wraps cause as a read of register reg that the battery did not
// acknowledge. Exported for the bus code and for tests that fake the bus.
func NoAnswer(reg byte, cause error) error { return &noAnswerError{reg: reg, cause: cause} }

// Reading is one look at the battery.
type Reading struct {
	// Percent is the charge, 0..100.
	Percent int `json:"percent"`
	// OnBattery is true while the speaker draws from the battery, judged by
	// the direction of the current: it needs no knowledge of the charger pin.
	OnBattery bool `json:"onBattery"`
	// Charging is true while current flows into the battery.
	Charging bool `json:"charging"`
	// Full is the battery's own "fully charged" flag.
	Full bool `json:"full"`
	// MinutesLeft is the battery's own estimate at the present draw, 0 when
	// it gives none (on mains, or right after unplugging).
	MinutesLeft int `json:"minutesLeft,omitempty"`
	VoltageMV   int `json:"voltageMv"`
	CurrentMA   int `json:"currentMa"`
	// TempC is the pack temperature in degrees Celsius.
	TempC float64 `json:"tempC"`
	// Status is the raw SBS BatteryStatus word, for the diagnostic file.
	Status int       `json:"status"`
	At     time.Time `json:"at"`
}

// State names the reading in one word: "battery", "charging" or "mains".
func (r Reading) State() string {
	switch {
	case r.OnBattery:
		return "battery"
	case r.Charging:
		return "charging"
	}
	return "mains"
}

// words is what a read needs from the bus: one 16-bit register.
type words func(reg byte) (uint16, error)

// decode builds a Reading from the registers.
func decode(read words, now time.Time) (Reading, error) {
	var r Reading
	pct, err := read(regRelativeCharge)
	if err != nil {
		return r, err
	}
	if pct > 100 {
		return r, errors.New("battery: the charge register holds nonsense")
	}
	cur, err := read(regCurrent)
	if err != nil {
		return r, err
	}
	volt, err := read(regVoltage)
	if err != nil {
		return r, err
	}
	// The rest decorates the reading; a failed transfer there leaves a zero.
	status, _ := read(regBatteryStatus)
	temp, _ := read(regTemperature)
	left, errLeft := read(regRunTimeToEmpty)

	r.Percent = int(pct)
	r.CurrentMA = int(int16(cur))
	r.VoltageMV = int(volt)
	r.Status = int(status)
	r.OnBattery = r.CurrentMA < 0
	r.Charging = r.CurrentMA > 0
	r.Full = status&statusFullyCharged != 0
	if temp > 0 {
		r.TempC = float64(int(temp)-2732) / 10
	}
	if errLeft == nil && left != noRunTime && r.OnBattery {
		r.MinutesLeft = int(left)
	}
	r.At = now
	return r, nil
}

// variantPath is where the firmware names the chassis. A var for tests.
var variantPath = "/proc/variant"

// busPath is the I2C bus the battery sits on. A var for tests.
var busPath = "/dev/i2c-0"

// Supported reports whether this speaker is a Portable whose battery bus is
// there. Decided once: the chassis does not change while the agent runs.
var Supported = sync.OnceValue(func() bool {
	b, err := os.ReadFile(variantPath)
	if err != nil || !strings.EqualFold(strings.TrimSpace(string(b)), "taigan") {
		return false
	}
	_, err = os.Stat(busPath)
	return err == nil
})

// Read asks the battery. ErrUnsupported on every speaker but the Portable.
func Read() (Reading, error) {
	if !Supported() {
		return Reading{}, ErrUnsupported
	}
	return readBus(time.Now())
}
