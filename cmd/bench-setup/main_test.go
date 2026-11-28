package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCreateFixtureDirCanRetryAfterFailure(t *testing.T) {
	root := t.TempDir()
	dest := expectedDir(root, 0, "plain", "none")
	epoch := time.Now().Unix()
	if err := createFixtureDir(dest, "plain", "unknown", 0, epoch); err == nil {
		t.Fatal("expected an invalid Git mode to fail")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed setup left entries in %s: %v", root, entries)
	}
	if err := createFixtureDir(dest, "plain", "none", 0, epoch); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.ModTime().Unix(); got != epoch {
		t.Fatalf("fixture mtime = %d, want %d", got, epoch)
	}
	if _, err := os.Stat(filepath.Join(dest, ".bench-meta")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fixture without Git has a .git stat result of %v", err)
	}
}
