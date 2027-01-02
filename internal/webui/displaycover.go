package webui

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/oled"
)

var coverHTTP = http.Client{Timeout: 4 * time.Second}

func localArtURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	host, _, err := net.SplitHostPort(u.Host)
	if err != nil {
		host = u.Host
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return ""
	}
	if ip.IsLoopback() || ip.IsUnspecified() {
		return raw
	}
	if ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		u.Host = "127.0.0.1"
		if p := u.Port(); p != "" && p != "80" {
			u.Host = net.JoinHostPort("127.0.0.1", p)
		}
		return u.String()
	}
	return ""
}

func (s *Server) wantCover(artURL string) {
	s.panelMu.Lock()
	s.inputArtURL = artURL
	s.artGen++
	gen := s.artGen
	s.coverErr = ""
	s.panelMu.Unlock()
	if artURL == "" {
		s.panelMu.Lock()
		s.inputCover = nil
		s.panelMu.Unlock()
		return
	}
	go s.fetchCover(artURL, gen)
}

func (s *Server) fetchCover(artURL string, gen uint64) {
	try := []string{artURL}
	if loc := localArtURL(artURL); loc != "" && loc != artURL {
		try = append(try, loc)
	}
	var last error
	for _, u := range try {
		if u == "" {
			continue
		}
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			last = err
			continue
		}
		resp, err := coverHTTP.Do(req)
		if err != nil {
			last = err
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
		resp.Body.Close()
		if err != nil {
			last = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			last = fmt.Errorf("art %s: %d", u, resp.StatusCode)
			continue
		}
		pix, err := oled.DitherCover(body)
		if err != nil {
			last = err
			continue
		}
		s.panelMu.Lock()
		if s.artGen != gen {
			s.panelMu.Unlock()
			return
		}
		s.inputCover = pix
		s.coverErr = ""
		s.panelMu.Unlock()
		if s.trackOnPanel() {
			go s.refreshTrackPanel()
		}
		return
	}
	s.panelMu.Lock()
	if s.artGen == gen && last != nil {
		s.coverErr = last.Error()
	}
	s.panelMu.Unlock()
}

func (s *Server) pullAirPlayArt() {
	s.panelMu.Lock()
	src := s.boxSource
	have := len(s.inputCover) == oled.CoverSize*oled.CoverSize
	s.panelMu.Unlock()
	if src != airplaySource || have || s.displayCoverLayout() != "art" {
		return
	}
	host := s.boxHost
	if host == "" {
		host = "127.0.0.1"
	}
	resp, err := coverHTTP.Get("http://" + host + ":8090/now_playing")
	if err != nil {
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	resp.Body.Close()
	np := boxapi.ParseNowPlaying(raw)
	if np == nil || !inputReportsSong(np.Source) {
		return
	}
	art := strings.TrimSpace(np.Art)
	if np.ArtStatus != "" && np.ArtStatus != "IMAGE_PRESENT" {
		return
	}
	if art != "" {
		s.wantCover(art)
	}
}

func (s *Server) handleDisplayCover(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.panelMu.Lock()
		cover := s.inputCover
		artURL := s.inputArtURL
		errStr := s.coverErr
		s.panelMu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"have":   len(cover) == oled.CoverSize*oled.CoverSize,
			"n":      len(cover),
			"url":    artURL,
			"layout": s.displayCoverLayout(),
			"err":    errStr,
		})
	case http.MethodPost:
		if ct := r.Header.Get("Content-Type"); strings.Contains(ct, "json") {
			var body struct {
				Layout string `json:"layout"`
			}
			if !decodeJSONRequest(w, r, 4096, &body) {
				return
			}
			mode := strings.ToLower(strings.TrimSpace(body.Layout))
			if mode != "art" && mode != "text" {
				http.Error(w, "layout art|text", http.StatusBadRequest)
				return
			}
			if err := s.persistCoverLayout(mode); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			s.applyPanelSetting()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "layout": mode})
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 512*1024))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		pix, err := oled.DitherCover(body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.panelMu.Lock()
		s.inputCover = pix
		s.coverErr = ""
		s.panelMu.Unlock()
		if s.trackOnPanel() {
			s.applyPanelSetting()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "have": true, "n": len(pix)})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
