// Play endpoints, webhook config, last-play tracking and recently-played notes.

package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
	"github.com/JRpersonal/streborn/internal/atomicfile"
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/recent"
	"github.com/JRpersonal/streborn/internal/streamproxy"
	"github.com/JRpersonal/streborn/internal/upnp"
	"github.com/JRpersonal/streborn/internal/webhooks"
)

// ---- Play / Pause / Stop ----

type playRequest struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	Icon  string `json:"icon"` // albumArtURI for box display
	UUID  string `json:"uuid"` // optional, for click tracking
	// Mime is the source codec MIME (audio/flac, audio/mp4, ...) for a network
	// library track, so the box decodes it correctly. Empty for radio -> the
	// renderer defaults to audio/mpeg.
	Mime string `json:"mime"`
	// DurationSec is the track length in seconds for a library file, 0 for
	// radio and for anything of unknown length.
	//
	// It is what draws the progress bar and what lets the speaker know the
	// track ended. The firmware answers `<time total="0">` unless the DIDL it
	// was handed carries a duration, and with total 0 there is nothing for the
	// bar to fill and no end to detect. A folder already sends it, which is why
	// a folder draws a bar per track and a single track never did (#845, #844).
	DurationSec int `json:"duration_sec"`
	// Artist and Album are what the media server named for a library file,
	// both optional. The speaker reports neither for a file it is handed
	// directly, so the agent keeps them for the clients that did not start
	// the play (GET /api/queue, loneFileInfo). Untrusted text: bounded by
	// cleanTrackText, never interpreted.
	Artist string `json:"artist"`
	Album  string `json:"album"`
	// Homepage is the station website (radio only), recorded into Recently-played
	// so a card can offer a "website" link like the radio search rows do (#135).
	Homepage string `json:"homepage"`
	// Codec is the station codec as reported by radio-browser ("MP3", "AAC",
	// "AAC+", ...). It selects the DIDL protocolInfo MIME for RADIO plays: the
	// box keys its decoder off that MIME, and an HE-AAC station labelled with
	// the fixed audio/mpeg default played SILENCE while the proxy forwarded
	// its bytes fine (#252, "Absolut Relax"). Deliberately a separate field
	// from Mime, which doubles as the "library file, play direct" marker
	// (#139) and must not be set for radio.
	Codec string `json:"codec"`
	// Bitrate is the station bitrate in kbit/s as radio-browser reported it,
	// 0 when unknown. Only recorded, so a hold that saves what plays keeps it
	// like the "+" button does (#1467).
	Bitrate int `json:"bitrate"`
}

