// Refusing state-changing browser requests that another website sends.

package webui

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// crossOriginGuard refuses a state-changing request (anything but GET, HEAD
// and OPTIONS) that a browser sends on behalf of a page from another origin.
//
// CORS alone does not do that: without a permission header the browser only
// keeps the ANSWER from the page, while a simple POST still reaches the
// handler and acts. The guard is Go's http.CrossOriginProtection, which
// decides from the headers every current browser adds (Sec-Fetch-Site, or
// Origin compared with Host). What passes:
//
//   - safe methods (GET, HEAD, OPTIONS), whatever their origin;
//   - a request without Sec-Fetch-Site and without Origin: a native client
//     (the desktop app's Go code, curl, Home Assistant, the mobile apps);
//   - the speaker's own page, which is same-origin on :8888, on :17008 and
//     under its .local name alike;
//   - the desktop app's webview origins (allowedCORSOrigins);
//   - /api/agent/self-update and /api/box/stereo, which answer the other
//     speakers' pages and have their own origin check
//     (selfUpdateForeignOrigin);
//   - a request a reverse proxy forwarded for the page it serves, where the
//     page's origin is the host the proxy names in X-Forwarded-Host. A page
//     cannot add that header to a cross-origin request without a preflight,
//     which corsMiddleware refuses for an origin it does not know.
//
// Everything else answers 403 before any handler runs.
type crossOriginGuard struct {
	cop    *http.CrossOriginProtection
	logger *slog.Logger

	mu     sync.Mutex
	logged map[string]time.Time
}

// crossOriginLogEvery bounds the refusal log to one line per origin per
// interval, so a page that keeps retrying cannot fill the speaker's log.
const crossOriginLogEvery = time.Minute

func newCrossOriginGuard(logger *slog.Logger) *crossOriginGuard {
	if logger == nil {
		logger = slog.Default()
	}
	cop := http.NewCrossOriginProtection()
	for origin := range allowedCORSOrigins {
		if err := cop.AddTrustedOrigin(origin); err != nil {
			logger.Warn("cross-origin guard: could not trust origin", "origin", origin, "err", err)
		}
	}
	cop.AddInsecureBypassPattern(selfUpdateAPIPath)
	cop.AddInsecureBypassPattern(phoneStereoPath)
	return &crossOriginGuard{cop: cop, logger: logger, logged: map[string]time.Time{}}
}

// handler wraps next with the guard.
func (g *crossOriginGuard) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := g.cop.Check(r); err != nil && !forwardedSameOrigin(r) {
			g.logRefusal(r)
			http.Error(w, "cross-origin request refused: this speaker accepts changes only from its own page, the ST Reborn app, or a client that is not a web page", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// forwardedSameOrigin reports a request whose Origin is the host a reverse
// proxy says it was asked for. That is the proxy's own page talking to the
// speaker behind it: same-origin as the browser sees it.
func forwardedSameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	fwd := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0])
	if origin == "" || fwd == "" {
		return false
	}
	// A browser that sent Sec-Fetch-Site and called it cross-site has already
	// said the page is foreign; the proxy header does not overrule it.
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "same-site":
	default:
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, fwd)
}

func (g *crossOriginGuard) logRefusal(r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin == "" {
		origin = "sec-fetch-site:" + r.Header.Get("Sec-Fetch-Site")
	}
	now := time.Now()
	g.mu.Lock()
	last, seen := g.logged[origin]
	if seen && now.Sub(last) < crossOriginLogEvery {
		g.mu.Unlock()
		return
	}
	if len(g.logged) >= 256 {
		for k, t := range g.logged {
			if now.Sub(t) >= crossOriginLogEvery {
				delete(g.logged, k)
			}
		}
		if len(g.logged) >= 256 {
			g.mu.Unlock()
			return
		}
	}
	g.logged[origin] = now
	g.mu.Unlock()
	g.logger.Warn("refused a state-changing request from another website",
		"method", r.Method, "path", r.URL.Path, "origin", r.Header.Get("Origin"),
		"secFetchSite", r.Header.Get("Sec-Fetch-Site"), "host", r.Host, "from", r.RemoteAddr)
}
