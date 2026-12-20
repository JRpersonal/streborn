package webui

import (
	"context"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"
)

// TestMain keeps the background length read of prearmNextLength off the
// network: every queue push starts it, and most queue tests use placeholder
// media server addresses that must never be dialled. A test that exercises the
// read sets its own Server.prearmProbeFn.
//
// The same goes for the length check of a library key press (keyRecallLength):
// a nil client skips it, and a test that exercises it sets its own
// Server.keyLengthClientFn.
func TestMain(m *testing.M) {
	defaultPrearmProbe = func(context.Context, string) (time.Duration, bool) { return 0, false }
	defaultKeyLengthClient = func() *http.Client { return nil }
	// Nor does a library play ask a placeholder media server how it serves a
	// file (filerelay.go); a test that exercises it sets fileServeClientFn.
	defaultFileServeProbeClient = func() *http.Client { return nil }
	// No save reads a station homepage from a test: the homepage icon lookup
	// answers "none" unless a test sets its own.
	homepageIconLookup = func(context.Context, string) string { return "" }
	// No resume waits for the test machine's network or resolves a station
	// host: the readiness probe answers "ready". The network wait tests set
	// their own Server.resumeNetProbeFn.
	defaultResumeNetProbe = func(context.Context, string) (bool, string) { return true, "" }
	// No update test asks a public name server for a host the test machine
	// cannot resolve (selfupdate_dnsfallback.go); the fallback tests pass
	// their own lookup.
	selfUpdateFallbackLookup = func(context.Context, string) ([]string, error) {
		return nil, errors.New("no fallback lookup in tests")
	}
	// No test sees the test machine's own disks as a music stick: a CI runner
	// has a /sys/block/sda. The USB music tests point these at a fake tree.
	noSticks, err := os.MkdirTemp("", "str-nosticks-")
	if err != nil {
		panic(err)
	}
	usbMusicSysRoot, usbProcRoot, usbDevRoot = noSticks, noSticks, noSticks
	code := m.Run()
	_ = os.RemoveAll(noSticks)
	os.Exit(code)
}
