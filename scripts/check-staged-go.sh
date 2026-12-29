#!/bin/sh
# Vets and lints the Go packages a commit touches, as staged: an unstaged edit elsewhere in a
# shared checkout never fails it. The snapshot is one fixed directory per clone, because Go's build
# cache and golangci-lint's cache key on the directory; the lock serializes commits that run at once.
set -eu
files=$(git diff --cached --name-only --diff-filter=ACMR)
# A deleted file can break any package that imports it.
if printf '%s\n' "$files" | grep -qxE 'go\.(mod|sum)' ||
  git diff --cached --name-only --diff-filter=D | grep -q '\.go$'; then
  pkgs='./...'
else
  pkgs=$(printf '%s\n' "$files" | grep '\.go$' | sed 's|^[^/]*\.go$|.|; s|/[^/]*\.go$||; s|^|./|' | sort -u)
fi
[ -n "$pkgs" ] || exit 0
cache=${XDG_CACHE_HOME:-$HOME/.cache}/deckhand-check-staged
mkdir -p "$cache"
key=$(git rev-parse --path-format=absolute --git-common-dir | cksum | cut -d' ' -f1)
exec 9>"$cache/$key.lock"
flock 9
snap=$cache/$key
rm -rf --one-file-system -- "$snap"
mkdir "$snap"
git checkout-index -a --prefix="$snap/"
cd "$snap"
printf '%s\n' "$pkgs" | xargs go vet
printf '%s\n' "$pkgs" | xargs go tool golangci-lint run --allow-parallel-runners
