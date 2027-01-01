package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/alarm"
)

type stuckCase struct {
	uptime    time.Duration
	standby   bool
	stateErr  error
	last      time.Time // zero: no stamp
	stampErr  error
	hold      string
	rebootErr error
}

func runStuckRestart(c stuckCase) (started bool, stamped, reboots int) {
	now := time.Date(2026, 11, 8, 22, 0, 0, 0, time.UTC)
	r := stuckDisplayRestart{
		uptime:    func() time.Duration { return c.uptime },
		inStandby: func(context.Context) (bool, error) { return c.standby, c.stateErr },
		hold:      func(time.Time) string { return c.hold },
		lastAt:    func() (time.Time, bool) { return c.last, !c.last.IsZero() },
		stamp: func(time.Time) error {
			stamped++
			return c.stampErr
		},
		reboot: func() error {
			reboots++
			return c.rebootErr
		},
		now:    func() time.Time { return now },
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return r.run(context.Background()), stamped, reboots
}

// #841 / #1784: a speaker whose display stopped drawing gets one restart
// while it sleeps, never a loop and never under someone's hands.
func TestStuckDisplayRestartRules(t *testing.T) {
	now := time.Date(2026, 11, 8, 22, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		c       stuckCase
		started bool
		stamped int
		reboots int
	}{
		{"sleeping, up for hours, never restarted", stuckCase{uptime: 51 * time.Hour, standby: true}, true, 1, 1},
		{"restarted for this 25 h ago", stuckCase{uptime: 3 * time.Hour, standby: true, last: now.Add(-25 * time.Hour)}, true, 1, 1},
		{"uptime unreadable", stuckCase{uptime: -1, standby: true}, true, 1, 1},
		{"booted ten minutes ago", stuckCase{uptime: 10 * time.Minute, standby: true}, false, 0, 0},
		{"restarted for this 3 h ago", stuckCase{uptime: 3 * time.Hour, standby: true, last: now.Add(-3 * time.Hour)}, false, 0, 0},
		{"stamp from a clock that ran ahead", stuckCase{uptime: 3 * time.Hour, standby: true, last: now.Add(5 * time.Hour)}, false, 0, 0},
		{"playing again", stuckCase{uptime: 3 * time.Hour, standby: false}, false, 0, 0},
		{"state unreadable", stuckCase{uptime: 3 * time.Hour, stateErr: errors.New("timeout")}, false, 0, 0},
		{"stamp cannot be written", stuckCase{uptime: 3 * time.Hour, standby: true, stampErr: errors.New("read-only")}, false, 1, 0},
		{"an alarm is about to ring", stuckCase{uptime: 51 * time.Hour, standby: true, hold: "an alarm is about to ring"}, false, 0, 0},
		{"reboot fails", stuckCase{uptime: 3 * time.Hour, standby: true, rebootErr: errors.New("no reboot")}, false, 1, 1},
	}
	for _, tc := range cases {
		started, stamped, reboots := runStuckRestart(tc.c)
		if started != tc.started || stamped != tc.stamped || reboots != tc.reboots {
			t.Errorf("%s: started=%v stamped=%d reboots=%d; want %v %d %d",
				tc.name, started, stamped, reboots, tc.started, tc.stamped, tc.reboots)
		}
	}
}

func TestStuckDisplayStampRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "display-restart-at")
	if _, ok := readStuckDisplayStamp(path); ok {
		t.Fatal("no file must read as no stamp")
	}
	at := time.Unix(1794161817, 0)
	if err := writeStuckDisplayStamp(path, at); err != nil {
		t.Fatal(err)
	}
	got, ok := readStuckDisplayStamp(path)
	if !ok || !got.Equal(at) {
		t.Fatalf("read back %v %v, want %v", got, ok, at)
	}
}

// A restart must not cost an alarm or cut off an update.
func TestStuckDisplayHold(t *testing.T) {
	now := time.Date(2027, 1, 1, 3, 41, 0, 0, time.UTC)
	none := func(time.Duration) bool { return false }
	withAlarm := func(hour, minute int, enabled bool) *alarm.Store {
		s := alarm.New()
		doc := alarm.Document{Zone: "UTC", Alarms: []alarm.Alarm{{ID: "a", Enabled: enabled, Hour: hour, Minute: minute, Slot: 1, Days: []int{0, 1, 2, 3, 4, 5, 6}}}}
		if err := s.Set(doc); err != nil {
			t.Fatal(err)
		}
		return s
	}
	cases := []struct {
		name   string
		alarms *alarm.Store
		upload func(time.Duration) bool
		hold   bool
	}{
		{"nothing in the way", alarm.New(), none, false},
		{"no alarm store", nil, none, false},
		{"alarm in 9 minutes", withAlarm(3, 50, true), none, true},
		{"alarm in 9 minutes, switched off", withAlarm(3, 50, false), none, false},
		{"alarm in three hours", withAlarm(6, 45, true), none, false},
		{"upload running or just done", alarm.New(), func(d time.Duration) bool { return d == stuckDisplayUploadGap }, true},
	}
	for _, c := range cases {
		if got := stuckDisplayHold(c.alarms, c.upload, now); (got != "") != c.hold {
			t.Errorf("%s: hold = %q, want a reason: %v", c.name, got, c.hold)
		}
	}
}
