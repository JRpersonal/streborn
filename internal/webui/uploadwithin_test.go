package webui

import (
	"testing"
	"time"
)

func TestUploadWithin(t *testing.T) {
	reset := func() { uploadsRunning.Store(0); uploadEndedAt.Store(0) }
	reset()
	t.Cleanup(reset)
	if UploadWithin(time.Hour) {
		t.Fatal("no upload yet")
	}
	s := &Server{}
	done := s.wifiUploadBusy()
	if !UploadWithin(time.Minute) {
		t.Fatal("an upload is running")
	}
	done()
	done() // safe to call twice
	if n := uploadsRunning.Load(); n != 0 {
		t.Fatalf("running uploads = %d after the end", n)
	}
	if !UploadWithin(time.Minute) {
		t.Fatal("an upload ended a moment ago")
	}
	uploadEndedAt.Store(time.Now().Add(-time.Hour).UnixNano())
	if UploadWithin(30 * time.Minute) {
		t.Fatal("an upload that ended an hour ago still counts")
	}
}
