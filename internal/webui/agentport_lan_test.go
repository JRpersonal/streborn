package webui

// The address of a stream that another speaker has to fetch. It used to name
// :17008 on every chassis, and a SoundTouch 10 drops that port without a word:
// the speaker that was handed the address stayed silent.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/zones"
)

// fakeAgent is a speaker at ip whose agent answers on the ports in answers.
// Any other port drops the connection, as the SoundTouch 10 does, or serves
// Bose's page when bosePage is set. Its /api/agent/version takes seconds, as
// the first one after an agent start does, and with slow set nothing it is
// asked gets an answer in time.
type fakeAgent struct {
	ip       string
	answers  map[string]bool
	bosePage bool
	slow     bool
	asked    atomic.Int32
}

func (a *fakeAgent) client() *http.Client {
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		a.asked.Add(1)
		body := "ok"
		if r.URL.Hostname() != a.ip || !a.answers[r.URL.Port()] {
			if !a.bosePage {
				<-r.Context().Done()
				return nil, errors.New("no answer")
			}
			body = "<html>Software Update</html>"
		} else if a.slow || r.URL.Path != "/healthz" {
			if trace := httptrace.ContextClientTrace(r.Context()); trace != nil && trace.WroteRequest != nil {
				trace.WroteRequest(httptrace.WroteRequestInfo{})
			}
			select {
			case <-r.Context().Done():
				return nil, r.Context().Err()
			case <-time.After(5 * time.Second):
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
}

func only(port string) map[string]bool { return map[string]bool{port: true} }

func portServer(a *fakeAgent) *Server {
	return &Server{
		logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		peerVolumeHTTP: a.client(),
	}
}

// A silent main speaker takes over what a member plays, in a group and in a
// stereo pair. Stream and artwork have to name the port the member answers on.
func TestTheTakenOverStreamNamesThePortThePeerAnswersOn(t *testing.T) {
	const ip = "192.168.1.60"
	np := nowPlayingSnapshot{
		Source: "LOCAL_INTERNET_RADIO", PlayStatus: "PLAY_STATE", ItemName: "Station",
		Location: OrionStationLocation("http://127.0.0.1:8888/stream/6", "Station", "http://127.0.0.1:8888/art?u=abc"),
	}
	for _, tc := range []struct {
		name string
		open string
		peer string // the port the peer list has, "" for none
		page bool
		max  time.Duration
	}{
		{"SoundTouch 10, listed", agentPortDirect, agentPortDirect, false, 0},
		{"SoundTouch 10, not listed", agentPortDirect, "", false, agentPortHeadStart},
		{"SoundTouch 10 with Bose's page on the other port", agentPortDirect, "", true, 0},
		{"redirected chassis, listed", agentPortRedirect, agentPortRedirect, false, 0},
		{"redirected chassis, listed with the wrong port", agentPortRedirect, agentPortDirect, false, agentPortHeadStart},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := portServer(&fakeAgent{ip: ip, answers: only(tc.open), bosePage: tc.page})
				if tc.peer != "" {
					s.cachedPeersFn = func() []PeerLink { return []PeerLink{{URL: "http://" + ip + ":" + tc.peer + "/"}} }
				}
				s.memberNowPlayingFn = func(context.Context, string) nowPlayingSnapshot { return np }
				base := "http://" + ip + ":" + tc.open

				began := time.Now()
				group := s.memberResumeForZone(context.Background(), []boxapi.ZoneMember{{IP: ip}})
				if took := time.Since(began); took > tc.max {
					t.Errorf("finding the port took %v, want at most %v", took, tc.max)
				}
				pair := s.partnerResumeForPair(context.Background(), np, ip)
				for form, got := range map[string]*lastPlayInfo{"group": group, "pair": pair} {
					if got == nil || got.boxURL != base+"/stream/6" || got.art != base+"/art?u=abc" {
						t.Errorf("%s: took over %+v, want stream and artwork on %s", form, got, base)
					}
				}

				// The second time the port is known and there is nothing to wait for.
				began = time.Now()
				s.partnerResumeForPair(context.Background(), np, ip)
				if took := time.Since(began); took != 0 {
					t.Errorf("the known port was waited for: %v", took)
				}
			})
		})
	}
}

