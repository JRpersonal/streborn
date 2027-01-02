package main

import "testing"

// The app's messages name a key pressed twice by its number and the press, as
// the frontend's keyNum does (discussion #3042).
func TestPresetKeyName(t *testing.T) {
	want := []string{"1", "2", "3", "4", "5", "6", "1 (twice)", "2 (twice)", "3 (twice)", "4 (twice)", "5 (twice)", "6 (twice)"}
	for i, w := range want {
		if got := presetKeyName(i + 1); got != w {
			t.Errorf("presetKeyName(%d) = %q, want %q", i+1, got, w)
		}
	}
}
