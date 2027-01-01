package webui

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/zones"
)

// pcmWAV is a WAV with a plain 44 byte header for the given format.
func pcmWAV(tag, rate, channels, bits int, data []byte) []byte {
	le := binary.LittleEndian
	b := append([]byte("RIFF"), le.AppendUint32(nil, uint32(36+len(data)))...)
	b = append(b, "WAVEfmt \x10\x00\x00\x00"...)
	b = le.AppendUint16(b, uint16(tag))
	b = le.AppendUint16(b, uint16(channels))
	b = le.AppendUint32(b, uint32(rate))
	b = le.AppendUint32(b, uint32(rate*channels*bits/8))
	b = le.AppendUint16(b, uint16(channels*bits/8))
	b = le.AppendUint16(b, uint16(bits))
	b = append(b, "data"...)
	b = le.AppendUint32(b, uint32(len(data)))
	return append(b, data...)
}

// extensibleWAV is the same with a WAVE_FORMAT_EXTENSIBLE header.
func extensibleWAV(tag, rate, channels, bits int, data []byte) []byte {
	p := pcmWAV(0xFFFE, rate, channels, bits, data)
	b := append([]byte{}, p[:16]...)
	b = append(b, 40, 0, 0, 0)
	b = append(b, p[20:36]...)
	b = append(b, 22, 0, byte(bits), 0, 3, 0, 0, 0, byte(tag), 0)
	b = append(b, wavSubtypeTail...)
	return append(b, p[36:]...)
}

// toneData is a 440 Hz tone at half level on every channel.
func toneData(tag, rate, channels, bits, frames int) []byte {
	var b []byte
	for i := 0; i < frames; i++ {
		v := 0.5 * math.Sin(2*math.Pi*440*float64(i)/float64(rate))
		for c := 0; c < channels; c++ {
			switch {
			case tag == 3:
				b = binary.LittleEndian.AppendUint32(b, math.Float32bits(float32(v)))
			case bits == 8:
				b = append(b, byte(int(math.Round(v*127))+128))
			default:
				n := int64(math.Round(v * float64(int64(1)<<(bits-1)-1)))
				for s := 0; s < bits; s += 8 {
					b = append(b, byte(n>>s))
				}
			}
		}
	}
	return b
}

