package main

import (
	"errors"
	"strings"
	"testing"
)

func TestManualAddHostKeepsOnlyTheHost(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.27":                    "192.0.2.27",
		"  192.0.2.27  ":                "192.0.2.27",
		"192.0.2.27:8888":               "192.0.2.27", // #2671 typed the agent port
		"192.0.2.27:17008":              "192.0.2.27",
		"http://192.0.2.27:8888/":       "192.0.2.27",
		"http://192.0.2.27:8090/info":   "192.0.2.27",
		"https://192.0.2.27":            "192.0.2.27",
		"ALH-SoundTouch10.fritz.box":    "ALH-SoundTouch10.fritz.box",
		"ALH-SoundTouch10.fritz.box:80": "ALH-SoundTouch10.fritz.box",
		"[2001:db8::1]:8888":            "2001:db8::1",
		"":                              "",
	} {
		if got := manualAddHost(in); got != want {
			t.Errorf("manualAddHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestManualAddNamesTheMacPermissionForATypedAddress(t *testing.T) {
	en0 := []localIface{{Name: "en0", CIDR: testPCAddr + "/24", Up: true}}
	mac := pcRoutes{OS: "darwin", SpeakerSrc: testPCAddr, DefaultSrc: testPCAddr}
	// The #2671 error, word for word apart from the address.
	noRoute := errors.New(`Get "http://192.0.2.34:8090/info": dial tcp 192.0.2.34:8090: connect: no route to host`)

	// Discovery never saw the speaker (the permission blocks that too), so
	// nothing vouches for it but the owner's typing: that is enough here.
	if adv := manualAddAdvice(testSpeaker, noRoute, en0, mac, pcEvidence{}); adv != macLocalNetworkAdvice {
		t.Fatalf("a typed address on a Mac with no route inside its own network: want the Local Network advice, got %q", adv)
	}
	// Another speaker answering this app rules the permission out.
	if adv := manualAddAdvice(testSpeaker, noRoute, en0, mac, pcEvidence{OtherAnswered: true}); adv != "" {
		t.Errorf("another speaker answered: not the permission, got %q", adv)
	}
	// An address outside the Mac's networks is a routing question.
	if adv := manualAddAdvice("198.51.100.7", errors.New("dial tcp 198.51.100.7:8090: connect: no route to host"), en0, mac, pcEvidence{}); adv != "" {
		t.Errorf("an address in another network is not the permission, got %q", adv)
	}
	// A timeout is a speaker that did not answer.
	if adv := manualAddAdvice(testSpeaker, errors.New("dial tcp 192.0.2.34:8090: i/o timeout"), en0, mac, pcEvidence{}); adv != "" {
		t.Errorf("a timeout is not the permission, got %q", adv)
	}
	// Not a Mac.
	win := mac
	win.OS = "windows"
	if adv := manualAddAdvice(testSpeaker, noRoute, en0, win, pcEvidence{}); adv != "" {
		t.Errorf("the permission exists only on macOS, got %q", adv)
	}
	if adv := manualAddAdvice(testSpeaker, nil, en0, mac, pcEvidence{}); adv != "" {
		t.Errorf("no error, no advice, got %q", adv)
	}
}

// The frontend recognises the Mac advice by these words (manualipmsg.js
// MAC_PERMISSION_MARK) to show it in the owner's language.
func TestMacLocalNetworkAdviceCarriesTheFrontendMark(t *testing.T) {
	const mark = "Local Network permission"
	if !strings.Contains(macLocalNetworkAdvice, mark) {
		t.Fatalf("macLocalNetworkAdvice lost %q; manualipmsg.js matches on it", mark)
	}
}
