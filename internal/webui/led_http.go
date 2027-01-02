package webui

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/boxcli"
)

const defaultLedIntensityPath = "/mnt/nv/streborn/led-intensity-white"

func (s *Server) ledIntensityPath() string {
	if s.ledPath != "" {
		return s.ledPath
	}
	return defaultLedIntensityPath
}

func (s *Server) ledIntensity() (n int, ok bool) {
	b, err := os.ReadFile(s.ledIntensityPath())
	if err != nil {
		return 100, false
	}
	v, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || v < 0 || v > 100 {
		return 100, false
	}
	return v, true
}

func (s *Server) persistLedIntensity(n int) error {
	if n < 0 {
		n = 0
	}
	if n > 100 {
		n = 100
	}
	return persistFlagFile(s.ledIntensityPath(), strconv.Itoa(n))
}

var tapSend = func(ctx context.Context, host, cmd string) (string, error) {
	return boxcli.Send(ctx, host, cmd)
}

func (s *Server) applyLedIntensity(n int) error {
	host := s.boxHost
	if host == "" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := tapSend(ctx, host, fmt.Sprintf("led intensity %d white", n))
	if err != nil {
		return err
	}
	if strings.Contains(out, "out of range") || strings.Contains(out, "Invalid Command") {
		return fmt.Errorf("tap: %s", strings.TrimSpace(out))
	}
	return nil
}

func (s *Server) keepLedIntensity(ctx context.Context) {
	apply := func() {
		n, ok := s.ledIntensity()
		if !ok {
			return
		}
		if err := s.applyLedIntensity(n); err != nil && s.logger != nil {
			s.logger.Info("led intensity: tap failed", "n", n, "err", err)
		}
	}
	apply()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			apply()
		}
	}
}

func (s *Server) handleBoxLed(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	switch r.Method {
	case http.MethodGet:
		n, stored := s.ledIntensity()
		writeJSON(w, http.StatusOK, map[string]any{
			"supported": true,
			"intensity": n,
			"stored":    stored,
			"channel":   "white",
		})
	case http.MethodPost:
		var body struct {
			Intensity *int `json:"intensity"`
		}
		if !decodeJSONRequest(w, r, 4096, &body) {
			return
		}
		if body.Intensity == nil {
			http.Error(w, "intensity 0-100 required", http.StatusBadRequest)
			return
		}
		n := *body.Intensity
		if n < 0 || n > 100 {
			http.Error(w, "intensity 0-100", http.StatusBadRequest)
			return
		}
		if err := s.persistLedIntensity(n); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := s.applyLedIntensity(n); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "intensity": n, "tap": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "intensity": n})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
