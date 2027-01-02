// When somebody last used the speaker, for work that must not get in the way.

package webui

import (
	"net/http"
	"strings"
	"time"
)

// userCommandPaths are the requests an app or the phone page sends because
// somebody wants something from the speaker now: play, skip, volume, source,
// groups. Settings, uploads and everything a page asks by itself are left
// out. A trailing slash covers what lies below.
var userCommandPaths = []string{
	"/api/play", "/api/play/", "/api/pause", "/api/resume", "/api/stop",
	"/api/next", "/api/prev", "/api/seek",
	"/api/queue", "/api/queue/next", "/api/queue/prev", "/api/queue/shuffle",
	"/api/queue/repeat", "/api/queue/mode", "/api/queue/replay-card",
	"/api/spotify/play", "/api/spotify/playmode", "/api/spotify/liked",
	"/api/pandora/play", "/api/deezer/play", "/api/library/play-folder",
	"/api/announce", "/api/groupkeys/run",
	"/api/box/volume", "/api/box/mute", "/api/box/bass", "/api/box/source",
	"/api/box/power", "/api/box/wake", "/api/box/sleep",
	"/api/presets/", "/api/box/save-playing", "/api/box/presets/recall", "/api/box/zone", "/api/box/zone/volume",
	"/api/box/zone/mute", "/api/box/zone/member", "/api/box/zone/permanent",
}

// isUserCommand reports whether r is one of them. A GET only reads. What
// another speaker's agent sends for a group by itself does not count: the
// level it gives a member, and the wake before a join.
func isUserCommand(r *http.Request) bool {
	if r.Header.Get(stationVolumePeerHeader) != "" || wakeJoinFollows(r.URL.Query()) {
		return false
	}
	if r.Method != http.MethodPost && r.Method != http.MethodPut && r.Method != http.MethodDelete {
		return false
	}
	for _, p := range userCommandPaths {
		if r.URL.Path == p || (strings.HasSuffix(p, "/") && strings.HasPrefix(r.URL.Path, p)) {
			return true
		}
	}
	return false
}

// noteUserCommands stamps every user command on its way to next.
func (s *Server) noteUserCommands(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isUserCommand(r) {
			now := time.Now()
			s.lastUserCommand.Store(&now)
		}
		next.ServeHTTP(w, r)
	})
}

// LastUserAction is when somebody last pressed a key on the speaker or its
// remote, or sent a command from an app or the phone page; zero when never
// since the agent started.
func (s *Server) LastUserAction() time.Time {
	var last time.Time
	if s.userActivityFn != nil {
		last = s.userActivityFn()
	}
	if c := s.lastUserCommand.Load(); c != nil && c.After(last) {
		last = *c
	}
	return last
}
