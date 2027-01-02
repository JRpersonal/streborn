package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	qrcode "github.com/skip2/go-qrcode"
)

// The PayPal QR code beside the PayPal button is a fixed drawing in the
// frontend (frontend/src/donateqr.js). This proves that it encodes exactly the
// link the button opens (DONATE_URLS.paypal in frontend/src/donate.js). After a
// change of that link the failure prints the new path to paste.
func TestPayPalQREncodesTheButtonsLink(t *testing.T) {
	link := jsMatch(t, "frontend/src/donate.js", `(?m)^  paypal: '([^']+)',`)
	got := jsMatch(t, "frontend/src/donateqr.js", `(?m)^const PAYPAL_QR_PATH = '([^']+)';`)
	size := jsMatch(t, "frontend/src/donateqr.js", `(?m)^const PAYPAL_QR_SIZE = (\d+);`)

	q, err := qrcode.New(link, qrcode.Medium)
	if err != nil {
		t.Fatal(err)
	}
	bitmap := q.Bitmap() // the quiet zone of 4 modules included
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
			fmt.Fprintf(&want, "M%d %dh%dv1h-%dz", start, y, x-start, x-start)
		}
	}
	if s := fmt.Sprint(len(bitmap)); size != s {
		t.Errorf("PAYPAL_QR_SIZE = %s, want %s", size, s)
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
