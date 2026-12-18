package webui

// consoleinput.go: a home theater console's own input, the TV.
//
// On a CineMate the speaker STR runs on is the SoundTouch adapter wired to the
// console, not the console itself. When the television comes on, the console
// plays its own input and the adapter reports that as source LOCAL, with no
// sourceAccount. When STR starts a station, the console switches over to the
// adapter (LOCAL -> LOCAL_INTERNET_RADIO in the bus log of #2591).
//
// Two things follow from that, both reported by a CineMate 120 owner on
// 2026-12-18 (#2591):
//
//   - The adapter's /sources does not list LOCAL at all. A CineMate 130's list
//     (#577, 2026-08-10) carries Bluetooth, the services and STR's own sources
//     and nothing else, and the 120 had not even Bluetooth, so the phone
//     page's Input card, built from that list, did not appear and the TV could
//     only be had back with the Bose remote. The agent therefore adds the
//     console input itself (addConsoleInput) on a model known to be such a
//     console, or on any speaker it has seen play LOCAL, and accepts LOCAL for
//     the /select of that speaker.
//   - Stop left the console on the adapter's silent, stopped source while the
//     television kept running. STR now remembers the input it took the
//     speaker away from and hands it back on Stop (consolestop.go). Only
//     on Stop: the power button keeps putting the speaker into standby.
//
// The input names are the firmware's own: LOCAL on a CineMate, PRODUCT with
// the socket in sourceAccount on a soundbar. Neither is ever taken from a
// client; the remembered one comes from the speaker's own bus frames.

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// consoleInputBackTTL bounds how long the input STR took over is handed back
// on Stop. An evening of radio is covered; a station left running since the
// day before, long after the television went off, is not.
const consoleInputBackTTL = 6 * time.Hour

// consoleInputViaInvalid is how long after leaving an input the speaker may
// sit on INVALID_SOURCE on its way to STR's source and the input still counts
// as the one STR took over.
const consoleInputViaInvalid = 10 * time.Second

// consoleInput is one input the speaker played, as its bus frames named it.
type consoleInput struct {
	source, account string
	at              time.Time
}

func (c consoleInput) set() bool { return c.source != "" }

// consoleInputState is the per-speaker memory. Zero value ready.
type consoleInputState struct {
	mu sync.Mutex
	// localSeen: the speaker reported LOCAL as its live source since the
	// agent started, so it has that input whatever /sources says.
	localSeen bool
	// left is the input the speaker left most recently, for a takeover that
	// passes through INVALID_SOURCE.
	left consoleInput
	// back is the input STR's playback took the speaker away from, handed
	// back on Stop.
	back consoleInput

	// Test seams; nil means the real speaker.
	selectFn func(ctx context.Context, item string) error
	keyFn    func(ctx context.Context, key string) error
	// verifyEvery/verifyFor shrink the wait for the switch in tests.
	verifyEvery, verifyFor time.Duration
}

// isConsoleInputSource reports whether src is a console's own input: what a
// CineMate plays when the television is on (LOCAL) and a soundbar's sockets
// (PRODUCT, the socket in sourceAccount).
func isConsoleInputSource(src string) bool {
	return src == "LOCAL" || src == "PRODUCT"
}

// isSTRPlaySource reports whether src is a source STR's own playback runs on:
// its UPnP stream, a native station, a library item the speaker fetches.
func isSTRPlaySource(src string) bool {
	switch src {
	case "UPNP", "LOCAL_INTERNET_RADIO", "STORED_MUSIC":
		return true
	}
	return false
}

// consoleModelRE matches the home theater consoles whose SoundTouch adapter
// calls the television LOCAL: the CineMate range, also sold as SoundTouch 120,
// 130 and 220, and the SoundTouch 520 that shares the CineMate 520's chassis.
var consoleModelRE = regexp.MustCompile(`cinemate|\bsoundtouch (120|130|220|520)\b`)

// isConsoleModel reports whether the speaker's /info type names such a console.
// A CineMate 120 reports "Cinemate" (2026-09-12 bundle).
func isConsoleModel(model string) bool {
	return consoleModelRE.MatchString(strings.ToLower(model))
}

// NoteBoxSourceLeft follows every source change of the speaker, with the
// sourceAccount of the source it left. Called on the gabbo read loop: it only
// records, never blocks.
func (s *Server) NoteBoxSourceLeft(from, fromAccount, to string) {
	s.consoleIn.note(from, fromAccount, to, time.Now())
}

// note is NoteBoxSourceLeft's bookkeeping.
func (c *consoleInputState) note(from, fromAccount, to string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if from == "LOCAL" || to == "LOCAL" {
		c.localSeen = true
	}
	if isConsoleInputSource(from) {
		c.left = consoleInput{source: from, account: fromAccount, at: now}
	}
	switch {
	case isSTRPlaySource(to) && isConsoleInputSource(from):
		// STR's playback took the speaker away from the input.
		c.back = c.left
	case isSTRPlaySource(to) && from == "INVALID_SOURCE" && c.left.set() &&
		now.Sub(c.left.at) < consoleInputViaInvalid:
		// The same, by way of a moment without a source.
		c.back = consoleInput{source: c.left.source, account: c.left.account, at: now}
	case isSTRPlaySource(to), to == "INVALID_SOURCE":
		// STR's playback moving between its own sources, or a moment
		// without one: whatever it took over stays remembered.
	default:
		// Standby, another source the listener picked, or the input
		// itself again: nothing is to be handed back any more.
		c.back = consoleInput{}
	}
}

// localWasSeen reports whether the speaker played LOCAL since the agent started.
func (c *consoleInputState) localWasSeen() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.localSeen
}

// addConsoleInput puts the console's own input into the speaker's source list
// when the speaker has one and leaves it out, and marks it as the TV. Only a
// list the speaker actually answered is touched: an empty one means /sources
// could not be read, and the callers have their own fallback for that.
//
// Never on a Wave: its LOCAL is the Wave's own CD and radio, out of the
// pedestal's reach (#1322), and certainly not a television.
func (s *Server) addConsoleInput(st *boxapi.Settings) {
	if st == nil || len(st.Sources) == 0 {
		return
	}
	model := st.Info.Type
	console := isConsoleModel(model)
	for i := range st.Sources {
		if strings.EqualFold(st.Sources[i].Source, "LOCAL") {
			if console {
				st.Sources[i].Role = "tv"
			}
			return
		}
	}
	if strings.Contains(strings.ToLower(model), "wave") {
		return
	}
	if !console && !s.consoleIn.localWasSeen() {
		return
	}
	st.Sources = append(st.Sources, boxapi.Source{
		Source:  "LOCAL",
		Status:  "READY",
		IsLocal: true,
		Role:    "tv",
	})
}

// consoleInputKey presses a remote key, the fallback for a LOCAL the speaker
// will not take through /select.
func (s *Server) consoleInputKey(ctx context.Context, key string) error {
	if s.consoleIn.keyFn != nil {
		return s.consoleIn.keyFn(ctx, key)
	}
	return s.ownBoxKey(ctx, key)
}
