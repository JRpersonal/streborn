package usbstick

import "testing"

// fakeShim returns n bytes that start like the real shim: a 32-bit
// little-endian ARM shared object.
func fakeShim(n int) []byte {
	b := make([]byte, n)
	copy(b, "\x7fELF\x01\x01\x01")
	b[16], b[18] = 3, 40
	return b
}

func TestIsShim(t *testing.T) {
	change := func(at int, to byte) []byte {
		b := fakeShim(minShimBytes)
		b[at] = to
		return b
	}
	for _, c := range []struct {
		name string
		data []byte
		want bool
	}{
		{"filled", fakeShim(minShimBytes), true},
		{"empty stub", nil, false},
		{"shorter than an ELF header", []byte("\x7fELF"), false},
		{"cut off", fakeShim(minShimBytes - 1), false},
		{"not ELF", change(0, 'M'), false},
		{"64-bit", change(4, 2), false},
		{"big endian", change(5, 2), false},
		{"an executable, not a shared object", change(16, 2), false},
		{"x86-64", change(18, 62), false},
	} {
		if got := IsShim(c.data); got != c.want {
			t.Errorf("%s: IsShim = %v, want %v", c.name, got, c.want)
		}
	}
}

// The embedded file is either the tracked empty stub or a real shim, never a
// broken build.
func TestEmbeddedShimIsStubOrReal(t *testing.T) {
	data, err := Read(ShimName)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 && !IsShim(data) {
		t.Fatalf("%s holds %d bytes that are not an ARM shared object", ShimName, len(data))
	}
}
