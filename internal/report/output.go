package report

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
)

// WriteJSON writes the whole report; every row is present whatever the text output shows.
func WriteJSON(w io.Writer, rep Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		return fmt.Errorf("encode report: %w", err)
	}
	return nil
}

// WriteText lists the rows that need attention, or every row with all. Each section is a table
// aligned to its own widest cell, with the home directory shown as ~.
func WriteText(w io.Writer, rep Report, all bool) {
	home, _ := os.UserHomeDir()
	short := func(s string) string {
		if home == "" {
			return s
		}
		return strings.ReplaceAll(s, home+"/", "~/")
	}
	section := func(title string, rows []Row) {
		if len(rows) == 0 {
			return
		}
		fmt.Fprintf(w, "%s:\n", title)
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, r := range rows {
			latest := nonEmpty(r.Target, r.Latest)
			if r.MajorTarget != "" {
				latest += " (major " + r.MajorTarget + ")"
			}
			flags := ""
			if len(r.Flags) > 0 {
				flags = "[" + strings.Join(r.Flags, ",") + "]"
			}
			arrow := "->"
			if slices.Contains(r.Flags, "pinned") {
				// A pin is deliberate: no "to" column.
				arrow, latest = "", ""
			}
			line := strings.TrimRight(strings.Join([]string{"", short(r.Key), r.Installed, arrow, latest, flags, short(r.Note)}, "\t"), "\t")
			fmt.Fprintln(tw, line)
		}
		_ = tw.Flush()
	}
	section("actionable", rep.Actionable)
	section("major (needs --major)", onlyMajor(rep))
	info := rep.Info
	if !all {
		info = slices.DeleteFunc(slices.Clone(info), quiet)
	}
	section("info", info)
	if all {
		section("current", rep.Current)
	}
	for _, m := range rep.Managers {
		if m.Error != "" {
			fmt.Fprintf(w, "manager %s failed: %s\n", m.ID, m.Error)
		}
		if m.LatestError != "" {
			fmt.Fprintf(w, "manager %s latest lookup failed: %s\n", m.ID, m.LatestError)
		}
	}
}

// quiet marks an info row that needs no attention, shown only with --all: a deliberate pin, a
// build ahead of the newest release, or a tool that updates itself and has no latest to compare.
func quiet(r Row) bool {
	if slices.Contains(r.Flags, "pinned") || slices.Contains(r.Flags, "ahead") {
		return true
	}
	return slices.Contains(r.Flags, "self") && (r.Latest == "" || r.Latest == Unknown)
}

func onlyMajor(rep Report) []Row {
	var out []Row
	for _, r := range rep.Major {
		if r.Target == "" {
			out = append(out, r)
		}
	}
	return out
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
