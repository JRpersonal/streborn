package webui

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/presets"
)

const swapRadio = "LOCAL_INTERNET_RADIO"

func heldSwapServer(t *testing.T, slots ...presets.Preset) (*Server, string) {
	t.Helper()
	loc := OrionStationLocation(boxurl.StreamSlot(1), "Jazz", "")
	s := newHoldTestServer(t, swapRadio, "http://127.0.0.1:8888/core02/svc-bmx-adapter-orion/prod/orion"+loc)
	s.boxPresetsSeen = true
	for _, p := range append(slots, presets.Preset{Slot: 1, Name: "Jazz", Type: "radio", StreamURL: "http://radio.example/jazz", Codec: "AAC"}) {
		if err := s.presets.SetSlot(p); err != nil {
			t.Fatal(err)
		}
	}
	return s, loc
}

func TestSwapHeldKeys(t *testing.T) {
	rock := presets.Preset{Slot: 3, Name: "Rock", Type: "radio", StreamURL: "http://radio.example/rock"}
	for _, full := range []bool{true, false} {
		var slots []presets.Preset
		if full {
			slots = append(slots, rock)
		}
		s, loc := heldSwapServer(t, slots...)
		var cleared []int
		s.heldRefusalClearFn = func(slot int) { cleared = append(cleared, slot) }
		held, _ := s.presets.Get(1)
		saved, err := s.SwapHeldKeys(context.Background(), 3, held, swapRadio, loc)
		if err != nil || saved.Name != "Jazz" || saved.SwappedWith != 1 || (saved.SwappedName == "Rock") != full {
			t.Fatalf("full %v: saved %+v, err %v", full, saved, err)
		}
		if p, _ := s.presets.Get(3); p.Name != "Jazz" || p.Codec != "AAC" {
			t.Errorf("key 3 = %+v", p)
		}
		if p, have := s.presets.Get(1); have != full || (full && p.Name != "Rock") {
			t.Errorf("full %v: key 1 = %+v", full, p)
		}
		if !reflect.DeepEqual(cleared, []int{3, 1}) {
			t.Errorf("refusals cleared for %v, want both keys", cleared)
		}
		// What plays still names key 1.
		if n := s.PlayingKeyAfterMoves(loc); n != 3 {
			t.Errorf("full %v: it plays from key %d, want 3", full, n)
		}
		// A second call for the same hold finds another station there.
		if _, err := s.SwapHeldKeys(context.Background(), 3, held, swapRadio, loc); err == nil {
			t.Error("the same swap must not run twice")
		}
	}
}

func TestSwapHeldKeysRefusesWhatNoLongerFits(t *testing.T) {
	for name, change := range map[string]func(s *Server, item *string){
		"something else plays": func(s *Server, _ *string) { s.boxNowReadFn = scriptNowPlaying("AUX", "", "") },
		"another station plays": func(_ *Server, item *string) {
			*item = OrionStationLocation(boxurl.StreamSlot(1), "News", "")
		},
		"the other key changed": func(s *Server, _ *string) {
			_ = s.presets.SetSlot(presets.Preset{Slot: 1, Name: "News", Type: "radio", StreamURL: "http://radio.example/news"})
		},
		"the held key is the speaker's own": func(s *Server, _ *string) {
			s.boxPresets = []BoxPreset{{Slot: 3, Source: "AMAZON", Name: "Mix"}}
		},
		"the speaker's list is unknown": func(s *Server, _ *string) { s.boxPresetsSeen = false },
	} {
		t.Run(name, func(t *testing.T) {
			s, loc := heldSwapServer(t)
			held, _ := s.presets.Get(1)
			change(s, &loc)
			before := s.presets.All()
			_, err := s.SwapHeldKeys(context.Background(), 3, held, swapRadio, loc)
			var refusal *HoldSaveError
			if !errors.As(err, &refusal) || refusal.Code != "already-on-slot" || refusal.OtherSlot != 1 {
				t.Fatalf("err = %v, want already on key 1", err)
			}
			if !reflect.DeepEqual(before, s.presets.All()) {
				t.Fatal("a refused swap changed a key")
			}
		})
	}
}

