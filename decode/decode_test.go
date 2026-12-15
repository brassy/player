package decode

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
)

// fixture renders two seconds of a 1 kHz sine with ffmpeg in the given format.
func fixture(t *testing.T, name string, args ...string) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	path := filepath.Join(t.TempDir(), name)
	cmd := append([]string{
		"-v", "error", "-f", "lavfi", "-i", "sine=frequency=1000:sample_rate=44100:duration=2",
		"-ac", "2",
	}, args...)
	cmd = append(cmd, path)
	if out, err := exec.Command("ffmpeg", cmd...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// decodeAll returns the decoder and its samples.
func decodeAll(t *testing.T, format byte, p PCMParams, data []byte) (Decoder, []int32) {
	t.Helper()
	d, err := New(format, p, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var all []int32
	for {
		s, err := d.Next()
		all = append(all, s...)
		if errors.Is(err, io.EOF) {
			return d, all
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
	}
}

// checkSine checks the format and that the audio is a loud, clean sine.
func checkSine(t *testing.T, d Decoder, s []int32, minFrames int) {
	t.Helper()
	if d.Rate() != 44100 || d.Channels() != 2 {
		t.Fatalf("format %d Hz, %d ch; want 44100 Hz, 2 ch", d.Rate(), d.Channels())
	}
	if frames := len(s) / 2; frames < minFrames {
		t.Fatalf("%d frames, want at least %d", frames, minFrames)
	}
	var peak float64
	for _, v := range s[:44100] {
		peak = max(peak, math.Abs(float64(v)/(1<<31)))
	}
	// ffmpeg's sine peaks at 1/8 of full scale, -3 dB once upmixed to stereo.
	if peak < 0.08 || peak > 0.095 {
		t.Fatalf("peak %.3f, want about 0.088", peak)
	}
}

var alac24 = []string{"-c:a", "alac", "-sample_fmt", "s32p", "-bits_per_raw_sample", "24", "-movflags", "+faststart"}

func TestFormats(t *testing.T) {
	tests := []struct {
		name   string
		format byte
		args   []string
	}{
		{"a.flac", 'f', []string{"-c:a", "flac"}},
		{"a24.flac", 'f', []string{"-c:a", "flac", "-sample_fmt", "s32", "-bits_per_raw_sample", "24"}},
		{"a.wav", 'p', []string{"-c:a", "pcm_s16le"}},
		{"a24.wav", 'p', []string{"-c:a", "pcm_s24le"}},
		{"a.aiff", 'p', []string{"-c:a", "pcm_s16be"}},
		{"a.mp3", 'm', []string{"-c:a", "libmp3lame", "-b:a", "192k"}},
		{"a.ogg", 'o', []string{"-c:a", "vorbis", "-strict", "-2"}},
		{"a.m4a", 'a', []string{"-c:a", "aac", "-b:a", "192k", "-movflags", "+faststart"}},
		{"a.aac", 'a', []string{"-c:a", "aac", "-f", "adts"}},
		{"a.id3.aac", 'a', []string{"-c:a", "aac", "-f", "adts", "-write_id3v2", "1", "-metadata", "title=Sine"}},
		{"a.alac.m4a", 'l', []string{"-c:a", "alac", "-movflags", "+faststart"}},
		{"a24.alac.m4a", 'l', alac24},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := fixture(t, tt.name, tt.args...)
			d, s := decodeAll(t, tt.format, PCMParams{}, data)
			checkSine(t, d, s, 88000)
		})
	}
}

// A seek is served from a frame boundary, without the FLAC header.
func TestHeaderlessFLAC(t *testing.T) {
	data := fixture(t, "a.flac", "-c:a", "flac")
	// Skip the header and the first frame: find the second frame sync code.
	first := bytes.Index(data, []byte{0xff, 0xf8})
	second := first + 2 + bytes.Index(data[first+2:], []byte{0xff, 0xf8})
	if first < 0 || second <= first+2 {
		t.Fatal("no frames found")
	}
	d, s := decodeAll(t, 'f', PCMParams{}, data[second:])
	checkSine(t, d, s, 80000)
}

func TestRawPCM(t *testing.T) {
	data := fixture(t, "a.raw", "-f", "s16le")
	d, s := decodeAll(t, 'p', PCMParams{Bits: 16, Rate: 44100, Channels: 2, Endian: true}, data)
	checkSine(t, d, s, 88000)
}

// ALAC is lossless: it decodes to the same samples as WAV, at the source depth.
func TestALACBits(t *testing.T) {
	tests := []struct {
		name string
		bits int
		alac []string
		wav  string
	}{
		{"a.alac.m4a", 16, []string{"-c:a", "alac", "-movflags", "+faststart"}, "pcm_s16le"},
		{"a24.alac.m4a", 24, alac24, "pcm_s24le"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, got := decodeAll(t, 'l', PCMParams{}, fixture(t, tt.name, tt.alac...))
			if d.Bits() != tt.bits {
				t.Fatalf("Bits() = %d, want %d", d.Bits(), tt.bits)
			}
			_, want := decodeAll(t, 'p', PCMParams{}, fixture(t, "a.wav", "-c:a", tt.wav))
			if len(got) != len(want) {
				t.Fatalf("%d samples, want %d", len(got), len(want))
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("sample %d = %d, want %d", i, got[i], want[i])
				}
			}
		})
	}
}

