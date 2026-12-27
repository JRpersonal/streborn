package marge

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The firmware's statistics are answered with a 200, counted, and kept out of
// the request log.
func TestStatsPostIsAnsweredAndNotRecorded(t *testing.T) {
	s := newTestServer()
	req := httptest.NewRequest(http.MethodPost, "/v1/scmudc/device-id-here", strings.NewReader(`{"payload":{}}`))
	req.Host = "events.api.bosecm.com"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<ack/>") {
		t.Fatalf("answer = %d %q, want 200 with an ack", rec.Code, rec.Body.String())
	}
	if n, last := s.StatsPosts(); n != 1 || last.IsZero() {
		t.Errorf("StatsPosts = %d, %v, want one with a time", n, last)
	}
	if got := s.RecentRequests(); len(got) != 0 {
		t.Errorf("statistics post was recorded: %v", got)
	}
}
