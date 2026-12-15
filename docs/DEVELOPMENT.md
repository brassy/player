# Development

Setting up, building and testing player. Design is in
[ARCHITECTURE.md](ARCHITECTURE.md); working rules are in
[AGENTS.md](../AGENTS.md).

## Prerequisites

- macOS with the Xcode Command Line Tools: `audio`, `decode` and
  `internal/macui` build with cgo against AudioQueue, AudioToolbox and AppKit,
  so nothing builds on another OS.
- Go, at the version in `go.mod`.
- golangci-lint v2: `make check`, `make lint` and `make fmt` need it, and
  `make lint` is what checks Go formatting.
- Node.js for `npx`, which runs Prettier.
- ffmpeg, optional: tests that need it skip without it (see
  [Testing](#testing)).

## Layout

| Path                 | Package   | Purpose                                                                                             |
| -------------------- | --------- | --------------------------------------------------------------------------------------------------- |
| `/`                  | `player`  | Track queue, per-track buffers, gapless switching, events                                           |
| `slim`               | `slim`    | Slimproto: discovery, HELO/STAT, `strm`/`audg`/`setd`/`serv`, stream fetch                          |
| `decode`             | `decode`  | FLAC, PCM (WAV/AIFF/raw), MP3, Ogg Vorbis (pure Go), AAC and ALAC (AudioToolbox, cgo) to 32-bit PCM |
| `audio`              | `audio`   | AudioQueue output (cgo)                                                                             |
| `cmd/brassy-menubar` | `main`    | The menu bar app                                                                                    |
| `internal/lms`       | `lms`     | JSON-RPC client for status and commands                                                             |
| `internal/brassy`    | `brassy`  | brassyd REST client: the server's players and their sessions                                        |
| `internal/macui`     | `macui`   | SF Symbol icons and the rendered progress bar (cgo, AppKit)                                         |
| `internal/version`   | `version` | Version, commit and date, stamped by the Makefile's `-ldflags`                                      |

The first four packages are the importable library; see
[README.md](../README.md#use-as-a-library).

## Make targets

| Target                          | What it does                                                                |
| ------------------------------- | --------------------------------------------------------------------------- |
| `make check`                    | vet, lint, test, build: with `make fmt-check`, the gate before every commit |
| `make build`                    | `bin/brassy-menubar`, version-stamped                                       |
| `make app`                      | The `bin/Brassy Menubar.app` bundle                                         |
| `make run`                      | Builds the app and opens it                                                 |
| `make install`                  | Version-stamped binary into `$GOBIN`                                        |
| `make test`                     | Tests with the race detector, as CI runs them (`make race` is the same)     |
| `make vet`, `make lint`         | `go vet`; golangci-lint, including Go formatting                            |
| `make fmt`                      | golangci-lint's formatters, then Prettier (Markdown at 80 columns)          |
| `make fmt-check`                | Fails if Prettier would change anything; CI runs it                         |
| `make audit`                    | govulncheck: vulnerabilities the code can reach                             |
| `make notices`                  | THIRD_PARTY_NOTICES.md from the modules the app links                       |
| `make notices-check`            | Fails if THIRD_PARTY_NOTICES.md is stale                                    |
| `make release-notes TAG=vX.Y.Z` | Print a version's CHANGELOG section                                         |
| `make clean`                    | Removes `bin/`                                                              |

CI runs the same checks through `tallica/workflows`' `go.yml` on a macOS runner,
since the packages don't build on Linux.

## Testing

`decode` and `slim` tests generate their fixtures with ffmpeg and skip where it
isn't installed; CI installs none. The M4A tests use macOS's `afconvert`, and
the HE-AAC test needs an ffmpeg built with the `aac_at` (AudioToolbox) encoder.

Before shipping a change to playback or the menu, run the app (`make run`)
against brassyd and check play, pause, seek, volume, a gapless transition and a
server switch by ear and eye: the tests don't reach AudioQueue output or the
menu's drawing.
