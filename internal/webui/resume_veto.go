package webui

// What a resume repair may put back (#2253).
//
// watchResume repairs a speaker that did not hold a resume by replaying the
// play on record (s.play). That record is only what STR itself last pushed. A
// Spotify session started from the Spotify app never becomes the record: the
// app switch points the speaker at the Spotify stream directly. So the record
// can be a radio station from days ago, restored from NAND at start-up.
//
// Reported on a SoundTouch 30: Spotify from the app, paused from an STR remote,
// resumed in STR, and the Spotify app resumed at the same moment. The settle
// check's last read caught the speaker mid-handover (source UPNP, no play
// state, item "Spotify"), took that for a failed resume and pushed the station
// on record over Spotify, seeking it to the paused song's position.
//
// So a repair is refused when the speaker is busy with Spotify, and when the
// record is not what was paused. The comparison is by kind (Spotify or not),
// not by URL: the speaker reports the URL it was given, but a library queue
// moves the record on every track and a station can come back under another
// proxy form, and a refused repair costs a silent speaker where a wrong one
// costs the listener's music.
//
// Recording an app-started Spotify session as the last play was considered and
// left out: the record also drives the power-on resume, the stream-drop
// re-push, the hold-to-save, the per-station volume and the NAND copy, and a
// bare Spotify stream with no playlist behind it is the wrong thing for each
// of them to replay or store.

import "time"

// pausedNoteMaxAge bounds how old the app's own pause note may be and still
// stand for "what was paused" when the speaker names nothing itself.
const pausedNoteMaxAge = 12 * time.Hour

// pausedItem is what a resume is for. known is false when nothing could tell.
type pausedItem struct {
	known    bool
	spotify  bool
	location string
	itemName string
	at       time.Time
}

// snapshotIsSpotify reports a now_playing read that shows STR's Spotify
// stream: by its address, or by the name the Spotify-app switch gives it when
// the read carries no address.
func snapshotIsSpotify(np nowPlayingSnapshot) bool {
	if isSpotifyBoxURL(np.Location) {
		return true
	}
	return np.Location == "" && np.Source == "UPNP" && np.ItemName == spotifyPanelName
}

// isHandoverRead reports a read taken while the speaker switches items: it
// names a real source but no play state yet. Measured in #2253 as source UPNP
// with an empty playStatus while the Spotify app took the speaker over.
func isHandoverRead(np nowPlayingSnapshot) bool {
	switch np.Source {
	case "", "INVALID_SOURCE", "STANDBY":
		return false
	}
	return np.PlayStatus == ""
}

// notePausedItem remembers what the app paused. spotifyOn is whether the
// Spotify engine was streaming to the speaker right before the pause.
func (s *Server) notePausedItem(np nowPlayingSnapshot, spotifyOn bool) {
	it := pausedItem{
		known:    np.Source != "" || spotifyOn,
		spotify:  spotifyOn || snapshotIsSpotify(np),
		location: np.Location,
		itemName: np.ItemName,
		at:       time.Now(),
	}
	s.pausePosMu.Lock()
	s.pausedNote = it
	s.pausePosMu.Unlock()
}

// pausedItemFor is the item a resume is for. The speaker's own read right
// before the Play wins when it names an item, because the pause may not have
// come from STR at all (the remote, the Spotify app). Without one, the app's
// own pause note stands in while it is recent and nothing was played after it.
func (s *Server) pausedItemFor(before nowPlayingSnapshot) pausedItem {
	if before.Location != "" || (before.Source == "UPNP" && before.ItemName != "") {
		return pausedItem{
			known:    true,
			spotify:  snapshotIsSpotify(before),
			location: before.Location,
			itemName: before.ItemName,
			at:       time.Now(),
		}
	}
	s.pausePosMu.Lock()
	note := s.pausedNote
	s.pausePosMu.Unlock()
	if !note.known || time.Since(note.at) >= pausedNoteMaxAge {
		return pausedItem{}
	}
	// A play recorded after that pause (a station started from the app, a
	// native preset, a power-on resume) is what the speaker moved on to, so the
	// note no longer says what this resume is for. Kept, it would refuse to put
	// back the station the listener played last because of a Spotify pause
	// hours before it, wherever a Stop or a pause from the remote left no note.
	if lp, ok := s.play.snapshot(); ok && lp.ts.After(note.at) {
		return pausedItem{}
	}
	return note
}

// resumeRepairVeto says why a resume repair must not replay lp, "" when it
// may. now is the speaker's latest read (zero when there is none).
func (s *Server) resumeRepairVeto(paused pausedItem, now nowPlayingSnapshot, lp *lastPlayInfo) string {
	// The engine is feeding the speaker: Spotify is playing or being attached,
	// whoever started it. Anything pushed now would replace it.
	if s.spotifyIsStreaming() {
		return "Spotify is streaming to the speaker"
	}
	recordSpotify := lp != nil && isSpotifyBoxURL(lp.boxURL)
	if snapshotIsSpotify(now) && !recordSpotify {
		return "the speaker is on Spotify and the last play on record is not"
	}
	if lp == nil || !paused.known {
		return ""
	}
	switch {
	case paused.spotify && !recordSpotify:
		return "Spotify was paused and the last play on record is not Spotify"
	case !paused.spotify && recordSpotify:
		return "the last play on record is Spotify and Spotify was not what was paused"
	}
	return ""
}
