package webui

import (
	"regexp"
	"strings"
	"testing"
)

// The phone page offers the display switches the desktop app has under Speaker
// settings, Sound & display (#1309, #1123), against the same agent endpoints.
func TestPhoneRemoteDisplayCardUsesTheAgentEndpoints(t *testing.T) {
	if !strings.Contains(indexHTML, `id="dispCard" hidden`) {
		t.Fatal("the display card is gone, or it no longer starts hidden (a speaker without a display must never show it)")
	}
	for _, path := range []string{"/api/box/display-track", "/api/box/display-clock",
		"/api/box/display-messages", "/api/box/display-notices", "/api/box/display-splash"} {
		if !strings.Contains(indexHTML, "'"+path+"'") {
			t.Errorf("the display card no longer talks to %s", path)
		}
	}
	for _, kind := range []string{"track", "clock", "messages", "notices", "splash"} {
		if !strings.Contains(indexHTML, `data-ds="`+kind+`"`) {
			t.Errorf("no switch for %s on the display card", kind)
		}
	}
}

// Each row shows only where the speaker says it can do it, and the track row
// only on a panel STR draws on itself: elsewhere every title change re-buffers
// the stream, and the desktop app warns before switching that on.
func TestPhoneRemoteDisplayRowsFollowWhatTheSpeakerCanDo(t *testing.T) {
	for _, want := range []string{
		"dt.onPanel === true",
		"dc.supported === true",
		"dm.hasDisplay === true",
		"dn.supported === true",
		"dsp.supported === true",
		"card.hidden = !any",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("display card: %q is gone", want)
		}
	}
	if !strings.Contains(indexHTML, "if (name === 'More') loadDisplayCard();") {
		t.Error("the display card is not re-read when the More tab opens")
	}
}

func TestPhoneRemoteLocalesCarryTheDisplayKeys(t *testing.T) {
	bundles := strings.Count(indexHTML, "now:\"")
	if bundles == 0 {
		t.Fatal("could not find any locale bundle in indexHTML")
	}
	for _, key := range []string{"dsHead", "dsSum", "dsTrack", "dsArtist", "dsTitle", "dsBoth",
		"dsClock", "dsMsg", "dsNotices", "dsSplash", "dsSaved", "dsFail", "dsAlways", "dsBrief"} {
		got := len(regexp.MustCompile(`[{,]`+key+`:"`).FindAllString(indexHTML, -1))
		if got != bundles {
			t.Errorf("%s: %d locale bundles but %d keys", key, bundles, got)
		}
	}
}

// The phone page sets the start volume the desktop app has under Speaker
// settings (#1869), against the same endpoint, and writes it once when the
// slider is let go: every write lands on the speaker's flash.
func TestPhoneRemoteStartVolumeCard(t *testing.T) {
	for _, want := range []string{
		`id="svCard" hidden`,
		`id="startVol" min="0" max="100"`,
		"api('/api/box/start-volume')",
		"api('/api/box/start-volume', 'POST', { volume: v })",
		"if (!r || r.supported !== true) return;",
		// Touch and mouse save through the scroll guard on release (#2066),
		// the keyboard through 'change'.
		"scrollSafeSlider(sl, saveStartVol, svPaint, { settings: true });",
		"sl.addEventListener('change', function(){ if (!sliderJustTouched(sl)) saveStartVol(sl.value); });",
		"['nameCard', 'bassCard', 'identCard', 'svCard', 'mvCard', 'dispCard', 'rsCard']",
		"if (name === 'More') loadStartVol();",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("start volume card: %q is gone", want)
		}
	}
	if strings.Contains(indexHTML, "addEventListener('input', function(){ saveStartVol") {
		t.Error("the start volume is written while the slider is dragged")
	}
	bundles := strings.Count(indexHTML, "now:\"")
	for _, key := range []string{"svHead", "svSum", "svOff"} {
		got := len(regexp.MustCompile(`[{,]`+key+`:"`).FindAllString(indexHTML, -1))
		if got != bundles {
			t.Errorf("%s: %d locale bundles but %d keys", key, bundles, got)
		}
	}
}

// The phone page sets the max volume the desktop app has under Sound (#2783).
// Off is the loud end, and the page's own volume slider stops at the ceiling.
func TestPhoneRemoteMaxVolumeCard(t *testing.T) {
	for _, want := range []string{
		`id="mvCard" hidden`,
		`id="maxVol" min="1" max="100"`,
		"api('/api/box/max-volume', 'POST', { volume: v })",
		"scrollSafeSlider(sl, saveMaxVol, mvPaint, { settings: true });",
		"if (name === 'More') loadMaxVol();",
		"v = belowMaxVol(v);",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("max volume card: %q is gone", want)
		}
	}
	bundles := strings.Count(indexHTML, "now:\"")
	for _, key := range []string{"mvHead", "mvSum"} {
		if got := len(regexp.MustCompile(`[{,]`+key+`:"`).FindAllString(indexHTML, -1)); got != bundles {
			t.Errorf("%s: %d locale bundles but %d keys", key, bundles, got)
		}
	}
}

// The track row offers its third choice (#2230): the song only 10 s after
// each change. The row shows with the mode row and only where the agent
// answers brief, and a save carries it then.
func TestPhoneRemoteDisplayTrackBriefChoice(t *testing.T) {
	for _, want := range []string{
		`id="dsBriefRow" hidden`,
		`data-dsbrief="0"`,
		`data-dsbrief="1"`,
		"dsBrief = dt && typeof dt.brief === 'boolean' ? dt.brief : null;",
		"if (brow) brow.hidden = !on || dsBrief === null;",
		"if (kind === 'track' && dsBrief !== null) body.brief = dsBrief;",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("display brief choice: %q is gone", want)
		}
	}
}
