// Interfaces for the two on-box services the server drives through injected
// functions: the Spotify engine (internal/spotify) and the marge stereo-pair
// record (internal/marge). webui does not import either package; cmd/agent
// adapts the concrete managers to these interfaces and wires them with
// WithSpotify and WithMarge.
//
// The server keeps its per-capability function fields (spotifyPlay,
// margeGroupSet, ...) and every call site keeps its nil check: a nil field
// still means "feature absent". The two options here only populate those
// fields from one value, so the tests that set a single field directly keep
// working unchanged.

package webui

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// SpotifyEngine is the control plane a Spotify-capable speaker needs from the
// go-librespot manager. Each method maps 1:1 onto one Server function field
// (named in the comment), with the same signature the field has.
//
// A method set this large is deliberate: the fields have grown one at a time
// with the recall, skip and preset-save paths, and folding them into fewer,
// broader methods would change what each call site can observe.
type SpotifyEngine interface {
	// SwitchedAway (spotifySwitchedAway): the box was pointed at a non-Spotify
	// source, so the #14 auto-attach stands down.
	SwitchedAway(ctx context.Context)
	// UserStopped (spotifyUserStopped): the user stopped or paused the speaker,
	// so the engine is paused and does not bring it back by itself.
	UserStopped(ctx context.Context, reason string)
	// ServeStream (spotifyStream): the live Ogg handler the box pulls at
	// /spotify/stream.ogg and its per-slot aliases.
	ServeStream(w http.ResponseWriter, r *http.Request)
	// Play (spotifyPlay): start a Spotify URI on the given account (empty: the
	// current login); shuffle and repeat select the playback mode.
	Play(ctx context.Context, uri, account string, shuffle, repeat bool) error
	// CurrentUser (spotifyUser): the account go-librespot is logged in as.
	CurrentUser(ctx context.Context) string
	// PlayingContext (spotifyContext): the context URI playing right now.
	PlayingContext() string
	// Shuffling (spotifyShuffle): the engine's live shuffle state.
	Shuffling(ctx context.Context) bool
	// Repeating (spotifyRepeat): the engine's live repeat state.
	Repeating(ctx context.Context) bool
	// Meta (spotifyMeta): a context's stable cover image and human title.
	Meta(ctx context.Context, uri string) (cover, title string)
	// Streaming (spotifyStreaming): the box is pulling audio from the Ogg
	// stream right now (a stalled attachment does not count).
	Streaming() bool
	// Skip (spotifySkip): next (forward) or previous track.
	Skip(ctx context.Context, forward bool) error
	// SkipBoundary (spotifySkipBoundary): when a user skip's track boundary
	// last reached the forwarded stream.
	SkipBoundary() time.Time
	// ArmRecallCut (spotifyArmRecallCut): arm the boundary cut for a recall.
	ArmRecallCut()
	// BoundaryStaleKB (spotifyBoundaryStaleKB): stale KB fed to the box's
	// current attachment before the last cut boundary.
	BoundaryStaleKB() int64
	// Ready (spotifyReady): the engine has finished authenticating.
	Ready() bool
	// CanRecall (spotifyCanRecall): a live session or a persisted credential
	// exists, so a recall can proceed.
	CanRecall(ctx context.Context) bool
	// PremiumRequiredFor (spotifyPremiumRequired): a recall of a key saved
	// under account would play under a free/open account, which cannot do
	// autonomous recall playback. A key of another account the speaker can
	// switch to is judged by that account, not the current one (#1947). why
	// is the evidence for the log: which case decided, the logged-in account
	// in masked form and the plan values read. uri is the key's list: a key
	// whose account cannot stream on (STR) plays with a household account that
	// can, unless the list is that account's own Liked Songs.
	PremiumRequiredFor(account, uri string) (required bool, why string)
	// SetRecalling (spotifySetRecalling): mark an in-flight recall.
	SetRecalling()
	// HoldKeyRefusal (spotifyHoldKeyRefusal): a key saved under account is
	// pressed. Until its play decides, /spotify/info does not report the
	// refusal of the signed-in account when another one is to play the key.
	// release ends that for a press that never got to its play.
	HoldKeyRefusal(account, uri string) (release func())
	// SuppressActivate (spotifySuppressActivate): hold the auto-repoint off
	// for the window.
	SuppressActivate(d time.Duration)
	// ExpectReattach (spotifyExpectReattach): the next re-attach is STR's own
	// re-push, not a storm.
	ExpectReattach(window time.Duration)
	// HoldSpeaker (spotifyHoldSpeaker): an announcement or the game has the
	// speaker until release; the engine running on may not take it back.
	HoldSpeaker(max time.Duration) (release func())
}

