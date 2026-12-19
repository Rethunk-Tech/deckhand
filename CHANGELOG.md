# Changelog

Notable changes to `deckhand`. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Read-only report across the Go, local-clone, cargo, uv and bun managers, as text or `--json`, with exit codes 0 to 3.
- Report covers rustup, brew (with tap mirrors), flatpak, npm, dotnet tools, GearLever AppImages, tools.toml self-updaters, the bun runtime, a pinned Go toolchain, uv Pythons, snap and dnf (report only) and unowned PATH binaries, with lookups bounded.
- `deckhand apply [--major] [[MANAGER:]TOOL...]` updates actionable rows under a lock, with holds as ceilings, brew pin and restore, staged clone builds, and a per-row version re-read.
- `deckhand hold` pins a tool below a version or skips it, with an expiry date.
- `tools.toml` and `tools.d/*.toml` describe third-party tools no manager covers.
- uv packages an enabled user systemd unit upgrades report `self`, naming the unit.
- `.deckhand.toml` at a clone's root, read from the built branch, overrides the version command, recipe, generate step and prefix variable.

[Unreleased]: https://github.com/Rethunk-Tech/deckhand/commits/main

### Fixed

- Clone builds pass the clone path as `SRC_HOME`, `GOBIN` only for Go repos and `PREFIX` only for others, keep a uv tool's python and extras on reinstall, check a non-Go staged binary reports the new commit, and read a dirty build of an older commit as outdated.
