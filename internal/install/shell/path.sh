# shellcheck shell=sh
# PATH for every shell, agents included. deckhand wrote this once; it is yours to edit.
# Each folder goes after the system's, so Homebrew's flock, script and python3 do not shadow them.
for _d in "$HOME/.local/bin" "$HOME/go/bin" "$HOME/.cargo/bin" "$HOME/.bun/bin" \
  /home/linuxbrew/.linuxbrew/bin /home/linuxbrew/.linuxbrew/sbin; do
  case ":$PATH:" in
    *":$_d:"*) ;;
    *) if [ -d "$_d" ]; then PATH="$PATH:$_d"; fi ;;
  esac
done
unset _d
export PATH
