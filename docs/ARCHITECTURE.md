# Architecture

How player is put together and the invariants the code relies on but can't show
by itself. Setup, commands and the package layout are in
[DEVELOPMENT.md](DEVELOPMENT.md).

## Principles

- A library first: the engine (`player`, `slim`, `decode`, `audio`) knows
  nothing of the menu bar app, so another program, such as Brassy's desktop app,
  can embed it.
- Bit-perfect: samples reach the AudioQueue at the source rate, and unity gain
  leaves them untouched.
- Pure Go decoding where a decoder exists; AudioToolbox only for AAC and ALAC.

## Components

The [package layout](DEVELOPMENT.md#layout) lists every package. These carry the
design:

- **`slim`** owns the control connection and one goroutine per stream. It turns
  `strm` commands into engine calls and engine events into `STAT` reports.
- **`decode`** turns a stream into interleaved, left-justified 32-bit PCM. It
  only reads forward, so a seek is a new stream from the server.
- **`player`** (the module root) queues tracks, each with its own buffer, and
  owns the output. It knows nothing of Slimproto.
- **`audio`** wraps an AudioQueue, which pulls samples from the engine on its
  own thread.
- **`cmd/brassy-menubar`** runs a `slim` client and draws the menu. What plays
  and the transport buttons go through the server, over `internal/lms` for this
  Mac and `internal/brassy` for brassyd's other players.

## Key flows

**Playing a track.** On `strm s`, `slim` opens a separate TCP connection to the
address the command names, sends the HTTP request it carries, and starts the
decoder for its format code. Decoded samples go into a new track's buffer. With
half a second decoded, or more if the server asks, playback starts by itself or
`STMl` tells the server the track is ready.

**Gapless change.** A decoder finishes up to 20 seconds, one buffer, before its
track does and reports `STMd`. The server then sends the next track, which
decodes into its own buffer. The audio callback moves from one track to the next
within a single fill, and `STMs` reports the switch. When the format differs,
the output is closed once its queued audio is heard, and reopened at the new
rate.

**Losing the server.** Only the control connection is retried. Streams and
buffered tracks are left alone, so playback goes on; the next `HELO` carries the
bytes received so far.

## Invariants

- The audio callback never waits for data and never logs: it reads what is
  buffered and fills the rest with silence. Work that can block, such as
  reopening the output, runs in its own goroutine.
- `outMu` is taken before `mu`, and the callback takes only `mu`: opening an
  output primes it through the callback, which would deadlock on `outMu`.
- Every output change raises the engine's generation number, and a callback from
  an older generation plays silence, so a closing output can't take samples from
  the next track.
- Flushing a track aborts its buffer, which is what frees a decoder blocked on a
  full one.
