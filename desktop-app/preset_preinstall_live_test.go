package main

import (
	"os"
	"testing"
	"time"
)

// Live field harness for the install's preset keeping (#2662). Env-gated, so
// CI never touches hardware:
//
//	STR_LIVE_BOX=<ip> STR_LIVE_SSH_CMD='<cmd>'  go test -run TestLiveBoxSSH -v
//	STR_LIVE_BOX=<ip> STR_LIVE_REPAIR=1          go test -run TestLiveRepairKeepsPresets -v -timeout 20m
//
// The first runs one command on the speaker through the app's own SSH helper
// (inspection and test setup on the maintainer's own speakers); the second
// drives the bound method the window's "repair over SSH" button calls.

func TestLiveBoxSSH(t *testing.T) {
	host, cmd := os.Getenv("STR_LIVE_BOX"), os.Getenv("STR_LIVE_SSH_CMD")
	if host == "" || cmd == "" {
		t.Skip("STR_LIVE_BOX and STR_LIVE_SSH_CMD not set")
	}
	out, err := boxSSHOutput(host, cmd, 60*time.Second)
	t.Logf("err=%v\n%s", err, out)
}

func TestLiveRepairKeepsPresets(t *testing.T) {
	host := os.Getenv("STR_LIVE_BOX")
	if host == "" || os.Getenv("STR_LIVE_REPAIR") != "1" {
		t.Skip("STR_LIVE_BOX and STR_LIVE_REPAIR=1 not set")
	}
	a := NewApp()
	start := time.Now()
	res, err := a.RepairInstallViaSSH(host, os.Getenv("STR_LIVE_MODEL"))
	t.Logf("after %s: err=%v ok=%v step=%s code=%s\nmessage: %s\nlog: %s",
		time.Since(start).Round(time.Second), err, res.OK, res.Step, res.Code, res.Message, res.Log)
}
