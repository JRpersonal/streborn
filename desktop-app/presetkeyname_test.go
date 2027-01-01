package main

import "testing"

// The app's messages name the keys pressed twice 11 to 66, like the speaker's
// display (presets.KeyName in the agent, discussion #3042).
func TestPresetKeyName(t *testing.T) {
	want := []string{"1", "2", "3", "4", "5", "6", "11", "22", "33", "44", "55", "66"}
	for i, w := range want {
		if got := presetKeyName(i + 1); got != w {
			t.Errorf("presetKeyName(%d) = %q, want %q", i+1, got, w)
		}
	}
}
