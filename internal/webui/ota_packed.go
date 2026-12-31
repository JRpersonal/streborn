package webui

// A gzip-packed agent update.
//
// The apps send the agent packed when /api/agent/version says agentUpload=gzip-1.
// About 8 MB then wait in RAM instead of 19, which every speaker has room for:
// the transfer is complete and both hashes are checked before the Spotify
// engine goes or the flash changes.
//
// On a small flash the old and the new agent side by side leave next to
// nothing free (0.3 MB measured on a Portable). There the packed file itself is
// installed first, under the agent's own name. It is a program: packedHeader, a
// sh script, in front of the gzip data. Started, by run.sh, a watchdog or a
// helper, it unpacks itself next to itself, checks the hash, renames the result
// over itself and runs it. So
//
//   - every change of the agent's path is one rename of a synced and verified
//     file, and at every moment that path holds something that runs: the old
//     agent, the packed new one, or the new one. A power cut anywhere is
//     finished by the next start;
//   - run.sh needs to know nothing about it, so no speaker depends on a boot
//     script it may not have yet;
//   - the old agent's blocks, pinned while it runs, are free by the time the
//     unpacked one is written, so the flash never holds two unpacked agents.
//
// The speaker's own sh, dd, gzip and sha256sum do the unpacking. Nothing
// assumes they are there: the header's str-check runs on the copy in RAM first,
// and without a pass the agent unpacks the update itself, as for a plain one.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// The request headers of a packed upload. The body is one gzip member and
// Content-Length its exact size.
//
// packedRevision is what the agent announces. Raise it when the receiving side
// changes: the app sends packed only to the revisions it lists
// (desktop-app/otapacked.go), so a faulty one can be left out later.
const (
	packedRevision   = "gzip-1"
	packedShaHeader  = "X-STR-Packed-Sha256"
	packedElfSha     = "X-STR-Agent-Sha256"
	packedElfSize    = "X-STR-Agent-Size"
	packedHeaderSize = 4096
	packedMagic      = "#!/bin/sh\n# ST Reborn agent, packed"
)

// packedAgent is what the sender says about a packed upload: the hash and size
// of the gzip data, and of the agent in it.
type packedAgent struct {
	gzSum, sum   string
	gzSize, size int64
}

// valid also keeps anything but a hash out of the script.
func (p *packedAgent) valid() bool {
	return len(p.gzSum) == 64 && len(p.sum) == 64 && strings.Trim(p.gzSum+p.sum, "0123456789abcdef") == "" &&
		p.gzSize > 0 && p.size >= 1024 && p.size <= 30<<20
}

// packedFromRequest returns nil for a plain upload.
func packedFromRequest(r *http.Request) (*packedAgent, bool) {
	if r.Header.Get(packedShaHeader) == "" {
		return nil, true
	}
	size, _ := strconv.ParseInt(r.Header.Get(packedElfSize), 10, 64) // 0 is refused
	p := &packedAgent{gzSum: r.Header.Get(packedShaHeader), sum: r.Header.Get(packedElfSha), gzSize: r.ContentLength, size: size}
	return p, p.valid()
}

