<h1 align="center">deckhand</h1>

<div align="center">

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.27.5+-00ADD8?logo=go&logoColor=white)](go.mod)

</div>

---

Report and apply updates for the host's developer tools across package managers. deckhand targets Linux only. Package `deckhand`, module `github.com/Rethunk-Tech/deckhand`.

`deckhand` tells you which developer tools on this host have a newer release and, when asked,
updates them or, with `install`, adds listed tools that are missing. The report is read-only and exits 1 when an update would change something; nothing
updates on its own. A hold file pins or skips a tool, and a major bump needs an explicit flag.

## Quick start

```bash
go install github.com/Rethunk-Tech/deckhand/cmd/deckhand@latest
```

A worked example and the contracts: [HUMANS.md](HUMANS.md).

## Features

- One report across the Go, local-clone, cargo, rustup, uv, bun (packages and runtime), npm, brew, Flatpak, snap, AppImage, dotnet, Android SDK, dnf, lpf (Fedora locally built packages), AUR and Go toolchain managers, self and unowned PATH binaries, as text or `--json`; `--timings` prints where the run spent its time to stderr.
- `apply --system` also upgrades dnf, AUR (through paru or yay), snap and system Flatpak packages from a terminal; `--system` alone reports only those.
- `deckhand apply [--major] [--dry-run] [[MANAGER:]TOOL...]` updates the actionable rows, one by one, under a lock, and re-reads each version. With no tool named it first runs `brew update`, and ends with `brew cleanup` (which also autoremoves unused dependencies), `flatpak uninstall --unused`, `uv cache prune` and `npm cache verify`. Held formulae are pinned around the brew cleanup; Flatpak holds cover updates only. `--dry-run` lists the steps without running them.
- Exit codes: 0 nothing actionable, 1 an update is available, 2 usage error or no manager answered, 3 runtime error.
- `deckhand --help` (also `-h` or `help`) prints the usage; `deckhand hold|apply|install --help` prints that verb's usage. Both exit 0 without doing anything.
- Never downgrades: an install newer than the latest release is reported `ahead` and left alone.
- A major bump (the first non-zero version component) is listed apart from ordinary updates.
- `deckhand install [--dry-run]` installs the tools listed as `[install.NAME]` that are missing, through go, uv, bun, cargo, brew, a sha256-pinned GitHub release binary or a maker's own installer, and knows the agent CLIs by name; a present tool is never touched.
- `deckhand hold` caps a tool at a version or skips it, with an optional expiry date; with no arguments it lists the holds.

## Documentation

| Doc | Audience |
| --- | --- |
| [HUMANS.md](HUMANS.md) | Running and using the package |
| [AGENTS.md](AGENTS.md) | Internals, invariants, and why |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Process — commits, tests, docs |
| [SECURITY.md](SECURITY.md) | Vulnerability disclosure |
| [CHANGELOG.md](CHANGELOG.md) | Release notes |

## License

MIT — see [LICENSE](LICENSE). © 2026 Rethunk.Tech, LLC.
