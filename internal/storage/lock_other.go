//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd)

package storage

import "os"

// lockFile does nothing: the standard library has no file lock here.
func lockFile(*os.File) error { return nil }

func unlockFile(*os.File) {}
