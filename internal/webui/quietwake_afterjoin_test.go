package webui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/zones"
)

// joinedAt wakes the member for its group and joins it, and returns once the
// level from before standby is back.
func joinedAt(t *testing.T, b *joinLevelBox, want int) {
	t.Helper()
	b.wakeForGroup(t)
	b.join()
	time.Sleep(3 * time.Second)
	if lvl, writes, _ := b.now(); lvl != want {
		t.Fatalf("level %d after the join, want %d (writes %v)", lvl, want, writes)
	}
}

func wantLevel(t *testing.T, b *joinLevelBox, want int, when string) {
	t.Helper()
	if lvl, writes, _ := b.now(); lvl != want {
		t.Fatalf("%s: level %d, want %d (writes %v)", when, lvl, want, writes)
	}
}

// One step of a volume key onto the power-on level, by a key no trace names.
func TestAKeyStepOntoThePowerOnLevelAfterTheJoinStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		s.noteAwakeLevel(9)
		joinedAt(t, b, 9)
		b.set(10)
		time.Sleep(20 * time.Second)
		wantLevel(t, b, 10, "one step from 9")
	})
}

// The phone page of the main speaker moves a member to the power-on level
// right after the join, or during the hold. The member's agent has to hear of
// it as a client's level; its Bose port tells it nothing.
func TestGroupSliderOntoThePowerOnLevelStays(t *testing.T) {
	// Link-local: only a LAN address is written through its agent.
	const memberIP, mainIP = "169.254.1.20", "192.0.2.10"
	for _, tc := range []struct {
		name, body string
		held       bool
	}{
		{"the member's slider after the join", `{"ip":"169.254.1.20","value":10}`, false},
		{"the group slider after the join", `{"delta":6}`, false},
		{"the member's slider during the hold", `{"ip":"169.254.1.20","value":10}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				member, b := newJoinLevelBox(t, "")
				main := quietServer(mainIP)
				st, err := zones.Load(filepath.Join(t.TempDir(), "zones.json"))
				if err != nil {
					t.Fatal(err)
				}
				if err := st.Set(zones.Zone{Master: "DEV-MAIN", MasterIP: mainIP,
					Slaves: []zones.Member{{DeviceID: "DEV-MEMBER", IP: memberIP}}}); err != nil {
					t.Fatal(err)
				}
				main.zones = st
				withSpeakers(main, map[string]boxapi.Zone{mainIP: {Master: "DEV-MAIN",
					Members: []boxapi.ZoneMember{{DeviceID: "DEV-MEMBER", IP: memberIP}}}}, map[string]string{mainIP: "DEV-MAIN"})
				main.cachedPeersFn = func() []PeerLink { return []PeerLink{{URL: "http://" + memberIP + ":8888/"}} }
				main.peerVolumeHTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
					rec := httptest.NewRecorder()
					member.handleBoxVolume(rec, r)
					return rec.Result(), nil
				})}
				main.ownLevelSetFn = func(context.Context, int) error { return nil }
				main.writeBosePortFn = func(_ context.Context, _ string, v int) error { b.set(v); return nil }
				main.noteGroupStep(map[string]int{mainIP: 4, memberIP: 4}, false)

				slide := func() {
					main.noteGroupStep(nil, true) // the levels are fresh
					rec := httptest.NewRecorder()
					main.zoneVolumeSet(rec, httptest.NewRequest(http.MethodPost, "/api/box/zone/volume", strings.NewReader(tc.body)))
					if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"failed":null`) {
						t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
					}
				}
				if tc.held {
					b.wakeForGroup(t)
					slide()
					b.join()
				} else {
					joinedAt(t, b, 4)
					slide()
				}
				time.Sleep(20 * time.Second)
				wantLevel(t, b, 10, "after the slider")
			})
		})
	}
}

// A speaker without STR is written on its Bose port right away.
func TestGroupSliderWritesASpeakerWithoutSTRDirectly(t *testing.T) {
	s := quietServer("192.0.2.10")
	s.peerVolumeHTTP = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		t.Error("asked for an agent on a speaker that is not known to run one")
		return nil, io.EOF
	})}
	got := 0
	s.writeBosePortFn = func(_ context.Context, _ string, v int) error { got = v; return nil }
	if took, err := s.writeGroupSlider(context.Background(), zoneMemberVolume{IP: "192.0.2.30"}, 12); err != nil || took != 12 || got != 12 {
		t.Fatalf("took %d, wrote %d, err %v", took, got, err)
	}
}

