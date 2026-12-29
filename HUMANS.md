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
NAME is the binary; each table sets one of `go`, `uv`, `bun`, `cargo`, `brew`, `script`, `release`,
`dnf`/`apt`, or `sources`:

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

### Built-in entries

`deckhand install claude cursor-agent agy` needs no config; `deckhand install --list` shows every
entry. Your own `[install.NAME]` table wins over a built-in, and with no name only your tables are
installed.

A `script` entry (claude, cursor-agent, agy, codex, grok, brew, uv, bun) runs **the maker's own
code, fetched at the time and not pinned**: deckhand checks only that it came over https. It is saved
whole to a private folder under `~/.cache/deckhand`, run as you with no terminal for at most 15
minutes, and counts as installed only if the binary then prints a version. What it verifies of its
own download is up to the maker. It may edit your shell startup files. deckhand never runs sudo.

- `agy` is Google's Antigravity CLI. It, `codex` and `grok` are in no set.
- `grok` is xAI's unified installer (Debian's unrelated `grok` package does not count as it), which also takes the names `agent` and, when free,
  `cursor-agent`. deckhand puts the Cursor CLI's `agent` and `cursor-agent` links back, and does not
  count a `cursor-agent` that is Grok's as the Cursor CLI; `deckhand install cursor-agent` installs it.
- `brew` needs `/home/linuxbrew/.linuxbrew` to exist and be yours; deckhand prints the one root
  command that makes it. Homebrew's binary packages work only there.
- `go` unpacks the newest Go from go.dev into `~/.local/go`, checked against its listed sha256.

- `starship` and `rustup` are downloaded from their release and run or unpacked only if they match
  the `.sha256` published beside it. `oh-my-bash` (a git clone) and `ble.sh` (the nightly archive)
  have nothing to check against. For those two, and for `uv`, `bun` and `brew`, the output says what
  was not verified.

`system` packages and missing prerequisites are listed once, with the `dnf` or `apt-get` command. A
run that leaves something missing ends with what waits and what needs root; run the same command
again to finish.

### Sets

`internal/tools/sets.toml` names sets for `deckhand install --set NAME`, and says where each entry
comes from. A second run finishes what waited on a root package.

Developer tools that a distribution ships a minor version or more behind come from Homebrew, never
from `dnf` or `apt`; a set holding one installs Homebrew too, and `install NAME` without it says
`deckhand install brew`. A copy you already have is left as it is. Debian's `yq` is another program:
Mike Farah's is installed beside it, and `yq` in your shell still runs Debian's until you remove that
package.

| Set | Holds |
| --- | --- |
| `bosun` | What bosun needs to run and deploy |
| `sessions` | What agent sessions expect: a large download |
| `documents`, `database`, `containers`, `cloud`, `dotnet`, `vm` | Opt-in, one kind of project each |
| `terminal` | Comfort tools for your own terminal, and the shell setup that loads them |

### Shell setup

`--set terminal`, and any run that installs Homebrew, writes files in `~/.config/deckhand/shell/`:

| File | Loaded by | Does |
| --- | --- | --- |
| `path.sh` | every shell, agents included | adds `~/.local/bin`, `~/go/bin`, `~/.cargo/bin`, `~/.bun/bin` and Homebrew's folders **after** what is on `PATH` |
| `terminal.sh` (terminal set only) | a person's interactive shell on a terminal | ble.sh, oh-my-bash, fzf, starship, atuin, zoxide; never in a Claude, Cursor or Freehand shell |

It appends one block between `# >>> deckhand shell setup >>>` and `# <<< deckhand shell setup <<<`
to `~/.bashrc` and to your login file, and changes nothing else there. The files are written once
and are yours to edit. **To remove the setup:** `rm -r ~/.config/deckhand/shell` (the blocks then do
nothing). A later run that installs the set or Homebrew writes the files again.

Homebrew's folders come after the system's so its `flock`, `script`, `python3` and `gh` do not
shadow the ones bosun and the desktop use; a tool both places have runs the system's copy.

### `--json`

One object per line, each with `event`:

| `event` | Other fields |
| --- | --- |
| `start` | `name`, `method`, `source` |
| `progress` | `name`, `message` |
| `done` | `name`, `path`, `version`, `on_path`, `already` (it was present) |
| `failed` | `name`, `reason` (`held`, or what went wrong), `packages`, `commands` (`dnf`, `apt`) |
| `needed` | last line when something is still missing: `names`, `message`, and `packages` and `commands` when root is wanted |

`install --list --json` prints `{"tools": [...]}`, each with `name`, `builtin`, `present`, `path`,
`on_path`, `version`, `note`, `wrong_maker` (the program at `path` is another maker's), `method`, `source`, `requires`, `packages` and `commands`.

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
| `install [--dry-run] [NAME...]` | Installs only what is missing: a binary on PATH or in a go, uv, bun or cargo bin directory is present and left alone. A live hold on NAME skips it; a missing manager prints the command that gets it and the rest still install. User space only, never sudo. Takes the apply lock. Exit 0 nothing left missing, 1 something is (dry run included), 2 usage or nothing listed, 3 runtime error, 4 locked |
| `[appimage.NAME]` in the same files | `releases = "owner/repo"`, keyed by the name GearLever lists (no commit suffix): the AppImage updates itself, so its row is `self` with the version embedded in the binary and latest from that repo's GitHub releases; or `latest` (and optional `update`, run with `$APPIMAGE` set) argv arrays for one GearLever cannot track |
| `apply [--major] [--system] [--dry-run] [[MANAGER:]TOOL...]` | With no tool named: `brew update` first, then the updates, then `brew cleanup` (autoremoves unused dependencies; held formulae are pinned around it), `flatpak uninstall --unused` (holds cover updates only), `uv cache prune` (skipped while uv is in use) and `npm cache verify`. `--dry-run` lists all of it and runs none (exit 1 if anything would update, is refused or could not be checked; it skips `brew update` and leftover pins from a died run are not restored first). The output ends with `updated N, skipped M` (tool rows, not stages), then a `failed:` line on failure. One at a time (`flock` on `~/.cache/deckhand/apply.lock`, exit 4 naming the holder's pid); each update is re-read afterwards and no move is a failure; exit 0 all done, 1 any failure (a failed stage, or with no tool named a manager that could not be listed or checked, included) or a named row not applied, 2 usage, 3 runtime error; without `--system` never runs sudo itself, prints the line. An `lpf` row is the exception to both: from a terminal with `DISPLAY`, `lpf update` opens its licence and password dialogs (lpf runs sudo to install); without either it runs unattended, and a recipe with a licence is not started. A declined or cancelled run is a failure that prints the command |
| `--system` | Report: only dnf, AUR, snap, lpf and system Flatpak rows. See [System packages](#system-packages) |

## Requirements

Go 1.27.5 or newer, plus `lefthook` and `gitleaks` on PATH if you want the git hooks.

```bash
lefthook install
```

That is per clone; git does not commit hooks. Pre-commit scans staged changes for secrets, and
runs `go vet` and `golangci-lint` on the Go packages a commit touches, as staged. Pre-push runs
`gate`.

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
