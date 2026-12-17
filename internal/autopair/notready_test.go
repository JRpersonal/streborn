package autopair

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

// notReadyInfo is what /info answers while the speaker's Bose software is still
// in its Bootup state (field case #2396, ST10, 12 days without leaving it).
const notReadyInfo = `<?xml version="1.0" encoding="UTF-8" ?><errors deviceID="DEV#00000000"><error value="1037" name="DEVICE_UNABLE_TO_RESPOND_NOT_READY" severity="Unknown">Device not ready</error></errors>`

func TestIsPairedReportsNotReady(t *testing.T) {
	for _, status := range []int{0, http.StatusInternalServerError} {
		box := &fakeBox{infoBody: notReadyInfo, infoStatus: status}
		m := newTestManager(t, box)
		paired, err := m.IsPaired(context.Background())
		if !errors.Is(err, ErrBoxNotReady) || paired {
			t.Fatalf("status %d: IsPaired = %v, %v; want false, ErrBoxNotReady", status, paired, err)
		}
	}
}

// TestNotReadyBoxIsNotPaired: the 1037 envelope carries no margeAccountUUID and
// used to read as "not paired", so STR posted setMargeAccount on every tick and
// rewrote the keys the firmware dropped each time. A not-ready speaker is left
// alone, on the forced start-up cycle too, and paired once it is ready.
func TestNotReadyBoxIsNotPaired(t *testing.T) {
	var logs bytes.Buffer
	box := &fakeBox{infoBody: notReadyInfo, infoStatus: http.StatusInternalServerError}
	m := newTestManager(t, box)
	m.logger = slog.New(slog.NewTextHandler(&logs, nil))

	for i := 0; i < 3; i++ {
		if err := m.ensure(context.Background(), !m.firstAssertDone.Load()); err != nil {
			t.Fatalf("tick %d: a not-ready speaker is no pairing failure, got %v", i, err)
		}
	}
	if got := box.pairPosts.Load(); got != 0 {
		t.Fatalf("a not-ready speaker must not get setMargeAccount, got %d POSTs", got)
	}
	if known, _ := m.pairedState(); known {
		t.Fatalf("a not-ready /info says nothing about the account; the paired state must stay unknown")
	}
	if n := strings.Count(logs.String(), "is not ready"); n != 1 {
		t.Fatalf("the hold must be logged once per episode, got %d lines:\n%s", n, logs.String())
	}

	// The Bose software finished starting: the start-up re-assert is still
	// owed and lands now.
	box.mu.Lock()
	box.infoBody, box.infoStatus = pairedInfo, 0
	box.mu.Unlock()
	if err := m.ensure(context.Background(), !m.firstAssertDone.Load()); err != nil {
		t.Fatalf("ready tick: %v", err)
	}
	if got := box.pairPosts.Load(); got != 1 {
		t.Fatalf("the owed start-up re-assert must land once the speaker is ready, got %d POSTs", got)
	}
	if !strings.Contains(logs.String(), "answers /info normally again") {
		t.Fatalf("the end of the hold must be logged:\n%s", logs.String())
	}
}