// handleWebhooks gets (GET) or replaces (PUT) the webhook config. The config
// holds the user's HTTP request(s) fired on a box trigger (today: the remote
// thumbs keys, see boxws OnThumbActivity).
func (s *Server) handleWebhooks(w http.ResponseWriter, r *http.Request) {
	if s.webhooks == nil {
		http.Error(w, "webhooks not configured", http.StatusServiceUnavailable)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.webhooks.Get())
	case http.MethodPut:
		var c webhooks.Config
		if !decodeJSONRequest(w, r, 1<<16, &c) {
			return
		}
		if err := s.webhooks.Set(c); err != nil {
			code := http.StatusInternalServerError
			var inv *webhooks.InvalidError
			if errors.As(err, &inv) {
				code = http.StatusBadRequest
			}
			http.Error(w, err.Error(), code)
			return
		}
		writeJSON(w, http.StatusOK, s.webhooks.Get())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleWebhooksTest fires an action immediately so the user can verify their
// URL from the app without pressing a key on the box. Body is an optional
// webhooks.Action; when absent or empty, the configured thumb action is fired.
func (s *Server) handleWebhooksTest(w http.ResponseWriter, r *http.Request) {
	if s.webhooks == nil {
		http.Error(w, "webhooks not configured", http.StatusServiceUnavailable)
		return
	}
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var a webhooks.Action
	// The body is optional (no body = test the saved thumb action), but a body
	// that is there and broken is refused instead of quietly firing the wrong
	// action.
	if !decodeOptionalJSONRequest(w, r, 1<<16, &a) {
		return
	}
	// Fall back to the saved thumb action only when nothing testable was posted.
	// Configured() (not a bare URL check) so a udp/wol action, which has no URL,
	// is testable too (#187).
	if !a.Configured() {
		a = s.webhooks.Get().Thumb
	}
	if !a.Configured() {
		http.Error(w, "nothing to test (configure the action first)", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	code, err := s.webhooks.Fire(ctx, a)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": code >= 200 && code < 400, "status": code})
}

func (s *Server) handlePlay(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if s.renderer == nil {
		http.Error(w, "renderer not configured (set --box-host)", http.StatusServiceUnavailable)
		return
	}
	var req playRequest
	if !decodeJSONRequest(w, r, 1<<16, &req) {
		return
	}
	// A file on this speaker's own USB stick is fetched over loopback.
	req.URL, req.Icon = usbLoopbackURL(req.URL), usbLoopbackURL(req.Icon)
	// ...and always played directly with the MIME of its extension, whether
	// the caller named one or not (usbFileMIME).
	req.Mime = usbFileMIME(req.URL, req.Mime)
	if req.URL == "" {
		http.Error(w, "url required", http.StatusBadRequest)
		return
	}
	// Only an http(s) stream can be played here; the stream proxy refuses
	// anything else anyway. A spotify: URI that reached this path (a stray
	// favourite or a mislabelled Recently-played card) used to wake the box,
	// end in AUDIO_ERROR_BAD_URL and still be filed as a "radio" card, which
	// then relabelled the real Spotify card of the same URI (#1077). Refused
	// before the speaker is touched and before anything is recorded.
	if !isHTTPURL(req.URL) {
		s.logger.Warn("play request refused: not a stream URL", "url", req.URL)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "not a stream URL", "url": req.URL})
		return
	}
	// A file on this speaker's USB stick with a sample rate the speaker
	// cannot play is refused before the speaker is touched (usbhires.go).
	if ref := s.usbHiResRefusal(req.URL, req.Title, 0); ref != nil {
		writePlayRefusal(w, ref)
		return
	}
	// A song on a USB stick has no length in the stick's listing, so the
	// client sent none: it is read from the file, and the speaker then reports
	// a total and the app draws its progress bar (usbtracklength.go).
	if req.DurationSec <= 0 && req.Mime != "" {
		if d := s.stickFileLength(r.Context(), req.URL, req.Mime); d > 0 {
			req.DurationSec = int(d / time.Second)
		}
	}
	// A client that names no MIME for a file this agent knows as a
	// music-library file (a third-party remote replaying a Recently-played
	// card) still gets a library play, not a radio one (#1871).
	s.adoptKnownLibraryFile(&req)
	if s.refuseIfIncompletePair(w) {
		return
	}
	// The following half of a healthy pair takes the push and ignores it, so
	// it is refused here, before the wake (stereofollower.go).
	if s.refuseIfStereoFollower(w) {
		return
	}
	// A library file whose music server is off is refused before the speaker
	// is woken and before anything is filed under Recently played (#1871).
	if req.Mime != "" && isPlainHTTPURL(req.URL) {
		if ref := s.libraryFileOfflineRefusal(r.Context(), req.URL, req.Title); ref != nil {
			writePlayRefusal(w, ref)
			return
		}
	}
	// A sleeping speaker resumes its own last station on the wake; it is kept
	// silent until this play has taken over (#1557, newplaywake.go). The
	// speaker fetches this play through the proxy unless it is a plain-HTTP
	// library file (playDirect below), which it fetches from the server.
	var gateTarget streamproxy.NewPlayTarget
	if req.Mime == "" || !isPlainHTTPURL(req.URL) {
		gateTarget.URLs = []string{req.URL}
	}
	delivered := false
	playSent := s.ensureBoxReadyForNewPlayRead(r.Context(), gateTarget)
	defer func() { playSent(delivered) }()
	// Detach the play from the request context (#252, same pattern as the
	// preset recall): the standby wake above can outlast the app's HTTP
	// timeout, and a caller that gave up must not cancel the playback it asked
	// for mid-start ("context canceled" right after a slow wake).
	playCtx, playCancel := context.WithTimeout(context.WithoutCancel(r.Context()), playDetachTimeout)
	defer playCancel()
	// A single play replaces any active library queue, so stop auto-advancing.
	s.stopQueue("a single station or track was played instead")
	// Ad-hoc radio: the box leaves any Spotify source; suppress the #14
	// auto-attach so it does not jump back to Spotify.
	if s.spotifySwitchedAway != nil {
		s.spotifySwitchedAway(playCtx)
	}
	// Decide how the box reaches the audio.
	//
	// Radio and any HTTPS source go through our loopback stream proxy: it hands
	// the box a stable URL, lets Bose UPnP play HTTPS (which it cannot do
	// itself), and reconnects transparently on CDN token expiry.
	//
	// A network library track is different. It carries its codec MIME (set by
	// the caller) and is a finite file on a LAN media server that supports HTTP
	// range requests, exactly the case the Bose app played directly. Routing it
	// through the radio proxy breaks it two ways: the proxy ignores the box's
	// Range requests, so the box cannot read a FLAC's stream header and sits at
	// "stream starting", and, built for endless radio, it treats the upstream
	// EOF that ends a file as a dropout and reconnects, replaying or garbling
	// the track (the mid-track noise). So a plain-HTTP library file is handed to
	// the box directly, like the Bose app did; only radio or an HTTPS library
	// source still needs the proxy (#139).
	playDirect := req.Mime != "" && isPlainHTTPURL(req.URL)
	playURL := boxurl.RawStream(req.URL)
	if playDirect {
		playURL = req.URL
	}
	s.logger.Info("play request", "direct", playDirect, "mime", req.Mime, "codec", req.Codec, "url", req.URL)
	// An explicit app play overrides any earlier stop latch and anchors the
	// standby-flip discriminator (#419).
	s.NoteUserPlay()
	// Advertise the real codec to the box when the caller knows it (a network
	// library track carries its DLNA-reported MIME, e.g. audio/flac, audio/mp4).
	// The box keys its decoder off this protocolInfo MIME, so a FLAC/ALAC/M4A
	// file mislabelled as audio/mpeg is rejected (AUDIO_ERROR_BAD_URL) while an
	// MP3 plays (#139). Radio derives the MIME from the station codec instead:
	// an AAC/HE-AAC station must be labelled audio/aac or the box decodes it as
	// MPEG and plays silence (#252); MP3/unknown keeps the audio/mpeg default.
	mime := req.Mime
	if mime == "" {
		mime = upnp.MimeForCodec(req.Codec)
	}
	// A station started from the app (the play button in the radio search) goes
	// the same way a preset key does when the speaker can take it: the speaker
	// activates the station and fetches the stream itself. Only radio qualifies;
	// a network library file is a finite ranged file and must keep the direct
	// route (#139). Any refusal falls through to the UPnP push below.
	if !playDirect && req.Mime == "" {
		if loc := s.nativePresetLocation(req.Title, playURL, req.Icon); loc != "" {
			if err := s.selectNativeStation(playCtx, loc, req.Title); err == nil {
				s.logger.Info("play request: started natively, the speaker fetches the stream itself",
					"title", req.Title, "url", req.URL)
				delivered = true
				s.setLastPlayMeta(playURL, req.Title, req.Icon, mime, req.Homepage, req.Codec, req.Bitrate)
				s.recentNoteCard("radio", req.URL, req.Title, req.Icon, req.URL, "", req.Homepage, "")
				writeJSON(w, http.StatusOK, map[string]string{"status": "playing", "url": req.URL})
				return
			} else {
				s.logger.Warn("play request: the speaker refused the native station, falling back to the UPnP push",
					"title", req.Title, "err", err)
			}
		}
	}
	// A known length only means anything when the speaker is fetching the file
	// itself: through the proxy the byte count is the proxy's, not the track's,
	// and a seekable claim over it would be a lie. So the meta follows
	// playDirect rather than the MIME.
	// A client that sends no length still gets the one this agent learned for
	// the same file, from an earlier play or a key: the phone page's history
	// replay left it out, and its replays drew no bar (#845).
	if playDirect && req.DurationSec <= 0 {
		if d := s.trackLens.get(req.URL); d > 0 {
			req.DurationSec = int(d / time.Second)
			s.logger.Info("play request: no length sent, using the one learned for this file",
				"title", req.Title, "durationSec", req.DurationSec)
		}
	}
	var meta upnp.TrackMeta
	if playDirect && req.DurationSec > 0 {
		meta = upnp.TrackMeta{Duration: time.Duration(req.DurationSec) * time.Second, Seekable: true}
	}
	// The same for artist and album: a client that names neither (a replay
	// from Recently played or Favourites recorded before they were kept, an
	// older app) still gets what this agent knows of the file (#1839).
	var artist, album string
	if playDirect {
		artist, album = cleanTrackText(req.Artist), cleanTrackText(req.Album)
		if artist == "" && album == "" {
			artist, album, _ = s.knownTrackLabel(req.URL)
		}
		// A song on this speaker's USB stick named without an artist: the
		// one its tag names (#1136).
		if artist == "" {
			artist, album = s.stickTagLabel(req.URL, album)
		}
	}
	playErr := s.playTrackWithWrongStateRepair(playCtx, playURL, req.Title, req.Icon, mime, meta)
	if playErr != nil {
		if isGroupedRejection(playErr) {
			s.writeGroupedPlayError(w, playErr)
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error":  "Station could not be played",
			"detail": guessErrorReason(playErr),
			"url":    req.URL,
		})
		return
	}
	delivered = true
	playGen := s.recordLastPlay(&lastPlayInfo{boxURL: playURL, title: req.Title, art: req.Icon, mime: mime,
		homepage: req.Homepage, codec: req.Codec, bitrate: req.Bitrate, artist: artist, album: album})
	// A library file is no radio stream: the song the stream proxy parsed out
	// of the station before must not be served for it. Left to the proxy's
	// own end-of-stream wipe it survived a few seconds, and the phone remote
	// printed it under the library track (#1394).
	if req.Mime != "" && s.streamProxy != nil {
		s.streamProxy.ForgetTitle()
	}
	if playDirect {
		// a single library file: its name is the song, with the artist and
		// album the request, the agent or the stick's tags named for it. The
		// album is the top line, where a folder play shows the folder or the
		// album (libraryPanelHeading); a lone file has no folder, so its
		// album heads it (#1136: the ST20 showed the artist, no album).
		s.panelLibraryTrack(album, artist, req.Title)
	}
	// A finite file played on its own has nothing watching it end. The box
	// finishes the bytes and freezes in PLAY_STATE (#380), so the app, the
	// remote and the speaker's display kept showing a 2:07 track playing six
	// minutes later, until the auto-off timer cut in (#844). A FOLDER is fine
	// because the queue watcher calls the end; the single play stops the queue
	// by design, so it gets its own watch. Radio is excluded: it has no end.
	if playDirect {
		s.armSingleTrackEnd(singleTrack{
			boxURL: playURL, title: req.Title, art: req.Icon, mime: mime, meta: meta,
			dur:    time.Duration(req.DurationSec) * time.Second,
			artist: artist, album: album,
		}, playGen)
		// Remembered so a key saved from this play keeps the length even
		// when the saving app does not send it (#978).
		s.trackLens.put(req.URL, time.Duration(req.DurationSec)*time.Second)
	}
	// Recently-played (#135): a network-library file carries a MIME; radio does
	// not. Record the original URL as the replayable card target, not the proxy.
	if req.Mime != "" {
		s.recentNoteLibraryTrack(req.URL, req.Title, req.Icon, mime, req.DurationSec, artist, album)
	} else {
		s.recentNoteCard("radio", req.URL, req.Title, req.Icon, req.URL, "", req.Homepage, "")
	}
	// radio-browser click-tracking moved app-side (the app fires RadioClick
	// when it starts playback) so the box no longer needs the radiobrowser pkg.
	writeJSON(w, http.StatusOK, map[string]string{"status": "playing", "url": req.URL})
}

