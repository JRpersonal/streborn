package streamproxy

import (
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// A preset key whose per-key webhook runs in replace mode promises "webhook
// only, the saved station is not played". STR keeps that promise for its own
// recall (cmd/agent ordinaryPress returns before it), but a key that still
// holds a station has that station stored on the speaker too, and the speaker
// starts a stored key by itself: it fetches /stream/<slot> from this proxy
// about a second after the press, without asking STR. On a Portable on
// 2026-12-14 the station played every time, the webhook fired beside it, and a
// Music Assistant playlist started from that press (#2523) would have had to
// fight the radio for the speaker.
//
// So the withheld press marks its slot here, and for withholdWindow the proxy
// refuses the speaker's fetch of that slot with the same 404 an empty
// replace-mode key's placeholder gets. The window only has to cover the
// speaker's own start of the key: an app recall of the slot after it plays as
// usual, and a double press plays the key's second-row slot, which is never
// withheld.
const withholdWindow = 8 * time.Second

type withheldSlots struct {
	mu    sync.Mutex
	until map[int]time.Time
}

// WithholdSlot makes the proxy refuse the speaker's fetch of slot for the next
// withholdWindow. Called for a preset key press that a replace-mode webhook
// took over. Slots outside 1..12 are ignored.
func (s *Server) WithholdSlot(slot int) {
	if !presets.ValidSlot(slot) {
		return
	}
	s.withheld.mu.Lock()
	defer s.withheld.mu.Unlock()
	if s.withheld.until == nil {
		s.withheld.until = make(map[int]time.Time)
	}
	s.withheld.until[slot] = time.Now().Add(withholdWindow)
}

// slotWithheld reports whether a fetch of slot at now falls inside a window
// WithholdSlot opened, and drops windows that have run out.
func (s *Server) slotWithheld(slot int, now time.Time) bool {
	s.withheld.mu.Lock()
	defer s.withheld.mu.Unlock()
	until, ok := s.withheld.until[slot]
	if !ok {
		return false
	}
	if now.After(until) {
		delete(s.withheld.until, slot)
		return false
	}
	return true
}
