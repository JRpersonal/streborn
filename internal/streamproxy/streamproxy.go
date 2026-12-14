// Package streamproxy wraps third-party radio streams in a stable URL that
// Bose's UPnP player can no longer let go of.
//
// Background: many modern radio stations (1LIVE, SWR3, Rock Antenne via
// streamonkey) answer with an HTTP 302 redirect to a CDN URL carrying a
// signed token. Bose's UPnP player does follow the redirect, but holds on
// to the per-token URL. When the token expires after a few hours, the CDN
// kills the connection — Bose registers that as "stream dead" and goes into
// INVALID_SOURCE. The user's impression: "the station stops playing after a
// while".
//
// With this proxy Bose always sees the same URL
// `http://127.0.0.1:8888/stream/<slot>`. The stick agent internally resolves
// the redirect to the CDN and streams the bytes through. When the CDN kills
// the connection (token expiry), the proxy reconnects IMMEDIATELY — Bose's
// TCP connection stays open, so Bose never notices a drop.
package streamproxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/internal/internet"
	"github.com/JRpersonal/streborn/internal/netutil"
	"github.com/JRpersonal/streborn/internal/presets"
)

type Server struct {
	store  *presets.Store
	logger *slog.Logger
	client *http.Client

	// edgePins maps a station URL to the edge server a redirect resolved it to,
	// so a reconnect rebuilds the same connection rather than rolling the CDN's
	// dice again (#823). See pinEdge.
	edgeMu   sync.Mutex
	edgePins map[string]string

	failMu   sync.Mutex
	lastFail map[string]time.Time

	// errMu guards lastErr, the most recent terminal upstream failure for the
	// stream the box is (or just was) pulling. The desktop app polls
	// /api/stream-status right after starting a station so it can show a clear
	// reason ("this stream is blocked / unavailable") and automatically try
	// another radio-browser entry of the same station. Radio failures are
	// asynchronous: the box accepts the UPnP URL instantly, then the 403/503
	// only surfaces here when it pulls the bytes, so a pollable record is the
	// only way the app learns why nothing plays.
	errMu   sync.Mutex
	lastErr streamFailure

	// fetchMu guards lastFetch, the last time the BOX opened any proxied
	// stream (slot or raw). The wedge detector uses it to tell "the box never
	// even pulled the URL it accepted" (control stack wedged, needs a
	// power-cycle) apart from "the box pulled it and the station failed".
	// slotFetch records the same moment PER preset slot, stamped only after
	// the slot validated and the store served a preset. The hardware recall
	// verify keys its success signal off the slot it pushed: the global stamp
	// let ANY proxied fetch (another slot's reconnect, a zone follower, even a
	// 404) certify a failed recall as healthy at the first tick, so no retry
	// ran and wedge strikes were falsely cleared (#252: station on the
	// display, no audio, clean log).
	fetchMu   sync.Mutex
	lastFetch time.Time
	// openFetches counts proxied stream connections currently being served
	// (slot or raw). While one is open, LastActivity reports activity "now":
	// the box is demonstrably pulling audio this very moment, regardless of
	// how long ago the connection was OPENED.
	openFetches int
	slotFetch   [presets.MaxSlot + 1]time.Time // index 1..12 (both rows): when the box last OPENED the slot
	// slotFetchEnd / slotOpen make the per-slot signal liveness-aware: a
	// 36ms-2.4s fetch that dies in the box's re-login source bounce used to
	// satisfy "opened since the press" and certified a dead recall as healthy
	// (field bundles 2026-07-22). A recall counts as pulled only while a
	// connection is OPEN or after it served a sustained stretch.
	slotFetchEnd [presets.MaxSlot + 1]time.Time
	slotOpen     [presets.MaxSlot + 1]int

	// boxStateFn reports a speaker-side condition that makes every station
	// fail ("wedged", "login-error"; "" = fine). Wired to webui.BoxStateHint;
	// surfaced in /api/stream-status so the app can distinguish a box problem
	// from a station problem. nil-safe.
	boxStateFn func() string

	// queueLiveURLFn resolves the CURRENT track URL for a queue preset the box
	// natively activated as /stream/<slot>, plus whether a queue (re)call for
	// that slot is still landing. Wired to webui.QueueLiveURL. nil-safe.
	queueLiveURLFn func(slot int) (url string, recalling bool)
	// queueStandInFn reports that a folder start for slot is in flight and
	// the key's box-native /stream/<slot> station is only a stand-in the
	// start replaces: the returned channel closes when the folder's first
	// song was handed over. nil: no start in flight. Wired to
	// webui.QueueStandInSilence (queuestandin.go). nil-safe.
	queueStandInFn func(slot int) <-chan struct{}
	// holdMissingSlotFn reports that STR is waking this speaker for a group
	// right now. A fetch for a slot with nothing playable is then fed silence
	// instead of a 404 (see silence.go). Nil: always 404.
	holdMissingSlotFn func() bool

	// netMu guards a briefly-cached verdict on whether the SPEAKER itself can
	// reach the public internet. It lets /api/stream-status tell "this one
	// station is unreachable" apart from "the speaker has no internet at all"
	// (a box that landed on a dead Wi-Fi fails EVERY station this way, #375).
	netMu      sync.Mutex
	netCheckAt time.Time
	netOnline  bool

	// brMu guards the detected bitrate of the stream currently being
	// proxied. We learn it from the upstream Icecast/Shoutcast "icy-br"
	// header (exact, instant) or, when that is absent, by measuring
	// steady-state throughput. radio-browser's catalogue bitrate is often
	// missing or wrong, so this real value is what the UI shows for
	// now-playing. measuredBr locks in the value per stream URL so an
	// internal reconnect (token expiry) reuses it instead of re-measuring
	// and producing a different number on every UI poll.
	brMu       sync.Mutex
	curBitrate int
	curURL     string
	measuredBr map[string]int

	// onDisconnect, if set, is called when the Bose renderer closes a stream.
	// The argument is the last upstream error (nil = upstream was healthy, so
	// the box dropped the stream itself). Used by the auto-re-push.
	onDisconnect func(upstreamErr error)

	// onUpstreamDrop, if set, is called when the station's connection broke
	// or stalled mid-stream and the proxy has to reconnect (noteReconnect,
	// reason read-fail). The agent uses it to check whether the speaker's
	// Wi-Fi signal was weak at that moment. Never called for a clean EOF,
	// which is usually a CDN token running out rather than the speaker's link.
	onUpstreamDrop func()

	// titleMu guards the live ICY StreamTitle of the stream being proxied.
	// We always request ICY metadata from the upstream, de-interleave it out
	// of the byte stream the box receives (so the box gets clean audio), and
	// surface the parsed StreamTitle here. curTitleURL pins the title to its
	// stream so a station switch clears a stale title instead of showing the
	// previous station's track.
	titleMu     sync.Mutex
	curTitle    string
	curTitleURL string
	// curRawTitle is curTitle as the station sent it, before a per-station
	// artist/title swap (titleswap.go), so flipping the flag can re-derive
	// the live title at once.
	curRawTitle string
	// swap is the per-station "artist and title are the wrong way round"
	// flag store (titleswap.go).
	swap titleSwapStore
	// charsets remembers, per station, which code page its titles that are
	// not UTF-8 are in (titlecharset.go).
	charsets titleCharsets
	// titleGens counts handler starts per stream URL so a handler that ends
	// can tell whether a successor already took the same stream over (see
	// clearTitleOnEnd; the wipe is delayed and cancelled by a takeover).
	titleGens map[string]uint64
	// onTitle, if set, is called whenever the live StreamTitle changes to a
	// non-empty value. Used to push the radio track text to the box display.
	onTitle func(title string)
	// onTitleEnd, if set, is called when the proxy stopped carrying the
	// stream whose title it had (no successor within titleEndGrace). Used to
	// take the track off the speaker's panel.
	onTitleEnd func()
	// spotifyTitle, if set, returns the live Spotify song (the combined
	// "Artist - Title" plus its components) and true while a Spotify stream is
	// the speaker's current playback. A Spotify preset key streams through the
	// proxy as a /spotify/ URL that carries no ICY StreamTitle, so curTitle is
	// empty and /api/stream/title would answer with nothing; this is the
	// fallback the handler consults in that one case. A plain func value (not
	// an import of internal/webui) so streamproxy stays free of that dependency
	// and no import cycle forms. Guarded by titleMu like the title fields it
	// stands beside.
	spotifyTitle func() (SpotifyTitleMeta, bool)
	// onUpstreamFailure, if set, is called with every terminal upstream
	// failure: the upstream URL and its HTTP status (0 for a network-level
	// failure). The play queue ends a track the media server answers 404/410
	// for at once. Set once at wiring time.
	onUpstreamFailure func(url string, code int)

	// withheld holds the slots whose fetch the proxy refuses for a moment
	// because a replace-mode webhook took the key's press over (withhold.go).
	withheld withheldSlots

	// gapMu guards lastByteToBox, the wall-clock time the proxy last handed
	// audio bytes to the box on the current stream. The reconnect loops read it
	// at the top of each retry to log how long the box went without audio: a gap
	// over ~1s is the audible dropout users report (#185).
	gapMu         sync.Mutex
	lastByteToBox time.Time

	// upstreamStallAfter is how long the copy loop tolerates being blocked
	// inside an upstream Read before the stall watchdog closes the
	// connection to force a reconnect. A field rather than a const so the
	// backpressure regression test can shrink it; New sets the production
	// value. upstreamStallMax is how far the watchdog may stretch that when
	// the box's estimated buffer (boxBuf) allows it; see stall.go.
	upstreamStallAfter time.Duration
	upstreamStallMax   time.Duration
	boxBuf             boxBuffer
	// tail is the newest audio the box received, so a reconnect can resume
	// on the exact next byte of the new connection's burst (burst.go).
	tail spliceTail

	// held is the station connection kept open after the box let go of it,
	// so a fetch of the same station moments later needs no dial (held.go).
	// heldFor is how long it is kept; 0 turns holding off.
	heldMu  sync.Mutex
	held    *heldConn
	heldFor time.Duration

	// newPlay silences the station a woken speaker resumes by itself while
	// STR starts something new on it (newplaygate.go).
	newPlay newPlayGate

	// radio stream health: cross-reconnect counters behind the
	// radio_stream_health debug section and one consolidated WARN per upstream
	// disconnect. The per-handler reconnect attempt counter resets on every
	// fresh box connection, so a reporter chasing intermittent dropouts (a CDN
	// that expires its token every couple of minutes, or a flaky box uplink)
	// cannot see the rate from the log alone. These persist across reconnects
	// and reset only when the station itself changes.
	healthMu             sync.Mutex
	reconnectCount       int64
	lastDisconnectReason string
	lastGapMs            int64
	healthURL            string
	// playingSince is when the current station started through the proxy, so a
	// bundle can say "playing for three hours without a drop" instead of
	// showing an empty section for a stream that is perfectly fine.
	playingSince   time.Time
	forwardedBytes int64
	// deliveredAny records whether ONE byte of this station has ever reached
	// the speaker. Without it playingSince is a measure of how long the box
	// was told to play, which is not the same thing and reads as the same
	// thing: a speaker that had failed fifteen times in a row reported 314
	// seconds of healthy playback (2026-09-27).
	deliveredAny bool
	// lastConnBytes / lastConnDur describe the most recent upstream
	// connection, so the retry loops can tell "this one played for a while and
	// then the token expired" from "this one failed immediately". See
	// noteConnResult.
	lastConnBytes int64
	lastConnDur   time.Duration
}

