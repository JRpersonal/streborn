package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// busySpeaker is an agent that refuses uploads with the busy answer while busy
// reports true, and takes them otherwise.
func busySpeaker(t *testing.T, showsFlag bool, busy func(upload int32) bool, status int) (*App, string, int, *atomic.Int32) {
	t.Helper()
	oldWait, oldEvery := speakerBusyWait, speakerBusyEvery
	speakerBusyWait, speakerBusyEvery = 300*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { speakerBusyWait, speakerBusyEvery = oldWait, oldEvery })
	var uploads, asks atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			n := asks.Add(1)
			if showsFlag && busy(n) {
				_, _ = io.WriteString(w, `{"version":"v1.0.1","agentWriteBusy":"true"}`)
				return
			}
			_, _ = io.WriteString(w, `{"version":"v1.0.1"}`)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		n := uploads.Add(1)
		if !showsFlag && busy(n) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"code":"agent-write-busy","error":"busy"}`)
			return
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	return &App{httpClient: &http.Client{}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, "127.0.0.1", listenPort(t, srv), &uploads
}

// More refusals than the three upload attempts are waited out.
func TestAnUpdateWaitsForASpeakerThatIsStillWriting(t *testing.T) {
	a, host, port, uploads := busySpeaker(t, false, func(n int32) bool { return n <= 5 }, http.StatusOK)
	if _, err := a.uploadWaitingForBusy(host, port, []byte("agent"), map[string]string{"version": "v1.0.1"}); err != nil || uploads.Load() != 6 {
		t.Errorf("err = %v after %d uploads, want success on the sixth", err, uploads.Load())
	}
}

// A speaker that says so beforehand is not sent the body at all.
func TestAnUpdateSendsNothingWhileTheSpeakerSaysItIsWriting(t *testing.T) {
	a, host, port, uploads := busySpeaker(t, true, func(n int32) bool { return n <= 4 }, http.StatusOK)
	if _, err := a.uploadWaitingForBusy(host, port, []byte("agent"), map[string]string{"version": "v1.0.1"}); err != nil || uploads.Load() != 1 {
		t.Errorf("err = %v after %d uploads, want one upload", err, uploads.Load())
	}
}

// Whatever goes wrong after the speaker was busy must not lead to SSH, which
// uploadOrSSH takes for every error but errSpeakerBusy.
func TestABusySpeakerIsNeverUpdatedOverSSH(t *testing.T) {
	always := func(int32) bool { return true }
	a, host, port, _ := busySpeaker(t, false, always, http.StatusOK)
	p := &agentPush{a: a, host: host, port: port, bin: []byte("agent"), before: map[string]string{"version": "v1.0.1"}}
	start := time.Now()
	if err := p.uploadOrSSH(); !errors.Is(err, errSpeakerBusy) {
		t.Errorf("busy to the end: %v, want errSpeakerBusy", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v: the SSH path was tried", d)
	}
	// Silent after it was busy: it may be restarting with the new agent.
	fresh, _, _, _ := busySpeaker(t, false, always, http.StatusOK)
	if busy, _ := fresh.speakerWritesAgent(host, deadPort(t), true); !busy {
		t.Error("a speaker that went silent after being busy counts as done")
	}
	// Done, and refusing for another reason: the user has to read that reason.
	a, host, port, _ = busySpeaker(t, false, func(n int32) bool { return n <= 2 }, http.StatusInsufficientStorage)
	if _, err := a.uploadWaitingForBusy(host, port, []byte("agent"), map[string]string{"version": "v1.0.1"}); err == nil || errors.Is(err, errSpeakerBusy) {
		t.Errorf("busy, then a full storage: %v, want the storage refusal", err)
	}
	// A speaker that never was busy keeps its SSH fallback.
	a, host, port, _ = busySpeaker(t, false, func(int32) bool { return false }, http.StatusBadRequest)
	if _, err := a.uploadWaitingForBusy(host, port, []byte("agent"), map[string]string{"version": "v1.0.1"}); err == nil || errors.Is(err, errSpeakerBusy) {
		t.Errorf("plain refusal: %v, want the refusal itself", err)
	}
}

// The question before the upload can miss once; the upload still goes to the
// port the preflight proved, not to the one in the record.
func TestAMissedQuestionDoesNotMoveTheUploadToAnotherPort(t *testing.T) {
	a, host, port, uploads := busySpeaker(t, false, func(int32) bool { return false }, http.StatusOK)
	a.rememberPort(host, port)
	real := a.httpClient.Transport
	a.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			return nil, &net.OpError{Op: "dial", Err: errors.New("i/o timeout")}
		}
		if real == nil {
			return http.DefaultTransport.RoundTrip(r)
		}
		return real.RoundTrip(r)
	})
	if _, err := a.uploadWaitingForBusy(host, deadPort(t), []byte("agent"), map[string]string{"version": "v1.0.1"}); err != nil || uploads.Load() != 1 {
		t.Errorf("err = %v after %d uploads, want one upload on the proven port", err, uploads.Load())
	}
}

// Only the same speaker on the same agent gets the upload after a wait.
func TestAfterTheWaitOnlyTheSameAgentIsSentTheUpdate(t *testing.T) {
	before := map[string]string{"version": "v1.1.0", "mdnsName": "str-aaaaaa.local", "agentRunningSha256": "old", "otaSwapFailed": "x"}
	for name, c := range map[string]struct {
		now  map[string]string
		same bool
	}{
		"unchanged":       {map[string]string{"version": "v1.1.0", "mdnsName": "str-aaaaaa.local", "agentRunningSha256": "old"}, true},
		"another speaker": {map[string]string{"version": "v1.1.0", "mdnsName": "str-bbbbbb.local", "agentRunningSha256": "old"}, false},
		"other version":   {map[string]string{"version": "v1.3.0", "mdnsName": "str-aaaaaa.local", "agentRunningSha256": "new"}, false},
		"other build":     {map[string]string{"version": "v1.1.0", "mdnsName": "str-aaaaaa.local", "agentRunningSha256": "new"}, false},
		"swap mark gone":  {map[string]string{"version": "v1.1.0", "mdnsName": "str-aaaaaa.local", "agentRunningSha256": "old", "otaSwapFailed": ""}, true},
		"no answer":       {nil, false},
	} {
		if got := sameAgentAsBefore(before, c.now); got != c.same {
			t.Errorf("%s: %v, want %v", name, got, c.same)
		}
	}
	// And through the whole wait: nothing is sent to the changed one.
	a, host, port, uploads := busySpeaker(t, true, func(n int32) bool { return n <= 2 }, http.StatusOK)
	if _, err := a.uploadWaitingForBusy(host, port, []byte("agent"), before); !errors.Is(err, errSpeakerBusy) || uploads.Load() != 0 {
		t.Errorf("err = %v after %d uploads, want errSpeakerBusy after none", err, uploads.Load())
	}
}

// Nor to one that changed before this side ever saw it busy.
func TestAnUpdateThatCameFirstIsNotOverwritten(t *testing.T) {
	a, host, port, uploads := busySpeaker(t, true, func(int32) bool { return false }, http.StatusOK)
	_, err := a.uploadWaitingForBusy(host, port, []byte("agent"), map[string]string{"version": "v1.0.0"})
	if !errors.Is(err, errSpeakerBusy) || uploads.Load() != 0 {
		t.Errorf("err = %v after %d uploads, want errSpeakerBusy after none", err, uploads.Load())
	}
}

// An upload that broke off is waited out once and ends in its own error, which
// leads to SSH.
func TestAnUploadThatBrokeOffKeepsItsOwnError(t *testing.T) {
	var uploads, asks atomic.Int32
	a, _, _, _ := busySpeaker(t, false, func(int32) bool { return false }, http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			// Held for two questions after the upload, like a receive the
			// speaker has not given up yet.
			if asks.Add(-1) >= 0 {
				_, _ = io.WriteString(w, `{"version":"v1.0.1","agentWriteBusy":"true"}`)
				return
			}
			_, _ = io.WriteString(w, `{"version":"v1.0.1"}`)
			return
		}
		uploads.Add(1)
		asks.Store(2)
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	_, err := a.uploadWaitingForBusy("127.0.0.1", listenPort(t, srv), make([]byte, 32<<20), map[string]string{"version": "v1.0.1"})
	if err == nil || errors.Is(err, errSpeakerBusy) || uploads.Load() != 1 {
		t.Errorf("err = %v after %d uploads, want the upload's own error after one", err, uploads.Load())
	}
}

// The update that was waited for brought this very build: done, unless it runs
// from memory only.
func TestAfterTheWaitThisBuildIsDone(t *testing.T) {
	bin := []byte("agent")
	sum := sha256.Sum256(bin)
	own := hex.EncodeToString(sum[:])
	before := map[string]string{"mdnsName": "str-aaaaaa.local", "agentRunningSha256": "old"}
	for name, c := range map[string]struct {
		now  map[string]string
		done bool
	}{
		"this build":      {map[string]string{"mdnsName": "str-aaaaaa.local", "agentRunningSha256": own}, true},
		"in memory only":  {map[string]string{"mdnsName": "str-aaaaaa.local", "agentRunningSha256": own, "otaSwapFailed": "x"}, false},
		"another build":   {map[string]string{"mdnsName": "str-aaaaaa.local", "agentRunningSha256": "new"}, false},
		"another speaker": {map[string]string{"mdnsName": "str-bbbbbb.local", "agentRunningSha256": own}, false},
	} {
		if got := runsThisBuild(c.now, before, bin); got != c.done {
			t.Errorf("%s: %v, want %v", name, got, c.done)
		}
	}
}