// Without a zone join nothing makes the firmware set its power-on level again:
// a stereo half's level is left when the hold runs out, and nothing watches it.
func TestAHoldWithoutAJoinLeavesThePowerOnLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, b := newJoinLevelBox(t, "")
		b.wakeForGroup(t)
		b.set(10) // the partner of the pair was set to 10
		time.Sleep(25 * time.Second)
		wantLevel(t, b, 10, "after the hold ran out")
	})
	synctest.Test(t, func(t *testing.T) {
		_, b := newJoinLevelBox(t, "")
		b.wakeForGroup(t)
		time.Sleep(25 * time.Second)
		wantLevel(t, b, 4, "after the hold ran out")
		b.set(10)
		time.Sleep(5 * time.Second)
		wantLevel(t, b, 10, "set after the hold ran out")
	})
}

func (b *joinLevelBox) power(on bool, level int) {
	if on {
		b.powerOnTo("LOCAL_INTERNET_RADIO", level)
		return
	}
	b.mu.Lock()
	b.awake = false
	b.mu.Unlock()
	b.loop <- func() { b.s.NoteBoxSourceChanged("INVALID_SOURCE", "STANDBY") }
}

// powerOnTo switches the speaker on into source; the firmware sets level a
// moment later, a negative one leaves the level that is in it.
func (b *joinLevelBox) powerOnTo(source string, level int) {
	b.mu.Lock()
	b.awake = true
	b.mu.Unlock()
	b.loop <- func() { b.s.NoteBoxSourceChanged("STANDBY", source) }
	time.Sleep(400 * time.Millisecond)
	if level >= 0 {
		b.set(level)
	}
}

// Switched off and on again during the hold: the speaker is its user's again.
func TestSwitchingOffEndsTheHold(t *testing.T) {
	for _, tc := range []struct {
		name, maxVol, startVol string
		powerOn, want          int
	}{
		{"with a volume ceiling", "5", "", 10, 5},
		{"without one", "", "", 10, 10},
		{"with a start volume", "", "20", 10, 20},
		{"a speaker that comes up at the mute", "", "", -1, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := newJoinLevelBox(t, tc.maxVol)
				if tc.startVol != "" {
					writeStartVolume(t, s, tc.startVol)
				}
				b.wakeForGroup(t)
				_, before, _ := b.now()
				b.power(false, 0)
				time.Sleep(2 * time.Second)
				if s.quietWakeActive() {
					t.Fatal("the hold survived the standby")
				}
				if _, writes, _ := b.now(); len(writes) != len(before) {
					t.Fatalf("wrote %v into a sleeping speaker", writes[len(before):])
				}
				b.power(true, tc.powerOn)
				time.Sleep(2 * time.Second)
				wantLevel(t, b, tc.want, "2 s after the power-on")
				time.Sleep(25 * time.Second)
				wantLevel(t, b, tc.want, "after the old hold's deadline")
			})
		})
	}
}

// Switched off while the wake still watches for the firmware's resume, before
// the hold is armed.
func TestSwitchingOffBeforeTheHoldIsArmedLeavesNoHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		read := s.quietWakeNowPlayingFn
		var once sync.Once
		s.quietWakeNowPlayingFn = func(ctx context.Context, host string) nowPlayingSnapshot {
			s.groupWake.mu.Lock()
			over := s.groupWake.phaseOver
			s.groupWake.mu.Unlock()
			if over {
				once.Do(func() { b.power(false, 0); time.Sleep(50 * time.Millisecond) })
			}
			return read(ctx, host)
		}
		if err := s.quietWakeFor(context.Background(), true, time.Time{}); err != nil {
			t.Fatal(err)
		}
		if s.quietWakeActive() {
			t.Fatal("a hold was armed on a speaker that is off")
		}
	})
}

// The turn-down's mute is still queued behind the release when the watch
// starts: it must not end it, or the ceiling catches the next 10 and leaves 5.
func TestAQueuedMuteDoesNotEndTheWatchAfterTheRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "5")
		b.wakeForGroup(t)
		b.mu.Lock()
		b.latency = 700 * time.Millisecond
		b.mu.Unlock()
		b.loop <- func() { s.NoteBoxZoneState(groupWakeMaster) }
		b.set(0)
		b.set(10)
		time.Sleep(20 * time.Second)
		lvl, writes, _ := b.now()
		if lvl != 4 {
			t.Fatalf("level %d, want 4 (writes %v)", lvl, writes)
		}
	})
}

