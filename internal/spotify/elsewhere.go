package spotify

import (
	"context"
	"time"
)

// elsewhereBudget bounds the whole question of Elsewhere.
var elsewhereBudget = 5 * time.Second

// Elsewhere says whether the account the engine is logged in as plays on
// another device right now: what a start asks itself (busyaccount.go), for a
// caller that wants to know before it starts anything. No account, device name
// or song: those are somebody's private matter.
type Elsewhere struct {
	// Known is false when the speaker cannot tell (Why says why); the other
	// fields then mean nothing.
	Known bool
	Why   string
	// Playing: another device plays the account now. Paused is not playing.
	Playing bool
	// DeviceType is that device's type as Spotify names it ("smartphone").
	DeviceType string
	// STRSpeaker: that device is one of STR's speakers. STRSpeakerKnown is
	// false when a speaker that did not answer could be the one.
	STRSpeaker, STRSpeakerKnown bool
}

// Why Elsewhere cannot tell, beside whyNoCluster.
const whyNotLoggedIn = "not-logged-in"

// Elsewhere reads only: the engine's own Connect cluster and, when a speaker is
// the device that plays, the other STR speakers. Nothing is asked of Spotify
// and nothing changes.
func (m *Manager) Elsewhere(ctx context.Context) Elsewhere {
	ctx, cancel := context.WithTimeout(ctx, elsewhereBudget)
	defer cancel()
	account := m.currentUsername(ctx)
	if account == "" {
		return Elsewhere{Why: whyNotLoggedIn}
	}
	ans, ok := m.clusterBusy(ctx)
	if !ok {
		return Elsewhere{Why: whyNoCluster}
	}
	out := Elsewhere{Known: true, Playing: ans.verdict == busyYes, DeviceType: ans.deviceType, STRSpeakerKnown: true}
	// STR's engines register as "speaker" (config.go): no other device is one.
	if out.Playing && ans.deviceType == "speaker" {
		seen := m.newSpeakersLook(speakersPressTimeout).get(ctx)
		out.STRSpeaker = seen.playing[accountKey(account)]
		out.STRSpeakerKnown = out.STRSpeaker || seen.answered == seen.asked
	}
	return out
}
