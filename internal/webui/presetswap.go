package webui

import (
	"net/http"
	"slices"
	"strings"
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
	writeJSON(w, http.StatusOK, map[string]int{"from": req.From, "to": req.To})
}

// keyMoves remembers which keys moved or traded places, for the playing mark:
// what plays keeps naming the key it was started from. They count until the
// next play the user asks for, which names its key truly again.
type keyMoves struct {
	mu   sync.Mutex
	list []keyMove
	// all is list without the forgetting, for a station the speaker asks for
	// again (stationKeyAfterMoves): resuming it from the app is a play too.
	all []keyMove
}

// keyMove is one change: from went to to, and with swap to went to from.
type keyMove struct {
	from, to int
	swap     bool
	at       time.Time
}

// maxKeyMoves bounds the list when nobody plays anything between moves.
const maxKeyMoves = 64

func (s *Server) noteKeyMoved(from, to int, swap bool) {
	s.keyMoves.mu.Lock()
	defer s.keyMoves.mu.Unlock()
	played := s.LastUserPlayStart()
	kept := s.keyMoves.list[:0]
	for _, m := range s.keyMoves.list {
		if m.at.After(played) {
			kept = append(kept, m)
		}
	}
	if len(kept) >= maxKeyMoves {
		kept = kept[1:]
	}
	m := keyMove{from: from, to: to, swap: swap, at: time.Now()}
	s.keyMoves.list = append(kept, m)
	if len(s.keyMoves.all) >= maxKeyMoves {
		s.keyMoves.all = s.keyMoves.all[1:]
	}
	s.keyMoves.all = append(s.keyMoves.all, m)
}

// stationKeyAfterMoves names the key that the station called name went to after
// it was started from key slot, 0 when no move says so. When it was started is
// not known, so the moves are followed from each of them on, newest first.
func (s *Server) stationKeyAfterMoves(slot int, name string) int {
	s.keyMoves.mu.Lock()
	moves := slices.Clone(s.keyMoves.all)
	s.keyMoves.mu.Unlock()
	for i := len(moves) - 1; i >= 0; i-- {
		n := slot
		for _, m := range moves[i:] {
			switch {
			case n == m.from:
				n = m.to
			case n == m.to && m.swap:
				n = m.from
			case n == m.to:
				n = 0
			}
		}
		if p, ok := s.presets.Get(n); ok && n != slot && strings.TrimSpace(p.Name) == name &&
			!p.IsNative() && p.Type != "spotify" {
			return n
		}
	}
	return 0
}

// swappedPlayingKey follows what plays through the moves since it was started
// and names the key it is on now, or 0 when no move concerns it.
func (s *Server) swappedPlayingKey(loc string) int {
	s.keyMoves.mu.Lock()
	defer s.keyMoves.mu.Unlock()
	if len(s.keyMoves.list) == 0 {
		return 0
	}
	n := playingLocationSlot(loc)
	if n == 0 {
		return 0
	}
	played, moved := s.LastUserPlayStart(), false
	for _, m := range s.keyMoves.list {
		switch {
		case !m.at.After(played):
		case n == m.from:
			n, moved = m.to, true
		case n == m.to && m.swap:
			n, moved = m.from, true
		case n == m.to:
			// Another preset was moved onto its key: it is on none any more.
			return 0
		}
	}
	if !moved {
		return 0
	}
	if _, ok := s.presets.Get(n); !ok {
		return 0
	}
	return n
}
