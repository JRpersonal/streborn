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
		`{"width":1000,"height":570}`: {Width: 1000, Height: 570},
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

func TestMaximiseOnce(t *testing.T) {
	def := savedWindow{Width: defaultWindowW, Height: defaultWindowH}
	for name, c := range map[string]struct {
		saved            savedWindow
		w, h             int
		screenW, screenH int
		want             bool
	}{
		"1080p at 150 %":             {def, 1240, 740, 1280, 720, true},
		"1080p at 125 %":             {def, 1240, 740, 1536, 864, true},
		"1366 x 768":                 {def, 1240, 688, 1366, 768, true},
		"1080p at 100 %":             {def, 1240, 740, 1920, 1080, false},
		"sized down on purpose":      {def, 1000, 568, 1280, 720, false},
		"done before":                {savedWindow{AutoMaximised: true}, 1240, 640, 1280, 720, false},
		"opens maximised by its own": {savedWindow{Maximised: true}, 1240, 640, 1280, 720, false},
	} {
		if got := maximiseOnce(c.saved, c.w, c.h, c.screenW, c.screenH, 80); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	path := filepath.Join(t.TempDir(), "window.json")
	if err := saveWindowState(path, savedWindow{Width: 1240, Height: 640, AutoMaximised: true}); err != nil {
		t.Fatal(err)
	}
	if !loadWindowState(path).AutoMaximised {
		t.Error("the app would maximise the window again after its owner made it smaller")
	}
}
