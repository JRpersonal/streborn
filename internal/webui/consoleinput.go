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
//     and nothing else. v1.20.1 added the console input to the Input card
//     anyway, as a TV button, and the same owner's diagnostic showed what the
//     adapter makes of it (2026-12-19): /select LOCAL is refused with 1005
//     UNKNOWN_SOURCE_ERROR, and the remote's AUX key gives a LOCAL of 16 ms to
//     2 s before the bus reports INVALID_SOURCE. The console owns the switch to
//     the television and does not take it from the adapter. So the Input card
//     offers no TV button on a console model (hideConsoleInput), and a LOCAL
//     that still arrives is tried and answered honestly (handleBoxSource,
//     console_input_unreachable).
//   - Stop left the console on the adapter's silent, stopped source while the
//     television kept running. STR remembers the input it took the speaker
//     away from (consolestop.go) and hands a soundbar's PRODUCT socket back on
//     Stop. A console's LOCAL is not handed back: trying it is what left the
//     adapter on INVALID_SOURCE.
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
	// console: the speaker's /info named a home theater console model.
	console bool
	// tvUnreachable: a switch to LOCAL did not hold (the AUX key gave a
	// moment of LOCAL, then INVALID_SOURCE). Stop stops trying from then on;
	// tvUnreachableLogged keeps the line saying so to one per agent run.
	tvUnreachable, tvUnreachableLogged bool

	// Test seams; nil means the real speaker.
	selectFn func(ctx context.Context, item string) error
	keyFn    func(ctx context.Context, key string) error
	// verifyEvery/verifyFor shrink the wait for the switch in tests, holdFor
	// the time LOCAL must stay after the AUX key.
	verifyEvery, verifyFor, holdFor time.Duration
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
	s.noteTVWakeSource(from, fromAccount, to)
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

// hideConsoleInput keeps a console's own input, LOCAL, out of the source list
// the Input card builds its buttons from, on a model known to be such a
// console. Its SoundTouch adapter cannot switch the console to the television
// (#2591, see the file comment): a TV button there pressed the AUX key into a
// moment of LOCAL and left the adapter on INVALID_SOURCE. The television, or
// the Bose remote, switches it.
func (s *Server) hideConsoleInput(st *boxapi.Settings) {
	if st == nil || !isConsoleModel(st.Info.Type) {
		return
	}
	s.consoleIn.noteConsole()
	kept := st.Sources[:0]
	for _, x := range st.Sources {
		if !strings.EqualFold(x.Source, "LOCAL") {
			kept = append(kept, x)
		}
	}
	st.Sources = kept
}

// acceptsConsoleInput reports whether a /select of LOCAL is still tried on a
// speaker whose list leaves it out: a console model, or any speaker seen
// playing LOCAL. The Input card offers no such button any more; this keeps a
// LOCAL that still arrives (an old page, a script) on the path that tries it
// and says honestly whether the console followed (handleBoxSource).
//
// Never on a Wave: its LOCAL is the Wave's own CD and radio, out of the
// pedestal's reach (#1322).
func (s *Server) acceptsConsoleInput(st *boxapi.Settings) bool {
	if st == nil || strings.Contains(strings.ToLower(st.Info.Type), "wave") {
		return false
	}
	if isConsoleModel(st.Info.Type) {
		s.consoleIn.noteConsole()
		return true
	}
	return s.consoleIn.localWasSeen()
}

// isConsoleSpeaker reports whether this speaker is a home theater console's
// SoundTouch adapter: its /info said so, or the model the agent announces does.
func (s *Server) isConsoleSpeaker() bool {
	if s.consoleIn.consoleSeen() {
		return true
	}
	if s.boxNameFn != nil {
		_, model := s.boxNameFn()
		return isConsoleModel(model)
	}
	return false
}

func (c *consoleInputState) noteConsole() {
	c.mu.Lock()
	c.console = true
	c.mu.Unlock()
}

func (c *consoleInputState) consoleSeen() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.console
}

// noteTVUnreachable records that a switch to LOCAL did not hold. It reports
// true the first time in this agent run, for the one line that says so.
func (c *consoleInputState) noteTVUnreachable() (first bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tvUnreachable = true
	first = !c.tvUnreachableLogged
	c.tvUnreachableLogged = true
	return first
}

func (c *consoleInputState) tvWasUnreachable() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tvUnreachable
}

// consoleInputKey presses a remote key, the fallback for a LOCAL the speaker
// will not take through /select.
func (s *Server) consoleInputKey(ctx context.Context, key string) error {
	if s.consoleIn.keyFn != nil {
		return s.consoleIn.keyFn(ctx, key)
	}
	return s.ownBoxKey(ctx, key)
}
