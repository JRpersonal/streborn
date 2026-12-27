package webui

// What became of a Spotify key press that went on in the background (#2318).
//
// A Spotify key answers the press at once and loads the playlist afterwards:
// the app press's HTTP answer has long returned, a hardware key and a Home
// Assistant press never had an app to answer. When that background part gives
// up (no login, Spotify not reachable) or changes course (Spotify refused the
// key's account and the speaker played with its current one), the key tile only
// lit up and went dark again, and only the agent log knew why.
//
// The agent keeps the LAST such outcome per slot, and only outcomes it knows
// for certain, as a stable code:
//
//	no-login                        the speaker has no Spotify login it can use
//	not-reachable                   Spotify was not reachable; press again
//	account-refused-played-current  Spotify refused the key's account; the key
//	                                played with the speaker's current account
//	spotify-refused                 Spotify refuses the account on (STR) (the
//	                                audio key refusal, the same notice the apps
//	                                show for accountRefused). With KeyFree the
//	                                refused account is only half of it: the
//	                                key's own account is on Spotify Free, and
//	                                the apps say both and what to do instead
//	                                (spotify keyaccountfree.go, #1077). An app
//	                                that does not know the mark keeps showing
//	                                the refusal
//	account-busy-played-other       the key's account was playing on another
//	                                device, so the key played with another
//	                                household account (spotify busyaccount.go)
//	account-busy-continued-other    the key's account started playing on
//	                                another device, so the speaker went on
//	                                with another household account
//	key-account-no-login            the key holds its account's own list
//	                                (Liked Songs) and the speaker has no
//	                                login of that account, so it did not
//	                                play (spotify keyaccountnologin.go)
//	key-login-missing               the key's account has no usable login
//	                                on the speaker (Spotify ended it, or it
//	                                never had one), and the account that
//	                                played instead could not open the key's
//	                                list, so it did not play (spotify
//	                                keyloginmissing.go, discussion #1077), or
//	                                is known not to stream at all
//	                                (spotify keywithoutlogin.go, #1587)
//	engine-missing                  the press did not play because the
//	                                speaker's Spotify engine is not on it
//	                                (an update that was cut short dropped
//	                                it, #2694); taking the place of
//	                                no-login and not-reachable, which
//	                                sent the owner pressing again for
//	                                nothing
//
// For the account cases it keeps what the accounts are CALLED (the speaker's
// remembered display names), or nothing when that is unknown; an account id
// never gets here. The next press of the slot clears its outcome, so a note
// is always about the press that came last.
//
// The apps read the outcomes from /api/status, which both already poll: the
// body carries one <strKeyNote/> element per outcome younger than
// keyOutcomeFresh, and none at all otherwise, so the polled answer only grows
// in the two minutes after a failed press. No timer, no poll and no write of
// its own: an outcome is recorded where the recall ends anyway, and aged out
// when somebody asks. The debug section "key_outcomes" has every slot's last
// outcome.

