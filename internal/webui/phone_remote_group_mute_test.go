package webui

import (
	"regexp"
	"strings"
	"testing"
)

// The phone remote's mute next to the group slider mutes every speaker of the
// group; one speaker inside the group is muted only with the mute in its own
// row of the per-speaker list (#2113).
func TestPhoneRemoteGroupMute(t *testing.T) {
	tm := phoneFn(t, "function toggleMute()")
	if !strings.Contains(tm, "if (groupMuteScope()) { setGroupMute(!shownMuted()); return; }") {
		t.Error("the mute next to the group slider must act on the whole group")
	}
	if !strings.Contains(phoneFn(t, "async function setGroupMute(want)"), "api('/api/box/zone/mute', 'POST', { muted: want })") {
		t.Error("setGroupMute must ask the agent for a definite state of every speaker")
	}
	if !strings.Contains(phoneFn(t, "function groupMuteScope()"), "volScope !== 'one'") {
		t.Error("the group's mute belongs to the group and pair scopes, not to this speaker's own slider")
	}
	// This speaker's own flag must not paint over the group's state.
	if !strings.Contains(phoneFn(t, "function statusMute(h)"), "if (groupMuteScope()) return;") {
		t.Error("the status header (this speaker's flag) repaints the group's button")
	}
	if !strings.Contains(phoneFn(t, "async function loadSettings()"), "!groupMuteScope()) renderMute(s.volume.muted)") {
		t.Error("loadSettings repaints the group's button with this speaker's flag")
	}
	if !strings.Contains(phoneFn(t, "function liftMuteForVolume()"), "if (groupMuteScope()) setGroupMute(false);") {
		t.Error("moving the group slider must lift the group's mute, not only this speaker's")
	}

	// One speaker: the button in its own row, and only that speaker.
	line := jsFunc(t, "memberSlideLine")
	if !strings.Contains(line, "memberMute(m.ip, !memberShownMuted(m))") {
		t.Error("every member row needs its own mute")
	}
	if !strings.Contains(phoneFn(t, "async function memberMute(ip, want)"), "api('/api/box/zone/mute', 'POST', { ip: ip, muted: want })") {
		t.Error("a member's mute must name that member")
	}
	if !strings.Contains(jsFunc(t, "paintMemberLevels"), "if (r.mute) paintMemberMute(r.mute, m);") {
		t.Error("the member rows' mute buttons must follow the zone poll")
	}
}

func TestPhoneRemoteLocalesCarryTheGroupMuteKeys(t *testing.T) {
	bundles := strings.Count(indexHTML, "now:\"")
	for _, key := range []string{"memMuteAria", "memUnmuteAria", "grpMuteAria", "grpUnmuteAria"} {
		if got := len(regexp.MustCompile(key+`:"`).FindAllString(indexHTML, -1)); got != bundles {
			t.Errorf("%s: %d locale bundles but %d keys", key, bundles, got)
		}
	}
	for _, key := range []string{"memMuteAria", "memUnmuteAria"} {
		if got := len(regexp.MustCompile(key+`:"[^"]*\{\{name\}\}[^"]*"`).FindAllString(indexHTML, -1)); got != bundles {
			t.Errorf("%s: every locale must name the speaker with {{name}}, %d of %d do", key, got, bundles)
		}
	}
}
