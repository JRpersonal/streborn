package webui

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/upnp"
	"github.com/JRpersonal/streborn/internal/zones"
)

const (
	clipLeaderIP = "192.0.2.1"
	clipMemberIP = "192.0.2.2"
)

// permanentPair is a main speaker and the one member of its permanent group,
// in fake time. The main speaker's firmware starts its last station when it
// leaves standby, reports it like a key press and sends the play edge, and a
// /setZone switches it on.
type permanentPair struct {
	*announceBox
	s       *Server
	playing bool // the edge tracker of boxws

	mu     sync.Mutex
	member nowPlayingSnapshot
	// onMemberWake runs when the member has woken.
	onMemberWake func()
	wakes, zones int
	// activity is the speaker's last userActivityUpdate. It sends one for a
	// key and for a volume STR writes.
	activity time.Time
	// level is the member's volume: 0 from its quiet wake until levelBack.
	level      int
	levelBack  time.Duration
	zoneMaster string
}

func newPermanentPair(t *testing.T, leader nowPlayingSnapshot) *permanentPair {
	t.Helper()
	zs, err := zones.Load(filepath.Join(t.TempDir(), "zone.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := zs.Set(zones.Zone{Master: "MASTER01", MasterIP: clipLeaderIP, Permanent: true,
		Slaves: []zones.Member{{DeviceID: "KITCHEN", IP: clipMemberIP}}}); err != nil {
		t.Fatal(err)
	}
	p := &permanentPair{
		announceBox: &announceBox{volume: 30, clipHangs: true, np: leader},
		member:      nowPlayingSnapshot{Source: "STANDBY"},
		activity:    time.Now().Add(-time.Hour),
		level:       25, levelBack: quietWakeRestoreAfter,
	}
	timing := productionAnnounceTiming
	timing.unknownWait = 8 * time.Second // the logged clip
	box := p.handler()
	p.s = &Server{
		announceTiming: &timing,
		logger:         slog.New(slog.DiscardHandler),
		queue:          newPlayQueue(),
		zones:          zs,
		mirrorKick:     make(chan struct{}, 1),
		// No socket: the bubble's clock only moves while nothing waits for one.
		renderer: &upnp.Renderer{ControlURL: "http://192.0.2.1/", Client: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			box(rec, r)
			p.edge()
			return rec.Result(), nil
		})}},
		boxNowReadFn: func(ctx context.Context) (*boxapi.NowPlaying, error) {
			np, err := p.read(ctx)
			time.Sleep(60 * time.Millisecond) // the answer is on its way
			return np, err
		},
		nativeStopFn:     func(ctx context.Context) bool { ok := p.stopKey(ctx); p.edge(); return ok },
		nativeResumeFn:   p.playKey,
		selectFn:         p.selectItem,
		announceVolumeFn: p.readVolume,
		announceSetVolumeFn: func(ctx context.Context, v int) error {
			time.AfterFunc(150*time.Millisecond, p.noteActivity)
			return p.setVolume(ctx, v)
		},
		userActivityFn: func() time.Time {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.activity
		},
		announceWakeFn:  func(context.Context) error { time.Sleep(2700 * time.Millisecond); p.powerOn(); return nil },
		announcePowerFn: func(context.Context) error { p.set(nowPlayingSnapshot{Source: "STANDBY"}); return nil },
		ownSelectionFn:  func(int) bool { return false },
		rejoinReadNowPlayingFn: func(ctx context.Context, ip string) nowPlayingSnapshot {
			if ip == clipMemberIP {
				p.mu.Lock()
				defer p.mu.Unlock()
				return p.member
			}
			return p.now(ctx)
		},
		rejoinReadZoneMasterFn: func(context.Context, string) string {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.zoneMaster
		},
		rejoinWakeMemberFn: func(context.Context, string, *slog.Logger) {
			p.mu.Lock()
			p.wakes++
			p.mu.Unlock()
			time.Sleep(14700 * time.Millisecond)
			setLevel := func(v int) { p.mu.Lock(); p.level = v; p.mu.Unlock() }
			setLevel(0)
			time.AfterFunc(p.levelBack, func() { setLevel(25) })
			p.setMember(nowPlayingSnapshot{Source: "INVALID_SOURCE"})
			if p.onMemberWake != nil {
				p.onMemberWake()
			}
		},
		rejoinLiveZoneFn: func(context.Context, string) (boxapi.Zone, error) {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.zones == 0 {
				return boxapi.Zone{}, nil
			}
			return boxapi.Zone{Master: "MASTER01", Members: []boxapi.ZoneMember{{DeviceID: "KITCHEN"}}}, nil
		},
		rejoinSetZoneFn: func(context.Context, string, boxapi.ZoneMember, []boxapi.ZoneMember) error {
			p.mu.Lock()
			p.zones++
			p.zoneMaster = "MASTER01"
			p.mu.Unlock()
			if p.now(context.Background()).Source == "STANDBY" {
				p.powerOn()
			}
			return nil
		},
		readMemberVolumeFn: func(context.Context, string) (boxapi.Volume, error) {
			p.mu.Lock()
			defer p.mu.Unlock()
			return boxapi.Volume{Target: p.level, Actual: p.level}, nil
		},
		sleepStandbyFn: func(_ context.Context, ip string) error {
			if ip != clipMemberIP {
				t.Errorf("standby sent to %s", ip)
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.level == 0 {
				t.Error("the member was switched off while still muted")
			}
			p.member = nowPlayingSnapshot{Source: "STANDBY"}
			return nil
		},
	}
	return p
}

