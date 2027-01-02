package webui

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/netutil"
)

// Audio-notification ("announcement") support (#125), the cloud-free replacement
// for the firmware's /speaker TTS endpoint, which returns 403 without the dead
// Bose cloud app_key. STR drives it locally instead: it fetches the audio (so the
// modern TLS the box's UPnP player refuses is terminated here), plays it over
// UPnP AVTransport, and restores whatever was playing. Verified end to end on a
// Portable; see the spike notes for the hard constraints this design works around
// (the box UPnP player rejects https URIs; the radio stream proxy loops a finite
// file).

// announceTitleMax is how many bytes of the spoken text become the title the
// speaker is handed with the announcement.
const announceTitleMax = 64

// announceTitle shortens text to announceTitleMax bytes, cut between
// characters and never inside one: half a "ž" is invalid UTF-8 in the
// metadata the speaker is handed.
func announceTitle(text string) string {
	if len(text) <= announceTitleMax {
		return text
	}
	cut := announceTitleMax
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return strings.TrimSpace(text[:cut])
}

const (
	// maxAnnounceBytes caps a fetched announcement so a bad or huge URL cannot
	// exhaust the box's small RAM.
	maxAnnounceBytes = 8 << 20 // 8 MB
	// ttsChunkLimit is Google Translate TTS's practical per-request text length;
	// longer text is split and the MP3 chunks are concatenated.
	ttsChunkLimit = 180
	// announceAudioPath is the loopback URL the box pulls the announcement from.
	// Same host:port the stream proxy uses (the agent serves :8888; the box plays
	// it over loopback).
	announceAudioURL = "http://127.0.0.1:8888/announce/audio"
)

// announceTiming is the announcement clock: the waits a test shrinks so an
// announcement runs in milliseconds. Production reads
// productionAnnounceTiming; a test installs its own copy on the server
// (Server.announceTiming), so no test ever writes a package-level knob that
// an announcement of another test still reads.
type announceTiming struct {
	// poll is the gap between two now_playing reads while the clip
	// starts and plays.
	poll time.Duration
	// startPolls bounds the wait for the clip to start (12 x 500 ms).
	startPolls int
	// tail is added to the clip's own length for the box's buffer.
	tail time.Duration
	// unknownWait is the safe upper bound for a clip whose length
	// could not be read.
	unknownWait time.Duration
	// wakeTimeout bounds the wake of a speaker that was in standby.
	wakeTimeout time.Duration
	// leaveWait bounds the wait for the speaker to let go of the finished
	// clip before the interrupted source is started again.
	leaveWait time.Duration
	// bufferWait is how long a phone's stream that is starting is left alone
	// before PLAY is pressed again. 7 s were seen (#2389).
	bufferWait time.Duration
	// phoneWait bounds the whole wait for the phone after the switch back to
	// Bluetooth. With the 3 s the clip may take to go before it, it stays below
	// the 20 s the app waits for a play (playCallTimeout), which queues behind
	// the announcement.
	phoneWait time.Duration
	// verifyWait bounds the watch on a resumed station or stream.
	verifyWait time.Duration
}

// productionAnnounceTiming is the announcement clock on a real speaker.
var productionAnnounceTiming = announceTiming{
	poll:        500 * time.Millisecond,
	startPolls:  12,
	tail:        2 * time.Second,
	unknownWait: 20 * time.Second,
	wakeTimeout: 8 * time.Second,
	leaveWait:   3 * time.Second,
	bufferWait:  10 * time.Second,
	phoneWait:   16 * time.Second,
	verifyWait:  6 * time.Second,
}

// announceTimes is the announcement clock: the production values unless a
// test installed a faster one.
func (s *Server) announceTimes() *announceTiming {
	if s.announceTiming != nil {
		return s.announceTiming
	}
	return &productionAnnounceTiming
}

// nowPlayingSnapshot is the slice of the box's now_playing STR needs to restore
// playback after an announcement.
type nowPlayingSnapshot struct {
	Source string
	// Account is the sourceAccount: which socket of an input, on a speaker
	// with more than one.
	Account    string
	Location   string
	ItemName   string
	PlayStatus string
	// Position and Total: the track's position and length as the speaker
	// reports them, zero for a station or when it reports none.
	Position, Total time.Duration
}

// handleAnnounceAudio serves the most recently fetched announcement audio to the
// box exactly once, with a Content-Length so the player stops at the end. This is
// deliberately NOT the radio stream proxy: that reconnects on EOF (for endless
// live radio) and would loop a finite announcement. Loopback only: the speaker's
// own player is the one reader. The speakers of a group never fetch it, they get
// the clip posted (pushAnnounceClip) or hear it through the firmware's group.
//
// What is served is audio by type whatever was stored, with sniffing off, so
// nothing fetched can ever open as a page of the speaker's own origin.
func (s *Server) handleAnnounceAudio(w http.ResponseWriter, r *http.Request) {
	if host, _, _ := net.SplitHostPort(r.RemoteAddr); !net.ParseIP(host).IsLoopback() {
		http.Error(w, "loopback only", http.StatusForbidden)
		return
	}
	s.announceMu.Lock()
	audio := s.announceAudio
	mime := announceAudioType(s.announceMime)
	s.announceMu.Unlock()
	if len(audio) == 0 {
		http.Error(w, "no announcement queued", http.StatusNotFound)
		return
	}
	if mime == "" {
		mime = "audio/mpeg"
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(audio)))
	w.Header().Set("Accept-Ranges", "none")
	_, _ = w.Write(audio)
}

