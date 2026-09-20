package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// replaceFile publishes a fully written, closed file with a single rename.
// The caller can sync the file in write when persistence is required.
func replaceFile(path string, write func(*os.File) error) (err error) {
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	closed, published := false, false
	defer func() {
		if !closed {
			if closeErr := file.Close(); closeErr != nil {
				err = errors.Join(err, fmt.Errorf("close temporary file: %w", closeErr))
			}
		}
		if !published {
			if removeErr := os.Remove(file.Name()); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				err = errors.Join(err, fmt.Errorf("remove temporary file %s: %w", file.Name(), removeErr))
			}
		}
	}()
	if err := write(file); err != nil {
		return err
	}
	// Close releases the descriptor even when it reports an error. Never retry
	// it from the defer: the descriptor could already have been reused.
	closed = true
	if err := file.Close(); err != nil {
		return fmt.Errorf("close temporary file: %w", err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	published = true
	return nil
}
