package boxapi

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
)

// Readiness of the speaker's own Bose software, read off the /info answers
// the agent gets anyway.
//
// Field case #2396 (ST10, box up 12 days): the firmware webserver answered
// every request, so the reachability verdict (reach.go) saw a healthy
// speaker, but /info came back as error 1037 DEVICE_UNABLE_TO_RESPOND_NOT_READY
// because the system controller never left its boot state, and nothing
// played. A normal speaker gives that answer only for the first minute or
// two after a power-on.
//
// Every /info round trip to the observed speaker, through a boxapi Client or
// the autopair heartbeat's ObservedTransport, is read once more here: a 1037
// envelope is "not ready", a 200 <info> document is "ready", anything else
// is no verdict. No request of its own (spare the speaker, never poll).

// ErrNotReadyValue and ErrNotReadyName are the firmware's code for a request
// its system controller cannot serve yet.
const (
	ErrNotReadyValue = "1037"
	ErrNotReadyName  = "DEVICE_UNABLE_TO_RESPOND_NOT_READY"
)

// infoPeekMax bounds how much of an /info answer is read for the verdict. A
// real /info document is a few kilobytes; the rest of a longer body stays
// readable for the caller.
const infoPeekMax = 64 * 1024

type readyHook struct {
	host string
	fn   func(ready bool)
}

var readiness atomic.Pointer[readyHook]

// ObserveInfoReadiness registers fn to receive one verdict per /info answer
// from host's :8090: false for the firmware's 1037 "not ready", true for a
// normal /info document. Other hosts, other paths and other answers are not
// reported. One observer per process; a nil fn removes it.
//
// fn runs on the requesting goroutine, so it must be cheap and must not call
// back into the speaker.
func ObserveInfoReadiness(host string, fn func(ready bool)) {
	if fn == nil || host == "" {
		readiness.Store(nil)
		return
	}
	readiness.Store(&readyHook{host: host, fn: fn})
}

// InfoReadiness reads one /info answer: ready is true for a 200 whose root
// is <info>, notReady for the firmware's 1037 envelope (any status). Both
// false means the answer says neither.
func InfoReadiness(status int, body []byte) (ready, notReady bool) {
	if el, ok := decodeErrorEnvelope(body); ok {
		v, n := strings.TrimSpace(el.Value), strings.TrimSpace(el.Name)
		return false, v == ErrNotReadyValue || n == ErrNotReadyName
	}
	if status == http.StatusOK && rootElementName(body) == "info" {
		return true, false
	}
	return false, false
}

// noteReadiness peeks at an /info answer from the observed speaker and puts
// the body back, whole, for the caller.
func noteReadiness(host string, req *http.Request, resp *http.Response) {
	h := readiness.Load()
	if h == nil || h.host != host || req == nil || resp == nil || resp.Body == nil {
		return
	}
	if req.Method != http.MethodGet || req.URL == nil || req.URL.Path != "/info" {
		return
	}
	buf, err := io.ReadAll(io.LimitReader(resp.Body, infoPeekMax))
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(buf), resp.Body), resp.Body}
	if err != nil {
		return
	}
	ready, notReady := InfoReadiness(resp.StatusCode, buf)
	switch {
	case notReady:
		h.fn(false)
	case ready:
		h.fn(true)
	}
}
