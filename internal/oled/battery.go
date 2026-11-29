package oled

// The Portable's battery on the panel: a notice when the charge runs low
// (LOW BATTERY 20%, with what to do about it), and a small battery in the
// track screen's top line for as long as the speaker runs on its battery.
// On the charger the top line stays as it is on every other speaker.

import (
	"strconv"
	"time"
)

// NoticeBattery is the low-battery notice.
const NoticeBattery NoticeKind = "battery"

// batteryNoticeHold is how long the low-battery notice stays. Longer than a
// key's notice: nobody pressed anything, so nobody is looking yet.
const batteryNoticeHold = 6 * time.Second

// BatteryLow: the Portable's charge fell to percent while it runs on its
// battery. Like the identify notice it shows with the notices switched off:
// it is the one message that says the music is about to stop.
func BatteryLow(percent int) Notice {
	n := keyNotice(NoticeBattery, iconBattery, percent, "BATTERY "+strconv.Itoa(percent)+"%", "Plug in the charger", batteryNoticeHold, 3)
	n.Bypass = true
	n.Bar = max(0.001, min(1, float64(percent)/100))
	return n
}

// SetBattery tells the track screen the battery's charge and whether to show
// it (the speaker runs on its battery). Returns at once.
func SetBattery(percent int, show bool) { tracks.setBattery(percent, show) }

func (s *trackScreen) setBattery(percent int, show bool) {
	percent = max(0, min(100, percent))
	s.mu.Lock()
	if s.battOn == show && (s.battPct == percent || !show) {
		s.mu.Unlock()
		return
	}
	s.battOn, s.battPct = show, percent
	holding := s.holding
	s.mu.Unlock()
	if holding {
		select {
		case s.redraw <- struct{}{}:
		default:
		}
	}
}

// The battery in the top line: a body with a terminal on its right, filled
// from the left to the charge. As tall as the small face's capitals.
const (
	battW = 13
	// battGap keeps the battery apart from what stands on its right.
	battGap = 5
)

// batteryIndicator places the battery with its left edge at x on baseline.
func (f *trackFrame) batteryIndicator(percent, x, baseline int) {
	f.batt = true
	f.battPct = percent
	f.battX, f.battY = x, baseline-smoothSmall.capH
}

// batteryIcon paints the top line's battery at x, y (top left): an outline
// battW-2 wide and h tall, a terminal, and the charge inside. A charge above
// zero always shows at least one column, and under 20 % the fill is dimmed to
// the outline's level, so "nearly empty" does not read as a bright bar.
func (c canvas) batteryIcon(x, y, h, percent, lvl int) {
	const bodyW = battW - 2
	c.outline(x, y, bodyW, h, lvl)
	c.fill(x+bodyW, y+h/2-1, 2, 3, lvl)
	inner := bodyW - 4
	w := (inner*percent + 50) / 100
	if percent > 0 && w == 0 {
		w = 1
	}
	c.fill(x+2, y+2, w, h-4, lvl)
}

// bigBattery is the low-battery notice's symbol: a battery filling the icon
// box with a short bar at its left end.
func (c canvas) bigBattery() {
	const x, y, w, h = iconX + 1, iconY + 8, 27, 16
	for o := 0; o < 2; o++ {
		c.outline(x+o, y+o, w-2*o, h-2*o, 15)
	}
	c.fill(x+w, y+5, 3, 6, 15)
	c.fill(x+4, y+4, 4, h-8, 15)
}
