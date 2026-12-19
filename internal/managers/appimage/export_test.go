package appimage

// SetAPIBase points Latest at a fixture server and returns the restore.
func SetAPIBase(u string) func() {
	old := apiBase
	apiBase = u
	return func() { apiBase = old }
}
