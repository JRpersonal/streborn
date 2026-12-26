#!/bin/sh
# Prepares a JRpersonal/go-librespot clone for the STR-LEAN build (pure Go,
# CGO_ENABLED=0, GOARM=5 softfloat). Shared by go-librespot.yml and
# release.yml so the two engine builds cannot drift apart.
#
# Expects to run from the STR repo root with the fork cloned into
# ./go-librespot. Drops the cgo code paths STR never executes and stubs the
# symbols the rest of the build references, so the packages still compile:
#   - ALSA output driver: STR drives playback through the pipe_passthrough
#     backend only (no functional loss, and Alpine never had a static
#     libasound anyway);
#   - Vorbis decoder (xlab/vorbis-go -> libvorbis/libogg): passthrough hands
#     the raw Ogg to the pipe, the decoder is never constructed;
#   - FLAC decoder (inline cgo -> libFLAC): unreachable, the cgo-free patch
#     pins the format selection to Vorbis under passthrough;
#   - MP3 decoder (inline cgo -> libmpg123, upstream 2026-08): same story as
#     FLAC, only Vorbis is ever selected under passthrough.
# The stubs return a clear error should any future code path still try to
# construct a decoder. Then applies the cgo-free patch (pure-Go Ogg
# metadata-page parser + the passthrough-pins-Vorbis guard, with tests).
#
# Finally it drops two pure-Go dependencies STR never uses, for size alone
# (the speaker has only a few MB of NAND left, and the engine is the largest
# file STR puts there):
#   - godbus/dbus, linked for the MPRIS server and the avahi zeroconf
#     backend. STR sets neither mpris_enabled nor zeroconf_backend: avahi
#     (the box has no D-Bus session bus and no avahi-daemon; the engine's
#     built-in mDNS responder advertises Spotify Connect, and playback is
#     driven through the local API). Beyond its own ~1 MB, dbus calls
#     reflect.Value.Method, which switches off the linker's dead-method
#     elimination for the WHOLE binary: dropping it saves about 3.2 MB.
#     On linux the MPRIS server becomes the same no-op DummyServer every
#     other non-darwin platform already gets, and the avahi backend becomes
#     a stub that refuses to start with a clear error.
#   - jfreymuth/pulse, the PulseAudio output driver (STR writes
#     audio_backend: pipe + passthrough). Replaced by an error stub like the
#     ALSA one above.
# The script fails the build if any .go file still imports either package,
# so an upstream merge that adds a new use cannot silently bring them back.
set -eu

rm -f go-librespot/output/driver-alsa.go go-librespot/output/mixer-alsa.go \
      go-librespot/vorbis/decoder.go go-librespot/flac/decoder.go \
      go-librespot/mp3/decoder.go

cat > go-librespot/output/driver-alsa-noalsa.go <<'GO'
//go:build !android && !darwin && !js && !windows && !nintendosdk

package output

import "fmt"

func newAlsaOutput(*NewOutputOptions) (Output, error) {
	return nil, fmt.Errorf("alsa backend not compiled in this build")
}
GO

cat > go-librespot/vorbis/decoder-stub.go <<'GO'
package vorbis

import (
	"errors"

	librespot "github.com/devgianlu/go-librespot"
)

const DataChunkSize = 4096

var errNoDecoder = errors.New("vorbis decoder not compiled in this build (pipe passthrough only)")

type Decoder struct {
	SampleRate int32
	Channels   int32
}

func New(librespot.Logger, librespot.SizedReadAtSeeker, *MetadataPage, float32) (*Decoder, error) {
	return nil, errNoDecoder
}

func (d *Decoder) Read([]float32) (int, error) { return 0, errNoDecoder }

func (d *Decoder) SetPositionMs(int64) error { return errNoDecoder }

func (d *Decoder) PositionMs() int64 { return 0 }

func (d *Decoder) Close() {}
GO

cat > go-librespot/flac/decoder-stub.go <<'GO'
package flac

import (
	"errors"

	librespot "github.com/devgianlu/go-librespot"
)

var errNoDecoder = errors.New("flac decoder not compiled in this build (pipe passthrough only)")

type Decoder struct {
	SampleRate int32
	Channels   int32
	BitDepth   int32
}

func New(librespot.Logger, librespot.SizedReadAtSeeker, float32) (*Decoder, error) {
	return nil, errNoDecoder
}

func (d *Decoder) Read([]float32) (int, error) { return 0, errNoDecoder }

func (d *Decoder) SetPositionMs(int64) error { return errNoDecoder }

func (d *Decoder) PositionMs() int64 { return 0 }

func (d *Decoder) Close() error { return nil }
GO

cat > go-librespot/mp3/decoder-stub.go <<'GO'
package mp3

import (
	"errors"

	librespot "github.com/devgianlu/go-librespot"
)

var errNoDecoder = errors.New("mp3 decoder not compiled in this build (pipe passthrough only)")

type Decoder struct {
	SampleRate int32
	Channels   int32
}

func New(librespot.Logger, librespot.SizedReadAtSeeker, float32) (*Decoder, error) {
	return nil, errNoDecoder
}

func (d *Decoder) Read([]float32) (int, error) { return 0, errNoDecoder }