// A key that moves the level while the wake still watches for the firmware's
// resume is a person's, one in the wake phase cannot be told from the firmware.
func TestStepsDuringTheResumeWatchCount(t *testing.T) {
	var q quietWakeState
	q.begin()
	q.beginMuting()
	q.noteLevel(10, false)
	q.noteLevel(12, false)
	if q.levelAskedFor() {
		t.Fatal("a level of the wake phase counted as asked for")
	}
	q.endMuting()
	q.noteLevel(10, false)
	if q.levelAskedFor() {
		t.Fatal("the power-on level counted as asked for")
	}
	q.noteLevel(2, false)
	if !q.levelAskedFor() {
		t.Fatal("a step during the resume watch did not count")
	}
}

// What a hold left behind when the speaker was switched off never reaches a
// later power-on whose level is somebody else's: an alarm or the TV, hours
// later or while the group episode still runs.
func TestAnOldHoldLeavesALaterPowerOnAlone(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		after        time.Duration
		alarm, clip  bool
	}{
		{"an alarm nine hours later", "LOCAL_INTERNET_RADIO", 9 * time.Hour, true, false},
		{"an alarm seconds later", "LOCAL_INTERNET_RADIO", 5 * time.Second, true, false},
		{"the TV nine hours later", "PRODUCT", 9 * time.Hour, false, false},
		{"the TV seconds later", "PRODUCT", 5 * time.Second, false, false},
		{"an announcement seconds later", "LOCAL_INTERNET_RADIO", 5 * time.Second, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := newJoinLevelBox(t, "")
				writeStartVolume(t, s, "20")
				b.wakeForGroup(t)
				b.power(false, 0)
				time.Sleep(tc.after)
				if tc.alarm {
					s.ring.mu.Lock()
					s.ring.active, s.ring.since = true, time.Now()
					s.ring.mu.Unlock()
				}
				if tc.clip {
					s.clipKick.mu.Lock()
					s.clipKick.woken = 1
					s.clipKick.mu.Unlock()
				}
				b.powerOnTo(tc.source, 35)
				time.Sleep(20 * time.Second)
				wantLevel(t, b, 35, "after the power-on")
			})
		})
	}
}

// The mute STR left in a speaker that was switched off during the hold is
// taken back at the next power-on, however late, and only once.
func TestAMuteLeftBehindIsTakenBackAtTheNextPowerOn(t *testing.T) {
	for _, tc := range []struct {
		name    string
		between func(t *testing.T, s *Server, b *joinLevelBox)
		want    int
	}{
		{"nine hours later", func(*testing.T, *Server, *joinLevelBox) {}, 4},
		{"after a power-on too short for the look", func(_ *testing.T, _ *Server, b *joinLevelBox) {
			b.power(true, -1)
			b.power(false, 0)
			time.Sleep(time.Minute)
		}, 4},
		{"after an announcement put the 0 back", func(_ *testing.T, s *Server, b *joinLevelBox) {
			clip := func(n int) {
				s.clipKick.mu.Lock()
				s.clipKick.woken = n
				s.clipKick.mu.Unlock()
			}
			clip(1)
			b.powerOnTo("UPNP", 15)
			time.Sleep(5 * time.Second)
			b.set(0)
			b.power(false, 0)
			time.Sleep(time.Second)
			clip(0)
		}, 4},
		{"an alarm that leaves the level alone", func(_ *testing.T, s *Server, _ *joinLevelBox) {
			s.ring.mu.Lock()
			s.ring.active, s.ring.since = true, time.Now()
			s.ring.mu.Unlock()
		}, 4},
		{"an alarm with a level sets it itself", func(_ *testing.T, s *Server, _ *joinLevelBox) {
			s.ring.mu.Lock()
			s.ring.active, s.ring.since = true, time.Now()
			s.ring.alarm.Volume = 30
			s.ring.mu.Unlock()
		}, 0}, // its own write is not simulated: the look must stay out of it
		{"after an announcement the look ran into", func(t *testing.T, s *Server, b *joinLevelBox) {
			clip := func(n int) {
				s.clipKick.mu.Lock()
				s.clipKick.woken = n
				s.clipKick.mu.Unlock()
			}
			clip(1)
			b.powerOnTo("UPNP", -1)
			time.Sleep(2 * time.Second)
			wantLevel(t, b, 4, "while the announcement without a level plays")
			b.set(15)
			time.Sleep(3 * time.Second)
			b.set(0) // the level it read before the clip
			b.power(false, 0)
			time.Sleep(time.Second)
			clip(0)
		}, 4},
		{"a client set 0 meanwhile", func(t *testing.T, s *Server, b *joinLevelBox) { putBoxVolume(t, s, 0) }, 0},
		{"a person turned it down to 0 on an earlier power-on", func(_ *testing.T, _ *Server, b *joinLevelBox) {
			b.power(true, 10)
			time.Sleep(5 * time.Second)
			b.set(0)
			b.power(false, 0)
			time.Sleep(time.Minute)
		}, 0},
		{"a volume key after the power-on", func(_ *testing.T, s *Server, b *joinLevelBox) {
			go func() {
				time.Sleep(500 * time.Millisecond)
				s.NoteBoxVolumeKey("VOLUME_DOWN", false, true, time.Now())
			}()
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := newJoinLevelBox(t, "")
				b.wakeForGroup(t)
				b.power(false, 0)
				time.Sleep(9 * time.Hour)
				tc.between(t, s, b)
				b.power(true, -1)
				time.Sleep(10 * time.Second)
				wantLevel(t, b, tc.want, "after the power-on")
			})
		})
	}
}