// handleAnnounce plays a short spoken/audio notification on the speaker and then
// restores whatever was playing (or returns it to standby). Body:
//
//	POST /api/announce {"text":"...", "lang":"de", "url":"...", "volume":20, "group":true}
//
// Either text (spoken via Google Translate TTS) or url (any audio URL, http or
// https) is required. lang defaults to en; volume (1..100) is optional and is
// restored afterwards. group plays it on every speaker of this speaker's group
// (announce_group.go); without it only this speaker plays it, as always. This
// is the expert/automation entry point (Home Assistant, scripts); the desktop
// app wraps it. LAN only, like handleAnnounceClip: it makes the speaker fetch
// an address of the caller's choosing.
func (s *Server) handleAnnounce(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	if s.renderer == nil || s.boxHost == "" {
		http.Error(w, "box not configured", http.StatusServiceUnavailable)
		return
	}
	var body struct {
		Text   string `json:"text"`
		Lang   string `json:"lang"`
		URL    string `json:"url"`
		Volume int    `json:"volume"`
		Group  bool   `json:"group"`
	}
	if !decodeJSONRequest(w, r, 8<<10, &body) {
		return
	}
	body.Text = strings.TrimSpace(body.Text)
	body.URL = strings.TrimSpace(body.URL)
	if body.Text == "" && body.URL == "" {
		http.Error(w, "text or url required", http.StatusBadRequest)
		return
	}
	lang := strings.TrimSpace(body.Lang)
	if lang == "" {
		lang = "en"
	}

	// Fetch the audio up front (TLS terminated here; the box's UPnP player cannot
	// fetch https itself). Do this before touching playback so a bad URL fails
	// without having interrupted anything.
	audio, mime, err := s.fetchAnnounceAudio(r.Context(), body.Text, lang, body.URL)
	if err != nil {
		s.logger.Warn("announce: fetch failed", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "could not fetch announcement audio", "detail": announceFetchReason(err)})
		return
	}
	title := body.Text
	if title == "" {
		title = "Announcement"
	}
	clip := announceClip{audio: audio, mime: mime, title: announceTitle(title), volume: body.Volume}
	if body.Group {
		s.announceToGroup(w, r, clip, false)
		return
	}
	// Respond now and run the interrupt/play/resume cycle in the background. The
	// cycle takes ~5 s (play + resume), and holding the HTTP response open that
	// long made the desktop app's POST connection drop on BCO boxes: it arrives
	// via the :17008 PREROUTING REDIRECT, the long-held connection was reset
	// before the response, boxDo then fell through to :8888 (chipset-refused) and
	// surfaced "connection refused" even though the announcement had played fine
	// (Jens, 2026-06-17, taigan Portable). The audio fetch above stays
	// synchronous so a bad URL / TTS failure is still reported to the caller.
	writeJSON(w, http.StatusOK, s.startAnnouncement(clip, nil, false))
}

// startAnnouncement plays clip on this speaker in the background and returns
// the answer for the caller. carried are the volumes of the members of a live
// group that hear this speaker's clip (nil outside a group announcement).
// group holds the play-triggered group re-form off while the members play
// clips of their own, so a woken main speaker does not pull them into its
// group mid-clip.
func (s *Server) startAnnouncement(clip announceClip, carried *carriedVolumes, group bool) map[string]any {
	// Silence in front of the speech, so the speaker's late amplifier unmute
	// does not swallow the first word (#826). Covers TTS and MP3 url clips;
	// any other format is left untouched.
	audio := withSilentLeadIn(clip.audio, clip.mime, announceLeadIn)
	mime, title, volume := clip.mime, clip.title, clip.volume
	durMs := announceDurationMs(audio, mime)
	if group {
		s.hushGroupForm(groupAnnounceHush(durMs))
	}
	go func() {
		// Serialise against other box commands (play, volume) for the whole
		// interrupt/resume cycle so nothing interleaves mid-sequence. Publish the
		// audio for the box to fetch under the same lock, so a second announcement
		// cannot swap it out mid-play.
		s.boxCmdMu.Lock()
		defer s.boxCmdMu.Unlock()
		s.announceMu.Lock()
		s.announceAudio = audio
		s.announceMime = mime
		s.announceMu.Unlock()

		// Detached from the request: r.Context() is cancelled once the handler
		// returned above, so use a fresh background context for the whole cycle.
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
		defer cancel()
		s.runAnnouncementWith(ctx, audio, mime, title, volume, durMs, carried)
	}()
	return announceAnswer(len(audio), durMs)
}

// groupAnnounceHush is how long a group announcement holds the group re-form
// off: the clip, the wake before it and the restore after it, never less than
// an alarm's window.
func groupAnnounceHush(durMs int64) time.Duration {
	d := time.Duration(durMs)*time.Millisecond + 45*time.Second
	if durMs <= 0 {
		d = productionAnnounceTiming.unknownWait + 45*time.Second
	}
	if d < groupFormHushWindow {
		d = groupFormHushWindow
	}
	return d
}

// announceAnswer is the POST /api/announce reply, sent once the audio is
// fetched and the announcement queued. durationMs says how long the clip plays
// (lead-in included), read off the MP3 frame headers or the WAV header of the
// bytes already in memory (announce_duration.go), so an automation can wait for
// the end; it is left out when it cannot be told.
func announceAnswer(size int, durMs int64) map[string]any {
	answer := map[string]any{"ok": true, "queued": true, "bytes": size}
	if durMs > 0 {
		answer["durationMs"] = durMs
	}
	return answer
}

// runAnnouncement is the interrupt/play/resume cycle behind handleAnnounce.
// The caller holds boxCmdMu and has published the audio. durMs is the clip's
// length from its frame walk; 0 falls back to the first-header estimate.
func (s *Server) runAnnouncement(ctx context.Context, audio []byte, mime, title string, volume int, durMs int64) {
	s.runAnnouncementWith(ctx, audio, mime, title, volume, durMs, nil)
}

