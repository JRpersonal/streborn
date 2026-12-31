package main

import "sync"

// keyRecallState is the Spotify recall a preset key press started and that is
// still loading: from the press until the engine has loaded the playlist or
// given up. That takes a second on
// a warm engine and was 10 to 22 s on an ST10 that had to try another account
// (field log, 2026-12-30). A hold of the key in that time is judged on it
// (tapholdsave.go). Zero value ready.
type keyRecallState struct {
	mu   sync.Mutex
	slot int
	seq  uint64
	gen  uint64
}

// begin records the recall of slot for press seq, unless a newer press's recall
// is already there: the recalls run in goroutines of their own and can start out
// of order. The returned func ends it, unless a newer one has taken its place.
func (k *keyRecallState) begin(slot int, seq uint64) (end func()) {
	k.mu.Lock()
	if seq >= k.seq {
		k.slot, k.seq, k.gen = slot, seq, 0
	}
	k.mu.Unlock()
	return func() {
		k.mu.Lock()
		if k.seq == seq {
			k.slot = 0
		}
		k.mu.Unlock()
	}
}

// setGen adds the play generation of press seq's recall, so that a play from
// the app ends "loading" too.
func (k *keyRecallState) setGen(seq, gen uint64) {
	k.mu.Lock()
	if k.seq == seq {
		k.gen = gen
	}
	k.mu.Unlock()
}

// keyRecallLoading reports whether the newest press's recall of key is still
// loading and no newer press or play has taken its place.
func (h *presetWsHandler) keyRecallLoading(key int) bool {
	h.keyRecall.mu.Lock()
	slot, seq, gen := h.keyRecall.slot, h.keyRecall.seq, h.keyRecall.gen
	h.keyRecall.mu.Unlock()
	return slot != 0 && slot == key && !h.superseded(seq, gen)
}