// The encoder delay is trimmed, so a gapless join has no silence in it.
func TestAACLength(t *testing.T) {
	data := fixture(t, "a.m4a", "-c:a", "aac", "-b:a", "192k", "-movflags", "+faststart")
	_, s := decodeAll(t, 'a', PCMParams{}, data)
	if frames := len(s) / 2; frames != 88200 {
		t.Fatalf("%d frames, want 88200", frames)
	}
}

// A seek is served from a byte offset estimated from the file size, so the
// stream may start inside a frame.
func TestHeaderlessADTS(t *testing.T) {
	data := fixture(t, "a.aac", "-c:a", "aac", "-f", "adts")
	first := bytes.Index(data, []byte{0xff, 0xf1})
	second := first + 2 + bytes.Index(data[first+2:], []byte{0xff, 0xf1})
	if first < 0 || second <= first+2 {
		t.Fatal("no frames found")
	}
	for _, off := range []int{second, second + 3, (first + second) / 2} {
		d, s := decodeAll(t, 'a', PCMParams{}, data[off:])
		checkSine(t, d, s, 80000)
	}
}

// countReader counts the bytes read through it.
type countReader struct {
	r io.Reader
	n int
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// An M4A with moov after mdat can't be streamed: New fails at the mdat header
// with 'optm', without reading the audio first.
func TestMoovLast(t *testing.T) {
	for _, f := range []struct {
		name   string
		format byte
		codec  string
	}{{"a.m4a", 'a', "aac"}, {"a.alac.m4a", 'l', "alac"}} {
		t.Run(f.name, func(t *testing.T) {
			data := fixture(t, f.name, "-c:a", f.codec)
			// One byte per read, so the count shows where the parser stopped.
			r := &countReader{r: iotest.OneByteReader(bytes.NewReader(data))}
			_, err := New(f.format, PCMParams{}, r)
			if err == nil || !strings.Contains(err.Error(), "'optm'") {
				t.Fatalf("New: %v, want an 'optm' error", err)
			}
			if r.n > 1024 {
				t.Fatalf("read %d of %d bytes before failing", r.n, len(data))
			}
		})
	}
}

// appleAAC encodes the sine with afconvert, which keeps the gapless info in
// iTunSMPB instead of an edit list, and returns the file with that tag's
// priming, padding and valid frame counts.
func appleAAC(t *testing.T) (data []byte, priming, padding, valid int64) {
	t.Helper()
	if _, err := exec.LookPath("afconvert"); err != nil {
		t.Skip("afconvert not installed")
	}
	wav := fixture(t, "a.wav", "-c:a", "pcm_s16le")
	dir := t.TempDir()
	in, out := filepath.Join(dir, "a.wav"), filepath.Join(dir, "a.m4a")
	if err := os.WriteFile(in, wav, 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("afconvert", "-f", "m4af", "-d", "aac", "-b", "192000", in, out).
		CombinedOutput(); err != nil {
		t.Fatalf("afconvert: %v\n%s", err, b)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(data, []byte("iTunSMPB"))
	if i < 0 {
		t.Fatal("no iTunSMPB tag")
	}
	// name box, then data box: size, "data", type, locale, " 00000000 <priming> <padding> <valid> ...".
	f := strings.Fields(string(data[i+8+16 : i+8+16+64]))
	for j, p := range []*int64{&priming, &padding, &valid} {
		if *p, err = strconv.ParseInt(f[j+1], 16, 64); err != nil {
			t.Fatalf("iTunSMPB %q: %v", f, err)
		}
	}
	return data, priming, padding, valid
}

// mp4Box finds the box at path inside b and returns its offset and size.
func mp4Box(t *testing.T, b []byte, path ...string) (int, int) {
	t.Helper()
	off, end := 0, len(b)
	for {
		if off+8 > end {
			t.Fatalf("no %v box", path)
		}
		size := int(binary.BigEndian.Uint32(b[off:]))
		if size < 8 || off+size > end {
			t.Fatalf("bad box at %d", off)
		}
		if string(b[off+4:off+8]) == path[0] {
			if len(path) == 1 {
				return off, size
			}
			path = path[1:]
			off, end = off+8, off+size
			continue
		}
		off += size
	}
}

// cutFirstChunk rebuilds an M4A the way mp4seek serves a seek: the stream
// starts at the second chunk, the sample tables and chunk offsets are rewritten
// for it, and the rest of moov (udta with iTunSMPB included) is kept. It
// returns the new file and the number of packets left.
func cutFirstChunk(t *testing.T, data []byte) ([]byte, int) {
	t.Helper()
	be := binary.BigEndian
	stbl := []string{"moov", "trak", "mdia", "minf", "stbl"}
	tbl := func(name string) []byte {
		off, size := mp4Box(t, data, append(stbl, name)...)
		return data[off+8 : off+size]
	}
	stts, stsc, stco, stsz := tbl("stts"), tbl("stsc"), tbl("stco"), tbl("stsz")
	if be.Uint32(stts[4:]) != 1 || be.Uint32(stsz[4:]) != 0 || be.Uint32(stsc[4:]) < 1 || be.Uint32(stsc[8:]) != 1 {
		t.Fatal("unexpected sample tables")
	}
	n := int(be.Uint32(stsz[8:]))
	k := int(be.Uint32(stsc[12:])) // samples in the first chunk
	cut := 0
	for i := range k {
		cut += int(be.Uint32(stsz[12+4*i:]))
	}

	// The new tables: k fewer samples, one chunk fewer.
	newStts := slices.Clone(stts)
	be.PutUint32(newStts[8:], uint32(n-k))
	newStsz := append(slices.Clone(stsz[:12]), stsz[12+4*k:]...)
	be.PutUint32(newStsz[8:], uint32(n-k))
	newStsc := slices.Clone(stsc)
	for i := 1; i < int(be.Uint32(stsc[4:])); i++ {
		be.PutUint32(newStsc[8+12*i:], be.Uint32(stsc[8+12*i:])-1)
	}
	chunks := int(be.Uint32(stco[4:]))
	newStco := append(slices.Clone(stco[:8]), stco[12:]...)
	be.PutUint32(newStco[4:], uint32(chunks-1))
	shrink := len(stsz) - len(newStsz) + len(stco) - len(newStco)
	for i := range chunks - 1 {
		be.PutUint32(newStco[8+4*i:], be.Uint32(newStco[8+4*i:])-uint32(shrink+cut))
	}

	// Rebuild stbl from its children, then fix the sizes of the boxes above it.
	soff, ssize := mp4Box(t, data, stbl...)
	var body []byte
	for off := soff + 8; off < soff+ssize; {
		size := int(be.Uint32(data[off:]))
		payload := data[off+8 : off+size]
		switch string(data[off+4 : off+8]) {
		case "stts":
			payload = newStts
		case "stsz":
			payload = newStsz
		case "stsc":
			payload = newStsc
		case "stco":
			payload = newStco
		}
		body = be.AppendUint32(body, uint32(8+len(payload)))
		body = append(append(body, data[off+4:off+8]...), payload...)
		off += size
	}
	out := slices.Concat(
		data[:soff],
		be.AppendUint32(nil, uint32(8+len(body))),
		[]byte("stbl"),
		body,
		data[soff+ssize:],
	)
	// Innermost first, so each box still fits in its parent while it is found.
	for i := len(stbl) - 1; i > 0; i-- {
		off, size := mp4Box(t, out, stbl[:i]...)
		be.PutUint32(out[off:], uint32(size-shrink))
	}
	moff, msize := mp4Box(t, out, "mdat")
	if msize-8 < cut || moff+msize != len(out) {
		t.Fatal("unexpected mdat")
	}
	out = slices.Concat(out[:moff], be.AppendUint32(nil, uint32(msize-cut)), []byte("mdat"), out[moff+8+cut:])
	return out, n - k
}

// The packet table from iTunSMPB trims the whole file. A seek head rebuilt by
// mp4seek keeps that tag but has fewer packets, so the table no longer fits
// the stream; it is ignored rather than dropping the priming at the seek point.
func TestITunSMPB(t *testing.T) {
	data, _, _, valid := appleAAC(t)
	if _, s := decodeAll(t, 'a', PCMParams{}, data); int64(len(s)/2) != valid {
		t.Fatalf("whole file: %d frames, want %d", len(s)/2, valid)
	}

	cut, packets := cutFirstChunk(t, data)
	if _, s := decodeAll(t, 'a', PCMParams{}, cut); len(s)/2 != packets*1024 {
		t.Fatalf("seek head: %d frames, want all %d of its packets", len(s)/2, packets*1024)
	}
}

// HE-AAC decodes with SBR at the full rate, not the core's half rate.
func TestHEAAC(t *testing.T) {
	if out, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").
		Output(); err != nil ||
		!bytes.Contains(out, []byte("aac_at")) {
		t.Skip("ffmpeg has no aac_at encoder")
	}
	data := fixture(t, "he.m4a", "-c:a", "aac_at", "-profile:a", "4", "-movflags", "+faststart")
	d, s := decodeAll(t, 'a', PCMParams{}, data)
	if d.Rate() != 44100 {
		t.Fatalf("Rate() = %d, want 44100", d.Rate())
	}
	if frames := len(s) / 2; frames < 88000 {
		t.Fatalf("%d frames, want at least 88000", frames)
	}
}

// A network stream arrives in small reads: packets split across them must
// decode to the same samples as one big read.
func TestAudioToolboxSmallReads(t *testing.T) {
	for _, f := range []struct {
		name   string
		format byte
		args   []string
	}{
		{"a.m4a", 'a', []string{"-c:a", "aac", "-movflags", "+faststart"}},
		{"a.aac", 'a', []string{"-c:a", "aac", "-f", "adts"}},
		{"a.alac.m4a", 'l', []string{"-c:a", "alac", "-movflags", "+faststart"}},
	} {
		t.Run(f.name, func(t *testing.T) {
			data := fixture(t, f.name, f.args...)
			_, want := decodeAll(t, f.format, PCMParams{}, data)
			d, err := New(f.format, PCMParams{}, iotest.OneByteReader(bytes.NewReader(data)))
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			var got []int32
			for {
				s, err := d.Next()
				got = append(got, s...)
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("Next: %v", err)
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%d samples from small reads, %d from one read, or they differ", len(got), len(want))
			}
		})
	}
}