// runAnnouncementWith is runAnnouncement for a group announcement's main
// speaker: carried (nil-safe) are the members that hear this clip through the
// firmware group, set to the announcement volume with this speaker and put
// back with it.
func (s *Server) runAnnouncementWith(ctx context.Context, audio []byte, mime, title string, volume int, durMs int64, carried *carriedVolumes) {
	// Before anything is stopped: the running stream ending is STR's doing.
	defer s.holdSpeakerForClip(ctx)()
	run := announceRun{began: time.Now()}
	prev := s.snapshotBeforeAnnounce(ctx)
	defer s.holdGroupKickForClip(prev)()
	wasStandby := prev.Source == "STANDBY"
	changedVol := volume > 0
	prevVol := -1
	if changedVol {
		for try := 1; ; try++ {
			prevVol = s.readVolume(ctx)
			if prevVol >= 0 || try >= announceReadTries || ctx.Err() != nil {
				break
			}
			time.Sleep(s.announceTimes().poll)
		}
		if prevVol < 0 {
			s.logger.Warn("announce: the volume could not be read and so could not be put back, playing at the current volume")
			changedVol = false
		}
	}

	if wasStandby {
		if err := s.announceWake(ctx); err != nil {
			s.logger.Warn("announce: wake failed, playing anyway", "err", err)
		}
	}

	if err := s.startAnnouncementClip(ctx, prev, title, mime, changedVol, volume, carried); err != nil {
		s.logger.Warn("announce: play failed", "err", err,
			"prevSource", prev.Source, "prevLocation", truncateLoc(prev.Location))
		if errors.Is(err, errNativeStationKept) && !wasStandby {
			// The handover already put the native station back on with the
			// speaker's own PLAY key; only the volume is left to undo.
			if changedVol && prevVol >= 0 {
				_ = s.announceSetVolume(ctx, prevVol)
			}
			carried.restore(ctx, s)
			return
		}
		s.restoreAfterAnnounceWith(ctx, run, prev, prevVol, wasStandby, changedVol, carried)
		return
	}
	estDur := float64(durMs) / 1000
	if durMs <= 0 {
		estDur = mp3DurationSec(audio)
	}
	s.logger.Info("announce: playing", "bytes", len(audio), "estSec", fmt.Sprintf("%.1f", estDur), "title", title,
		"wasStandby", wasStandby, "prevSource", prev.Source, "prevStatus", prev.PlayStatus,
		"prevLocation", truncateLoc(prev.Location))

	run.left, run.clipAt = s.waitAnnounceDone(ctx, estDur)
	s.restoreAfterAnnounceWith(ctx, run, prev, prevVol, wasStandby, changedVol, carried)
}

// startAnnouncementClip stops what is playing, then sets the announcement
// volume, then plays the clip, in that order.
//
// The order is the fix for #1359: the volume used to be raised while the old
// source was still playing, and the clip push bypassed the native-station
// handover, so a native radio station blasted at announcement volume until the
// clip finally took over. Now the source is stopped first: a UPnP stream with
// a transport Stop, a station the speaker plays itself with its own STOP key
// (pushOverNativeStation for LOCAL_INTERNET_RADIO, which also checks that the
// speaker let go of it). The volume is only set once the clip is loaded and
// nothing else is audible. A push the box refuses in the wrong transport state
// is cleared and tried once more, like every other play. The carried members
// of a group announcement (nil-safe) get the announcement volume at the same
// moment as this speaker.
func (s *Server) startAnnouncementClip(ctx context.Context, prev nowPlayingSnapshot, title, mime string, changedVol bool, volume int, carried *carriedVolumes) error {
	src := strings.TrimSpace(prev.Source)
	switch {
	case strings.EqualFold(src, "UPNP"):
		if err := s.renderer.Stop(ctx); err != nil {
			s.logger.Debug("announce: transport stop before the clip returned", "err", err)
		}
	case boxOwnedSource(src) && !strings.EqualFold(src, nativeRadioSource):
		// Bluetooth, AUX and the like: the speaker plays them itself, so its
		// own STOP key is the way to silence them. A native radio station is
		// stopped by pushOverNativeStation below.
		s.stopNativeStation(ctx)
	}
	push := func() error {
		if err := s.renderer.SetURIMime(ctx, announceAudioURL, title, "", mime); err != nil {
			return fmt.Errorf("announce clip seturi: %w", err)
		}
		if changedVol {
			if err := s.announceSetVolume(ctx, s.capVolume(clampVolume(volume))); err != nil {
				s.logger.Warn("announce: setting the announcement volume failed", "err", err)
			}
			carried.raise(ctx, s)
		}
		if err := s.renderer.Play(ctx); err != nil {
			return fmt.Errorf("announce clip play: %w", err)
		}
		return nil
	}
	return s.pushOverNativeStation(ctx, title, func() error {
		err := push()
		if !isWrongStateRejection(err) {
			return err
		}
		s.logger.Warn("announce: the speaker refused the clip in a wrong transport state, clearing the transport and pushing again", "err", err)
		s.clearTransportForReplay(ctx)
		return push()
	})
}

// truncateLoc shortens a now_playing location for the log: a native station
// descriptor is a long base64 blob.
func truncateLoc(loc string) string {
	const limit = 80
	if len(loc) <= limit {
		return loc
	}
	return loc[:limit] + "..."
}

// snapshotNowPlaying reads the box's current now_playing so STR can restore it
// after the announcement. Best-effort: a read error yields an empty snapshot.
func (s *Server) snapshotNowPlaying(ctx context.Context) nowPlayingSnapshot {
	return s.readBoxSnapshot(ctx)
}

// announceReadTries bounds how often a failed read before an announcement is
// repeated.
const announceReadTries = 3

// snapshotBeforeAnnounce is snapshotNowPlaying for the one read an
// announcement hangs on: what to put back, and whether the speaker was asleep.
// A read that fails is tried again. An empty Source at the end means unknown,
// never standby: the power toggle that puts a sleeping speaker back would
// switch a playing one off (#2389).
func (s *Server) snapshotBeforeAnnounce(ctx context.Context) nowPlayingSnapshot {
	for try := 1; ; try++ {
		np := s.snapshotNowPlaying(ctx)
		if np.Source != "" || ctx.Err() != nil {
			return np
		}
		if try >= announceReadTries {
			s.logger.Warn("announce: could not read what the speaker is doing, playing the clip without bringing anything back", "tries", try)
			return np
		}
		time.Sleep(s.announceTimes().poll)
	}
}

// readVolume returns the box's current target volume, or -1 on error.
func (s *Server) readVolume(ctx context.Context) int {
	if s.announceVolumeFn != nil {
		return s.announceVolumeFn(ctx)
	}
	b, err := boxGet(ctx, "http://"+s.boxHost+":8090/volume", 4<<10)
	if err != nil {
		return -1
	}
	var v struct {
		Target int `xml:"targetvolume"`
	}
	if xml.Unmarshal(b, &v) == nil {
		return v.Target
	}
	return -1
}

// announceSetVolume writes the box volume for an announcement and its restore.
func (s *Server) announceSetVolume(ctx context.Context, vol int) error {
	s.noteStrLevelWrite(vol)
	s.clipKick.noteVolumeWrite()
	if s.announceSetVolumeFn != nil {
		return s.announceSetVolumeFn(ctx, vol)
	}
	return boxapi.New(s.boxHost).SetVolume(ctx, vol)
}

