//go:build !unix

package flock

import "os"

func lock(*os.File, bool) (bool, error) {
	return true, nil
}
