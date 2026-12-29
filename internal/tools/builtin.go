package tools

import "runtime"

// BrewPrefix is the only prefix Homebrew's binary packages work in.
const BrewPrefix = "/home/linuxbrew/.linuxbrew"

// Link is a command in ~/.local/bin that belongs to whoever installed it under Dir (home-relative).
type Link struct{ Name, Dir string }

const (
	cursorDir = ".local/share/cursor-agent"
	grokDir   = ".grok"
)

// Builtins are the entries `install` knows by name with no config; a user's own table wins.
func Builtins() map[string]Install {
	return map[string]Install{
		"brew": {
			Script: "https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh",
			Needs:  []string{"bash", "curl", "git"}, Prefix: BrewPrefix,
			// With the prefix made for it the installer needs no root, and may not ask for any.
			Env:        []string{"NONINTERACTIVE=1", "HOMEBREW_NO_SUDO=1"},
			Unverified: "Homebrew publishes no checksum for its installer, which fetches Homebrew itself with git, unpinned",
		},
		"starship": {Summed: "https://github.com/starship/starship/releases/latest/download/starship-" + rustArch() + "-unknown-linux-musl.tar.gz", Needs: []string{"tar"}},
		"rustup":   {Summed: "https://static.rust-lang.org/rustup/dist/" + rustArch() + "-unknown-linux-gnu/rustup-init", Args: []string{"-y"}},
		"oh-my-bash": {
			Clone: "https://github.com/ohmybash/oh-my-bash.git", Marker: ".oh-my-bash/oh-my-bash.sh", Needs: []string{"git"},
			Unverified: "a git clone of its default branch over https: no checksum or signature is checked",
		},
		"ble.sh": {
			Nightly: "https://github.com/akinomyoga/ble.sh/releases/download/nightly/ble-nightly.tar.xz",
			Marker:  ".local/share/blesh/ble.sh", Needs: []string{"bash", "tar", "xz", "ps"},
			Unverified: "the nightly build publishes no checksum: nothing of it is verified",
		},
		"claude": {Script: "https://claude.ai/install.sh", Needs: []string{"bash", "curl"}},
		"cursor-agent": {
			Script: "https://cursor.com/install", Needs: []string{"bash", "curl", "tar"},
			// Grok Build answers to this name too, and is not the Cursor CLI.
			Impostor: "grok", Keep: []Link{{"grok", grokDir}},
		},
		"agy": {Script: "https://antigravity.google/cli/install.sh", Needs: []string{"bash", "curl", "tar"}},
		// The maker's command is agy. A command called antigravity is Google's desktop editor.
		"antigravity": {Script: "https://antigravity.google/cli/install.sh", Needs: []string{"bash", "curl", "tar"}, Bin: "agy"},
		"codex":       {Script: "https://chatgpt.com/codex/install.sh", Needs: []string{"curl", "tar"}, Env: []string{"CODEX_NON_INTERACTIVE=1"}},
		"grok": {
			Script: "https://x.ai/cli/unified/install.sh", Needs: []string{"bash", "curl"},
			// Debian's grok is an unrelated pattern matcher, unreleased since this version line.
			Impostor: "grok 1.2011",
			// The installer takes `agent` from the Cursor CLI.
			Keep: []Link{{"agent", cursorDir}, {"cursor-agent", cursorDir}},
		},
		"uv": {
			Script: "https://astral.sh/uv/install.sh", Needs: []string{"curl", "tar"},
			Unverified: "astral.sh publishes no checksum for the installer script; the script checks uv's archive against a sum written into it",
		},
		"bun": {
			Script: "https://bun.sh/install", Needs: []string{"bash", "curl", "unzip"},
			Unverified: "neither bun.sh's installer script nor the archive it downloads is checked against a checksum",
		},
		"go":       {GoDist: true, Needs: []string{"tar"}, VersionArgs: []string{"version"}},
		"shfmt":    {Go: "mvdan.cc/sh/v3/cmd/shfmt"},
		"deckhand": {Go: "github.com/Rethunk-Tech/deckhand/cmd/deckhand"},
		"gate":     {Go: "github.com/Rethunk-Tech/rethunk-gate-cli/cmd/gate"},
		"rgit":     {Release: rgit()},
		// No distribution or Homebrew packages it.
		"cloud-hypervisor": {Release: cloudHypervisor()},
		"repo-ops":         {UV: "git+https://github.com/Rethunk-Tech/repo-ops", Needs: []string{"git"}},
	}
}

// rgit's module cannot be `go install`ed, so this pins its release, the version bosun pins.
func rgit() *Release {
	sum := "01d822bdd93233d3848bafce076e45ed83d769d97ad403f721903bf2cdb37085"
	if runtime.GOARCH == "arm64" {
		sum = "f262812f07ff2ca609c8da846d81d01042d330dd099321e05764984d948b1dd5"
	}
	return &Release{Repo: "Rethunk-Tech/rethunk-git-cli", Version: "4.2.0", Asset: "rgit-v4.2.0-linux-" + runtime.GOARCH, SHA256: sum}
}

func cloudHypervisor() *Release {
	asset, sum := "cloud-hypervisor-static", "ce7133bf535ed5a4e2a63ea1f26025445a5b1241f73ddfb81ff2fbcb2e803a59"
	if runtime.GOARCH == "arm64" {
		asset, sum = asset+"-aarch64", "446de7552dacc83bc86d1137e7ffa7c2d204cdda4850eac4f2d2666d63c0f697"
	}
	return &Release{Repo: "cloud-hypervisor/cloud-hypervisor", Version: "55.0", Asset: asset, SHA256: sum}
}

// rustArch is this machine's name in a Rust target.
func rustArch() string {
	if runtime.GOARCH == "arm64" {
		return "aarch64"
	}
	return "x86_64"
}

// BuiltinTool is the report entry for a maker's own install: it applies only while the binary on
// PATH resolves under Home (home-relative), so a copy another manager installed is left to it.
type BuiltinTool struct {
	Tool
	Home string
}

// BuiltinTools describes how the maker-installed CLIs report and update themselves.
func BuiltinTools() map[string]BuiltinTool {
	entry := func(name, home string, su *SelfUpdate, update ...string) BuiltinTool {
		return BuiltinTool{Home: home, Version: []string{name, "--version"}, Update: update, SelfUpdate: su}
	}
	goEntry := entry("go", ".local/go", nil)
	goEntry.Version = []string{"go", "version"}
	codex := entry("codex", ".codex", nil, "codex", "update")
	codex.Latest = []string{"sh", "-c", `curl -fsSL https://releases.openai.com/codex/channels/latest | grep -o '"tag_name": *"[^"]*"'`}
	grok := entry("grok", grokDir, &SelfUpdate{Always: true}, "grok", "update")
	grok.Bins = []string{"grok", "agent", "cursor-agent"}
	return map[string]BuiltinTool{
		"claude":       entry("claude", ".local/share/claude", &SelfUpdate{DisableEnv: "DISABLE_AUTOUPDATER"}, "claude", "update"),
		"cursor-agent": entry("cursor-agent", cursorDir, &SelfUpdate{Always: true}, "cursor-agent", "update"),
		"agy":          entry("agy", ".local/bin/agy", &SelfUpdate{DisableEnv: "AGY_CLI_DISABLE_AUTO_UPDATE"}, "agy", "update"),
		"codex":        codex,
		"grok":         grok,
		"uv":           entry("uv", ".local/bin/uv", nil, "uv", "self", "update"),
		"go":           goEntry,
	}
}
