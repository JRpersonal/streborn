package groupkeys

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func evening() Template {
	return Template{
		Name:   "Evening",
		Master: Member{DeviceID: "AAAA", IP: "192.0.2.10"},
		Members: []Member{
			{DeviceID: "BBBB", IP: "192.0.2.11"},
			{DeviceID: "CCCC", IP: "192.0.2.12"},
		},
	}
}

func party() Template {
	return Template{
		Name:    "Party",
		Master:  Member{DeviceID: "DDDD", IP: "192.0.2.20"},
		Members: []Member{{DeviceID: "AAAA", IP: "192.0.2.10"}},
	}
}

// fakeMaster records the calls and answers from a scripted live zone.
type fakeMaster struct {
	mu    sync.Mutex
	zones map[string]LiveZone // keyed by master deviceID
	idle  bool
	calls []string
	// block makes Form wait on the channel, to hold a toggle in flight.
	block chan struct{}
	// formErr is returned by Form when set.
	formErr error
	// deferred makes Form answer like a permanent template that was stored
	// for the next play instead of wired now.
	deferred bool
	// zoneErr makes LiveZone fail; self makes the main speaker this speaker.
	zoneErr error
	self    bool
}

func (f *fakeMaster) IsSelf(Member) bool { return f.self }

func (f *fakeMaster) rec(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeMaster) LiveZone(_ context.Context, m Member) (LiveZone, error) {
	f.rec("zone:" + m.DeviceID)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.zoneErr != nil {
		return LiveZone{}, f.zoneErr
	}
	return f.zones[m.DeviceID], nil
}

func (f *fakeMaster) Form(_ context.Context, t Template) (bool, error) {
	f.rec("form:" + t.Name)
	if f.block != nil {
		<-f.block
	}
	return f.deferred, f.formErr
}

func (f *fakeMaster) Dissolve(_ context.Context, m Member) error {
	f.rec("dissolve:" + m.DeviceID)
	f.mu.Lock()
	delete(f.zones, m.DeviceID)
	f.mu.Unlock()
	return nil
}

func (f *fakeMaster) Idle(_ context.Context, m Member) (bool, error) {
	f.rec("idle:" + m.DeviceID)
	return f.idle, nil
}

func (f *fakeMaster) Define(_ context.Context, t Template) error {
	f.rec("define:" + t.Name)
	return f.formErr
}

func (f *fakeMaster) Undefine(_ context.Context, t Template) error {
	f.rec("undefine:" + t.Name)
	return f.formErr
}

func (f *fakeMaster) PlayLast(_ context.Context, m Member) error {
	f.rec("play:" + m.DeviceID)
	return nil
}

func (f *fakeMaster) list() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func newStore(t *testing.T, doc Document) *Store {
	t.Helper()
	s, err := Load(filepath.Join(t.TempDir(), "group-keys.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set(doc); err != nil {
		t.Fatal(err)
	}
	return s
}

func equalCalls(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestStoreRoundTrip: a saved document comes back from the file byte-for-byte
// in meaning, and a missing file is an empty document.
func TestStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "group-keys.json")
	s, err := Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Get(); len(got.Templates) != 0 || len(got.Bindings) != 0 {
		t.Fatalf("fresh store must be empty, got %+v", got)
	}
	doc := Document{
		Templates: []Template{evening(), party()},
		Bindings:  map[string]string{KeyThumbsUp: "Evening", KeyThumbsDown: "Party"},
	}
	doc.Templates[0].Permanent = true
	if err := s.Set(doc); err != nil {
		t.Fatal(err)
	}
	s2, err := Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := s2.Get()
	if len(got.Templates) != 2 || got.Templates[0].Name != "Evening" || !got.Templates[0].Permanent ||
		len(got.Templates[0].Members) != 2 || got.Templates[1].Master.IP != "192.0.2.20" {
		t.Fatalf("templates did not round-trip: %+v", got.Templates)
	}
	if got.Bindings[KeyThumbsUp] != "Evening" || got.Bindings[KeyThumbsDown] != "Party" {
		t.Fatalf("bindings did not round-trip: %+v", got.Bindings)
	}
	if !s2.Bound(KeyThumbsUp) || !s2.Bound(KeyThumbsDown) || s2.Bound("prev") {
		t.Fatal("Bound must follow the bindings")
	}
}

