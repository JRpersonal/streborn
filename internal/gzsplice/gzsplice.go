// Package gzsplice builds and serves a gzip file whose first few hundred bytes
// can be swapped at runtime without compressing anything again.
//
// The agent embeds the phone remote (internal/webui/assets/index.html, over
// 1 MB of HTML and JavaScript) gzip-compressed, which keeps ~0.75 MB out of the
// speaker binary. But the page is not served as it ships: the speaker's name is
// stamped into its <title> and apple-mobile-web-app-title, which sit in the
// first lines. Inflating the page, editing it and deflating it again on the box
// would cost seconds of CPU and a few MB of RAM on a speaker that has neither.
//
// So the file is laid out to be spliced. It is one ordinary gzip member (any
// gzip reader takes it as is):
//
//	gzip header        10 bytes, no optional fields
//	head               the first bytes of the page as deflate STORED blocks
//	empty stored block 00 00 00 ff ff, the marker where the head ends
//	tail               the rest of the page, its own deflate stream, final block
//	trailer            CRC-32 and length of the whole page
//
// The tail is compressed with a fresh compressor, so none of its back
// references reach into the head, and it starts on a byte boundary because a
// stored block always ends on one. Replacing the head is therefore a copy:
// write a new header and new stored blocks, append the tail bytes unchanged,
// and fix up the trailer, whose CRC is combined from the new head's CRC and
// the tail's (see crc32Combine), never computed over the inflated page.
package gzsplice

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
)

// header is a gzip member header with no optional fields: deflate, no flags,
// no modification time (so the build is reproducible), maximum compression,
// unknown OS.
var header = []byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 2, 0xff}

// headEnd is an empty, non-final stored block: the marker between head and
// tail. Every head block carries at least one byte, so this cannot be one.
var headEnd = []byte{0, 0, 0, 0xff, 0xff}

const maxStored = 0xffff