// handlePlaySlot is the HTTP adapter of POST /api/play/<slot>: it decodes the
// slot, calls playSlot and renders the answer. Every status code and body is
// pinned (see playRefusal); the logic lives in playSlot so the in-process
// recalls (alarms, the stuck-buffer rescue, the idle re-push, the resume
// repair) share it without going through HTTP.
func (s *Server) handlePlaySlot(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	slotStr := strings.TrimPrefix(r.URL.Path, "/api/play/")
	slot, err := strconv.Atoi(slotStr)
	if err != nil {
		writePlayRefusal(w, s.invalidSlotRefusal())
		return
	}
	// Name the client: the in-process recalls (alarms, rescues, the double
	// press) share playSlot and log the same lines, so without this a preset
	// nobody remembered starting could not be tied to an app or a phone (#1339).
	s.logger.Info("preset slot recall (app): request", "slot", slot,
		"from", r.RemoteAddr, "ua", r.UserAgent())
	res, ref := s.playSlot(r.Context(), slot)
	if ref != nil {
		writePlayRefusal(w, ref)
		return
	}
	writeJSON(w, http.StatusOK, res.body())
}

// PlaySlotForKey recalls slot exactly the way the app's POST /api/play/<slot>
// does, for a hardware key that asks for a preset the speaker itself does not
// hold: the second row (slots 7..12, #1110), reached by pressing a key twice.
// It returns the preset's name on success, or the refusal as an error.
func (s *Server) PlaySlotForKey(ctx context.Context, slot int) (string, error) {
	res, ref := s.playSlot(ctx, slot)
	if ref != nil {
		if ref.Code != "" {
			return "", fmt.Errorf("recall refused (%d %s): %s", ref.Status, ref.Code, ref.Error)
		}
		return "", fmt.Errorf("recall refused (%d): %s", ref.Status, ref.Error)
	}
	return res.Name, nil
}

// recallUnavailable is the pair of 503s a recall answers before it looks at
// the slot: no renderer, no preset store. Called with boxCmdMu held.
func (s *Server) recallUnavailable() *playRefusal {
	if s.renderer == nil {
		return textRefusal(http.StatusServiceUnavailable, "renderer not configured")
	}
	if s.presets == nil {
		return textRefusal(http.StatusServiceUnavailable, "presets store not initialized")
	}
	return nil
}

// invalidSlotRefusal keeps the answer order of the old handler for a slot
// that is not a number: the 503s come first, then 400 "invalid slot".
func (s *Server) invalidSlotRefusal() *playRefusal {
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if ref := s.recallUnavailable(); ref != nil {
		return ref
	}
	return textRefusal(http.StatusBadRequest, "invalid slot")
}