// A speaker that answers on neither port is given up after the budget, asked
// once for stream and artwork together, and what was remembered is dropped.
func TestASpeakerThatStoppedAnsweringIsForgotten(t *testing.T) {
	const ip = "192.168.1.60"
	synctest.Test(t, func(t *testing.T) {
		a := &fakeAgent{ip: ip}
		s := portServer(a)
		s.noteAgentPort(ip, agentPortDirect)
		np := nowPlayingSnapshot{PlayStatus: "PLAY_STATE",
			Location: OrionStationLocation("http://127.0.0.1:8888/stream/6", "S", "http://127.0.0.1:8888/art?u=abc")}
		began := time.Now()
		got := s.partnerResumeForPair(context.Background(), np, ip)
		if got == nil || got.boxURL != "http://"+ip+":8888/stream/6" {
			t.Errorf("got %+v, want the last known port as the guess", got)
		}
		if took := time.Since(began); took > agentPortBudget {
			t.Errorf("gave up after %v, want %v", took, agentPortBudget)
		}
		if n := a.asked.Load(); n != 2 {
			t.Errorf("%d questions, want one per port", n)
		}
		if _, known := s.agentPort.answered[ip]; known {
			t.Error("the dead port is still remembered")
		}
	})
}

// A stream the peer fetches from elsewhere needs no port, so nobody is asked.
func TestAStreamFromElsewhereAsksNobody(t *testing.T) {
	a := &fakeAgent{ip: "192.168.1.60"}
	np := nowPlayingSnapshot{PlayStatus: "PLAY_STATE", Location: "http://192.168.1.9:8200/track.flac"}
	got := portServer(a).partnerResumeForPair(context.Background(), np, a.ip)
	if got == nil || got.boxURL != np.Location || a.asked.Load() != 0 {
		t.Errorf("got %+v after %d questions, want the address unchanged and none", got, a.asked.Load())
	}
}

// What a follower of a mirror group is given has to be fetchable from there:
// the main speaker's chassis decides the port.
func TestTheMirrorStreamNamesThePortTheMasterAnswersOn(t *testing.T) {
	const ip = "192.168.1.50"
	for _, tc := range []struct {
		name string
		info boxapi.Info
		open string
	}{
		{"SoundTouch 10", boxapi.Info{ModuleType: "sm2", Variant: "rhino"}, agentPortDirect},
		{"SoundTouch 30 sm2", boxapi.Info{ModuleType: "sm2", Variant: "mojo"}, agentPortDirect},
		{"SoundTouch 10 with the SMSC bridge", boxapi.Info{ModuleType: "sm2", Variant: "rhino", SMSC: true}, agentPortRedirect},
		{"SoundTouch 20 sm2", boxapi.Info{ModuleType: "sm2", Variant: "spotty"}, agentPortRedirect},
		{"SoundTouch 20 scm", boxapi.Info{ModuleType: "scm", Variant: "spotty"}, agentPortRedirect},
		{"Portable", boxapi.Info{ModuleType: "scm", Variant: "taigan"}, agentPortRedirect},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				master := portServer(&fakeAgent{ip: ip})
				reads := 0
				master.ownInfoFn = func(context.Context) (boxapi.Info, error) {
					if reads++; reads > 1 {
						return boxapi.Info{}, errors.New("busy")
					}
					return tc.info, nil
				}
				follower := portServer(&fakeAgent{ip: ip, answers: only(tc.open)})
				for range 2 { // the second answer must not depend on /info any more
					u, err := url.Parse(master.mirrorURLForSlaves(context.Background(), boxurl.StreamSlot(3), ip))
					if err != nil {
						t.Fatal(err)
					}
					ctx, cancel := context.WithTimeout(context.Background(), time.Second)
					if u.Path != "/stream/3" || follower.askAgentPort(ctx, u.Hostname(), u.Port()) != agentPortAgent {
						t.Errorf("the follower was given %s, which it cannot fetch", u)
					}
					cancel()
				}
			})
		})
	}
}

// The coprocessor Wi-Fi chassis is recognised by its Wi-Fi mode as well, as in
// run.sh's redirect gate.
func TestTheWiFiModeAloneMeansTheRedirect(t *testing.T) {
	info := boxapi.Info{ModuleType: "sm2", Variant: "unknown"}
	for mode, want := range map[string]bool{"bco": true, "taigan-bco": true, "wlan0": false, "": false} {
		if got := chassisRedirectsAgentPort(info, mode); got != want {
			t.Errorf("mode %q: redirect = %v, want %v", mode, got, want)
		}
	}
}

// An unreadable /info keeps the old answer and is not remembered.
func TestAnUnreadableChassisIsAskedAgain(t *testing.T) {
	s := portServer(&fakeAgent{})
	err := errors.New("busy")
	s.ownInfoFn = func(context.Context) (boxapi.Info, error) {
		return boxapi.Info{ModuleType: "sm2", Variant: "rhino"}, err
	}
	if got := s.ownAgentPort(context.Background()); got != agentPortRedirect {
		t.Errorf("port = %s, want the redirect while the chassis is unknown", got)
	}
	err = nil
	if got := s.ownAgentPort(context.Background()); got != agentPortDirect {
		t.Errorf("port = %s, want the SoundTouch 10's own", got)
	}
}