func (d *Decoder) SetPositionMs(int64) error { return errNoDecoder }

func (d *Decoder) PositionMs() int64 { return 0 }

func (d *Decoder) Close() error { return nil }
GO

git -C go-librespot apply --stat ../.github/patches/go-librespot-cgo-free.patch
git -C go-librespot apply ../.github/patches/go-librespot-cgo-free.patch

# --- Size: drop godbus/dbus (MPRIS + avahi) and jfreymuth/pulse -----------

rm -f go-librespot/mpris/server.go go-librespot/mpris/interfaces.go \
      go-librespot/mpris/server_test.go \
      go-librespot/zeroconf/backend_avahi.go \
      go-librespot/output/driver-pulseaudio.go

# replace_or_fail FILE SED_EXPR NEEDLE: applies SED_EXPR in place and fails
# unless NEEDLE (a fixed string) is present afterwards, so upstream drift in
# the lines being rewritten stops the build instead of slipping through.
replace_or_fail() {
	sed -i "$2" "$1"
	if ! grep -qF "$3" "$1"; then
		echo "lean-prep: rewrite of $1 did not apply ($2), upstream changed?" >&2
		exit 1
	fi
}

# MPRIS on linux: use the no-op fallback server other platforms get. mpris_
# enabled stays a valid config key; set to true it logs a warning and runs
# without MPRIS, exactly as on Windows.
replace_or_fail go-librespot/mpris/fallback-server.go \
	's#^//go:build !linux && !darwin$#//go:build !darwin#' \
	'//go:build !darwin'

# The two dbus types the remaining mpris/daemon code names, as local types.
cat > go-librespot/mpris/dbus-types-stub.go <<'GO'
package mpris

// Error stands in for dbus.Error: the daemon still fills one in to answer an
// MPRIS command, but with the D-Bus server stubbed out nothing ever reads it.
type Error struct {
	Name string
	Body []interface{}
}

// ObjectPath stands in for dbus.ObjectPath (a plain string there as well).
type ObjectPath string

// IsValid is a loose version of dbus.ObjectPath.IsValid; with no D-Bus
// server no path ever arrives here.
func (o ObjectPath) IsValid() bool { return len(o) > 0 && o[0] == '/' }
GO
sed -i '\#"github.com/godbus/dbus/v5"#d' go-librespot/mpris/model.go
replace_or_fail go-librespot/mpris/model.go 's#\*dbus\.Error#*Error#' 'Err *Error'
replace_or_fail go-librespot/mpris/model.go 's#dbus\.ObjectPath#ObjectPath#' 'ObjectPath ObjectPath'
sed -i '\#"github.com/godbus/dbus/v5"#d' go-librespot/daemon/player.go
replace_or_fail go-librespot/daemon/player.go 's#&dbus\.Error{}#\&mpris.Error{}#' '&mpris.Error{}'

cat > go-librespot/zeroconf/backend_avahi-stub.go <<'GO'
package zeroconf

import (
	"errors"

	librespot "github.com/devgianlu/go-librespot"
)

var errNoAvahi = errors.New("avahi zeroconf backend not compiled in this build (use zeroconf_backend: builtin)")

// AvahiRegistrar is never constructed: NewAvahiRegistrar always fails, so
// zeroconf_backend: avahi stops the engine with a clear error.
type AvahiRegistrar struct{}

func NewAvahiRegistrar(librespot.Logger) (*AvahiRegistrar, error) { return nil, errNoAvahi }

func (a *AvahiRegistrar) Version() string { return "" }

func (a *AvahiRegistrar) Register(string, string, string, int, []string) error { return errNoAvahi }

func (a *AvahiRegistrar) UpdateName(string) error { return errNoAvahi }

func (a *AvahiRegistrar) Shutdown() {}
GO

cat > go-librespot/output/driver-pulseaudio-stub.go <<'GO'
package output

import "fmt"

func newPulseAudioOutput(*NewOutputOptions) (Output, error) {
	return nil, fmt.Errorf("pulseaudio backend not compiled in this build")
}
GO

if grep -rlE '"github.com/(godbus/dbus|jfreymuth/pulse)' --include='*.go' go-librespot; then
	echo "lean-prep: the files above still import godbus/dbus or jfreymuth/pulse; stub them too" >&2
	exit 1
fi

# Every optional engine feature the agent asks for has to be in this source.
# token_for_account was used by the agent for two weeks while its engine change
# sat in an open pull request; the agent then quietly does without, and nobody
# notices (field 2026-12-26).
features=$(sed -nE 's/^const engineFeature[A-Za-z]+ *= *"([a-z_]+)".*/\1/p' internal/spotify/*.go)
if [ -z "$features" ]; then
	echo "lean-prep: found no engineFeature constants in internal/spotify; was the naming changed?" >&2
	exit 1
fi
for feature in $features; do
	if ! grep -rqE "^const ApiFeature[A-Za-z]+ *= *\"$feature\"" --include='*.go' go-librespot/daemon; then
		echo "lean-prep: the agent needs the engine feature $feature, which this go-librespot does not have; merge its change into the fork first" >&2
		exit 1
	fi
done