// playSlot recalls a preset slot the way the app's POST /api/play/<slot> does
// and reports either what started or why it was refused. It takes boxCmdMu
// itself, so a caller must not hold it (maybeRePush and repairResume order
// themselves around that). ctx is the caller's: the box-facing steps are
// detached from it below (#252), the same as for the HTTP request before.
func (s *Server) playSlot(ctx context.Context, slot int) (playResult, *playRefusal) {
	// Stamped before the lock: a recall still in flight must see this press
	// even while it waits behind the one holding boxCmdMu.
	s.noteSlotPress()
	// Whatever the slot's last press ended with in the background is no
	// longer news once it is pressed again (keyoutcome.go).
	s.clearKeyOutcome(slot)
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if ref := s.recallUnavailable(); ref != nil {
		return playResult{}, ref
	}
	p, ok := s.presets.Get(slot)
	if !ok {
		return playResult{}, textRefusal(http.StatusNotFound, "preset not configured")
	}
	// Refuse a Spotify recall that cannot succeed BEFORE touching the speaker.
	//
	// Everything below wakes the box, and the firmware resumes its last station
	// on power-on, so a recall that was going to be refused anyway started key
	// 6 playing while key 1 showed an error (#948). The undo that then stopped
	// it again was a race STR kept losing. These three preconditions need
	// nothing from an awake speaker, so asked here they cost one local probe
	// and the box stays asleep.
	if ref := s.recallRefusal(slot, &p); ref != nil {
		return playResult{}, ref
	}
	// Half of an incomplete stereo pair cannot start anything; waking it and
	// waiting is what used to run every recall into the app's timeout.
	if ref := s.incompletePairRefusal(); ref != nil {
		return playResult{}, ref
	}
	// Nor can the following half of a healthy one: its firmware accepts the
	// push and plays nothing (stereofollower.go).
	if ref := s.stereoFollowerRefusal(); ref != nil {
		return playResult{}, ref
	}
	// A key saved as a station whose stream is a file on a music server that
	// is off: refused before the wake, and nothing is filed (#1871).
	if ref := s.radioKeyOfflineServerRefusal(ctx, slot, p); ref != nil {
		return playResult{}, ref
	}
	// An explicit preset recall overrides any earlier stop latch and anchors the
	// standby-flip discriminator (#419). Before the wake: the wake itself can
	// flip the source states around.
	s.NoteUserPlay()
	// Was the speaker asleep? Read it BEFORE the wake, because the wake is what
	// changes the answer.
	//
	// The firmware resumes whatever it played last when it is powered on, and a
	// recall of a sleeping speaker powers it on. A recall that then fails leaves
	// the speaker playing a DIFFERENT key than the one that was pressed: key 1
	// asked for, key 6 playing, an error on key 1 (#948, where the resumed
	// station started 1.6 s before the recall itself ran).
	//
	// Only STANDBY qualifies. On a speaker that was already playing, stopping
	// after a failed recall would take away music the user put on deliberately.
	srcBefore := strings.TrimSpace(s.boxSourceNow())
	wokeFromStandby := strings.EqualFold(srcBefore, "STANDBY")
	recallDelivered := false
	// The level comes back only after a failed recall has stopped the resumed
	// station, so that station is never heard either way.
	playSent := func(bool) {}
	defer func() {
		if wokeFromStandby && !recallDelivered {
			s.undoWakeAutoResume(slot)
		}
		playSent(recallDelivered)
	}()
	if wokeFromStandby {
		srcBefore = "STANDBY"
	}
	// Muted through the wake, so the station the speaker resumes on its own
	// is not heard before the key's (#1557, newplaywake.go).
	playSent = s.ensureBoxReadyForNewPlay(ctx, nowPlayingSnapshot{Source: srcBefore},
		streamproxy.NewPlayTarget{Slot: slot, URLs: []string{p.StreamURL}})
	// recallStart anchors the verify's stand-down decision: a deliberate user
	// stop/pause/power-off that arrives AFTER this moment must end the verify
	// retries (the rolling userStopWindow alone expires between the 5s ticks).
	recallStart := time.Now()
	// Detach every box-facing step of this recall from the request context
	// (#252): the standby wake above can outlast the app's HTTP timeout, and a
	// caller that gave up must not cancel the playback it asked for mid-start.
	// Previously only the radio branch was detached; the Spotify, library and
	// queue recalls still died with "context canceled" after a slow wake.
	playCtx, playCancel := context.WithTimeout(context.WithoutCancel(ctx), playDetachTimeout)
	defer playCancel()
	// playFailed is the 502 every branch answers when the speaker did not take
	// what it was handed, or the 409 box-grouped when it refused as a follower.
	playFailed := func(msg string, err error) *playRefusal {
		if isGroupedRejection(err) {
			return s.groupedPlayRefusal(err)
		}
		return jsonRefusal(http.StatusBadGateway, map[string]any{
			"error": msg, "detail": guessErrorReason(err),
			"slot": slot, "name": p.Name,
		})
	}
	// A queue preset (a saved DLNA folder) recalls into the agent play-queue
	// instead of the single-URL play below: reload its ordered tracks with the
	// key's play mode, starting on a random song when shuffled and on the
	// first otherwise. We already hold boxCmdMu, so use the *Locked variant
	// (startQueue would re-lock and deadlock).
	if p.Type == "queue" {
		// A press of the key whose folder plays starts it from the top;
		// any other continues it where it stopped (#1745).
		playing := s.queuePlaysSlot(slot)
		// Emptiness was answered before the wake, in recallRefusal.
		// The tracks carry the music server's address, so a server that moved
		// takes every folder key with it (#977). Put the key on the address the
		// server answers at now before the queue is built from it.
		if dead := s.healQueuePresetIfMoved(playCtx, slot, &p); dead != nil {
			return playResult{}, s.libraryKeyRefusal(slot, p.Name, dead)
		}
		items := presetItemsToQueue(p.Items)
		// The same shuffle and repeat the hardware key starts this folder
		// with: the sticky play mode when one was chosen (#1765).
		shuffle, rep := s.folderKeyPlayMode(p)
		s.logger.Info("preset slot recall (app): queue", "slot", slot, "tracks", len(items), "shuffle", shuffle, "repeat", rep.String())
		// Bind the slot before the queue starts so a box-native /stream/<slot>
		// fetch racing this app-initiated recall can hold for the first track
		// (mirrors the hardware RecallSlot path).
		s.armQueueRecall(slot)
		card := slotQueueCard(slot, p)
		// No track picked: the folder continues where it stopped, else with
		// shuffle on it starts on a random song, as the hardware key does
		// (#490, #1745). Pinning the first song to the front of every
		// shuffled start from the app and the phone was #1701.
		if err := s.startFolderKeyLocked(playCtx, "preset slot recall (app)", slot, p, items, shuffle, rep, card, playing); err != nil {
			if ref := usbFolderRefusal(err); ref != nil {
				return playResult{}, ref
			}
			return playResult{}, playFailed("Folder could not be played", err)
		}
		recallDelivered = true
		return playResult{Slot: slot, Name: p.Name, Type: "queue"}, nil
	}
	// A single library track carries the music server's address, so a server
	// that moved takes the key with it, the way it took the folder keys (#1366,
	// #919). Put the key on the address the server answers at now before the
	// file is handed over; a radio station, a Spotify or a native key is left
	// alone (the heal does nothing for them).
	//
	// A key whose music server is off is refused with the server's name
	// instead of handing the speaker a file nobody serves (#1339). That is
	// decided here, before the queue below is stopped and Spotify is told the
	// speaker switched away, so a refused press leaves what plays untouched.
	// The same for a server that answers but no longer has the track (#919):
	// the speaker would only answer the file with AUDIO_ERROR_BAD_URL.
	if dead := s.healLibraryKeyIfMoved(playCtx, slot, &p); dead != nil {
		return playResult{}, s.libraryKeyRefusal(slot, p.Name, dead)
	}
	// Every non-queue recall replaces an active library queue. Without this the
	// queue watcher kept evaluating the OLD track's timing and, when its
	// wall-clock net tripped minutes later, yanked playback from the station
	// the user explicitly chose back to the next queue track.
	s.stopQueue("a preset that is not a queue was recalled")
	// A Pandora or iHeartRadio key: the speaker's own client plays it, so hand
	// the stored item to the speaker's /select, the same item its key holds.
	// There is no UPnP fallback: STR has no stream for these.
	if p.IsNative() {
		// The key press supersedes the previous play's verify, whether the
		// speaker takes the item or not. This branch records no last play
		// (STR has no stream to resume for a service the speaker plays
		// itself), so the generation never moved: a library track played
		// before it kept being re-pushed by its own verify, three retries over
		// the Pandora key and then a false "box wedge suspected" strike
		// (#1763). The same claim the queue and the library-key recalls make.
		s.bumpRecallGen()
		if s.spotifySwitchedAway != nil {
			s.spotifySwitchedAway(playCtx)
		}
		s.logger.Info("preset slot recall (app): native service", "slot", slot, "source", p.Native.Source, "name", p.Name)
		if err := s.selectNativeItem(playCtx, *p.Native, p.Name); errors.Is(err, errNativeServiceUnavailable) {
			s.logger.Warn("preset slot recall (app): the speaker lists this service as unavailable, not selecting it",
				"slot", slot, "source", p.Native.Source, "code", nativeServiceUnavailableCode)
			return playResult{}, jsonRefusal(http.StatusServiceUnavailable, map[string]any{
				"error": "The speaker's own login for this service is not working", "detail": err.Error(),
				"code": nativeServiceUnavailableCode, "slot": slot, "name": p.Name, "source": p.Native.Source,
			})
		} else if err != nil {
			s.logger.Warn("preset slot recall (app): the speaker refused the native service item",
				"slot", slot, "source", p.Native.Source, "err", err)
			// Not through playFailed: the detail is the raw error, the body
			// carries a code, and the box-grouped mapping never applied here.
			return playResult{}, jsonRefusal(http.StatusBadGateway, map[string]any{
				"error": "The speaker could not start this station", "detail": err.Error(),
				"code": "native-select-refused", "slot": slot, "name": p.Name,
			})
		}
		recallDelivered = true
		// Only after the speaker took the item: a refused station leaves no
		// card. NoteRecentPreset records Pandora (replayable through the
		// speaker's own client) and skips iHeartRadio.
		s.NoteRecentPreset(p)
		return playResult{Slot: slot, Name: p.Name, Type: presets.TypeNative}, nil
	}
	// Spotify presets have no playable HTTP StreamURL. Mirror the hardware-press
	// recall (cmd/agent playSpotifyPreset) so a soft recall behaves identically:
	//  1. wait out a cold go-librespot (auth not finished) instead of pointing
	//     the box at a not-yet-flowing stream, which starves and detaches after
	//     ~30s and forced the user to press the preset a second time,
	//  2. mark the recall so ServeOgg drives the new track from its start,
	//  3. point the box at THIS slot's stream first (now_playing shows the name
	//     and buffers) and load the playlist audio after, so the box buffers
	//     until audio flows.
	// Log every app-side slot recall so a remote "recall does nothing" report
	// (ST20 #45) shows the preset shape that was attempted.
	s.logger.Info("preset slot recall (app)", "slot", slot, "type", p.Type, "hasURI", p.URI != "", "account", anonymise.MaskAccount(p.Account))
	if p.Type == "spotify" && p.URI == "" {
		s.logger.Warn("spotify preset recall (app): type=spotify but empty URI, falling through to radio path", "slot", slot, "name", p.Name)
	}
	if p.Type == "spotify" && p.URI != "" {
		// The three preconditions that can refuse this recall were answered
		// before the wake, in spotifyRecallRefused. Reaching here means the
		// speaker is picked in Spotify, on Premium, and the engine is
		// configured.
		// Mark the recall and point the box at THIS slot's stream FIRST (the box
		// shows the name and buffers), then answer the request right away. The
		// slow part (waiting out a cold go-librespot + loading the playlist audio
		// + verify) runs in the background, so the box buffers until audio flows
		// instead of starving and detaching, AND the desktop POST does not block
		// on a 12s cold-start wait (which playPost would mis-report as the box not
		// being ready, i.e. "speaker is still starting").
		if s.spotifySetRecalling != nil {
			s.spotifySetRecalling()
		}
		// Arm the engine's boundary cut BEFORE the box re-fetches the stream
		// (the PlayURLMime below): the fresh attachment arrives ~1s after the
		// press and would otherwise be fed the OLD track's audio for the whole
		// context-load preamble, which the box then audibly replays before the
		// new track (the 20+s same-preset re-press, live Portable 2026-08-21).
		if s.spotifyArmRecallCut != nil {
			s.spotifyArmRecallCut()
		}
		armedAt := time.Now()
		slotURL := boxurl.SpotifySlot(slot)
		// A station the speaker plays natively swallows this push while the
		// SOAP calls answer success (#1065), so the shared helper stops it
		// first and checks the speaker really switched over.
		if err := s.pushOverNativeStation(playCtx, p.Name, func() error {
			return s.renderer.PlayURLMime(playCtx, slotURL, p.Name, p.Art, "audio/ogg")
		}); err != nil {
			s.logger.Warn("spotify preset recall (app): the speaker did not take the stream", "slot", slot, "err", err)
			return playResult{}, playFailed("Spotify stream could not be played", err)
		}
		gen := s.setLastPlay(slotURL, p.Name, p.Art, "audio/ogg")
		s.recentNoteCard("spotify", p.URI, p.Name, p.Art, p.URI, p.Account, "", "") // #135
		// normalizeSpotifyURI on recall heals presets that stored an ephemeral
		// station context before the save-side unwrap existed.
		uri, name, art, account, shuffle, repeat := normalizeSpotifyURI(p.URI), p.Name, p.Art, p.Account, p.Shuffle, p.Repeat
		go func() {
			// The caller's values travel with the recall (a recovery that
			// must keep the track, recallintent), its deadline does not: the
			// recall outlives the request that started it.
			bg := context.WithoutCancel(ctx)
			t0 := time.Now()
			warm := s.spotifyReady == nil || s.spotifyReady()
			if s.spotifyReady != nil && !s.spotifyReady() {
				s.logger.Info("spotify soft recall: waiting for go-librespot ready (cold start)", "slot", slot)
				for i := 0; i < 24 && !s.spotifyReady(); i++ {
					time.Sleep(500 * time.Millisecond)
				}
			}
			keyDenied := false
			playErr := s.spotifyPlay(bg, uri, account, shuffle, repeat)
			// The speaker has a login but Spotify was not reachable yet (a
			// network that is still settling, an engine slow to log in). One
			// more go usually finds it up (#2300: the engine logged in six
			// seconds after the press gave up), unless a newer action owns
			// the speaker by now.
			if isSpotifyNotReachable(playErr) && s.sessionlessStandDownReason(gen, recallStart) == "" {
				s.logger.Warn("spotify recall: Spotify is not reachable yet although the speaker has a login, trying once more", "slot", slot)
				playErr = s.spotifyPlay(bg, uri, account, shuffle, repeat)
			}
			if playErr != nil {
				// An audio-key denial means Spotify refuses this account/session
				// the decryption keys: every additional Play just triggers
				// another engine skip-storm (one key request per track) and feeds
				// the account throttle that keeps the denial alive (429, field
				// 2026-07-26: 51-track storms per press). Remember it so the
				// verify below never fires the recovery re-Play into that state.
				// Asked of the error itself, not of its wording: the engine has
				// two messages for a refused key and only one of them says
				// "audio key denied" (spotifykeydenied.go, #1947).
				keyDenied = isSpotifyKeyDenied(playErr)
				if isNoSpotifySession(playErr) || isSpotifyNotReachable(playErr) {
					// The app's answer to this press went out long ago: the
					// outcome is what tells it why the key fell silent (#2318).
					if s.abandonSessionlessRecall(gen, recallStart, slot, isSpotifyNotReachable(playErr)) {
						s.NoteSpotifyKeyOutcome(slot, playErr, recallStart)
					}
					return
				}
				s.logger.Warn("spotify play (initial) failed, will verify+retry", "slot", slot, "err", playErr, "keyDenied", keyDenied)
			}
			// A refused audio key, or a key that played with the speaker's
			// current account because Spotify refused its own: said to the
			// app, unless a newer action owns the speaker by now.
			if s.sessionlessStandDownReason(gen, recallStart) == "" {
				s.NoteSpotifyKeyOutcome(slot, playErr, recallStart)
			}
			s.logger.Info("spotify soft recall: context load issued", "slot", slot, "warm", warm, "loadAfterMs", time.Since(t0).Milliseconds())
			// The context loaded: once its track boundary lands in the
			// forwarded stream, re-push the box IF stale audio reached its
			// buffer anyway (with the cut working, the common case needs no
			// push at all). Skipped on a failed play: no boundary is coming,
			// the verify below owns recovery.
			if playErr == nil {
				go s.reattachAfterRecall(gen, recallStart, slot, armedAt)
			}
			s.verifyRecall(gen, recallStart, slotURL, func(ctx context.Context, lastAttempt bool) {
				// Re-point the box at the stream WITHOUT re-Play on the early
				// tries: ServeOgg resumes go-librespot on attach, so this
				// re-attaches without reshuffling/restarting the track (a re-Play
				// every retry was the "same song restarts a few seconds in" bug,
				// fixed for hardware in v0.7.4 but previously still present here).
				// Only the last attempt does a full re-Play, to recover a genuine
				// cold-boot auth race where the playlist never loaded at all - and
				// never on an audio-key denial, where it would only amplify the
				// skip storm.
				// A playlist the engine already holds keeps its song: a re-Play
				// would pick a new random song of a shuffle preset, shown in the
				// Spotify app as a skip nobody heard (ST30, 2026-11-02).
				if lastAttempt && !keyDenied {
					if s.spotifyHoldsContext != nil && s.spotifyHoldsContext(ctx, uri) {
						s.logger.Warn("spotify recall (app) not playing, the engine holds the playlist; re-pointing the box and keeping the loaded song (no re-Play)", "slot", slot)
					} else {
						_ = s.spotifyPlay(ctx, uri, account, shuffle, repeat)
					}
				}
				_ = s.renderer.PlayURLMime(ctx, slotURL, name, art, "audio/ogg")
			}, s.spotifyStreaming)
		}()
		recallDelivered = true
		return playResult{Slot: slot, Name: p.Name, Type: "spotify"}, nil
	}
	// Radio recall: tell Spotify the box switched away so its #14 auto-attach
	// does not yank the box back to a still-advancing go-librespot.
	if s.spotifySwitchedAway != nil {
		s.spotifySwitchedAway(playCtx)
	}
	// A library preset (saved from the Library tab, so Source is set) points at a
	// finite file on a LAN media server. Recall it like the Library play path:
	// hand the box the file directly with its codec MIME, bypassing the radio
	// stream proxy that stalls a FLAC on Range and garbles it on EOF (#139). The
	// MIME is re-derived from the URL because the preset store does not keep it;
	// an unknown extension falls through to the proxy path unchanged.
	// A custom URL preset joins this path only when a probe shows its URL is a
	// finite, seekable file (#830, customfile.go); a station ending in .mp3
	// stays on the proxy. The key was healed above, before the queue stopped.
	if mime := s.directFileMime(playCtx, p); mime != "" {
		s.logger.Info("preset slot recall (app): direct library file", "slot", slot, "mime", mime, "custom", p.Source == "")
		// The app path already holds boxCmdMu here (playSlot), as the MIME
		// probe above does; keyLengthCheckBudget bounds the wait.
		length := s.keyRecallLength(playCtx, p, mime)
		if err := s.playLibraryFilePresetLocked(playCtx, p, mime, length, recallStart); err != nil {
			return playResult{}, playFailed("Track could not be played", err)
		}
		// #135, with the artist and album the recall just played it under.
		keyArtist, keyAlbum, _ := s.keyTrackLabel(p)
		s.recentNoteLibraryTrack(p.StreamURL, p.Name, p.Art, mime, int(length.d/time.Second), keyArtist, keyAlbum)
		recallDelivered = true
		return playResult{Slot: slot, Name: p.Name}, nil
	}
	// Use the stream proxy URL so playback continues even after token
	// expiry (Bose sees the stable loopback URL).
	playURL := boxurl.StreamSlot(slot)
	// Start it the way the speaker's own key would, when this speaker can take
	// the native form. Otherwise the app path pushes UPnP over a station the
	// speaker is already playing natively, which drops the audio and flips the
	// source back to the form the native work exists to avoid. Falls through to
	// the UPnP push on any refusal, so a speaker that cannot do this keeps
	// exactly today's behaviour. See nativeselect.go.
	if loc := s.nativePresetLocation(p.Name, s.nativeStationURL(slot, playURL, p.StreamURL), p.Art); loc != "" {
		if err := s.selectNativeStation(playCtx, loc, p.Name); err == nil {
			s.logger.Info("preset slot recall (app): started natively, the speaker fetches the stream itself",
				"slot", slot, "name", p.Name)
			// Still record it as the last play: the power-on resume reads this,
			// and skipping it would silently cost the user their "switch on and
			// the last station comes back" behaviour.
			s.setLastPlay(playURL, p.Name, p.Art, upnp.MimeForCodecOrURL(p.Codec, p.StreamURL))
			s.recentNoteCard("radio", p.StreamURL, p.Name, p.Art, p.StreamURL, "", p.Homepage, "") // #135
			recallDelivered = true
			return playResult{Slot: slot, Name: p.Name}, nil
		} else {
			s.logger.Warn("preset slot recall (app): the speaker refused the native station, falling back to the UPnP push",
				"slot", slot, "name", p.Name, "err", err)
		}
	}
	// A preset saved from an AAC/HE-AAC station carries its codec: label the
	// stream audio/aac in the DIDL so the box picks the right decoder. The
	// fixed audio/mpeg label made those stations play silence (#252). A preset
	// stored without a codec falls back to reading it off the station URL.
	mime := upnp.MimeForCodecOrURL(p.Codec, p.StreamURL)
	playErr := s.playWithWrongStateRepair(playCtx, playURL, p.Name, p.Art, mime)
	if playErr != nil {
		// Log the failed radio recall: this 502 used to be returned with no
		// agent-side trace at all, so a remote diagnostic bundle showed a recall
		// that apparently never happened (#252).
		s.logger.Warn("preset slot recall (app): radio play failed",
			"slot", slot, "name", p.Name, "playURL", playURL, "err", playErr)
		return playResult{}, playFailed("Station could not be played", playErr)
	}
	gen := s.setLastPlay(playURL, p.Name, p.Art, mime)
	s.recentNoteCard("radio", p.StreamURL, p.Name, p.Art, p.StreamURL, "", p.Homepage, "") // #135
	name, art := p.Name, p.Art
	go s.verifyRecall(gen, recallStart, playURL, func(ctx context.Context, _ bool) {
		if mime != "" {
			_ = s.renderer.PlayURLMime(ctx, playURL, name, art, mime)
		} else {
			_ = s.renderer.PlayURL(ctx, playURL, name, art)
		}
	}, nil)
	recallDelivered = true
	return playResult{Slot: slot, Name: p.Name}, nil
}

