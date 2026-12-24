package main

import (
	"context"
	"strings"
	"time"
)

// A speaker that hangs in its start after an install's restart stays hung
// until it has been without power for hours, so the next attempt often comes
// days later, from an app that was restarted in between. The app's own log
// starts over with the app and no longer shows the restart, and the owner was
// sent after the firewall and a guest network for a speaker that answered
// every ping (SoundTouch 20, mail 2026-12-24: hung since the install of
// 2026-12-17). The update journal survives the app, so it is asked as well.

// journalRestartCodes are the failure codes an install only ends with after
// STR restarted the speaker.
var journalRestartCodes = []string{
	"code=agent-not-up",
	"code=restarting-after-unlock",
	"code=not-back-after-restart",
}

// journalRestartPending reports whether the update journal's last word about
// host is an install whose restart the speaker did not come back from.
func journalRestartPending(history, host string) bool {
	pending := false
	for _, line := range strings.Split(history, "\n") {
		if !lineIsAboutHost(line, host) {
			continue
		}
		switch {
		case containsAny(line, journalRestartCodes):
			pending = true
		case containsAny(line, backMarkers), strings.Contains(line, "upload ok via"):
			pending = false
		}
	}
	return pending
}

// hungSinceInstallRestart is journalRestartPending for a speaker that answered
// on no port just now. Only with a ping reply: that is the sign of a speaker
// that has power and Wi-Fi and never finished starting, while a silent address
// after days may as well be a speaker that was unplugged or moved.
func (a *App) hungSinceInstallRestart(host string) bool {
	if !journalRestartPending(a.otaHistoryTail(host, 25), host) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ran, alive := pingHost(ctx, host)
	return ran && alive
}