import (
	"encoding/xml"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Key outcome codes. Stable: the desktop app and the phone page key their
// words on them, and show nothing for a code they do not know.
const (
	KeyOutcomeNoLogin                     = "no-login"
	KeyOutcomeNotReachable                = "not-reachable"
	KeyOutcomeAccountRefusedPlayedCurrent = "account-refused-played-current"
	KeyOutcomeSpotifyRefused              = "spotify-refused"
	KeyOutcomeAccountBusyPlayedOther      = "account-busy-played-other"
	KeyOutcomeAccountBusyContinued        = "account-busy-continued-other"
	KeyOutcomeKeyAccountNoLogin           = "key-account-no-login"
	KeyOutcomeKeyLoginMissing             = "key-login-missing"
	KeyOutcomeEngineMissing               = "engine-missing"
)

// spotifyEngineMissing reports whether the Spotify engine binary is absent
// from the speaker, the same test /api/agent/version answers "missing" on. A
// var so the tests can stand in for the speaker's NAND.
var spotifyEngineMissing = func() bool {
	fi, err := os.Stat(goLibrespotBinPath)
	return err != nil || fi.Size() < 1024
}

// SpotifyEngineMissing is spotifyEngineMissing for the hardware press path
// (cmd/agent), which must not wait for an engine that is not there either.
func SpotifyEngineMissing() bool { return spotifyEngineMissing() }

// pressFailCode is the code a failed press is recorded under. "No login" and
// "not reachable" are what the engine's absence looks like from the play, and
// both told the owner something untrue: to press again in a moment, or to
// pick the speaker in the Spotify app, while no press could ever play until
// the engine is back (#2694, three speakers left without it by an update the
// app was closed in the middle of).
func pressFailCode(code string) string {
	if (code == KeyOutcomeNoLogin || code == KeyOutcomeNotReachable) && spotifyEngineMissing() {
		return KeyOutcomeEngineMissing
	}
	return code
}

// keyOutcomeNamesAccounts reports whether code carries account names.
func keyOutcomeNamesAccounts(code string) bool {
	switch code {
	case KeyOutcomeAccountRefusedPlayedCurrent, KeyOutcomeAccountBusyPlayedOther, KeyOutcomeAccountBusyContinued,
		KeyOutcomeKeyAccountNoLogin, KeyOutcomeKeyLoginMissing:
		return true
	}
	return false
}

// keyOutcomeFresh is how long an outcome rides on /api/status: the apps show
// it for a press of the last two minutes, and only once.
const keyOutcomeFresh = 2 * time.Minute

// KeyOutcome is the last background outcome of one slot's press.
type KeyOutcome struct {
	Slot int       `json:"slot"`
	Code string    `json:"code"`
	At   time.Time `json:"at"`
	// Account is the display name of the key's account for
	// account-refused-played-current and the busy codes, "" when the speaker
	// does not know it.
	Account string `json:"account,omitempty"`
	// PlaysAs is the display name of the account the key played with instead,
	// for the busy codes; "" when unknown.
	PlaysAs string `json:"playsAs,omitempty"`
	// KeyFree marks a spotify-refused press whose key belongs to another
	// account, one on Spotify Free; Account is then that account's name.
	KeyFree bool `json:"keyFree,omitempty"`
}

// keyOutcomes is the per-slot book. Zero value ready to use; its lock is a
// leaf.
type keyOutcomes struct {
	mu     sync.Mutex
	bySlot map[int]KeyOutcome
}

// keyOutcomeClock is time.Now, a var so the tests can age an outcome.
var keyOutcomeClock = time.Now

// noteKeyOutcome records code as the outcome of slot's latest press.
func (s *Server) noteKeyOutcome(slot int, code, account string) {
	s.noteKeyOutcomeNames(slot, code, account, "")
}

// noteKeyOutcomeNames is noteKeyOutcome with the name of the account the key
// played with instead (the busy codes).
func (s *Server) noteKeyOutcomeNames(slot int, code, account, playsAs string) {
	if slot < 1 || code == "" {
		return
	}
	code = pressFailCode(code)
	if !keyOutcomeNamesAccounts(code) {
		account, playsAs = "", ""
	}
	s.putKeyOutcome(KeyOutcome{Slot: slot, Code: code, Account: account, PlaysAs: playsAs})
}

// putKeyOutcome files o as its slot's latest outcome, as of now.
func (s *Server) putKeyOutcome(o KeyOutcome) {
	if o.Slot < 1 {
		return
	}
	o.At, o.Account, o.PlaysAs = keyOutcomeClock(), cleanKeyOutcomeName(o.Account), cleanKeyOutcomeName(o.PlaysAs)
	b := &s.keyOutcomes
	b.mu.Lock()
	if b.bySlot == nil {
		b.bySlot = map[int]KeyOutcome{}
	}
	b.bySlot[o.Slot] = o
	b.mu.Unlock()
	if s.logger != nil {
		// The name is not logged: it is the personal part.
		s.logger.Info("preset press outcome: the app is told", "slot", o.Slot, "code", o.Code, "named", o.Account != "", "keyFree", o.KeyFree)
	}
}

// clearKeyOutcome forgets slot's outcome: a new press of the slot is under
// way, and whatever the last one ended with is no longer news.
func (s *Server) clearKeyOutcome(slot int) {
	b := &s.keyOutcomes
	b.mu.Lock()
	delete(b.bySlot, slot)
	b.mu.Unlock()
}

// cleanKeyOutcomeName keeps a display name fit for one line of text.
func cleanKeyOutcomeName(v string) string {
	v = strings.Join(strings.Fields(v), " ")
	if len([]rune(v)) > 64 {
		return ""
	}
	return v
}

// NoteSpotifyKeyOutcome records what the background part of a Spotify key's
// recall ended with, from the play's own error: no session, Spotify not
// reachable, the audio key refused, or, for a play that went through, an
// account switch Spotify refused at or after since. Anything else is no
// certain outcome and records nothing. The caller has already checked that
// no newer press or play took over the speaker.
func (s *Server) NoteSpotifyKeyOutcome(slot int, playErr error, since time.Time) {
	// First: such an error is a refused audio key as well.
	if name, ok := keyAccountFreeName(playErr); ok {
		s.putKeyOutcome(KeyOutcome{Slot: slot, Code: KeyOutcomeSpotifyRefused, Account: name, KeyFree: true})
		return
	}
	switch {
	case playErr == nil:
		if s.spotifyKeyAccountRefusedSince != nil {
			if name, ok := s.spotifyKeyAccountRefusedSince(since); ok {
				s.noteKeyOutcome(slot, KeyOutcomeAccountRefusedPlayedCurrent, name)
				return
			}
		}
		if s.spotifyKeyAccountBusySince != nil {
			if busy, plays, ok := s.spotifyKeyAccountBusySince(since); ok {
				s.noteKeyOutcomeNames(slot, KeyOutcomeAccountBusyPlayedOther, busy, plays)
			}
		}
	case isKeyAccountNoLogin(playErr):
		name, _ := keyAccountNoLoginName(playErr)
		s.noteKeyOutcome(slot, KeyOutcomeKeyAccountNoLogin, name)
	case isKeyLoginMissing(playErr):
		name, _ := keyLoginMissingName(playErr)
		s.noteKeyOutcome(slot, KeyOutcomeKeyLoginMissing, name)
	case isSpotifyNotReachable(playErr):
		s.noteKeyOutcome(slot, KeyOutcomeNotReachable, "")
	case isNoSpotifySession(playErr):
		s.noteKeyOutcome(slot, KeyOutcomeNoLogin, "")
	case isSpotifyKeyDenied(playErr):
		s.noteKeyOutcome(slot, KeyOutcomeSpotifyRefused, "")
	}
}

// NoteSpotifyBusyContinued records that the speaker went on playing the key
// holding uri with another household account, because the key's account
// started playing on another device (spotify busyaccount.go). The note goes
// to the key holding that context; a context no key holds gets none (only the
// log says it). busyName and playsName are display names, "" when unknown.
func (s *Server) NoteSpotifyBusyContinued(uri, busyName, playsName string) {
	slot := s.spotifySlotFor(uri)
	if slot < 1 {
		if s.logger != nil {
			s.logger.Info("preset press outcome: the speaker went on with another Spotify account, but no key holds the context; no note")
		}
		return
	}
	s.noteKeyOutcomeNames(slot, KeyOutcomeAccountBusyContinued, busyName, playsName)
}

// spotifySlotFor is the lowest slot of a Spotify key holding uri, 0 for none.
func (s *Server) spotifySlotFor(uri string) int {
	want := normalizeSpotifyURI(uri)
	if want == "" || s.presets == nil {
		return 0
	}
	best := 0
	for _, p := range s.presets.All() {
		if p.Type != "spotify" || normalizeSpotifyURI(p.URI) != want {
			continue
		}
		if best == 0 || p.Slot < best {
			best = p.Slot
		}
	}
	return best
}

// NoteSpotifyKeyNoLogin records that a hardware press of a Spotify key found
// no login the speaker could use before it even started (the CanRecall gate).
func (s *Server) NoteSpotifyKeyNoLogin(slot int) {
	s.noteKeyOutcome(slot, KeyOutcomeNoLogin, "")
}

// KeyOutcomes lists every slot's last outcome, by slot.
func (s *Server) KeyOutcomes() []KeyOutcome {
	b := &s.keyOutcomes
	b.mu.Lock()
	out := make([]KeyOutcome, 0, len(b.bySlot))
	for _, o := range b.bySlot {
		out = append(out, o)
	}
	b.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Slot < out[j].Slot })
	return out
}

