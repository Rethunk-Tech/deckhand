# Changelog

Notable changes to `deckhand`. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Fixed

- `deckhand --version` no longer prints `(unknown)` for an installed release.

## [0.6.2] - 2026-12-29

### Fixed

- An `apply` started right after another ended is no longer refused as still running.

## [0.6.1] - 2026-12-29

### Changed

- Sets take jq, gh, rg, node, shellcheck, yq, tokei, gitleaks, fzf, zoxide, atuin, eza, bat, delta, pandoc, weasyprint, skopeo, kubectl and doctl from Homebrew instead of `dnf`, `apt` or (for yq) `go install`, and install Homebrew where they need it. A tool already present is left alone.

### Fixed

- Debian's apt `yq` no longer counts as Mike Farah's, and a tool hidden on `PATH` behind another program of its name says so.
- On a terminal, `apply` and `install` show each command and its output as it runs, and name the checks (also on a bare `deckhand`) or download they are waiting on, instead of looking hung. Piped and `--json` output is unchanged.

## [0.6.0] - 2026-12-29

### Fixed

- Debian's unrelated `grok` package no longer counts as xAI's Grok CLI.

### Changed

- The `sessions` set gains bc, file, xxd, patch, perl, ssh, scp, strings and python, and drops difft, typos, watchexec, buf and zizmor.
- New opt-in sets: `documents`, `database`, `containers`, `cloud`, `dotnet` and `vm`; `cloud-hypervisor` is a built-in from its pinned release.
- The printed Debian command runs `apt-get update` first, so it works on a machine that never fetched its package lists.
- On Debian `fd` comes from Homebrew: apt's package gives only `fdfind`, which agent shells cannot run as `fd`.

## [0.5.0] - 2026-12-29

### Added

