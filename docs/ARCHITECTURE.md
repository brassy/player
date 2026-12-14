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

<!-- One short section or table row per component: its job and what it
depends on. -->

## Key flows

<!-- The two or three paths that matter most, step by step. -->

## Invariants

<!-- Things that must stay true, and why. -->
