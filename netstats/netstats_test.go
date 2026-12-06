package netstats

import "testing"

// docOf builds a /netStats body in the measured shape (FW 27.0.6), with
// documentation addresses.
func docOf(ifaces string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8" ?><network-data><devices><device deviceID="AABBCCDDEEFF">` +
		`<deviceSerialNumber>serial-here</deviceSerialNumber><interfaces>` + ifaces + `</interfaces></device></devices></network-data>`)
}

func iface(ip, kind, rssi string) string {
	return `<interface><name>eth0</name><mac-addr>AABBCCDDEEFF</mac-addr><bindings><ipv4address>` + ip +
		`</ipv4address></bindings><running>true</running><kind>` + kind + `</kind><ssid>HomeNet</ssid><rssi>` + rssi +
		`</rssi><frequencyKHz>0</frequencyKHz></interface>`
}

func TestParseCoprocessorOnWiFi(t *testing.T) {
	for rssi, want := range map[string]string{
		"Excellent":   "EXCELLENT_SIGNAL",
		"Good":        "GOOD_SIGNAL",
		"Marginal":    "MARGINAL_SIGNAL",
		"Poor":        "POOR_SIGNAL",
		"poor":        "POOR_SIGNAL",
		"GOOD_SIGNAL": "GOOD_SIGNAL",
		"":            "",
		"Invalid":     "",
	} {
		d, err := Parse(docOf(iface("192.0.2.21", "Wireless", rssi)))
		if err != nil {
			t.Fatal(err)
		}
		i, ok := d.Pick("192.0.2.21")
		if !ok {
			t.Fatalf("%q: no interface picked", rssi)
		}
		if i.Link() != LinkWiFi || i.Signal() != want || i.SSID != "HomeNet" {
			t.Errorf("%q: link %q signal %q ssid %q, want wifi %q HomeNet", rssi, i.Link(), i.Signal(), i.SSID, want)
		}
	}
}

func TestLinkKinds(t *testing.T) {
	cases := map[string]string{"Wireless": LinkWiFi, "Wired": LinkWired, "ethernet": LinkWired, "": "", "Bridge": ""}
	for kind, want := range cases {
		if got := (Interface{Kind: kind}).Link(); got != want {
			t.Errorf("kind %q: link %q, want %q", kind, got, want)
		}
	}
	// A cable has no Wi-Fi signal, whatever the rssi says.
	if s := (Interface{Kind: "Wired", RSSI: "Excellent"}).Signal(); s != "" {
		t.Errorf("wired interface got signal %q", s)
	}
}

func TestPick(t *testing.T) {
	two, _ := Parse(docOf(iface("192.0.2.21", "Wireless", "Good") + iface("192.0.2.22", "Wired", "")))
	if i, ok := two.Pick("192.0.2.22"); !ok || i.Link() != LinkWired {
		t.Errorf("pick by address: %+v %v", i, ok)
	}
	if _, ok := two.Pick(""); ok {
		t.Error("two running interfaces and no address: picked one anyway")
	}
	if _, ok := two.Pick("192.0.2.99"); ok {
		t.Error("an address no interface carries: picked one anyway")
	}
	one, _ := Parse(docOf(iface("192.0.2.21", "Wireless", "Good")))
	if i, ok := one.Pick(""); !ok || i.Signal() != "GOOD_SIGNAL" {
		t.Errorf("single interface without an address to match: %+v %v", i, ok)
	}
	down, _ := Parse(docOf(`<interface><name>eth0</name><bindings><ipv4address>192.0.2.21</ipv4address></bindings><running>false</running><kind>Wireless</kind><rssi>Good</rssi></interface>`))
	if _, ok := down.Pick("192.0.2.21"); ok {
		t.Error("an interface that is not running was picked")
	}
	if _, err := Parse([]byte("not xml")); err == nil {
		t.Error("garbage parsed")
	}
}
