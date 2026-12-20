package main

import (
	"reflect"
	"testing"
)

// TestShareKeyPutsTheKeyOnTheChosenNumber: key 2 of the source goes onto key 5
// of the target, every other key there stays as it was.
func TestShareKeyPutsTheKeyOnTheChosenNumber(t *testing.T) {
	src := newFakeBox(t, "127.0.0.2", []Preset{radio(1, "A"), radio(2, "B")})
	dst := newKeyBox(t, "127.0.0.3", []Preset{radio(1, "X"), radio(5, "Y")})
	installProbe(t, func() bool { return true })

	a := copyApp(t)
	res, err := a.ShareKey(src.host, src.port(t), 2, dst.host, dst.port(t), 5)
	if err != nil {
		t.Fatalf("share failed: %v", err)
	}
	if !reflect.DeepEqual(res.Copied, []int{5}) || len(res.Skipped) != 0 {
		t.Errorf("result = %+v, want key 5 copied", res)
	}
	want := map[int]string{1: "X", 5: "B"}
	if got := dst.names(); !reflect.DeepEqual(got, want) {
		t.Errorf("target holds %v, want %v", got, want)
	}
	if dst.syncs != 0 {
		t.Errorf("the share re-synced all hardware keys (%d), it must touch only the chosen one", dst.syncs)
	}
}

// TestShareKeyLeavesADuplicateOut: the station already sits on key 3 of the
// target, so putting it on key 1 there is left out and named.
func TestShareKeyLeavesADuplicateOut(t *testing.T) {
	src := newFakeBox(t, "127.0.0.2", []Preset{radio(4, "A")})
	dst := newKeyBox(t, "127.0.0.3", []Preset{radio(1, "X"), radio(3, "A")})
	installProbe(t, func() bool { return true })

	a := copyApp(t)
	res, err := a.ShareKey(src.host, src.port(t), 4, dst.host, dst.port(t), 1)
	if err != nil {
		t.Fatalf("share failed: %v", err)
	}
	if len(res.Copied) != 0 || len(res.Skipped) != 1 || res.Skipped[0].Slot != 1 || res.Skipped[0].OnSlot != 3 {
		t.Errorf("result = %+v, want key 1 skipped because the station is on key 3", res)
	}
	want := map[int]string{1: "X", 3: "A"}
	if got := dst.names(); !reflect.DeepEqual(got, want) {
		t.Errorf("target holds %v, want %v (nothing changed)", got, want)
	}
}

// TestShareKeyToARowTwoKeyOfAOneRowTarget: key 8 does not exist on a speaker
// that keeps one row, and nothing is written.
func TestShareKeyToARowTwoKeyOfAOneRowTarget(t *testing.T) {
	src := newFakeBox(t, "127.0.0.2", []Preset{radio(1, "A")})
	dst := newKeyBox(t, "127.0.0.3", nil)
	installProbe(t, func() bool { return true })

	a := copyApp(t)
	res, err := a.ShareKey(src.host, src.port(t), 1, dst.host, dst.port(t), 8)
	if err != nil {
		t.Fatalf("share failed: %v", err)
	}
	if !reflect.DeepEqual(res.NotKept, []int{8}) || len(res.Copied) != 0 {
		t.Errorf("result = %+v, want key 8 not kept", res)
	}
	if len(dst.names()) != 0 {
		t.Errorf("target holds %v, want nothing written", dst.names())
	}
}

// TestPreviewKeyShareNamesEveryTarget: one preview, one step per target key,
// in the order given, and nothing written anywhere.
func TestPreviewKeyShareNamesEveryTarget(t *testing.T) {
	src := newFakeBox(t, "127.0.0.2", []Preset{radio(2, "B")})
	one := newKeyBox(t, "127.0.0.3", []Preset{radio(1, "X")})
	two := newKeyBox(t, "127.0.0.4", []Preset{radio(6, "B")})
	installProbe(t, func() bool { return true })

	a := copyApp(t)
	steps, err := a.PreviewKeyShare(src.host, src.port(t), 2, []KeyShareTarget{
		{Host: one.host, Port: one.port(t), Slot: 1},
		{Host: two.host, Port: two.port(t), Slot: 3},
		{Host: two.host, Port: two.port(t), Slot: 6},
	})
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	got := []string{}
	for _, s := range steps {
		got = append(got, s.Action)
	}
	if want := []string{"replace", "onOtherKey", "same"}; !reflect.DeepEqual(got, want) {
		t.Errorf("actions = %v, want %v (%+v)", got, want, steps)
	}
	if steps[0].Replaces != "X" || steps[1].OnSlot != 6 || steps[0].Name != "B" {
		t.Errorf("details wrong: %+v", steps)
	}
	if one.bulkPuts+one.slotPuts+two.bulkPuts+two.slotPuts != 0 {
		t.Error("the preview wrote to a speaker")
	}
}

// TestShareKeyRefusesBadArguments: same speaker, an empty source key, a key
// out of range.
func TestShareKeyRefusesBadArguments(t *testing.T) {
	if err := validateKeyShare("h", 1, "h", 2); err == nil {
		t.Error("same speaker accepted")
	}
	if err := validateKeyShare("a", 0, "b", 2); err == nil {
		t.Error("key 0 accepted")
	}
	if err := validateKeyShare("a", 1, "b", 13); err == nil {
		t.Error("key 13 accepted")
	}
	if err := validateKeyShare("a", 12, "b", 7); err != nil {
		t.Errorf("valid share refused: %v", err)
	}
	if _, ok := sharedKey([]Preset{radio(1, "A")}, 2, 3); ok {
		t.Error("an empty source key was shared")
	}
	p, ok := sharedKey([]Preset{radio(1, "A")}, 1, 9)
	if !ok || p.Slot != 9 || p.Name != "A" {
		t.Errorf("sharedKey = %+v %v, want A renumbered to 9", p, ok)
	}
}
