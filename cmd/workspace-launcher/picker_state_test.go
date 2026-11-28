package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestPickerReadsExactConfiguredRoot(t *testing.T) {
	cfg := config{roots: []string{"/repos/first", "/repos/team "}}
	state := pickerState{rootFile: filepath.Join(t.TempDir(), "root")}
	if err := os.WriteFile(state.rootFile, []byte(cfg.roots[1]), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readActivePickerRoot(state.rootFile, cfg); got != cfg.roots[1] {
		t.Errorf("active root = %q, want %q", got, cfg.roots[1])
	}
	if got := readPickerCreateRoot(cfg, state); got != cfg.roots[1] {
		t.Errorf("create root = %q, want %q", got, cfg.roots[1])
	}
	if err := os.WriteFile(state.rootFile, []byte("/repos/team"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readActivePickerRoot(state.rootFile, cfg); got != activeRootAll {
		t.Errorf("active root for unknown root = %q, want %q", got, activeRootAll)
	}
	if got := readPickerCreateRoot(cfg, state); got != cfg.roots[0] {
		t.Errorf("create root for unknown root = %q, want %q", got, cfg.roots[0])
	}
}

func TestPickerRefreshRetainsRowsWhenPublishFails(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "fresh"), 0o700); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(root, "old")
	runtime := pickerRuntime{
		cfg:        config{roots: []string{root}},
		state:      pickerState{candidatesFile: t.TempDir()},
		candidates: []candidate{{path: oldPath}},
		generation: 3,
	}
	if err := runtime.refreshRoot(activeRootAll, nil, nil); err == nil {
		t.Fatal("refresh unexpectedly replaced a directory with the candidate file")
	}
	if len(runtime.candidates) != 1 || runtime.candidates[0].path != oldPath {
		t.Fatalf("candidate rows changed after publication failed: %#v", runtime.candidates)
	}
	if runtime.generation != 3 {
		t.Fatalf("dirty-check generation changed after publication failed: %d", runtime.generation)
	}
}

func TestPickerRefreshPreservesRenamedWorkspaceHistory(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	target := filepath.Join(root, "workspace")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	entry := workspaceEntry{Pinned: true, LastOpened: 123}
	if err := updateWorkspaceState(func(state workspaceState) { state[target] = entry }); err != nil {
		t.Fatal(err)
	}
	cfg := benchmarkConfig(root, 1, recencyOpened)
	cfg.state = workspaceState{target: entry}
	newPath, err := lifecycleRename(cfg, target, "renamed")
	if err != nil {
		t.Fatal(err)
	}
	runtime := pickerRuntime{
		cfg: cfg, ctx: context.Background(), activeRoot: root,
		state: pickerState{candidatesFile: filepath.Join(t.TempDir(), "candidates"), listenSocket: servePickerActions(t)},
	}
	if err := runtime.refreshRoot(activeRootAll, make(chan dirtyUpdate), make(chan dirtyBatchDone)); err != nil {
		t.Fatal(err)
	}
	if len(runtime.candidates) != 1 {
		t.Fatalf("candidates after rename = %d, want 1", len(runtime.candidates))
	}
	candidate := runtime.candidates[0]
	if candidate.path != newPath || !candidate.pinned || candidate.opened != entry.LastOpened {
		t.Fatalf("renamed candidate = path %q, pinned %v, opened %d", candidate.path, candidate.pinned, candidate.opened)
	}
}

func TestPickerPartialRefreshReranksHistoryAcrossRoots(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	roots := []string{t.TempDir(), t.TempDir()}
	paths := []string{filepath.Join(roots[0], "alpha"), filepath.Join(roots[1], "bravo")}
	for _, path := range paths {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := benchmarkConfig(roots[0], 1, recencyOpened)
	cfg.roots = roots
	cfg.state = workspaceState{paths[0]: {Pinned: true, LastOpened: 10}}
	candidates, err := buildCandidates(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := updateWorkspaceState(func(state workspaceState) {
		state[paths[1]] = workspaceEntry{Pinned: true, LastOpened: 20}
	}); err != nil {
		t.Fatal(err)
	}
	runtime := pickerRuntime{
		cfg: cfg, candidates: candidates, ctx: context.Background(), activeRoot: roots[0],
		state: pickerState{candidatesFile: filepath.Join(t.TempDir(), "candidates"), listenSocket: servePickerActions(t)},
	}
	for _, corruptHistory := range []bool{false, true} {
		if corruptHistory {
			path, err := workspaceStatePath()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("invalid JSON"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := runtime.refreshRoot(roots[0], make(chan dirtyUpdate), make(chan dirtyBatchDone)); err != nil {
			t.Fatal(err)
		}
		if len(runtime.candidates) != 2 {
			t.Fatalf("partial refresh lost candidates: %d", len(runtime.candidates))
		}
		first, second := runtime.candidates[0], runtime.candidates[1]
		if first.path != paths[1] || !first.pinned || first.opened != 20 || second.pinned {
			t.Fatalf("partial refresh retained stale history or order: corrupt=%v, first=%+v, second=%+v", corruptHistory, first, second)
		}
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

func TestLifecycleSubmissionStopsWhenModeCannotBeStored(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root, dir := t.TempDir(), t.TempDir()
	target := filepath.Join(root, "workspace")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "action-mode"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "action-input"), []byte("renamed"), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime := pickerRuntime{
		cfg: benchmarkConfig(root, 1, recencyMtime), ctx: context.Background(),
		state:      pickerState{dir: dir, candidatesFile: filepath.Join(dir, "candidates"), footerFile: filepath.Join(dir, "footer")},
		actionMode: actionModeRename, actionTarget: target,
	}
	if err := runtime.submitLifecycleAction(make(chan dirtyUpdate), make(chan dirtyBatchDone)); err == nil {
		t.Fatal("action-state failure was not returned")
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("workspace changed despite action-state failure: %v", err)
	}
}

func TestPickerRuntimeReturnsActionInputFailure(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "workspace")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := benchmarkConfig(root, 1, recencyMtime)
	state, err := createPickerState(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(state.dir); err != nil {
			t.Error(err)
		}
	})
	state.listenSocket = servePickerActions(t)
	for name, value := range map[string]string{
		"action-mode": actionModeBusy, "action-target": target, "action-request": "submit:rename",
	} {
		if err := os.WriteFile(pickerActionPath(state, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(pickerActionPath(state, "action-input")); err != nil {
		t.Fatal(err)
	}
	runtime := newPickerRuntime(cfg, state, nil)
	runtime.Start()
	t.Cleanup(func() { runtime.cancel(); <-runtime.done })
	deadline := time.Now().Add(3 * time.Second)
	for {
		footer, err := os.ReadFile(pickerActionPath(state, "browse-footer"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(footer), "read action input") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("action failure was not displayed: %s", footer)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := runtime.Stop(); err == nil || !strings.Contains(err.Error(), "read action input") {
		t.Fatalf("runtime lost action failure: %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("workspace changed after input failure: %v", err)
	}
}
