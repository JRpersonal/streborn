package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestRefreshPicksUpASpeakerTheSearchMissed(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/peers" {
			http.NotFound(w, r)
			return
		}
		asked.Add(1)
		_, _ = io.WriteString(w, `[{"ip":"192.0.2.9","reachable":true},{"ip":"192.0.2.10","reachable":true},
			{"ip":"192.0.2.11","reachable":false},{"ip":"127.0.0.1","reachable":true},{"ip":"not-an-address","reachable":true}]`)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	a := &App{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	known := BoxInfo{Host: "127.0.0.1", Port: port, PortVerified: true, Kind: "str", DeviceID: "AABBCCDDEE01", FriendlyName: "Kitchen"}
	a.discCache = map[string]discEntry{known.Host: {box: known}}
	a.portOpenFn = func(string, int, int) bool { return false }
	office := BoxInfo{Host: "192.0.2.9", Port: 17008, PortVerified: true, Kind: "str", DeviceID: "AABBCCDDEE02", FriendlyName: "Office"}
	var probed atomic.Int32
	a.probeSTRFn = func(_ context.Context, host string) (BoxInfo, bool) {
		switch host {
		case known.Host:
			return known, true
		case "192.0.2.9":
			return office, true
		case "192.0.2.10":
			probed.Add(1) // listed, but gone by now
		default:
			t.Errorf("probed %q", host)
		}
		return BoxInfo{}, false
	}
	ctx := context.Background()
	if n := a.joinFound(peerCatchup(ctx, []BoxInfo{known}, 0, a.probeSTRFn)); n != 1 {
		t.Fatalf("joined %d speakers, want the missed one", n)
	}
	// Now on the list: a second look adds nothing, and the refresh serves it.
	if n := a.joinFound([]BoxInfo{office}); n != 0 {
		t.Errorf("joined %d again", n)
	}
	a.peerCatchupAt = time.Now()
	out, err := a.RefreshKnownBoxes()
	if err != nil || len(out) != 2 {
		t.Fatalf("refresh = %v, %v", out, err)
	}
	if asked.Load() != 1 || probed.Load() != 1 {
		t.Errorf("asked %d times, probed the dead one %d times, want once each", asked.Load(), probed.Load())
	}

	// A speaker the app just reset stays off the list.
	a.resetTombstones = map[string]resetTombstone{"192.0.2.12": {}}
	if n := a.joinFound([]BoxInfo{{Host: "192.0.2.12", Kind: "str"}}); n != 0 {
		t.Error("a reset speaker came back")
	}
}