// Optional Spotify capabilities. WithSpotify fills the matching fields only
// when the engine value also implements the sub-interface, and leaves them
// nil otherwise. The rule is: a field is nil exactly when the engine does not
// implement the sub-interface that carries it. Those are the fields whose nil
// state is visible from outside (a route not registered in Run, a feature not
// advertised by the version endpoint), so a reduced engine, such as a test
// fake, gets the same server it would have had with the fields left unset.
// cmd/agent's adapter implements all four, so on the speaker every field is
// set, as it was before these interfaces existed.

// SpotifyCredentialSync moves the go-librespot login between speakers (#45
// sync). Without it the /spotify/credential routes are not registered.
type SpotifyCredentialSync interface {
	// ExportCred (spotifyExportCred): this box's active credential.
	ExportCred() ([]byte, error)
	// ImportCred (spotifyImportCred): install a credential copied from another
	// speaker and log in with it.
	ImportCred(ctx context.Context, data []byte) error
}

// SpotifyCredentialStore moves every Spotify login a speaker holds between
// speakers as stored copies, beside the one each speaker plays with (Jens,
// 2026-12-20: copying a second account left only one on every speaker).
// Without it GET /spotify/credential?accounts=1 and ?all=1 answer as the plain
// GET does, and POST ?store=1 answers 501, so an app can tell an agent that
// cannot keep more than the one login it plays with.
type SpotifyCredentialStore interface {
	// ExportAllCreds lists every usable login, the active one first; withData
	// false leaves the login bytes out (for a list on screen).
	ExportAllCreds(withData bool) []SpotifyAccountLogin
	// ImportStoredCred stores a login copied from another speaker without
	// changing the one this speaker plays with. activated is true when the
	// speaker had none and now plays with it. A login Spotify already
	// rejected here returns ErrSpotifyCredentialRejected.
	ImportStoredCred(ctx context.Context, data []byte, name string) (activated, unchanged bool, err error)
}

// SpotifyAccountLogin is one login a speaker holds, as /spotify/credential
// ?accounts=1 and ?all=1 list it.
type SpotifyAccountLogin struct {
	Username string `json:"username"`
	Data     []byte `json:"data,omitempty"`
	Active   bool   `json:"active"`
	Name     string `json:"name,omitempty"`
	// Plan is the plan the speaker knows for the account ("premium", "free"):
	// it travels with the login to a speaker that never played it (?all=1), and
	// the other speakers read it from the list (?accounts=1,
	// spotifyspeakers.go). Absent on an older agent, ignored by one that
	// receives it.
	Plan string `json:"plan,omitempty"`
}

// ErrSpotifyCredentialRejected is ImportStoredCred's answer for a login
// Spotify already refused on this speaker.
var ErrSpotifyCredentialRejected = errors.New("spotify already refused this login on this speaker")

// SpotifyLoginForget removes every Spotify login the speaker holds (the
// owner's "log out", #2533). Without it DELETE /spotify/credential answers
// 405 as before.
type SpotifyLoginForget interface {
	// ForgetLogins (spotifyForgetLogins): accounts is how many accounts had a
	// login on the speaker, engineRestarted whether a running engine was
	// restarted without one.
	ForgetLogins() (accounts int, engineRestarted bool, err error)
	// ForgetLogin (spotifyForgetLogin) removes the login of one account and
	// keeps the others (#2584); removed is false when there was none.
	ForgetLogin(account string) (removed, engineRestarted bool, err error)
}

// SpotifyStatusPages serves the engine's own HTTP pages. Without it
// /spotify/info and /spotify/quality are not registered.
type SpotifyStatusPages interface {
	// ServeInfo (spotifyInfo): GET /spotify/info, the live Spotify state.
	ServeInfo(w http.ResponseWriter, r *http.Request)
	// ServeQuality (spotifyQuality): GET/POST /spotify/quality, the preferred
	// streaming bitrate (#728).
	ServeQuality(w http.ResponseWriter, r *http.Request)
}

