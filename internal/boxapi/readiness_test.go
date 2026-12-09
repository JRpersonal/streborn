package boxapi

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// The /info answer of #2396 (ST10 whose system controller never left Bootup);
// the device id is a placeholder.
const notReadyInfo = `<?xml version="1.0" encoding="UTF-8" ?><errors deviceID="device-id-here"><error value="1037" name="DEVICE_UNABLE_TO_RESPOND_NOT_READY" severity="Unknown">Device not ready</error></errors>`

const healthyInfo = `<?xml version="1.0" encoding="UTF-8" ?><info deviceID="device-id-here"><name>Kitchen</name><type>SoundTouch 10</type></info>`

func body(status int, b string) roundTripFunc {
	return func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(b)), Request: r}, nil
	}
}

func observeReady(t *testing.T, host string) *[]bool {
	t.Helper()
	var got []bool
	ObserveInfoReadiness(host, func(ready bool) { got = append(got, ready) })
	t.Cleanup(func() { ObserveInfoReadiness("", nil) })
	return &got
}

func TestInfoReadiness(t *testing.T) {
	cases := []struct {
		name            string
		status          int
		body            string
		ready, notReady bool
	}{
		{"1037 as a 500", 500, notReadyInfo, false, true},
		{"1037 as a 200", 200, notReadyInfo, false, true},
		{"1037 by name only", 500, `<errors><error name="DEVICE_UNABLE_TO_RESPOND_NOT_READY">x</error></errors>`, false, true},
		{"a normal /info", 200, healthyInfo, true, false},
		{"another firmware error", 500, `<errors><error value="1045" name="SELECT_ITEM_IN_WRONG_STATE">x</error></errors>`, false, false},
		{"an /info document with a 500", 500, healthyInfo, false, false},
		{"not XML", 200, "Bose", false, false},
	}
	for _, c := range cases {
		ready, notReady := InfoReadiness(c.status, []byte(c.body))
		if ready != c.ready || notReady != c.notReady {
			t.Errorf("%s: got (%v, %v), want (%v, %v)", c.name, ready, notReady, c.ready, c.notReady)
		}
	}
}

// Every /info answer from the observed speaker is read for the verdict, and
// the caller still gets the whole body; other paths and other speakers are
// not reported.
func TestClientAndTransportFeedInfoReadiness(t *testing.T) {
	got := observeReady(t, "127.0.0.1")
	ctx := context.Background()

	raw, err := clientWith("127.0.0.1", body(200, healthyInfo)).GetRaw(ctx, "/info")
	if err != nil || string(raw) != healthyInfo {
		t.Fatalf("healthy read: %q, %v", raw, err)
	}
	if _, err := clientWith("127.0.0.1", body(500, notReadyInfo)).GetInfo(ctx); err == nil {
		t.Fatal("a 1037 answer parsed as an /info document")
	}
	if _, err := clientWith("127.0.0.1", body(500, notReadyInfo)).GetRaw(ctx, "/info"); err == nil ||
		!strings.Contains(err.Error(), "DEVICE_UNABLE_TO_RESPOND_NOT_READY") {
		t.Fatalf("the caller lost the body: %v", err)
	}
	_, _ = clientWith("127.0.0.1", body(500, notReadyInfo)).GetRaw(ctx, "/now_playing")
	_, _ = clientWith("192.0.2.1", body(500, notReadyInfo)).GetRaw(ctx, "/info")

	// The autopair heartbeat's own client.
	hc := &http.Client{Transport: ObservedTransport("127.0.0.1", body(500, notReadyInfo))}
	resp, err := hc.Get("http://127.0.0.1:8090/info")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(b) != notReadyInfo {
		t.Fatalf("the heartbeat lost the body: %q", b)
	}

	want := []bool{true, false, false, false}
	if len(*got) != len(want) {
		t.Fatalf("verdicts = %v, want %v", *got, want)
	}
	for i := range want {
		if (*got)[i] != want[i] {
			t.Fatalf("verdicts = %v, want %v", *got, want)
		}
	}
}
