package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"streborn-app/bosefw"
)

// fwInfo is a stock speaker's /info. The name is as the firmware sends it: an
// umlaut is one Latin-1 byte in a document that calls itself UTF-8.
func fwInfo(version string) string {
	return `<?xml version="1.0" encoding="UTF-8" ?><info deviceID="AABBCCDDEEFF"><name>K` + "\xfc" + `che</name>` +
		`<type>SoundTouch 10</type><moduleType>sm2</moduleType><variant>rhino</variant><components>` +
		`<component><componentCategory>SCM</componentCategory><softwareVersion>` + version + ` epdbuild</softwareVersion>` +
		`<serialNumber>serial-here</serialNumber></component>` +
		`<component><componentCategory>PackagedProduct</componentCategory><serialNumber>serial-here</serialNumber></component>` +
		`</components></info>`
}

// stockSpeaker answers :8090 of every address with the /info of *version, and
// counts the reads. ssh says whether :22 is open.
func stockSpeaker(t *testing.T, version *string, ssh *bool) *int {
	t.Helper()
	reads := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reads++
		if *version == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, fwInfo(*version))
	}))
	savedDial, savedSSH := probeTransport, stockSSHOpen
	probeTransport = &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}}
	stockSSHOpen = func(string) bool { return *ssh }
	t.Cleanup(func() { probeTransport, stockSSHOpen = savedDial, savedSSH; srv.Close() })
	return &reads
}

// A speaker on a firmware the install refuses must not read "Ready for STR",
// and one the install takes must not be sent to the firmware update.
func TestStockProbeFirmwareTooOld(t *testing.T) {
	version, ssh := "", false
	stockSpeaker(t, &version, &ssh)
	for _, c := range []struct {
		version string
		ssh     bool
		want    bool
	}{
		{"9.0.41.11243", false, true},
		// The install gate lets it through: no unlock needed.
		{"9.0.41.11243", true, false},
		{"27.0.6.46330.5043500", false, false},
	} {
		version, ssh = c.version, c.ssh
		b, ok := probeStock(context.Background(), "192.0.2.45")
		if !ok || b.FriendlyName != "Küche" {
			t.Fatalf("%s: probe = %+v, %v", c.version, b, ok)
		}
		if b.FirmwareTooOld != c.want {
			t.Errorf("firmware %s, ssh open %v: too old = %v, want %v", c.version, c.ssh, b.FirmwareTooOld, c.want)
		}
		// The same answer as the install card's gate.
		a, _ := gateEnv(t, func(string) (FirmwareInfo, error) {
			fi := FirmwareInfo{Latest: latestBoseFirmware}
			return fi, parseBoxFirmware([]byte(fwInfo(c.version)), &fi)
		})
		a.instSeams.sshOpen = func(string) bool { return c.ssh }
		if g := a.InstallFirmwareGate("192.0.2.45"); g.Blocked != b.FirmwareTooOld {
			t.Errorf("firmware %s, ssh open %v: the gate says %v, the badge %v", c.version, c.ssh, g.Blocked, b.FirmwareTooOld)
		}
	}
	// A cut-off document leaves the firmware unknown, which is not too old.
	fw := FirmwareInfo{}
	if err := parseBoxFirmware([]byte(fwInfo("9.0.41")[:150]), &fw); err == nil || firmwareTooOldForInstall(fw) {
		t.Errorf("cut-off /info: err %v, info %+v", err, fw)
	}
}