- `install NAME...` takes built-in entries with no config: claude, cursor-agent, agy, codex, grok, brew, uv, bun, go, shfmt, gate, rgit, repo-ops and deckhand. A user's own `[install.NAME]` wins; with no name nothing built-in is installed.
- Install kinds `script` (a maker's installer, https only, downloaded whole, run with no terminal under a time limit), `brew`, system packages (`dnf`, `apt`: listed, never run) and ordered `sources`.
- `install --set bosun`, `sessions` and `terminal` (sets are in `internal/tools/sets.toml`), `install --list`, and `--json` events.
- The report knows the maker-installed CLIs and their update verbs.
- `install --set terminal` also installs oh-my-bash and ble.sh and writes the shell setup that loads them in a person's terminal only, never in an agent's shell; installing Homebrew adds its folders to `PATH` after the system's.
- `install` ends a run that left something missing with what waits and the root commands (`needed` in `--json`); `--list --json` marks another maker's program with `wrong_maker`.
- `starship` and `rustup` are checked against their published checksum, output says what was not verified, and Debian's `batcat` and `fdfind` count as `bat` and `fd`.

## [0.4.0] - 2026-12-27

### Added

- `--system`: `deckhand --system` reports only system package rows, and `deckhand apply --system` also upgrades dnf, AUR (paru or yay), snap and system Flatpak packages from a terminal, leaving held ones out.
- `lpf` manager: a locally built package (RPM Fusion `lpf-*` recipe) behind its recipe is reported, and `apply` runs `lpf update` for it: from a terminal with `DISPLAY` lpf opens its licence and password dialogs; otherwise it runs unattended and prints the command to paste when a licence or password is needed.

### Fixed

- A uv tool installed from a GitHub repository (`git+https://github.com/OWNER/REPO`, bare or at a version tag) follows its releases instead of staying `untracked`.
- `--help`, `-h` and `help` print the usage and exit 0 (they exited 2 as an unknown flag or tool); `hold`, `apply` and `install` print their own usage for `--help` or `-h` before doing anything.
- A Go toolchain on an rc is not offered an older stable (and an ` X:exp` GOVERSION is compared as the version before the space).
- A nested private Go module is judged against its `<subdir>/` tags, not the clone root's.
- A private Go module installed on a prerelease is offered a newer prerelease tag.
- A `+incompatible` Go module version is ignored unless that is what is installed.
- A `gopkg.in` install path is left unchanged (no extra `/vN`).
- `dotnet` orders a prerelease tool version below its release, so an installed preview is not dropped as unorderable.
- `dotnet` strips the trailing comma from a tool's command list so the row is not flagged as a ghost.
- Android command-line tools download is bounded to 15 minutes so a stall cannot hold the apply lock.
- Android ignores leftover `.deckhand-*` bootstrap directories when listing SDK packages.
- Unowned skips binaries under the Android SDK root android actually uses (`ANDROID_HOME` / `ANDROID_SDK_ROOT`).
- `dnf check-update` is bounded to five minutes so a lock or mirror stall cannot hang the report.
- Flatpak names a custom installation with `--installation=NAME` instead of `--NAME`.
- A damaged brew pin record errors on restore and leaves the user's pins untouched.
- A tap formula's bottle or resource revision is not treated as an update.
- An AppImage listed as Not specified still reports a pending GearLever update.
- Self-tool and AppImage latest commands keep prerelease suffixes and ignore ANSI styling.
- GearLever's AppImage folder expands only a leading ~/.
- GitHub lookups take the gh keyring token once, bounded like other commands.
- Web lookups and the HTTP cache share a 32 MiB body limit, and a larger cached response is passed through whole.
- The HTTP and AppImage SHA-1 caches stay under ~/.cache/deckhand even when XDG_CACHE_HOME is set.
- `apply` refuses to run on platforms without a Unix lock.
- A hold covers a `self` tool whose latest version is unknown.
- An update after which the installed version cannot be read fails.
- `apply` finds an updated tool by its binary when its row name changed.
- `hold` refuses any unknown dash flag.
- `hold --until` lasts to the end of that local day, and an invalid date in `holds.toml` is an error.
- A registry version nothing can order is never offered.
- A live hold beats an expired one for the same tool, and two `hold` commands at once keep both holds.
- cargo, rustup, uv, bun and user services are found where their environment variables put them (`CARGO_HOME`, `CARGO_INSTALL_ROOT`, `RUSTUP_HOME`, `UV_*`, `XDG_*`, `BUN_INSTALL`).
- A uv tool whose requirement wraps onto a second line is listed.
- A user service that runs `uv tool upgrade` through `env`, a shell, with `--all` or with several names marks those tools.
- An unscoped npm package updates from its `publishConfig` registry.
- A bun git dependency with an `@` in its URL keeps its name.
- `install` never replaces a file that is already there.
- With several clones of one name, a binary belongs to the clone holding its commit.
- A NuGet version its author unlisted is never offered to a `dotnet` tool.
- Two reports at once can no longer cache one response's ETag with another's body.
- `dnf` fails only when every enabled repo failed, not when the one repo it refreshed did.
- More than about 250 AUR packages no longer fail the AUR lookup.
- A uv tool installed from a clone's subdirectory keeps that subdirectory when reinstalled.

### Added

- `deckhand install [--dry-run]` installs the `[install.NAME]` tools that are missing, through go, uv, bun, cargo or a sha256-pinned GitHub release binary.

### Changed

- `apply` with no tool named prints `FAIL MANAGER check` and exits 1 when a manager could not be listed or checked.
- Each `go env` key is read once per go-manager run.

## [0.3.0] - 2026-12-22

### Changed

- A cancelled or timed-out command gets SIGTERM before SIGKILL.
- A unit that starts a clone's binary through `env` or `sh -c` marks it as a service again, and a refused Flatpak cleanup names its `sudo` line.

### Added

- `deckhand apply` with no tool named starts with `brew update` and ends with the brew, Flatpak, uv and npm cleanups; held formulae are pinned around the brew one, and a busy uv cache is skipped.
- `deckhand apply --dry-run` lists what an apply would run.
- Every apply ends with `updated N, skipped M` (before the `failed:` line).
- `deckhand hold` with no arguments lists the holds, and saving a hold that matches no current row warns.
- `--json` marks the later-on-PATH side of a duplicate with `later`.

### Fixed

- `apply --major` leaves the later-on-PATH side of a duplicate alone, naming it is refused, and it alone no longer makes the report exit 1.
- A child holding a command's output open no longer outlasts its timeout; the refresh and cleanup stages are bounded.
- brew reads the newest of several kegs as installed.
- A failed apply ends on a `failed:` line naming what failed.
- Holds and the major gate apply to managers that judge outdatedness themselves (self, android, appimage, bunrt, rustup, gotc).
- Naming the later-on-PATH copy of a duplicate (`apply x:claude`) no longer updates it.
- `deckhand hold` refuses a VERSION nothing can order (`0.17.x`, `^0.17`, `latest`).
- A failed brew pin is restored, and `brew upgrade` no longer runs Homebrew's cleanup, which could autoremove a held dependency.
- `npm link` packages are listed as `untracked` and never overwritten.
- A failing self-tool version command no longer drops every `self` row; that tool is listed as `lookup-failed`.
- A uv reinstall keeps `--with` extras and git sources, and refuses a requirement it cannot rebuild.
- A user service marks a tool only when its `ExecStart` program is that binary, `GONOPROXY` globs match as Go does, and an AppImage rebuilt at the same version no longer fails as "no move".
## [0.2.0] - 2026-12-20

### Added

- An `aur` manager reports foreign pacman packages against the AUR RPC (report only).
- `--timings` prints each manager's listing time, the slowest lookups and the totals to stderr.
- tools.toml: `[appimage.NAME]` takes `latest` and `update` commands; `self_update` takes `disable_env` or `always`.
- Web lookups revalidate from an on-disk cache (ETag or Last-Modified); entries unused for a day are removed.

### Changed

- Faster report: lookups start as soon as their claim-order prefix has listed, cache keys fetch concurrently, cargo reads the crates.io sparse index, and brew, appimage and go overlap their own calls.
- Rows print sorted by key; pinned rows show no target and are left out of the default text output.
- Self-updaters claim before AppImages.
- `[ahead]` rows and self-updaters with no known latest are left out of the default text output.
- AppImages are checked without starting GearLever: deckhand reads its installed list from its files and checks embedded zsync update info itself (GitHub releases by their latest-download link), keeping GearLever for applying.

### Fixed

- The web cache reads only the validators from a meta file with extra lines.
- golangci gosec settings follow canon; an unused `nolint:gosec` in the dnf manager is gone.

## [0.1.1] - 2026-12-19

### Added

- A release workflow publishes a GitHub release from each tag's annotation.

### Fixed

- Live registry tests skip, instead of failing, when the network is unreachable.

## [0.1.0] - 2026-12-19

### Changed
- android: package updates run `android sdk install` (sdkmanager is deprecated in cmdline-tools 24), keeping `sdkmanager` only when the `android` binary is absent.

### Fixed
- clone: a branch build is judged against the local branch it was built from (named in the note) and is current at that branch's tip, not against the default branch.
- clone: a clone that installs several binaries is one row named after the clone, listing them all; update rebuilds each.
- report: an up-to-date `self` row is current even with an explanatory note; problem flags (lookup-failed, held) keep it in info.

### Added
- android: reports `~/Android/Sdk` packages (ANDROID_HOME) against Google's repository manifest; platform-tools, emulator and cmdline-tools get upgrade targets via `sdkmanager`, and updating `cmdline-tools;latest` installs sdkmanager itself (sha1-verified, no sudo). Versioned packages note the newest available.
- appimage: Mortar shows as `self` with its embedded version (read from the extracted binary, never launched) and latest from its GitHub releases; other self-updating AppImages go in `[appimage.NAME]` (`releases = "owner/repo"`) in tools.toml, not in code.
- tools.toml `bins` names the binaries an entry owns when its version command is a `sh -c`; `self_update` reads TOML files and dotted keys.

- npm and bun registry lookups resolve a scope's registry from the user and prefix npmrc and send its `_authToken` (or `gh auth token` for GitHub Packages) as a Bearer token.
- The unowned scan leaves out `#!` scripts and binaries resolving into Cursor's or LM Studio's install trees.
- Read-only report across the Go, local-clone, cargo, uv and bun managers, as text or `--json`, with exit codes 0 to 3.
- Report covers rustup, brew (with tap mirrors), flatpak, npm, dotnet tools, GearLever AppImages, tools.toml self-updaters, the bun runtime, a pinned Go toolchain, uv Pythons, snap and dnf (report only) and unowned PATH binaries, with lookups bounded.
- `deckhand apply [--major] [[MANAGER:]TOOL...]` updates actionable rows under a lock, with holds as ceilings, brew pin and restore, staged clone builds, and a per-row version re-read.
- `deckhand hold` pins a tool below a version or skips it, with an expiry date.
- `tools.toml` and `tools.d/*.toml` describe third-party tools no manager covers.
- uv packages an enabled user systemd unit upgrades report `self`, naming the unit.
- `.deckhand.toml` at a clone's root, read from the built branch, overrides the version command, recipe, generate step and prefix variable.

### Fixed
- Text output is a table aligned per section, with the home directory shown as `~`.
- report: a verdict a manager decides itself (self, android, bun) now honours hold ceilings and the major gate, so `apply` no longer crosses a hold or a major.
- cargo: updates fall back to `cargo install NAME@VERSION` when cargo-binstall is not on PATH.
- npm: globals installed into brew's prefix are reported again; only what brew's node formula ships (npm, node-gyp, corepack) stays with brew.
- go: `apply` reinstalls with the `-tags` recorded in each binary's build info.
- go: a module row reports the lowest version among its binaries, so an older sibling is no longer hidden.
- go and the pinned Go toolchain run `go env` from `/`, so the working directory's module `go` and `toolchain` lines no longer change the result or trigger a download.
- rustup: `rustup check` lines match case-insensitively (1.29 prints `update available`), and only version-named toolchains are `pinned`; a failed check leaves channels with latest unknown and marks the report degraded.
- rustup rows stay listed when `rustup check` cannot reach the network, with latest unknown.
- Up-to-date system and nightly rows count as current, self-updating uv tools show their latest, and GitHub release lookups authenticate through gh (the anonymous API limit left Mortar unknown).
- snap: rows show the pending refresh version, or the installed one, as latest instead of unknown.
- rustup: the nightly row shows the latest from `rustup check` instead of unknown.
- clone: a Go binary whose module path is declared by a go.mod at a fleet clone's root or one directory down (a fork keeping its upstream path, as wails3) is claimed when the clone holds its revision.
- dnf: non-root dnf5 failed repo_gpgcheck repos with "Signing key not found"; the keys root imported are copied into the user cache before check-update.
- npm updates of a package published to another registry (GitHub Packages) install from that registry with its token.
- GitHub Packages lookups use the gh keyring login before a narrower `GITHUB_TOKEN`.
- Clone builds pass the clone path as `SRC_HOME`, `GOBIN` only for Go repos and `PREFIX` only for others, keep a uv tool's python and extras on reinstall, check a non-Go staged binary reports the new commit, and read a dirty build of an older commit as outdated.

- brew `_N` revisions are ordered in holds, major detection and tap compares; a dependency upgraded by apply no longer reports FAIL.
- `deckhand hold TOOL VERSION` on an unqualified skip-only tool exits 2; SIGTERM stops apply like SIGINT; a failed brew pin skips that manager's updates.
- apply blocks and pins from unfiltered rows and leaves the later-on-PATH side of a duplicate alone.
- Report: unowned binaries show `unresearched`, `+build` pairs and failed lookups are info, duplicates name the first on PATH, a failing dnf repo marks the report degraded, and a qualified unknown tool on a failed manager exits 3.

[Unreleased]: https://github.com/Rethunk-Tech/deckhand/commits/main