// TestValidateRejects: a save that would leave a press with nothing to do is
// refused instead of stored.
func TestValidateRejects(t *testing.T) {
	cases := map[string]Document{
		"no name":          {Templates: []Template{{Master: Member{IP: "192.0.2.1"}, Members: []Member{{IP: "192.0.2.2"}}}}},
		"no members":       {Templates: []Template{{Name: "x", Master: Member{IP: "192.0.2.1"}}}},
		"no master":        {Templates: []Template{{Name: "x", Members: []Member{{IP: "192.0.2.2"}}}}},
		"duplicate name":   {Templates: []Template{evening(), evening()}},
		"unknown template": {Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Nope"}},
		"wrong key":        {Templates: []Template{evening()}, Bindings: map[string]string{"prev": "Evening"}},
	}
	for name, doc := range cases {
		if err := doc.Validate(); err == nil {
			t.Errorf("%s: expected a validation error", name)
		}
	}
	ok := Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: " evening ", KeyThumbsDown: ""}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid document refused: %v", err)
	}
	if ok.Bindings[KeyThumbsUp] != "evening" {
		t.Fatalf("binding name must be trimmed, got %q", ok.Bindings[KeyThumbsUp])
	}
	if _, still := ok.Bindings[KeyThumbsDown]; still {
		t.Fatal("an empty binding must be dropped")
	}
}

// TestToggleFormsWhenIdle: no live group and an idle main speaker -> form,
// then bring the last station back so the press ends in music.
func TestToggleFormsWhenIdle(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{}, idle: true}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeFormed {
		t.Fatalf("outcome %s", got)
	}
	want := []string{"zone:AAAA", "idle:AAAA", "form:Evening", "play:AAAA"}
	if got := f.list(); !equalCalls(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
}

// TestToggleFormsWithoutResumeWhenPlaying: a main speaker already playing
// keeps its music; the press only forms the group.
func TestToggleFormsWithoutResumeWhenPlaying(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{}, idle: false}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeFormed {
		t.Fatalf("outcome %s", got)
	}
	want := []string{"zone:AAAA", "idle:AAAA", "form:Evening"}
	if got := f.list(); !equalCalls(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
}

// TestToggleDissolvesWhenLive: the template's group is live -> dissolve, no
// form, no resume. A superset zone (an extra member) still counts as live,
// and members match by address when the firmware id differs from the
// template's (two-chip chassis).
func TestToggleDissolvesWhenLive(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{
		"AAAA": {Master: "AAAA", Members: []Member{
			{DeviceID: "BBBB", IP: "192.0.2.11"},
			{DeviceID: "FIRMWARE-ID", IP: "192.0.2.12"},
			{DeviceID: "EEEE", IP: "192.0.2.30"},
		}},
	}, idle: true}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeDissolved {
		t.Fatalf("outcome %s", got)
	}
	want := []string{"zone:AAAA", "dissolve:AAAA"}
	if got := f.list(); !equalCalls(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
}

// TestToggleMasterKnownUnderFirmwareID: the live zone names the main speaker
// by its firmware id while the template carries the discovery MAC; SelfID
// bridges the two, so the press dissolves instead of re-forming forever.
func TestToggleMasterKnownUnderFirmwareID(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{
		"AAAA": {Master: "SCM-AAAA", SelfID: "SCM-AAAA", Members: []Member{
			{DeviceID: "BBBB", IP: "192.0.2.11"}, {DeviceID: "CCCC", IP: "192.0.2.12"},
		}},
	}}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeDissolved {
		t.Fatalf("outcome %s", got)
	}
}