// SpotifyEngineLifecycle restarts or stops the supervised engine process for
// an OTA sidecar write. Without it the version endpoint does not advertise
// engineHotSwap and the space-pressed OTA write cannot free the engine's NAND
// blocks (it falls back to a best-effort os.Remove).
// SpotifyEngineSpace reports whether the engine is held back because the
// speaker's NAND is too full to start it (spotify.Manager.LowDiskState).
// /api/agent/version carries it so the desktop app's update run does not count
// a delivered engine that cannot start as a finished update.
type SpotifyEngineSpace interface {
	LowDiskState() (low bool, freeKB int64)
}

type SpotifyEngineLifecycle interface {
	// Reload (spotifyReload): re-exec the engine from its just-overwritten
	// binary; reports whether a running engine was restarted (#240).
	Reload() bool
	// Stop (spotifyStop): stop the engine and wait for it to exit (#119).
	Stop() bool
}

// SpotifyRemoteKeys is what STR's Back does to a playlist, by what the room
// hears (the remote #1678, the apps #1797), and the shuffle and repeat key
// actions (#1679). Without it Back is the engine's plain prev and the two key
// actions do nothing.
type SpotifyRemoteKeys interface {
	// HeardPrev (spotifyHeardPrev): the song before inside the first
	// seconds heard, a restart later. The remote's Back and the app's.
	HeardPrev(ctx context.Context) (back bool, err error)
	// ToggleShuffle (spotifyToggleShuffle): flip shuffle, report the new state.
	ToggleShuffle(ctx context.Context) (on bool, err error)
	// CycleRepeat (spotifyCycleRepeat): off -> playlist -> song -> off,
	// report the new mode.
	CycleRepeat(ctx context.Context) (mode string, err error)
}

// SpotifyPlayModeReader reads the live playlist's shuffle and repeat, for the
// answer of the app's shuffle and repeat buttons (#2058). Without it
// GET /api/spotify/playmode answers 409 and a POST reports only the mode it
// changed.
type SpotifyPlayModeReader interface {
	// PlayModes (spotifyPlayModes): shuffle on or off, and the repeat mode
	// ("off", "context", "track"), read fresh from the engine.
	PlayModes(ctx context.Context) (shuffle bool, repeat string, err error)
}

// SpotifyTrackClock is where the room is inside the Spotify song, for the
// playing time and the progress bar (#2253). Without it GET /api/position
// reports no position while STR's Spotify plays: the speaker's own clock is
// the time since it attached the stream, not the position in the song.
type SpotifyTrackClock interface {
	// TrackClock (spotifyTrackClock): how much of the loaded song the room
	// has heard and how long it is (0: unknown). ok is false when the engine
	// cannot say, feeds no speaker (a group member asking about the master's
	// stream) or the room is still in the song before.
	TrackClock(ctx context.Context) (heard, dur time.Duration, ok bool)
}

// SpotifyLikedTrack is the song a thumbs up or thumbs down was about.
type SpotifyLikedTrack struct {
	URI  string
	Name string
	// Repeat: the same key did this for the same song a moment ago, nothing
	// was written.
	Repeat bool
}

// SpotifyLikeError is a save or a removal that did not happen, with a short stable word
// for the reason ("engine-too-old", "forbidden-403", ...) beside the error.
type SpotifyLikeError struct {
	Reason string
	Err    error
}

func (e *SpotifyLikeError) Error() string { return e.Err.Error() }
func (e *SpotifyLikeError) Unwrap() error { return e.Err }

// SpotifyLibrary saves the playing song to the account's Liked Songs and
// removes it, for the remote's thumbs up and thumbs down keys (#1165).
// Without it the keys do nothing.
type SpotifyLibrary interface {
	// LikeCurrentTrack (spotifyLikeCurrent): save the song the engine has
	// loaded. The track is filled whenever the song was known, also on an
	// error.
	LikeCurrentTrack(ctx context.Context) (SpotifyLikedTrack, error)
	// UnlikeCurrentTrack (spotifyUnlikeCurrent): remove the song the engine
	// has loaded. A song that was not in the list is not an error.
	UnlikeCurrentTrack(ctx context.Context) (SpotifyLikedTrack, error)
}

// SpotifyLikedReader tells whether the playing song is in Liked Songs.
// Without it GET /api/spotify/liked answers "no-engine".
type SpotifyLikedReader interface {
	// CurrentTrackLiked (spotifyCurrentLiked): asks Spotify, so once per
	// song, never in a poll. The track is filled as for LikeCurrentTrack.
	CurrentTrackLiked(ctx context.Context) (SpotifyLikedTrack, bool, error)
}

