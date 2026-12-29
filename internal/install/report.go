package install

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/tools"
)

// event is one line of `install --json`.
type event struct {
	Event    string            `json:"event"` // start, progress, done, failed or needed
	Name     string            `json:"name,omitempty"`
	Method   string            `json:"method,omitempty"`
	Source   string            `json:"source,omitempty"`
	Message  string            `json:"message,omitempty"`
	Reason   string            `json:"reason,omitempty"`
	Path     string            `json:"path,omitempty"`
	Version  string            `json:"version,omitempty"`
	OnPath   *bool             `json:"on_path,omitempty"`
	Already  bool              `json:"already,omitempty"`
	Packages []string          `json:"packages,omitempty"`
	Commands map[string]string `json:"commands,omitempty"`
	Names    []string          `json:"names,omitempty"`
}

type reporter struct {
	w    io.Writer
	json bool
	// live says what each install is doing before it ends.
	live bool
	// dnf and apt collect every system package the run wants, for one command at its end.
	dnf, apt []string
	// steps are the other commands only root can run.
	steps []string
	// waiting are the names still missing.
	waiting []string
	brewed  bool
}

func (r *reporter) step(cmd string) { r.steps = add(r.steps, []string{cmd}) }

// emit writes e as a JSON line, or text (when not empty) as a "name: text" line.
func (r *reporter) emit(e event, text string) {
	switch {
	case r.json:
		_ = json.NewEncoder(r.w).Encode(e)
	case text != "":
		fmt.Fprintf(r.w, "%s: %s\n", e.Name, text)
	}
}

func (r *reporter) start(name, method, source string) {
	var text string
	if r.live {
		text = "installing from " + source
	}
	r.emit(event{Event: "start", Name: name, Method: method, Source: source}, text)
}

func (r *reporter) progress(name, msg string) {
	r.emit(event{Event: "progress", Name: name, Message: msg}, "")
}

func (r *reporter) note(name, msg string) {
	r.emit(event{Event: "progress", Name: name, Message: msg}, msg)
}

// log shows a failed command's output.
func (r *reporter) log(name, out string) {
	if !r.json {
		fmt.Fprint(r.w, out)
		return
	}
	for line := range strings.Lines(out) {
		r.progress(name, strings.TrimRight(line, "\r\n"))
	}
}

func (r *reporter) would(name, what string) {
	r.emit(event{Event: "progress", Name: name, Message: what}, what)
}

func (r *reporter) fail(name, reason, text string) {
	r.emit(event{Event: "failed", Name: name, Reason: reason}, text)
}

func (r *reporter) held(name string) {
	r.fail(name, "held", "held, not installed (deckhand hold --rm to allow)")
}

// system records the root packages name waits for, under each manager's spelling of them.
func (r *reporter) system(name string, dnf, apt []string) {
	r.dnf, r.apt = add(r.dnf, dnf), add(r.apt, apt)
	mine := add(nil, dnf)
	if hostManager() == "apt" {
		mine = add(nil, apt)
	}
	reason := "needs root packages: " + strings.Join(mine, " ")
	if len(mine) == 0 {
		reason = "no package or source for it on this system"
	}
	r.emit(event{Event: "failed", Name: name, Reason: reason, Packages: mine}, reason)
}

// needs records the commands t lacks, and its folder's root step so one visit to root does both.
func (r *reporter) needs(name string, t tools.Install, pkgs []string) {
	// A package is named after its command, but for these.
	dnf, apt := slices.Clone(pkgs), slices.Clone(pkgs)
	for i, p := range pkgs {
		switch p {
		case "xz":
			apt[i] = "xz-utils"
		case "ps":
			dnf[i], apt[i] = "procps-ng", "procps"
		}
	}
	r.system(name, dnf, apt)
	if t.Prefix != "" && !writable(t.Prefix) {
		r.step(prefixCommand(t.Prefix))
	}
}

func add(have, more []string) []string {
	for _, p := range more {
		if p != "" && !slices.Contains(have, p) {
			have = append(have, p)
		}
	}
	return have
}

const again = "run the same command again to finish"

// flush ends a run that left something missing: the root commands, what waits, and what finishes it.
func (r *reporter) flush() {
	if len(r.waiting) == 0 {
		return
	}
	c := commands(r.dnf, r.apt)
	for _, m := range []string{"dnf", "apt"} {
		all := r.steps
		if c[m] != "" {
			all = append([]string{c[m]}, all...)
		}
		if len(all) > 0 {
			c[m] = strings.Join(all, " && ")
		}
	}
	mine := r.dnf
	if hostManager() == "apt" {
		mine = r.apt
	}
	msg := again
	if c[hostManager()] != "" {
		msg = "run the command for this system, then " + again
	}
	if r.json {
		r.emit(event{Event: "needed", Names: r.waiting, Packages: mine, Commands: c, Message: msg}, "")
		return
	}
	fmt.Fprintf(r.w, "still missing: %s\n", strings.Join(r.waiting, " "))
	if c[hostManager()] != "" {
		fmt.Fprintf(r.w, "as root: %s\n", c[hostManager()])
	}
	fmt.Fprintf(r.w, "then %s\n", again)
}

