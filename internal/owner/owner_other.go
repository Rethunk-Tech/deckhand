//go:build !unix

// Package owner answers who owns a path, for the managers that tell user trees from system ones.
package owner

import "os"

// Mine reports true: ownership is not modelled off unix.
func Mine(os.FileInfo) bool { return true }
