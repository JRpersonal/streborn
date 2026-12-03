package boxapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// A network reached through several access points (mesh, repeater, or one
// router on 2.4 and 5 GHz) appears once per access point in the survey. The
// list the user picks from must show each name once (issue #2238).
func TestSiteSurveyListsEachNetworkOnce(t *testing.T) {
	body := `<?xml version="1.0" encoding="UTF-8" ?>
<PerformWirelessSiteSurveyResponse error="none">
  <items>
    <item ssid="HomeNet" signalStrength="-40" secure="true" />
    <item ssid="Neighbour" signalStrength="-80" secure="true" />
    <item ssid="HomeNet" signalStrength="-55" secure="true" />
    <item ssid=" HomeNet " signalStrength="-60" secure="true" />
    <item ssid="" signalStrength="-70" secure="true" />
    <item ssid="Neighbour" signalStrength="-85" secure="true" />
    <item ssid="homenet" signalStrength="-75" secure="true" />
  </items>
</PerformWirelessSiteSurveyResponse>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/performWirelessSiteSurvey" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := New("127.0.0.1")
	c.HTTP = &http.Client{Transport: rewriteTo(srv.Listener.Addr().String())}

	got, err := c.SiteSurvey(context.Background())
	if err != nil {
		t.Fatalf("SiteSurvey: %v", err)
	}
	// Network names are case-sensitive, so "homenet" is a different network.
	want := []string{"HomeNet", "Neighbour", "homenet"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SiteSurvey = %q, want %q", got, want)
	}
}
