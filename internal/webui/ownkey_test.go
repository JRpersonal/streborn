package webui

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/JRpersonal/streborn/internal/upnp"
)

// #1394: the STOP key that ends a native station before a UPnP push, and the
// PLAY key that brings it back, must be stamped as STR's own KEY, not only as
// an own transport command. The firmware answers a key with the same
// userActivityUpdate a person makes, and only the key stamp tells the gabbo
// classifier that this ping is STR's echo.
func TestNativeStationKeysAreStampedAsOwnKeys(t *testing.T) {
	var keys, cmds int
	s := &Server{renderer: &upnp.Renderer{OnTransportCommand: func() { cmds++ }}}
	s.SetOwnKeyHook(func() { keys++ })

	s.stopNativeStation(context.Background())
	s.resumeNativeStation(context.Background())
	if keys != 2 {
		t.Fatalf("own-key stamps = %d, want 2 (one per key)", keys)
	}
	if cmds != 0 {
		t.Fatalf("the key hook covers the command stamp, got %d extra command stamps", cmds)
	}
}

// Without a key hook wired (tests, older wiring) the keys still stamp an own
// transport command, as before.
func TestNativeStationKeysFallBackToTheCommandStamp(t *testing.T) {
	var cmds int
	s := &Server{renderer: &upnp.Renderer{OnTransportCommand: func() { cmds++ }}}
	s.stopNativeStation(context.Background())
	if cmds != 1 {
		t.Fatalf("command stamps = %d, want 1", cmds)
	}
}

// Every other key STR presses on its own speaker (a UI transport button on a
// source the speaker plays itself, mute, the native Spotify guard's PAUSE, the
// quiet wake's STOP) is stamped as STR's echo before it goes out, so the
// firmware's userActivityUpdate answer is not read as a thumbs key. A source
// STR plays itself sends no key and stamps nothing.
func TestOwnBoxKeysAreStampedAsEchoes(t *testing.T) {
	var echoes int
	s := &Server{
		logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		boxHost: "127.0.0.1:1", // unreachable on purpose: the stamp comes first
	}
	s.SetOwnKeyEchoHook(func() { echoes++ })

	s.transportKeyFallbackFor(context.Background(), "STOP", "UPNP")
	if echoes != 0 {
		t.Fatalf("no key goes out on UPNP, yet %d echo stamp(s)", echoes)
	}
	s.transportKeyFallbackFor(context.Background(), "STOP", "LOCAL_INTERNET_RADIO")
	if echoes != 1 {
		t.Fatalf("echo stamps after a transport key = %d, want 1", echoes)
	}
	_ = s.quietWakeStop(context.Background(), s.boxHost)
	if echoes != 2 {
		t.Fatalf("echo stamps after the quiet wake's STOP = %d, want 2", echoes)
	}
	_ = s.quietWakeStop(context.Background(), "127.0.0.2:1")
	if echoes != 2 {
		t.Fatalf("a key on another speaker must not stamp this one, got %d", echoes)
	}
	_ = s.nativePauseKey(context.Background())
	if echoes != 3 {
		t.Fatalf("echo stamps after the native Spotify PAUSE = %d, want 3", echoes)
	}
}
