# Security

<!-- prettier-ignore -->
> [!WARNING]
> **AI-assisted project**<br>
> This codebase was built with [Claude Code](https://claude.com/claude-code). It
> works for the author's specific setup but has not been independently audited.
> Review the code before running it in any security-sensitive or production
> environment.

## What it can reach

The player holds no credentials and opens no listening port. It trusts the
server it connects to, as any Slimproto player does:

- It broadcasts a UDP discovery request on port 3483, from an ephemeral port,
  and connects to the server that answers, or to the `-server` given.
- It fetches each stream from the host and port the server's `strm` command
  names, and cover art from the URLs the server's status returns: a server can
  point it at any address the Mac can reach.
- It sends commands to the server's JSON-RPC endpoint and to brassyd's REST API
  over plain HTTP, without authentication.
- It writes only cover art, under `~/Library/Caches/brassy-menubar/artwork`, and
  its preferences in the macOS user defaults.

Run it only on a network whose server you trust.

## Reporting a vulnerability

Report it privately through
[GitHub's private vulnerability reporting](https://github.com/brassy/player/security/advisories/new),
not in a public issue. Include what you found, how to reproduce it, and the
version you ran. Expect an answer within a week; there is no bounty.

## Supported versions

Only the latest release gets fixes while the project is pre-1.0.
