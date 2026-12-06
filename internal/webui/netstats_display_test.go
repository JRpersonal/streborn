package webui

import (
	"testing"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/netstats"
)

func netStatsDoc(t *testing.T, ip, kind, rssi, ssid string) netstats.Doc {
	t.Helper()
	d, err := netstats.Parse([]byte(`<network-data><devices><device deviceID="AABBCCDDEEFF"><interfaces><interface>` +
		`<name>eth0</name><bindings><ipv4address>` + ip + `</ipv4address></bindings><running>true</running>` +
		`<kind>` + kind + `</kind><ssid>` + ssid + `</ssid><rssi>` + rssi + `</rssi><frequencyKHz>0</frequencyKHz>` +
		`</interface></interfaces></device></devices></network-data>`))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func coprocessorIfaces() []boxapi.NetworkInterface {
	return []boxapi.NetworkInterface{{
		Name: "eth0", Type: "ETHERNET_INTERFACE", State: "NETWORK_ETHERNET_CONNECTED", IP: "192.0.2.21",
	}}
}

// The case this was built for: an ST30 or Portable on Wi-Fi, whose
// /networkInfo says only "eth0 connected". /netStats names the link, the live
// signal and the network, and the live signal wins over the gabbo snapshot.
func TestNetStats_CoprocessorOnWiFi(t *testing.T) {
	ifaces := coprocessorIfaces()
	annotateFromNetStats(ifaces, netStatsDoc(t, "192.0.2.21", "Wireless", "Marginal", "HomeNet"))
	annotateNetworkForDisplay(ifaces, nil, "EXCELLENT_SIGNAL", "OldNet")
	got := ifaces[0]
	if got.Link != "wifi" || got.Signal != "MARGINAL_SIGNAL" {
		t.Fatalf("link %q signal %q, want wifi MARGINAL_SIGNAL", got.Link, got.Signal)
	}
	if got.SSID != "HomeNet" || got.SSIDSource != "box" || got.STRSSID != "" {
		t.Fatalf("ssid %q source %q strSSID %q, want HomeNet/box and no STR network", got.SSID, got.SSIDSource, got.STRSSID)
	}
}

// A real cable is said so, and gets no signal (not even the gabbo one's
// stale class would be right, but that is annotateNetworkForDisplay's rule,
// so only the netStats part is checked here).
func TestNetStats_CoprocessorOnCable(t *testing.T) {
	ifaces := coprocessorIfaces()
	annotateFromNetStats(ifaces, netStatsDoc(t, "192.0.2.21", "Wired", "", ""))
	if ifaces[0].Link != "wired" || ifaces[0].Signal != "" || ifaces[0].SSID != "" {
		t.Fatalf("cable: %+v", ifaces[0])
	}
}

// Unsure stays unknown: an unknown kind, or a document for another address.
func TestNetStats_UnsureStaysUnknown(t *testing.T) {
	for name, d := range map[string]netstats.Doc{
		"unknown kind":  netStatsDoc(t, "192.0.2.21", "Bridge", "Good", "HomeNet"),
		"other address": netStatsDoc(t, "192.0.2.99", "Wireless", "Good", "HomeNet"),
	} {
		ifaces := coprocessorIfaces()
		annotateFromNetStats(ifaces, d)
		if ifaces[0].Link != "" || ifaces[0].Signal != "" || ifaces[0].SSID != "" {
			t.Errorf("%s: %+v", name, ifaces[0])
		}
	}
}

// Only the coprocessor shape is touched: a wpa speaker names its radio, and an
// eth0 beside a listed radio is a cable.
func TestNetStats_OnlyCoprocessorShape(t *testing.T) {
	wpa := []boxapi.NetworkInterface{
		{Name: "wlan0", Type: "WIFI_INTERFACE", State: "NETWORK_WIFI_DISCONNECTED"},
		{Name: "eth0", Type: "ETHERNET_INTERFACE", State: "NETWORK_ETHERNET_CONNECTED", IP: "192.0.2.21"},
	}
	if coprocessorShape(wpa) {
		t.Fatal("a speaker listing a WIFI_INTERFACE was taken for a coprocessor")
	}
	annotateFromNetStats(wpa, netStatsDoc(t, "192.0.2.21", "Wireless", "Good", "HomeNet"))
	if wpa[1].Link != "" || wpa[1].Signal != "" {
		t.Fatalf("wpa speaker annotated: %+v", wpa[1])
	}
	if !coprocessorShape(coprocessorIfaces()) {
		t.Fatal("coprocessor shape not recognised")
	}
	if coprocessorShape([]boxapi.NetworkInterface{{Type: "ETHERNET_INTERFACE", State: "NETWORK_ETHERNET_DISCONNECTED", IP: "192.0.2.21"}}) {
		t.Fatal("a disconnected eth0 counts as connected")
	}
}

// The firmware's own name and signal are kept where /networkInfo has them.
func TestNetStats_KeepsWhatNetworkInfoSaid(t *testing.T) {
	ifaces := coprocessorIfaces()
	ifaces[0].SSID, ifaces[0].Signal = "BoxNet", "GOOD_SIGNAL"
	annotateFromNetStats(ifaces, netStatsDoc(t, "192.0.2.21", "Wireless", "Poor", "HomeNet"))
	if ifaces[0].SSID != "BoxNet" || ifaces[0].Signal != "GOOD_SIGNAL" || ifaces[0].Link != "wifi" {
		t.Fatalf("%+v", ifaces[0])
	}
}
