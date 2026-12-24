package appimage

import (
	"bufio"
	"bytes"
	"crypto/md5" //nolint:gosec // GearLever names config sections by the MD5 of the path; this looks them up
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

// listInstalled reads what GearLever's list_installed reads (AppImageProvider.py list_installed,
// UpdateManagerChecker.check_url_for_app), saving the ~0.35 s flatpak start-up. It prints GearLever's
// --list-installed table so Parse stays the one reader of a row.
func listInstalled(home string) (string, error) {
	cfg := filepath.Join(home, ".var", "app", app, "config")
	keys := iniSection(filepath.Join(cfg, "glib-2.0", "settings", "keyfile"), "it/mijorus/gearlever")
	folder := strings.Trim(keys["appimages-default-folder"], `'"`)
	if folder == "" {
		folder = "~/AppImages"
	}
	folder = tools.ExpandHome(folder, home)
	outside := keys["manage-files-outside-default-folder"] != "false"
	conf := filepath.Join(cfg, "gearlever.conf")

	dir := filepath.Join(home, ".local", "share", "applications")
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	var rows []string
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".desktop") {
			continue
		}
		d := iniSection(filepath.Join(dir, e.Name()), "Desktop Entry")
		exe := d["TryExec"]
		if exe == "" || !isAppImage(exe) {
			continue
		}
		if !outside && filepath.Dir(exe) != folder {
			continue
		}
		ver := d["X-AppImage-Version"]
		if ver == "" {
			ver = "Not specified"
		}
		h := md5.Sum([]byte(exe)) //nolint:gosec // see the import
		updater := "UpdatesNotAvailable"
		if m := iniSection(conf, "app."+hex.EncodeToString(h[:])+".update_manager")["manager"]; m != "" {
			updater = m
		} else if info := UpdInfo(exe); strings.HasPrefix(info, "gh-releases-zsync|") {
			updater = "GithubUpdater|embedded"
		} else if strings.HasPrefix(info, "zsync|http") {
			updater = "StaticFileUpdater|embedded"
		}
		rows = append(rows, fmt.Sprintf("%s [%s] [%s] %s", d["Name"], ver, updater, exe))
	}
	sort.Strings(rows)
	return strings.Join(rows, "\n") + "\n", nil
}

// isAppImage checks the magic GearLever's MIME check rests on: an ELF with "AI" and a type byte at 8.
func isAppImage(file string) bool {
	f, err := os.Open(file) //nolint:gosec // a desktop entry's TryExec
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	b := make([]byte, 11)
	if _, err := f.Read(b); err != nil {
		return false
	}
	return bytes.HasPrefix(b, []byte("\x7fELF")) && string(b[8:10]) == "AI"
}

// iniSection returns one section's keys from a GLib keyfile or Python configparser file.
func iniSection(file, section string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(file) //nolint:gosec // GearLever's own config and desktop files
	if err != nil {
		return out
	}
	defer func() { _ = f.Close() }()
	in := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			in = line == "["+section+"]"
			continue
		}
		if k, v, ok := strings.Cut(line, "="); in && ok && !strings.HasPrefix(line, "#") {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}
