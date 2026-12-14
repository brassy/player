package slim

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/player/decode"
)

// logBuf collects log lines written from several goroutines.
type logBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// lines decodes the JSON log lines written so far.
func (b *logBuf) lines(t *testing.T) []map[string]any {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []map[string]any
	for l := range strings.SplitSeq(strings.TrimSpace(b.buf.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("log line %q: %v", l, err)
		}
		out = append(out, m)
	}
	return out
}

// findLine returns the first line with message msg, or nil.
func findLine(lines []map[string]any, msg string) map[string]any {
	for _, l := range lines {
		if l["message"] == msg {
			return l
		}
	}
	return nil
}

// serverFrame encodes a frame as a server sends it.
func serverFrame(op string, data []byte) []byte {
	b := make([]byte, 2, 6+len(data))
	binary.BigEndian.PutUint16(b, uint16(4+len(data)))
	return append(append(b, op...), data...)
}

// readClientFrame reads a frame as a client sends it.
func readClientFrame(r io.Reader) (string, []byte, error) {
	var h [8]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return "", nil, err
	}
	d := make([]byte, binary.BigEndian.Uint32(h[4:]))
	_, err := io.ReadFull(r, d)
	return string(h[:4]), d, err
}

func strmStart(httpPort uint16, path string) []byte {
	req := "GET " + path + " HTTP/1.0\r\n\r\n"
	b := make([]byte, 24, 24+len(req))
	b[0], b[1], b[2] = 's', '1', 'f'
	copy(b[3:7], "????")
	binary.BigEndian.PutUint16(b[18:20], httpPort)
	return append(b, req...)
}

func sineFLAC(t *testing.T, seconds string) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	path := filepath.Join(t.TempDir(), "a.flac")
	out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i",
		"sine=frequency=440:sample_rate=44100:duration="+seconds, "-ac", "2", "-c:a", "flac", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestPlayback plays two tracks gaplessly through a fake server, muted, and
// checks the events the server sees.
func TestPlayback(t *testing.T) {
	if testing.Short() {
		t.Skip("plays audio")
	}
	track := sineFLAC(t, "1.5")
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/flac")
		_, _ = w.Write(track)
	}))
	defer hs.Close()
	httpPort := netip.MustParseAddrPort(strings.TrimPrefix(hs.URL, "http://")).Port()

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	retryDelay = 100 * time.Millisecond
	var logs logBuf
	logger := zerolog.New(&logs).Level(zerolog.DebugLevel)
	c := New(Config{Server: ln.Addr().String(), Name: "Test", MAC: net.HardwareAddr{2, 0, 0, 0, 0, 1}, Log: &logger})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)

	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	r := bufio.NewReader(conn)
	op, data, err := readClientFrame(r)
	if err != nil || op != "HELO" {
		t.Fatalf("first frame %q, %v; want HELO", op, err)
	}
	if caps := string(data[36:]); !strings.Contains(caps, "ModelName=Test") || !strings.Contains(caps, "flc") ||
		!strings.Contains(caps, "aac") || !strings.Contains(caps, "alc") {
		t.Fatalf("HELO capabilities %q", caps)
	}
	if got := net.HardwareAddr(data[2:8]).String(); got != "02:00:00:00:00:01" {
		t.Fatalf("HELO MAC %s", got)
	}

	// Mute, then play the first track.
	mute := make([]byte, 18)
	_, _ = conn.Write(serverFrame("audg", mute))
	_, _ = conn.Write(serverFrame("strm", strmStart(httpPort, "/1.flac")))

	var events []string
	sentNext := false
	for {
		op, data, err := readClientFrame(r)
		if err != nil {
			t.Fatalf("after %v: %v", events, err)
		}
		if op != "STAT" {
			continue
		}
		ev := string(data[:4])
		if ev == "STMt" {
			continue
		}
		events = append(events, ev)
		if ev == "STMd" && !sentNext {
			// The decoder is ready: send the next track, as a server does for gapless.
			sentNext = true
			_, _ = conn.Write(serverFrame("strm", strmStart(httpPort, "/2.flac")))
		}
		if ev == "STMu" {
			break
		}
	}
	// A short track can start playing (STMs) before it is fully decoded (STMd);
	// the rest of the order is fixed.
	var stream []string
	starts := 0
	for _, ev := range events {
		if ev == "STMs" {
			starts++
		} else {
			stream = append(stream, ev)
		}
	}
	got := strings.Join(stream, " ")
	want := "STMc STMe STMh STMd STMc STMe STMh STMd STMu"
	if got != want || starts != 2 {
		t.Fatalf("events %v; want %s with two STMs", events, want)
	}

	cancel()
	lines := logs.lines(t)
	if l := findLine(lines, "connected"); l == nil || l["level"] != "info" || l["component"] != "slim" {
		t.Errorf("connected line %v in %v", l, lines)
	}
	if l := findLine(lines, "playing"); l == nil || l["rate"] != float64(44100) || l["component"] != "slim" {
		t.Errorf("playing line %v in %v", l, lines)
	}
}