// SpotifyRecallRecovery lets the recall verify keep a song the engine already
// loaded. Without it the last retry re-Plays the playlist as before.
type SpotifyRecallRecovery interface {
	// HoldsContext (spotifyHoldsContext): the engine has this playlist
	// loaded with a track in it right now.
	HoldsContext(ctx context.Context, uri string) bool
}

// SpotifyStartingAccount names the engine's account while it is between
// logins. Without it a save in that window stores a key with no account.
type SpotifyStartingAccount interface {
	// StartingAccount (spotifyStartingAccount): the account the engine last
	// reported, or the login it restarts from; "" when neither is known. Never
	// asks the engine.
	StartingAccount() string
}

// SpotifyKeySaveCheck says whether a Spotify key about to be saved would play
// (#2434). Without it a save of what plays is only refused for a key with no
// account or no login at all.
type SpotifyKeySaveCheck interface {
	// KeySaveBlock (spotifyKeySaveBlock): why a key saved under account and
	// holding uri would stay silent ("login-rejected", "refused", "free",
	// "open"), "" when it plays or nothing is known against it. Never asks
	// the engine.
	KeySaveBlock(account, uri string) string
}

// SpotifyKeyAccountRefusal tells a key that played with the speaker's current
// account because Spotify refused the key's own (#2318). Without it the app is
// never told why a key played with another account.
type SpotifyKeyAccountRefusal interface {
	// KeyAccountRefusedSince (spotifyKeyAccountRefusedSince): a key account
	// switch Spotify refused at or after t, the speaker back on the login it
	// had; name is the key account's display name, "" when unknown.
	KeyAccountRefusedSince(t time.Time) (name string, ok bool)
}

// SpotifyKeyAccountLogin says whether a key must not play because it holds its
// account's own list (Liked Songs, a collection) and the speaker holds no login
// of that account: under another account it would play that person's list
// (spotify keyaccountnologin.go, discussion #1077). Without it such a key plays
// with the logged-in account, as it did before.
type SpotifyKeyAccountLogin interface {
	// KeyAccountWithoutLogin (spotifyKeyAccountWithoutLogin): name is the key
	// account's display name, "" when unknown. Never asks the engine.
	KeyAccountWithoutLogin(account, uri string) (name string, missing bool)
	// KeyNeedsItsLogin (spotifyKeyNeedsItsLogin): the key's account has no
	// login here and no account on the speaker is known to play the key
	// instead (spotify keywithoutlogin.go). Never asks the engine or Spotify;
	// it may ask the household's other speakers, for a second at most.
	KeyNeedsItsLogin(account, uri string) (name string, missing bool)
}

// SpotifyMetaRetry is Meta plus whether a missing title is worth asking about
// again later (spotify_meta_retry.go). Without it a lookup that came back
// without a name is final, as it always was.
type SpotifyMetaRetry interface {
	// MetaRetry (spotifyMetaRetry): Meta, and retry true when the account's
	// own lookup got no answer at all (no access token from the engine in
	// time, a throttle, a failed request), so a later try could name it.
	MetaRetry(ctx context.Context, uri string) (cover, title string, retry bool)
}

// SpotifyKeyAccountBusy tells a key that played with another household account
// because the key's own was playing on another device (spotify busyaccount.go),
// and lets the busy-account check be switched. Without it the app is never told
// and the debug switch answers 404.
type SpotifyKeyAccountBusy interface {
	// KeyAccountBusySince (spotifyKeyAccountBusySince): a key press at or
	// after t played with another account because the key's account was
	// playing elsewhere; both are display names, "" when unknown.
	KeyAccountBusySince(t time.Time) (busyName, playsName string, ok bool)
	// BusyCheckEnabled / SetBusyCheckEnabled (spotifyBusyCheckEnabled,
	// spotifySetBusyCheck): whether the speaker checks at all.
	BusyCheckEnabled() bool
	SetBusyCheckEnabled(on bool) error
}

// SpotifyAccountElsewhere tells what a start did about an account that was
// playing on another device, and whether it is playing there now
// (spotifyelsewhere_http.go). Without it GET /api/spotify/elsewhere answers 409.
type SpotifyAccountElsewhere interface {
	// AccountTakenOverSince (spotifyAccountTakenOverSince): a start at or
	// after t played with an account that was playing on another device; why
	// is "own-list" or "no-free-account".
	AccountTakenOverSince(t time.Time) (why string, ok bool)
	// Elsewhere (spotifyElsewhere): reads only.
	Elsewhere(ctx context.Context) SpotifyElsewhere
}

