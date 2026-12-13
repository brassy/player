# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
Commits follow [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/), and their
types map to the sections below:

| Commit | Section |
|---|---|
| `feat` | Added, or Changed when it alters existing behavior |
| `fix` | Fixed |
| `perf`, `refactor` with a visible effect | Changed |
| `revert` | Removed or Fixed, whichever it undoes |
| `feat!`, `fix!` or a `BREAKING CHANGE:` footer | Changed or Removed, marked **Breaking** |
| `docs`, `test`, `build`, `ci`, `chore`, `style` | Usually omitted |

Security fixes go under Security and deprecations under Deprecated, whatever their commit type.

## [Unreleased]

## [0.1.0] - 2026-12-13

### Added

- Slimproto player that finds servers by UDP broadcast on port 3483, or connects to a fixed
  `host[:port]`.
- Pure Go decoding of FLAC (including headerless seek streams), WAV, AIFF, raw PCM, MP3 and
  Ogg Vorbis, played bit-perfect at the source sample rate through an AudioQueue.
- AAC (ADTS and M4A, HE-AAC included) and ALAC decoded with macOS AudioToolbox and announced to
  the server, with the encoder delay of M4A files trimmed for gapless playback.
- Gapless playback with a 20-second buffer per track, reopening the output when the sample rate
  changes.
- Server volume (`audg`), with unity gain leaving samples untouched.
- The server's ReplayGain, sent with each track (`strm s`), applied on top of the volume from
  the first sample of that track, so it switches exactly at a gapless transition.
- Playback continues from the buffers while the control connection is down.
- A Control menu that switches the menu to another of brassyd's players, such as a WiiM Pro Plus
  over UPnP or Squeezelite. The menu then shows that player's track and sends it the transport,
  seek and volume commands through brassyd's REST API.
- Menu bar app with cover art (cached in `~/Library/Caches/brassy-menubar/artwork`), title,
  artist and album, a progress bar with elapsed and remaining time, a quality line, transport
  and volume controls, a server picker and a player name.
- Click the progress bar to seek, with a knob and the times previewing the spot under the pointer
  (not in Ogg Vorbis).
- Volume slider with the same hover preview, and a Mute row.
- Drag the progress or volume bar: it thickens and fills in the accent colour up to a knob under
  the pointer, the times follow, and releasing seeks or sets the volume. Hovering also lightens
  the stretch between the current position and the pointer.
- `-server` and `-name` flags, saved as preferences.
- A `-debug` flag logs protocol and output events.
- `slim.Config.Log` sets the zerolog logger for the player; unset, it uses zerolog's global logger.

### Changed

- **Breaking:** the module is now `github.com/brassy/player`; the player engine is the root
  package, and the menu-bar app moved to `cmd/brassy-menubar`.
- **Breaking:** the menu-bar app is now Brassy Menubar (`io.github.brassy.menubar`); its saved
  server, name, player identity and artwork cache start fresh.
- Logs go through zerolog as timestamped, levelled lines on stderr, with a component field,
  instead of the standard `log` package.

### Fixed

- Raw PCM at 88.2, 176.4, 192, 352.8 and 384 kHz, as a server sends after seeking in a WAV or
  AIFF file, plays at its real rate.

[Unreleased]: https://github.com/brassy/player/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/brassy/player/releases/tag/v0.1.0