// TestToggleIncompleteGroupForms: the main speaker leads a zone that lacks a
// template member -> form (the form replaces the membership), not dissolve.
func TestToggleIncompleteGroupForms(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{
		"AAAA": {Master: "AAAA", Members: []Member{{DeviceID: "BBBB", IP: "192.0.2.11"}}},
	}, idle: false}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeFormed {
		t.Fatalf("outcome %s", got)
	}
	want := []string{"zone:AAAA", "idle:AAAA", "form:Evening"}
	if got := f.list(); !equalCalls(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
}

// A template with a speaker that was offline when the key formed it: the form
// succeeds with the rest, and the next press must dissolve that group instead
// of forming it again for as long as the speaker stays away (2026-10-27, an
// "all speakers" group with one switched off).
func TestToggleDissolvesAGroupFormedWithoutAnOfflineMember(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{}, idle: false}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeFormed {
		t.Fatalf("first press: outcome %s", got)
	}
	// The form wired only the member that answered.
	f.mu.Lock()
	f.zones["AAAA"] = LiveZone{Master: "AAAA", Members: []Member{{DeviceID: "BBBB", IP: "192.0.2.11"}}}
	f.mu.Unlock()
	s.togMu.Lock()
	s.lastAt[KeyThumbsUp] = time.Now().Add(-toggleMinGap)
	s.togMu.Unlock()
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeDissolved {
		t.Fatalf("second press: outcome %s, want the partial group dissolved", got)
	}
	// After the dissolve the memory is gone: a hand-made partial group is
	// completed again, as before.
	f.mu.Lock()
	f.zones["AAAA"] = LiveZone{Master: "AAAA", Members: []Member{{DeviceID: "BBBB", IP: "192.0.2.11"}}}
	f.mu.Unlock()
	s.togMu.Lock()
	s.lastAt[KeyThumbsUp] = time.Now().Add(-toggleMinGap)
	s.togMu.Unlock()
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeFormed {
		t.Fatalf("third press: outcome %s, want a form", got)
	}
}

// templatePartlyLive pinned on its own: a follower outside the template, or no
// follower at all, is not what is left of the template's group.
func TestTemplatePartlyLive(t *testing.T) {
	tpl := evening()
	if !templatePartlyLive(tpl, LiveZone{Master: "AAAA", Members: []Member{{DeviceID: "CCCC"}}}) {
		t.Fatal("a subset of the template must match")
	}
	if templatePartlyLive(tpl, LiveZone{Master: "AAAA"}) {
		t.Fatal("a zone without followers must not match")
	}
	if templatePartlyLive(tpl, LiveZone{Master: "AAAA", Members: []Member{{DeviceID: "BBBB"}, {DeviceID: "EEEE"}}}) {
		t.Fatal("a follower outside the template must not match")
	}
	if templatePartlyLive(tpl, LiveZone{Master: "ZZZZ", Members: []Member{{DeviceID: "BBBB"}}}) {
		t.Fatal("a zone led by another speaker must not match")
	}
}

// TestToggleSwitchesFromOtherTemplate: the other key's template is live on a
// different main speaker -> dissolve it there, then form this one.
func TestToggleSwitchesFromOtherTemplate(t *testing.T) {
	s := newStore(t, Document{
		Templates: []Template{evening(), party()},
		Bindings:  map[string]string{KeyThumbsUp: "Evening", KeyThumbsDown: "Party"},
	})
	f := &fakeMaster{zones: map[string]LiveZone{
		"DDDD": {Master: "DDDD", Members: []Member{{DeviceID: "AAAA", IP: "192.0.2.10"}}},
	}, idle: true}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeSwitched {
		t.Fatalf("outcome %s", got)
	}
	want := []string{"zone:AAAA", "zone:DDDD", "dissolve:DDDD", "idle:AAAA", "form:Evening", "play:AAAA"}
	if got := f.list(); !equalCalls(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
}

// TestToggleUnboundAndBusyAndRateLimit: an unbound key does nothing; a press
// while the previous one runs is ignored; a press inside the 3 s gap is
// ignored too.
func TestToggleUnboundAndBusyAndRateLimit(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{}, idle: false, block: make(chan struct{})}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsDown); got != OutcomeUnbound {
		t.Fatalf("unbound key: outcome %s", got)
	}
	done := make(chan Outcome, 1)
	go func() { done <- s.Toggle(context.Background(), KeyThumbsUp) }()
	// Wait until the first press is inside Form.
	deadline := time.Now().Add(2 * time.Second)
	for {
		calls := f.list()
		if len(calls) > 0 && calls[len(calls)-1] == "form:Evening" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("first press never reached Form")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeBusy {
		t.Fatalf("second press while in flight: outcome %s", got)
	}
	close(f.block)
	if got := <-done; got != OutcomeFormed {
		t.Fatalf("first press: outcome %s", got)
	}
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeRateLimit {
		t.Fatalf("press inside the gap: outcome %s", got)
	}
	// Turn the clock back on the stamp and the key acts again.
	s.togMu.Lock()
	s.lastAt[KeyThumbsUp] = time.Now().Add(-toggleMinGap)
	s.togMu.Unlock()
	f.block = nil
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeFormed {
		t.Fatalf("press after the gap: outcome %s", got)
	}
}