// waitAnnounceDone blocks until the box has played the announcement to its end.
// The Portable does NOT reliably report STOP for a finite UPnP track (it sits in
// PLAY_STATE on the finished clip), so the clip's own duration drives the timing:
// wait the duration plus a small tail for the box's buffer. A real STOP, or the
// box moving off the announcement URL (firmware that does report it), ends the
// wait early. estDur<=0 (unparsable audio) falls back to a safe fixed cap.
//
// left names what the speaker went to when it dropped a clip it was already
// playing for something else: another stream or a source of its own. Nothing
// but a person (or an app) does that. clipAt is when the clip was first seen
// playing, zero for never.
func (s *Server) waitAnnounceDone(ctx context.Context, estDur float64) (left string, clipAt time.Time) {
	times := s.announceTimes()
	seen := false
	// Wait for it to actually start playing (max 6s).
	for i := 0; i < times.startPolls && ctx.Err() == nil; i++ {
		np := s.snapshotNowPlaying(ctx)
		if strings.Contains(np.Location, "/announce/audio") && np.PlayStatus == "PLAY_STATE" {
			seen, clipAt = true, time.Now()
			s.noteClipPlaying(clipAt)
			break
		}
		time.Sleep(times.poll)
	}
	wait := times.unknownWait
	if estDur > 0 {
		wait = time.Duration(estDur*float64(time.Second)) + times.tail
	}
	deadline := time.Now().Add(wait)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		np := s.snapshotNowPlaying(ctx)
		if np.Source == "" { // a failed read does not end the clip
			time.Sleep(times.poll)
			continue
		}
		if !strings.Contains(np.Location, "/announce/audio") {
			switch {
			case !seen:
			case boxOwnedSource(np.Source):
				return np.Source, clipAt
			case strings.EqualFold(np.Source, "UPNP") && isAbsoluteHTTP(np.Location):
				return truncateLoc(np.Location), clipAt
			}
			return "", clipAt
		}
		if np.PlayStatus == "STOP_STATE" {
			return "", clipAt
		}
		time.Sleep(times.poll)
	}
	return "", clipAt
}

// mp3DurationSec estimates the playback length of a CBR MP3 (Google Translate TTS
// is constant-bitrate) from its first frame header: duration = bytes / (bitrate/8).
// Returns 0 if no valid frame header is found, so the caller uses a fixed cap.
func mp3DurationSec(b []byte) float64 {
	mpeg1L3 := []int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mpeg2L3 := []int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	limit := len(b) - 4
	if limit > 1<<16 {
		limit = 1 << 16 // the first frame is near the start; don't scan the whole clip
	}
	for i := 0; i < limit; i++ {
		if b[i] != 0xFF || b[i+1]&0xE0 != 0xE0 {
			continue
		}
		ver := (b[i+1] >> 3) & 0x03   // 3=MPEG1, 2=MPEG2, 0=MPEG2.5
		layer := (b[i+1] >> 1) & 0x03 // 1=Layer III
		if layer != 0x01 {
			continue
		}
		brIdx := (b[i+2] >> 4) & 0x0F
		if brIdx == 0 || brIdx == 0x0F {
			continue
		}
		kbps := mpeg2L3[brIdx]
		if ver == 0x03 {
			kbps = mpeg1L3[brIdx]
		}
		if kbps == 0 {
			continue
		}
		return float64(len(b)) * 8 / float64(kbps*1000)
	}
	return 0
}

// restoreAfterAnnounce puts the box back the way it was: the finished clip is
// stopped so it releases the transport, the volume goes back, and then either
// the speaker returns to standby (it was asleep before) or the previous source
// is resumed, see resumeAfterAnnounce. What the listener asked for since the
// announcement began comes first (announceRun): a newer play is left alone, a
// Stop or Pause keeps the previous source off.
func (s *Server) restoreAfterAnnounce(ctx context.Context, run announceRun, prev nowPlayingSnapshot, prevVol int, wasStandby, changedVol bool) {
	s.restoreAfterAnnounceWith(ctx, run, prev, prevVol, wasStandby, changedVol, nil)
}

// announceRun is what an announcement knows about the time it took: when it
// began, when its clip was first seen playing, and what the speaker left the
// clip for ("" when it played out).
type announceRun struct {
	began  time.Time
	clipAt time.Time
	left   string
}

// newerPlayDuringAnnounce says which play started since the announcement began,
// "" for none. The announcement's own pushes carry none of these marks: it
// records no play and presses no preset key.
//
// woken is a speaker the announcement took out of standby. Its firmware starts
// the last station by itself and reports it like a key press, so there only a
// play asked for from outside the speaker counts, and a key pressed once the
// clip was playing (keyTookWokenClip).
func (s *Server) newerPlayDuringAnnounce(run announceRun, woken bool) string {
	switch {
	case s.requestedPlaySince(run.began):
		return "a play was asked for in the app or over the network"
	case woken:
		if s.keyTookWokenClip(run) {
			return "a preset key was pressed while the clip played"
		}
		return ""
	case s.keyPlayedSince(run.began):
		return "a preset key was pressed"
	case s.play.userPlayedSince(run.began):
		return "another play was started"
	case run.left != "":
		return "the speaker was switched to " + run.left
	}
	return ""
}

// keyTookWokenClip tells a key pressed during the clip on a woken speaker from
// the firmware's own start of its last station, which sends the same preset
// frame: that one comes with the wake, before the clip plays, and no key
// activity goes with it.
//
// Where the speaker is after the press proves nothing. A Portable went from the
// clip to the station and 0.3 s later back to the stopped clip for a second,
// and the read that ended the clip fell into that second. Only a firmware that
// never reports activity is asked whether it left the clip. The activity frame
// comes up to 0.2 s after the preset frame, so a fresh one gets one more look.
func (s *Server) keyTookWokenClip(run announceRun) bool {
	if run.clipAt.IsZero() || !s.keyPlayedSince(run.clipAt) {
		return false
	}
	if s.lastKeyActivity().IsZero() {
		return run.left != ""
	}
	if s.keyWithActivitySince(run.clipAt) {
		return true
	}
	if time.Since(s.lastKeyPlay()) < keyActivityWithin {
		time.Sleep(s.announceTimes().poll)
	}
	return s.keyWithActivitySince(run.clipAt)
}

