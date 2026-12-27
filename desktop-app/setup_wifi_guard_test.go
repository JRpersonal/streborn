package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// A SoundTouch 20 that had lost its home Wi-Fi was taken through the unlock on
// its own setup network, which cannot finish there (2026-12-27).
func TestSpeakerInAPSetup(t *testing.T) {
	for body, want := range map[string]bool{
		`<setupStateResponse state="SETUP_AP_OOB" systemstate="SETUP_LANG_NOT_SET"/>`:   true,
		`<setupStateResponse state="SETUP_WIFI" systemstate="SETUP_LANG_SET"/>`:         true,
		`<setupStateResponse state="SETUP_INACTIVE" systemstate="SETUP_LANG_SET"/>`:     false,
		`<setupStateResponse state="SETUP_INACTIVE" systemstate="SETUP_AP_SOMETHING"/>`: false,
		``: false,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/setup" {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(body))
		}))
		if got := speakerInAPSetup(context.Background(), srv.URL); got != want {
			t.Errorf("%q: got %v, want %v", body, got, want)
		}
		srv.Close()
	}
}

func TestSetupWiFiIsCheckedBeforeTheUnlock(t *testing.T) {
	b, err := os.ReadFile("install_str.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	guard, unlock := strings.Index(src, "a.onSetupWiFi(host)"), strings.Index(src, "return a.installUnlockOrAdvise(r)")
	if guard < 0 || unlock < 0 || guard > unlock {
		t.Fatalf("the setup Wi-Fi check (%d) must come before the unlock (%d)", guard, unlock)
	}
	if strings.Contains(speakerSetupWiFiAdvice, "stick") {
		t.Error("a speaker on its setup Wi-Fi is not sent to the USB stick")
	}
}