// The key goes back only while the refused station still plays, in the native
// form, and with what the store holds at that moment.
func TestRewriteSpeakerKey(t *testing.T) {
	item := OrionStationLocation(boxurl.StreamSlot(1), "Jazz", "")
	rock := presets.Preset{Slot: 3, Name: "Rock", Type: "radio", StreamURL: "http://radio.example/rock"}
	for _, tc := range []struct {
		name, source, status, location string
		key                            presets.Preset
		noNative                       bool
		want                           string
	}{
		{"still playing", swapRadio, "PLAY_STATE", item, rock, false, "Rock"},
		{"paused", swapRadio, "STOP_STATE", item, rock, false, "Rock"},
		{"standby", "STANDBY", "", "", rock, false, ""},
		{"AUX", "AUX", "PLAY_STATE", "", rock, false, ""},
		{"Bluetooth", "BLUETOOTH", "PLAY_STATE", "", rock, false, ""},
		{"invalid source", "INVALID_SOURCE", "", item, rock, false, ""},
		{"starting", swapRadio, "BUFFERING_STATE", item, rock, false, ""},
		{"another station", swapRadio, "PLAY_STATE", OrionStationLocation(boxurl.StreamSlot(5), "News", ""), rock, false, ""},
		{"a Spotify key", swapRadio, "PLAY_STATE", item,
			presets.Preset{Slot: 3, Name: "Mix", Type: "spotify", URI: "spotify:playlist:x"}, false, ""},
		{"no native form", swapRadio, "PLAY_STATE", item, rock, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newHoldTestServer(t, "", "")
			if err := s.presets.SetSlot(tc.key); err != nil {
				t.Fatal(err)
			}
			s.boxNowReadFn = scriptNowPlaying(tc.source, tc.status, tc.location)
			s.nativePresetLocator = func(name, _, _ string) string {
				if tc.noNative {
					return ""
				}
				return "native " + name
			}
			wrote := ""
			s.addPresetNativeFn = func(_ context.Context, _ string, slot int, name, loc string) error {
				if slot != 3 || loc != "native "+name {
					t.Errorf("wrote key %d, %q", slot, loc)
				}
				wrote = name
				return nil
			}
			if did := s.RewriteSpeakerKey(3, swapRadio, item); wrote != tc.want || did != (tc.want != "") {
				t.Fatalf("wrote %q (%v), want %q", wrote, did, tc.want)
			}
		})
	}
}

// A follower's firmware refuses the write and the CLI still says OK.
func TestRewriteSpeakerKeyLeavesAGroupFollowerAlone(t *testing.T) {
	item := OrionStationLocation(boxurl.StreamSlot(1), "Jazz", "")
	for _, follower := range []bool{true, false} {
		s := newHoldTestServer(t, "", "")
		s.groupFollowerFn = func() (bool, string) { return follower, "" }
		if err := s.presets.SetSlot(presets.Preset{Slot: 3, Name: "Rock", Type: "radio", StreamURL: "http://radio.example/rock"}); err != nil {
			t.Fatal(err)
		}
		s.boxNowReadFn = scriptNowPlaying(swapRadio, "PLAY_STATE", item)
		s.nativePresetLocator = func(name, _, _ string) string { return name }
		wrote := false
		s.addPresetNativeFn = func(context.Context, string, int, string, string) error { wrote = true; return nil }
		if did := s.RewriteSpeakerKey(3, swapRadio, item); did == follower || wrote == follower {
			t.Errorf("follower %v: reported %v, wrote %v", follower, did, wrote)
		}
	}
}

func TestRewriteSpeakerKeyWritesTheNewestSave(t *testing.T) {
	item := OrionStationLocation(boxurl.StreamSlot(1), "Jazz", "")
	s := newHoldTestServer(t, "", "")
	set := func(name string) {
		if err := s.presets.SetSlot(presets.Preset{Slot: 3, Name: name, Type: "radio", StreamURL: "http://radio.example/" + name}); err != nil {
			t.Fatal(err)
		}
	}
	set("Rock")
	now := scriptNowPlaying(swapRadio, "PLAY_STATE", item)
	s.boxNowReadFn = func(ctx context.Context) (*boxapi.NowPlaying, error) {
		set("News") // saved in the app while the speaker answers
		return now(ctx)
	}
	s.nativePresetLocator = func(name, _, _ string) string { return name }
	wrote := ""
	s.addPresetNativeFn = func(_ context.Context, _ string, _ int, name, _ string) error { wrote = name; return nil }
	if !s.RewriteSpeakerKey(3, swapRadio, item) || wrote != "News" {
		t.Fatalf("wrote %q, want the newer save", wrote)
	}
}
