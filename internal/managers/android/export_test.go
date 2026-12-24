package android

import "time"

// SetDownloadTimeout shortens the commandlinetools GET bound in tests.
func SetDownloadTimeout(d time.Duration) func() {
	old := downloadTimeout
	downloadTimeout = d
	return func() { downloadTimeout = old }
}

// SetRepoBase points the manifest and downloads at a fixture server and returns the restore.
func SetRepoBase(u string) func() {
	old := repoBase
	repoBase = u
	return func() { repoBase = old }
}
