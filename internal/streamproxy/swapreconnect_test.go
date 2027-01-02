package streamproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// A station that drops out after its preset went to another key comes back as
// itself, and a key that was given another station switches to that one.
func TestReconnectAfterTheKeysChanged(t *testing.T) {
	for _, tc := range []struct {
		name   string
		full   bool
		change func(st *presets.Store, other string) error
		want   string
	}{
		{"swap with a full key", true, func(st *presets.Store, _ string) error { return st.SwapSlots(3, 1) }, "AAAA"},
		{"swap with an empty key", false, func(st *presets.Store, _ string) error { return st.SwapSlots(3, 1) }, "AAAA"},
		{"moved in the app, its key filled again", false, func(st *presets.Store, other string) error {
			p, _ := st.Get(1)
			p.Slot = 5
			if err := st.MoveSlot(1, p); err != nil {
				return err
			}
			return st.SetSlot(presets.Preset{Slot: 1, Name: "B", Type: "radio", StreamURL: other})
		}, "AAAA"},
		{"the key itself changed", true, func(st *presets.Store, other string) error {
			return st.SetSlot(presets.Preset{Slot: 1, Name: "B", Type: "radio", StreamURL: other})
		}, "BBBB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := presets.Load(filepath.Join(t.TempDir(), "presets.json"))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var fetches atomic.Int32
			var addrB string
			station := func(body string) *httptest.Server {
				return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "audio/mpeg")
					_, _ = w.Write([]byte(body))
					if fetches.Add(1) == 1 {
						// The keys change while the first connection plays.
						if err := tc.change(st, addrB); err != nil {
							t.Error(err)
						}
						return
					}
					cancel()
				}))
			}
			a, b := station("AAAA"), station("BBBB")
			defer a.Close()
			defer b.Close()
			addrB = b.URL
			if err := st.SetSlot(presets.Preset{Slot: 1, Name: "A", Type: "radio", StreamURL: a.URL}); err != nil {
				t.Fatal(err)
			}
			if tc.full {
				if err := st.SetSlot(presets.Preset{Slot: 3, Name: "B", Type: "radio", StreamURL: b.URL}); err != nil {
					t.Fatal(err)
				}
			}
			s := New(st, silentLogger())
			s.client = &http.Client{}
			second := ""
			orig := s.client.Transport
			if orig == nil {
				orig = http.DefaultTransport
			}
			s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if fetches.Load() == 1 {
					second = "AAAA"
					if strings.HasSuffix(b.URL, r.URL.Host) {
						second = "BBBB"
					}
				}
				return orig.RoundTrip(r)
			})
			s.handle(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/stream/1", nil).WithContext(ctx))
			if second != tc.want {
				t.Fatalf("reconnected to %q, want %q (%d fetches)", second, tc.want, fetches.Load())
			}
		})
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
