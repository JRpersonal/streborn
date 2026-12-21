package tlsgen

import (
	"crypto/x509"
	"encoding/pem"
	"io"
	"log/slog"
	"slices"
	"testing"
)

// streamingoauth.bose.com stays a certificate name after the Lifestyle console
// experiment (#2091) ended: speakers already hold a certificate carrying it.
func TestDefaultDomainsCarryStreamingOAuth(t *testing.T) {
	if !slices.Contains(DefaultDomains, "streamingoauth.bose.com") {
		t.Fatalf("DefaultDomains lacks streamingoauth.bose.com: %v", DefaultDomains)
	}
}

// A speaker that holds a bundle from before a name was added gets a new server
// cert for the full list, signed by the SAME root CA, so its trust store needs
// no refresh (regenerated stays false). A second start loads it unchanged.
func TestEnsureBundleReissuesServerCertForNewNames(t *testing.T) {
	dir := t.TempDir()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	old := New(dir, []string{"streaming.bose.com", "content.api.bose.io"}, logger)
	first, _, err := old.EnsureBundle()
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"streaming.bose.com", "content.api.bose.io", "streamingoauth.bose.com"}
	m := New(dir, want, logger)
	second, regenerated, err := m.EnsureBundle()
	if err != nil {
		t.Fatal(err)
	}
	if regenerated {
		t.Fatal("a re-issue must not report a new root CA")
	}
	if string(second.RootCAPEM) != string(first.RootCAPEM) || string(second.RootKeyPEM) != string(first.RootKeyPEM) {
		t.Fatal("root CA changed")
	}
	if string(second.ServerCertPEM) == string(first.ServerCertPEM) {
		t.Fatal("server cert was not re-issued")
	}
	block, _ := pem.Decode(second.ServerCertPEM)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range want {
		if !slices.Contains(cert.DNSNames, n) {
			t.Fatalf("re-issued cert lacks %s: %v", n, cert.DNSNames)
		}
	}
	// It chains to the unchanged root.
	rootBlock, _ := pem.Decode(first.RootCAPEM)
	root, err := x509.ParseCertificate(rootBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(root)
	if _, err := cert.Verify(x509.VerifyOptions{DNSName: "streamingoauth.bose.com", Roots: pool, CurrentTime: notBeforeFixed.AddDate(10, 0, 0)}); err != nil {
		t.Fatalf("re-issued cert does not verify against the old root: %v", err)
	}
	if _, err := second.TLSCert(); err != nil {
		t.Fatalf("re-issued cert and key do not pair: %v", err)
	}

	third, _, err := m.EnsureBundle()
	if err != nil {
		t.Fatal(err)
	}
	if string(third.ServerCertPEM) != string(second.ServerCertPEM) {
		t.Fatal("a bundle that carries every name was re-issued again")
	}
}
