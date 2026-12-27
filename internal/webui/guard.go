package webui

import (
	"log/slog"
	"net/http"
)

// GuardHandler wraps a standalone HTTP surface (the Raspberry Pi speaker's
// agent API and emulated Bose API) with the same protections the stick agent
// applies: the cross-origin and CORS rules (corsMiddleware around
// newCrossOriginGuard), and a LAN-only gate that also refuses requests that
// arrived through a proxy header. Both Pi listeners are meant for the home
// network only, so every method is gated, not only the state-changing ones.
func GuardHandler(logger *slog.Logger, next http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	guarded := corsMiddleware(newCrossOriginGuard(logger).handler(next))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocalRequest(r) {
			refuseLANOnly(w, r, "this speaker accepts requests only from the local network")
			return
		}
		guarded.ServeHTTP(w, r)
	})
}
