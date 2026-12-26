package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/deckhand/internal/apply"
	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/managers/dnf"
	"github.com/Rethunk-Tech/deckhand/internal/managers/lpf"
)

func TestSystemApplyRebuildsUpgradedRecipe(t *testing.T) {
	for _, c := range []struct {
		name     string
		args     []string
		declined bool
	}{
		{name: "all"},
		{name: "recipe named", args: []string{"lpf-spotify-client"}},
		{name: "declined", args: []string{"lpf-spotify-client"}, declined: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, v := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "LPF_VAR"} {
				t.Setenv(v, filepath.Join(dir, v))
			}
			t.Setenv("LPF_DATA", dir)
			t.Setenv("DISPLAY", "")
			t.Setenv("PATH", dir)
			if err := os.MkdirAll(filepath.Join(dir, "packages", "spotify-client"), 0o750); err != nil {
				t.Fatal(err)
			}
			write := func(name, body string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body+"\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			read := func(name string) string {
				b, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				return strings.TrimSpace(string(b))
			}
			write("recipe", "1-1")
			write("target", "1-1")
			state := `read r <"` + dir + `/recipe"; read t <"` + dir + `/target"`
			write("rpm", "#!/bin/sh\n"+state+`
case "$*" in
--specfile*) echo $r ;;
*"%{NAME}.%{ARCH}"*) echo "lpf-spotify-client.noarch	$r" ;;
*lpf-spotify-client.noarch) echo "$r " ;;
*spotify-client) echo $t ;;
esac`)
			write("dnf", "#!/bin/sh\n"+state+`
[ "$1" = check-update ] || exit 1
[ $r = 2-1 ] && exit 0
echo "lpf-spotify-client.noarch 2-1 updates"; exit 100`)
			write("setsid", "#!/bin/sh\nshift\nexec \"$@\"")
			write("sg", "#!/bin/sh\n"+state+"\necho $r >\""+dir+"/target\"")
			write("lpf", "#!/bin/sh")

			oldManagers, oldHost := allManagers, newHost
			t.Cleanup(func() { allManagers, newHost = oldManagers, oldHost })
			allManagers = func() []manager.Manager {
				l := lpf.New()
				l.SG, l.Terminal = filepath.Join(dir, "sg"), func() bool { return false }
				return []manager.Manager{dnf.New(), l}
			}
			newHost = func() apply.Host {
				return apply.Host{Terminal: func() bool { return true }, Exec: func(context.Context, []string) error {
					if c.declined {
						return errors.New("exit status 1")
					}
					write("recipe", "2-1")
					return nil
				}}
			}

			var out, errb bytes.Buffer
			code := run(t.Context(), append([]string{"apply", "--system"}, c.args...), &out, &errb)
			wantCode, wantTarget := 0, "2-1"
			if c.declined {
				wantCode, wantTarget = 1, "1-1"
			}
			if got := read("target"); code != wantCode || got != wantTarget || strings.Contains(out.String(), "lpf:spotify-client") == c.declined {
				t.Errorf("exit %d, target %s:\n%s%s", code, got, out.String(), errb.String())
			}
		})
	}
}