// KeyOutcomesSnapshot backs the "key_outcomes" debug section. Without the
// account's name: a diagnostic bundle travels, and the name is the personal
// part; whether there was one is enough to read the case by.
func (s *Server) KeyOutcomesSnapshot() any {
	type row struct {
		Slot  int       `json:"slot"`
		Code  string    `json:"code"`
		At    time.Time `json:"at"`
		Named bool      `json:"named,omitempty"`
		// PlaysAsNamed: the busy codes knew the other account's name.
		PlaysAsNamed bool `json:"playsAsNamed,omitempty"`
		KeyFree      bool `json:"keyFree,omitempty"`
	}
	all := s.KeyOutcomes()
	out := make([]row, len(all))
	for i, o := range all {
		out[i] = row{Slot: o.Slot, Code: o.Code, At: o.At, Named: o.Account != "", PlaysAsNamed: o.PlaysAs != "", KeyFree: o.KeyFree}
	}
	return map[string]any{"last": out}
}

// freshKeyOutcomes is KeyOutcomes limited to the outcomes of the last
// keyOutcomeFresh, which are the only ones the apps still show.
func (s *Server) freshKeyOutcomes(now time.Time) []KeyOutcome {
	all := s.KeyOutcomes()
	out := all[:0]
	for _, o := range all {
		if age := now.Sub(o.At); age >= 0 && age < keyOutcomeFresh {
			out = append(out, o)
		}
	}
	return out
}