// SetOnDisconnect registers a callback invoked whenever the box closes a
// proxied stream (raw or slot). Set once at wiring time.
func (s *Server) SetOnDisconnect(fn func(upstreamErr error)) { s.onDisconnect = fn }

// SetOnUpstreamDrop registers a callback invoked when a station's connection
// broke or stalled mid-stream (see onUpstreamDrop). It must not block: it runs
// on the stream copy path. Set once at wiring time.
func (s *Server) SetOnUpstreamDrop(fn func()) { s.onUpstreamDrop = fn }

// SetQueueLiveURLFn wires the queue-preset live-track resolver (see queueLiveURLFn).
func (s *Server) SetQueueLiveURLFn(fn func(slot int) (string, bool)) { s.queueLiveURLFn = fn }

// SetQueueStandInFn wires the folder-start check of the stand-in silence (see
// queueStandInFn and queuestandin.go).
func (s *Server) SetQueueStandInFn(fn func(slot int) <-chan struct{}) { s.queueStandInFn = fn }

const (
	queueRecallHold  = 3 * time.Second        // max hold while a queue recall is in flight
	queueRecallGrace = 750 * time.Millisecond // idle/spurious fetch bails after this
	queueRecallPoll  = 100 * time.Millisecond
)

// awaitQueueLiveURL resolves a queue preset's current track for slot, holding up
// to queueRecallHold while a (re)call is in flight. Returns "" fast for an idle
// slot (after queueRecallGrace) so a spurious native fetch never hangs the full
// budget, and immediately on ctx cancel (the box dropped the connection).
func (s *Server) awaitQueueLiveURL(ctx context.Context, slot int) string {
	if s.queueLiveURLFn == nil {
		return ""
	}
	start := time.Now()
	deadline := start.Add(queueRecallHold)
	for {
		if s.queueStandInFn != nil && s.queueStandInFn(slot) != nil {
			// A folder start for the slot began meanwhile: the caller serves
			// its stand-in silence now instead of waiting for the first song.
			return ""
		}
		url, recalling := s.queueLiveURLFn(slot)
		if url != "" {
			return url
		}
		if recalling && time.Now().After(deadline) {
			return ""
		}
		if !recalling && time.Since(start) >= queueRecallGrace {
			return ""
		}
		select {
		case <-time.After(queueRecallPoll):
		case <-ctx.Done():
			return ""
		}
	}
}

func New(store *presets.Store, logger *slog.Logger) *Server {
	// The SSRF guard (loopback/link-local/metadata blocked after DNS
	// resolution) is applied to every dial, plain or TLS, so a malicious
	// radio-browser URL cannot point the box at its own loopback services or
	// cloud metadata.
	guardedDialer := &net.Dialer{Control: netutil.DialGuardSSRF}
	// Every upstream dial also feeds the internet reachability verdict
	// (internal/internet), which costs one mutex per connection and no
	// request of its own: a connection to a public address proves the box
	// reaches the internet, and a DNS server failure or a missing route is
	// evidence it does not. Strict classification: one station's server
	// timing out or refusing is not counted (2026-10-14 field case: the
	// router answered every station lookup with SERVFAIL, and nothing told
	// the owner the speakers had no internet).
	baseDialer := func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := guardedDialer.DialContext(ctx, network, addr)
		if err != nil {
			if ctx.Err() == nil {
				internet.ReportError("streamproxy", err, true)
			}
			return nil, err
		}
		if internet.IsPublicAddr(c.RemoteAddr()) {
			internet.ReportSuccess("streamproxy")
		}
		return c, nil
	}
	// Legacy SHOUTcast v1 servers answer the stream request with an "ICY 200 OK"
	// status line instead of "HTTP/1.0 200 OK". Go's net/http rejects that as a
	// malformed response ("Received HTTP/0.9 when not allowed"), so those stations
	// never play on STR even though media players (and other radio-browser apps)
	// handle them fine - the whole class of old SHOUTcast stations was silently
	// broken (field: "Radio Studio D" http://...:8018/;). This dialer wraps the
	// plain-HTTP connection so the first response line's "ICY" prefix is rewritten
	// to "HTTP/1.0" before Go parses it; everything else (headers, ICY metadata,
	// audio) is untouched. HTTPS is left to dialTLS (SHOUTcast-over-TLS is rare).
	icyDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		raw, err := baseDialer(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &icyConn{Conn: raw, br: bufio.NewReader(raw)}, nil
	}
	// DialTLSContext handles HTTPS itself so the clock-tolerant verification has
	// the real dial host (including a bare-IP host, for which the client sends
	// no SNI and tls.ConnectionState.ServerName would be empty). It reuses the
	// SSRF-guarded dialer, then does the handshake with a per-connection config
	// carrying that host. TLSClientConfig/TLSHandshakeTimeout are ignored once
	// DialTLSContext is set, so the handshake deadline is applied here.
	dialTLS := func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		raw, err := baseDialer(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		conn := tls.Client(raw, clockTolerantTLSConfig(host, logger))
		if err := conn.HandshakeContext(hctx); err != nil {
			_ = raw.Close()
			return nil, err
		}
		return conn, nil
	}
	return &Server{
		store:  store,
		logger: logger,
		// Our own client so we control redirect behaviour. The default is
		// follow up to 10 — fine for Streamonkey & co. No timeout: streams
		// are endless, we read until EOF.
		client: &http.Client{
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           icyDial,
				DialTLSContext:        dialTLS,
				ForceAttemptHTTP2:     true,
				MaxIdleConns:          100,
				IdleConnTimeout:       90 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
			},
		},
		lastFail:   make(map[string]time.Time),
		measuredBr: make(map[string]int),
		// Five seconds was chosen as "several buffers' worth at any real
		// bitrate". The #823 SoundTouch 30 disproved that: it swallowed 388 KB
		// of a 96 kbps stream in three to five seconds, so its buffer alone is
		// half a minute, and a five-second quiet upstream after that says
		// nothing about the station. Fifteen seconds still fires long before a
		// starving box runs dry in the shape this watchdog was written for
		// (#510: an ST20 sitting byte-less in BUFFERING_STATE for minutes), and
		// it no longer turns a full box into a reconnect. The write-block grace
		// in streamOneDepth is the other half of that. When the box's buffer
		// estimate allows, the watchdog now waits up to upstreamStallMax: the
		// same reporter's edge stalled for up to 15.7 s and then delivered
		// the whole backlog, which a 15 s kill threw away (stall.go).
		upstreamStallAfter: upstreamStallBase,
		upstreamStallMax:   upstreamStallMax,
		heldFor:            heldFor,
	}
}

const (
	// maxConsecutiveFailures is how many reconnects in a row may deliver
	// nothing before STR stops trying. Consecutive, not cumulative: see the
	// slot loop for what the cumulative version cost a listener.
	maxConsecutiveFailures = 60
	// noAudioGiveUpAfter is the absolute valve. However the retries are
	// counted, a box that has heard nothing for this long is not being served
	// by anything, and continuing costs the station bandwidth and the box its
	// open connection for no benefit.
	noAudioGiveUpAfter = 5 * time.Minute
)

func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("/stream/raw", s.handleRaw)
	mux.HandleFunc("/stream/", s.handle)
	mux.HandleFunc("/api/stream/bitrate", s.handleBitrate)
	mux.HandleFunc("/api/stream/title", s.handleTitle)
	mux.HandleFunc("/api/stream-status", s.handleStreamStatus)
}

