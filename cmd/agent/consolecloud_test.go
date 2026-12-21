package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// The console experiment has ended (#2091): the console_tls section says so,
// and why, on every speaker, so a bundle from a console tells the reader that
// STR leaves the console's connections alone on purpose.
func TestConsoleTLSSectionReportsTheEnd(t *testing.T) {
	b, err := json.Marshal(consoleTLSDebugSection())
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Experiment struct {
			State string `json:"state"`
		} `json:"experiment"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ended", "Bose's own certificate", "#2091"} {
		if !strings.Contains(got.Experiment.State, want) {
			t.Errorf("state %q lacks %q", got.Experiment.State, want)
		}
	}
}

// The link's packet recorder went with it: internal_link.console_traffic
// says it is off instead of carrying a table.
func TestInternalLinkConsoleTrafficIsOff(t *testing.T) {
	if !strings.HasPrefix(consoleTrafficEnded, "off:") || !strings.Contains(consoleTrafficEnded, "#2091") {
		t.Fatalf("console_traffic state %q", consoleTrafficEnded)
	}
}
