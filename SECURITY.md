# Security

## Supported versions

The latest tagged release. There are no long-lived release branches, so a fix ships in the next tag
rather than being backported.

## Reporting a vulnerability

Use GitHub's **private vulnerability reporting** on this repository (Security → Report a
vulnerability). It stays private until a fix ships.

Please do not open a public issue for a suspected vulnerability first.

## What is in scope

- Registry answers (proxy.golang.org, crates.io, PyPI, the npm registry) are parsed through size-capped
  JSON and text reads; a hostile answer must not make deckhand run code, read outside its caps, or
  panic (a panic exits 3).
- Version strings from registries and installed binaries are only ordered, never executed or used as
  paths.
- A fleet clone's `--version` output is run only for an ELF file in a user-owned PATH directory whose
  name matches a clone, and only its last hex run is read.
- `holds.toml` and `tools.toml` are parsed strictly (unknown keys fail).

## What is out of scope

- The user's PATH, the clones under `/usr/local/src` and `~/Projects`, and the files in
  `~/.config/deckhand/` are trusted: whoever can write them already runs code as the user.
- The argv in `tools.toml` entries is run as written; that is the feature.