// SpotifyAttachClock says when the speaker attached the Spotify stream.
// Without it the early signal of a pair master waiting for its partner
// (spotify_pair_wait.go) stays off.
type SpotifyAttachClock interface {
	// LastSinkAttach (spotifyLastAttach): when the speaker last attached
	// the Spotify stream, and whether it still holds it.
	LastSinkAttach() (at time.Time, attached bool)
}

// SpotifyPauseKeeper keeps the song's place across a pause and resume from
// STR (spotify_pausekeep.go). Without it a pause only stops the speaker and a
// resume is the speaker's plain Play, which loses the audio the speaker had
// buffered and whatever the engine played on to nobody.
type SpotifyPauseKeeper interface {
	// PauseForUser (spotifyPauseForUser): pause the engine before the speaker
	// and remember where the room is in the song. Also the user-stop latch
	// UserStopped sets.
	PauseForUser(ctx context.Context)
	// SpeakerPaused (spotifySpeakerPaused): the speaker took the pause at at.
	SpeakerPaused(at time.Time)
	// ResumeForUser (spotifyResumeForUser): put the engine back where the room
	// stopped hearing the song and start it. False when no pause from STR is
	// on record: the caller resumes the old way.
	ResumeForUser(ctx context.Context) (handled bool)
	// PauseStands (spotifyPauseStands): STR's own pause of the Spotify stream
	// stands, so the speaker is paused on purpose. A skip during it keeps the
	// pause (spotify pauseskip.go), and the skip recovery leaves it alone.
	PauseStands() bool
}

// WithSpotify wires the whole Spotify control plane from one engine value.
// The base interface fills the fields every Spotify-capable speaker has; the
// optional sub-interfaces above fill theirs only when implemented (see the
// rule there). A nil engine leaves every field untouched.
func WithSpotify(e SpotifyEngine) Option {
	return func(s *Server) {
		if e == nil {
			return
		}
		s.spotifySwitchedAway = e.SwitchedAway
		s.spotifyUserStopped = e.UserStopped
		s.spotifyStream = e.ServeStream
		s.spotifyPlay = e.Play
		s.spotifyUser = e.CurrentUser
		s.spotifyContext = e.PlayingContext
		s.spotifyShuffle = e.Shuffling
		s.spotifyRepeat = e.Repeating
		s.spotifyMeta = e.Meta
		s.spotifyStreaming = e.Streaming
		s.spotifySkip = e.Skip
		s.spotifySkipBoundary = e.SkipBoundary
		s.spotifyArmRecallCut = e.ArmRecallCut
		s.spotifyBoundaryStaleKB = e.BoundaryStaleKB
		s.spotifyReady = e.Ready
		s.spotifyCanRecall = e.CanRecall
		s.spotifyPremiumRequired = e.PremiumRequiredFor
		s.spotifySetRecalling = e.SetRecalling
		s.spotifyHoldKeyRefusal = e.HoldKeyRefusal
		s.spotifySuppressActivate = e.SuppressActivate
		s.spotifyExpectReattach = e.ExpectReattach
		s.spotifyHoldSpeaker = e.HoldSpeaker
		if c, ok := e.(SpotifyCredentialSync); ok {
			s.spotifyExportCred = c.ExportCred
			s.spotifyImportCred = c.ImportCred
		}
		if f, ok := e.(SpotifyLoginForget); ok {
			s.spotifyForgetLogins = f.ForgetLogins
			s.spotifyForgetLogin = f.ForgetLogin
		}
		if c, ok := e.(SpotifyCredentialStore); ok {
			s.spotifyCredStore = c
		}
		if p, ok := e.(SpotifyStatusPages); ok {
			s.spotifyInfo = p.ServeInfo
			s.spotifyQuality = p.ServeQuality
		}
		if k, ok := e.(SpotifyRemoteKeys); ok {
			s.spotifyHeardPrev = k.HeardPrev
			s.spotifyToggleShuffle = k.ToggleShuffle
			s.spotifyCycleRepeat = k.CycleRepeat
		}
		if p, ok := e.(SpotifyPlayModeReader); ok {
			s.spotifyPlayModes = p.PlayModes
		}
		if c, ok := e.(SpotifyTrackClock); ok {
			s.spotifyTrackClock = c.TrackClock
		}
		if l, ok := e.(SpotifyLibrary); ok {
			s.spotifyLikeCurrent = l.LikeCurrentTrack
			s.spotifyUnlikeCurrent = l.UnlikeCurrentTrack
		}
		if l, ok := e.(SpotifyLikedReader); ok {
			s.spotifyCurrentLiked = l.CurrentTrackLiked
		}
		if r, ok := e.(SpotifyRecallRecovery); ok {
			s.spotifyHoldsContext = r.HoldsContext
		}
		if a, ok := e.(SpotifyStartingAccount); ok {
			s.spotifyStartingAccount = a.StartingAccount
		}
		if k, ok := e.(SpotifyKeySaveCheck); ok {
			s.spotifyKeySaveBlock = k.KeySaveBlock
		}
		if c, ok := e.(SpotifyAttachClock); ok {
			s.spotifyLastAttach = c.LastSinkAttach
		}
		if r, ok := e.(SpotifyMetaRetry); ok {
			s.spotifyMetaRetry = r.MetaRetry
		}
		if l, ok := e.(SpotifyKeyAccountLogin); ok {
			s.spotifyKeyAccountWithoutLogin = l.KeyAccountWithoutLogin
			s.spotifyKeyNeedsItsLogin = l.KeyNeedsItsLogin
		}
		if r, ok := e.(SpotifyKeyAccountRefusal); ok {
			s.spotifyKeyAccountRefusedSince = r.KeyAccountRefusedSince
		}
		if b, ok := e.(SpotifyKeyAccountBusy); ok {
			s.spotifyKeyAccountBusySince = b.KeyAccountBusySince
			s.spotifyBusyCheckEnabled = b.BusyCheckEnabled
			s.spotifySetBusyCheck = b.SetBusyCheckEnabled
		}
		if b, ok := e.(SpotifyAccountElsewhere); ok {
			s.spotifyAccountTakenOverSince = b.AccountTakenOverSince
			s.spotifyElsewhere = b.Elsewhere
		}
		if p, ok := e.(SpotifyPauseKeeper); ok {
			s.spotifyPauseForUser = p.PauseForUser
			s.spotifySpeakerPaused = p.SpeakerPaused
			s.spotifyResumeForUser = p.ResumeForUser
			s.spotifyPauseStands = p.PauseStands
		}
		if sp, ok := e.(SpotifyEngineSpace); ok {
			s.spotifyLowDisk = sp.LowDiskState
		}
		if l, ok := e.(SpotifyEngineLifecycle); ok {
			s.spotifyReload = l.Reload
			// spotifyStop is also the stop the OTA write path uses before it
			// drops the engine for room (reclaimEngineForWrite): this server's
			// engine, not that of whichever server was built last.
			s.spotifyStop = l.Stop
		}
	}
}