// setLastPlay records the box-facing stream + metadata for the auto-re-push. A
// fresh play resets the re-push state (rePushes=0, failed=false), so a stream
// that was previously declared dead gets a clean slate when the user plays it
// again. It returns the new recall generation; a recall passes it to
// verifyRecall so the verify stands down as soon as a later play bumps it.
func (s *Server) setLastPlay(boxURL, title, art, mime string) uint64 {
	return s.recordLastPlay(&lastPlayInfo{boxURL: boxURL, title: title, art: art, mime: mime})
}

// setLastPlayMeta is setLastPlay for a station started from the app or the
// phone page, which also knows the station's homepage, codec and bitrate. The
// record keeps them so a later hold that saves what plays stores the same
// station the "+" button would have (#1467).
func (s *Server) setLastPlayMeta(boxURL, title, art, mime, homepage, codec string, bitrate int) uint64 {
	return s.recordLastPlay(&lastPlayInfo{boxURL: boxURL, title: title, art: art, mime: mime,
		homepage: homepage, codec: codec, bitrate: bitrate})
}

func (s *Server) recordLastPlay(lp *lastPlayInfo) uint64 {
	lp.ts = time.Now()
	// record also re-arms the auto-resume crash-loop guard (#381): a fresh
	// play is an explicit user "play this" and may well be a different stream.
	gen, newStream := s.play.record(lp)
	// A station start opens its volume-levelling session (stationvolume.go).
	s.noteStationVolumePlay(lp)
	// The track on the panel belonged to the previous stream: the new one's
	// name replaces it until its first song is known. The same stream pushed
	// again keeps it (its title is not reported again), unless the panel has
	// nothing for it: after an agent restart (the record came back from NAND)
	// or once the stream ended (the speaker was switched off), the same
	// station played again showed nothing until the song changed (live
	// ST20 and Portable, 2026-11-02). Synchronous, so it cannot land after the
	// new stream's first title.
	if newStream {
		s.panelNewStream(lp.boxURL, lp.title)
	} else if s.panelStale() {
		s.panelSameStreamAgain(lp.boxURL, lp.title, s.play.icyTitle())
	}
	// Persist so the power-on resume survives an agent restart over a long
	// standby (#119). Plays are user-paced, so this is a rare, cheap NAND write.
	s.persistLastPlay(lp, 0, time.Time{})
	// If this speaker leads a mirror group, bring the others onto the new
	// stream now rather than at the next 5-minute reconcile. See
	// kickMirrorAfterPlay for why that wait reads to users as a lost group.
	s.kickMirrorAfterPlay()
	return gen
}

