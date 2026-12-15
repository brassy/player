# Changelog

All notable changes to this project are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project
adheres to [Semantic Versioning](https://semver.org/).

Commit types map to sections as described in
[CONTRIBUTING.md](CONTRIBUTING.md#commits).

Entries are curated, not a dump of the git log: one line each, leading with what
the user sees or does differently, under 25 words. Internals and refactors don't
get an entry.

## [Unreleased]

## [0.2.0] - 2026-12-15

### Added

- `-version` prints the menu bar app's version, commit and build date, and
  exits.
- `THIRD_PARTY_NOTICES.md` lists the licence of each dependency built into the
  app.
- `SECURITY.md` says how to report a vulnerability privately.
- Releases on GitHub carry their notes from this changelog.

### Security

- Built with Go 1.27.5, which fixes two excessive-CPU vulnerabilities in
  `net/http` (GO-2026-7051, GO-2026-7052).

## [0.1.0] - 2026-12-13

### Added

- Slimproto player that finds servers by UDP broadcast on port 3483, or connects
  to a fixed `host[:port]`.
- Pure Go decoding of FLAC (including headerless seek streams), WAV, AIFF, raw
  PCM, MP3 and Ogg Vorbis, played bit-perfect at the source sample rate through
  an AudioQueue.
- AAC (ADTS and M4A, HE-AAC included) and ALAC decoded with macOS AudioToolbox
  and announced to the server, with the encoder delay of M4A files trimmed for
  gapless playback.
- Gapless playback with a 20-second buffer per track, reopening the output when
  the sample rate changes.
- Server volume (`audg`), with unity gain leaving samples untouched.
- The server's ReplayGain, sent with each track (`strm s`), applied on top of
  the volume from the first sample of that track, so it switches exactly at a
  gapless transition.
- Playback continues from the buffers while the control connection is down.
- A Control menu that switches the menu to another of brassyd's players, such as
  a WiiM Pro Plus over UPnP or Squeezelite. The menu then shows that player's
  track and sends it the transport, seek and volume commands through brassyd's
  REST API.
- Menu bar app with cover art (cached in
  `~/Library/Caches/brassy-menubar/artwork`), title, artist and album, a
  progress bar with elapsed and remaining time, a quality line, transport and
  volume controls, a server picker and a player name.
- Click the progress bar to seek, with a knob and the times previewing the spot
  under the pointer (not in Ogg Vorbis).
- Volume slider with the same hover preview, and a Mute row.
- Drag the progress or volume bar: it thickens and fills in the accent colour up
  to a knob under the pointer, the times follow, and releasing seeks or sets the
  volume. Hovering also lightens the stretch between the current position and
  the pointer.
- `-server` and `-name` flags, saved as preferences.
- A `-debug` flag logs protocol and output events.
- `slim.Config.Log` sets the zerolog logger for the player; unset, it uses
  zerolog's global logger.

### Changed

- **Breaking:** the module is now `github.com/brassy/player`; the player engine
  is the root package, and the menu-bar app moved to `cmd/brassy-menubar`.
- **Breaking:** the menu-bar app is now Brassy Menubar
  (`io.github.brassy.menubar`); its saved server, name, player identity and
  artwork cache start fresh.
- Logs go through zerolog as timestamped, levelled lines on stderr, with a
  component field, instead of the standard `log` package.

### Fixed

- Raw PCM at 88.2, 176.4, 192, 352.8 and 384 kHz, as a server sends after
  seeking in a WAV or AIFF file, plays at its real rate.

[Unreleased]: https://github.com/brassy/player/compare/v0.2.0...master
[0.2.0]: https://github.com/brassy/player/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/brassy/player/releases/tag/v0.1.0
