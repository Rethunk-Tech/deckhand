package dnf

import "time"

// SetCheckUpdateTimeout shortens the check-update bound in tests.
func SetCheckUpdateTimeout(d time.Duration) func() {
	old := checkUpdateTimeout
	checkUpdateTimeout = d
	return func() { checkUpdateTimeout = old }
}
