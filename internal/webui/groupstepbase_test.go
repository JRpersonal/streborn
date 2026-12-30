package webui

import "testing"

// A group step within a few seconds of the last one starts from the levels
// that one wrote, because the speakers report late. A speaker set on its own in
// between has left that level: stepping from it turned the speaker back up
// (#2929).
func TestGroupStepStartsFromALevelSetSince(t *testing.T) {
	s := &Server{}
	s.noteSingleLevel("192.0.2.51", 20) // no step yet: nothing to correct
	if fresh, levels := s.groupStepLevels(); fresh || len(levels) != 0 {
		t.Fatalf("before any step: fresh=%v levels=%v", fresh, levels)
	}

	s.noteGroupStep(map[string]int{"192.0.2.50": 60, "192.0.2.51": 60}, false)
	s.noteSingleLevel("192.0.2.51", 20)
	fresh, levels := s.groupStepLevels()
	if !fresh || levels["192.0.2.50"] != 60 || levels["192.0.2.51"] != 20 {
		t.Fatalf("after a single level: fresh=%v levels=%v", fresh, levels)
	}

	// A member this step could not reach keeps its level.
	s.noteGroupStep(map[string]int{"192.0.2.50": 59}, true)
	if _, levels = s.groupStepLevels(); levels["192.0.2.50"] != 59 || levels["192.0.2.51"] != 20 {
		t.Fatalf("after the next step: %v", levels)
	}
}

// Both ways a single level reaches a speaker report it.
func TestSingleLevelWritersReportToTheGroupStep(t *testing.T) {
	for file, call := range map[string]string{
		"zonevolume.go":       "s.noteSingleLevel(m.IP, req.Value)",
		"boxsettings_http.go": "s.noteSingleLevel(s.boxHost, req.Value)",
	} {
		src, err := readSourceFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !contains(src, call) {
			t.Errorf("%s does not call %s", file, call)
		}
	}
}
