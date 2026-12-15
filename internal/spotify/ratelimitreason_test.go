package spotify

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A 429 from the Web API says in its body why: an application over its quota
// carries reason "QUOTA_EXCEEDED", the short-term limit carries none. A field
// household's speakers were answered 429 on every try for the account name,
// for days, and the log could not say which of the two it was (discussion
// #1077). The error, and with it the log line, now carries both.
func TestARateLimitAnswerSaysWhy(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"quota", `{"error":{"status":429,"message":"API rate limit exceeded","reason":"QUOTA_EXCEEDED"}}`,
			`spotify answered 429, too many requests (retry after 30s, reason QUOTA_EXCEEDED, message "API rate limit exceeded")`},
		{"short-term", `{"error":{"status":429,"message":"API rate limit exceeded"}}`,
			`spotify answered 429, too many requests (retry after 30s, message "API rate limit exceeded")`},
		{"no body", ``, `spotify answered 429, too many requests (retry after 30s)`},
		{"not json", `Too Many Requests`, `spotify answered 429, too many requests (retry after 30s)`},
		{"multi-line", `{"error":{"message":"first\nsecond","reason":"  QUOTA_EXCEEDED  "}}`,
			`spotify answered 429, too many requests (retry after 30s, reason QUOTA_EXCEEDED, message "first")`},
	}
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"token":"BQ-test-token"}`))
	}))
	defer engine.Close()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spotify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "30")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(c.body))
			}))
			defer spotify.Close()
			m := productTestManager(t, engine.URL)
			_, err := m.spotifyWebGet(context.Background(), spotify.URL)
			if !errors.Is(err, errSpotifyRateLimited) {
				t.Fatalf("err = %v, want a rate limit", err)
			}
			if err.Error() != c.want {
				t.Fatalf("err = %q\nwant  %q", err.Error(), c.want)
			}
		})
	}
}

func TestLogFieldIsBounded(t *testing.T) {
	if got := logField(strings.Repeat("x", 500)); len(got) != 120 {
		t.Fatalf("len = %d, want 120", len(got))
	}
}
