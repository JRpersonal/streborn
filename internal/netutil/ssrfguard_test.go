package netutil

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func withOwnAddrs(t *testing.T, ips ...string) {
	t.Helper()
	prev := interfaceAddrs
	interfaceAddrs = func() ([]net.Addr, error) {
		var out []net.Addr
		for _, s := range ips {
			out = append(out, &net.IPNet{IP: net.ParseIP(s), Mask: net.CIDRMask(24, 32)})
		}
		return out, nil
	}
	resetOwnAddrCache()
	t.Cleanup(func() {
		interfaceAddrs = prev
		resetOwnAddrCache()
	})
}

func TestDialGuardOutboundRefusesTheSpeakerItself(t *testing.T) {
	withOwnAddrs(t, "192.168.1.10", "203.0.113.1")
	refused := []string{
		"127.0.0.1:8888", "[::1]:8888", "0.0.0.0:80", "169.254.169.254:80",
		"224.0.0.251:5353", "239.255.255.250:1900",
		"192.168.1.10:8888", "192.168.1.10:8090", "203.0.113.1:80",
	}
	for _, addr := range refused {
		var b *BlockedTargetError
		if err := DialGuardOutbound("tcp4", addr, nil); !errors.As(err, &b) {
			t.Errorf("%s: %v, want refused", addr, err)
		}
	}
	for _, addr := range []string{"192.168.1.20:8123", "10.0.0.5:80", "93.184.216.34:443"} {
		if err := DialGuardOutbound("tcp4", addr, nil); err != nil {
			t.Errorf("%s: %v, want allowed (another device)", addr, err)
		}
	}
	// The plain stream guard is unchanged: a LAN address of the speaker
	// itself is not its business.
	if err := DialGuardSSRF("tcp4", "192.168.1.10:8888", nil); err != nil {
		t.Errorf("DialGuardSSRF changed behaviour: %v", err)
	}
}

func TestOutboundClientFollowsNoRedirectAndRefusesLoopback(t *testing.T) {
	withOwnAddrs(t)
	srv := httptest.NewServer(http.RedirectHandler("http://192.0.2.1/elsewhere", http.StatusFound))
	defer srv.Close()
	c := OutboundClient(2 * time.Second)
	// httptest listens on loopback, which the guard refuses: the request never
	// leaves.
	if _, err := c.Get(srv.URL); err == nil {
		t.Fatal("loopback target was dialled")
	} else if b := (*BlockedTargetError)(nil); !errors.As(err, &b) {
		t.Fatalf("err = %v, want a BlockedTargetError", err)
	}
	if c.CheckRedirect == nil || c.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("OutboundClient must hand back the first answer instead of following a redirect")
	}
}

func TestIsOwnAddressIsSafeForConcurrentUse(t *testing.T) {
	withOwnAddrs(t, "192.168.1.10")
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 200; j++ {
				if j%50 == 0 {
					resetOwnAddrCache()
				}
				_ = IsOwnAddress(net.ParseIP("192.168.1.10"))
			}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
}

func TestDialGuardLANAllowsOnlyOtherDevicesOnTheLAN(t *testing.T) {
	withOwnAddrs(t, "192.168.1.10")
	for _, addr := range []string{
		"127.0.0.1:8888", "169.254.169.254:80", "192.168.1.10:8090", "192.168.1.10:17008",
		"93.184.216.34:80", "100.64.0.1:80", "224.0.0.251:5353",
	} {
		var b *BlockedTargetError
		if err := DialGuardLAN("tcp4", addr, nil); !errors.As(err, &b) {
			t.Errorf("%s: %v, want refused", addr, err)
		}
	}
	for _, addr := range []string{"192.168.1.20:8200", "10.0.0.5:9790", "172.16.3.4:50002", "[fd00::5]:8200"} {
		if err := DialGuardLAN("tcp", addr, nil); err != nil {
			t.Errorf("%s: %v, want allowed (a media server on the LAN)", addr, err)
		}
	}
}

// An IPv6 address may name its interface ("fe80::1%eth0"). net.ParseIP does
// not read that form, and an address the guard cannot read must not pass.
func TestDialGuardsReadAnAddressWithAZone(t *testing.T) {
	for _, addr := range []string{"[::1%lo]:8888", "[fe80::1%wlan0]:80", "[::%lo]:80"} {
		var b *BlockedTargetError
		if err := DialGuardSSRF("tcp6", addr, nil); !errors.As(err, &b) {
			t.Errorf("DialGuardSSRF(%s) = %v, want a refusal", addr, err)
		}
		if err := DialGuardOutbound("tcp6", addr, nil); !errors.As(err, &b) {
			t.Errorf("DialGuardOutbound(%s) = %v, want a refusal", addr, err)
		}
	}
}
