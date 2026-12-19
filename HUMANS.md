# HUMANS.md

Run and use `deckhand`. Internals: [AGENTS.md](AGENTS.md).

## Quick start

```bash
go install github.com/Rethunk-Tech/deckhand/cmd/deckhand@latest
```

```bash
deckhand                  # what needs attention
deckhand --json --all     # every tool, machine-readable
deckhand uv:ruff          # one tool of one manager
deckhand --managers       # which managers were detected
deckhand hold uv:ruff 0.17.8 --reason "0.18 breaks lint" --until 2027-03-01
deckhand hold clone:canon --skip
deckhand hold --rm uv:ruff
```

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
| `hold TOOL VERSION` | Stores a ceiling the tool still updates up to; `clone` takes `--skip` only (exit 2 otherwise) |
| `tools.toml`, `tools.d/*.toml` | `[tool.NAME]` with `version`, optional `update`, `latest` (argv arrays) and `self_update = { file, key }`; a tool in two drop-ins is an error |
| Never done | Installing, updating or removing anything: `apply` is not part of this build |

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