// handleRaw streams an arbitrary URL through — used by the radio search
// play path so Bose's UPnP can receive HTTPS streams via us as well. The
// URL arrives as a ?u=<base64url> parameter.
func (s *Server) handleRaw(w http.ResponseWriter, r *http.Request) {
	defer s.noteFetchOpen()()
	enc := r.URL.Query().Get("u")
	if enc == "" {
		http.Error(w, "u missing", http.StatusBadRequest)
		return
	}
	decoded, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		// Fallback: maybe plain URL-encoded
		decoded = []byte(enc)
	}
	url := unwrapSelfProxy(string(decoded))
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		http.Error(w, "invalid url scheme", http.StatusBadRequest)
		return
	}
	if hold, released := s.newPlayGateHolds(0, url); hold {
		s.serveGatedSilence(r.Context(), w, released, 0, url)
		return
	}
	if isDASHURL(url) {
		s.logger.Warn("stream proxy: DASH not supported yet, refusing instead of reconnect-looping", "url", url)
		s.recordFailure(url, fmt.Errorf("dash not supported"))
		http.Error(w, hlsNotPlayableMsg, http.StatusUnsupportedMediaType)
		return
	}
	if isHLSURL(url) {
		// HLS: follow the playlist and demux its segments into a continuous stream
		// for the box (#124). serveHLS only returns an error before it has written
		// any audio, so http.Error here is always valid (never mid-stream).
		if err := s.serveHLS(r.Context(), w, r, url); err != nil {
			s.logger.Warn("stream proxy: HLS playback failed", "url", url, "err", err)
			s.recordFailure(url, err)
			http.Error(w, hlsNotPlayableMsg, http.StatusUnsupportedMediaType)
		}
		return
	}
	s.logger.Info("stream proxy raw start", append([]any{"url", url}, requestFacts(r)...)...)
	titleGen := s.noteStreamStart(url)
	defer func() { s.clearTitleOnEnd(url, titleGen) }()
	ctx := withFileResume(r.Context(), &fileResume{})
	start := time.Now()
	s.resetAudioGap()
	headersSent := false
	var lastErr error
	// failStreak counts CONSECUTIVE attempts that delivered nothing, not
	// attempts over the handler's life. See the slot loop for why.
	failStreak := 0
	for attempt := 0; ; attempt++ {
		if r.Context().Err() != nil {
			s.logger.Info("stream proxy end: client gone", "kind", "raw", "elapsed", time.Since(start).Round(time.Second).String())
			return
		}
		if failStreak >= maxConsecutiveFailures {
			break
		}
		if gap := s.audioGap(); gap > noAudioGiveUpAfter {
			s.logger.Warn("stream proxy end: no audio reached the box for too long, giving up", "kind", "raw",
				"gapSec", int(gap.Seconds()), "attempt", attempt, "lastErr", errStr(lastErr))
			break
		}
		s.noteConnResult(0, 0)
		if attempt > 0 {
			if gap := s.audioGap(); gap > 1*time.Second {
				s.logger.Warn("stream proxy audio gap before reconnect", "kind", "raw",
					"attempt", attempt, "gapMs", gap.Milliseconds(), "lastErr", errStr(lastErr))
			}
			s.logger.Info("stream proxy reconnect", "kind", "raw", "attempt", attempt, "lastErr", errStr(lastErr))
			select {
			case <-time.After(500 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		var boseAlive bool
		boseAlive, lastErr = s.streamOne(ctx, w, r, s.edgeFor(url), url, !headersSent)
		if errors.Is(lastErr, errPlaylistIsHLS) && !headersSent {
			// The URL had no .m3u8 suffix but its body is an HLS playlist; demux
			// it (#252). serveHLS only errors before writing audio, so http.Error
			// stays valid here.
			if err := s.serveHLS(r.Context(), w, r, url); err != nil {
				s.logger.Warn("stream proxy: HLS (via content-type) playback failed", "kind", "raw", "url", url, "err", err)
				s.recordFailure(url, err)
				http.Error(w, hlsNotPlayableMsg, http.StatusUnsupportedMediaType)
			}
			return
		}
		if errors.Is(lastErr, errUpstreamFileComplete) {
			// The whole file went out; the box finishes its buffer and stops
			// on its own. Not a disconnect, so no onDisconnect re-push.
			s.logger.Info("stream proxy end: upstream file complete", "kind", "raw", "elapsed", time.Since(start).Round(time.Second).String())
			return
		}
		if !boseAlive {
			// Bose closed the connection (station switch, standby) — a
			// normal end, distinct from the give-up case below.
			s.logger.Info("stream proxy end: bose disconnected", "kind", "raw", "elapsed", time.Since(start).Round(time.Second).String(), "lastErr", errStr(lastErr))
			if s.onDisconnect != nil {
				s.onDisconnect(lastErr)
			}
			return
		}
		if isPermanentUpstream(lastErr) {
			// A client-side rejection (403 geo-block, 404/410 gone) will not
			// change on retry. Stop now so the desktop app can fall back to
			// another radio-browser entry of the station instead of waiting out
			// a 30s retry storm against a URL that will never serve audio.
			s.logger.Info("stream proxy end: permanent upstream rejection, not retrying", "kind", "raw", "lastErr", errStr(lastErr))
			return
		}
		if s.connWasProductive() {
			failStreak = 0
		} else {
			failStreak++
		}
		headersSent = true
	}
	// The failure streak ran out: the box still wanted bytes but the upstream
	// kept failing without ever delivering audio again. A network error in
	// lastErr points at the box's outbound path (e.g. a flaky wired link)
	// rather than the box itself.
	s.logger.Warn("stream proxy gave up reconnecting", "kind", "raw",
		"consecutiveFailures", maxConsecutiveFailures,
		"elapsed", time.Since(start).Round(time.Second).String(), "lastErr", errStr(lastErr))
}

// requestFacts describes the box's OWN request for a stream, as slog attributes
// appended to the line each handler already logs when a stream starts.
//
// It exists because of a report that the log could not answer. A CineMate owner
// found that every station recalled from a preset key was abandoned after about
// a second, while the SAME station started from the search box played for
// minutes: four dead preset fetches against six healthy search fetches in one
// diagnostic, the dead ones at 780 kbps (a buffer pulled as fast as the link
// allows, then dropped) and the healthy ones at the station's real 130 kbps.
// The preset slots were correct, and both paths converge on the same streaming
// code once the URL is resolved, so whatever differs is in what the BOX did.
// None of that was recorded, so the bundle showed the symptom four times over
// and still could not say why.
//
// These are the facts that separate the two paths, and every one of them is
// already sitting in the request:
//
//	from   loopback or the box's LAN address, i.e. which side of the box asked
//	host   the host it was told to use, i.e. which URL form it was handed
//	proto  an HTTP/1.0 client without keep-alive gives up differently
//	ua     which firmware component is doing the fetching
//	range  a ranged request is a downloader, not a player
//	icyReq whether it asked for stream metadata
//
// Deliberately cheap: no extra request, no timer, nothing written to the
// speaker's flash, and no new log LINE. It rides on one that was being written
// anyway, once per stream start.
// offsetRange returns the caller's Range header when it asks for a NON-ZERO
// start, and "" otherwise. See the forwarding site for why only an offset
// qualifies: a zero-start range is what every player sends for every stream.
func offsetRange(h string) string {
	v := strings.TrimSpace(h)
	if !strings.HasPrefix(strings.ToLower(v), "bytes=") {
		return ""
	}
	spec := strings.TrimSpace(v[len("bytes="):])
	if spec == "" || strings.HasPrefix(spec, "-") || strings.HasPrefix(spec, "0-") || spec == "0" {
		return ""
	}
	return v
}

func requestFacts(r *http.Request) []any {
	if r == nil {
		return nil
	}
	return []any{
		"from", r.RemoteAddr,
		"host", r.Host,
		"proto", r.Proto,
		"ua", r.UserAgent(),
		"range", r.Header.Get("Range"),
		"icyReq", r.Header.Get("Icy-MetaData"),
	}
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	defer s.noteFetchOpen()()
	slotStr := strings.TrimPrefix(r.URL.Path, "/stream/")
	slot, err := strconv.Atoi(slotStr)
	if err != nil || !presets.ValidSlot(slot) {
		http.Error(w, "invalid slot", http.StatusBadRequest)
		return
	}
	if s.slotWithheld(slot, time.Now()) {
		// A replace-mode webhook took this key's press over (withhold.go): the
		// speaker is starting the station stored on the key by itself.
		s.logger.Info("stream proxy: the key's webhook runs in replace mode, refusing the speaker's own start of its station", "slot", slot)
		noteSlotMiss(slot)
		http.Error(w, "withheld: the key's webhook replaces its station", http.StatusNotFound)
		return
	}
	p, ok := s.store.Get(slot)
	streamURL := p.StreamURL
	if hold, released := s.newPlayGateHolds(slot, streamURL); hold {
		s.serveGatedSilence(r.Context(), w, released, slot, streamURL)
		return
	}
	if ok && streamURL == "" && p.Type == "queue" {
		// A queue preset carries no single StreamURL: its tracks live in the play
		// queue the webui owns, and its box-native /stream/<slot> station must
		// serve the CURRENT track. The box self-activates that station and can
		// pull /stream/<slot> BEFORE RecallSlot has loaded the first track (a
		// fresh boot wins; a radio->folder source switch loses, the ST20). Hold
		// BRIEFLY for the live track instead of 404-ing into silence, which
		// strands the box on the old station. Only for a queue preset; a
		// non-queue empty slot still 404s at once.
		//
		// While the folder is being started, though, the station is only a
		// stand-in: the start stops it and hands the first song over through
		// UPnP a moment later. Its real audio then is the first song played
		// once too early, at whatever level the speaker woke at
		// (queuestandin.go), so it gets silence instead.
		if s.serveQueueStandIn(r.Context(), w, slot) {
			return
		}
		streamURL = s.awaitQueueLiveURL(r.Context(), slot)
		if s.serveQueueStandIn(r.Context(), w, slot) {
			return
		}
	}
	if !ok || streamURL == "" {
		// Log before 404ing: the box fetching a slot the store cannot serve is
		// exactly the "preset button does nothing" symptom, and this used to be
		// the only branch in the recall chain with no trace at all (#252).
		s.logger.Warn("stream proxy: box fetched a slot with no playable preset",
			"slot", slot, "found", ok, "queue", ok && p.Type == "queue")
		if s.holdMissingSlotFn != nil && s.holdMissingSlotFn() {
			// Woken for a group: a 404 here would surface as a firmware error
			// after the zone join and take the group down (silence.go). The
			// station is not dropped, so no slot miss is recorded.
			s.logger.Info("stream proxy: speaker is being woken for a group, serving silence instead of refusing", "slot", slot)
			serveSilence(r.Context(), w)
			return
		}
		// The box will now leave the station it was just handed. Record the
		// refusal so the native-preset watchdog does not read that as the
		// speaker being unable to hold one. See slotmiss.go.
		noteSlotMiss(slot)
		http.Error(w, "no preset", http.StatusNotFound)
		return
	}
	p.StreamURL = s.resolvePresetURL(slot, streamURL)
	s.noteSlotFetch(slot)
	defer s.noteSlotFetchDone(slot)
	s.logger.Info("stream proxy start", append([]any{"slot", slot, "name", p.Name}, requestFacts(r)...)...)

	if isDASHURL(p.StreamURL) {
		s.logger.Warn("stream proxy: DASH preset not supported yet, refusing", "slot", slot, "url", p.StreamURL)
		s.recordFailure(p.StreamURL, fmt.Errorf("dash not supported"))
		http.Error(w, hlsNotPlayableMsg, http.StatusUnsupportedMediaType)
		return
	}
	if isHLSURL(p.StreamURL) {
		// HLS preset: follow the playlist and demux to the box (#124).
		if err := s.serveHLS(r.Context(), w, r, p.StreamURL); err != nil {
			s.logger.Warn("stream proxy: HLS preset playback failed", "slot", slot, "url", p.StreamURL, "err", err)
			s.recordFailure(p.StreamURL, err)
			http.Error(w, hlsNotPlayableMsg, http.StatusUnsupportedMediaType)
		}
		return
	}

	titleGen := s.noteStreamStart(p.StreamURL)
	defer func() { s.clearTitleOnEnd(p.StreamURL, titleGen) }()
	// A finite file that has to be refetched mid-way continues where the box
	// is, not at byte 0 (fileresume.go).
	ctx := withFileResume(r.Context(), &fileResume{})

	// We do exactly one GET to the CDN and copy bytes to Bose. When the CDN
	// returns EOF (token expiry), we reconnect internally and keep streaming —
	// Bose's connection stays open. We have a generous retry budget, but on a
	// client disconnect (context cancel) we stop immediately — otherwise we
	// would charge into an endless loop against the CDN.
	start := time.Now()
	s.resetAudioGap()
	headersSent := false
	var lastErr error
	// failStreak counts CONSECUTIVE attempts that delivered nothing.
	//
	// It used to be a LIFETIME cap of 60 reconnects, which meant a station
	// STR was reconnecting to for a good reason ran out of budget while it was
	// still playing. In the #823 bundle that is exactly what ended the music:
	// after twenty-five minutes and sixty reconnects, several of which had each
	// delivered more than a megabyte of clean audio, the handler simply
	// returned and the speaker recorded SOURCE_DISCONNECTED. The listener heard
	// "and then it suddenly stopped playing completely".
	//
	// A budget that resets on a connection which actually played is the honest
	// version of the same protection: a station that never yields audio still
	// stops after maxConsecutiveFailures, and the no-audio valve below bounds
	// the total silence regardless.
	failStreak := 0
	for attempt := 0; ; attempt++ {
		// If Bose has closed the connection, bail out immediately.
		if r.Context().Err() != nil {
			s.logger.Info("stream proxy end: client gone", "slot", slot, "elapsed", time.Since(start).Round(time.Second).String())
			return
		}
		if failStreak >= maxConsecutiveFailures {
			break
		}
		if gap := s.audioGap(); gap > noAudioGiveUpAfter {
			s.logger.Warn("stream proxy end: no audio reached the box for too long, giving up", "slot", slot,
				"gapSec", int(gap.Seconds()), "attempt", attempt, "lastErr", errStr(lastErr))
			break
		}
		s.noteConnResult(0, 0)
		if attempt > 0 {
			if gap := s.audioGap(); gap > 1*time.Second {
				s.logger.Warn("stream proxy audio gap before reconnect", "slot", slot,
					"attempt", attempt, "gapMs", gap.Milliseconds(), "lastErr", errStr(lastErr))
			}
			s.logger.Info("stream proxy reconnect", "slot", slot, "attempt", attempt, "lastErr", errStr(lastErr))
			// Wait briefly so we do not overload the CDN with reconnects
			select {
			case <-time.After(500 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		// Fetch the current URL — the user might have changed the preset in
		// the meantime.
		cur, ok := s.store.Get(slot)
		if !ok {
			return
		}
		curStream := cur.StreamURL
		if curStream == "" && cur.Type == "queue" {
			// A queue preset has no per-track URL in the store; keep serving the
			// track this fetch resolved above rather than 404-ing on reconnect.
			curStream = streamURL
		}
		if curStream == "" {
			return
		}
		curURL := s.resolvePresetURL(slot, curStream)
		boseAlive, err := s.streamOne(ctx, w, r, s.edgeFor(curURL), p.StreamURL, !headersSent)
		lastErr = err
		if errors.Is(err, errPlaylistIsHLS) && !headersSent {
			// A preset whose URL had no .m3u8 suffix but serves an HLS playlist
			// body — demux it (#252). serveHLS only errors before writing audio.
			if herr := s.serveHLS(r.Context(), w, r, curURL); herr != nil {
				s.logger.Warn("stream proxy: HLS (via content-type) preset playback failed", "slot", slot, "url", curURL, "err", herr)
				s.recordFailure(curURL, herr)
				http.Error(w, hlsNotPlayableMsg, http.StatusUnsupportedMediaType)
			}
			return
		}
		if errors.Is(err, errUpstreamFileComplete) {
			// The whole file went out; the box finishes its buffer and stops
			// on its own. Not a disconnect, so no onDisconnect re-push (which
			// would restart the finished recording from the top).
			s.logger.Info("stream proxy end: upstream file complete", "slot", slot, "elapsed", time.Since(start).Round(time.Second).String())
			return
		}
		if !boseAlive {
			// Bose closed the connection (standby, station switch). A normal
			// end, kept clearly distinct from the give-up case below, so the
			// log can tell a box stop from an outbound problem.
			s.logger.Info("stream proxy end: bose disconnected", "slot", slot, "elapsed", time.Since(start).Round(time.Second).String(), "lastErr", errStr(err))
			if s.onDisconnect != nil {
				s.onDisconnect(err)
			}
			return
		}
		if isPermanentUpstream(lastErr) {
			s.logger.Info("stream proxy end: permanent upstream rejection, not retrying", "slot", slot, "lastErr", errStr(lastErr))
			return
		}
		if s.connWasProductive() {
			failStreak = 0
		} else {
			failStreak++
		}
		headersSent = true
	}
	// The failure streak ran out: the box still wanted bytes, but the upstream
	// kept failing without ever delivering audio again. A network error in
	// lastErr points at the box's outbound path (e.g. a flaky cable) rather
	// than the box itself.
	s.logger.Warn("stream proxy gave up reconnecting", "slot", slot,
		"consecutiveFailures", maxConsecutiveFailures,
		"elapsed", time.Since(start).Round(time.Second).String(), "lastErr", errStr(lastErr))
}

// errUpstreamFileComplete signals that the upstream was a finite file
// (Content-Length reached, byte ranges supported) and every byte has been
// forwarded to the box. The stream is finished: no reconnect, and no
// onDisconnect re-push, so the box simply plays out its buffer and stops at
// the end of the recording.
var errUpstreamFileComplete = errors.New("upstream file delivered completely")

// streamOne does one round trip to the upstream and copies the body to w.
// It returns boseAlive=true when the connection to Bose is still open (a
// reconnect makes sense), false when Bose has disconnected. The second
// return value is the last upstream error of this attempt (nil on a clean
// EOF or a normal Bose disconnect); the caller logs it at stream end so a
// box stop can be told apart from outbound problems.
func (s *Server) streamOne(ctx context.Context, w http.ResponseWriter, r *http.Request, url, station string, sendHeaders bool) (bool, error) {
	return s.streamOneDepth(ctx, w, r, url, station, sendHeaders, 0)
}

// Reconnecting to the SAME edge server, not just to the same station.
//
// A station URL is often a redirect endpoint rather than a stream: ask
// streamtheworld's /api/livestream-redirect/ for a station and it answers with
// one of its edge nodes, a different one nearly every time. Those nodes are not
// aligned with each other, so two of them can be half a minute apart in the
// same broadcast. Rebuilding a dropped connection through the redirect
// therefore resumed the station at a random point, and a listener heard the
// programme jump backwards and repeat a stretch it had already played (#823:
// 41 reconnects across 15 distinct edge addresses in eight minutes on one ST30,
// on every station the reporter tried).
//
// So the edge a redirect resolved to is remembered for this listening session
// and reused when the connection has to be rebuilt. It is a hint, never a
// requirement: the moment the pinned edge itself refuses, the pin is dropped
// and the next attempt goes through the redirect again, which is what this path
// always did.
func (s *Server) pinEdge(station, edge string) {
	if station == "" || edge == "" || edge == station {
		return
	}
	s.edgeMu.Lock()
	prev := s.edgePins[station]
	if s.edgePins == nil {
		s.edgePins = map[string]string{}
	}
	s.edgePins[station] = edge
	s.edgeMu.Unlock()
	if prev == "" {
		s.logger.Info("stream proxy: pinned the station's edge server for reconnects", "station", station, "edge", edge)
	}
}

// edgeFor returns the edge to dial for a station: the pinned one when there is
// one, otherwise the station URL itself.
func (s *Server) edgeFor(station string) string {
	s.edgeMu.Lock()
	defer s.edgeMu.Unlock()
	if e := s.edgePins[station]; e != "" {
		return e
	}
	return station
}

// dropEdgePinByEdge forgets a pin whose edge is the URL that just failed, so
// the next attempt goes through the station's redirect again.
//
// Called ONLY when the edge refused a connection or answered a non-200. A
// mid-stream stall must not drop the pin: constant rebuilding is the situation
// this whole mechanism exists for, and rebuilding to the same node is the
// point. The map holds one entry per station being listened to, so the scan is
// over a handful of strings.
func (s *Server) dropEdgePinByEdge(edge string) {
	if edge == "" {
		return
	}
	s.edgeMu.Lock()
	station := ""
	for st, e := range s.edgePins {
		if e == edge {
			station = st
			break
		}
	}
	if station != "" {
		delete(s.edgePins, station)
	}
	s.edgeMu.Unlock()
	if station != "" {
		s.logger.Info("stream proxy: the pinned edge server stopped answering, resolving the station again",
			"station", station, "edge", edge)
	}
}

// streamAttempt is what the phases of one streamOneDepth round trip share:
// the arguments of the call, the upstream request and its answer, and the few
// facts an earlier phase establishes for a later one. Each field is written by
// exactly one phase and only read after it.
type streamAttempt struct {
	s           *Server
	ctx         context.Context
	w           http.ResponseWriter
	r           *http.Request
	url         string
	station     string
	sendHeaders bool
	depth       int

	// handedOver is set by the copy loop when the station connection was
	// parked for the box's return (held.go). Every close of the upstream, the
	// deferred ones in streamOneDepth and the stall watchdog's, asks it first.
	handedOver atomic.Bool

	// Written by openUpstream.
	req      *http.Request
	resp     *http.Response
	fr       *fileResume
	resumeAt int64

	// Written by classifyResponse.
	rangeSent bool
	partial   bool
}

// streamOneDepth is streamOne with a playlist-resolution recursion guard: an
// audio/x-mpegurl response that turns out to be a plain M3U/PLS pointer file is
// re-fetched at its first real stream URL (depth+1), capped so a playlist that
// points at itself or at another playlist cannot loop forever.
func (s *Server) streamOneDepth(ctx context.Context, w http.ResponseWriter, r *http.Request, url, station string, sendHeaders bool, depth int) (bool, error) {
	if err := safeHTTPURL(url); err != nil {
		s.logger.Warn("stream proxy refusing url", "url", url, "err", err)
		if sendHeaders {
			http.Error(w, "invalid stream url", http.StatusBadRequest)
		}
		return false, err
	}
	// The station request runs on its own context. It follows the box's
	// until the answer is in; from then on a live stream may outlive the box's
	// connection for a moment and be held (held.go), so the copy loop decides.
	upCtx, upCancel := context.WithCancel(context.WithoutCancel(ctx))
	a := &streamAttempt{s: s, ctx: ctx, w: w, r: r, url: url, station: station, sendHeaders: sendHeaders, depth: depth}
	stopFollow := context.AfterFunc(ctx, upCancel)
	defer func() {
		stopFollow()
		if !a.handedOver.Load() {
			upCancel()
		}
	}()
	if done, boseAlive, err := a.openUpstream(upCtx); done {
		return boseAlive, err
	}
	defer func() {
		if !a.handedOver.Load() {
			_ = a.resp.Body.Close()
		}
	}()
	if done, boseAlive, err := a.classifyResponse(); done {
		return boseAlive, err
	}
	resp, fr, resumeAt, partial, rangeSent := a.resp, a.fr, a.resumeAt, a.partial, a.rangeSent

	// Where in the file the first byte of this body sits, and whether the
	// upstream is a finite file at all (fileresume.go).
	bodyStart, err := fr.align(station, resp, partial, resumeAt)
	if err != nil {
		s.logger.Warn("stream proxy: could not continue the file where the box is, will reconnect",
			"url", url, "resumeAt", resumeAt, "status", resp.StatusCode,
			"contentRange", resp.Header.Get("Content-Range"), "err", err)
		return true, err
	}
	if resumeAt > 0 {
		s.logger.Info("stream proxy reconnect: continuing the file where the box is",
			"url", url, "resumeAt", resumeAt, "status", resp.StatusCode, "total", fr.totalFor(station))
	}

	// Successful reach — clear any dedup entry so a future failure
	// for this URL produces a fresh WARN immediately, and drop any recorded
	// stream-status failure so the app stops reporting a now-recovered station.
	s.failMu.Lock()
	delete(s.lastFail, url)
	s.failMu.Unlock()
	s.clearFailure(url)

	// Capture the real stream bitrate from the icy-br header, if the
	// station sends one (most Icecast/Shoutcast do). A single header read
	// outside the copy loop. beginStream also reuses a value already
	// measured for this URL, so stations without the header only fall back
	// to the throughput measurement below on the very first play.
	icyBr := icyBitrate(resp.Header)
	knownBitrate := s.beginStream(url, icyBr)

	// ICY metadata spacing. When set, the upstream interleaves StreamTitle
	// blocks every metaint bytes.
	metaint := icyMetaint(resp.Header)
	// The title belongs to the STATION the user picked, not to the edge or
	// media URL this fetch happens to land on. Filing it under the resolved URL
	// meant the end-of-stream wipe, which is keyed on the station, never matched
	// for a redirecting station or a playlist pointer, so the last radio track
	// was still on display under whatever played next. That is #274 returning
	// through the back door, and it covers most real stations: streamtheworld
	// pins an edge host, and an m3u pointer like Absolut Relax resolves one
	// level deeper still.
	s.clearTitleForNewURL(station)

	// Did the box itself ask for ICY metadata? If so it can de-interleave and
	// display StreamTitle natively, with no stream re-fetch (the gap-free path,
	// unlike re-issuing SetAVTransportURI which makes the box drop+reconnect).
	// In that case pass the interleaved bytes AND the icy-metaint header
	// through unchanged, and tee a parse so STR's /api/stream/title still
	// updates too. If the box did NOT ask, strip the metadata so it gets clean
	// audio (it would otherwise mistake metadata bytes for audio).
	boxICY := r.Header.Get("Icy-MetaData")
	boxWantsICY := boxICY != "" && boxICY != "0"
	s.logger.Info("stream proxy ICY negotiation", "boxWantsICY", boxWantsICY, "boxIcyMetaData", boxICY, "upstreamMetaint", metaint)

	a.writeHeaders(boxWantsICY)

	p, cleanAudio := a.newPump(knownBitrate, metaint, boxWantsICY, bodyStart)
	// A live stream of clean audio may outlive the box's connection by a
	// moment and be held for its return (held.go). The station request then
	// stops following the box's context; instead, once the box is gone, the
	// loop has heldGrab to hand the connection over before it is closed.
	holdable := s.heldFor > 0 && cleanAudio && !partial && !rangeSent && resp.ContentLength <= 0
	closeUpstream := heldCloser(resp, upCancel)
	if holdable && stopFollow() {
		defer context.AfterFunc(ctx, func() {
			time.AfterFunc(heldGrab, func() {
				if !a.handedOver.Load() {
					closeUpstream()
				}
			})
		})()
	} else {
		holdable = false
	}
	p.holdable, p.closeUpstream = holdable, closeUpstream
	return p.run()
}

// openUpstream builds the station request and gets an answer for it: from a
// connection held for exactly this station (held.go) or from a fresh round
// trip. done=true means the attempt ended here and boseAlive/err are
// streamOneDepth's result; otherwise a.resp is open and the caller owns it.
func (a *streamAttempt) openUpstream(upCtx context.Context) (done, boseAlive bool, err error) {
	s, ctx, w, r, url, station, sendHeaders, depth := a.s, a.ctx, a.w, a.r, a.url, a.station, a.sendHeaders, a.depth
	req, err := http.NewRequestWithContext(upCtx, http.MethodGet, url, nil)
	if err != nil {
		s.logger.Warn("stream proxy NewRequest fail", "err", err)
		return true, false, err
	}
	// Always request ICY metadata from the upstream, regardless of what the
	// box asked for. STR owns the metadata: it de-interleaves it out of the
	// stream (so the box gets clean audio) and reads StreamTitle to drive the
	// now-playing text. The box never sees the icy-metaint contract.
	req.Header.Set("Icy-MetaData", "1")
	req.Header.Set("User-Agent", "STR-Proxy/1.0")
	// Carry a MID-FILE range request upstream. The box asks for one when it is
	// reading a finite file's header or seeking, and this proxy answered every
	// such request from byte 0, so the box got a few kilobytes of the wrong part,
	// gave up with AUDIO_ERROR_DECODER and retried every five seconds. A library
	// FLAC asked for bytes=253170- and never played once (#844).
	//
	// Only an OFFSET range is forwarded. "bytes=0-" is what a plain player sends
	// for any stream and says nothing, while a non-zero start is something no
	// radio listener ever asks for, so this cannot reach a live stream. An
	// upstream that does not do ranges ignores the header and answers 200, which
	// is exactly what this path did before.
	if r != nil {
		if rng := offsetRange(r.Header.Get("Range")); rng != "" {
			req.Header.Set("Range", rng)
		}
	}
	// A reconnect inside a finite file asks for the rest of it. The box has
	// every byte up to resumeAt, and a refetch from byte 0 would feed it the
	// start of the file again into its running decode.
	fr := fileResumeFrom(ctx)
	var resumeAt int64
	if !sendHeaders {
		resumeAt = fr.offsetFor(station)
		if resumeAt > 0 {
			req.Header.Set("Range", "bytes="+strconv.FormatInt(resumeAt, 10)+"-")
		}
	}

	started := time.Now()
	var resp *http.Response
	var heldAge time.Duration
	var heldBytes int
	if sendHeaders && depth == 0 && req.Header.Get("Range") == "" {
		resp, heldAge, heldBytes = s.claimHeld(station)
	} else {
		s.dropHeldUnless(station)
	}
	if resp != nil {
		s.logger.Info("stream proxy: the box came back to the station it dropped, continuing on the held connection",
			"url", station, "heldMs", heldAge.Milliseconds(), "keptBytes", heldBytes)
	} else {
		resp, err = s.client.Do(req)
	}
	if err != nil {
		// If Bose has closed the connection, a retry makes no sense.
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			// It makes no sense to RETRY, and it used to make no sense to the
			// reader either: this returned silently, so a station that never
			// delivered a byte left only "bose disconnected, lastErr=" in the
			// log and nothing at all about WHERE it hung. A listener with a
			// station that hands out a different edge server on every request
			// then had a silent speaker and a diagnostic that could not say
			// whether the name lookup, the connection or the TLS handshake was
			// the part that stalled (#960, two bundles nine hours apart).
			//
			// So say how far it got before the speaker gave up. One line per
			// abandoned fetch, and only when it had been waiting long enough to
			// be interesting.
			if waited := time.Since(started); waited > time.Second {
				s.logger.Info("stream proxy: the speaker gave up before the station answered",
					"url", url, "waitedMs", waited.Milliseconds(), "phase", fetchPhase(err), "err", err)
			}
			return true, false, nil
		}
		// Dedupe identical failures: Bose's UPnP player re-hits the
		// proxy when a station is unreachable, so the same NXDOMAIN
		// would otherwise spam the agent log.
		if s.shouldLogFail(url) {
			s.logger.Warn("stream proxy upstream fail", "url", url, "err", err)
		} else {
			s.logger.Debug("stream proxy upstream fail (dedup)", "url", url, "err", err)
		}
		s.recordFailure(url, err)
		s.dropEdgePinByEdge(url)
		if sendHeaders {
			http.Error(w, "upstream unreachable", http.StatusBadGateway)
			return true, false, err
		}
		// Headers already sent — try a reconnect
		return true, true, err
	}
	a.req, a.resp, a.fr, a.resumeAt = req, resp, fr, resumeAt
	return false, false, nil
}

// classifyResponse decides whether the answer is something to copy to the box:
// an offset past the end of the file (416), any other non-200, and a playlist
// or manifest served under a stream URL all end the attempt here (done=true,
// with streamOneDepth's result). A plain M3U/PLS pointer is followed one level
// deeper from here, so the outer attempt's request stays open underneath it
// exactly as long as it always did.
func (a *streamAttempt) classifyResponse() (done, boseAlive bool, err error) {
	s, ctx, w, r, url, station, sendHeaders, depth, req, resp := a.s, a.ctx, a.w, a.r, a.url, a.station, a.sendHeaders, a.depth, a.req, a.resp
	// A forwarded offset Range gets a 206 from any media server that does
	// ranges, which is the whole point of forwarding it (#844). Rejecting every
	// non-200 here turned that answer into a 502, so a library track saved on a
	// preset never played: each retry asked for the same offset, got the same
	// 206, and the box gave up with AUDIO_ERROR_BAD_URL. A 206 is accepted only
	// when this fetch actually sent a Range; unasked, it is still a broken
	// upstream. Its Content-Range, Content-Length and Accept-Ranges travel to the
	// box with the rest of the headers below, together with the 206 itself.
	rangeSent := req.Header.Get("Range") != ""
	partial := rangeSent && resp.StatusCode == http.StatusPartialContent
	a.rangeSent, a.partial = rangeSent, partial
	if rangeSent && resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		// The offset lies at or past the end of the file: there is nothing left
		// to send. Not a station failure and nothing a retry can change, so tell
		// the box exactly that and end the way a finished file ends.
		s.logger.Info("stream proxy: the requested offset is past the end of the file",
			"url", url, "range", req.Header.Get("Range"), "contentRange", resp.Header.Get("Content-Range"))
		if sendHeaders {
			if cr := resp.Header.Get("Content-Range"); cr != "" {
				w.Header().Set("Content-Range", cr)
			}
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		}
		return true, false, errUpstreamFileComplete
	}
	if partial {
		s.logger.Info("stream proxy: upstream answered the offset range with partial content",
			"url", url, "range", req.Header.Get("Range"), "contentRange", resp.Header.Get("Content-Range"),
			"contentLength", resp.ContentLength)
	}

	if resp.StatusCode != http.StatusOK && !partial {
		statusErr := &upstreamStatusError{Code: resp.StatusCode, Status: resp.Status}
		if s.shouldLogFail(url) {
			s.logger.Warn("stream proxy upstream status", "status", resp.StatusCode, "url", url)
		} else {
			s.logger.Debug("stream proxy upstream status (dedup)", "status", resp.StatusCode, "url", url)
		}
		s.recordFailure(url, statusErr)
		s.dropEdgePinByEdge(url)
		if sendHeaders {
			http.Error(w, "upstream status: "+resp.Status, http.StatusBadGateway)
			return true, false, statusErr
		}
		return true, true, statusErr
	}

	// The answer is usable, so remember which edge served it. resp.Request is
	// the LAST request the client made, i.e. the one after every redirect, so
	// this is the concrete node rather than the station's redirect endpoint.
	// A no-op when nothing redirected, and a no-op on a reconnect, which dialed
	// the pinned edge and therefore resolved to itself.
	if resp.Request != nil && resp.Request.URL != nil {
		s.pinEdge(url, resp.Request.URL.String())
	}

	// HLS/DASH/playlist detected by MIME type (a URL without the telltale
	// suffix). Reading a segment playlist or a pointer file as audio yields
	// instant EOF and a reconnect storm, so classify it here, before any bytes
	// are written, and switch paths:
	//   - DASH (dash+xml): still unsupported -> report not-playable and stop.
	//   - HLS body (#EXT-X- markers): re-run through serveHLS, which demuxes it.
	//   - plain M3U/PLS pointer: resolve to its first real stream URL and play
	//     that (#252: Absolut Relax et al. serve audio/x-mpegurl on a URL with
	//     no .m3u suffix, so it never reached the .m3u8 HLS branch upstream).
	if ct := resp.Header.Get("Content-Type"); isHLSorDASHContentType(ct) {
		if strings.Contains(strings.ToLower(ct), "dash") {
			if s.shouldLogFail(url) {
				s.logger.Warn("stream proxy: DASH content-type not supported yet", "url", url, "contentType", ct)
			}
			dashErr := fmt.Errorf("dash not supported (content-type %q)", ct)
			s.recordFailure(url, dashErr)
			if sendHeaders {
				http.Error(w, hlsNotPlayableMsg, http.StatusUnsupportedMediaType)
			}
			return true, false, dashErr
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
		text := string(body)
		if strings.Contains(text, "#EXT-X-") {
			// A real HLS playlist reached the raw path (URL had no .m3u8 suffix).
			// Let the caller re-serve it through serveHLS.
			return true, false, errPlaylistIsHLS
		}
		if media := firstMediaURLFromPlaylist(text, url); media != "" && media != url && depth < 2 {
			s.logger.Info("stream proxy: resolved playlist pointer to stream URL",
				"playlist", url, "stream", media, "depth", depth+1)
			resp.Body.Close()
			boseAlive, err = s.streamOneDepth(ctx, w, r, media, station, sendHeaders, depth+1)
			return true, boseAlive, err
		}
		if s.shouldLogFail(url) {
			s.logger.Warn("stream proxy: playlist content-type not resolvable", "url", url, "contentType", ct)
		}
		plErr := fmt.Errorf("playlist not resolvable (content-type %q)", ct)
		s.recordFailure(url, plErr)
		if sendHeaders {
			http.Error(w, hlsNotPlayableMsg, http.StatusUnsupportedMediaType)
		}
		return true, false, plErr
	}
	return false, false, nil
}

// writeHeaders passes the upstream's response headers and status on to the box.
// Only the first connection of a stream does: on a reconnect the box already
// has its headers and just keeps receiving bytes.
func (a *streamAttempt) writeHeaders(boxWantsICY bool) {
	w, resp, sendHeaders, partial := a.w, a.resp, a.sendHeaders, a.partial
	if sendHeaders {
		for k, vv := range resp.Header {
			// Do not pass hop-by-hop headers through
			switch strings.ToLower(k) {
			case "connection", "transfer-encoding":
				continue
			// icy-metaint only reaches the box when the box asked for ICY and
			// will de-interleave it. When we strip (box did not ask), the
			// header must not leak or the box would treat metadata bytes as
			// audio and get corrupted sound.
			case "icy-metaint":
				if !boxWantsICY {
					continue
				}
			}
			for _, v := range vv {
				w.Header().Add(k, v)
			}
		}
		if partial && w.Header().Get("Accept-Ranges") == "" {
			w.Header().Set("Accept-Ranges", "bytes")
		}
		w.WriteHeader(resp.StatusCode)
	}
}

// Throughput fallback for stations that send no icy-br and have not
// been measured before. The box fills its decode buffer fast at the
// start, so a measurement taken immediately reads far above the real
// bitrate (e.g. 1300 for a 192k stream). We therefore skip the first
// brSettle of buffer-fill, then average bytes/elapsed over brWindow of
// steady-state playback (when bytes arrive at real-time = the true
// bitrate), snap to the nearest standard rate, store it once, and stop.
// Bounded to this single active stream: a few counters and one division.
const (
	brSettle = 4 * time.Second
	brWindow = 6 * time.Second
)

// Below the watchdog threshold, a short upstream starve (Wi-Fi hiccup,
// CDN pause) is audible as a brief stutter but used to leave no log line
// at all, so a diagnostic bundle could not confirm or time a reported
// "stream stockt kurzzeitig" (#119, 2026-08-21). Log each recovered gap
// over audioGapLogAfter, capped per connection so a flapping link cannot
// spam the NAND log.
const (
	audioGapLogAfter = 2 * time.Second
	audioGapLogMax   = 10
)

// streamPump copies one upstream body to the box. It owns everything the copy
// loop and its stall watchdog share, so what used to be closure captures of
// streamOneDepth's locals is spelled out here: the loop goroutine writes the
// counters, the watchdog goroutine reads them, and mu guards the two values
// both sides touch while the loop is running.
type streamPump struct {
	a *streamAttempt

	src         io.Reader
	titles      *titleGate
	flusher     http.Flusher
	tailStation string
	bodyStart   int64
	// holdable and closeUpstream are settled by streamOneDepth after newPump
	// and before run, and never change while the loop runs.
	holdable      bool
	closeUpstream func()
	buf           []byte

	// Throughput measurement (brSettle, brWindow).
	streamStart time.Time
	winBytes    int64
	winStart    time.Time
	measured    bool

	// Connection-scoped telemetry so a diagnostic bundle can explain a dropout
	// without a live capture: how long this upstream connection lasted and how
	// many bytes it delivered to the box before it ended (#185).
	connStart time.Time
	connBytes int64
	gotData   bool
	// Rolling short-window byte count: the number that decides between "the
	// box bailed at full data rate" and "the upstream starved the box" is the
	// delivery rate AT the drop moment, and until #510 no end-of-stream line
	// carried it. Coarse on purpose (one window, no ring): recentBytes counts
	// the CURRENT window, recentStart says how old it is.
	recentBytes int64
	recentStart time.Time
	gapLogged   int

	// Stall watchdog (#510): a silent upstream stall (no FIN, no RST, no
	// bytes) blocked this loop in Read() forever, because streams are endless
	// by design and the body has no read deadline. The box then starved on an
	// open, byte-less connection: measured live 2026-08-18, an ST20 sat in
	// BUFFERING_STATE for minutes on exactly such a connection. The watchdog
	// closes the upstream body after upstreamStallAfter without a completed
	// read; the Read unblocks with an error, the normal reconnect path takes
	// over, and the box's own connection stays open throughout.
	mu sync.Mutex
	// readWaitStart is non-zero only while the copy loop sits inside
	// src.Read without a productive result. The watchdog counts THIS time,
	// never the time the loop spends blocked in w.Write on box backpressure:
	// a finite file (a NAS recording behind a DLNA server) arrives faster
	// than real time, the box buffers minutes ahead and then stops accepting
	// bytes, and the old bytes-since-last-read clock read exactly that as an
	// upstream stall. Measured live 2026-08-24 (kitbos bundle): the watchdog
	// killed a healthy MiniDLNA transfer 9 s into a 20 minute file, every
	// reconnect refetched it from byte 0, and once the box's ~4 minute
	// buffer drained the decoder fell silent while now_playing kept saying
	// PLAY.
	readWaitStart time.Time
	// lastWriteBlock is how long the previous w.Write spent blocked on the box.
	// The watchdog adds it to its own threshold, because a Write that blocked
	// is STR holding the upstream's receive window shut: when the loop starts
	// reading again the sender is in TCP persist-timer backoff and does not
	// resume instantly, and counting that against the upstream is blaming it
	// for our own backpressure.
	//
	// This is what made #823 self-sustaining. The box swallowed a 33-second
	// burst in three to five seconds, its input path filled, the Write blocked,
	// the watchdog read the quiet upstream as dead and closed it, and the
	// reconnect delivered another burst. Forty-six times in twenty-five
	// minutes, every cycle guaranteeing the next.
	lastWriteBlock time.Duration
}

// newPump prepares what the copy loop reads from: the upstream body, with ICY
// metadata de-interleaved when the box did not ask for it, and on a reconnect
// with the upstream's burst trimmed to the hole it has to fill. cleanAudio is
// returned for the caller's decision whether this connection may be held.
func (a *streamAttempt) newPump(knownBitrate bool, metaint int, boxWantsICY bool, bodyStart int64) (*streamPump, bool) {
	s, w, url, station, sendHeaders, resp, resumeAt := a.s, a.w, a.url, a.station, a.sendHeaders, a.resp, a.resumeAt
	// Flush continuously so Bose's player does not wait on a buffer
	flusher, _ := w.(http.Flusher)
	streamStart := time.Now()
	measured := knownBitrate
	// De-interleave ICY metadata ONLY when the box did not ask for it: src
	// then yields clean audio and each StreamTitle block updates STR's live
	// title. When the box DID ask (boxWantsICY), pass the interleaved stream
	// through untouched so the box de-interleaves and displays the track
	// itself, gap-free. Without metaint the body passes through unchanged.
	var src io.Reader = resp.Body
	// titles goes quiet while this connection is held for the box's return
	// (held.go): a station nobody listens to must not set the live title.
	// A claimed held connection still parses through the ICY reader of the
	// handler that first opened it, so it brings that reader's gate along: a
	// second hold of the same connection must mute the same reader.
	titles := &titleGate{}
	if hb, ok := resp.Body.(*heldBody); ok && hb.titles != nil {
		titles = hb.titles
	}
	if metaint > 0 && !boxWantsICY {
		src = newICYReader(resp.Body, metaint, func(meta string) {
			if titles.muted.Load() {
				return
			}
			if title, ok := parseStreamTitle(meta); ok {
				s.setTitle(station, title)
			}
		})
	}
	// On a RECONNECT, trim the upstream's burst-on-connect down to the hole it
	// has to fill. Without this the box is handed the last half minute again
	// and the listener hears it repeat (#823, see burst.go). Never on the first
	// connect: that burst is the box's legitimate prebuffer. Never without a
	// known bitrate either, because there is then no way to tell a burst from a
	// healthy stream and the safe answer is exactly today's behaviour.
	//
	// cleanAudio says whether the bytes the box gets are plain audio (no ICY
	// interleave). Only then are they recorded as the splice tail and compared
	// against a reconnect's burst; with the box de-interleaving itself the
	// metadata blocks would sit at different offsets on every connection.
	cleanAudio := metaint == 0 || !boxWantsICY
	tailStation := station
	if !cleanAudio {
		tailStation = ""
	}
	if sendHeaders {
		// A fresh stream: nothing the box held before belongs to it.
		s.tail.reset(tailStation)
		s.boxBuf.reset()
	}
	if !sendHeaders && knownBitrate && resumeAt == 0 {
		if bps := s.CurrentBitrate() * 1000 / 8; bps > 0 {
			hole := s.audioGap()
			keep := int(hole.Seconds() * float64(bps))
			var tail []byte
			if cleanAudio {
				tail = s.tail.snapshot(station)
			}
			var res burstTrim
			src, res = trimBurst(src, bps, keep, tail, drainBudget(hole))
			if res.dropped > 0 || res.spliced {
				resume := "time"
				if res.spliced {
					resume = "content"
				}
				s.logger.Info("stream proxy reconnect: trimmed the upstream's burst so the box neither replays nor skips audio",
					"url", url, "resume", resume, "holeMs", hole.Milliseconds(), "bitrateKbps", s.CurrentBitrate(),
					"keptBytes", res.kept, "droppedBytes", res.dropped, "drainMs", res.drain.Milliseconds())
			}
		}
	}
	return &streamPump{
		a: a, src: src, titles: titles, flusher: flusher, tailStation: tailStation,
		bodyStart: bodyStart, streamStart: streamStart, measured: measured,
	}, cleanAudio
}

// touchRead resets the read-wait clock after a productive read.
func (p *streamPump) touchRead() {
	p.mu.Lock()
	p.readWaitStart = time.Time{}
	p.mu.Unlock()
}

// enterRead keeps the FIRST entry time across Read calls that return
// (0, nil), so a pathological upstream dribbling empty reads still trips
// the watchdog; only a productive read (touchRead) resets the clock.
func (p *streamPump) enterRead() {
	p.mu.Lock()
	if p.readWaitStart.IsZero() {
		p.readWaitStart = time.Now()
	}
	p.mu.Unlock()
}

// readBlocked reports how long the current read has waited for the
// upstream and when that wait began (zero when no read is waiting).
func (p *streamPump) readBlocked() (time.Duration, time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readWaitStart.IsZero() {
		return 0, time.Time{}
	}
	return time.Since(p.readWaitStart), p.readWaitStart
}

// noteWriteBlock records how long the last write to the box blocked (see
// lastWriteBlock), capped so one long backpressure cannot blind the watchdog.
func (p *streamPump) noteWriteBlock(d time.Duration) {
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	p.mu.Lock()
	p.lastWriteBlock = d
	p.mu.Unlock()
}

// writeBlock returns the grace noteWriteBlock recorded.
func (p *streamPump) writeBlock() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastWriteBlock
}

// watchdog is the stall watchdog's goroutine (see the mu field). It ends when
// done is closed, which run does on every return, or after it has closed a
// stalled upstream.
func (p *streamPump) watchdog(done <-chan struct{}) {
	a := p.a
	s, url, resp := a.s, a.url, a.resp
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			// The grace is the time the last write to the box blocked: we
			// closed the upstream's window for that long, so the silence
			// that follows is ours, not the station's. On the #510 shape
			// (a hungry box on a byte-less upstream) no write ever blocks,
			// the grace is zero, and this behaves exactly as before.
			//
			// The limit itself follows the box's estimated buffer at the
			// moment the wait began: a full box rides out a stall the edge
			// would have recovered from, a nearly empty one gets the old
			// threshold (stall.go).
			wb := p.writeBlock()
			blocked, since := p.readBlocked()
			if blocked == 0 {
				continue
			}
			buffered := s.boxBuf.levelAt(since)
			limit := stallLimit(s.upstreamStallAfter, s.upstreamStallMax, buffered)
			if blocked >= limit+wb {
				s.logger.Warn("stream proxy upstream stalled (no bytes), closing the upstream connection to force a reconnect",
					"url", url, "stalledSec", int(blocked.Seconds()),
					"limitSec", int(limit.Seconds()), "boxBufferSec", int(buffered.Seconds()),
					"writeBlockGraceSec", int(wb.Seconds()),
					"connectedSec", int(time.Since(p.connStart).Seconds()), "bytes", p.connBytes)
				if !a.handedOver.Load() {
					_ = resp.Body.Close()
				}
				return
			}
		}
	}
}

// connSummary is the end-of-connection forensic line for the paths that
// used to discard the telemetry (the box closing, ctx cancel): duration,
// total bytes, average rate, and the recent-window delivery.
func (p *streamPump) connSummary(why string) {
	s, url := p.a.s, p.a.url
	secs := time.Since(p.connStart).Seconds()
	kbps := 0
	if secs > 0 {
		kbps = int(float64(p.connBytes) * 8 / 1000 / secs)
	}
	s.logger.Info("stream proxy conn summary", "why", why, "url", url,
		"connectedSec", int(secs), "bytes", p.connBytes, "avgKbps", kbps,
		"recentBytes", p.recentBytes, "recentWindowSec", int(time.Since(p.recentStart).Seconds()))
}

// handOver keeps the station connection for the box's return; the
// bytes just read never reached the box and lead what is kept.
// n is how many bytes of buf that read returned.
func (p *streamPump) handOver(why string, n int) (bool, error) {
	a := p.a
	s, station, resp := a.s, a.station, a.resp
	a.handedOver.Store(true)
	s.park(station, resp, p.src, p.titles, p.closeUpstream, s.tail.snapshot(p.tailStation), bytes.Clone(p.buf[:n]))
	p.connSummary(why)
	return false, nil
}

// run is the copy loop: read from the upstream, write to the box, until one of
// them ends. Its result is streamOneDepth's.
func (p *streamPump) run() (bool, error) {
	a := p.a
	s, ctx, w, url, station, resp, fr := a.s, a.ctx, a.w, a.url, a.station, a.resp, a.fr
	p.buf = make([]byte, 16*1024)
	p.connStart = time.Now()
	// Report what this connection delivered so the retry loops can tell a
	// connection that played for a while from one that failed at once. Covers
	// every return past this point; the loops zero it before each attempt, so a
	// failure that never reaches here correctly reads as "delivered nothing".
	defer func() { s.noteConnResult(p.connBytes, time.Since(p.connStart)) }()
	defer func() { fr.delivered(station, p.bodyStart+p.connBytes) }()
	p.recentStart = time.Now()
	watchdogDone := make(chan struct{})
	defer close(watchdogDone)
	go p.watchdog(watchdogDone)
	for {
		p.enterRead()
		n, readErr := p.src.Read(p.buf)
		if p.holdable && n > 0 && readErr == nil && ctx.Err() != nil {
			return p.handOver("box gone, station held", n)
		}
		if n > 0 {
			// gapMs is the time this read waited for the upstream, nothing
			// else. It used to be the time since the previous read returned,
			// which also counted the previous write blocking on a full box and
			// overstated upstream stalls; that write time is its own field.
			if gap, _ := p.readBlocked(); gap >= audioGapLogAfter && p.gapLogged < audioGapLogMax {
				p.gapLogged++
				s.logger.Warn("stream proxy audio delivery gap (recovered)", "url", url,
					"gapMs", gap.Milliseconds(), "prevWriteBlockMs", p.writeBlock().Milliseconds(),
					"connectedSec", int(time.Since(p.connStart).Seconds()),
					"bytes", p.connBytes, "gapNr", p.gapLogged)
			}
			p.touchRead()
			wStart := time.Now()
			_, writeErr := w.Write(p.buf[:n])
			p.noteWriteBlock(time.Since(wStart))
			if writeErr == nil {
				s.tail.record(p.tailStation, p.buf[:n])
				s.boxBuf.add(n, s.CurrentBitrate()*1000/8, time.Now())
			}
			if writeErr != nil {
				// Bose closed the connection
				if p.holdable {
					return p.handOver("bose closed, station held", n)
				}
				p.connSummary("bose closed")
				return false, nil
			}
			if p.flusher != nil {
				p.flusher.Flush()
			}
			p.connBytes += int64(n)
			p.recentBytes += int64(n)
			if time.Since(p.recentStart) >= 10*time.Second {
				p.recentBytes = 0
				p.recentStart = time.Now()
			}
			if !p.gotData {
				s.noteFirstDelivery(station)
			}
			p.gotData = true
			s.markByteDelivery() // records "last byte to box" wall clock across reconnects
			if !p.measured && time.Since(p.streamStart) >= brSettle {
				if p.winStart.IsZero() {
					// First read past the settle point: start the window
					// here, do not count this partial chunk.
					p.winStart = time.Now()
				} else {
					p.winBytes += int64(n)
					if el := time.Since(p.winStart); el >= brWindow {
						if secs := el.Seconds(); secs > 0 {
							raw := int(float64(p.winBytes) * 8 / 1000 / secs)
							if br := roundStandardBitrate(raw); br > 0 {
								s.rememberBitrate(url, br)
							}
						}
						p.measured = true
					}
				}
			}
		}
		if readErr != nil {
			// Bose has closed — NO retry, otherwise an endless loop
			if errors.Is(readErr, context.Canceled) || ctx.Err() != nil {
				p.connSummary("ctx canceled")
				return false, nil
			}
			if readErr == io.EOF {
				// A finite file that was delivered completely is DONE, not a
				// broken stream. DLNA file servers advertise Content-Length
				// plus Accept-Ranges; radio streams do not, so they keep the
				// reconnect below (CDN token expiry). Reconnecting here
				// refetched the file from byte 0 into the box's running
				// decode (kitbos bundle, 2026-08-24), and the sentinel keeps
				// the caller's onDisconnect re-push out of the ending, which
				// would otherwise restart the finished recording.
				if (resp.ContentLength > 0 && p.connBytes >= resp.ContentLength &&
					strings.EqualFold(strings.TrimSpace(resp.Header.Get("Accept-Ranges")), "bytes")) ||
					fr.complete(station, p.bodyStart+p.connBytes) {
					s.logger.Info("stream proxy upstream file complete, ending the stream",
						"url", url, "connectedSec", int(time.Since(p.connStart).Seconds()), "bytes", p.connBytes)
					return false, errUpstreamFileComplete
				}
				// Clean EOF (typically CDN token expiry). Expected; the reconnect
				// is gap-free if it lands fast. INFO, with timing so a bundle shows
				// how often a station forces a reconnect.
				s.logger.Info("stream proxy upstream EOF, will reconnect", "url", url,
					"connectedSec", int(time.Since(p.connStart).Seconds()), "bytes", p.connBytes, "delivered", p.gotData)
				s.noteReconnect(station, "eof", p.connBytes, time.Since(p.connStart), s.audioGap())
				return true, nil
			}
			// Network-level read error mid-stream: this is the dropout cause for
			// the #185 class. WARN, with how long the connection survived and how
			// much it delivered, so the bundle pins the drop without a capture.
			s.logger.Warn("stream proxy upstream read fail, will reconnect", "url", url, "err", readErr,
				"connectedSec", int(time.Since(p.connStart).Seconds()), "bytes", p.connBytes, "delivered", p.gotData)
			s.noteReconnect(station, "read-fail", p.connBytes, time.Since(p.connStart), s.audioGap())
			return true, readErr
		}
	}
}

// fetchPhase names how far an abandoned upstream fetch got, from the error the
// transport left behind. It is a best-effort reading of text, which is the only
// thing available once the round trip is cancelled, and it is worth having
// anyway: "dns" and "tls" send a reader to completely different places, and
// until this existed a diagnostic said neither.
func fetchPhase(err error) string {
	if err == nil {
		return "unknown"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "dns"
	}
	s := strings.ToLower(err.Error())
	switch {
	case strings.Contains(s, "no such host"), strings.Contains(s, "dns"):
		return "dns"
	case strings.Contains(s, "tls"), strings.Contains(s, "handshake"), strings.Contains(s, "certificate"):
		return "tls"
	case strings.Contains(s, "connection refused"), strings.Contains(s, "connect:"), strings.Contains(s, "dial"):
		return "connect"
	case strings.Contains(s, "timeout"), strings.Contains(s, "deadline"):
		return "waiting for the first header"
	}
	return "unknown"
}