// keyActivityWithin is how far a preset frame and the key activity of the same
// press lie apart at most.
const keyActivityWithin = time.Second

// keyWithActivitySince reports whether the last preset frame came after t and
// has a key activity of its own. The speaker also reports activity for a volume
// STR writes: one that came after such a write, for a frame from before it, is
// taken for that echo.
func (s *Server) keyWithActivitySince(t time.Time) bool {
	key, activity := s.lastKeyPlay(), s.lastKeyActivity()
	if !key.After(t) || !activity.After(t) || activity.Sub(key).Abs() > keyActivityWithin {
		return false
	}
	wrote := s.clipKick.lastVolumeWrite()
	return !wrote.After(key) || activity.Before(wrote)
}

// lastKeyActivity is when the speaker last reported a key, zero for never.
func (s *Server) lastKeyActivity() time.Time {
	if s.userActivityFn == nil {
		return time.Time{}
	}
	return s.userActivityFn()
}

// restoreAfterAnnounceWith is restoreAfterAnnounce that also puts the carried
// members' volumes back (nil-safe), right after this speaker's own.
func (s *Server) restoreAfterAnnounceWith(ctx context.Context, run announceRun, prev nowPlayingSnapshot, prevVol int, wasStandby, changedVol bool, carried *carriedVolumes) {
	// Asked before the stop: it would end the newer play instead of the clip.
	newer := s.newerPlayDuringAnnounce(run, wasStandby)
	off := newer == "" && s.switchedOffNow(ctx)
	if s.renderer != nil && newer == "" && !off {
		if err := s.renderer.Stop(ctx); err != nil {
			s.logger.Debug("announce: transport stop after the clip returned", "err", err)
		}
		if !wasStandby {
			s.waitClipReleased(ctx)
		}
	}
	if newer == "" { // before the write below, whose echo reads like a key
		newer = s.newerPlayDuringAnnounce(run, wasStandby)
	}
	if changedVol && prevVol >= 0 {
		if err := s.announceSetVolume(ctx, prevVol); err != nil {
			s.logger.Warn("announce: volume restore failed", "err", err, "volume", prevVol)
		} else {
			// A speaker in standby takes the level without waking and sends no
			// volume frame for it; noted, so the next wake does not come back
			// at the announcement's level (wakelevel.go). Switched on, its
			// frame says the same.
			s.noteLevelWritten(prevVol)
		}
	}
	carried.restore(ctx, s)
	if newer == "" { // it can also have come while the clip was let go
		newer = s.newerPlayDuringAnnounce(run, wasStandby)
	}
	leave := func() {
		s.notePersonTookClip()
		s.logger.Info("announce: something newer plays now, leaving the speaker to it",
			"reason", newer, "source", prev.Source)
	}
	if newer != "" {
		leave()
		return
	}
	if off || s.switchedOffNow(ctx) {
		s.logger.Info("announce: the speaker was switched off during the announcement, leaving it off",
			"source", prev.Source)
		return
	}
	if wasStandby {
		// Once more, right before the toggle: it would end what a key pressed
		// at the end of the clip is starting.
		if newer = s.newerPlayDuringAnnounce(run, true); newer != "" {
			leave()
			return
		}
		if err := s.announcePowerToggle(ctx); err != nil {
			s.logger.Warn("announce: standby restore failed", "err", err)
		}
		return
	}
	if s.explicitStopAfter(run.began) {
		s.logger.Info("announce: stop or pause was pressed during the announcement, not bringing the previous source back",
			"source", prev.Source)
		return
	}
	s.resumeAfterAnnounce(ctx, run.began, prev)
}

// switchedOffNow reports whether the speaker is in standby, on two reads in a
// row: somebody switched it off since the clip started. A failed read is no
// standby.
func (s *Server) switchedOffNow(ctx context.Context) bool {
	if s.snapshotNowPlaying(ctx).Source != "STANDBY" {
		return false
	}
	time.Sleep(s.announceTimes().poll)
	return s.snapshotNowPlaying(ctx).Source == "STANDBY"
}

// announceWake takes a speaker out of standby for the clip.
func (s *Server) announceWake(ctx context.Context) error {
	if s.announceWakeFn != nil {
		return s.announceWakeFn(ctx)
	}
	return boxcli.WakeAndWait(ctx, s.boxHost, s.announceTimes().wakeTimeout, s.logger)
}

// announcePowerToggle sends the speaker's power toggle. It switches a speaker
// that is on off, so only a speaker that was read in standby gets it.
func (s *Server) announcePowerToggle(ctx context.Context) error {
	if s.announcePowerFn != nil {
		return s.announcePowerFn(ctx)
	}
	_, err := boxcli.Send(ctx, s.boxHost, "sys power")
	return err
}

// waitClipReleased waits, after the transport Stop, until the speaker has
// actually let go of the announcement clip: it leaves UPNP, or reports the
// stop on two reads in a row.
//
// The Stop lands asynchronously. Live on a Portable (2026-12-01), the /select
// of the interrupted radio station went out 1.7 s after the clip's estimated
// end while the speaker was still on the clip; it switched to the station, and
// 0.4 s later the clip's own teardown arrived and left it on INVALID_SOURCE,
// silent, with "resumed the native station" in the log. Every resume that
// went out after the speaker had left UPNP came back. Bounded by leaveWait, so
// a firmware that sits in UPNP after a stop only costs that wait.
func (s *Server) waitClipReleased(ctx context.Context) {
	times := s.announceTimes()
	deadline := time.Now().Add(times.leaveWait)
	stopped := 0
	for ctx.Err() == nil && time.Now().Before(deadline) {
		np := s.snapshotNowPlaying(ctx)
		if np.Source != "" && !strings.EqualFold(np.Source, "UPNP") {
			return
		}
		if np.PlayStatus == "STOP_STATE" {
			stopped++
			if stopped >= 2 {
				return
			}
		} else {
			stopped = 0
		}
		time.Sleep(times.poll)
	}
	s.logger.Info("announce: the speaker still holds the clip after the stop, resuming anyway")
}

// announceWasPlaying reports whether a now_playing status means the source was
// audible when the announcement interrupted it.
func announceWasPlaying(status string) bool {
	return status == "PLAY_STATE" || status == "BUFFERING_STATE"
}

