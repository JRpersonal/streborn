package oled

import (
	"testing"
	"time"
)

func TestInputTrackKeepsCover(t *testing.T) {
	pix := make([]byte, CoverSize*CoverSize)
	for i := range pix {
		pix[i] = 8
	}
	src := TrackText{Artist: "a", Title: "b", Cover: string(pix), CoverW: CoverSize, CoverH: CoverSize, CoverOnly: true}
	got := src.sanitized()
	if got.Cover != src.Cover || got.CoverW != CoverSize || !got.CoverOnly {
		t.Fatalf("sanitized dropped cover")
	}
	var tc trackCache
	tc.build(got, time.Time{}, 0, 0)
	if len(tc.f.cover) != CoverSize*CoverSize {
		t.Fatalf("layout cover n=%d", len(tc.f.cover))
	}
	if len(tc.f.lines) != 0 {
		t.Fatalf("cover-only still has lines")
	}
	buf := make([]byte, FrameSize)
	tc.render(trackAnim{}, 0, buf)
	var lit int
	for _, v := range buf {
		if v != 0 {
			lit++
		}
	}
	if lit == 0 {
		t.Fatal("cover-only frame empty")
	}
}
