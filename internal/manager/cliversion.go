package manager

import "regexp"

var cliVersionRE = regexp.MustCompile(`\d+(?:\.\d+)+(?:[-+][0-9A-Za-z.]+)?`)

var ansiRE = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

// CLIVersion returns the last version-shaped token of out, after dropping terminal styling: a CLI
// that bolds part of its version would otherwise split it. Prerelease and build suffixes stay.
func CLIVersion(out string) string {
	all := cliVersionRE.FindAllString(ansiRE.ReplaceAllString(out, ""), -1)
	if len(all) == 0 {
		return ""
	}
	return all[len(all)-1]
}