// TestToggleFailureIsRecorded: a failed form lands in the debug snapshot and
// does not leave the key marked in flight.
func TestToggleFailureIsRecorded(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{}, idle: false, formErr: errors.New("setZone: boom")}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeFailed {
		t.Fatalf("outcome %s", got)
	}
	snap := s.Snapshot().(map[string]any)
	le, ok := snap["last_error"].(Action)
	if !ok || le.Outcome != OutcomeFailed || le.Error == "" {
		t.Fatalf("last_error not recorded: %+v", snap["last_error"])
	}
	s.togMu.Lock()
	inFlight := s.inFlight[KeyThumbsUp]
	s.togMu.Unlock()
	if inFlight {
		t.Fatal("key left in flight after a failure")
	}
}

// TestTemplateLiveMatching pins the matching rules on their own.
func TestTemplateLiveMatching(t *testing.T) {
	tpl := evening()
	if templateLive(tpl, LiveZone{}) {
		t.Fatal("standalone must not match")
	}
	if templateLive(tpl, LiveZone{Master: "ZZZZ", Members: []Member{{DeviceID: "BBBB"}, {DeviceID: "CCCC"}}}) {
		t.Fatal("a zone led by another speaker must not match")
	}
	if !templateLive(tpl, LiveZone{Master: "aaaa", Members: []Member{{DeviceID: "bbbb"}, {DeviceID: "cccc"}}}) {
		t.Fatal("ids must match case-insensitively")
	}
}

// A PERMANENT template is stored and joins on the next play, so the room stays
// quiet after the press. That is the feature working, and it used to be logged
// as "formed", which is indistinguishable from a group that really did wire up.
// A report of "forming over the key does nothing" cannot be answered from a
// bundle that cannot tell those two apart (Christopher Stark, 2026-09-15).
func TestADeferredPermanentGroupIsNotReportedAsFormed(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{}, idle: true, deferred: true}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeDeferred {
		t.Fatalf("outcome = %q, want %q", got, OutcomeDeferred)
	}
	snap, _ := s.Snapshot().(map[string]any)
	la, _ := snap["last_action"].(Action)
	if la.Outcome != OutcomeDeferred {
		t.Errorf("debug section says %q, want %q", la.Outcome, OutcomeDeferred)
	}
}

// The key sits on the main speaker itself and its own Bose web server stalls
// (2026-10-27): the zone read over loopback fails. The press used to be
// refused; it now goes by the key's last press, forming when it did not form
// this template last and dissolving when it did.
func TestToggleOnTheMainSpeakerSurvivesAnUnreadableZone(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{}, idle: false, self: true,
		zoneErr: errors.New(`http 502: Get "http://127.0.0.1:8090/getZone": context deadline exceeded`)}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeFormed {
		t.Fatalf("first press: outcome %s, want formed", got)
	}
	s.togMu.Lock()
	s.lastAt[KeyThumbsUp] = time.Now().Add(-toggleMinGap)
	s.togMu.Unlock()
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeDissolved {
		t.Fatalf("second press: outcome %s, want dissolved", got)
	}
}