// A follower that an earlier version pointed at the other port is still on the
// main speaker's stream: playing it is left alone, stopped it is pointed anew.
func TestAMirrorFollowerOnTheOtherPortIsRecognised(t *testing.T) {
	const want = "http://192.168.1.50:8888/stream/1"
	for _, tc := range []struct {
		location, status string
		push             bool
	}{
		{"http://192.168.1.50:17008/stream/1", "PLAY_STATE", false},
		{"http://192.168.1.50:17008/stream/1", "STOP_STATE", true},
		{"http://192.168.1.50:17008/stream/4", "PLAY_STATE", true},
		{"http://192.168.1.51:17008/stream/1", "PLAY_STATE", false},
	} {
		np := nowPlayingSnapshot{Source: "UPNP", Location: tc.location, PlayStatus: tc.status}
		if push, reason := slaveMirrorAction(np, want); push != tc.push {
			t.Errorf("%s %s: push = %v (%s), want %v", tc.location, tc.status, push, reason, tc.push)
		}
	}
}

// And taking the group apart stops it, whichever port it was given.
func TestAMirrorFollowerOnTheOtherPortIsStopped(t *testing.T) {
	follower := newFakeSpeaker("UPNP", "PLAY_STATE", "http://192.0.2.10:17008/stream/2")
	defer follower.srv.Close()
	s := newDissolveServer()
	withFakeFleet(s, map[string]*fakeSpeaker{"192.0.2.54": follower})
	s.stopStragglers(context.Background(), "http://127.0.0.1:8888/stream/2", "192.0.2.10:8888",
		[]boxapi.ZoneMember{{DeviceID: "DEV-A", IP: "192.0.2.54"}})
	if got := follower.stops(); got != 1 {
		t.Errorf("stop keys = %d, want 1", got)
	}
}

// An agent that takes the question but is too busy to answer in time still
// shows which port is its own, and a port that was right stays remembered.
func TestABusyAgentKeepsItsPort(t *testing.T) {
	const ip = "192.168.1.60"
	for _, tc := range []struct {
		name, open, remembered, peer string
		page                         bool
	}{
		{"remembered", agentPortDirect, agentPortDirect, "", false},
		{"redirected, the peer list has the other port", agentPortRedirect, "", agentPortDirect, false},
		{"SoundTouch 10, never reached before", agentPortDirect, "", "", false},
		{"Bose's page answers on the other port", agentPortDirect, "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := portServer(&fakeAgent{ip: ip, answers: only(tc.open), slow: true, bosePage: tc.page})
				if tc.remembered != "" {
					s.noteAgentPort(ip, tc.remembered)
				}
				if tc.peer != "" {
					s.cachedPeersFn = func() []PeerLink { return []PeerLink{{URL: "http://" + ip + ":" + tc.peer + "/"}} }
				}
				if got := s.reachableAgentPort(context.Background(), ip); got != tc.open {
					t.Errorf("port = %s, want %s, the one that took the question", got, tc.open)
				}
				if got := s.agentPort.answered[ip]; got != tc.remembered {
					t.Errorf("remembered %q, want %q", got, tc.remembered)
				}
			})
		})
	}
}

// Taking a group apart compares addresses, and either port counts there, so
// the speaker is not asked for its chassis. Only a missing address is read.
func TestTakingAGroupApartDoesNotAskForTheChassis(t *testing.T) {
	reads := 0
	s := portServer(&fakeAgent{})
	s.ownInfoFn = func(context.Context) (boxapi.Info, error) {
		reads++
		return boxapi.Info{ModuleType: "scm", IP: "192.168.1.50"}, nil
	}
	group := zones.Zone{Master: "DEV-MASTER", MasterIP: deadBoxHost, Mode: "mirror",
		Slaves: []zones.Member{{DeviceID: "DEV-A", IP: deadMemberA}}}
	d, _ := staleDocServer(t, deadBoxHost, group, true)
	d.ownInfoFn = s.ownInfoFn
	d.dissolveZone(context.Background(), zoneDissolveReq{})
	if reads != 0 {
		t.Errorf("taking the group apart read /info %d times for the port", reads)
	}
	if got := s.mirrorHostPort(context.Background(), "192.168.1.51"); got != "192.168.1.51:8888" || reads != 0 {
		t.Errorf("address %q after %d reads of /info, want 192.168.1.51:8888 after none", got, reads)
	}
	if got := s.mirrorHostPort(context.Background(), ""); got != "192.168.1.50:8888" || reads != 1 {
		t.Errorf("address %q after %d reads of /info, want the speaker's own after one", got, reads)
	}
}
