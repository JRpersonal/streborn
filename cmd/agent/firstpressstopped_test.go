package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// The rescue presses the key 1.5 s after the failure. A stop or a switch-off in
// the app since the press means nobody wants the station any more.
func TestTheRescueStandsDownAfterAStop(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ stopped, off, press bool }{
		"stopped in the app":      {stopped: true},
		"switched off in the app": {off: true},
		"nothing since":           {press: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var log bytes.Buffer
			press := time.Now()
			since := func(yes bool) func(time.Time) bool {
				return func(at time.Time) bool { return yes && at.Equal(press) }
			}
			h := &presetWsHandler{
				logger:           slog.New(slog.NewTextHandler(&log, nil)),
				boxHost:          "127.0.0.1:1", // refuses, which is logged
				appStoppedSince:  since(c.stopped),
				switchedOffSince: since(c.off),
			}
			h.firstPress.noteNativeActivation(2, press)
			h.rescueFirstPress(2, "")
			if pressed := strings.Contains(log.String(), "refused the second press"); pressed != c.press {
				t.Errorf("pressed=%v, want %v; log: %s", pressed, c.press, log.String())
			}
		})
	}
}