// resumeAfterAnnounce brings back the source the announcement interrupted, the
// way that source is started, not by re-pushing whatever location the box
// reported (#1359).
//
//   - Only a source that was playing comes back. A paused or stopped one stays
//     as it was.
//   - A native station (LOCAL_INTERNET_RADIO) reports a relative
//     "/station?data=..." descriptor, which is not a URL the UPnP player can
//     fetch. It goes back through the speaker's own /select, the same call the
//     app's preset recall uses, with the stream the descriptor names as the
//     fallback.
//   - A UPnP stream STR started is pushed again through the wrong-state repair.
//   - Bluetooth and the sockets (AUX, TV) go back through /select, like the
//     Input switch does, see resumeInputAfterAnnounce (#2389).
//   - Anything else (AirPlay, the speaker's own Spotify entry) is left alone:
//     STR cannot start it, and pushing its location over UPnP only fails.
func (s *Server) resumeAfterAnnounce(ctx context.Context, began time.Time, prev nowPlayingSnapshot) {
	if prev.Source == "" {
		return // unknown, said so when the reads failed
	}
	if !announceWasPlaying(prev.PlayStatus) {
		s.logger.Info("announce: the previous source was not playing, leaving it as it was",
			"source", prev.Source, "status", prev.PlayStatus)
		return
	}
	switch src := strings.TrimSpace(prev.Source); {
	case strings.EqualFold(src, nativeRadioSource):
		s.resumeNativeAfterAnnounce(ctx, prev)
	case strings.EqualFold(src, "UPNP"):
		s.resumeUPnPAfterAnnounce(ctx, prev)
	case isInputSource(src):
		s.resumeInputAfterAnnounce(ctx, began, prev)
	default:
		s.logger.Info("announce: the previous source is not one STR can resume, leaving it",
			"source", src, "location", truncateLoc(prev.Location))
	}
}

// isInputSource reports a source the listener feeds from outside: Bluetooth or
// a socket. The speaker comes back to it with /select alone.
func isInputSource(src string) bool {
	switch strings.ToUpper(src) {
	case bluetoothSource, "AUX", "LOCAL", "PRODUCT":
		return true
	}
	return false
}

// resumeInputAfterAnnounce switches the speaker back to the input the
// announcement interrupted. Left on the finished clip, the display asked for a
// preset and the phone's music stayed paused (#2389). A socket sounds as soon
// as it is selected. Bluetooth was paused by the STOP key before the clip, so
// the speaker's PLAY key asks the phone to go on, unless it already did.
func (s *Server) resumeInputAfterAnnounce(ctx context.Context, began time.Time, prev nowPlayingSnapshot) {
	src := strings.TrimSpace(prev.Source)
	body, ok := s.contentItemForSource(ctx, src, prev.Account)
	if !ok {
		s.logger.Info("announce: the speaker does not list the interrupted input, leaving it",
			"source", src)
		return
	}
	if err := s.postSelect(ctx, body); err != nil {
		s.logger.Warn("announce: switching back to the interrupted input failed", "source", src, "err", err)
		return
	}
	if !strings.EqualFold(src, bluetoothSource) {
		s.logger.Info("announce: switched back to the interrupted input", "source", src)
		return
	}
	w := s.watchPhone(src, began)
	playing, onSource := w.await(ctx)
	switch {
	case w.gaveWay != "":
		w.logGaveWay(0)
	case !onSource:
		s.logger.Warn("announce: the speaker did not come back to the interrupted input", "source", src)
	case playing:
		s.logger.Info("announce: switched back to the interrupted input, it plays again", "source", src)
	default:
		w.askToPlayOn(ctx)
	}
}

// bluetoothPlayPresses bounds how often the PLAY key asks the phone to go on.
const bluetoothPlayPresses = 4

// phoneWatch brings a phone back after an announcement. The announcement still
// holds boxCmdMu, so a play asked for meanwhile waits behind it: the watch ends
// as soon as somebody asks for something else, and at until in any case.
type phoneWatch struct {
	s   *Server
	src string
	// began is the start of the announcement: what somebody asked for since
	// then counts, also while the source was looked up and selected.
	began time.Time
	until time.Time
	// bufferUntil is how long a starting phone is left alone, counted from the
	// first BUFFERING_STATE; zero before that one.
	bufferUntil time.Time
	// status is the play status last read, gaveWay what ended the watch early.
	status, gaveWay string
}

func (s *Server) watchPhone(src string, began time.Time) *phoneWatch {
	return &phoneWatch{s: s, src: src, began: began, until: time.Now().Add(s.announceTimes().phoneWait)}
}

// askToPlayOn presses the speaker's PLAY key until the phone plays. One
// press was not enough (#2389, ST20 with a Pixel 7): it went out 3.4 s after
// the speaker was back on Bluetooth, the phone's volume only arrived 1.7 s
// later, and 35 s on the speaker still said connected and not playing, while a
// later press started the music. Each press is watched before the next one, and
// a speaker somebody switched to another source is left alone.
//
// A press that made the phone start is not repeated while the speaker fills
// its buffer. In a later report (#2389) the phone started 0.2 s after the
// second press, the speaker then reported BUFFERING_STATE for 7 s, and two more
// presses went into that start; the music came out in fast bursts with gaps.
// On the run that sounded right no press followed the start. That the presses
// caused it is not proven.
func (w *phoneWatch) askToPlayOn(ctx context.Context) {
	s := w.s
	for press := 1; press <= bluetoothPlayPresses && ctx.Err() == nil && time.Now().Before(w.until); press++ {
		if w.userWantsElse() {
			w.logGaveWay(press - 1)
			return
		}
		sent := s.resumeNativeStation(ctx)
		pressed := time.Now()
		playing, onSource := w.await(ctx)
		switch {
		case w.gaveWay != "":
			w.logGaveWay(press)
			return
		case playing:
			s.logger.Info("announce: switched back to the interrupted input, the phone plays on",
				"source", w.src, "playKeyPresses", press, "afterPressMs", time.Since(pressed).Milliseconds())
			return
		case !onSource:
			s.logger.Info("announce: the speaker left the interrupted input, not asking the phone again",
				"source", w.src, "playKeyPresses", press)
			return
		}
		s.logger.Info("announce: asked the phone to play on, it does not play yet",
			"source", w.src, "playKeyPresses", press, "playKeySent", sent, "status", w.status)
	}
	s.logger.Warn("announce: the phone did not play on after the announcement", "source", w.src, "status", w.status)
}

