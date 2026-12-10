package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// fakeMutes stands in for the speakers' mute flags: a read answers the flag,
// a MUTE key flips it. A host missing from the map does not answer.
type fakeMutes struct {
	mu      sync.Mutex
	muted   map[string]bool
	presses map[string]int
	// afterWait runs in place of the pause before the second look, for a
	// firmware that changes a member by itself in between.
	afterWait func(f *fakeMutes)
}

func (f *fakeMutes) install(s *Server) {
	s.readMemberVolumeFn = func(_ context.Context, host string) (boxapi.Volume, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		m, ok := f.muted[host]
		if !ok {
			return boxapi.Volume{}, errors.New("not answering")
		}
		return boxapi.Volume{Actual: 30, Target: 30, Muted: m}, nil
	}
	s.pressMemberMuteFn = func(_ context.Context, host string) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if _, ok := f.muted[host]; !ok {
			return errors.New("not answering")
		}
		f.muted[host] = !f.muted[host]
		f.presses[host]++
		return nil
	}
	s.zoneMuteWaitFn = func() {
		if f.afterWait != nil {
			f.mu.Lock()
			f.afterWait(f)
			f.mu.Unlock()
		}
	}
}

// groupOfThree is a follower's view of a three-speaker group: the leader at
// leaderIP, this speaker (livingHost) and the bathroom.
func groupOfThree(t *testing.T, muted map[string]bool) (*Server, *fakeMutes) {
	t.Helper()
	s := quietServer(livingHost)
	withSpeakers(s,
		map[string]boxapi.Zone{
			livingHost: {Master: leaderID, SenderIP: leaderIP, Members: []boxapi.ZoneMember{{DeviceID: livingID, IP: "192.0.2.44"}}},
			leaderIP:   {Master: leaderID, Members: []boxapi.ZoneMember{{DeviceID: bathID, IP: "192.0.2.48"}, {DeviceID: livingID, IP: "192.0.2.44"}}},
		},
		map[string]string{livingHost: livingID, leaderIP: leaderID})
	f := &fakeMutes{muted: muted, presses: map[string]int{}}
	f.install(s)
	return s, f
}

type zoneMuteAnswer struct {
	OK      bool             `json:"ok"`
	Muted   bool             `json:"muted"`
	Members []zoneMuteMember `json:"members"`
	Failed  []string         `json:"failed"`
}

func postZoneMute(t *testing.T, s *Server, body string) (int, zoneMuteAnswer) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/box/zone/mute", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.handleZoneMute(rec, req)
	var a zoneMuteAnswer
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
			t.Fatalf("answer is not JSON: %v: %s", err, rec.Body.String())
		}
	}
	return rec.Code, a
}

// The group's mute silences every speaker of the group, not only the one
// whose page is open (#2113).
func TestGroupMuteMutesEverySpeaker(t *testing.T) {
	t.Parallel()
	s, f := groupOfThree(t, map[string]bool{leaderIP: false, livingHost: false, "192.0.2.48": false})
	code, a := postZoneMute(t, s, `{"muted":true}`)
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if !a.OK || !a.Muted || len(a.Members) != 3 {
		t.Fatalf("want all three muted, got %+v", a)
	}
	for host, m := range f.muted {
		if !m {
			t.Errorf("%s is still playing", host)
		}
		if f.presses[host] != 1 {
			t.Errorf("%s was pressed %d times, want once", host, f.presses[host])
		}
	}
	if muted, known := s.boxMuted(); !known || !muted {
		t.Error("this speaker's own flag must follow, so its status header shows the mute")
	}

	// And back: every speaker again.
	_, a = postZoneMute(t, s, `{"muted":false}`)
	if !a.OK || a.Muted {
		t.Fatalf("want all unmuted, got %+v", a)
	}
	for host, m := range f.muted {
		if m {
			t.Errorf("%s stayed muted", host)
		}
	}
}

// A set never presses a speaker that is already where the caller wants it:
// the key is a toggle and would move it the other way.
func TestGroupMuteLeavesAlreadyMutedSpeakersAlone(t *testing.T) {
	t.Parallel()
	s, f := groupOfThree(t, map[string]bool{leaderIP: true, livingHost: false, "192.0.2.48": true})
	_, a := postZoneMute(t, s, `{"muted":true}`)
	if !a.Muted {
		t.Fatalf("want the group muted, got %+v", a)
	}
	if f.presses[leaderIP] != 0 || f.presses["192.0.2.48"] != 0 {
		t.Errorf("an already muted speaker was pressed: %v", f.presses)
	}
	if f.presses[livingHost] != 1 {
		t.Errorf("the one playing speaker must be pressed once: %v", f.presses)
	}
}

