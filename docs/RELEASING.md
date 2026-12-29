# Releasing

How a version of player is cut. CHANGELOG.md is the source of truth: the release
notes are its section for the tag, and `make release-notes` refuses a tag
without one, so a release never goes out with empty notes.

A release is the tag and its notes, with no binaries: library users import a
tag, and the menu bar app is built from source (`make app`).

## When

Suggest a release once `## [Unreleased]` has built up enough to be worth a
version, not after every fix.

## Version

[SemVer](https://semver.org/). Choose the bump from `[Unreleased]`:

- **major**: a breaking change, a new required setting, a removed flag or API
  (pre-1.0, this is a minor bump instead).
- **minor**: new features, flags or settings.
- **patch**: fixes only.

## Steps

1. `git fetch -q` and confirm `master` is clean and up to date with its remote.
2. `make check` passes.
3. In CHANGELOG.md, rename `## [Unreleased]` to `## [X.Y.Z] - YYYY-MM-DD`, add a
   fresh empty `## [Unreleased]` above it, and tidy the entries (merge
   duplicates, rewrite lines a later change superseded).
4. Update the links at the bottom:
   ```
   [Unreleased]: https://github.com/brassy/player/compare/vX.Y.Z...master
   [X.Y.Z]: https://github.com/brassy/player/compare/vPREV...vX.Y.Z
   ```
   For the first release, `[X.Y.Z]` points at
   `https://github.com/brassy/player/releases/tag/vX.Y.Z`.
5. Check the notes: `make release-notes TAG=vX.Y.Z`. It pins relative links to
   the tag and, from the second release on, adds a compare link.
6. Commit only CHANGELOG.md: `chore(release): vX.Y.Z`.
7. Tag: `git tag -a vX.Y.Z -m "vX.Y.Z"`.
8. **Stop and ask** before pushing: `git push && git push origin vX.Y.Z`.

Pushing the tag publishes the release: CI runs the checks on the tagged commit
and, only if they all pass, creates the GitHub release with these notes.

## Downstream

Brassy's desktop app embeds this module: bump `github.com/brassy/player` in
brassy's `desktop/go.mod` to the new tag when it needs the release.