// A main speaker on the LAN whose zone cannot be read still refuses the press,
// and the refusal carries the kind the app explains it by.
func TestToggleRemoteUnreadableZoneFailsWithKind(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{}, zoneErr: errors.New("http 502: boom")}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeFailed {
		t.Fatalf("outcome %s", got)
	}
	le, ok := s.LastError()
	if !ok || le.Kind != KindMasterUnresponsive {
		t.Fatalf("last error %+v, want kind %s", le, KindMasterUnresponsive)
	}
	if le.Error != "read the main speaker's group: http 502: boom" {
		t.Fatalf("reason text changed: %q", le.Error)
	}
}

func TestErrorKind(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{nil, ""},
		{withKind(KindMemberUnresolved, errors.New("member Bad: moved")), KindMemberUnresolved},
		{fmt.Errorf("form: %w", withKind(KindMemberUnresolved, errors.New("member Bad: moved"))), KindMemberUnresolved},
		{errors.New("form: http 502: the speaker leading the group is not answering: x"), KindMasterUnresponsive},
		{fmt.Errorf("%w: %w", errZoneRead, errors.New(`http 502: Get "http://127.0.0.1:8090/getZone": context deadline exceeded`)), KindMasterUnresponsive},
		{fmt.Errorf("%w: %w", errZoneRead, errors.New("dial tcp 192.0.2.20:17008: connect: connection refused")), KindOther},
		{fmt.Errorf("%w: %w", errZoneRead, withKind(KindMemberUnresolved, errors.New("192.0.2.20 is now another speaker"))), KindMemberUnresolved},
		{errors.New("form: setZone: boom"), KindFormRefused},
		{errors.New("dissolve: http 500"), KindDissolveFailed},
		{errors.New("no master client wired"), KindOther},
	}
	for _, tc := range cases {
		if got := errorKind(tc.err); got != tc.want {
			t.Errorf("errorKind(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

// The key formed its template, the group then ended some other way (the main
// speaker went to standby), and the next press lands while the main speaker's
// own zone cannot be read. An idle main speaker leads no group, so the press
// forms again instead of taking the stale memory for a live group.
func TestToggleUnreadableZoneOnAnIdleMainSpeakerForms(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{}, idle: true, self: true}
	s.SetClient(f)
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeFormed {
		t.Fatalf("first press: outcome %s, want formed", got)
	}
	f.mu.Lock()
	f.zoneErr = errors.New(`http 502: Get "http://127.0.0.1:8090/getZone": context deadline exceeded`)
	f.calls = nil
	f.mu.Unlock()
	s.togMu.Lock()
	s.lastAt[KeyThumbsUp] = time.Now().Add(-toggleMinGap)
	s.togMu.Unlock()
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeFormed {
		t.Fatalf("second press: outcome %s, want formed", got)
	}
	want := []string{"zone:AAAA", "idle:AAAA", "form:Evening", "play:AAAA"}
	if got := f.list(); !equalCalls(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
}

// A zone that was read and shows the template's main speaker leading nothing
// ends the key's memory of what it formed.
func TestAReadZoneWithoutTheGroupForgetsWhatTheKeyFormed(t *testing.T) {
	s := newStore(t, Document{Templates: []Template{evening()}, Bindings: map[string]string{KeyThumbsUp: "Evening"}})
	f := &fakeMaster{zones: map[string]LiveZone{}, idle: false, formErr: errors.New("setZone: boom")}
	s.SetClient(f)
	s.togMu.Lock()
	s.formedBy[KeyThumbsUp] = "Evening"
	s.togMu.Unlock()
	if got := s.Toggle(context.Background(), KeyThumbsUp); got != OutcomeFailed {
		t.Fatalf("outcome %s", got)
	}
	if s.formedLast(KeyThumbsUp, "Evening") {
		t.Fatal("the memory outlived a group the zone shows is gone")
	}
}