// withKeyNotes puts the fresh outcomes into a now_playing body as
// <strKeyNote slot="12" code="..." id="..." ageSec="14" account="..." playsAs="..."/>,
// just before </nowPlaying>. id (the outcome's time in unix milliseconds) is
// what the apps remember a note by so it is shown once; ageSec is computed
// here, so a speaker clock that is off does not age a note on the phone. A
// body that is not a now_playing answer (a firmware error reply) is left as
// it is.
func (s *Server) withKeyNotes(body []byte) []byte {
	notes := s.freshKeyOutcomes(keyOutcomeClock())
	if len(notes) == 0 {
		return body
	}
	end := strings.LastIndex(string(body), "</nowPlaying>")
	if end < 0 {
		return body
	}
	now := keyOutcomeClock()
	var b strings.Builder
	for _, o := range notes {
		b.WriteString(`<strKeyNote slot="`)
		b.WriteString(strconv.Itoa(o.Slot))
		b.WriteString(`" code="`)
		writeXMLAttr(&b, o.Code)
		b.WriteString(`" id="`)
		b.WriteString(strconv.FormatInt(o.At.UnixMilli(), 10))
		b.WriteString(`" ageSec="`)
		b.WriteString(strconv.Itoa(int(now.Sub(o.At) / time.Second)))
		b.WriteString(`"`)
		if o.Account != "" {
			b.WriteString(` account="`)
			writeXMLAttr(&b, o.Account)
			b.WriteString(`"`)
		}
		if o.PlaysAs != "" {
			b.WriteString(` playsAs="`)
			writeXMLAttr(&b, o.PlaysAs)
			b.WriteString(`"`)
		}
		if o.KeyFree {
			b.WriteString(` keyFree="1"`)
		}
		b.WriteString(`/>`)
	}
	out := make([]byte, 0, len(body)+b.Len())
	out = append(out, body[:end]...)
	out = append(out, b.String()...)
	return append(out, body[end:]...)
}

// writeXMLAttr escapes v for a double-quoted XML attribute.
func writeXMLAttr(b *strings.Builder, v string) {
	var esc strings.Builder
	_ = xml.EscapeText(&esc, []byte(v))
	b.WriteString(esc.String())
}
