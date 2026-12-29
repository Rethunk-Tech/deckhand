# shellcheck shell=bash
[[ $- == *i* && -t 0 && -z "$CLAUDECODE$CURSOR_AGENT$CURSOR_TRACE_ID" ]] || return 0
[[ -z ${FREEHAND_SESSION-} ]] || return 0 # Freehand's agent shells
# Add-ons for a person at a terminal. deckhand wrote this once; it is yours to edit.
# Each is skipped when your own setup already loaded it.

# ble.sh is loaded first and attached near the end.
if [[ -z ${BLE_VERSION-} && -r ~/.local/share/blesh/ble.sh ]]; then
  # shellcheck source=/dev/null
  source ~/.local/share/blesh/ble.sh --noattach
  _dh_ble=1
fi

# Not followed; the variables are settings oh-my-bash reads.
# shellcheck disable=SC1091,SC2034
if ! declare -F _omb_module_require >/dev/null && [[ -r ~/.oh-my-bash/oh-my-bash.sh ]]; then
  OSH=~/.oh-my-bash
  OSH_THEME="" # starship is the prompt
  completions=(git ssh)
  plugins=(git)
  # Keep `>` overwriting files: oh-my-bash turns noclobber on.
  _dh_clobber=$(shopt -po noclobber)
  source "$OSH"/oh-my-bash.sh
  eval "$_dh_clobber"
  unset _dh_clobber
fi

# Debian's names for bat and fd.
! command -v batcat >/dev/null || command -v bat >/dev/null || alias bat=batcat
! command -v fdfind >/dev/null || command -v fd >/dev/null || alias fd=fdfind

if command -v fzf >/dev/null && ! declare -F __fzf_history__ >/dev/null; then
  if [[ ${BLE_VERSION-} ]]; then
    ble-import -d integration/fzf-completion
    ble-import -d integration/fzf-key-bindings
  else
    eval "$(fzf --bash)"
  fi
fi

if command -v starship >/dev/null && ! declare -F starship_precmd >/dev/null; then
  eval "$(starship init bash)"
fi
if command -v atuin >/dev/null && ! declare -F __atuin_precmd >/dev/null; then
  eval "$(atuin init bash --disable-up-arrow)"
fi

[[ -z ${_dh_ble-} ]] || ble-attach
unset _dh_ble

# zoxide last: it warns when a later line replaces its prompt hook.
if command -v zoxide >/dev/null && ! declare -F __zoxide_hook >/dev/null; then
  eval "$(zoxide init bash)"
fi
