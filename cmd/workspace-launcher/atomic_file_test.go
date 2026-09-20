package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReplaceFilePreservesDestinationOnFailure(t *testing.T) {
	for _, failure := range []string{"write", "close", "rename"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "destination")
			if failure == "rename" {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			writeErr := errors.New("incomplete write")
			err := replaceFile(path, func(file *os.File) error {
				if _, err := file.WriteString("replacement"); err != nil {
					return err
				}
				switch failure {
				case "write":
					return writeErr
				case "close":
					return file.Close()
				}
				return nil
			})
			if err == nil {
				t.Fatal("replacement unexpectedly succeeded")
			}
			if failure == "write" && !errors.Is(err, writeErr) {
				t.Fatalf("lost write error: %v", err)
			}
			if failure == "close" && !errors.Is(err, os.ErrClosed) {
				t.Fatalf("lost close error: %v", err)
			}
			if failure != "rename" {
				data, err := os.ReadFile(path)
				if err != nil || string(data) != "original" {
					t.Fatalf("destination changed: %q, %v", data, err)
				}
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 {
				t.Fatalf("temporary file leaked: %v, %v", entries, err)
			}
		})
	}
}

func TestReplaceFilePreservesWriteAndCleanupErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "destination")
	writeErr := errors.New("write failed")
	err := replaceFile(path, func(file *os.File) error {
		// A nonempty directory at the temporary path makes cleanup fail.
		if err := os.Remove(file.Name()); err != nil {
			return err
		}
		if err := os.Mkdir(file.Name(), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(file.Name(), "child"), nil, 0o600); err != nil {
			return err
		}
		return writeErr
	})
	if !errors.Is(err, writeErr) || !strings.Contains(err.Error(), "remove temporary file") {
		t.Fatalf("write or cleanup failure was hidden: %v", err)
	}
}
