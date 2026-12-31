package sticksetup

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	usbstick "github.com/JRpersonal/streborn/usb-stick"
)

// testShim looks like the real shim: a 32-bit ARM shared object.
func testShim() []byte {
	b := make([]byte, 8192)
	copy(b, "\x7fELF\x01\x01\x01")
	b[16], b[18] = 3, 40
	return b
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := Logger
	Logger = slog.New(slog.NewTextHandler(&buf, nil))
	t.Cleanup(func() { Logger = old })
	return &buf
}

// A build whose shim slot holds only the empty stub (or a broken file) writes
// everything else and says so in the log; a filled shim is written as it is.
func TestWalkStickTemplatesSkipsAnUnfilledShim(t *testing.T) {
	for _, c := range []struct {
		name string
		shim []byte
		want bool
	}{
		{"empty stub", nil, false},
		{"broken build", []byte("not a shim"), false},
		{"filled", testShim(), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			logged := captureLog(t)
			src := fstest.MapFS{
				"run.sh":          {Data: []byte("#!/bin/sh\n")},
				"files.go":        {Data: []byte("package usbstick\n")},
				usbstick.ShimName: {Data: c.shim},
			}
			got := map[string][]byte{}
			if err := walkStickTemplates(src, func(name string, data []byte) error {
				got[name] = data
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if _, ok := got["run.sh"]; !ok {
				t.Error("run.sh is missing")
			}
			if _, ok := got["files.go"]; ok {
				t.Error("Go source must not reach a stick")
			}
			data, ok := got[usbstick.ShimName]
			if ok != c.want || (ok && !bytes.Equal(data, c.shim)) {
				t.Errorf("shim handed out: %v (%d bytes), want %v", ok, len(data), c.want)
			}
			if warned := strings.Contains(logged.String(), usbstick.ShimName); warned == c.want {
				t.Errorf("warning logged: %v, want %v: %q", warned, !c.want, logged)
			}
		})
	}
}

// The two public writers, with whatever this build embeds: a good shim on the
// stick is never replaced by the stub, and the set for the speaker never
// carries an unusable one.
func TestWritersNeverHandOutTheShimStub(t *testing.T) {
	captureLog(t)
	embedded, err := usbstick.Read(usbstick.ShimName)
	if err != nil {
		t.Fatal(err)
	}
	filled := usbstick.IsShim(embedded)

	dir := t.TempDir()
	path := filepath.Join(dir, usbstick.ShimName)
	want := testShim()
	if err := os.WriteFile(path, want, 0o644); err != nil {
		t.Fatal(err)
	}
	written, err := WriteStickFiles(dir, []byte("agent"), nil, "v1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if filled {
		want = embedded
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
		t.Errorf("shim on the stick is %d bytes (err %v), want %d", len(got), err, len(want))
	}
	listed := false
	for _, n := range written {
		listed = listed || n == usbstick.ShimName
	}
	if listed != filled {
		t.Errorf("shim in the written list: %v, want %v", listed, filled)
	}

	files, err := StickFileSet([]byte("agent"), nil, "v1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if data, ok := files[usbstick.ShimName]; ok != filled || (ok && !usbstick.IsShim(data)) {
		t.Errorf("shim in the speaker's file set: %v (%d bytes), want %v", ok, len(data), filled)
	}

	// The firmware ladder still takes a shim off a stick, also in a dev build.
	found := false
	for _, n := range PayloadFileNames() {
		found = found || n == usbstick.ShimName
	}
	if !found {
		t.Errorf("PayloadFileNames lost %s", usbstick.ShimName)
	}
}
