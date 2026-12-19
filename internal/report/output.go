package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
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

// WriteText lists the rows that need attention, or every row with all.
func WriteText(w io.Writer, rep Report, all bool) {
	section := func(title string, rows []Row) {
		if len(rows) == 0 {
			return
		}
		fmt.Fprintf(w, "%s:\n", title)
		for _, r := range rows {
			fmt.Fprintf(w, "  %-34s %-12s -> %-12s", r.Key, r.Installed, nonEmpty(r.Target, r.Latest))
			if r.MajorTarget != "" {
				fmt.Fprintf(w, " major %s", r.MajorTarget)
			}
			if len(r.Flags) > 0 {
				fmt.Fprintf(w, " [%s]", strings.Join(r.Flags, ","))
			}
			if r.Note != "" {
				fmt.Fprintf(w, " %s", r.Note)
			}
			fmt.Fprintln(w)
		}
	}
	section("actionable", rep.Actionable)
	section("major (needs --major)", onlyMajor(rep))
	section("info", rep.Info)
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
