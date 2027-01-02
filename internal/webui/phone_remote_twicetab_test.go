package webui

import (
	"regexp"
	"strings"
	"testing"
)

// The switch over the keys said "11-66" for the second row, which was read as
// 66 stations. It says how to press instead, in every language of the page.
func TestPhoneRemoteSecondRowIsNamedByThePress(t *testing.T) {
	page := strings.ReplaceAll(readIndexHTML(t), "\r\n", "\n")
	if !strings.Contains(page, "seg.textContent = row === 2 ? T.rowTwiceTab : '1-6';") {
		t.Error("the switch does not take the second row's name from the dictionary")
	}
	if strings.Contains(page, "11-66") {
		t.Error("the page names the second row 11-66 again")
	}
	labels := regexp.MustCompile(`rowTwiceTab:"([^"]*)"`).FindAllStringSubmatch(page, -1)
	if len(labels) != 21 {
		t.Errorf("%d languages name the second row, want 21", len(labels))
	}
	press := regexp.MustCompile(`2×|2回|两次|兩下|مرتين`)
	for _, m := range labels {
		if !press.MatchString(m[1]) || strings.Contains(m[1], "11") || strings.Contains(m[1], "66") {
			t.Errorf("the second row is not named by the press: %q", m[1])
		}
	}
}
