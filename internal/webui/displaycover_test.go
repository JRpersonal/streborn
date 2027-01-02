package webui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/JRpersonal/streborn/internal/oled"
)

func TestDisplayCoverLayoutDefaultArt(t *testing.T) {
	s := &Server{displayTrackPath: filepath.Join(t.TempDir(), "dt")}
	if got := s.displayCoverLayout(); got != "art" {
		t.Fatalf("default %q", got)
	}
	if err := s.persistCoverLayout("text"); err != nil {
		t.Fatal(err)
	}
	if got := s.displayCoverLayout(); got != "text" {
		t.Fatalf("text %q", got)
	}
}

func TestLocalArtURLPrivate(t *testing.T) {
	got := localArtURL("http://192.168.40.30/AirPlay2/ap2_1.jpg")
	if got != "http://127.0.0.1/AirPlay2/ap2_1.jpg" {
		t.Fatalf("%q", got)
	}
	if localArtURL("http://example.com/x.jpg") != "" {
		t.Fatal("refused non-LAN")
	}
}

func TestInputPanelTextCoverOnly(t *testing.T) {
	dir := t.TempDir()
	s := &Server{displayTrackPath: filepath.Join(dir, "dt")}
	if err := os.WriteFile(s.displayTrackPath, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	pix := make([]byte, oled.CoverSize*oled.CoverSize)
	s.inputCover = pix
	s.boxSource = airplaySource
	s.btNow = [2]string{"2hollis", "tell me"}
	kind, ttext := s.inputPanelText(airplaySource, "")
	if kind != onInputTrack {
		t.Fatalf("kind %d", kind)
	}
	if !ttext.CoverOnly || ttext.CoverW != oled.CoverSize || len(ttext.Cover) != oled.CoverSize*oled.CoverSize {
		t.Fatalf("cover %+v n=%d", ttext, len(ttext.Cover))
	}
	if ttext.Artist != "" || ttext.Title != "" {
		t.Fatalf("titles leaked %q %q", ttext.Artist, ttext.Title)
	}
}
