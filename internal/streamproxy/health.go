package streamproxy

import "time"

// noteReconnect records one upstream disconnect that forces a reconnect, for the
// radio_stream_health debug section and a single consolidated WARN. reason is a
// coarse tag (eof|read-fail); connBytes/connDur describe the connection that
// just ended; gap is how long the box has gone without audio. A station switch
// (different upstream URL) restarts the tally so the numbers describe the
// station currently playing, not a lifetime total.
//
// This is instrumentation only: it changes no playback behavior. It exists so a
// reporter's next diagnostic bundle answers "how often, and why" for an
// intermittent dropout without hand-counting log lines (Erich, ORF Vorarlberg,
// 2026-08-28): reason=eof at a steady cadence points at CDN token expiry;
// reason=read-fail with erratic timing points at the box's own uplink.
// noteHealthStart records the station a proxied stream is serving, the moment
// it starts rather than the first time it drops. Called from noteStreamStart,
// which already runs at every proxy handler start, so every path is covered.
//
// Until this existed, every field of radio_stream_health was written only by
// noteReconnect, so a station that had been playing happily for hours reported
// an empty upstreamURL and zeroes across the board. In a diagnostic bundle that
// reads as "no radio is playing", which is the opposite of the truth and is
// exactly the wrong way round for a dropout report: the healthy stretch is
// invisible and only the trouble is recorded.
//
// It cost a live misreading on 2026-09-24, where the empty section was taken as
// proof that a test stream was not running through the proxy at all while the
// log showed it plainly.
//
// A station switch restarts the tally here too, by the same rule noteReconnect
// uses, so the numbers always describe the station currently playing.
func (s *Server) noteHealthStart(url string) {
	if url == "" {
		return
	}
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	if s.relaying == nil {
		s.relaying = make(map[string]int)
	}
	s.relaying[url]++
	newPlay := !s.stoppedAt.IsZero() && time.Since(s.stoppedAt) > healthRefetchGrace
	s.stoppedAt = time.Time{}
	if url != s.healthURL || newPlay {
		s.healthURL = url
		s.forwardedBytes = 0
		s.reconnectCount = 0
		s.lastDisconnectReason = ""
		s.lastGapMs = 0
		s.playingSince = time.Now()
		s.deliveredAny = false
		noteDeliveryStart(url)
		return
	}
	// The SAME station starting again is a re-fetch, not a new stream: the box
	// re-issues the URI after an on-display track push, and it drops and
	// re-fetches on a brief flap. Restarting the clock there would report a
	// station that has played for hours as having started seconds ago, which is
	// the reading this field exists to make possible.
	if s.playingSince.IsZero() {
		s.playingSince = time.Now()
	}
	noteDeliveryStart(url)
}

// healthRefetchGrace is how long the speaker may stay away from the current
// station before its next fetch counts as a new play. A re-fetch after a display
// push or a brief flap comes back within seconds.
const healthRefetchGrace = time.Minute

// noteHealthEnd is the other half of noteHealthStart: one speaker connection of
// url closed. When it was the last one of the current station, the time played
// stops there. It used to run on, so a speaker in standby reported a station
// playing for hours.
func (s *Server) noteHealthEnd(url string) {
	if url == "" {
		return
	}
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	if s.relaying[url] > 1 {
		s.relaying[url]--
		return
	}
	delete(s.relaying, url)
	if url == s.healthURL {
		s.stoppedAt = time.Now()
	}
}