// persistedLastPlay is the on-NAND shape of the last-played stream (the resume
// target). The runtime re-push counters are deliberately omitted: a reload is a
// fresh start. The auto-resume guard counters (#381) ARE persisted: they exist
// precisely to survive the reboot a crashing resume causes.
type persistedLastPlay struct {
	BoxURL string    `json:"boxURL"`
	Title  string    `json:"title"`
	Art    string    `json:"art"`
	Mime   string    `json:"mime"`
	TS     time.Time `json:"ts"`
	// ResumeAttempts / LastResumeAt: the auto-resume crash-loop guard state
	// (#381, see resume_guard.go). Absent in files from older agents, which
	// unmarshals to the zero values = guard disarmed.
	ResumeAttempts int       `json:"resumeAttempts,omitempty"`
	LastResumeAt   time.Time `json:"lastResumeAt,omitzero"`
	// Homepage, Codec, Bitrate: the station facts of an app or phone play
	// (setLastPlayMeta), so a hold after an agent restart still saves them
	// (#1467). Absent in files from older agents.
	Homepage string `json:"homepage,omitempty"`
	Codec    string `json:"codec,omitempty"`
	Bitrate  int    `json:"bitrate,omitempty"`
	// Artist, Album: the label of a single library file (#1839), so the
	// power-on resume after an agent restart still names it. Absent in files
	// from older agents and for every other play.
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
}

// persistLastPlay writes the resume target to NAND durably (fsync + rename), so
// a power loss mid-write cannot leave a torn OR zero-byte file. A plain
// write+rename left last-play.json at 0 bytes after an overnight standby
// power-cut (the same loss that wiped presets.json, 2026-07-15). Best-effort,
// no-op without a configured path.
func (s *Server) persistLastPlay(lp *lastPlayInfo, resumeAttempts int, lastResumeAt time.Time) {
	if s.lastPlayPath == "" || lp == nil {
		return
	}
	b, err := json.Marshal(persistedLastPlay{BoxURL: lp.boxURL, Title: lp.title, Art: lp.art, Mime: lp.mime, TS: lp.ts,
		ResumeAttempts: resumeAttempts, LastResumeAt: lastResumeAt,
		Homepage: lp.homepage, Codec: lp.codec, Bitrate: lp.bitrate,
		Artist: lp.artist, Album: lp.album})
	if err != nil {
		return
	}
	// Warn, not Debug: on a full NAND this is the ONLY trace of why the
	// power-on resume has no station to bring back after the next standby
	// (#119, ST30 with a full /mnt/nv).
	if err := atomicfile.WriteFile(s.lastPlayPath, b, 0o644); err != nil {
		s.logger.Warn("last-play persist failed", "err", err)
	}
}

// loadLastPlay restores the persisted resume target at agent start, so a power
// press after an overnight standby (which often restarts the agent) still brings
// the last station back instead of leaving the box on its native "Preset not
// assigned" (#119 Klaus). Best-effort; absent/corrupt is just no resume target.
func (s *Server) loadLastPlay() {
	if s.lastPlayPath == "" {
		return
	}
	b, err := os.ReadFile(s.lastPlayPath)
	if err != nil {
		return
	}
	var p persistedLastPlay
	if json.Unmarshal(b, &p) != nil || p.BoxURL == "" || p.TS.IsZero() {
		return
	}
	// The auto-resume guard count comes back with it (#381): after a
	// crash-caused reboot this is what tells the automatic resume it is looping.
	s.play.restore(&lastPlayInfo{boxURL: p.BoxURL, title: p.Title, art: p.Art, mime: p.Mime, ts: p.TS,
		homepage: p.Homepage, codec: p.Codec, bitrate: p.Bitrate,
		artist: cleanTrackText(p.Artist), album: cleanTrackText(p.Album)}, p.ResumeAttempts, p.LastResumeAt)
	s.logger.Info("last-play restored from NAND for power-on resume", "title", p.Title, "ageMin", int(time.Since(p.TS).Minutes()), "resumeAttempts", p.ResumeAttempts)
}

// NoteLastPlay records a stream the agent pushed to the box OUTSIDE the webui
// (the hardware preset recall in cmd/agent goes straight to the renderer). It
// lets the auto-re-push (#4) and the power-button wake-resume work for hardware
// presses too, which otherwise left lastPlay unset and the box un-resumable.
// It returns the new recall generation so the hardware verify can stand down
// as soon as a later play (hardware or app) supersedes it, mirroring the soft
// path's verifyRecall.
func (s *Server) NoteLastPlay(boxURL, title, art, mime string) uint64 {
	// A hardware recall is by definition a non-queue play (cmd/agent routes a
	// queue preset through RecallSlot, which never reaches here): drop any
	// active library queue so its watcher does not advance over the user's new
	// choice minutes later.
	s.stopQueue("a hardware preset key was pressed")
	return s.setLastPlay(boxURL, title, art, mime)
}

