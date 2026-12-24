//go:build !unix

package hold

import "errors"

func lock(string) (func(), error) { return nil, errors.New("hold needs a Unix lock") }