// checkPlayable fails unless b has the plain header of a format the speaker
// was measured to play, with lengths that are true, and returns its channels.
func checkPlayable(t *testing.T, b []byte) int {
	t.Helper()
	le := binary.LittleEndian
	if len(b) <= wavHeaderLen {
		t.Fatalf("only %d bytes", len(b))
	}
	ch := int(le.Uint16(b[22:]))
	if ch != 1 && ch != 2 {
		t.Fatalf("%d channels", ch)
	}
	if want := pcmWAV(1, 44100, ch, 16, b[wavHeaderLen:]); !bytes.Equal(b, want) {
		t.Fatalf("header % X, want % X", b[:wavHeaderLen], want[:wavHeaderLen])
	}
	if (len(b)-wavHeaderLen)%(2*ch) != 0 {
		t.Fatalf("%d data bytes are not whole frames", len(b)-wavHeaderLen)
	}
	return ch
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// Every format comes out at 44100 Hz, 16 bit, as long as before, and is still
// the same tone.
func TestWAVIsConvertedToWhatTheSpeakerPlays(t *testing.T) {
	t.Parallel()
	for _, rate := range []int{8000, 11025, 16000, 22050, 24000, 32000, 44100, 48000, 96000, 192000} {
		for _, channels := range []int{1, 2, 4} {
			for _, c := range []struct{ tag, bits int }{{1, 8}, {1, 16}, {1, 24}, {1, 32}, {3, 32}} {
				for name, build := range map[string]func(int, int, int, int, []byte) []byte{"plain": pcmWAV, "extensible": extensibleWAV} {
					frames := rate / 4
					in := build(c.tag, rate, channels, c.bits, toneData(c.tag, rate, channels, c.bits, frames))
					out, mime, err := playableAnnounceClip(quietLogger(), in, "audio/x-wav")
					if err != nil || mime != "audio/wav" {
						t.Fatalf("%s %d/%d/%d tag %d: mime %q, err %v", name, rate, channels, c.bits, c.tag, mime, err)
					}
					wantCh, gain := channels, 1.0
					if channels > 2 {
						wantCh, gain = 1, float64(channels)/2
					}
					if ch := checkPlayable(t, out); ch != wantCh {
						t.Fatalf("%s %d/%d/%d: %d channels, want %d", name, rate, channels, c.bits, ch, wantCh)
					}
					if ms := wavDurationMs(out); ms < 249 || ms > 251 {
						t.Errorf("%s %d/%d/%d: %d ms, want 250", name, rate, channels, c.bits, ms)
					}
					// Linear interpolation of 440 Hz at 8 kHz is off by 1.5 %
					// of the level, 8 bit by 0.4 % of full scale. The end is held.
					worst := 0.0
					for i := 0; i < (len(out)-wavHeaderLen)/2-8*wantCh; i++ {
						got := float64(int16(binary.LittleEndian.Uint16(out[wavHeaderLen+2*i:])))
						want := math.Min(1, gain*0.5) * 32767 * math.Sin(2*math.Pi*440*float64(i/wantCh)/44100)
						worst = math.Max(worst, math.Abs(got-want))
					}
					if worst > 500*gain {
						t.Errorf("%s %d/%d/%d tag %d: off by up to %.0f of 32767", name, rate, channels, c.bits, c.tag, worst)
					}
				}
			}
		}
	}
}

// What is known to play keeps every byte, also when it passes a second time
// on the next speaker of a group.
func TestKnownGoodWAVIsUnchanged(t *testing.T) {
	t.Parallel()
	chime, _ := batteryChime()
	for name, in := range map[string][]byte{
		"mono":          pcmWAV(1, 44100, 1, 16, toneData(1, 44100, 1, 16, 4410)),
		"stereo":        pcmWAV(1, 44100, 2, 16, toneData(1, 44100, 2, 16, 4410)),
		"battery chime": chime,
	} {
		out, _, err := playableAnnounceClip(quietLogger(), append([]byte{}, in...), "audio/wav")
		if err != nil || !bytes.Equal(out, in) {
			t.Errorf("%s: changed (%d -> %d bytes), err %v", name, len(in), len(out), err)
		}
	}
}

func TestWAVHeaderOddities(t *testing.T) {
	t.Parallel()
	data := toneData(1, 44100, 1, 16, 4410)
	good := pcmWAV(1, 44100, 1, 16, data)
	with := func(edit func(b []byte) []byte) []byte { return edit(append([]byte{}, good...)) }
	insert := func(at int, chunk string) func([]byte) []byte {
		return func(b []byte) []byte {
			return append(append(append([]byte{}, b[:at]...), chunk...), b[at:]...)
		}
	}
	for name, in := range map[string][]byte{
		"data length 0":          with(func(b []byte) []byte { copy(b[40:], "\x00\x00\x00\x00"); return b }),
		"data length unknown":    with(func(b []byte) []byte { copy(b[40:], "\xff\xff\xff\xff"); return b }),
		"data length past end":   with(func(b []byte) []byte { copy(b[40:], "\x00\x00\x00\x7f"); return b }),
		"RIFF length wrong":      with(func(b []byte) []byte { copy(b[4:], "\xff\xff\xff\xff"); return b }),
		"half a frame at end":    with(func(b []byte) []byte { copy(b[40:], "\xff\xff\xff\xff"); return append(b, 7) }),
		"odd chunk before fmt":   with(insert(12, "JUNK\x03\x00\x00\x00abc\x00")),
		"LIST before data":       with(insert(36, "LIST\x04\x00\x00\x00INFO")),
		"chunk after the data":   append(append([]byte{}, good...), "LIST\x04\x00\x00\x00INFO"...),
		"ID3 tag in front":       append(id3Tag(20), good...),
		"two ID3 tags":           append(append(id3Tag(20), id3Tag(7)...), good...),
		"many ID3 tags":          append(bytes.Repeat(id3Tag(0), 50), good...),
		"NUL in front":           append([]byte{0}, good...),
		"line break in front":    append([]byte("\r\n"), good...),
		"tag, padding, tag":      append(append(id3Tag(3), append(make([]byte, 40), id3Tag(3)...)...), good...),
		"other bytes in front":   append([]byte("\xef\xbb\xbfjunk"), good...),
		"tag longer than itself": append([]byte("ID3\x04\x00\x00\x7f\x7f\x7f\x7f"), good...),
		"odd chunk without pad":  with(insert(36, "JUNK\x03\x00\x00\x00abc")),
		"two of them":            with(insert(12, "JUNK\x03\x00\x00\x00abcLIST\x05\x00\x00\x00INFOx")),
		"extensible, same audio": extensibleWAV(1, 44100, 1, 16, data),
	} {
		out, _, err := playableAnnounceClip(quietLogger(), in, "audio/mpeg")
		if err != nil || !bytes.Equal(out, good) {
			t.Errorf("%s: %d bytes, err %v; want the plain file of %d", name, len(out), err, len(good))
		}
	}
}

func TestUnplayableWAVIsRefused(t *testing.T) {
	t.Parallel()
	d := make([]byte, 4000)
	edit := func(off int, v string) []byte {
		b := pcmWAV(1, 44100, 1, 16, d)
		copy(b[off:], v)
		return b
	}
	badGUID := extensibleWAV(1, 44100, 1, 16, d)
	badGUID[50] ^= 1
	for name, in := range map[string][]byte{
		"ADPCM":             pcmWAV(2, 22050, 1, 4, d),
		"A-law":             pcmWAV(6, 8000, 1, 8, d),
		"MP3 in WAV":        pcmWAV(0x55, 44100, 2, 16, d),
		"64 bit float":      pcmWAV(3, 44100, 1, 64, d),
		"12 bit":            pcmWAV(1, 44100, 2, 12, d),
		"no rate":           pcmWAV(1, 0, 1, 16, d),
		"rate too low":      pcmWAV(1, 7999, 1, 16, d),
		"rate too high":     pcmWAV(1, 192001, 1, 16, d),
		"no channels":       pcmWAV(1, 44100, 0, 16, d),
		"nine channels":     pcmWAV(1, 44100, 9, 16, d),
		"wrong block align": edit(32, "\x04"),
		"fmt too short":     edit(16, "\x0e"),
		"chunk past end":    edit(36, "LIST\xff\xff\xff\x7f"),
		"no fmt":            []byte("RIFF\x24\x00\x00\x00WAVEdata\x04\x00\x00\x00abcd"),
		"no samples":        pcmWAV(1, 44100, 1, 16, nil),
		"other subformat":   badGUID,
		"not WAVE":          edit(8, "AVI "),
		"RIFX":              edit(0, "RIFX"),
		"RF64":              edit(0, "RF64"),
		"BW64":              edit(0, "BW64"),
		"RF64 behind a NUL": append([]byte{0}, edit(0, "RF64")...),
		"not RIFF at all":   []byte("CLIP that says it is a WAV"),
	} {
		if out, _, err := playableAnnounceClip(quietLogger(), in, "audio/wav"); !errors.Is(err, errAnnounceWAVFormat) || out != nil {
			t.Errorf("%s: %d bytes, err %v; want it refused", name, len(out), err)
		}
	}
	// A WAV type on something else that is clearly audio is corrected.
	if _, mime, err := playableAnnounceClip(quietLogger(), fakeMP3(t, ttsHeader, 5), "audio/wav"); err != nil || mime != "audio/mpeg" {
		t.Errorf("MP3 called WAV: %q, %v", mime, err)
	}
}

// An unplayable relative of RIFF is refused also when it is called MP3, and an
// MP3 is never taken for a WAV, whatever its tag holds or stands before it.
func TestWAVIsToldFromMP3ByItsBytes(t *testing.T) {
	t.Parallel()
	wav := pcmWAV(1, 22050, 1, 16, make([]byte, 400))
	bw64 := append([]byte("BW64"), wav[4:]...)
	if _, _, err := playableAnnounceClip(quietLogger(), bw64, "audio/mpeg"); !errors.Is(err, errAnnounceWAVFormat) {
		t.Errorf("BW64 called MP3: %v, want it refused", err)
	}
	mp3 := fakeMP3(t, ttsHeader, 20)
	tag := id3Tag(len(wav))
	copy(tag[10:], wav)
	inFrame := append([]byte{}, mp3...)
	copy(inFrame[40:], wav[:44])
	for name, in := range map[string][]byte{
		"plain":                 mp3,
		"a WAV inside its tag":  append(tag, mp3...),
		"two tags":              append(append(id3Tag(9), id3Tag(9)...), mp3...),
		"padding in front":      append(make([]byte, 30), mp3...),
		"RIFF inside its frame": inFrame,
	} {
		out, mime, err := playableAnnounceClip(quietLogger(), append([]byte{}, in...), "audio/mpeg")
		if err != nil || mime != "audio/mpeg" || !bytes.Equal(out, in) {
			t.Errorf("MP3, %s: %d bytes as %q, err %v; want it unchanged", name, len(out), mime, err)
		}
	}
}

// Both buffers of a conversion, and the result alone, stay under their limits.
func TestWAVConversionMemoryLimits(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name                  string
		rate, channels, bits  int
		seconds               int
		tooLong, sameBufferOK bool
	}{
		{"90 s of a speech engine", 22050, 1, 16, 90, false, false},
		{"100 s of a speech engine", 22050, 1, 16, 100, true, false},
		{"85 s at 24000", 24000, 1, 16, 85, false, false},
		{"all of 8 MB at 48000 mono", 48000, 1, 16, 87, false, true},
		{"8 bit grows most", 8000, 2, 8, 60, true, false},
	} {
		in := pcmWAV(1, c.rate, c.channels, c.bits, make([]byte, c.seconds*c.rate*c.channels*c.bits/8))
		out, err := playableWAV(in)
		if c.tooLong {
			if !errors.Is(err, errAnnounceWAVTooLong) {
				t.Errorf("%s: %d bytes, err %v; want it refused as too long", c.name, len(out), err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if same := &in[0] == &out[0]; same != c.sameBufferOK {
			t.Errorf("%s: converted in place = %v, want %v", c.name, same, c.sameBufferOK)
		} else if !same && len(in)+len(out) > wavConvertMaxBytes {
			t.Errorf("%s: %d bytes held at once", c.name, len(in)+len(out))
		}
		if len(out) > maxAnnounceBytes {
			t.Errorf("%s: the result has %d bytes", c.name, len(out))
		}
		if ms := wavDurationMs(out); ms != int64(c.seconds)*1000 {
			t.Errorf("%s: %d ms", c.name, ms)
		}
	}
}

func TestFloat32ToPCM16(t *testing.T) {
	t.Parallel()
	for in, want := range map[float64]int32{
		0: 0, 0.5: 16384, -0.5: -16384, 1: 32767, -1: -32767, 7: 32767, -7: -32767,
		1e-9: 0, 1e-40: 0, math.Inf(1): 32767, math.Inf(-1): -32767, math.NaN(): 0, 0.999999: 32767,
	} {
		if got := float32ToPCM16(math.Float32bits(float32(in))); got != want {
			t.Errorf("%v -> %d, want %d", in, got, want)
		}
	}
}

// Whatever the bytes are, the answer is a WAV the speaker plays or an error.
func FuzzPlayableWAV(f *testing.F) {
	for _, in := range [][]byte{
		pcmWAV(1, 22050, 1, 16, toneData(1, 22050, 1, 16, 20)),
		extensibleWAV(3, 96000, 6, 32, toneData(3, 96000, 6, 32, 20)),
		pcmWAV(1, 8000, 2, 8, toneData(1, 8000, 2, 8, 20)),
		append(id3Tag(3), pcmWAV(1, 48000, 1, 24, toneData(1, 48000, 1, 24, 20))...),
	} {
		for n := 0; n <= len(in); n++ { // every truncation
			f.Add(in[:n])
		}
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		if len(in) > 1<<20 {
			return
		}
		out, err := playableWAV(append([]byte{}, in...))
		if err == nil {
			checkPlayable(t, out)
		}
	})
}

// The case that froze a speaker: a clip of a home speech engine by address.
// What the speaker reads, and what a group member is sent, is converted, and
// the answer says how long it plays.
func TestAnnounceURLWAVIsConvertedForEverySpeaker(t *testing.T) {
	speech := pcmWAV(1, 22050, 1, 16, toneData(1, 22050, 1, 16, 2*22050))
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", Location: "http://127.0.0.1:8888/stream/1", PlayStatus: "PLAY_STATE"}}
	doc := zones.Zone{Master: "SELF", Slaves: []zones.Member{{DeviceID: "BBBB", IP: "192.168.1.12"}}}
	s, pushes, _ := newGroupAnnounceServer(t, b, &doc, boxapi.Zone{})
	pushes.answers["192.168.1.12"] = announcePushResult{status: 200, body: map[string]any{"ok": true}}
	code, out := postAnnounce(t, s, `{"url":"`+clipSource(t, string(speech))+`","group":true}`)
	if code != http.StatusOK || out["durationMs"] != 2000.0 {
		t.Fatalf("answer %d %v, want 200 and 2000 ms", code, out)
	}
	waitForEvents(t, b, "seturi:"+announceAudioURL)
	w := readAnnouncement(s, "127.0.0.1:41000")
	checkPlayable(t, w.Body.Bytes())
	if ct := w.Header().Get("Content-Type"); ct != "audio/wav" {
		t.Errorf("served as %q", ct)
	}
	p := pushes.all()
	if len(p) != 1 {
		t.Fatalf("%d pushes, want 1", len(p))
	}
	checkPlayable(t, []byte(p[0].audio))
}

func TestAnnounceClipWAVIsConvertedOrRefused(t *testing.T) {
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE"}}
	s, _, _ := newGroupAnnounceServer(t, b, nil, boxapi.Zone{})
	post := func(body []byte) *httptest.ResponseRecorder {
		return postClip(t, s, "192.168.1.50:4000", "title=Door", string(body))
	}
	if w := post(pcmWAV(2, 22050, 1, 4, make([]byte, 100))); w.Code != http.StatusUnsupportedMediaType ||
		strings.TrimSpace(w.Body.String()) != errAnnounceWAVFormat.Error() {
		t.Errorf("ADPCM: %d %s", w.Code, w.Body.String())
	}
	if w := post(pcmWAV(1, 8000, 2, 8, make([]byte, 60*16000))); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too long: %d %s", w.Code, w.Body.String())
	}
	if got := b.seen(); got != "" {
		t.Errorf("a refused clip reached the speaker: %q", got)
	}
	if w := post(pcmWAV(1, 16000, 1, 16, make([]byte, 32000))); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"durationMs":1000`) {
		t.Fatalf("speech: %d %s", w.Code, w.Body.String())
	}
	waitForEvents(t, b, "seturi:"+announceAudioURL)
	checkPlayable(t, readAnnouncement(s, "127.0.0.1:41000").Body.Bytes())
}

// A refused WAV behind an address names the reason.
func TestAnnounceURLWAVRefusalSaysWhy(t *testing.T) {
	s := announceSourceServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(pcmWAV(6, 8000, 1, 8, make([]byte, 100)))
	})
	code, out := postAnnounce(t, s, `{"url":"http://`+announceTestLAN+`/a.wav"}`)
	if code != http.StatusBadGateway || out["detail"] != errAnnounceWAVFormat.Error() {
		t.Errorf("answer %d %v", code, out)
	}
}

func BenchmarkPlayableWAVSpeech10s(b *testing.B) {
	in := pcmWAV(1, 22050, 1, 16, toneData(1, 22050, 1, 16, 220500))
	for b.Loop() {
		if _, err := playableWAV(in); err != nil {
			b.Fatal(err)
		}
	}
}