// run runs f with the reconcile goroutine's play kicks, and ends it.
func (p *permanentPair) run(f func()) {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-p.s.mirrorKick:
				p.s.reconcileZoneOnce(true)
			case <-stop:
				return
			}
		}
	}()
	f()
	time.Sleep(2 * time.Minute)
	close(stop)
	<-done
}

func (p *permanentPair) noteActivity() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.activity = time.Now()
}

func (p *permanentPair) edge() {
	np := p.now(context.Background())
	playing := announceWasPlaying(np.PlayStatus)
	p.mu.Lock()
	started := playing && !p.playing
	p.playing = playing
	p.mu.Unlock()
	if started {
		p.s.KickDefaultGroup()
	}
}

func (p *permanentPair) set(np nowPlayingSnapshot) {
	p.announceBox.mu.Lock()
	p.np = np
	p.announceBox.mu.Unlock()
	p.edge()
}

func (p *permanentPair) setMember(np nowPlayingSnapshot) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.member = np
}

func station(location string) nowPlayingSnapshot {
	return nowPlayingSnapshot{Source: nativeRadioSource, Location: location, PlayStatus: "PLAY_STATE"}
}

func (p *permanentPair) powerOn() {
	p.s.NoteKeyPress(1)
	p.s.NoteUserPlay()
	p.set(station(nativeStationLocation()))
	p.s.kickMirrorAfterPlay() // the station's record, NoteNativeLastPlay
}

// result is what everything came to: the main speaker's source, the number of
// /setZone calls and the member's source.
func (p *permanentPair) result() (leader string, formed int, member string) {
	np := p.now(context.Background())
	p.mu.Lock()
	defer p.mu.Unlock()
	return np.Source, p.zones, p.member.Source
}

func (p *permanentPair) announce() {
	p.s.startAnnouncement(announceClip{audio: []byte("clip"), mime: "audio/mpeg", title: "Hello", volume: 20}, nil, false)
}

// The bundle of #2389: the clip was over and the main speaker off again before
// its member had woken, and the group formed then switched it on.
func TestAnnouncementOnASleepingMainSpeakerLeavesItsGroupAsleep(t *testing.T) {
	t.Parallel()
	for name, leader := range map[string]nowPlayingSnapshot{
		"asleep":           {Source: "STANDBY"},
		"awake and silent": {Source: nativeRadioSource, Location: nativeStationLocation(), PlayStatus: "STOP_STATE"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newPermanentPair(t, leader)
				p.run(p.announce)
				src, formed, member := p.result()
				if formed != 0 || member != "STANDBY" || p.wakes != 0 {
					t.Errorf("the announcement formed the group %d time(s), woke the member %d time(s), member %s", formed, p.wakes, member)
				}
				if leader.Source == "STANDBY" && src != "STANDBY" {
					t.Errorf("the main speaker ended on %s, want standby", src)
				}
			})
		})
	}
}

