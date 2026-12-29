# AGENTS.md

`deckhand` reports which developer tools on the host have a newer release (read-only) holds
tools back and installs listed ones that are missing. It is a command, not a library: nothing imports it. It never imports a consumer (bosun
reads its `--json`).

## Gate

`gate` is the command. Each override in `.gate.toml` is there because a runner
cannot resolve that check from PATH.

## Shape

- Each manager is one package behind `manager.Manager`; no manager imports another. Shared logic
  lives in `gitclone`, `sh`, `web` and `manager`.
- `registry.All` is the only list and its order is the claim order: a `(bin, path)` is claimed by the
  first manager that lists it, so the clone manager sees a binary before `go` or `uv` does.
- A manager that judges outdatedness itself (git ancestry) returns `Release.Decided`; the report
  never orders its versions. Registry managers are ordered by `go-semverish`, or PEP 440 for uv.
- The report never writes outside `~/.cache/deckhand` (dnf also seeds `~/.cache/libdnf5`); `hold` is the only writer of `holds.toml`.
- Nothing runs an unresearched PATH binary. A clone-owned ELF may be invoked with `--version`, configured version/latest/update commands run as written in tools.toml, and an AppImage is extracted or hashed, never launched as the app.
- Prereleases are dropped from every registry lookup unless the installed version is one.
- A 4xx lookup is that row's problem; any other failure marks the manager `latest_error`.
- Every web lookup asks the server each run (ETag or Last-Modified revalidation); a cached answer is
  never served on max-age alone, since that would hide a release published since the last run.

## Files

| File | Holds |
| --- | --- |
| `cmd/deckhand/main.go` | Verbs, exit codes, the top-level recover |
| `internal/manager` | The `Manager` interface, version ceiling and pick helpers |
| `internal/registry` | The manager list in claim order |
| `internal/report` | Claims, filters, buckets, text and JSON output |
| `internal/install` | `install`: the missing named or listed tools; never touches a present one |
| `internal/tools/builtin.go`, `sets.toml` | Built-in install and report entries; named sets |
| `internal/apply` | The apply lock, row selection, pin/restore and the per-row verify |
| `internal/hold` | `holds.toml` read, write, expiry |
| `internal/tools` | `tools.toml` and `tools.d` loading |
| `internal/gitclone` | Fleet clone lookup and git queries |
| `internal/sh`, `internal/web` | Command execution; capped HTTP |
| `internal/managers/{clone,gomgr,cargo,uv,bun}` | One manager each, Update included |
