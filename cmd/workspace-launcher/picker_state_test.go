package main

import (
	"errors"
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
	defer func() { _ = listener.Close() }()
	info, err := os.Stat(state.dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("picker directory permissions = %o, want 700", info.Mode().Perm())
	}
}

func TestWriteCandidatesReportsWriteAndCloseErrors(t *testing.T) {
	writeErr, closeErr := errors.New("write failed"), errors.New("close failed")
	for _, tc := range []struct {
		name     string
		writeErr error
		closeErr error
		want     error
	}{
		{name: "success"},
		{name: "close failure", closeErr: closeErr, want: closeErr},
		{name: "write failure", writeErr: writeErr, want: writeErr},
		{name: "both fail", writeErr: writeErr, closeErr: closeErr, want: writeErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := &candidateTestWriter{writeErr: tc.writeErr, closeErr: tc.closeErr}
			if err := writeCandidates(writer, []candidate{{path: "workspace"}}); !errors.Is(err, tc.want) {
				t.Fatalf("writeCandidates = %v, want %v", err, tc.want)
			}
			if !writer.closed {
				t.Fatal("candidate writer was not closed")
			}
		})
	}
}

type candidateTestWriter struct {
	writeErr error
	closeErr error
	closed   bool
}

func (w *candidateTestWriter) Write(data []byte) (int, error) {
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return len(data), nil
}

func (w *candidateTestWriter) Close() error {
	w.closed = true
	return w.closeErr
}
