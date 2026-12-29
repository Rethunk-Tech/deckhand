package install

import "testing"

func TestCommandsFetchDebianPackageListsFirst(t *testing.T) {
	// A fresh Debian has no package lists, so an install alone finds nothing.
	want := "sudo apt-get update && sudo apt-get install -y jq file"
	if got := commands(nil, []string{"jq", "file"})["apt"]; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