// A toggle treats the group as one: with one speaker muted the group is not
// muted, so the press mutes the rest instead of flipping every speaker.
func TestGroupMuteToggleTreatsTheGroupAsOne(t *testing.T) {
	t.Parallel()
	s, f := groupOfThree(t, map[string]bool{leaderIP: false, livingHost: true, "192.0.2.48": false})
	_, a := postZoneMute(t, s, ``)
	if !a.Muted {
		t.Fatalf("a toggle on a partly muted group must mute it, got %+v", a)
	}
	for host, m := range f.muted {
		if !m {
			t.Errorf("%s is still playing", host)
		}
	}
	_, a = postZoneMute(t, s, `{}`)
	if a.Muted {
		t.Fatalf("a toggle on a muted group must unmute it, got %+v", a)
	}
	for host, m := range f.muted {
		if m {
			t.Errorf("%s stayed muted", host)
		}
	}
}

// One speaker inside the group: only that one changes.
func TestGroupMuteOneMemberOnly(t *testing.T) {
	t.Parallel()
	s, f := groupOfThree(t, map[string]bool{leaderIP: false, livingHost: false, "192.0.2.48": false})
	_, a := postZoneMute(t, s, `{"ip":"192.0.2.48","muted":true}`)
	if !a.OK || !a.Muted || len(a.Members) != 1 || a.Members[0].IP != "192.0.2.48" {
		t.Fatalf("want only the bathroom in the answer, muted: %+v", a)
	}
	if !f.muted["192.0.2.48"] || f.muted[leaderIP] || f.muted[livingHost] {
		t.Errorf("only the bathroom may be muted: %v", f.muted)
	}

	code, _ := postZoneMute(t, s, `{"ip":"192.0.2.99","muted":true}`)
	if code != http.StatusBadRequest {
		t.Errorf("a speaker outside the group must be refused, got %d", code)
	}
}

// A firmware that carries the mute across the zone by itself, after the
// presses went out, would leave a member flipped back by its own press. The
// second look catches it and presses once more.
func TestGroupMuteSecondLookFixesAMemberThatFlippedBack(t *testing.T) {
	t.Parallel()
	s, f := groupOfThree(t, map[string]bool{leaderIP: false, livingHost: false, "192.0.2.48": false})
	f.afterWait = func(f *fakeMutes) {
		// The zone mutes the bathroom on top of its own press: it flips back.
		f.muted["192.0.2.48"] = !f.muted["192.0.2.48"]
	}
	_, a := postZoneMute(t, s, `{"muted":true}`)
	if !a.OK || !a.Muted {
		t.Fatalf("want the group muted after the second look, got %+v", a)
	}
	if !f.muted["192.0.2.48"] || f.presses["192.0.2.48"] != 2 {
		t.Errorf("the bathroom must be pressed a second time and end muted: muted=%v presses=%d",
			f.muted["192.0.2.48"], f.presses["192.0.2.48"])
	}
}

// A speaker that does not answer is not pressed (its state is unknown and the
// key toggles), is reported as failed, and does not count against "muted".
func TestGroupMuteSilentMember(t *testing.T) {
	t.Parallel()
	s, f := groupOfThree(t, map[string]bool{leaderIP: false, livingHost: false})
	_, a := postZoneMute(t, s, `{"muted":true}`)
	if a.OK || len(a.Failed) != 1 {
		t.Fatalf("the silent bathroom must be reported: %+v", a)
	}
	if !a.Muted {
		t.Errorf("every speaker that answered is muted, so the group reads muted: %+v", a)
	}
	if f.presses["192.0.2.48"] != 0 {
		t.Error("a speaker that did not answer must not be pressed")
	}
}

func TestGroupMuteRefusedOutsideAGroup(t *testing.T) {
	t.Parallel()
	s := quietServer(livingHost)
	withSpeakers(s, map[string]boxapi.Zone{livingHost: {}}, map[string]string{livingHost: livingID})
	if code, _ := postZoneMute(t, s, `{"muted":true}`); code != http.StatusConflict {
		t.Errorf("a speaker that plays alone has no group to mute, got %d", code)
	}
}

func TestGroupMuteWant(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	for _, c := range []struct {
		want     *bool
		answered []bool
		out      bool
	}{
		{&yes, []bool{true, true}, true},
		{&no, []bool{true, true}, false},
		{nil, []bool{true, true}, false},
		{nil, []bool{true, false}, true},
		{nil, []bool{false, false}, true},
		{nil, nil, true},
	} {
		if got := groupMuteWant(c.want, c.answered); got != c.out {
			t.Errorf("groupMuteWant(%v, %v) = %v, want %v", c.want, c.answered, got, c.out)
		}
	}
}