// What a person starts while the clip speaks forms the group, as any play does.
func TestAPlayDuringTheAnnouncementStillFormsTheGroup(t *testing.T) {
	t.Parallel()
	other := station("/station?data=other")
	for name, start := range map[string]func(p *permanentPair){
		"a play from the app": func(p *permanentPair) {
			p.s.noteRequestedPlay()
			// It waits for the box commands of the announcement. Not Lock: a
			// mutex would keep the bubble's clock from moving.
			for !p.s.boxCmdMu.TryLock() {
				time.Sleep(100 * time.Millisecond)
			}
			defer p.s.boxCmdMu.Unlock()
			p.set(other)
			p.s.kickMirrorAfterPlay()
		},
		"a preset key": func(p *permanentPair) {
			p.noteActivity()
			p.s.NoteKeyPress(3)
			p.s.NoteUserPlay()
			p.set(other) // clip to station is no play edge
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newPermanentPair(t, nowPlayingSnapshot{Source: "STANDBY"})
				p.run(func() {
					p.announce()
					time.Sleep(10 * time.Second) // awake, the clip plays
					start(p)
				})
				if src, formed, _ := p.result(); src != nativeRadioSource || formed != 1 {
					t.Errorf("main speaker on %s, group formed %d time(s), want the station and once", src, formed)
				}
			})
		})
	}
}

// The firmware's own start sends a preset frame without key activity: not a
// person, even when it comes while the clip plays.
func TestAPresetFrameWithoutAKeyIsNoPersonOnAWokenSpeaker(t *testing.T) {
	t.Parallel()
	b := &announceBox{}
	s := newAnnounceServer(t, b)
	s.ownSelectionFn = func(int) bool { return false }
	clipAt := time.Now().Add(-time.Second)
	run := announceRun{began: clipAt, clipAt: clipAt, left: nativeRadioSource}
	s.NoteKeyPress(1)
	s.NoteUserPlay()
	activity := clipAt.Add(-time.Minute)
	s.userActivityFn = func() time.Time { return activity }
	if why := s.newerPlayDuringAnnounce(run, true); why != "" {
		t.Errorf("counts as a newer play: %s", why)
	}
	activity = time.Now()
	if s.newerPlayDuringAnnounce(run, true) == "" {
		t.Error("the same frame with a key press does not count")
	}
}

