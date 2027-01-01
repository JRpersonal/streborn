package main

import (
	"os"
	"strings"
	"testing"
)

// A speaker on a firmware the install refuses must not read "Ready for STR".
func TestStockProbeFirmwareTooOld(t *testing.T) {
	info := func(v string) []byte {
		return []byte(`<info deviceID="AABBCCDDEEFF"><name>Den</name><type>SoundTouch 10</type><components>` +
			`<component><componentCategory>PackagedProduct</componentCategory></component>` +
			`<component><componentCategory>SCM</componentCategory><softwareVersion>` + v + ` epdbuild</softwareVersion></component>` +
			`</components></info>`)
	}
	for _, c := range []struct {
		version string
		want    bool
	}{
		{"9.0.41.11243", true},
		{"27.0.6.46330.5043500", false},
		{"", false},
	} {
		fw := FirmwareInfo{Latest: latestBoseFirmware}
		if err := parseBoxFirmware(info(c.version), &fw); err != nil {
			t.Fatal(err)
		}
		if got := firmwareTooOldForInstall(fw); got != c.want {
			t.Errorf("firmware %q: too old = %v, want %v", c.version, got, c.want)
		}
	}
	// A cut-off document leaves the firmware unknown, which is not too old.
	fw := FirmwareInfo{}
	if err := parseBoxFirmware(info("9.0.41")[:120], &fw); err == nil || firmwareTooOldForInstall(fw) {
		t.Errorf("cut-off /info: err %v, info %+v", err, fw)
	}
	src, err := os.ReadFile("discovery_probe.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "FirmwareTooOld: firmwareTooOldForInstall(fw)") {
		t.Error("the stock probe no longer reports a firmware too old for the install")
	}
}

// The reading goes away with the first cycle after the firmware update, and a
// thin sighting of the same cycle does not erase it.
func TestFirmwareTooOldMerge(t *testing.T) {
	stock := func(old bool) BoxInfo { return BoxInfo{Kind: "stock", Host: "192.0.2.45", FirmwareTooOld: old} }
	if mergeBoxInfo(stock(true), stock(false)).FirmwareTooOld {
		t.Error("the cache kept \"too old\" after the update")
	}
	if !mergeSameKind(stock(false), stock(true)).FirmwareTooOld {
		t.Error("a thin sighting erased the probe's reading")
	}
}
