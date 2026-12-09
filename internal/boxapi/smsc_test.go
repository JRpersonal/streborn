package boxapi

import (
	"context"
	"net/http"
	"testing"
)

// GetInfo marks a speaker that carries the SMSC2014 bridge, whether /info
// lists it as a component (the scm chassis) or as a second networkInfo entry
// (some SoundTouch 10), and leaves every other speaker unmarked.
func TestGetInfoSMSC(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{"scm component", `<info deviceID="device-id-here"><moduleType>scm</moduleType><components><component><componentCategory>SCM</componentCategory><softwareVersion>27.0.6.46330</softwareVersion></component><component><componentCategory>SMSC</componentCategory><softwareVersion>I2014</softwareVersion></component></components></info>`, true},
		{"second networkInfo", `<info deviceID="device-id-here"><moduleType>sm2</moduleType><networkInfo type="SCM"><ipAddress>192.0.2.10</ipAddress></networkInfo><networkInfo type="SMSC"><ipAddress>192.0.2.10</ipAddress></networkInfo></info>`, true},
		{"plain sm2", `<info deviceID="device-id-here"><moduleType>sm2</moduleType><networkInfo type="SCM"><ipAddress>192.0.2.10</ipAddress></networkInfo></info>`, false},
	} {
		c := newRawBox(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(tc.body))
		})
		info, err := c.GetInfo(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if info.SMSC != tc.want {
			t.Errorf("%s: SMSC = %v, want %v", tc.name, info.SMSC, tc.want)
		}
		if tc.name != "scm component" && info.IP != "192.0.2.10" {
			t.Errorf("%s: IP = %q", tc.name, info.IP)
		}
	}
}