// A round under way looks at the main speaker again right before the /setZone,
// and a member it woke for nothing goes back to standby.
func TestTheDefaultGroupLooksAgainBeforeItForms(t *testing.T) {
	t.Parallel()
	playing := station(nativeStationLocation())
	standby := nowPlayingSnapshot{Source: "STANDBY"}
	for _, tc := range []struct {
		name         string
		leader       nowPlayingSnapshot // once the member has woken
		member       nowPlayingSnapshot
		levelBack    time.Duration
		memberStops  bool // its own resume, stopped by its quiet wake later
		wantFormed   int
		wantMember   string
		wantCooldown bool
	}{
		{name: "still playing", leader: playing, member: nowPlayingSnapshot{Source: "INVALID_SOURCE"}, wantFormed: 1, wantMember: "INVALID_SOURCE", wantCooldown: true},
		{name: "another station", leader: station("/station?data=other"), member: nowPlayingSnapshot{Source: "INVALID_SOURCE"}, wantFormed: 1, wantMember: "INVALID_SOURCE", wantCooldown: true},
		{name: "unreadable", leader: nowPlayingSnapshot{}, member: nowPlayingSnapshot{Source: "INVALID_SOURCE"}, wantFormed: 1, wantMember: "INVALID_SOURCE", wantCooldown: true},
		{name: "switched off at the speaker", leader: standby, member: nowPlayingSnapshot{Source: "INVALID_SOURCE"}, wantMember: "STANDBY"},
		{name: "stopped", leader: nowPlayingSnapshot{Source: "UPNP", PlayStatus: "STOP_STATE"}, member: nowPlayingSnapshot{Source: "INVALID_SOURCE"}, wantMember: "STANDBY"},
		{name: "somebody plays on the member", leader: standby, member: playing, wantMember: nativeRadioSource},
		{name: "paused on the member", leader: standby, member: nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PAUSE_STATE"}, wantMember: "UPNP"},
		{name: "the member is on AUX", leader: standby, member: nowPlayingSnapshot{Source: "AUX"}, wantMember: "AUX"},
		{name: "the member is still muted", leader: standby, member: nowPlayingSnapshot{Source: "INVALID_SOURCE"}, levelBack: 40 * time.Second, wantMember: "INVALID_SOURCE"},
		{name: "the member's own resume", leader: standby, member: playing, memberStops: true, wantMember: "STANDBY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newPermanentPair(t, playing)
				if tc.levelBack > 0 {
					p.levelBack = tc.levelBack
				}
				p.onMemberWake = func() {
					p.announceBox.mu.Lock()
					p.np = tc.leader
					p.announceBox.mu.Unlock()
					p.setMember(tc.member)
					if tc.memberStops {
						time.AfterFunc(quietWakeRestoreAfter, func() {
							p.setMember(nowPlayingSnapshot{Source: nativeRadioSource, PlayStatus: "STOP_STATE"})
						})
					}
				}
				z, _ := p.s.zones.Get()
				p.s.formDefaultGroupOnPlay(z)
				p.s.defaultFormMu.Lock()
				cooldown := !p.s.lastDefaultFormAt.IsZero()
				p.s.defaultFormMu.Unlock()
				time.Sleep(time.Minute)
				_, formed, member := p.result()
				if formed != tc.wantFormed || member != tc.wantMember || cooldown != tc.wantCooldown {
					t.Errorf("formed %d, member %s, cooldown %v; want %d, %s, %v", formed, member, cooldown, tc.wantFormed, tc.wantMember, tc.wantCooldown)
				}
			})
		})
	}
}

// A newer round needs the members awake: the dropped one leaves them.
func TestANewerRoundKeepsTheWokenMembers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := newPermanentPair(t, station(nativeStationLocation()))
		p.setMember(station("/station?data=resumed"))
		p.s.putWokenMembersBack([]string{clipMemberIP})
		time.Sleep(time.Second)
		p.s.defaultFormRound.Add(1)
		p.setMember(nowPlayingSnapshot{Source: "INVALID_SOURCE"})
		time.Sleep(time.Minute)
		if _, _, member := p.result(); member != "INVALID_SOURCE" {
			t.Errorf("member on %s, the newer round's member was switched off", member)
		}
	})
}

// The rounds after a member restarted have the same gap: the main speaker can
// go to standby while the member wakes.
func TestTheMemberRestartRoundsLookAgainToo(t *testing.T) {
	t.Parallel()
	for name, live := range map[string]boxapi.Zone{
		"missing from the live group": {Master: "MASTER01", Members: []boxapi.ZoneMember{{DeviceID: "BATH"}}},
		"the group is gone":           {},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newPermanentPair(t, station(nativeStationLocation()))
				p.s.boxHost = clipLeaderIP
				p.s.rejoinLiveZoneFn = func(context.Context, string) (boxapi.Zone, error) { return live, nil }
				p.s.rejoinSelfDeviceIDFn = func(context.Context) string { return "MASTER01" }
				p.s.rejoinReadAgentUptimeFn = func(context.Context, string) int { return 30 }
				p.s.zoneDissolvedAt = time.Now()
				p.onMemberWake = func() { p.set(nowPlayingSnapshot{Source: "STANDBY"}) }
				z, _ := p.s.zones.Get()
				ctx := t.Context()
				if p.s.rejoinMissingMembers(ctx, z) || p.s.reformAfterMemberReboot(ctx, z) {
					t.Error("formed a group on a main speaker in standby")
				}
				time.Sleep(time.Minute)
				if src, formed, member := p.result(); src != "STANDBY" || formed != 0 || member != "STANDBY" {
					t.Errorf("main speaker %s, formed %d, member %s", src, formed, member)
				}
			})
		})
	}
}

