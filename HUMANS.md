# HUMANS.md

Run and use `deckhand`. Internals: [AGENTS.md](AGENTS.md).

## Quick start

```bash
go install github.com/Rethunk-Tech/deckhand/cmd/deckhand@latest
```

```bash
deckhand                  # what needs attention
deckhand --help           # usage: every verb, flag and exit code
deckhand --json --all     # every tool, machine-readable
deckhand uv:ruff          # one tool of one manager
deckhand --managers       # which managers were detected
deckhand hold uv:ruff 0.17.8 --reason "0.18 breaks lint" --until 2027-03-01
deckhand hold clone:widget --skip
deckhand hold --rm uv:ruff
deckhand hold             # list holds
deckhand install --dry-run  # then without it: install the missing listed tools
```

`install` reads `[install.NAME]` tables from `~/.config/deckhand/tools.toml` or `tools.d/*.toml`.
NAME is the binary; each table sets one of `go`, `uv`, `bun`, `cargo` or `release`:

```toml
[install.widget]
go = "example.com/widgets/cmd/widget"  # @latest unless a version is given

[install.sifter]
uv = "git+https://example.com/sifter.git"

[install.bolt]
release = { repo = "example/bolt", version = "1.0.0", asset = "bolt-linux-amd64", sha256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" }
```

`release` downloads that asset (a bare executable, not an archive) from the GitHub release tagged `v`
plus `version`, and places it in `~/.local/bin` only if its sha256 matches; otherwise nothing is
installed.

The package has no importable API: `deckhand` is a command, and `--json` is its interface.

## Contracts

| Behaviour | Contract |
| --- | --- |
| Report | Read-only; exit 0, 1 (actionable rows), 2 (usage, unknown tool, no manager answered), 3 (runtime error, including a panic) |
| `--json` | Always carries `actionable`, `major`, `info`, `current`, `managers`, `degraded`; every row is present whatever the text shows |
| A manager that fails | Its rows are dropped and its `error` is in `managers`; the others stay |
| A registry that fails | Rows keep `latest: unknown`; the manager carries `latest_error` and the run is `degraded`; exit stays 0 unless another row is actionable |
| Major bump | The first non-zero component (`0.17` to `0.18` is major); listed in `major`, never in a bare apply |
| Never downgrade | An install above the latest release is `ahead`, `info` |
| `hold TOOL VERSION` | Stores a ceiling the tool still updates up to; `clone` takes `--skip` only, and a VERSION that is neither semver nor PEP 440 is refused (exit 2); a hold matching no row is saved with a warning |
| `tools.toml`, `tools.d/*.toml` | `[tool.NAME]` with `version`, optional `update`, `latest` (argv arrays) and `self_update` (`{ file, key }`, `{ disable_env = "VAR" }` or `{ always = true }`); a self-updating tool with `latest` shows it without a target; a tool in two drop-ins is an error |
| `install [--dry-run]` | Installs only what is missing: a binary on PATH or in a go, uv, bun or cargo bin directory is present and left alone. A live hold on NAME skips it; a missing manager prints the command that gets it and the rest still install. User space only, never sudo. Takes the apply lock. Exit 0 nothing left missing, 1 something is (dry run included), 2 usage or nothing listed, 3 runtime error, 4 locked |
| `[appimage.NAME]` in the same files | `releases = "owner/repo"`, keyed by the name GearLever lists (no commit suffix): the AppImage updates itself, so its row is `self` with the version embedded in the binary and latest from that repo's GitHub releases; or `latest` (and optional `update`, run with `$APPIMAGE` set) argv arrays for one GearLever cannot track |
| `apply [--major] [--system] [--dry-run] [[MANAGER:]TOOL...]` | With no tool named: `brew update` first, then the updates, then `brew cleanup` (autoremoves unused dependencies; held formulae are pinned around it), `flatpak uninstall --unused` (holds cover updates only), `uv cache prune` (skipped while uv is in use) and `npm cache verify`. `--dry-run` lists all of it and runs none (exit 1 if anything would update, is refused or could not be checked; it skips `brew update` and leftover pins from a died run are not restored first). The output ends with `updated N, skipped M` (tool rows, not stages), then a `failed:` line on failure. One at a time (`flock` on `~/.cache/deckhand/apply.lock`, exit 4 naming the holder's pid); each update is re-read afterwards and no move is a failure; exit 0 all done, 1 any failure (a failed stage, or with no tool named a manager that could not be listed or checked, included) or a named row not applied, 2 usage, 3 runtime error; without `--system` never runs sudo itself, prints the line. An `lpf` row is the exception to both: from a terminal with `DISPLAY`, `lpf update` opens its licence and password dialogs (lpf runs sudo to install); without either it runs unattended, and a recipe with a licence is not started. A declined or cancelled run is a failure that prints the command |
| `--system` | Report: only dnf, AUR, snap, lpf and system Flatpak rows. See [System packages](#system-packages) |

## Requirements

Go 1.27.5 or newer, plus `lefthook` and `gitleaks` on PATH if you want the git hooks.

```bash
lefthook install
```

That is per clone; git does not commit hooks. Pre-commit scans staged changes for secrets, and
pre-push runs `gate`.

## Verify

```bash
gate
```

## System packages

`apply --system` adds system packages to a normal apply; name filters still narrow it. System managers run first, one transaction each, and lpf rows are re-read after dnf, so an upgraded recipe rebuilds its target in the same run; naming only the `lpf-*` recipe does too.

- dnf: `sudo dnf upgrade [--exclude=HELD...] [NAME.ARCH...]`, with dnf's own summary and prompt. dnf warns there when it will invalidate a pending offline transaction.
- AUR: `paru` (else `yay`) `-Sua`, or `-S --aur NAME...` when named, with `--ignore=HELD,...`; never as root, and the sync databases are not refreshed.
- snap: `sudo snap refresh`, naming the other pending snaps when one is held.
- System Flatpak: the user-level update first, then `sudo flatpak update --system -y REF...` for what it refused. The `--unused` cleanup is not retried.

A held package is left out: `dnf`, AUR and snap cannot cap a version, so a version hold leaves it out too. With no terminal on stdin nothing runs sudo or a helper; the command is printed and counts as a failure. Each version is re-read afterwards, so a declined prompt is "not applied".
