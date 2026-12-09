// Package player plays decoded tracks back to back through the audio output.
package player

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/tallica/music-client/audio"
)

// Event is something the output did, reported to the server as a STAT.
type Event int

const (
	// TrackStarted: the output started playing a new track (STMs).
	TrackStarted Event = iota
	// Underrun: the output ran dry in the middle of a track (STMo).
	Underrun
	// Ended: the output played out the last track (STMu).
	Ended
)

// BufferSeconds is how much decoded audio each track buffers. The decoder of a
// track finishes this long before its end, which is when the server sends the
// next track.
const BufferSeconds = 20

// Track is one decoded stream waiting for, or in, the output.
type Track struct {
	Format audio.Format
	Codec  string // for display: FLAC, MP3, ...
	Bits   int    // the source's sample size
	// Gain is the track's ReplayGain from the server, as a 16.16 fixed-point
	// factor applied on top of the volume; 0 means none.
	Gain    uint32
	buf     *ring
	played  int64 // frames handed to the output
	started bool
}

// NewTrack makes a track for audio of format f.
func NewTrack(f audio.Format) *Track {
	return &Track{Format: f, buf: newRing(f.Rate * f.Channels * BufferSeconds)}
}

// Write queues decoded samples, waiting while the buffer is full. It fails once
// the track is flushed.
func (t *Track) Write(p []int32) error { return t.buf.write(p) }

// Close marks the end of the track's audio.
func (t *Track) Close() { t.buf.close() }

// Buffered is how much audio is waiting, in frames.
func (t *Track) Buffered() int {
	n, _ := t.buf.fill()
	return n / t.Format.Channels
}

// Engine owns the audio output and the queue of tracks.
type Engine struct {
	Events chan Event
	// Log is the engine's logger, by default zerolog's global logger with
	// component=player; set it before the engine is first used.
	Log zerolog.Logger

	gain atomic.Int64 // 16.16 fixed point

	outMu sync.Mutex // serializes output changes; never held by the callback
	out   *audio.Output

	mu       sync.Mutex
	tracks   []*Track
	cur      *Track // the track playing, or that played last
	outFmt   audio.Format
	gen      uint64 // changes whenever the output does, so old callbacks go quiet
	playing  bool   // playback is wanted
	paused   bool
	underrun bool
	ended    bool
	busy     bool // a reopen or close is pending
}

// NewEngine creates an idle engine.
func NewEngine() *Engine {
	e := &Engine{Events: make(chan Event, 32), Log: log.Logger.With().Str("component", "player").Logger()}
	e.gain.Store(1 << 16)
	return e
}

// SetGain sets the volume as a 16.16 fixed-point factor; 1.0 leaves the
// samples untouched.
func (e *Engine) SetGain(g uint32) { e.gain.Store(int64(g)) }

// Add queues a track after the ones already queued.
func (e *Engine) Add(t *Track) {
	e.mu.Lock()
	e.tracks = append(e.tracks, t)
	e.ended = false
	e.mu.Unlock()
}

// Kick starts playback if it is not paused: used when a track has buffered
// enough to start on its own.
func (e *Engine) Kick() {
	e.mu.Lock()
	paused := e.paused
	e.mu.Unlock()
	if !paused {
		e.Resume()
	}
}

// Wake starts the output for a newly buffered track when playback is already
// wanted: the server unpaused before the track was ready.
func (e *Engine) Wake() {
	e.mu.Lock()
	wanted := e.playing && !e.paused
	e.mu.Unlock()
	if wanted {
		e.Resume()
	}
}

// Resume starts or resumes playback.
func (e *Engine) Resume() {
	e.outMu.Lock()
	defer e.outMu.Unlock()
	e.mu.Lock()
	e.playing, e.paused = true, false
	e.mu.Unlock()
	e.ensureOutput()
	if e.out != nil {
		if err := e.out.Start(); err != nil {
			e.Log.Error().Err(err).Msg("output start failed")
		}
	}
}

// Pause pauses the output.
func (e *Engine) Pause() {
	e.outMu.Lock()
	defer e.outMu.Unlock()
	e.mu.Lock()
	e.paused = true
	e.mu.Unlock()
	if e.out != nil {
		e.out.Pause()
	}
}

// Stop drops every track and closes the output.
func (e *Engine) Stop() {
	e.outMu.Lock()
	defer e.outMu.Unlock()
	e.mu.Lock()
	for _, t := range e.tracks {
		t.buf.abort()
	}
	if e.cur != nil {
		e.cur.buf.abort()
	}
	e.tracks, e.cur = nil, nil
	e.playing, e.paused, e.underrun, e.ended = false, false, false, false
	e.gen++
	e.mu.Unlock()
	if e.out != nil {
		e.out.Close()
		e.out = nil
		e.Log.Debug().Str("reason", "stop").Msg("output closed")
	}
}

