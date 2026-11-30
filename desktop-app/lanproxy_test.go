package main

import (
	"net/http"
	"net/url"
	"testing"
)

// A speaker is reached directly even with HTTP_PROXY set: through a proxy its
// LAN-only endpoints refuse the app (discussion #2168).
func TestSpeakerProxySkipsTheLocalNetwork(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://192.0.2.80:3128")
	t.Setenv("HTTPS_PROXY", "http://192.0.2.80:3128")
	t.Setenv("NO_PROXY", "")
	for _, raw := range []string{
		"http://192.168.1.20:17008/api/agent/update",
		"http://10.0.0.5:8888/update",
		"http://[fe80::1]:17008/",
		"http://127.0.0.1:17008/",
		"http://soundtouch-kitchen.local:17008/",
	} {
		u, _ := url.Parse(raw)
		p, err := speakerProxy(&http.Request{URL: u})
		if err != nil || p != nil {
			t.Errorf("%s goes through proxy %v (err %v), want direct", raw, p, err)
		}
	}
}

func TestSpeakerProxyKeepsTheProxyForTheInternet(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://192.0.2.80:3128")
	t.Setenv("NO_PROXY", "")
	u, _ := url.Parse("https://github.com/JRpersonal/streborn/releases")
	p, err := speakerProxy(&http.Request{URL: u})
	if err != nil || p == nil || p.Host != "192.0.2.80:3128" {
		t.Errorf("github.com proxy = %v (err %v), want the environment's proxy", p, err)
	}
}

func TestDefaultTransportUsesSpeakerProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://192.0.2.80:3128")
	t.Setenv("NO_PROXY", "")
	u, _ := url.Parse("http://192.168.1.20:17008/api/agent/version")
	p, err := http.DefaultTransport.(*http.Transport).Proxy(&http.Request{URL: u})
	if err != nil || p != nil {
		t.Errorf("DefaultTransport sends a speaker call through %v, want direct", p)
	}
}
