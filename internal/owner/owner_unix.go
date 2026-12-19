//go:build unix

// Package owner answers who owns a path, for the managers that tell user trees from system ones.
package owner

import (
	"os"
	"syscall"
)

// Mine reports whether info belongs to the calling user.
func Mine(info os.FileInfo) bool {
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(s.Uid) == os.Getuid()
}