// userWantsElse reports, and keeps in gaveWay, whether somebody asked for
// another play, a stop or a pause since the watch began.
func (w *phoneWatch) userWantsElse() bool {
	switch {
	case w.s.explicitStopAfter(w.began):
		w.gaveWay = "stop or pause was pressed"
	case w.s.playWaitingSince(w.began):
		w.gaveWay = "a play waits for the announcement to end"
	default:
		w.gaveWay = w.s.newerPlayDuringAnnounce(announceRun{began: w.began}, false)
	}
	return w.gaveWay != ""
}

func (w *phoneWatch) logGaveWay(presses int) {
	w.s.logger.Info("announce: not asking the phone to play on any more",
		"reason", w.gaveWay, "source", w.src, "playKeyPresses", presses, "status", w.status)
}

// await watches the speaker after the switch back to src or a press: whether it
// plays there, and whether it got there at all. It returns early once src plays
// or somebody wants something else, and stays longer while src is buffering.
func (w *phoneWatch) await(ctx context.Context) (playing, onSource bool) {
	s, times := w.s, w.s.announceTimes()
	ctx, cancel := context.WithDeadline(ctx, w.until)
	defer cancel()
	deadline := time.Now().Add(times.leaveWait)
	buffering := false
	for ctx.Err() == nil && !w.userWantsElse() {
		now := time.Now()
		if !now.Before(deadline) && (!buffering || !now.Before(w.bufferUntil)) {
			break
		}
		np := s.snapshotNowPlaying(ctx)
		if np.Source != "" { // a failed read says nothing about the source
			onSource, w.status = strings.EqualFold(np.Source, w.src), np.PlayStatus
			buffering = onSource && np.PlayStatus == "BUFFERING_STATE"
			if buffering && w.bufferUntil.IsZero() {
				w.bufferUntil = time.Now().Add(times.bufferWait)
			}
		}
		if onSource && np.PlayStatus == "PLAY_STATE" {
			return true, true
		}
		time.Sleep(times.poll)
	}
	return false, onSource
}

// resumeNativeAfterAnnounce brings a native station back: /select first, then
// the stream its descriptor names (or the last play, when it is that station)
// over UPnP.
func (s *Server) resumeNativeAfterAnnounce(ctx context.Context, prev nowPlayingSnapshot) {
	if prev.Location != "" {
		err := s.selectNativeStation(ctx, prev.Location, prev.ItemName)
		if err == nil && !s.nativeResumeFellOff(ctx) {
			s.logger.Info("announce: resumed the native station through /select",
				"title", prev.ItemName, "location", truncateLoc(prev.Location))
			return
		}
		if err == nil {
			// The speaker took the station and dropped it again. Once more,
			// then the UPnP fallback below.
			s.logger.Warn("announce: the resumed station fell off to INVALID_SOURCE, selecting it again",
				"title", prev.ItemName)
			err = s.selectNativeStation(ctx, prev.Location, prev.ItemName)
			if err == nil && !s.nativeResumeFellOff(ctx) {
				s.logger.Info("announce: resumed the native station through /select on the second try",
					"title", prev.ItemName, "location", truncateLoc(prev.Location))
				return
			}
			if err == nil {
				err = errors.New("the station fell off twice")
			}
		}
		s.logger.Warn("announce: /select of the native station failed, falling back to a UPnP push",
			"err", err, "title", prev.ItemName)
	}
	streamURL, title := "", prev.ItemName
	if st, ok := DecodeNativeStation(prev.Location); ok {
		streamURL = st.StreamURL
		if title == "" {
			title = st.Name
		}
	} else if isAbsoluteHTTP(prev.Location) {
		streamURL = prev.Location
	}
	art, mime := "", ""
	if streamURL == "" {
		if lp, ok := s.lastPlayCopy(); ok && lp.boxURL != "" &&
			(lp.fromBox || (title != "" && strings.EqualFold(lp.title, title))) {
			streamURL, art, mime = lp.boxURL, lp.art, lp.mime
			if title == "" {
				title = lp.title
			}
		}
	}
	if streamURL == "" {
		s.logger.Warn("announce: no stream to resume the native station with",
			"title", prev.ItemName, "location", truncateLoc(prev.Location))
		return
	}
	if err := s.playWithWrongStateRepair(ctx, streamURL, title, art, mime); err != nil {
		s.logger.Warn("announce: resume failed", "err", err, "url", streamURL)
		return
	}
	s.logger.Info("announce: resumed the native station over UPnP", "url", streamURL, "title", title)
}

// nativeResumeFellOff watches a station just started through /select and
// reports whether the speaker dropped it to INVALID_SOURCE before it played.
// Anything else ends the watch quietly: the station playing, or somebody
// switching the speaker to another source or off in the meantime, which is
// not STR's to undo.
func (s *Server) nativeResumeFellOff(ctx context.Context) bool {
	times := s.announceTimes()
	deadline := time.Now().Add(times.verifyWait)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		np := s.snapshotNowPlaying(ctx)
		switch {
		case strings.EqualFold(np.Source, "INVALID_SOURCE"):
			return true
		case strings.EqualFold(np.Source, nativeRadioSource) && np.PlayStatus == "PLAY_STATE":
			return false
		case np.Source != "" && !strings.EqualFold(np.Source, nativeRadioSource) &&
			!strings.EqualFold(np.Source, "UPNP"):
			return false
		}
		time.Sleep(times.poll)
	}
	return false
}