// State reports the engine's state for STAT and the menu.
type State struct {
	Playing, Paused bool
	ElapsedMS       uint32
	OutputSize      uint32 // bytes
	OutputFullness  uint32 // bytes
	Format          audio.Format
	Codec           string
	Bits            int
}

// State returns the current state.
func (e *Engine) State() State {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := State{Playing: e.playing && !e.paused && e.cur != nil, Paused: e.paused}
	if e.cur != nil {
		st.Format, st.Codec, st.Bits = e.cur.Format, e.cur.Codec, e.cur.Bits
		latency := int64(e.cur.Format.Rate) * 150 / 1000
		if played := e.cur.played - latency; played > 0 {
			st.ElapsedMS = uint32(played * 1000 / int64(e.cur.Format.Rate))
		}
	}
	for _, t := range e.tracks {
		n, size := t.buf.fill()
		st.OutputFullness += uint32(n * 4)
		st.OutputSize += uint32(size * 4)
	}
	return st
}

// ensureOutput opens an output for the first queued track; outMu must be held.
func (e *Engine) ensureOutput() {
	e.mu.Lock()
	if e.out != nil || len(e.tracks) == 0 || !e.playing {
		e.mu.Unlock()
		return
	}
	f := e.tracks[0].Format
	e.gen++
	gen := e.gen
	e.outFmt = f
	e.mu.Unlock()
	// Opening primes the buffers through the callback, which takes e.mu.
	o, err := audio.Open(f, func(dst []int32) { e.fill(gen, dst) })
	if err != nil {
		e.Log.Error().Err(err).Msg("output open failed")
		return
	}
	e.out = o
	e.Log.Debug().Int("rate", f.Rate).Int("channels", f.Channels).Msg("output opened")
}

// fill is the audio callback: it plays the queued tracks in order.
func (e *Engine) fill(gen uint64, dst []int32) {
	n := 0
	vol := e.gain.Load()
	e.mu.Lock()
	if gen == e.gen && e.playing && !e.paused {
		for n < len(dst) && len(e.tracks) > 0 {
			t := e.tracks[0]
			if t.Format != e.outFmt {
				// The next track needs another output; switch once this one is heard.
				e.reopenLocked(gen, "format change")
				break
			}
			if !t.started {
				t.started = true
				e.cur = t
				e.emit(TrackStarted)
			}
			k := t.buf.read(dst[n:])
			scale(dst[n:n+k], trackGain(vol, t.Gain))
			t.played += int64(k / t.Format.Channels)
			n += k
			if k > 0 {
				e.underrun = false
				continue
			}
			if t.buf.drained() {
				e.tracks = e.tracks[1:]
				continue
			}
			if !e.underrun {
				e.underrun = true
				e.emit(Underrun)
			}
			break
		}
		if len(e.tracks) == 0 && e.cur != nil && !e.ended {
			e.ended = true
			e.playing = false
			e.emit(Ended)
			e.reopenLocked(gen, "end of queue")
		}
	}
	e.mu.Unlock()
	clear(dst[n:])
}

// trackGain combines the volume with a track's ReplayGain, both 16.16 fixed
// point; a ReplayGain of 0 means none.
func trackGain(vol int64, rg uint32) int64 {
	if rg == 0 {
		return vol
	}
	return vol * int64(rg) >> 16
}

// scale multiplies samples by the 16.16 fixed-point factor g, clipping at full
// scale; unity gain leaves them untouched.
func scale(p []int32, g int64) {
	if g == 1<<16 {
		return
	}
	for i, s := range p {
		p[i] = int32(max(-1<<31, min(int64(s)*g>>16, 1<<31-1)))
	}
}

// reopenLocked closes the output once what it has queued is heard, and opens
// one for the next track, if any; e.mu must be held. The reason is logged from
// the goroutine, never from the audio callback.
func (e *Engine) reopenLocked(gen uint64, reason string) {
	if e.busy {
		return
	}
	e.busy = true
	go func() {
		time.Sleep(200 * time.Millisecond)
		e.outMu.Lock()
		defer e.outMu.Unlock()
		e.mu.Lock()
		e.busy = false
		current := gen == e.gen
		if current {
			e.gen++
		}
		e.mu.Unlock()
		if !current {
			return
		}
		if e.out != nil {
			e.out.Close()
			e.out = nil
			e.Log.Debug().Str("reason", reason).Msg("output closed")
		}
		e.ensureOutput()
		if e.out != nil {
			if err := e.out.Start(); err != nil {
				e.Log.Error().Err(err).Msg("output start failed")
			}
		}
	}()
}

func (e *Engine) emit(ev Event) {
	select {
	case e.Events <- ev:
	default:
	}
}