// Build lays out page as a spliceable gzip member with page[:split] as the
// head. The head should be short (it is stored, not compressed) and must hold
// every byte that WithHead will later change.
func Build(page []byte, split int) ([]byte, error) {
	if split < 0 || split > len(page) {
		return nil, fmt.Errorf("gzsplice: split %d outside a page of %d bytes", split, len(page))
	}
	if uint64(len(page)) > 1<<32-1 {
		return nil, errors.New("gzsplice: page too large for a gzip trailer")
	}
	var out bytes.Buffer
	out.Write(header)
	appendStored(&out, page[:split])
	zw, err := flate.NewWriter(&out, flate.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(page[split:]); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	appendTrailer(&out, crc32.ChecksumIEEE(page), uint32(len(page)))
	return out.Bytes(), nil
}

// appendStored writes head as non-final stored blocks followed by the empty
// marker block.
func appendStored(out *bytes.Buffer, head []byte) {
	for len(head) > 0 {
		n := min(len(head), maxStored)
		var hdr [5]byte
		binary.LittleEndian.PutUint16(hdr[1:], uint16(n))
		binary.LittleEndian.PutUint16(hdr[3:], ^uint16(n))
		out.Write(hdr[:])
		out.Write(head[:n])
		head = head[n:]
	}
	out.Write(headEnd)
}

func appendTrailer(out *bytes.Buffer, crc, size uint32) {
	var t [8]byte
	binary.LittleEndian.PutUint32(t[:], crc)
	binary.LittleEndian.PutUint32(t[4:], size)
	out.Write(t[:])
}

// File is a parsed spliceable gzip member. It keeps a reference to the bytes it
// was parsed from and copies only the head.
type File struct {
	gz      []byte
	head    []byte
	tail    []byte // the tail's deflate stream, trailer excluded
	tailLen int
	tailCRC uint32
}

// Parse reads a file made by Build. It inflates nothing: the head is stored
// and the tail is only ever copied.
func Parse(gz []byte) (*File, error) {
	if len(gz) < len(header)+len(headEnd)+8 || !bytes.Equal(gz[:len(header)], header) {
		return nil, errors.New("gzsplice: not a spliceable gzip file (header)")
	}
	pos := len(header)
	var head []byte
	for {
		if pos+5 > len(gz)-8 || gz[pos] != 0 {
			return nil, errors.New("gzsplice: not a spliceable gzip file (head blocks)")
		}
		n := int(binary.LittleEndian.Uint16(gz[pos+1:]))
		if binary.LittleEndian.Uint16(gz[pos+3:]) != ^uint16(n) {
			return nil, errors.New("gzsplice: corrupt stored block length")
		}
		pos += 5
		if n == 0 {
			break
		}
		if pos+n > len(gz)-8 {
			return nil, errors.New("gzsplice: stored block runs past the end")
		}
		head = append(head, gz[pos:pos+n]...)
		pos += n
	}
	crc := binary.LittleEndian.Uint32(gz[len(gz)-8:])
	size := int(binary.LittleEndian.Uint32(gz[len(gz)-4:]))
	if size < len(head) {
		return nil, errors.New("gzsplice: trailer length shorter than the head")
	}
	tailLen := size - len(head)
	return &File{
		gz:      gz,
		head:    head,
		tail:    gz[pos : len(gz)-8],
		tailLen: tailLen,
		// crc(head+tail) = shift(crc(head), len(tail)) ^ crc(tail), so the
		// tail's CRC falls out of the whole page's without inflating anything.
		tailCRC: crc ^ crc32Combine(crc32.ChecksumIEEE(head), 0, int64(tailLen)),
	}, nil
}

// Gzip returns the file as parsed, unchanged (not a copy).
func (f *File) Gzip() []byte { return f.gz }

// Head returns the page's head as built. The caller must not modify it.
func (f *File) Head() []byte { return f.head }

// Size is the length of the page as built, inflated.
func (f *File) Size() int { return len(f.head) + f.tailLen }

// SizeWithHead is the inflated length of the page WithHead(head) returns.
func (f *File) SizeWithHead(head []byte) int { return len(head) + f.tailLen }

// WithHead returns a new gzip member for head followed by the original tail.
func (f *File) WithHead(head []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(header) + len(head) + 5*(len(head)/maxStored+2) + len(f.tail) + 8)
	out.Write(header)
	appendStored(&out, head)
	out.Write(f.tail)
	crc := crc32Combine(crc32.ChecksumIEEE(head), f.tailCRC, int64(f.tailLen))
	appendTrailer(&out, crc, uint32(len(head)+f.tailLen))
	return out.Bytes()
}

// crc32Combine returns the IEEE CRC-32 of A+B from crc1 = crc(A), crc2 =
// crc(B) and len2 = len(B), without the bytes: zlib's crc32_combine, which
// applies len2 zero bytes to crc1 as a GF(2) matrix raised by squaring.
func crc32Combine(crc1, crc2 uint32, len2 int64) uint32 {
	if len2 <= 0 {
		return crc1 ^ crc2
	}
	var even, odd [32]uint32
	odd[0] = 0xedb88320 // the reflected IEEE polynomial: one zero bit
	row := uint32(1)
	for n := 1; n < 32; n++ {
		odd[n] = row
		row <<= 1
	}
	gf2Square(&even, &odd) // two zero bits
	gf2Square(&odd, &even) // four zero bits
	for {
		gf2Square(&even, &odd) // first pass: one zero byte
		if len2&1 != 0 {
			crc1 = gf2Times(&even, crc1)
		}
		len2 >>= 1
		if len2 == 0 {
			break
		}
		gf2Square(&odd, &even)
		if len2&1 != 0 {
			crc1 = gf2Times(&odd, crc1)
		}
		len2 >>= 1
		if len2 == 0 {
			break
		}
	}
	return crc1 ^ crc2
}

func gf2Times(mat *[32]uint32, vec uint32) uint32 {
	var sum uint32
	for i := 0; vec != 0; i, vec = i+1, vec>>1 {
		if vec&1 != 0 {
			sum ^= mat[i]
		}
	}
	return sum
}

func gf2Square(square, mat *[32]uint32) {
	for n := range 32 {
		square[n] = gf2Times(mat, mat[n])
	}
}