func TestHandleBadStrmLogsWarn(t *testing.T) {
	var logs logBuf
	logger := zerolog.New(&logs)
	c := New(Config{Log: &logger})
	c.handle("strm", []byte{1})
	l := findLine(logs.lines(t), "bad strm")
	if l == nil || l["level"] != "warn" || l["error"] == nil || l["component"] != "slim" {
		t.Fatalf("bad strm line %v", l)
	}
}

func TestStat(t *testing.T) {
	b := stat{
		Event: "STMt", BytesReceived: 1 << 33, Jiffies: 7, OutputSize: 100, OutputFullness: 50,
		ElapsedMS: 12345, Timestamp: 99,
	}.encode()
	be := binary.BigEndian
	if len(b) != 53 || string(b[:4]) != "STMt" || be.Uint64(b[15:23]) != 1<<33 || be.Uint32(b[25:29]) != 7 ||
		be.Uint32(b[33:37]) != 50 || be.Uint32(b[37:41]) != 12 || be.Uint32(b[43:47]) != 12345 ||
		be.Uint32(b[47:51]) != 99 {
		t.Fatalf("bad STAT % x", b)
	}
}

func TestParseDiscovery(t *testing.T) {
	reply := []byte("ENAME\x06BrassyJSON\x048080IPAD\x0c192.168.1.10")
	s, ok := parseDiscovery(reply, netip.MustParseAddr("10.0.0.1"))
	if !ok || s.Name != "Brassy" || s.JSONPort != 8080 || s.Addr.String() != "192.168.1.10" {
		t.Fatalf("got %+v", s)
	}
}

func TestGain(t *testing.T) {
	d := make([]byte, 18)
	binary.BigEndian.PutUint32(d[10:], 32768)
	if g, ok := gain(d); !ok || g != 32768 {
		t.Fatalf("gain %d", g)
	}
}

func TestParseStrmReplayGain(t *testing.T) {
	b := strmStart(9000, "/1.flac")
	binary.BigEndian.PutUint32(b[14:18], 3<<15) // 1.5
	s, err := parseStrm(b)
	if err != nil {
		t.Fatal(err)
	}
	if s.Cmd != 's' || s.Value != 3<<15 {
		t.Fatalf("got %+v", s)
	}
}

// A stream started past a WAV or AIFF header carries its format in the strm
// fields, high sample rates included.
func TestParseStrmPCM(t *testing.T) {
	for fields, want := range map[string]decode.PCMParams{
		"2421": {Bits: 24, Rate: 48000, Channels: 2, Endian: true},
		"1310": {Bits: 16, Rate: 44100, Channels: 1, Endian: true, BigEndian: true},
		"3<21": {Bits: 32, Rate: 192000, Channels: 2, Endian: true},
		"2:20": {Bits: 24, Rate: 88200, Channels: 2, Endian: true, BigEndian: true},
		"2>21": {Bits: 24, Rate: 384000, Channels: 2, Endian: true},
		"????": {},
	} {
		b := strmStart(9000, "/1.wav")
		b[2] = 'p'
		copy(b[3:7], fields)
		s, err := parseStrm(b)
		if err != nil {
			t.Fatal(err)
		}
		if s.PCM != want {
			t.Errorf("%s: %+v, want %+v", fields, s.PCM, want)
		}
	}
}