// packedHeader is the script in front of the gzip data. str-check only tests
// whether this speaker can unpack it; str-unpack puts the agent in place
// without starting it.
//
// Two of them can be started at once: run.sh's boot watchdog starts another
// agent when the first has not opened its port after 30 s. The later one waits
// for the earlier, which keeps its PID when it becomes the agent, and takes
// over only if that ends. Its own file can be another one by then: it unpacks
// only while the file still carries its hash, and otherwise just starts it.
//
// The wait can last as long as the speaker runs, and an open script is 8 MB of
// flash that a rename cannot free. So the later copy waits as a copy of this
// header in RAM (str-wait). It has the agent's name there as well: whoever
// stops the agent by name (install, uninstall, the swap helper) has to stop
// this one too, or it would start the agent again. STR_WAITED holds the PID
// that has waited, so that a third copy, which waits for this one, is not
// waited for in turn.
//
// str-unpack is followed by a reboot, so it waits only while there is something
// left for it to do, two minutes at most.
//
// Every loop has one plain command as its condition: BusyBox 1.19.0 never leaves
// a "while a && b" whose a fails. str-check goes through the wait's loop for
// that reason; a shell that hangs there does not pass (packedRuns).
//
// put syncs once a second while it writes, so that little of the agent waits in
// memory (see copyStageToNAND).
//
// The sync before it writes commits the deletion of the old agent, so its
// blocks count as free. Without room next to itself it drops the Spotify
// engine, and if that is not enough it runs the agent from RAM and leaves
// itself in place for the next start.
func packedHeader(sum string) []byte {
	s := packedMagic + ` (internal/webui/ota_packed.go).
S=` + sum + `
PATH=$PATH:/usr/sbin:/usr/bin:/sbin:/bin
L=/tmp/streborn-unpack.pid
sum() { sha256sum | cut -c1-64; }
un() { dd if="$0" bs=4096 skip=1 2>/dev/null | gzip -dc 2>/dev/null; }
mine() { dd if="$1" bs=4096 count=1 2>/dev/null | grep -q $S; }
busy() { [ $p != $$ ] && grep -q streborn-armv7l /proc/$p/cmdline 2>/dev/null; }
await() {
  n=0
  while busy; do
    if [ "$2" = str-unpack ]; then
      mine "$1" || return 1
      [ $n -lt 24 ] || return 1
    fi
    n=$((n+1))
    sleep 5
  done
  [ "$2" != str-unpack ] || mine "$1"
}
put() {
  rm -f "$1"
  sync
  while sleep 1; do [ -d /proc/$$ ] || break; sync; done &
  { un > "$1"; } 2>/dev/null
  kill $!
  chmod 755 "$1" && sync || return 1
  { echo 3 > /proc/sys/vm/drop_caches; } 2>/dev/null
  [ "$(sum < "$1")" = $S ] && mv -f "$1" "$2" && sync
}
main() {
  if [ "$1" = str-check ]; then
    p=1; await
    p=$$; await
    [ "$(un | sum)" = $S ]
    return
  fi
  w=/dev/shm/streborn-wait.$$
  if [ "$1" = str-wait ]; then
    p=$2 a=$3
    shift 3
    rm -rf $w
    await "$a" "$1" || return 0
    export STR_WAITED=$$
    exec "$a" "$@"
  fi
  if [ "$STR_WAITED" != $$ ]; then
    p=$(cat $L 2>/dev/null)
    p=${p:-$$}
    { echo $$ > $L; } 2>/dev/null
    if busy && mkdir -p $w && dd if="$0" of=$w/streborn-armv7l bs=4096 count=1 2>/dev/null &&
      mine $w/streborn-armv7l && chmod 755 $w/streborn-armv7l; then
      exec $w/streborn-armv7l str-wait $p "$0" "$@"
    fi
    rm -rf $w
    await "$0" "$1" || return 0
  fi
  r=/dev/shm/streborn-packed
  rm -rf $r
  if mine "$0" && ! put "$0.new" "$0"; then
    rm -f "$0.new"
    d=${0%/*}
    { echo "$(date): packed agent: could not unpack next to itself" >> "$d/../setup.log"; } 2>/dev/null
    [ -f "$d/go-librespot" ] && { echo unpack > "$d/../engine-dropped-for-update"; } 2>/dev/null
    rm -f "$d/go-librespot" "$d/go-librespot.sha256"
    sync
    if ! put "$0.new" "$0"; then
      rm -f "$0.new"
      [ "$1" = str-unpack ] && return 1
      mkdir -p $r
      put $r/new $r/streborn-armv7l && exec $r/streborn-armv7l "$@"
      rm -rf $r
      return 1
    fi
  fi
  [ "$1" = str-unpack ] || exec "$0" "$@"
}
main "$@"
exit
`
	return append([]byte(s), bytes.Repeat([]byte("\n"), packedHeaderSize-len(s))...)
}