func prefixCommand(dir string) string {
	return `sudo install -d -o "$(id -un)" -g "$(id -gn)" ` + dir
}

func (r *reporter) prefix(name, dir string) {
	cmd := prefixCommand(dir)
	r.step(cmd)
	reason := dir + " must exist and be yours, which takes root once"
	r.emit(event{Event: "failed", Name: name, Reason: reason, Commands: map[string]string{"dnf": cmd, "apt": cmd}},
		reason+": "+cmd)
}

func (r *reporter) present(name string, s state) {
	text := "present"
	if !s.onPath {
		text = "present at " + s.path + ", which is not on PATH"
	}
	if s.behind != "" {
		text = "present at " + s.path + "; " + s.note
	}
	r.emit(event{Event: "done", Name: name, Path: s.path, Version: s.version, OnPath: &s.onPath, Already: true}, text)
}

func (r *reporter) done(name string, s state) {
	text := "installed"
	if !s.onPath {
		text = "installed at " + s.path + "; add " + filepath.Dir(s.path) + " to PATH"
	}
	if s.behind != "" {
		text = "installed at " + s.path + "; " + s.note
	}
	r.emit(event{Event: "done", Name: name, Path: s.path, Version: s.version, OnPath: &s.onPath}, text)
}

// missingPackages are the needed commands that are absent; each is also its package's name in dnf and apt.
func missingPackages(t tools.Install) []string {
	var out []string
	for _, c := range t.Needs {
		if _, err := exec.LookPath(c); err != nil {
			out = append(out, c)
		}
	}
	// A bare Debian has no certificate store, so no download would verify.
	if (t.Script != "" || t.GoDist || t.Release != nil || t.Summed+t.Nightly+t.Clone != "") && !hasRoots() {
		out = append(out, "ca-certificates")
	}
	return out
}

func hasRoots() bool {
	return slices.ContainsFunc([]string{"/etc/ssl/certs/ca-certificates.crt", "/etc/pki/tls/certs/ca-bundle.crt"}, func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	})
}

// commands are printed for the person to run; deckhand never does.
func commands(dnf, apt []string) map[string]string {
	c := map[string]string{}
	if len(dnf) > 0 {
		c["dnf"] = "sudo dnf install -y " + strings.Join(dnf, " ")
	}
	if len(apt) > 0 {
		c["apt"] = "sudo apt-get update && sudo apt-get install -y " + strings.Join(apt, " ")
	}
	return c
}

func hostManager() string {
	if _, err := exec.LookPath("apt-get"); err == nil {
		return "apt"
	}
	return "dnf"
}

type entry struct {
	Name    string `json:"name"`
	Builtin bool   `json:"builtin"`
	Present bool   `json:"present"`
	Path    string `json:"path,omitempty"`
	OnPath  bool   `json:"on_path"`
	Version string `json:"version,omitempty"`
	Note    string `json:"note,omitempty"`
	// WrongMaker is set when the program under this name, at Path, is another maker's.
	WrongMaker bool              `json:"wrong_maker,omitempty"`
	Method     string            `json:"method"`
	Source     string            `json:"source"`
	Requires   string            `json:"requires,omitempty"`
	Packages   []string          `json:"packages,omitempty"`
	Commands   map[string]string `json:"commands,omitempty"`
}

// List writes every known entry: whether it is present and how it would be installed.
func List(ctx context.Context, w io.Writer, list map[string]tools.Install, o Options) error {
	o = o.defaults()
	dirs := binDirs(ctx, o)
	entries := []entry{}
	for _, name := range slices.Sorted(maps.Keys(list)) {
		entryOf := list[name]
		s := look(ctx, o, name, entryOf, dirs)
		t := choose(entryOf, dirs)
		method, argv := method(t)
		e := entry{
			Name: name, Builtin: known(name, entryOf), Present: s.path != "", Path: s.path, OnPath: s.onPath,
			Version: s.version, Note: s.note, Method: method,
		}
		if s.impostor != "" {
			e.Path, e.WrongMaker = s.impostor, true
		}
		switch {
		case sourceOf(t) != "":
			e.Source = sourceOf(t)
		case method == "system":
			e.Source = t.DNF
			if hostManager() == "apt" {
				e.Source = t.APT
			}
		default:
			e.Source, e.Requires = strings.Join(argv, " "), method
		}
		if !e.Present {
			e.Packages = missingPackages(t)
			dnf, apt := e.Packages, e.Packages
			if method == "system" {
				e.Packages, dnf, apt = []string{e.Source}, add(nil, []string{t.DNF}), add(nil, []string{t.APT})
			}
			if len(e.Packages) > 0 {
				e.Commands = commands(dnf, apt)
			}
		}
		entries = append(entries, e)
	}
	if o.JSON {
		return json.NewEncoder(w).Encode(map[string]any{"tools": entries})
	}
	for _, e := range entries {
		status := "missing: " + e.Method + " " + e.Source
		if e.Present {
			status = strings.TrimSpace(e.Version + " " + e.Path)
		}
		if e.Note != "" {
			status += " (" + e.Note + ")"
		}
		if _, err := fmt.Fprintf(w, "%-14s %s\n", e.Name, status); err != nil {
			return err
		}
	}
	return nil
}