// NoteNativeLastPlay is NoteLastPlay for a native radio preset the firmware
// activated by itself. The record is the same, so the power-on resume and the
// drop recovery still know what is playing, but it is marked as the box's own
// doing. The firmware's power-on resume of a native station arrives as exactly
// this frame, and counting it as the user's play is what made the zone form
// carry a group wake's self-resume into every room (fleet run 2026-10-04).
//
// The same frame is also the speaker's echo of STR's own /select. An app
// recall of a native station records its play and hands the speaker the
// item; milliseconds later the firmware announces that selection like a key
// press. Taken for the box's own doing, the user's play turned into a
// self-resume and the group-wake guard stopped the station the user had just
// started (#1339, a preset started right after a stereo pair formed out of
// standby, stopped 4 s later). So when the record already holds this very
// station as STR's own play from a moment ago, the frame changes nothing.
func (s *Server) NoteNativeLastPlay(boxURL, title, art, mime string) uint64 {
	if gen, ok := s.play.ownPlayOfWithin(boxURL, nativeSelectEchoWindow); ok {
		s.logger.Info("native preset selection: the speaker echoing STR's own play of this station, kept as the user's play",
			"title", title, "boxURL", boxURL)
		return gen
	}
	gen := s.NoteLastPlay(boxURL, title, art, mime)
	s.play.markFromBoxIfGen(gen)
	return gen
}

// nativeSelectEchoWindow is how recent STR's own play of a station must be for
// the speaker's announcement of that same station to count as its echo. The
// echo measured in #1339 came 13 ms after the record; a person pressing the
// same key again within this time asks for the station that already plays.
const nativeSelectEchoWindow = 3 * time.Second

// RecallGeneration returns the current recall generation (bumped by every
// stream push recorded via setLastPlay, hardware and app alike). The hardware
// recall verifies in cmd/agent compare it against the generation of their own
// recall: a mismatch means a newer play started and the stale verify must
// stand down instead of re-pushing its old URL over the user's newest choice
// ("pressed 2, got 1").
func (s *Server) RecallGeneration() uint64 {
	return s.play.gen()
}

// bumpRecallGen advances the recall generation without recording a lastPlay.
// Used by recall paths whose own setLastPlay only runs on success (the queue
// preset start), so the claim itself already supersedes any older verify loop.
func (s *Server) bumpRecallGen() {
	s.play.bumpGen()
}

// StandbyStoppedAfter reports whether STR saw this box's UPnP source drop to
// STANDBY (a power-off) strictly after t. The hardware recall verify anchors
// this to its press time: unlike the rolling RecentlyPoweredOff window, the
// stamp cannot expire between two verify ticks, so a power-off mid-recall
// reliably stands the re-push down for the recall's whole lifetime (#197).
func (s *Server) StandbyStoppedAfter(t time.Time) bool {
	return s.standbyStop.stoppedAfter(t)
}

// SetTransportCommandHook wires the webui's own renderer into the gabbo
// classifier's own-command excusal (boxws.NoteOwnTransportCommand): re-pushes,
// resumes and the standby-bounce clear all make the box emit STOP_STATE frames
// that must not latch a phantom user stop. No-op without a renderer.
func (s *Server) SetTransportCommandHook(fn func()) {
	if s.renderer != nil {
		s.renderer.OnTransportCommand = fn
	}
}

// SetOwnKeyHook wires the gabbo classifier's own-key stamp
// (boxws.NoteOwnKeyPress). STR's key presses on the speaker, like the STOP key
// that ends a native station before a UPnP push, make the firmware emit the
// same userActivityUpdate a person does; without the stamp that echo vetoed
// the own-command excusal and the box's STOP_STATE latched a phantom user stop
// (#1394).
func (s *Server) SetOwnKeyHook(fn func()) { s.ownKeyHook = fn }

// noteOwnKeyPress stamps one of STR's own key presses for the classifier, and
// falls back to the plain own-command stamp where no key hook is wired.
func (s *Server) noteOwnKeyPress() {
	if s.ownKeyHook != nil {
		s.ownKeyHook()
		return
	}
	if s.renderer != nil && s.renderer.OnTransportCommand != nil {
		s.renderer.OnTransportCommand()
	}
}

// --- Recently played (#135) ---
//
// These record the user's listening history into the capped, debounced ring.
// They are deliberately the only box-side work the feature adds: each call is a
// cheap in-RAM append (Add does no I/O), reusing events the agent already
// processes (play handlers, the ICY title callback, the hardware-preset gabbo
// event). All are no-ops when the recent store is not wired.

// recentNoteCard records a user-chosen source (radio station, Spotify playlist,
// NAS file) as the start of a Recently-played card. For radio and Spotify it also
// remembers the card so the live track callbacks can hang tracks under it.
func (s *Server) recentNoteCard(source, key, name, art, url, account, homepage, mime string) {
	s.recentNoteEntry(recent.Entry{Source: source, CardKey: key, CardName: name, CardArt: art, CardURL: url, Account: account, Homepage: homepage, Mime: mime})
}

// recentNoteLibraryCard records a network-library file as a Recently-played
// card together with its length, so a replay from the card can hand the length
// to the speaker and the app draws the progress bar again (#845). durationSec
// 0 means unknown and is stored as absent.
func (s *Server) recentNoteLibraryCard(key, name, art, url, mime string, durationSec int) {
	if durationSec < 0 {
		durationSec = 0
	}
	s.recentNoteEntry(recent.Entry{Source: "upnp", CardKey: key, CardName: name, CardArt: art, CardURL: url, Mime: mime, DurationSec: durationSec})
}

// recentNoteLibraryTrack is recentNoteLibraryCard for a single library file,
// whose card is the track itself: it also keeps the artist and album the play
// was labelled with, so a replay of the card names them again (#1839). Both
// may be empty.
func (s *Server) recentNoteLibraryTrack(fileURL, name, art, mime string, durationSec int, artist, album string) {
	if durationSec < 0 {
		durationSec = 0
	}
	s.recentNoteEntry(recent.Entry{Source: "upnp", CardKey: fileURL, CardName: name, CardArt: art, CardURL: fileURL,
		Mime: mime, DurationSec: durationSec, Artist: artist, Album: album})
}

// recentNotePandora records a Pandora station as a Recently-played card. The
// key is prefixed so a station reference can never merge with a radio card,
// and CardURL holds the station reference the replay hands back to
// /api/pandora/play together with itemType (#1101).
func (s *Server) recentNotePandora(location, name, itemType, art string) {
	if location == "" {
		return
	}
	s.recentNoteEntry(recent.Entry{Source: "pandora", CardKey: "pandora:" + location, CardName: name, CardArt: art, CardURL: location, ItemType: itemType})
}

// recentNoteEntry adds a card-start entry and remembers the card for the live
// track callbacks. Shared by recentNoteCard and recentNoteLibraryCard.
func (s *Server) recentNoteEntry(e recent.Entry) {
	source, key, name, art, url, account, homepage := e.Source, e.CardKey, e.CardName, e.CardArt, e.CardURL, e.Account, e.Homepage
	if s.recent == nil || key == "" {
		return
	}
	s.recent.Add(e)
	s.recentMu.Lock()
	switch source {
	case "radio":
		if key != s.recentRadioCard.key {
			// New station: the box's now-playing (ICY) text can still be the old
			// station's last song for a beat after the switch, so carry that
			// title over and suppress it as the first track under the new card
			// (#755). A re-point to the SAME station keeps the guard untouched.
			s.recentRadioStaleTrack = s.recentRadioLastTrack
			s.recentRadioLastTrack = ""
		}
		s.recentRadioCard = recentCardCtx{key: key, name: name, art: art, url: url, homepage: homepage}
	case "spotify":
		// A fresh card resets the de-dup so the playlist's first song is recorded
		// even if its name happens to match the previous card's last track.
		s.recentSpotifyCard = recentCardCtx{key: key, name: name, art: art, url: url, account: account}
	case "pandora":
		// The same carry-over guard as radio: the bus can still name the old
		// station's song for a beat after the switch (recent_pandora.go).
		if key != s.recentPandoraCard.key {
			s.recentPandoraStaleTrack = s.recentPandoraLastTrack
			s.recentPandoraLastTrack = ""
		}
		s.recentPandoraCard = recentCardCtx{key: key, name: name, art: art, url: url, itemType: e.ItemType}
	}
	s.recentMu.Unlock()
}

