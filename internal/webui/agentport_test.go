package webui

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// A speaker that drops one of the two agent ports without a word is asked on
// the other one first: at once when the peer list knows it, from the second
// write on otherwise. One whose port changed is still reached.
func TestMemberVolumeAsksTheRightAgentPortFirst(t *testing.T) {
	const ip = "192.0.2.61"
	synctest.Test(t, func(t *testing.T) {
		open := agentPortDirect
		client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.Port() != open {
				<-r.Context().Done()
				return nil, errors.New("no answer")
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"value":20}`))}, nil
		})}
		write := func(s *Server) time.Duration {
			t.Helper()
			began := time.Now()
			if _, err := s.writeFollower(context.Background(), netip.MustParseAddr(ip), 20, followPeerKeys); err != nil {
				t.Fatalf("the member was not reached: %v", err)
			}
			return time.Since(began)
		}

		listed := &Server{peerVolumeHTTP: client, cachedPeersFn: func() []PeerLink {
			return []PeerLink{{URL: "http://192.0.2.60:17008/"}, {URL: "http://" + ip + ":8888/"}}
		}}
		if took := write(listed); took > 300*time.Millisecond {
			t.Errorf("the peer list has the port and the first write took %v", took)
		}

		unknown := &Server{peerVolumeHTTP: client}
		write(unknown)
		if took := write(unknown); took > 300*time.Millisecond {
			t.Errorf("the second write took %v", took)
		}

		open = agentPortRedirect
		write(listed)
		if took := write(listed); took > 300*time.Millisecond {
			t.Errorf("after the port changed the second write took %v", took)
		}
	})
}