// The badge goes with the first refresh after the firmware update, and only a
// speaker that wears it is asked for its firmware.
func TestRefreshKnownBoxesDropsFirmwareTooOld(t *testing.T) {
	version, ssh := "9.0.41.11243", false
	reads := stockSpeaker(t, &version, &ssh)
	a := testApp()
	a.probeSTRFn = func(context.Context, string) (BoxInfo, bool) { return BoxInfo{}, false }
	a.portOpenFn = func(_ string, port, _ int) bool { return port == 8090 }
	box, ok := probeStock(context.Background(), "192.0.2.45")
	if !ok || !box.FirmwareTooOld {
		t.Fatalf("setup: %+v, %v", box, ok)
	}
	a.discCache = map[string]discEntry{box.Host: {box: box, seen: time.Now()}}
	refresh := func() bool {
		t.Helper()
		out, err := a.RefreshKnownBoxes()
		if err != nil || len(out) != 1 {
			t.Fatalf("refresh: %+v, %v", out, err)
		}
		return out[0].FirmwareTooOld
	}
	if !refresh() {
		t.Error("the badge went while the firmware is still old")
	}
	version = "" // restarting: :8090 is open, /info is not ready
	if !refresh() {
		t.Error("no answer must keep the badge")
	}
	version = "27.0.6.46330.5043500"
	if refresh() {
		t.Error("the badge stayed after the firmware update")
	}
	if a.discCache[box.Host].box.FirmwareTooOld {
		t.Error("the cache kept \"too old\" after the update")
	}
	n := *reads
	if refresh() || *reads != n {
		t.Errorf("a speaker without the badge was asked for its firmware again (%d reads)", *reads-n)
	}
}

// Within a cycle a thin sighting does not erase the probe's reading.
func TestFirmwareTooOldMerge(t *testing.T) {
	stock := func(old bool) BoxInfo { return BoxInfo{Kind: "stock", Host: "192.0.2.45", FirmwareTooOld: old} }
	if mergeBoxInfo(stock(true), stock(false)).FirmwareTooOld {
		t.Error("the cache kept \"too old\" after the update")
	}
	if !mergeSameKind(stock(false), stock(true)).FirmwareTooOld {
		t.Error("a thin sighting erased the probe's reading")
	}
}

// A speaker with an umlaut in its name is now held back by the gate as well,
// so the guided update it is sent to has to work for it: the plan has steps,
// the recheck reads the version, and the one-click update gets past the read.
func TestGuidedUpdateWorksWithAnUmlautInTheName(t *testing.T) {
	version := "9.0.41.11243"
	a := &App{httpClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(fwInfo(version))), Header: http.Header{}}, nil
	})}}
	seams := newInstallSeams(a)
	seams.sshOpen = func(string) bool { return false }
	a.instSeams = seams
	t.Cleanup(func() { forgetFirmwareTooOld("192.0.2.45") })

	if g := a.InstallFirmwareGate("192.0.2.45"); !g.Blocked || g.Firmware != "9.0.41" {
		t.Fatalf("gate: %+v", g)
	}
	if p := a.GetFirmwareLadder("192.0.2.45"); len(p.Steps) == 0 || p.DeviceID != "AABBCCDDEEFF" {
		t.Errorf("the guided update has no steps: %+v", p)
	}
	if r := a.RecheckFirmware("192.0.2.45"); !r.Found || r.Version != "9.0.41" {
		t.Errorf("recheck: %+v", r)
	}

	version = "22.0.3.12345"
	saved := boseCatalogue
	defer func() { boseCatalogue = saved }()
	asked := false
	boseCatalogue = &bosefw.Catalogue{Client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		asked = true
		return nil, errors.New("no catalogue in this test")
	})}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // nothing is downloaded or sent
	if _, err := a.flashBoseFirmware(ctx, "192.0.2.45", false); err == nil || strings.Contains(err.Error(), "does not answer") || !asked {
		t.Errorf("the one-click update did not get past reading the firmware: %v (catalogue asked: %v)", err, asked)
	}

	version = "27.0.6.46330.5043500"
	if r := a.RecheckFirmware("192.0.2.45"); r.Version != "27.0.6" {
		t.Errorf("recheck after the update: %+v", r)
	}
	if g := a.InstallFirmwareGate("192.0.2.45"); g.Blocked {
		t.Errorf("still blocked after the update: %+v", g)
	}
}
