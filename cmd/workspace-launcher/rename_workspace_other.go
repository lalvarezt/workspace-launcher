//go:build !darwin && !linux

package main

import (
	"errors"
	"os"
)

// Check the destination before renaming on other Unix targets.
func renameWorkspaceNoReplace(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(from, to)
}
