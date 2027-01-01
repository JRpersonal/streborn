package webui

// The WAV formats an announcement is played in.
//
// A WAV in 22050 Hz, mono, 16 bit sends the firmware's audio process APServer
// into an endless loop at 95 % CPU: the agent, DNS and the speaker's own web
// API starve, and only a restart helps (measured 2027-01-01, docs/
// FIRMWARE-NOTES.md). That is what home speech engines such as Piper write. So
// the speaker is only ever handed the WAV formats measured to play, 16 bit PCM
// at 44100 Hz in mono or stereo behind a plain 44 byte header. Any other
// uncompressed WAV is converted to that, and what cannot be read for certain
// is refused.
//
// The clip is hostile input: no length in it is trusted, every offset is
// checked against the bytes at hand.
//
// Memory: the speaker has about 30 MB free. A clip that does not grow is
// converted in its own buffer. One that grows (a lower rate, 8 bit) needs a
// second buffer, and both together stay under wavConvertMaxBytes. That is less
// than reading a clip of maxAnnounceBytes costs already, whose buffer is
// copied once more while it grows, and it is about 90 seconds of 22050 Hz
// mono speech.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"log/slog"
	"time"
)

const (
	// wavRate is the one sample rate the speaker is handed.
	wavRate = 44100
	// wavHeaderLen is the plain header: RIFF, a 16 byte fmt chunk, data.
	wavHeaderLen = 44
	// wavConvertMaxBytes caps source and result of a conversion that needs
	// both in memory.
	wavConvertMaxBytes = maxAnnounceBytes + maxAnnounceBytes/2

	wavMinRate     = 8000
	wavMaxRate     = 192000
	wavMaxChannels = 8
)

// Fixed texts for the caller, like the fetch errors in announce_source.go.
var (
	errAnnounceWAVFormat  = errors.New("this WAV file cannot be played: it is damaged or not plain PCM audio (use 16 bit PCM at 44100 Hz, or MP3)")
	errAnnounceWAVTooLong = errors.New("this WAV file is too long to convert for the speaker (use a shorter clip, 16 bit PCM at 44100 Hz, or MP3)")
)

// wavSubtypeTail follows the two byte format tag in the subformat GUID of a
// WAVE_FORMAT_EXTENSIBLE header.
var wavSubtypeTail = []byte{0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}

// wavFormat is how the samples of a WAV are laid out.
type wavFormat struct {
	rate, channels, bits int
	float                bool
}

func (f wavFormat) frameLen() int { return f.channels * f.bits / 8 }

// sample is the 16 bit value of the sample at b[off:], which must lie inside b.
func (f wavFormat) sample(b []byte, off int) int32 {
	switch {
	case f.float:
		return float32ToPCM16(binary.LittleEndian.Uint32(b[off:]))
	case f.bits == 8: // unsigned
		return (int32(b[off]) - 128) << 8
	}
	// Little-endian: the top 16 bits are the last two bytes at any width.
	off += f.bits/8 - 2
	return int32(int16(binary.LittleEndian.Uint16(b[off:])))
}

// frame is the frame at b[off:] as the speaker gets it. Mono and stereo stay
// what they are. More channels become one: half their sum, so a voice on the
// centre channel alone stays audible; r is then unused.
func (f wavFormat) frame(b []byte, off int) (l, r int32) {
	switch f.channels {
	case 1:
		return f.sample(b, off), 0
	case 2:
		return f.sample(b, off), f.sample(b, off+f.bits/8)
	}
	for range f.channels {
		l += f.sample(b, off)
		off += f.bits / 8
	}
	switch l /= 2; {
	case l > 32767:
		l = 32767
	case l < -32768:
		l = -32768
	}
	return l, 0
}

// float32ToPCM16 converts IEEE float bits (full scale 1.0) without floating
// point: the speaker's CPU has to emulate that.
func float32ToPCM16(u uint32) int32 {
	exp := u >> 23 & 0xFF
	mant := u & 0x7FFFFF
	if exp == 0xFF && mant != 0 { // not a number
		return 0
	}
	v := int32(32767)
	if exp < 127 {
		v = int32((mant | 0x800000) >> (135 - exp))
	}
	if u>>31 != 0 {
		return -v
	}
	return v
}

// wavJunkMax is how far into a clip, past tags and padding, a WAV is looked for.
const wavJunkMax = 16

