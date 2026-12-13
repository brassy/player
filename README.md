# Brassy Player

The player engine of [Brassy](https://github.com/brassy/brassy), as a Go library,
`github.com/brassy/player`: a Slimproto (Squeezebox protocol) player that decodes and plays
bit-perfect on macOS, and works like any squeezelite player: the server finds it, streams to it
and drives it. It also ships Brassy Menubar, a macOS menu bar app built on it with
[menuet](https://github.com/caseymrm/menuet) v2.20.0. The app is made for the Brassy server
(`brassyd`, also packaged as Brassy.app), shows what plays and sends the transport buttons back
to the server's queue.

## Features

- **Discovery:** finds servers by UDP broadcast on port 3483, or connects to a fixed `host[:port]`.
- **Formats:** FLAC (including the headerless streams a seek produces), WAV, AIFF, raw PCM, MP3 and
  Ogg Vorbis, decoded in pure Go, and AAC (ADTS and M4A, HE-AAC included) and ALAC, decoded with
  AudioToolbox. All play bit-perfect at the source sample rate through an AudioQueue. The encoder
  delay in M4A files is trimmed, so AAC plays gaplessly too.
- **Gapless:** each stream decodes into its own 20-second buffer. `STMd` asks the server for the
  next track, which then follows without a gap. If the sample rate changes, the output reopens.
- **Volume:** applies the server's `audg` gain, and each track's ReplayGain from `strm s` on top of
  it. Unity gain leaves the samples untouched.
- **Reconnects:** playback continues from the buffers while the control connection is down.
- **Menu:** the menu bar shows an SF Symbol: a note, or a waveform while playing. The menu shows:
  - the cover art, fetched from the server at 560 px with rounded corners and cached in
    `~/Library/Caches/brassy-menubar/artwork`, or a drawn record when a track has none;
  - the title, then "Artist — Album";
  - a progress bar with elapsed and remaining time, drawn with CoreGraphics and CoreText
    (`internal/macui`) so it matches light and dark mode;
  - a quiet quality line, such as "Hi-Res Lossless  FLAC 24-bit / 96 kHz";
  - Play/Pause, Next, Previous and Mute with SF Symbol icons, and a volume slider. Both bars show a
    knob and the value under the pointer, and set it on click or drag. While dragging, the bar
    thickens and fills in the accent colour up to a raised knob under the pointer; the drop sets
    the value, and dragging off the bar cancels;
  - the server picker, the Control picker and the player name.

  Track info and controls use the server's JSON-RPC interface (`/jsonrpc.js` on the HTTP port
  from the discovery reply).
- **Remote control:** the Control menu lists the other players brassyd knows, such as a WiiM Pro
  Plus reached over UPnP or its Squeezelite player. Pick one and the menu shows what it plays,
  with its cover, progress, quality and volume, and the buttons and sliders drive it through
  brassyd's REST API (`/api/v1/devices` and `/api/v1/sessions/{id}`). "This Mac" goes back to the
  built-in player, which keeps playing whatever the server sends it. The choice is saved. This
  needs brassyd: other Slimproto servers list no players there.

## Build and run

```sh
make build  # builds bin/brassy-menubar
make app    # builds the "bin/Brassy Menubar.app" bundle
make run    # builds the app and opens it
make test   # tests with -race; those that need ffmpeg skip without it
make clean  # removes bin/
```

You can also run `go run ./cmd/brassy-menubar -server 192.168.1.10 -name "Study"`. The flags
are saved as preferences, except `-debug`, which logs protocol and output events at debug level
for that run only. Logs go to stderr, so they show when the binary runs from a terminal.
The player identifies itself with a random, locally administered MAC address, which is created on
first run and then kept.

On the brassyd side, enable Slimproto with `brassyd --slimproto`.

## Layout

| Path | Package | Purpose |
|---|---|---|
| `/` | `player` | Track queue, per-track buffers, gapless switching, events |
| `slim` | `slim` | Slimproto: discovery, HELO/STAT, `strm`/`audg`/`setd`/`serv`, stream fetch |
| `decode` | `decode` | FLAC, PCM (WAV/AIFF/raw), MP3, Ogg Vorbis (pure Go), AAC and ALAC (AudioToolbox, cgo) to 32-bit PCM |
| `audio` | `audio` | AudioQueue output (cgo) |
| `cmd/brassy-menubar` | `main` | The menu bar app |
| `internal/lms` | `lms` | JSON-RPC client for status and commands |
| `internal/brassy` | `brassy` | brassyd REST client: the server's players and their sessions |
| `internal/macui` | `macui` | SF Symbol icons and the rendered progress bar (cgo, AppKit) |

The first four packages are importable, so another program can embed the player: the engine
is the module root, `github.com/brassy/player`, and the others sit under it, such as
`github.com/brassy/player/slim`. They build on macOS with cgo only, because `audio` uses
AudioQueue and `decode` uses AudioToolbox for AAC and ALAC.

## Limitations

- WMA is not decoded and not announced.
- An M4A file with its `moov` box after the audio can't be streamed and fails (`STMn`). brassyd
  rewrites such files before sending them.
- A seek within MP3 or Ogg restarts the stream at a byte offset. MP3 resyncs, but Ogg Vorbis
  needs its headers, so seeking in Ogg fails (`STMn`).
- No synchronized playback with other players: `strm u` timestamps are ignored.
- Elapsed time is corrected by a fixed estimate of output latency (150 ms).

## Contributing

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/),
for example `fix(macui): draw the progress bar for the menu's appearance`. Record user-visible
changes under `[Unreleased]` in [CHANGELOG.md](CHANGELOG.md), which follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## Licensing

Brassy Player is released under the [MIT License](LICENSE).

This is a clean-room implementation, written from the public SlimProto protocol documentation and
from brassyd's own MIT-licensed server. No GPL player or server code was consulted. All dependencies
are permissively licensed: menuet (MIT), mewkiz/flac (Unlicense), go-mp3 (Apache-2.0),
oggvorbis (MIT) and zerolog (MIT).