// isPackedFile reports whether path is a packed agent rather than a binary.
func isPackedFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	b := make([]byte, len(packedMagic))
	_, err = io.ReadFull(f, b)
	return err == nil && string(b) == packedMagic
}

// unpacker yields the agent in a packed upload. It ends in io.EOF only when the
// gzip data and the agent have the announced hashes (which cover their sizes)
// and nothing follows; it never yields more than the announced size.
type unpacker struct {
	_      [0]func() // never compared; saves the generated code for it
	p      *packedAgent
	in     *bufio.Reader
	zr     *gzip.Reader
	gzH, h hash.Hash
	left   int64
	err    error
}

func newUnpacker(src io.Reader, p *packedAgent) *unpacker {
	u := &unpacker{p: p, gzH: newSHA256(), h: newSHA256(), left: p.size}
	u.in = bufio.NewReader(io.TeeReader(src, u.gzH))
	return u
}

var errPackedDamaged = errors.New("the packed update is damaged")

func (u *unpacker) Read(b []byte) (n int, err error) {
	if u.err != nil {
		return 0, u.err
	}
	if u.zr == nil {
		if u.zr, u.err = gzip.NewReader(u.in); u.err != nil {
			return 0, u.err
		}
		u.zr.Multistream(false)
	}
	n, u.err = u.zr.Read(b)
	u.left -= int64(n)
	u.h.Write(b[:n])
	if u.left < 0 {
		u.err = errPackedDamaged
	}
	if u.err == nil {
		return n, nil
	}
	if errors.Is(u.err, io.EOF) {
		if _, extra := u.in.ReadByte(); extra != nil && u.left == 0 && hexSum(u.gzH) == u.p.gzSum && hexSum(u.h) == u.p.sum {
			return n, io.EOF
		}
		u.err = errPackedDamaged
	}
	return 0, u.err
}

// hexSum and newSHA256 exist once instead of inlined at every caller: the agent
// has little room to grow.
func hexSum(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)) }

//go:noinline
func newSHA256() hash.Hash { return sha256.New() }

// unpackToNAND writes the agent inside the packed stage into out, in the same
// synced steps as copyStageToNAND, and closes it. Without out it only checks
// the stage.
func unpackToNAND(stage string, out *os.File, p *packedAgent, buf []byte) error {
	defer func() { _ = out.Close() }() // a second close, or one of nil, is only an error
	f, err := os.Open(stage)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if _, err = f.Seek(packedHeaderSize, io.SeekStart); err != nil {
		return err
	}
	u := newUnpacker(f, p)
	if out == nil {
		_, err = io.CopyBuffer(io.Discard, u, buf)
		return err
	}
	return writeNANDSteps(u, out, buf)
}

// packedRuns proves that this speaker's own tools unpack the file.
func packedRuns(path string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return exec.CommandContext(ctx, "sh", path, "str-check").Run() == nil
}

// unpackThenReboot is the end of an update script on a speaker that reboots:
// the packed agent unpacks now, not during the boot. A second upload can have
// put a plain agent there by now, which must not be started.
func unpackThenReboot(dst string) string {
	dst = shQuote(dst)
	return `[ "$(dd if=` + dst + ` bs=2 count=1 2>/dev/null)" = '#!' ] && ` + dst + " str-unpack\nsync\nreboot"
}

// rebootUnpacked hands over to a helper that waits for this agent to end,
// which frees its blocks, unpacks the new one and reboots. False when no helper
// started: a plain reboot does then, and the boot unpacks.
func (s *Server) rebootUnpacked(dst string) bool {
	return s.handOverToScript(waitForExitLines(os.Getpid())+unpackThenReboot(dst), "the helper unpacks the new agent and reboots the speaker")
}
