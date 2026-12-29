package gzembed

import (
	"bytes"
	"compress/gzip"
	"testing"
)

func pack(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInflate(t *testing.T) {
	want := []byte("roots and buttons")
	gz := pack(t, want)
	if got, err := Inflate(gz); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("Inflate = %q, %v", got, err)
	}
	if _, err := Inflate(gz[:len(gz)-6]); err == nil {
		t.Error("a cut-off file must be an error, not a shorter content")
	}
	if _, err := Inflate([]byte("not gzip")); err == nil {
		t.Error("a file that is not gzip must be an error")
	}
	if _, err := Inflate(pack(t, make([]byte, maxInflated+1))); err == nil {
		t.Error("content past the limit must be an error, not cut off")
	}
}