// wavStart is b from where its audio file starts: past ID3v2 tags and the NULs
// or line breaks a careless writer put in front, and past up to wavJunkMax
// other bytes when a WAV starts behind them. What is skipped in front of any
// other audio is of no interest, its clip is passed on whole.
func wavStart(b []byte) []byte {
	for {
		b = bytes.TrimLeft(b, "\x00 \t\r\n")
		n := id3v2Len(b)
		if n == 0 {
			break
		}
		b = b[n:]
	}
	for i := 1; i <= wavJunkMax && i+12 <= len(b); i++ {
		if hasRIFFMagic(b[i:]) && string(b[i+8:i+12]) == "WAVE" {
			return b[i:]
		}
	}
	return b
}

// hasRIFFMagic reports whether b starts as a RIFF file or one of its relatives.
func hasRIFFMagic(b []byte) bool {
	for _, magic := range []string{"RIFF", "RIFX", "RF64", "BW64"} {
		if bytes.HasPrefix(b, []byte(magic)) {
			return true
		}
	}
	return false
}

// isWAVClip reports whether b holds a RIFF file, whatever stands before it.
func isWAVClip(b []byte) bool { return hasRIFFMagic(wavStart(b)) }

func isWAVMime(mt string) bool {
	switch mt {
	case "audio/wav", "audio/x-wav", "audio/wave", "audio/vnd.wave", "audio/x-pn-wav":
		return true
	}
	return false
}

// parseWAV finds the format and the samples of a WAV. data is whole frames, at
// least one. ok is false for everything that is not uncompressed audio in the
// supported range.
func parseWAV(b []byte) (f wavFormat, data []byte, ok bool) {
	b = wavStart(b)
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return f, nil, false
	}
	// A chunk of odd size is followed by a pad byte; some writers leave it out.
	if f, data, ok = walkWAV(b[12:], true); !ok {
		f, data, ok = walkWAV(b[12:], false)
	}
	return f, data, ok
}

// walkWAV is parseWAV over the chunks in rest, with or without pad bytes.
func walkWAV(rest []byte, padded bool) (f wavFormat, data []byte, ok bool) {
	haveFormat := false
	for len(rest) >= 8 {
		id, size := string(rest[:4]), int64(binary.LittleEndian.Uint32(rest[4:]))
		rest = rest[8:]
		if id == "data" {
			if !haveFormat {
				return f, nil, false
			}
			// A streamed WAV has 0 or 0xFFFFFFFF here: up to the end, like any
			// length past it.
			if size > 0 && size < int64(len(rest)) {
				rest = rest[:size]
			}
			rest = rest[:len(rest)-len(rest)%f.frameLen()]
			return f, rest, len(rest) > 0
		}
		if size > int64(len(rest)) {
			return f, nil, false
		}
		if id == "fmt " {
			if f, haveFormat = parseWAVFormat(rest[:size]); !haveFormat {
				return f, nil, false
			}
		}
		rest = rest[size:]
		if padded && size%2 == 1 && len(rest) > 0 {
			rest = rest[1:]
		}
	}
	return f, nil, false
}

// parseWAVFormat reads the body of a fmt chunk.
func parseWAVFormat(c []byte) (wavFormat, bool) {
	if len(c) < 16 {
		return wavFormat{}, false
	}
	tag := binary.LittleEndian.Uint16(c)
	if tag == 0xFFFE { // WAVE_FORMAT_EXTENSIBLE
		if len(c) < 40 || !bytes.Equal(c[26:40], wavSubtypeTail) {
			return wavFormat{}, false
		}
		tag = binary.LittleEndian.Uint16(c[24:])
	}
	channels := int(binary.LittleEndian.Uint16(c[2:]))
	rate := binary.LittleEndian.Uint32(c[4:])
	align := int(binary.LittleEndian.Uint16(c[12:]))
	bits := int(binary.LittleEndian.Uint16(c[14:]))
	if channels < 1 || channels > wavMaxChannels || rate < wavMinRate || rate > wavMaxRate {
		return wavFormat{}, false
	}
	switch {
	case tag == 1 && (bits == 8 || bits == 16 || bits == 24 || bits == 32):
	case tag == 3 && bits == 32:
	default:
		return wavFormat{}, false
	}
	f := wavFormat{rate: int(rate), channels: channels, bits: bits, float: tag == 3}
	return f, align == f.frameLen()
}

// putWAVHeader writes the plain header for dataLen bytes of 16 bit PCM at
// wavRate.
func putWAVHeader(out []byte, channels, dataLen int) {
	copy(out[0:], "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(wavHeaderLen-8+dataLen))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:], uint16(channels))
	binary.LittleEndian.PutUint32(out[24:], wavRate)
	binary.LittleEndian.PutUint32(out[28:], uint32(wavRate*channels*2))
	binary.LittleEndian.PutUint16(out[32:], uint16(channels*2))
	binary.LittleEndian.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(dataLen))
}