// resumeUPnPAfterAnnounce pushes the UPnP stream STR was playing again, with
// the artwork and mime of the last play when it is that stream.
func (s *Server) resumeUPnPAfterAnnounce(ctx context.Context, prev nowPlayingSnapshot) {
	loc := prev.Location
	if !isAbsoluteHTTP(loc) || strings.Contains(loc, "/announce/audio") {
		s.logger.Info("announce: the previous UPnP item has no stream to resume",
			"location", truncateLoc(loc))
		return
	}
	title, art, mime := prev.ItemName, "", guessAudioMime(loc)
	if lp, ok := s.lastPlayCopy(); ok && lp.boxURL == loc {
		art, mime = lp.art, lp.mime
		if title == "" {
			title = lp.title
		}
	}
	for push := 1; push <= 2; push++ {
		pushedAt := time.Now()
		if err := s.playWithWrongStateRepair(ctx, loc, title, art, mime); err != nil {
			s.logger.Warn("announce: resume failed", "err", err, "url", loc)
			return
		}
		np, fellOff := s.awaitResumedStream(ctx)
		if !fellOff {
			s.logger.Info("announce: resumed previous playback", "url", loc, "title", title,
				"source", np.Source, "status", np.PlayStatus, "pushes", push)
			return
		}
		if s.explicitStopAfter(pushedAt) || s.newerPlayDuringAnnounce(announceRun{began: pushedAt}, false) != "" {
			return
		}
		s.logger.Warn("announce: the resumed stream fell off to INVALID_SOURCE", "url", loc, "title", title, "pushes", push)
	}
}

// awaitResumedStream watches a stream just pushed again until the speaker
// plays it, and reports the last state read and whether the speaker dropped it
// to INVALID_SOURCE. The Play returns before now_playing names the stream, so
// without the wait an announcement queued behind this one read the finished
// clip, took it for "nothing was playing" and left Spotify off (#2389).
// INVALID_SOURCE counts only once the speaker had shown the stream, or when it
// is all that is left at the end of the watch: right after the push it can
// still be the clip's own teardown. Any other source is somebody's choice.
func (s *Server) awaitResumedStream(ctx context.Context) (last nowPlayingSnapshot, fellOff bool) {
	times := s.announceTimes()
	deadline := time.Now().Add(times.verifyWait)
	shown, invalid := false, 0
	for ctx.Err() == nil && time.Now().Before(deadline) {
		np := s.snapshotNowPlaying(ctx)
		if np.Source != "" { // a failed read says nothing
			last = np
		}
		switch {
		case np.Source == "":
		case strings.EqualFold(np.Source, "INVALID_SOURCE"):
			invalid++
			// Twice in a row: a single one can be the switch itself.
			if shown && invalid >= 2 {
				return last, true
			}
		case !strings.EqualFold(np.Source, "UPNP"):
			return last, false
		case !strings.Contains(np.Location, "/announce/audio"):
			shown, invalid = true, 0
			if np.PlayStatus == "PLAY_STATE" {
				return last, false
			}
		}
		time.Sleep(times.poll)
	}
	return last, ctx.Err() == nil && strings.EqualFold(last.Source, "INVALID_SOURCE")
}

// lastPlayCopy returns a copy of the last play, if there is one.
func (s *Server) lastPlayCopy() (lastPlayInfo, bool) {
	return s.play.snapshot()
}

// isAbsoluteHTTP reports whether loc is a URL the speaker's UPnP player can
// fetch.
func isAbsoluteHTTP(loc string) bool {
	l := strings.ToLower(strings.TrimSpace(loc))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// chunkText splits text into <=limit-byte pieces on word boundaries so each fits
// Google Translate TTS's per-request limit. A single over-long word is hard-cut.
func chunkText(text string, limit int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if len(text) <= limit {
		return []string{text}
	}
	var out []string
	cur := ""
	for _, word := range strings.Fields(text) {
		for len(word) > limit { // pathological single word
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
			out = append(out, word[:limit])
			word = word[limit:]
		}
		switch {
		case cur == "":
			cur = word
		case len(cur)+1+len(word) > limit:
			out = append(out, cur)
			cur = word
		default:
			cur += " " + word
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// guessAudioMime infers a UPnP res mime for a stream URL we are re-pushing, so the
// box accepts the restore metadata.
func guessAudioMime(loc string) string {
	l := strings.ToLower(loc)
	switch {
	case strings.Contains(l, "/spotify/") || strings.Contains(l, ".ogg"):
		return "audio/ogg"
	case strings.Contains(l, ".flac"):
		return "audio/flac"
	case strings.Contains(l, ".wav"):
		return "audio/wav"
	case strings.Contains(l, ".aac"):
		return "audio/aac"
	default:
		return "audio/mpeg"
	}
}

// clampVolume bounds a requested volume to the box's 0..100 range.
func clampVolume(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// boxGet is a small GET helper for the box's read-only :8090 endpoints, for the
// speaker this agent runs ON. Its host comes from the agent's own configuration,
// so there is nothing for a caller to steer.
func boxGet(ctx context.Context, u string, limit int64) ([]byte, error) {
	return boxGetWith(ctx, &http.Client{Timeout: 4 * time.Second}, u, limit)
}

// boxGetPeer is the same read aimed at ANOTHER speaker, whose address arrived
// from outside: a zone member, a group the app formed, anything that reached the
// agent's unauthenticated LAN port. The port and path are fixed, so the worst a
// caller could do is point the speaker at a host of their choosing, and the
// dialer refuses the ones that matter (loopback, link-local, metadata). Private
// LAN addresses stay allowed, because that is where the other speakers live.
//
// Same rule as the artwork proxy earned on 2026-08-04: guard at DIAL time, not
// on the URL string, so a name that resolves inwards is caught too.
func boxGetPeer(ctx context.Context, u string, limit int64) ([]byte, error) {
	return boxGetWith(ctx, netutil.GuardedClient(4*time.Second), u, limit)
}

// peerBoxURL builds the :8090 URL for ANOTHER speaker, joining the host instead
// of interpolating it.
//
// The dial guard alone is not enough here, and that is worth spelling out. It
// asks which ADDRESS is being connected to; it cannot ask whether the address
// was smuggled. A member address of "192.0.2.9:80/removeGroup?x=" concatenated
// into "http://" + host + ":8090/now_playing" parses as host 192.0.2.9:80, path
// /removeGroup, and the guard is perfectly happy: that is a normal LAN address.
// Verified by running it on 2026-09-26. So the host is checked for being a bare
// address at the point where the URL is built, and "" comes back when it is not,
// which every caller turns into a request it cannot make.
func peerBoxURL(host, path string) string {
	if !isLANPeer(host) {
		return ""
	}
	return "http://" + net.JoinHostPort(host, "8090") + path
}

func boxGetWith(ctx context.Context, cl *http.Client, u string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}
