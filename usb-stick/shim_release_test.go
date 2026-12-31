//go:build release_assert

package usbstick

import "testing"

// Every release job runs this package with -tags=release_assert after it has
// copied the workflow-built shim over the tracked empty stub. It reads the
// go:embed copy, so it proves what the app built next carries.
func TestShimEmbedIsFilledInReleaseBuild(t *testing.T) {
	data, err := Read(ShimName)
	if err != nil {
		t.Fatal(err)
	}
	if !IsShim(data) {
		t.Fatalf("%s is not a filled ARM shim (%d bytes): the release would ship without it. "+
			"The shim must be copied into usb-stick/ before this test and before the app is built.", ShimName, len(data))
	}
	t.Logf("%s embedded, %d bytes", ShimName, len(data))
}