// MargeGroups is the marge stereo-pair record the pairing and dissolve flows
// keep in step on both members. Each method maps 1:1 onto one Server field
// with the same signature; the names are those of marge.Server, which
// satisfies the interface directly.
type MargeGroups interface {
	// GroupSnapshot (margeGroupGet): the stored pair document, whether it is
	// the canonical one, and whether a pair is stored at all.
	GroupSnapshot() (xmlDoc string, canonical bool, ok bool)
	// SetCanonicalGroup (margeGroupSet): install the canonical pair document.
	SetCanonicalGroup(xmlDoc string) error
	// ClearGroup (margeGroupClear): drop the stored pair, with the reason
	// logged.
	ClearGroup(reason string)
	// RenameGroup (margeGroupRename): rename the stored pair.
	RenameGroup(name string) error
	// GroupName (margeGroupName): the stored pair's display name (#775).
	GroupName() string
}

// MargeForwarder is the optional developer relay switch (margelab.go).
// Without it POST /api/debug/marge-lab stays disabled; the same nil rule as
// for the Spotify sub-interfaces applies.
type MargeForwarder interface {
	// SetForward (margeForward): relay the box's cloud conversation to the
	// target, or clear the relay.
	SetForward(target string) error
}

// WithMarge wires the marge pair record from one value, and the developer
// relay when the value also implements MargeForwarder. It is the
// interface-shaped twin of WithMargeGroups, which stays for callers that
// pass the five functions one by one. A nil value leaves every field
// untouched.
func WithMarge(m MargeGroups) Option {
	return func(s *Server) {
		if m == nil {
			return
		}
		s.margeGroupGet = m.GroupSnapshot
		s.margeGroupSet = m.SetCanonicalGroup
		s.margeGroupClear = m.ClearGroup
		s.margeGroupRename = m.RenameGroup
		s.margeGroupName = m.GroupName
		if f, ok := m.(MargeForwarder); ok {
			s.margeForward = f.SetForward
		}
	}
}
