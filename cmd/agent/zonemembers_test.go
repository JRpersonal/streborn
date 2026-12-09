package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxws"
)

// A zone frame reaches the webui with its members, so the main speaker of a
// group can tell them what plays and a member knows whose track its display
// shows (#1465).
func TestZoneFrameHandsTheMembersOn(t *testing.T) {
	var (
		calls  int
		master string
		got    []boxapi.ZoneMember
	)
	h := &presetWsHandler{
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		zoneMembers: func(m string, ms []boxapi.ZoneMember) {
			calls++
			master, got = m, ms
		},
	}
	h.OnZoneChanged(context.Background(), boxws.ZoneState{
		Master: "0000000000F6",
		Members: []boxws.ZoneMemberState{
			{DeviceID: "0000000000A1", IP: "192.0.2.48", Role: "NORMAL"},
			{DeviceID: "0000000000C3", IP: "192.0.2.44"},
		},
	})
	if calls != 1 || master != "0000000000F6" || len(got) != 2 {
		t.Fatalf("calls=%d master=%q members=%+v", calls, master, got)
	}
	if got[0] != (boxapi.ZoneMember{DeviceID: "0000000000A1", IP: "192.0.2.48", Role: "NORMAL"}) {
		t.Errorf("first member: %+v", got[0])
	}

	// A dissolve is handed on too: the member's display goes back to its own.
	h.OnZoneChanged(context.Background(), boxws.ZoneState{})
	if calls != 2 || master != "" || len(got) != 0 {
		t.Errorf("dissolve: calls=%d master=%q members=%+v", calls, master, got)
	}
}
