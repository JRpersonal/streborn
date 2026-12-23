package anonymise

import (
	"encoding/json"
	"strings"
	"testing"
)

// The address of a webhook is its password: anybody who has a Home Assistant
// webhook id can trigger it. Agents up to v1.22.2 logged it on every press.
func TestScrubPII_WebhookAddressesLoseTheirSecret(t *testing.T) {
	const id = "0123abcd4567placeholder"
	lines := []string{
		`level=INFO msg="webhook fired" comp=webhooks target=http://ha.example:8123/api/webhook/` + id + ` status=200`,
		`level=INFO msg="webhook fired" comp=webhooks target=https://hooks.nabu.casa/` + id + ` status=200`,
		`level=INFO msg="webhook fired" comp=webhooks target="https://hub.example/run?a=1&key2=` + id + `" status=200`,
		`level=WARN msg="webhook fire failed" comp=webhooks target=http://hub.example/x/` + id + ` err="Post \\"http://hub.example/x/` + id + `\\": dial tcp: refused"`,
		`{"url":"http://ha.example:8123/api/webhook/` + id + `"}`,
	}
	for _, line := range lines {
		// As text, and as the JSON string a diagnostic file carries it in.
		enc, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		for _, in := range []string{line, string(enc)} {
			got := ScrubPII(in)
			if strings.Contains(got, id) {
				t.Errorf("the secret survived\n in %s\ngot %s", in, got)
			}
			if !strings.Contains(got, ".example") && !strings.Contains(got, "nabu.casa") {
				t.Errorf("the server is gone too: %s", got)
			}
			if again := ScrubPII(got); again != got {
				t.Errorf("not stable:\n1 %s\n2 %s", got, again)
			}
		}
	}
	const other = `msg="webhook fired" comp=webhooks target="udp hub.example:7000" status=12`
	if got := ScrubPII(other); got != other {
		t.Errorf("a UDP target changed: %s", got)
	}
}
