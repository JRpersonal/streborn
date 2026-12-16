package gzsplice

import (
	"bytes"
	"compress/gzip"
	"hash/crc32"
	"io"
	"math/rand/v2"
	"strings"
	"testing"
)

func gunzip(t *testing.T, gz []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	zr.Multistream(false)
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gzip did not decode (a CRC or length error lands here): %v", err)
	}
	return out
}

func samplePage(n int) []byte {
	var b strings.Builder
	b.WriteString("<!doctype html>\n<head>\n<title>ST Reborn</title>\n")
	r := rand.New(rand.NewPCG(1, 2))
	words := []string{"preset", "volume", "station", "<div class=\"x\">", "function(){", "\n"}
	for b.Len() < n {
		b.WriteString(words[r.IntN(len(words))])
	}
	return []byte(b.String())
}

func TestCombineMatchesTheCRCOfTheConcatenation(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for _, sizes := range [][2]int{{0, 0}, {0, 5}, {5, 0}, {1, 1}, {600, 1 << 20}, {70000, 3}, {13, 65537}} {
		a := make([]byte, sizes[0])
		b := make([]byte, sizes[1])
		for i := range a {
			a[i] = byte(r.Uint32())
		}
		for i := range b {
			b[i] = byte(r.Uint32())
		}
		want := crc32.ChecksumIEEE(append(append([]byte{}, a...), b...))
		got := crc32Combine(crc32.ChecksumIEEE(a), crc32.ChecksumIEEE(b), int64(len(b)))
		if got != want {
			t.Errorf("combine %v: got %08x, want %08x", sizes, got, want)
		}
	}
}

// The built file is plain gzip to any reader, and Parse finds the head in it.
func TestBuildIsOrdinaryGzip(t *testing.T) {
	page := samplePage(300_000)
	split := bytes.Index(page, []byte("</title>\n")) + len("</title>\n")
	gz, err := Build(page, split)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gunzip(t, gz), page) {
		t.Fatal("built file does not inflate to the page")
	}
	if len(gz) >= len(page)/2 {
		t.Errorf("built file is %d bytes for a %d byte page; the tail is not compressed", len(gz), len(page))
	}
	f, err := Parse(gz)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.Head(), page[:split]) {
		t.Errorf("head = %q, want %q", f.Head(), page[:split])
	}
	if f.Size() != len(page) {
		t.Errorf("Size = %d, want %d", f.Size(), len(page))
	}
	if !bytes.Equal(f.Gzip(), gz) {
		t.Error("Gzip is not the file parsed")
	}
}

// A new head of any length, including one over a stored block's 64 KiB and an
// empty one, inflates to the new head plus the original tail with a trailer
// gzip accepts.
func TestWithHeadSplicesWithoutRecompressing(t *testing.T) {
	page := samplePage(200_000)
	split := bytes.Index(page, []byte("</title>\n")) + len("</title>\n")
	gz, err := Build(page, split)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(gz)
	if err != nil {
		t.Fatal(err)
	}
	heads := [][]byte{
		bytes.Replace(f.Head(), []byte("ST Reborn"), []byte("Küche &amp; Bad"), 1),
		f.Head(),
		{},
		bytes.Repeat([]byte("x"), 70_000),
	}
	for _, head := range heads {
		out := f.WithHead(head)
		want := append(append([]byte{}, head...), page[split:]...)
		if got := gunzip(t, out); !bytes.Equal(got, want) {
			t.Errorf("head of %d bytes: spliced file inflates to %d bytes, want %d", len(head), len(got), len(want))
		}
		if f.SizeWithHead(head) != len(want) {
			t.Errorf("SizeWithHead = %d, want %d", f.SizeWithHead(head), len(want))
		}
		// The splice parses again, so a spliced file is as good as a built one.
		g, err := Parse(out)
		if err != nil {
			t.Fatalf("spliced file does not parse: %v", err)
		}
		if !bytes.Equal(g.Head(), head) {
			t.Error("spliced file's head is not the new head")
		}
	}
	if !bytes.Equal(f.WithHead(f.Head()), gz) {
		t.Error("splicing the original head back in did not reproduce the file byte for byte")
	}
}

func TestBuildWithAnEmptyHeadOrTail(t *testing.T) {
	page := samplePage(1000)
	for _, split := range []int{0, len(page)} {
		gz, err := Build(page, split)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gunzip(t, gz), page) {
			t.Errorf("split %d: does not inflate to the page", split)
		}
		f, err := Parse(gz)
		if err != nil {
			t.Fatalf("split %d: %v", split, err)
		}
		if !bytes.Equal(gunzip(t, f.WithHead([]byte("new"))), append([]byte("new"), page[split:]...)) {
			t.Errorf("split %d: splice is wrong", split)
		}
	}
	if _, err := Build(page, len(page)+1); err == nil {
		t.Error("a split past the end was accepted")
	}
}

// An ordinary gzip file is refused rather than misread: its first block is not
// a stored one (or its header carries flags).
func TestParseRefusesOrdinaryGzip(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(samplePage(5000))
	_ = zw.Close()
	if _, err := Parse(buf.Bytes()); err == nil {
		t.Error("an ordinary gzip file parsed as spliceable")
	}
	if _, err := Parse([]byte("not gzip at all, not even close")); err == nil {
		t.Error("garbage parsed")
	}
	if _, err := Parse(nil); err == nil {
		t.Error("empty input parsed")
	}
}
