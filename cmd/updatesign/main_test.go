package main

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/JRpersonal/streborn/updatesig"
)

// The index lists the packed agent, and only one that holds this release's
// agent gets signed.
func TestSignListsThePackedAgentOfThisRelease(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("STR_UPDATE_SIGNING_KEY", base64.StdEncoding.EncodeToString(priv.Seed()))
	pubs := base64.StdEncoding.EncodeToString(pub)
	dir := t.TempDir()
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pack := func(b []byte) []byte {
		var z bytes.Buffer
		zw := gzip.NewWriter(&z)
		_, _ = zw.Write(b)
		_ = zw.Close()
		return z.Bytes()
	}
	args := []string{"-dir", dir, "-version", "v1.2.3", "-trust", pubs}
	write(updatesig.AgentFile, []byte("agent"))
	write(updatesig.EngineFile, []byte("engine"))
	if sign(args) == nil {
		t.Error("signed a release without the packed agent")
	}
	if err := sign(append(args, "-no-packed")); err != nil {
		t.Errorf("-no-packed: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, updatesig.IndexName)); bytes.Contains(b, []byte(updatesig.PackedFile)) {
		t.Error("-no-packed still lists the packed agent")
	}
	for name, bad := range map[string][]byte{"other agent": pack([]byte("other")), "longer": pack([]byte("agent and more")), "no gzip": []byte("agent")} {
		write(updatesig.PackedFile, bad)
		if sign(args) == nil {
			t.Errorf("signed a release whose packed agent is wrong: %s", name)
		}
	}
	write(updatesig.PackedFile, pack([]byte("agent")))
	if err := sign(args); err != nil {
		t.Fatal(err)
	}
	payload, _ := os.ReadFile(filepath.Join(dir, updatesig.IndexName))
	sig, _ := os.ReadFile(filepath.Join(dir, updatesig.SigName))
	ix, err := updatesig.Verify(payload, string(sig), []string{pubs})
	if err != nil || ix.Files[updatesig.PackedFile].Size == 0 {
		t.Fatalf("index %+v, %v", ix, err)
	}
}
