package main

// The agent update, gzip-packed. A speaker that says agentUpload=gzip-1 on
// /api/agent/version takes it that way (internal/webui/ota_packed.go): less
// than half the bytes on the air, and few enough to wait in the speaker's
// memory until they are complete and verified. Every other speaker gets the
// plain binary.

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
)

// packedAgent is the packed binary and the request headers that describe it.
type packedAgent struct {
	gz     []byte
	header http.Header
}

func packAgent(bin []byte) (*packedAgent, error) {
	var b bytes.Buffer
	zw, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(bin); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	sum := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	h := http.Header{}
	h.Set("X-STR-Packed-Sha256", sum(b.Bytes()))
	h.Set("X-STR-Agent-Sha256", sum(bin))
	h.Set("X-STR-Agent-Size", strconv.Itoa(len(bin)))
	return &packedAgent{gz: b.Bytes(), header: h}, nil
}

// The off switch. packedRevisions are the receiving sides (agentUpload) that
// get the update packed; take one out when it turns out to be faulty, or name
// single agent versions in packedNotTo. They then get the plain binary.
var (
	packedRevisions = map[string]bool{"gzip-1": true}
	packedNotTo     = map[string]bool{}
)

func takesPacked(v map[string]string) bool {
	return packedRevisions[v["agentUpload"]] && !packedNotTo[v["version"]]
}

// packForSpeaker packs bin when the speaker says it takes that, and returns nil
// when it does not or cannot be asked: then the plain binary goes out.
func (a *App) packForSpeaker(host string, port int, bin []byte) *packedAgent {
	v, err := a.BoxAgentVersion(host, port)
	if err != nil || !takesPacked(v) {
		return nil
	}
	p, err := packAgent(bin)
	if err != nil {
		return nil
	}
	a.recordOTA(host, fmt.Sprintf("sending the agent packed: %d of %d bytes", len(p.gz), len(bin)))
	return p
}
