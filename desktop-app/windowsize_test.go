package main

import (
	"os"
	"path/filepath"
	"testing"
)

// #2287: the window opens at the size it was closed at.
func TestWindowSizeIsRememberedAcrossStarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ST Reborn", "window.json")
	if got := loadWindowState(path); got.Width != defaultWindowW || got.Height != defaultWindowH || got.Maximised {
		t.Fatalf("first start: got %+v, want the default size", got)
	}
	if err := saveWindowState(path, savedWindow{Width: 1000, Height: 700}); err != nil {
		t.Fatal(err)
	}
	if got := loadWindowState(path); got.Width != 1000 || got.Height != 700 {
		t.Fatalf("after closing at 1000x700: got %+v", got)
	}
	if err := saveWindowState(path, savedWindow{Width: 1300, Height: 800, Maximised: true}); err != nil {
		t.Fatal(err)
	}
	if got := loadWindowState(path); !got.Maximised || got.Width != 1300 {
		t.Fatalf("maximised: got %+v", got)
	}
}

func TestWindowSizeNeverBelowTheMinimumOrAbsurd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window.json")
	cases := map[string]savedWindow{
		`{"width":400,"height":300}`:   {Width: minWindowW, Height: minWindowH},
		`{"width":0,"height":0}`:       {Width: defaultWindowW, Height: defaultWindowH},
		`{"width":-5,"height":900}`:    {Width: defaultWindowW, Height: defaultWindowH},
		`{"width":99999,"height":800}`: {Width: defaultWindowW, Height: defaultWindowH},
		`not json`:                     {Width: defaultWindowW, Height: defaultWindowH},
		`{"width":1111,"height":622}`:  {Width: 1111, Height: 622},
		// #2513: a short window docked as a remote is kept, not raised to
		// the old 600 minimum on the next start.
		`{"width":1000,"height":520}`: {Width: 1000, Height: 520},
	}
	for body, want := range cases {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadWindowState(path); got != want {
			t.Errorf("%s: got %+v, want %+v", body, got, want)
		}
	}
	if got := loadWindowState(""); got.Width != defaultWindowW {
		t.Errorf("no config dir: got %+v", got)
	}
}
