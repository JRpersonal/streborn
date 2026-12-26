package webui

import (
	"net/http"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/oled"
	"github.com/JRpersonal/streborn/internal/presets"
)

// swapKindApp marks a swap the app or the phone page asked for, in the log.
const swapKindApp = "app"

// handlePresetSwap lets two keys that both hold something trade places:
// POST /api/box/preset-swap with {"from":N,"to":M}. An endpoint of its own, not
// a flag on preset-move: an agent that does not know the flag would replace
// what the target key holds. An empty target answers 409; preset-move is for it.
func (s *Server) handlePresetSwap(w http.ResponseWriter, r *http.Request) {
	if s.presets == nil {
		http.Error(w, "presets store not initialized", http.StatusServiceUnavailable)
		return
	}
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		From int `json:"from"`
		To   int `json:"to"`
	}
	if !decodeJSONRequest(w, r, 1024, &req) {
		return
	}
	if !presets.ValidSlot(req.From) || !presets.ValidSlot(req.To) || req.From == req.To {
		http.Error(w, invalidSlotMsg, http.StatusBadRequest)
		return
	}
	for _, slot := range []int{req.From, req.To} {
		if _, ok := s.presets.Get(slot); !ok {
			http.Error(w, "preset not set", http.StatusConflict)
			return
		}
	}
	if _, err := s.holdSwapKeys(r.Context(), req.To, req.From, swapKindApp); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	oled.Show(oled.SavedFromApp(req.To))
	s.clearHeldRefusal(req.From)
	s.clearHeldRefusal(req.To)
	writeJSON(w, http.StatusOK, map[string]int{"from": req.From, "to": req.To})
}

// keySwap remembers the last swap for the playing mark: what plays keeps naming
// the key it was started from, which now holds the other preset. It counts
// until the next play the user asks for, which names its key truly again.
type keySwap struct {
	mu   sync.Mutex
	a, b int
	at   time.Time
}

func (s *Server) noteKeysSwapped(a, b int) {
	s.lastSwap.mu.Lock()
	s.lastSwap.a, s.lastSwap.b, s.lastSwap.at = a, b, time.Now()
	s.lastSwap.mu.Unlock()
}

// swappedPlayingKey names the key that holds what plays after a swap, or 0 when
// no swap concerns it.
func (s *Server) swappedPlayingKey(loc string) int {
	s.lastSwap.mu.Lock()
	a, b, at := s.lastSwap.a, s.lastSwap.b, s.lastSwap.at
	s.lastSwap.mu.Unlock()
	if at.IsZero() || !s.LastUserPlayStart().Before(at) {
		return 0
	}
	switch playingLocationSlot(loc) {
	case a:
		return b
	case b:
		return a
	}
	return 0
}
