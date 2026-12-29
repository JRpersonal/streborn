package main

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func packed(t *testing.T, b []byte) int64 {
	t.Helper()
	raw, p, err := packedSize(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if raw != int64(len(b)) {
		t.Fatalf("raw = %d, want %d", raw, len(b))
	}
	return p
}

func noise(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(1)).Read(b) //nolint:gosec // test data
	return b
}

// The false alarm this tool exists for: 64 KiB of linker padding.
func TestPaddingCostsNextToNothing(t *testing.T) {
	code := noise(100_000)
	if grew := packed(t, append(bytes.Clone(code), make([]byte, 64<<10)...)) - packed(t, code); grew > 1024 {
		t.Errorf("64 KiB of padding counts as %d bytes", grew)
	}
}

func TestIncompressibleDataCountsInFull(t *testing.T) {
	for _, n := range []int{0, 1, blockSize, blockSize + 1, 3*blockSize - 1} {
		if got := packed(t, noise(n)); got != int64(n) {
			t.Errorf("%d bytes of noise count as %d", n, got)
		}
	}
}

func TestCeiling(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "agent")
	if err := os.WriteFile(f, noise(10_000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(f, 10_000, io.Discard); err != nil {
		t.Errorf("exactly at the ceiling must pass: %v", err)
	}
	if err := run(f, 9_999, io.Discard); err == nil {
		t.Error("one byte over the ceiling must fail")
	}
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(empty, 10, io.Discard); err == nil {
		t.Error("an empty stub must fail, not pass as tiny")
	}
}
