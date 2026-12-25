package groupkeys

import (
	"context"
	"errors"
	"testing"
)

func liveEvening() map[string]LiveZone {
	return map[string]LiveZone{"AAAA": {Master: "AAAA", Members: evening().Members}}
}

// TestRunSaysWhichWay: Start never stops a group that already plays, Stop
// never starts one, and Stop also ends a group that lost a member.
func TestRunSaysWhichWay(t *testing.T) {
	partly := map[string]LiveZone{"AAAA": {Master: "AAAA", Members: evening().Members[:1]}}
	cases := []struct {
		name  string
		zones map[string]LiveZone
		start bool
		want  Outcome
		calls []string
	}{
		{"start, idle", nil, true, OutcomeFormed, []string{"zone:AAAA", "idle:AAAA", "form:Evening", "play:AAAA"}},
		{"start, already playing", liveEvening(), true, OutcomeUnchanged, []string{"zone:AAAA"}},
		{"stop, playing", liveEvening(), false, OutcomeDissolved, []string{"zone:AAAA", "dissolve:AAAA"}},
		{"stop, a member missing", partly, false, OutcomeDissolved, []string{"zone:AAAA", "dissolve:AAAA"}},
		{"stop, not playing", nil, false, OutcomeUnchanged, []string{"zone:AAAA"}},
	}
	for _, c := range cases {
		s := newStore(t, Document{Templates: []Template{evening()}})
		f := &fakeMaster{zones: c.zones, idle: true}
		s.SetClient(f)
		a, err := s.Run(context.Background(), "evening", c.start)
		if err != nil || a.Outcome != c.want || !equalCalls(f.list(), c.calls) {
			t.Errorf("%s: %v %v %v", c.name, a.Outcome, err, f.list())
		}
	}
}

// TestRunLeavesOtherRoomsAlone: a tap takes apart a saved group that shares a
// speaker, and leaves one in other rooms playing.
func TestRunLeavesOtherRoomsAlone(t *testing.T) {
	upstairs := Template{Name: "Upstairs", Master: Member{DeviceID: "EEEE", IP: "192.0.2.30"},
		Members: []Member{{DeviceID: "FFFF", IP: "192.0.2.31"}}}
	s := newStore(t, Document{Templates: []Template{evening(), party(), upstairs}})
	f := &fakeMaster{zones: map[string]LiveZone{
		"DDDD": {Master: "DDDD", Members: party().Members},
		"EEEE": {Master: "EEEE", Members: upstairs.Members},
	}}
	s.SetClient(f)
	if a, _ := s.Run(context.Background(), "Evening", true); a.Outcome != OutcomeSwitched {
		t.Fatalf("outcome %v", a.Outcome)
	}
	if _, still := f.zones["DDDD"]; still {
		t.Error("the group sharing a speaker must be taken apart")
	}
	if _, still := f.zones["EEEE"]; !still {
		t.Error("the group in other rooms must keep playing")
	}
}

// TestRunFailureIsNotAKeyError: a failed tap is answered where it was made and
// does not raise the app's banner about a refused key on the remote.
func TestRunFailureIsNotAKeyError(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}})
	s.SetClient(&fakeMaster{formErr: errors.New("refused")})
	a, _ := s.Run(context.Background(), "Evening", true)
	if a.Outcome != OutcomeFailed || a.Kind != KindFormRefused {
		t.Fatalf("%+v", a)
	}
	if _, ok := s.LastError(); ok {
		t.Error("a tap must not count as a refused key press")
	}
	if _, err := s.Run(context.Background(), "nope", true); !errors.Is(err, ErrUnknownGroup) {
		t.Errorf("unknown group: %v", err)
	}
}

// TestSetAutostart: the main speaker is told first, one main speaker keeps one
// such group, and a refusal changes nothing.
func TestSetAutostart(t *testing.T) {
	small := evening()
	small.Name, small.Members, small.Permanent = "Small", small.Members[:1], true
	s := newStore(t, Document{Templates: []Template{evening(), small, party()}})
	f := &fakeMaster{}
	s.SetClient(f)
	if err := s.SetAutostart(context.Background(), "Evening", true); err != nil {
		t.Fatal(err)
	}
	if d := s.Get(); !d.Templates[0].Permanent || d.Templates[1].Permanent || d.Templates[2].Permanent {
		t.Fatalf("after on: %+v", d.Templates)
	}
	f.formErr = errors.New("no answer")
	if err := s.SetAutostart(context.Background(), "Evening", false); err == nil || !s.Get().Templates[0].Permanent {
		t.Fatal("a refusal must leave the choice as it was")
	}
	f.formErr = nil
	if err := s.SetAutostart(context.Background(), "Evening", false); err != nil || s.Get().Templates[0].Permanent {
		t.Fatal("off did not stick")
	}
}

// TestLive names the saved groups that play, asking each main speaker once.
func TestLive(t *testing.T) {
	small := evening()
	small.Name, small.Members = "Small", append(small.Members[:1:1], Member{DeviceID: "ZZZZ"})
	s := newStore(t, Document{Templates: []Template{evening(), small, party()}})
	f := &fakeMaster{zones: liveEvening()}
	s.SetClient(f)
	if got := s.Live(context.Background()); len(got) != 1 || got[0] != "Evening" || len(f.list()) != 2 {
		t.Fatalf("live %v, calls %v", got, f.list())
	}
}
