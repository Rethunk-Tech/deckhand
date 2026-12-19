//go:build !unix

package apply

import "errors"

// ErrLocked is returned when another apply holds the lock.
var ErrLocked = errors.New("another apply is running")

// Lock is not modelled off unix: apply there is out of scope.
func Lock(string) (func(), error) { return func() {}, nil }
