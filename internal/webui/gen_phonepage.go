//go:build ignore

// gen_phonepage writes assets/index.html.gz, the phone remote as the agent
// embeds it, from assets/index.html, the source that is edited. Run it with
// `go generate ./internal/webui` (or `make phone-page`, which the agent build
// targets already do) after every change to index.html; the webui tests fail
// while the two disagree.
//
// The file is laid out by internal/gzsplice: the page up to the end of the
// <title> line is stored, the rest is deflated, so the agent can stamp the
// speaker's name into the head without compressing the page on the box.
//
// The comment lines of the page's scripts and style sheet are left out, as empty
// lines (internal/jscomments): they took a fifth of the compressed page.
//
// It leaves an up-to-date file alone, so the committed bytes only change when
// the page does, not whenever a newer Go compresses a little differently.
package main

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"

	"github.com/JRpersonal/streborn/internal/gzsplice"
	"github.com/JRpersonal/streborn/internal/jscomments"
)

const (
	src = "assets/index.html"
	dst = "assets/index.html.gz"
)

// splitPoint ends the head after the line holding </title>. Every string the
// agent rewrites per speaker (renderIndexPage) has to lie before it.
func splitPoint(page []byte) (int, error) {
	i := bytes.Index(page, []byte("</title>"))
	if i < 0 {
		return 0, fmt.Errorf("%s has no </title>", src)
	}
	if nl := bytes.IndexByte(page[i:], '\n'); nl >= 0 {
		return i + nl + 1, nil
	}
	return len(page), nil
}

func upToDate(page []byte, split int) bool {
	gz, err := os.ReadFile(dst)
	if err != nil {
		return false
	}
	f, err := gzsplice.Parse(gz)
	if err != nil || !bytes.Equal(f.Head(), page[:split]) {
		return false
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return false
	}
	got, err := io.ReadAll(zr)
	return err == nil && bytes.Equal(got, page)
}

func main() {
	page, err := os.ReadFile(src)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	page, err = jscomments.StripPage(page)
	if err != nil {
		fmt.Fprintln(os.Stderr, src+":", err)
		os.Exit(1)
	}
	split, err := splitPoint(page)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if upToDate(page, split) {
		return
	}
	gz, err := gzsplice.Build(page, split)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(dst, gz, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%s: %d bytes from %d (head %d bytes)\n", dst, len(gz), len(page), split)
}