// The power-on resume and the deferred one belong to a person's own wake. After
// an announcement's wake they would start the last station on a speaker that is
// back in standby.
func TestNoResumeOnAWakeForAnAnnouncement(t *testing.T) {
	t.Parallel()
	s, _ := newPlayTestServer(t)
	var out strings.Builder
	s.logger = slog.New(slog.NewTextHandler(&out, nil))
	s.setLastPlay("http://192.0.2.1:8888/stream/1", "Radio", "", "")
	s.deferred = &deferredResume{boxURL: "http://192.0.2.1:8888/stream/1", armedAt: time.Now()}
	release := s.holdGroupKickForClip(nowPlayingSnapshot{Source: "STANDBY"})
	s.ResumeLastPlay()
	s.RunDeferredResume()
	release()
	if !strings.Contains(out.String(), "wake resume: STR woke this speaker for an announcement") {
		t.Errorf("the power-on resume did not stand down: %s", out.String())
	}
	if s.deferred == nil {
		t.Error("the deferred resume was used up by the announcement's wake")
	}
	if s.wokenForClip() {
		t.Error("still held after the release")
	}
}

// Only a clip that woke the speaker keeps the first press rescue off: over
// music, or on a speaker that is on, the press was somebody's.
func TestWokenForClipSince(t *testing.T) {
	t.Parallel()
	for _, prev := range []nowPlayingSnapshot{{Source: "STANDBY"}, {Source: "INVALID_SOURCE"}, station("x")} {
		s := &Server{}
		want := prev.Source == "STANDBY"
		before := time.Now().Add(-time.Second)
		if s.WokenForClipSince(before) {
			t.Error("woken without a clip")
		}
		speaker := s.holdSpeakerForClip(t.Context())
		release := s.holdGroupKickForClip(prev)
		if s.WokenForClipSince(time.Now()) != want {
			t.Errorf("%s: during the clip, want %v", prev.Source, want)
		}
		release()
		speaker()
		if s.WokenForClipSince(before) != want || s.WokenForClipSince(time.Now().Add(time.Second)) {
			t.Errorf("%s: after the clip only a time before its end counts, want %v", prev.Source, want)
		}
	}
}

// Silence between two plays is no end of the play: the group still forms, once
// the speaker plays again, and nobody is switched off. Standby is the end at
// once, also when the speaker cannot be read after it.
func TestAGapBetweenTwoPlaysKeepsTheRound(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		first nowPlayingSnapshot
		then  nowPlayingSnapshot
		after time.Duration
		want  int
	}{
		{"a slow key", nowPlayingSnapshot{Source: "INVALID_SOURCE"}, station("/station?data=other"), 3 * time.Second, 1},
		{"unreadable, then standby", nowPlayingSnapshot{}, nowPlayingSnapshot{Source: "STANDBY"}, time.Second, 0},
		{"standby, then unreadable", nowPlayingSnapshot{Source: "STANDBY"}, nowPlayingSnapshot{}, 100 * time.Millisecond, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newPermanentPair(t, station(nativeStationLocation()))
				swap := func(np nowPlayingSnapshot) {
					p.announceBox.mu.Lock()
					p.np = np
					p.announceBox.mu.Unlock()
				}
				p.onMemberWake = func() {
					swap(tc.first)
					time.AfterFunc(tc.after, func() { swap(tc.then) })
				}
				z, _ := p.s.zones.Get()
				p.s.formDefaultGroupOnPlay(z)
				time.Sleep(time.Minute)
				if _, formed, member := p.result(); formed != tc.want || (member == "STANDBY") != (tc.want == 0) {
					t.Errorf("formed %d time(s), member %s, want %d", formed, member, tc.want)
				}
			})
		})
	}
}