// Switched off and on again before the wake returned: the look comes after it.
func TestSwitchedOffAndOnAgainDuringTheWakeIsNotLeftMuted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		read := s.quietWakeNowPlayingFn
		var once sync.Once
		s.quietWakeNowPlayingFn = func(ctx context.Context, host string) nowPlayingSnapshot {
			s.groupWake.mu.Lock()
			over := s.groupWake.phaseOver
			s.groupWake.mu.Unlock()
			if over {
				once.Do(func() { b.power(false, 0); time.Sleep(50 * time.Millisecond); b.power(true, -1) })
			}
			return read(ctx, host)
		}
		if err := s.quietWakeFor(context.Background(), true, time.Time{}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second)
		wantLevel(t, b, 4, "after the wake")
	})
}

// Measured on a SoundTouch 10: around the join a read and a write take about a
// second each. Every level seen before the zone frame is known from the frames,
// so the level goes out at once.
func TestTheJoinReleaseWritesWithoutReadingFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, b := newJoinLevelBox(t, "5")
		b.wakeForGroup(t)
		b.join()
		time.Sleep(800 * time.Millisecond) // one call
		wantLevel(t, b, 4, "one call after the join")
		time.Sleep(20 * time.Second)
		wantLevel(t, b, 4, "in the end")
	})
}

// A write that runs into its deadline is made once more: nothing else would
// bring a muted speaker back.
func TestTheJoinReleaseWritesAgainAfterATimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		b.wakeForGroup(t)
		write, failed := s.ownLevelSetFn, false
		s.ownLevelSetFn = func(ctx context.Context, v int) error {
			if !failed {
				failed = true
				<-ctx.Done()
				return ctx.Err()
			}
			return write(ctx, v)
		}
		b.loop <- func() { s.NoteBoxZoneState(groupWakeMaster) }
		time.Sleep(20 * time.Second)
		wantLevel(t, b, 4, "after the join")
	})
}

// A client's level that arrives while the join's write is still running wins,
// whichever of the two writes lands last, and the queued power-on level does
// not bring the old one back.
func TestAClientLevelDuringTheJoinWriteStays(t *testing.T) {
	for name, tc := range map[string]struct {
		startVol string
		sets     []int
		client   time.Duration // how long the client's own write takes
	}{
		"lands before STR's":     {"", []int{12}, 50 * time.Millisecond},
		"lands after STR's":      {"", []int{12}, 700 * time.Millisecond},
		"with a start volume":    {"20", []int{12}, 50 * time.Millisecond},
		"and once more after it": {"", []int{12, 14}, 50 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := newJoinLevelBox(t, "")
				if tc.startVol != "" {
					writeStartVolume(t, s, tc.startVol)
				}
				b.wakeForGroup(t)
				b.join()
				for i, v := range tc.sets {
					// The second one falls into the write that puts the first back.
					time.Sleep([]time.Duration{300 * time.Millisecond, 1500 * time.Millisecond}[i])
					s.newPlayLevel.noteClientLevel(v)
					s.noteOwnVolumeWrite(v)
					go func() {
						time.Sleep(tc.client)
						b.set(v)
					}()
				}
				time.Sleep(20 * time.Second)
				wantLevel(t, b, tc.sets[len(tc.sets)-1], "after the join")
			})
		})
	}
}

// The write landed and only its answer timed out: the watch runs all the same.
func TestAJoinWriteWhoseAnswerTimesOutIsWatched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		b.wakeForGroup(t)
		write, failed := s.ownLevelSetFn, false
		s.ownLevelSetFn = func(ctx context.Context, v int) error {
			if !failed {
				failed = true
				b.set(v)
				<-ctx.Done()
				return ctx.Err()
			}
			return write(ctx, v)
		}
		b.loop <- func() { s.NoteBoxZoneState(groupWakeMaster) }
		time.Sleep(6 * time.Second)
		b.set(10)
		time.Sleep(10 * time.Second)
		wantLevel(t, b, 4, "after a late power-on level")
	})
}
