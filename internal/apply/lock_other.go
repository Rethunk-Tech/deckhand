//go:build !unix

package apply

import "errors"

// ErrLocked is returned when another apply holds the lock.
var ErrLocked = errors.New("another apply is running")

// Lock refuses apply where no Unix lock is available.
func Lock(string) (func(), error) { return nil, errors.New("apply needs a Unix lock") }
