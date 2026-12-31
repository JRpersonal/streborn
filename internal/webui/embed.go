package webui

import (
	_ "embed"
	"time"
)

const shutdownTimeout = 5 * time.Second

// iconPNG is the STR app icon, served at /icon.png for the favicon, the iOS
// apple-touch-icon and the PWA manifest, so a phone that saves the page to its
// home screen gets a proper STR icon.
//
//go:embed assets/icon.png
var iconPNG []byte

// iconLargePNG is the 1024x1024 STR icon, served at /icon-large.png and declared
// in the PWA manifest so Android has an icon >= 512px, its bar for offering an
// installable home-screen app rather than only a bookmark. Small (~24 KB).
//
//go:embed assets/icon-large.png
var iconLargePNG []byte

// indexHTMLGz is the self-contained controller page the agent serves on "/",
// gzip-compressed. It is the phone remote: a mobile-first page (no desktop app
// needed) that drives the box over the same REST API the desktop app uses. It
// is PWA-capable (save to home screen), shows volume + input + presets +
// transport, links to the other STR speakers on the network, and is branded as
// ST Reborn.
//
// The source is assets/index.html; the agent embeds only the compressed copy,
// assets/index.html.gz, generated from it by gen_phonepage.go without the
// comment lines of its scripts and style sheet. The page is over 1 MB of text and compresses to
// under a third, and speakers with 27 MB of NAND have little room left for the
// agent. The file is laid out by
// internal/gzsplice so the speaker's name can be stamped into its head without
// inflating it (renderIndexPage). TestPhonePageGzMatchesTheSource fails when
// the two files disagree.
//
//go:generate go run gen_phonepage.go
//go:embed assets/index.html.gz
var indexHTMLGz []byte
