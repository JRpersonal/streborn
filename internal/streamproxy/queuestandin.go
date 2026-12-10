package streamproxy

import (
	"context"
	"net/http"
	"time"
)

// The stand-in silence of a folder key.
//
// A folder (queue) preset is registered on the speaker as a native station
// whose audio is /stream/<slot>. A press of the key, on the speaker or through
// its own key API, makes the FIRMWARE select that station before STR does
// anything: a speaker in standby switches itself on at its own level and
// fetches the station at once. STR's folder start then stops that station and
// hands the folder's first song over through UPnP. Until that moment the
// station is only a stand-in, but it used to be served the folder's first
// song for real: a Portable woken at its own level 30 played about a second
// of the song at 30 before the start (with its start volume of 5) took over
// (live, 2026-12-10, "stream proxy conn summary" with 169 kB of the folder's
// first file, then "bose disconnected" when STR stopped the station).
//
// So while a folder start for the slot is in flight, the stand-in gets the
// same silent MP3 frames the new-play gate serves (newplaygate.go): the
// firmware takes them as a quiet station, raises no error, and STR's STOP and
// UPnP push replace it as before. The silence ends when the start hands the
// first song over, gives up, or puts the speaker's own station back (a
// speaker that refuses the push plays the folder natively, as it always did).
// Outside a folder start the station serves the folder's current song as
// before.

// serveQueueStandIn serves silence for a folder key's stand-in station while
// a folder start for slot is in flight, and reports whether it did.
func (s *Server) serveQueueStandIn(ctx context.Context, w http.ResponseWriter, slot int) bool {
	if s.queueStandInFn == nil {
		return false
	}
	done := s.queueStandInFn(slot)
	if done == nil {
		return false
	}
	start := time.Now()
	s.logger.Info("stream proxy: the folder key's own station is a stand-in while the folder starts, serving silence until its first song takes over",
		"slot", slot)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-done:
			cancel()
		case <-ctx.Done():
		}
	}()
	serveSilence(ctx, w)
	s.logger.Info("stream proxy: stand-in silence of the folder key ended", "slot", slot,
		"elapsedMs", time.Since(start).Milliseconds())
	return true
}