// playableWAV is b as the speaker can play it. Samples that are in a known
// good format stay as they are; only a header that is not the plain one is
// replaced. It may overwrite b.
func playableWAV(b []byte) ([]byte, error) {
	f, data, ok := parseWAV(b)
	if !ok {
		return nil, errAnnounceWAVFormat
	}
	outChannels := f.channels
	if outChannels > 2 {
		outChannels = 1
	}
	inLen, outLen := f.frameLen(), outChannels*2
	inFrames := len(data) / inLen
	outFrames := int64(inFrames) * wavRate / int64(f.rate)
	size := wavHeaderLen + outFrames*int64(outLen)
	if outFrames == 0 {
		return nil, errAnnounceWAVFormat
	}
	if size > maxAnnounceBytes {
		return nil, errAnnounceWAVTooLong
	}
	// The result never overtakes the samples still to be read when neither the
	// rate nor the frame grows; the data starts at byte 44 at the earliest.
	out := b
	if f.rate < wavRate || inLen < outLen {
		if int64(len(b))+size > wavConvertMaxBytes {
			return nil, errAnnounceWAVTooLong
		}
		out = make([]byte, size)
	}
	out = out[:size]
	if f.rate == wavRate && f.bits == 16 && f.channels == outChannels {
		copy(out[wavHeaderLen:], data)
	} else {
		resampleWAV(out[wavHeaderLen:], data, f, outChannels)
	}
	putWAVHeader(out, outChannels, int(size)-wavHeaderLen)
	return out, nil
}

// resampleWAV fills out with data at wavRate, by linear interpolation. The
// position in the source is a frame number and a 32 bit fraction, so the loop
// needs neither a division nor floating point.
func resampleWAV(out, data []byte, f wavFormat, outChannels int) {
	inLen := f.frameLen()
	last := len(data)/inLen - 1
	step := uint64(f.rate) << 32 / wavRate
	stepInt, stepFrac := int(step>>32), uint32(step)
	pos, frac := 0, uint32(0)
	l0, r0 := f.frame(data, 0)
	l1, r1 := f.frame(data, min(1, last)*inLen)
	for o := 0; o+outChannels*2 <= len(out); o += outChannels * 2 {
		// 15 bits of the fraction keep the product inside 32 bits.
		w := int32(frac >> 17)
		binary.LittleEndian.PutUint16(out[o:], uint16(l0+(l1-l0)*w>>15))
		if outChannels == 2 {
			binary.LittleEndian.PutUint16(out[o+2:], uint16(r0+(r1-r0)*w>>15))
		}
		adv := stepInt
		if frac += stepFrac; frac < stepFrac {
			adv++
		}
		switch adv {
		case 0:
			continue
		case 1:
			l0, r0 = l1, r1
			pos = min(pos+1, last)
		default:
			pos = min(pos+adv, last)
			l0, r0 = f.frame(data, pos*inLen)
		}
		l1, r1 = f.frame(data, min(pos+1, last)*inLen)
	}
}

// playableAnnounceClip is the last step before a clip is accepted, whatever
// way it came: a WAV leaves it in a format the speaker is known to play, or
// not at all. Other formats pass. The bytes decide, not the named type, which
// is corrected to match them. It may overwrite audio.
func playableAnnounceClip(logger *slog.Logger, audio []byte, mime string) ([]byte, string, error) {
	if !isWAVClip(audio) {
		if !isWAVMime(mime) {
			return audio, mime, nil
		}
		if mt := audioTypeFromBytes(audio); mt != "" {
			return audio, mt, nil
		}
		return nil, "", errAnnounceWAVFormat
	}
	began := time.Now()
	f, _, _ := parseWAV(audio)
	in := len(audio)
	out, err := playableWAV(audio)
	if err != nil {
		logger.Warn("announce: WAV refused", "err", err, "bytes", in,
			"rate", f.rate, "channels", f.channels, "bits", f.bits, "float", f.float)
		return nil, "", err
	}
	logger.Info("announce: WAV ready for the speaker", "rate", f.rate, "channels", f.channels, "bits", f.bits,
		"float", f.float, "bytesIn", in, "bytesOut", len(out), "tookMs", time.Since(began).Milliseconds())
	return out, "audio/wav", nil
}

// wavDurationMs is the playing length of a WAV, rounded up, or 0 when it
// cannot be told.
func wavDurationMs(b []byte) int64 {
	f, data, ok := parseWAV(b)
	if !ok {
		return 0
	}
	rate := int64(f.rate)
	return (int64(len(data)/f.frameLen())*1000 + rate - 1) / rate
}