// The url here is the STATION, the same identity noteHealthStart records. It
// used to be the resolved edge host, because that is what the copy loop has in
// hand, and the two halves then disagreed about what "the current stream" meant:
// the first drop of a redirecting station looked like a station switch and threw
// away the healthy stretch, the bundle reported a CDN address instead of the
// station the user chose, and every re-fetch of that station wiped the tally
// again.
func (s *Server) noteReconnect(url, reason string, connBytes int64, connDur, gap time.Duration) {
	s.healthMu.Lock()
	if url != s.healthURL { // a station switch restarts the tally
		s.healthURL = url
		s.forwardedBytes = 0
		s.reconnectCount = 0
		s.deliveredAny = false
	}
	s.reconnectCount++
	s.lastDisconnectReason = reason
	s.lastGapMs = gap.Milliseconds()
	s.forwardedBytes += connBytes
	if connBytes > 0 {
		s.deliveredAny = true
		noteDelivered(url)
	}
	count, total := s.reconnectCount, s.forwardedBytes
	delivered := s.deliveredAny
	s.healthMu.Unlock()

	s.logger.Warn("radio upstream disconnect",
		"url", url, "reason", reason,
		"connBytes", connBytes, "connectedSec", int(connDur.Seconds()),
		"gapMs", gap.Milliseconds(), "reconnectCount", count, "forwardedBytesTotal", total)

	// A station that was playing and broke off mid-stream is a dropout the
	// owner hears. Hand it on so the agent can look at the Wi-Fi signal at
	// that moment (webui weakwifidropout.go). A clean EOF is left out: at a
	// steady cadence it is a CDN token running out, not the speaker's link.
	if reason == "read-fail" && delivered && s.onUpstreamDrop != nil {
		s.onUpstreamDrop()
	}
}

// noteFirstDelivery records that a connection for station has just forwarded
// its first byte to the box. Called once per upstream connection from the copy
// loop, so it costs one lock per connection, not per read.
//
// Before this existed, deliveredAny and the package delivery record were set
// only by noteReconnect, that is, only when a connection ENDED on an upstream
// drop. A stream that played without a single drop therefore reported
// everDelivered=false and "nothing has arrived from the station yet" for its
// whole life. A Wave bundle on 2026-10-05 showed exactly that for a station the
// proxy had fed 12.9 MB at 194 kbps, and the section was briefly read as "the
// station sends nothing" when the real cause was a station broadcasting
// silence.
func (s *Server) noteFirstDelivery(station string) {
	s.healthMu.Lock()
	if station == s.healthURL {
		s.deliveredAny = true
	}
	s.healthMu.Unlock()
	noteDelivered(station)
}

// HealthSnapshot backs the radio_stream_health debug section registered in
// cmd/agent. Read lazily at /api/debug/state fetch time, like the other
// RegisterDebugSection providers.
func (s *Server) HealthSnapshot() any {
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	out := map[string]any{
		"reconnectCount":       s.reconnectCount,
		"lastDisconnectReason": s.lastDisconnectReason,
		"lastGapMs":            s.lastGapMs,
		"upstreamURL":          s.healthURL,
		// forwardedBytes only tallies CONNECTIONS THAT HAVE ENDED, because it is
		// summed when one closes. A stream still running contributes nothing to
		// it yet, so 0 next to a live upstreamURL means "no drop so far", not
		// "no audio".
		"forwardedBytes": s.forwardedBytes,
	}
	// "Playing" only when something actually arrived. playingSince is set when
	// the box is TOLD to start, so on a speaker whose upstream never answers it
	// measures how long the failure has been going on. Reported under that name
	// it read as healthy playback on a speaker that had not decoded a single
	// frame in five minutes, and that is the number a triager reaches for first.
	out["everDelivered"] = s.deliveredAny
	if !s.playingSince.IsZero() {
		out["startedAt"] = s.playingSince.UTC().Format(time.RFC3339)
		until := time.Now()
		if !s.stoppedAt.IsZero() {
			until = s.stoppedAt
			out["stoppedAt"] = until.UTC().Format(time.RFC3339)
		}
		secs := int(until.Sub(s.playingSince).Seconds())
		if s.deliveredAny {
			out["playingSince"] = s.playingSince.UTC().Format(time.RFC3339)
			out["playingForSec"] = secs
		} else {
			out["askedToPlayForSec"] = secs
			out["note"] = "the box was told to play this and nothing has arrived from the station yet"
		}
	}
	return out
}
