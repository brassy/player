package decode

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// fixture renders two seconds of a 1 kHz sine with ffmpeg in the given format.
func fixture(t *testing.T, name string, args ...string) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	path := filepath.Join(t.TempDir(), name)
	cmd := append([]string{"-v", "error", "-f", "lavfi", "-i", "sine=frequency=1000:sample_rate=44100:duration=2",
		"-ac", "2"}, args...)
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
