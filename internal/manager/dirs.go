package manager

import (
	"os"
	"path/filepath"
)

func home() string {
	h, _ := os.UserHomeDir()
	return h
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func xdgData() string {
	return envOr("XDG_DATA_HOME", filepath.Join(home(), ".local", "share"))
}

// CargoHome is CARGO_HOME, else ~/.cargo.
func CargoHome() string {
	return envOr("CARGO_HOME", filepath.Join(home(), ".cargo"))
}

// CargoInstallRoot is CARGO_INSTALL_ROOT, else CargoHome. cargo install writes bins under this/bin.
func CargoInstallRoot() string {
	return envOr("CARGO_INSTALL_ROOT", CargoHome())
}

// RustupHome is RUSTUP_HOME, else ~/.rustup.
func RustupHome() string {
	return envOr("RUSTUP_HOME", filepath.Join(home(), ".rustup"))
}

// UVToolBinDir is UV_TOOL_BIN_DIR, else uv's shared executable directory.
func UVToolBinDir() string { return envOr("UV_TOOL_BIN_DIR", uvBinDir()) }

// UVPythonBinDir is UV_PYTHON_BIN_DIR, else uv's shared executable directory.
func UVPythonBinDir() string { return envOr("UV_PYTHON_BIN_DIR", uvBinDir()) }

// uvBinDir is XDG_BIN_HOME, else $XDG_DATA_HOME/../bin, which defaults to ~/.local/bin.
func uvBinDir() string { return envOr("XDG_BIN_HOME", filepath.Join(xdgData(), "..", "bin")) }

// UVToolDir is UV_TOOL_DIR, else $XDG_DATA_HOME/uv/tools (XDG_DATA_HOME defaulting to ~/.local/share).
func UVToolDir() string {
	return envOr("UV_TOOL_DIR", filepath.Join(xdgData(), "uv", "tools"))
}

// UVPythonInstallDir is UV_PYTHON_INSTALL_DIR, else $XDG_DATA_HOME/uv/python.
func UVPythonInstallDir() string {
	return envOr("UV_PYTHON_INSTALL_DIR", filepath.Join(xdgData(), "uv", "python"))
}

// BunInstall is BUN_INSTALL, else ~/.bun.
func BunInstall() string {
	return envOr("BUN_INSTALL", filepath.Join(home(), ".bun"))
}

// BunInstallBin is BUN_INSTALL_BIN, else $BUN_INSTALL/bin.
func BunInstallBin() string {
	return envOr("BUN_INSTALL_BIN", filepath.Join(BunInstall(), "bin"))
}
