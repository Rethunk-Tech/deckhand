package manager

import (
	"path/filepath"
	"testing"
)

func TestDirResolversPreferEnvironment(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("CARGO_HOME", "")
	t.Setenv("CARGO_INSTALL_ROOT", "")
	t.Setenv("RUSTUP_HOME", "")
	t.Setenv("UV_TOOL_BIN_DIR", "")
	t.Setenv("XDG_BIN_HOME", "")
	t.Setenv("UV_TOOL_DIR", "")
	t.Setenv("UV_PYTHON_INSTALL_DIR", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("BUN_INSTALL", "")
	t.Setenv("BUN_INSTALL_BIN", "")
	t.Setenv("UV_PYTHON_BIN_DIR", "")

	if got, want := CargoHome(), filepath.Join(root, ".cargo"); got != want {
		t.Errorf("CargoHome default %s", got)
	}
	if CargoInstallRoot() != CargoHome() {
		t.Errorf("CargoInstallRoot default %s", CargoInstallRoot())
	}
	if got, want := RustupHome(), filepath.Join(root, ".rustup"); got != want {
		t.Errorf("RustupHome default %s", got)
	}
	if got, want := UVToolBinDir(), filepath.Join(root, ".local", "bin"); got != want {
		t.Errorf("UVToolBinDir default %s", got)
	}
	if got, want := UVToolDir(), filepath.Join(root, ".local", "share", "uv", "tools"); got != want {
		t.Errorf("UVToolDir default %s", got)
	}
	if got, want := UVPythonInstallDir(), filepath.Join(root, ".local", "share", "uv", "python"); got != want {
		t.Errorf("UVPythonInstallDir default %s", got)
	}
	if got, want := BunInstall(), filepath.Join(root, ".bun"); got != want {
		t.Errorf("BunInstall default %s", got)
	}
	if BunInstallBin() != filepath.Join(BunInstall(), "bin") {
		t.Errorf("BunInstallBin default %s", BunInstallBin())
	}

	t.Setenv("CARGO_HOME", filepath.Join(root, "ch"))
	t.Setenv("CARGO_INSTALL_ROOT", filepath.Join(root, "ir"))
	t.Setenv("RUSTUP_HOME", filepath.Join(root, "rh"))
	t.Setenv("XDG_BIN_HOME", filepath.Join(root, "xdgbin"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "xdgdata"))
	t.Setenv("BUN_INSTALL", filepath.Join(root, "bi"))
	if CargoHome() != filepath.Join(root, "ch") || CargoInstallRoot() != filepath.Join(root, "ir") {
		t.Errorf("cargo env %s %s", CargoHome(), CargoInstallRoot())
	}
	if RustupHome() != filepath.Join(root, "rh") {
		t.Errorf("RUSTUP_HOME %s", RustupHome())
	}
	if UVToolBinDir() != filepath.Join(root, "xdgbin") {
		t.Errorf("XDG_BIN_HOME %s", UVToolBinDir())
	}
	t.Setenv("UV_TOOL_BIN_DIR", filepath.Join(root, "uvbin"))
	if UVToolBinDir() != filepath.Join(root, "uvbin") {
		t.Errorf("UV_TOOL_BIN_DIR %s", UVToolBinDir())
	}
	if UVPythonBinDir() != filepath.Join(root, "xdgbin") {
		t.Errorf("UV_TOOL_BIN_DIR must not move Pythons: %s", UVPythonBinDir())
	}
	t.Setenv("XDG_BIN_HOME", "")
	if UVPythonBinDir() != filepath.Join(root, "bin") {
		t.Errorf("uv falls back to XDG_DATA_HOME/../bin, got %s", UVPythonBinDir())
	}
	if UVToolDir() != filepath.Join(root, "xdgdata", "uv", "tools") {
		t.Errorf("XDG_DATA_HOME tool dir %s", UVToolDir())
	}
	t.Setenv("UV_TOOL_DIR", filepath.Join(root, "uvtools"))
	t.Setenv("UV_PYTHON_INSTALL_DIR", filepath.Join(root, "uvpy"))
	if UVToolDir() != filepath.Join(root, "uvtools") || UVPythonInstallDir() != filepath.Join(root, "uvpy") {
		t.Errorf("uv dirs %s %s", UVToolDir(), UVPythonInstallDir())
	}
	if BunInstall() != filepath.Join(root, "bi") || BunInstallBin() != filepath.Join(root, "bi", "bin") {
		t.Errorf("bun %s %s", BunInstall(), BunInstallBin())
	}
	t.Setenv("BUN_INSTALL_BIN", filepath.Join(root, "bbin"))
	if BunInstallBin() != filepath.Join(root, "bbin") {
		t.Errorf("BUN_INSTALL_BIN %s", BunInstallBin())
	}
}
