// Stats: the firmware's usage statistics, answered and thrown away.

package marge

import (
	"io"
	"net/http"
	"strings"
	"time"
)

// statsPathPrefix is where BoseApp (StatsDataCaptureTO) posts its usage
// statistics on events.api.bosecm.com: /v1/scmudc/<deviceID>.
const statsPathPrefix = "/v1/scmudc/"

func isStatsPost(r *http.Request) bool {
	return r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, statsPathPrefix)
}

// noteStatsPost counts a statistics post and drops its body. It stays out of
// the request log on purpose: there is one for every key press and station
// change, which pushed everything useful out of the 60-line trail in a bundle
// (field bundle, 52 of 60 lines), and the body says what is played. The
// catchall answers it with its plain 200.
func (s *Server) noteStatsPost(r *http.Request) {
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statsPosts++
	s.lastStatsPost = time.Now()
}

// StatsPosts reports how many statistics posts arrived since the agent
// started, and when the last one did.
func (s *Server) StatsPosts() (count int, last time.Time) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.statsPosts, s.lastStatsPost
}