// recentNoteQueueCard records a DLNA folder played as an auto-advancing queue as
// the start of a "library" (upnp) Recently-played card, and remembers it so each
// track the queue pushes is hung under it (like radio ICY tracks under a station).
// The replay target is the first track's URL; clicking the card re-plays it.
//
// durationSec is the length of that first track (0 = unknown). When the app
// cannot replay the whole folder it falls back to playing the one stored URL,
// which then still gets its progress bar (#845).
//
// card.key is the queue's own identity (GET /api/queue names it); the rows go
// under card.recentKey when it is set (a folder started from a key, #1744).
func (s *Server) recentNoteQueueCard(card recentCardCtx, mime string, durationSec int) {
	s.recentMu.Lock()
	s.recentQueueCard = recentCardCtx{key: card.key, recentKey: card.recentKey, name: card.name, art: card.art, url: card.url, mime: mime, durationSec: durationSec}
	s.recentMu.Unlock()
	if s.recent == nil || card.rowKey() == "" {
		return
	}
	if durationSec < 0 {
		durationSec = 0
	}
	// The same folder started the other way in (from the Library, or from a
	// key that holds it) is the same card (#2315).
	s.recent.AddSameAs(recent.Entry{Source: "upnp", CardKey: card.rowKey(), CardName: card.name, CardArt: card.art, CardURL: card.url, Mime: mime, DurationSec: durationSec},
		s.sameFolderCard(card.rowKey()))
}

// rowKey is the Recently-played card this context files its rows under.
func (c recentCardCtx) rowKey() string {
	if c.recentKey != "" {
		return c.recentKey
	}
	return c.key
}

// recentNoteQueueTrack hangs the track the play-queue just started under the
// current folder card. No-op until a queue card has been recorded.
//
// Stored artist-first ("Artist - Title") when the media server named an artist,
// exactly like NoteRecentSpotifyTrack, so a library folder and a Spotify playlist
// read the same in both Recently-played lists instead of the folder showing a
// bare song title (#1077).
func (s *Server) recentNoteQueueTrack(track, artist string) {
	if s.recent == nil || track == "" {
		return
	}
	if artist != "" {
		track = artist + " - " + track
	}
	s.recentMu.Lock()
	c := s.recentQueueCard
	s.recentMu.Unlock()
	if c.key == "" {
		return
	}
	s.recent.Add(recent.Entry{Source: "upnp", CardKey: c.rowKey(), CardName: c.name, CardArt: c.art, CardURL: c.url, Track: track, Mime: c.mime, DurationSec: c.durationSec})
}

// recentClearQueueCard forgets the active folder card so later tracks (a single
// play, a new radio station) are not mis-attributed to a folder that has stopped.
func (s *Server) recentClearQueueCard() {
	s.recentMu.Lock()
	s.recentQueueCard = recentCardCtx{}
	s.recentMu.Unlock()
}

// recentNoteRadioTrack hangs a live radio track (the ICY StreamTitle) under the
// current radio card. No-op until a radio card has been recorded.
func (s *Server) recentNoteRadioTrack(track string) {
	if s.recent == nil || track == "" {
		return
	}
	s.recentMu.Lock()
	c := s.recentRadioCard
	// The first ICY title after a station change that still equals the previous
	// station's last song is a lagged carry-over from the box, not this
	// station's song, so drop it (#755). The guard stays armed (a repeated stale
	// title is dropped too) until a different title arrives, which spends it.
	stale := c.key != "" && s.recentRadioLastTrack == "" && track == s.recentRadioStaleTrack
	if !stale {
		s.recentRadioLastTrack = track
		s.recentRadioStaleTrack = ""
	}
	s.recentMu.Unlock()
	if c.key == "" || stale {
		return
	}
	s.recent.Add(recent.Entry{Source: "radio", CardKey: c.key, CardName: c.name, CardArt: c.art, CardURL: c.url, Track: track, Homepage: c.homepage})
}

// NoteRecentPreset records a preset recall into Recently-played. The agent's
// gabbo handler calls it for hardware presses (the hardware recall goes
// straight to the box, bypassing the webui play handlers), and the app's slot
// recall calls it for a native-service key once the speaker took the item.
func (s *Server) NoteRecentPreset(p presets.Preset) {
	if p.IsNative() {
		// Pandora replays through the speaker's own client (/api/pandora/play),
		// so its key gets a card (#1101), under the same "pandora:<location>"
		// key a Find-tab start uses, so both collapse into one card.
		// iHeartRadio has no such path yet, so a card could not replay it.
		if presets.NormalizeNativeSource(p.Native.Source) == pandoraSource {
			name := p.Name
			if name == "" {
				name = p.Native.ItemName
			}
			art := p.Native.ContainerArt
			if art == "" {
				art = p.Art
			}
			if art == "" {
				art = s.listedPandoraArt(p.Native.Location)
			}
			s.recentNotePandora(p.Native.Location, name, p.Native.ItemType, art)
		}
		return
	}
	if p.Type == "spotify" {
		s.recentNoteCard("spotify", p.URI, p.Name, p.Art, p.URI, p.Account, "", "")
		return
	}
	s.recentNoteCard("radio", p.StreamURL, p.Name, p.Art, p.StreamURL, "", p.Homepage, "")
}

// handleRecent serves this box's recently-played ring (#135), oldest-first. The
// desktop app reads every box's ring and does the merge + source-card grouping;
// the box just returns its capped list.
func (s *Server) handleRecent(w http.ResponseWriter, r *http.Request) {
	if s.recent == nil {
		if r.Method == http.MethodDelete {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": 0})
			return
		}
		writeJSON(w, http.StatusOK, []recent.Entry{})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.recent.All())
	case http.MethodDelete:
		// DELETE /api/recent?all=1            -> clear the whole ring (explicit)
		// DELETE /api/recent?cardKey=X&ts=Y   -> remove that station's card (ts names one of its rows)
		// "all=1" is REQUIRED to clear: a delete-card request with a missing/stale
		// cardKey must never fall through to wiping everything (that was the bug
		// where deleting one entry removed all older ones). Flush() now so the
		// change survives an immediate reboot instead of waiting out the debounce.
		removed := 0
		switch {
		case r.URL.Query().Get("all") == "1":
			s.recent.Clear()
		case r.URL.Query().Get("cardKey") != "":
			removed = s.recent.DeleteCardAt(r.URL.Query().Get("cardKey"), r.URL.Query().Get("ts"))
		default:
			http.Error(w, "specify all=1 to clear, or cardKey+ts to remove one card", http.StatusBadRequest)
			return
		}
		if err := s.recent.Flush(); err != nil {
			s.logger.Warn("recent: flush after delete failed", "err", err)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// undoWakeAutoResume stops what the speaker started on its own after a recall
// woke it, when that recall could not deliver the key that was asked for.
//
// The firmware resumes its last station on power-on. That is right when the
// user presses the speaker's own power button and wrong here: the user pressed
// a preset key in the app, the recall had to wake the speaker to serve it, and
// the wake handed them a different key's station instead. Leaving it playing is
// how "I pressed key 1 and key 6 started" happens (#948).
//
// Called only when the speaker was in STANDBY when the recall began, so there
// is nothing of the user's own to take away.
func (s *Server) undoWakeAutoResume(slot int) {
	if s.renderer == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	src := strings.TrimSpace(s.boxSourceNow())
	if src == "" || strings.EqualFold(src, "STANDBY") || strings.EqualFold(src, "INVALID_SOURCE") {
		return // it did not resume anything
	}
	s.logger.Info("preset recall failed after waking the speaker, stopping the station it resumed by itself",
		"slot", slot, "resumedSource", src)
	// The speaker's own player first, the UPnP transport second, in that order
	// and for the same reason handleStop does it: a station the box fetches
	// ITSELF is not on the UPnP transport at all, so a UPnP Stop against it
	// succeeds, reports success, and the music keeps playing.
	//
	// That is exactly the case this function exists for. The station a wake
	// resumes is the box's own last one, which comes back as
	// LOCAL_INTERNET_RADIO, and the first version of this shipped with only
	// renderer.Stop - so it silenced nothing on the very speakers it was
	// written for.
	if s.transportKeyFallback(ctx, "STOP") {
		return
	}
	if err := s.renderer.Stop(ctx); err != nil {
		s.logger.Warn("could not stop the auto-resumed station", "slot", slot, "err", err)
	}
}
