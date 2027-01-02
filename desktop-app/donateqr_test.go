package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	qrcode "github.com/skip2/go-qrcode"
)

// The PayPal QR code inside the PayPal button is a fixed drawing in the
// frontend (frontend/src/donateqr.js). This proves that it encodes the link
// the button opens (DONATE_URLS.paypal in frontend/src/donate.js) in capitals,
// which need fewer modules and open the same page. After a change of that link
// the failure prints the new path to paste.
func TestPayPalQREncodesTheButtonsLink(t *testing.T) {
	link := jsMatch(t, "frontend/src/donate.js", `(?m)^  paypal: '([^']+)',`)
	got := jsMatch(t, "frontend/src/donateqr.js", `(?m)^const PAYPAL_QR_PATH = '([^']*)';`)

	q, err := qrcode.New(strings.ToUpper(link), qrcode.Low)
	if err != nil {
		t.Fatal(err)
	}
	q.DisableBorder = true
	bitmap := q.Bitmap()
	if len(bitmap) != 21 {
		t.Fatalf("%s needs %d modules; the button has room for 21", link, len(bitmap))
	}
	var want strings.Builder
	for y, row := range bitmap {
		for x := 0; x < len(row); x++ {
			if !row[x] {
				continue
			}
			start := x
			for x < len(row) && row[x] {
				x++
			}
			fmt.Fprintf(&want, "M%d %dh%dv1h-%dz", start+2, y+2, x-start, x-start) // the quiet zone
		}
	}
	if got != want.String() {
		t.Errorf("the QR code does not encode %s; PAYPAL_QR_PATH must be\n%s", link, want.String())
	}
}

func jsMatch(t *testing.T, file, pattern string) string {
	t.Helper()
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(pattern).FindSubmatch(src)
	if m == nil {
		t.Fatalf("%s: nothing matches %s", file, pattern)
	}
	return string(m[1])
}
