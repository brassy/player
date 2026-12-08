package player

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/tallica/music-client/audio"
)

// Swaps the global logger, so it must not run in parallel.
func TestNewEngineDefaultsToGlobalLogger(t *testing.T) {
	var buf bytes.Buffer
	saved := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = saved })

	e := NewEngine()
	e.Log.Info().Msg("x")
	if got := buf.String(); !strings.Contains(got, `"component":"player"`) {
		t.Fatalf("log %q", got)
	}
}

// queued makes a closed track holding samples.
func queued(t *testing.T, f audio.Format, gain uint32, samples ...int32) *Track {
	t.Helper()
	tr := NewTrack(f)
	tr.Gain = gain
	if err := tr.Write(samples); err != nil {
		t.Fatal(err)
	}
	tr.Close()
	return tr
}

func TestFillAppliesEachTracksReplayGain(t *testing.T) {
	f := audio.Format{Rate: 8000, Channels: 2}
	e := NewEngine()
	e.SetGain(1 << 15) // volume 0.5
	e.outFmt, e.playing = f, true
	// The first track has none, the second +6 dB (2.0); a third keeps the
	// queue from running dry, so fill doesn't reopen the output.
	e.Add(queued(t, f, 0, 1000, 1000))
	e.Add(queued(t, f, 2<<16, 1000, 1000))
	e.Add(queued(t, f, 1<<14, 1000, 1000))

	dst := make([]int32, 4)
	e.fill(e.gen, dst)
	want := []int32{500, 500, 1000, 1000}
	for i := range want {
		if dst[i] != want[i] {
			t.Fatalf("samples %v, want %v", dst, want)
		}
	}
}

func TestScaleClipsAndKeepsUnity(t *testing.T) {
	p := []int32{1 << 30, -1 << 30, 7}
	scale(p, 1<<16)
	if p[2] != 7 || p[0] != 1<<30 {
		t.Fatalf("unity changed samples: %v", p)
	}
	scale(p, 4<<16)
	if p[0] != 1<<31-1 || p[1] != -1<<31 || p[2] != 28 {
		t.Fatalf("scaled %v", p)
	}
}

func TestTrackGain(t *testing.T) {
	if g := trackGain(1<<16, 0); g != 1<<16 {
		t.Fatalf("no replay gain: %d", g)
	}
	if g := trackGain(1<<15, 3<<16); g != 3<<15 {
		t.Fatalf("0.5 x 3: %d", g)
	}
}
