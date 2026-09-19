package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPickerStateSupportsLongTemporaryDirectory(t *testing.T) {
	base := filepath.Join(t.TempDir(), strings.Repeat("long-", 25))
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", base)
	state, err := createPickerState(config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(state.dir) })
	listener, err := net.Listen("unix", state.listenSocket)
	if err != nil {
		t.Fatalf("picker socket cannot listen: %v", err)
	}
	defer listener.Close()
	info, err := os.Stat(state.dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("picker directory permissions = %o, want 700", info.Mode().Perm())
	}
}