// The Portable test of 2026-12-30: a key during the clip on a woken speaker.
// The station comes, 0.3 s later the speaker is back on the stopped clip, and a
// second after that on the station again; the key activity comes 0.2 s after the
// preset frame. The clip's reads hit every part of that, and the press may come
// while the clip ends and the speaker is about to go off. Going off in the
// middle ends the start, as it did there.
func TestAKeyDuringTheClipOutlastsTheTeardownFlap(t *testing.T) {
	t.Parallel()
	pressAt := []time.Duration{}
	for d := 6 * time.Second; d < 15*time.Second; d += 47 * time.Millisecond {
		pressAt = append(pressAt, d)
	}
	for _, d := range pressAt {
		synctest.Test(t, func(t *testing.T) {
			p := newPermanentPair(t, nowPlayingSnapshot{Source: "STANDBY"})
			pressed := false
			var rescueStandsDown bool
			p.run(func() {
				p.announce()
				time.Sleep(d)
				wasOff := p.now(t.Context()).Source == "STANDBY"
				at := time.Now()
				next := func(after time.Duration, np nowPlayingSnapshot) bool {
					time.Sleep(time.Until(at.Add(after)))
					if !wasOff && p.now(t.Context()).Source == "STANDBY" {
						return false
					}
					p.set(np)
					return true
				}
				on := station(nativeStationLocation())
				p.set(on)
				p.s.NoteKeyPress(1)
				p.s.NoteUserPlay()
				time.Sleep(198 * time.Millisecond)
				p.noteActivity()
				pressed = next(294*time.Millisecond, nowPlayingSnapshot{Source: "UPNP", Location: announceAudioURL, PlayStatus: "STOP_STATE"}) &&
					next(1340*time.Millisecond, on)
				rescueStandsDown = p.s.WokenForClipSince(at)
			})
			if src, _, _ := p.result(); !pressed || src != nativeRadioSource {
				t.Errorf("key %v after the announcement: the speaker ended on %s, want the station", d, src)
			}
			if rescueStandsDown {
				t.Errorf("key %v after the announcement: the first press rescue takes it for nobody's", d)
			}
		})
	}
}

// A speaker that wakes slowly sends its firmware's own preset frame only once
// the clip plays. The activity it reports for the volume STR puts back, or for a
// volume key seconds later, does not make that frame a key press.
func TestAnActivityOfItsOwnDoesNotProveALatePresetFrame(t *testing.T) {
	t.Parallel()
	// Up to the volume restore: a frame after it is no longer this case.
	restored, last := false, time.Duration(0)
	for d := 6 * time.Second; !restored; d += 47 * time.Millisecond {
		for _, volumeKey := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				p := newPermanentPair(t, nowPlayingSnapshot{Source: "STANDBY"})
				var frameAt, restoredAt time.Time
				set := p.s.announceSetVolumeFn
				p.s.announceSetVolumeFn = func(ctx context.Context, v int) error {
					if v == 30 {
						restoredAt = time.Now()
					}
					return set(ctx, v)
				}
				p.run(func() {
					p.announce()
					time.Sleep(d)
					frameAt = time.Now()
					p.s.NoteKeyPress(1)
					p.s.NoteUserPlay()
					if volumeKey {
						time.Sleep(1200 * time.Millisecond)
						p.noteActivity()
					}
				})
				if !frameAt.Before(restoredAt) {
					restored = true
					return
				}
				last = d
				if src, _, _ := p.result(); src != "STANDBY" {
					t.Errorf("preset frame at %v, volume key %v: the speaker stays on %s", d, volumeKey, src)
				}
			})
		}
	}
	if last < 10*time.Second {
		t.Errorf("only looked at frames up to %v, the clip ends later", last)
	}
}

// A preset key and then power during the clip: the level goes back into a
// sleeping speaker, which sends no frame for it, so STR has to remember it.
func TestTheLevelIsRememberedAfterAKeyAndPowerDuringTheClip(t *testing.T) {
	t.Parallel()
	b := &announceBox{volume: 20, np: nowPlayingSnapshot{Source: "STANDBY"}}
	s := newAnnounceServer(t, b)
	s.ownSelectionFn = func(int) bool { return false }
	s.noteAwakeLevel(20) // the announcement's
	began := time.Now().Add(-time.Second)
	s.NoteKeyPress(3)
	s.NoteUserPlay()
	s.restoreAfterAnnounce(t.Context(), announceRun{began: began}, station("x"), 35, false, true)
	if got := s.rememberedAwakeLevel(); got != 35 {
		t.Errorf("the next wake comes back at %d, want 35", got)
	}
}
