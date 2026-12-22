// firstopen.go: a second try before the speaker is told its station is broken.
//
// The speaker gives a station exactly one chance: a 502 on the first fetch is
// AUDIO_ERROR_BAD_URL, the source drops to INVALID_SOURCE and the key looks
// dead. A reconnect in the middle of a running station was always patient
// (sixty tries), the first fetch never was.
//
// Two field cases of 2026-12-22 show what that costs:
//
//   - A broadcaster's edge servers dropped every listener and then answered
//     503. A press on the key was sent to the edge server remembered from
//     before the drop (pinEdge), got its 503 and failed at once, although the
//     station's own address is what knows which servers are up.
//   - A router answered "no such host" for station hosts it had resolved a
//     moment earlier (#2663), so one bad answer ended the play.
//
// So a first fetch that fails goes back to the station's own address when it
// was sent to a remembered edge, and a failure that may pass is tried again
// for firstOpenFor. A verdict that will not change (403, 404, a blocked
// address) is still reported at once.

package streamproxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/netutil"
)

const (
	// firstOpenFor bounds how long after the fetch arrived a new try may still
	// begin. The desktop app watches a started station for six seconds before
	// it takes it as playing (pollStreamFailure), so the verdict has to be in
	// by then. The speaker itself has been seen waiting nine seconds.
	firstOpenFor = 3500 * time.Millisecond
	// firstOpenPause is the wait before the second try; it doubles after that.
	firstOpenPause = 400 * time.Millisecond
)

// refusal is a first fetch that failed before anything was written to the
// speaker. streamOneDepth fills it instead of answering, so streamOne can
// decide between another try and the error.
type refusal struct {
	err    error
	url    string // the upstream address that failed
	answer string // what the speaker is told if this is final
	// station is set when url was a remembered edge server: the address to
	// resolve the station through again.
	station string
}

// refuse ends a failed attempt. pinnedFor is what dropEdgePinByEdge returned.
func (a *streamAttempt) refuse(err error, answer, pinnedFor string) (done, boseAlive bool, _ error) {
	if a.sendHeaders {
		*a.refused = refusal{err: err, url: a.url, answer: answer, station: pinnedFor}
		return true, false, err
	}
	a.s.recordFailure(a.url, err)
	if pinnedFor != "" && isPermanentUpstream(err) {
		// The verdict is about one edge server (an expired session answers 403
		// or 404), not about the station: the next attempt resolves it again.
		err = errors.New("remembered edge server: " + err.Error())
	}
	return true, true, err
}

// openFirst is streamOne for a speaker that has not been answered yet.
func (s *Server) openFirst(ctx context.Context, w http.ResponseWriter, r *http.Request, url, station string) (bool, error) {
	started := time.Now()
	pause := firstOpenPause
	for try := 1; ; try++ {
		var ref refusal
		alive, err := s.streamOneDepth(ctx, w, r, url, station, true, 0, &ref)
		if ref.err == nil {
			if try > 1 && err == nil {
				s.logger.Info("stream proxy: the station answered after another try", "url", url, "tries", try)
			}
			return alive, err
		}
		if ref.station != "" {
			url = ref.station
			continue
		}
		if !mayPass(ref.err) || time.Since(started)+pause > s.firstOpenFor {
			s.recordFailure(ref.url, ref.err)
			http.Error(w, ref.answer, http.StatusBadGateway)
			return false, ref.err
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return false, ref.err
		}
		pause *= 2
	}
}

// mayPass reports whether a failed fetch is worth another try within seconds.
func mayPass(err error) bool {
	var se *upstreamStatusError
	if errors.As(err, &se) {
		return se.Code >= 500 || se.Code == http.StatusTooManyRequests || se.Code == http.StatusRequestTimeout
	}
	var blocked *netutil.BlockedTargetError
	return !errors.As(err, &blocked)
}

// dialAskingAgain dials addr and, when the name server says it cannot find the
// host, asks it once more for exactly that name.
//
// Routers hand out a search domain, so the first lookup ends on the router's
// "no such host" for "station.example.<search domain>" and hides what it said
// about the station itself. The second one carries a trailing dot, which rules
// the search domain out. It goes to the household's own name server only: a
// public one would bypass an ad-blocker the household runs on purpose and tell
// a third party what is being listened to (decided 2026-12-22, #2663).
func dialAskingAgain(ctx context.Context, network, addr string, dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	conn, err := dial(ctx, network, addr)
	var dnsErr *net.DNSError
	if err == nil || ctx.Err() != nil || !errors.As(err, &dnsErr) || dnsErr.IsTimeout {
		return conn, err
	}
	host, port, serr := net.SplitHostPort(addr)
	if serr != nil || !strings.Contains(host, ".") || strings.HasSuffix(host, ".") {
		return nil, err
	}
	conn, err = dial(ctx, network, net.JoinHostPort(host+".", port))
	if errors.As(err, &dnsErr) {
		dnsErr.Name = host
	}
	return conn, err
}
