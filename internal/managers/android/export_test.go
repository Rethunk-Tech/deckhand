package android

// SetRepoBase points the manifest and downloads at a fixture server and returns the restore.
func SetRepoBase(u string) func() {
	old := repoBase
	repoBase = u
	return func() { repoBase = old }
}
