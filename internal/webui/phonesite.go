package webui

import (
	"net/http"
	"strings"
)

// PhoneSite serves the phone remote's files for one speaker: the page itself
// at "/", the PWA manifest, the two icons and the share registry. The stick
// agent serves the same files from its :8888 server; the Raspberry Pi speaker
// (internal/pispeaker) uses PhoneSite so a Pi shows the ordinary ST Reborn
// phone page, with the page's own Pi handling (piSpeaker on
// /api/agent/version) hiding what it has no hardware for.
type PhoneSite struct {
	name  func() string
	pages indexPageCache
}

// NewPhoneSite returns a PhoneSite for the speaker named by nameFn.
func NewPhoneSite(nameFn func() string) *PhoneSite {
	return &PhoneSite{name: nameFn}
}

func (p *PhoneSite) displayName() string {
	return strings.TrimSpace(p.name())
}

// Register adds the phone remote's routes to mux.
func (p *PhoneSite) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", p.handleIndex)
	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, _ *http.Request) {
		serveManifest(w, p.displayName())
	})
	mux.HandleFunc("GET /icon.png", func(w http.ResponseWriter, _ *http.Request) {
		serveIcon(w, iconPNG)
	})
	mux.HandleFunc("GET /icon-large.png", func(w http.ResponseWriter, _ *http.Request) {
		serveIcon(w, iconLargePNG)
	})
	mux.HandleFunc("GET /share.json", serveShare)
}

func (p *PhoneSite) handleIndex(w http.ResponseWriter, r *http.Request) {
	pg, err := p.pages.get(p.displayName())
	if err != nil {
		http.Error(w, "phone remote unavailable", http.StatusInternalServerError)
		return
	}
	serveIndexPage(w, r, pg)
}
