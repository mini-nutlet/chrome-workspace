package db

import "os"

// mkdirAll is split out so tests can substitute an in-memory filesystem
// if we ever add coverage for ensureDir.
func mkdirAll(path string) error {
	return os.MkdirAll(path, 0o755)
}
