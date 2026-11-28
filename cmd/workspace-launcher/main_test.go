package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	shellscripts "github.com/lalvarezt/workspace-launcher/shell"
	"time"
)

func TestReadBufferedLineHandlesLongLines(t *testing.T) {
	longLine := strings.Repeat("x", 64)
	reader := bufio.NewReaderSize(strings.NewReader(longLine+"\nnext"), 16)

	line, err := readBufferedLine(reader)
	if err != nil {
		t.Fatalf("readBufferedLine returned error: %v", err)
	}
	if string(line) != longLine {
		t.Fatalf("unexpected long line: got %q want %q", line, longLine)
	}

	line, err = readBufferedLine(reader)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("unexpected final read error: got %v want EOF", err)
	}
	if string(line) != "next" {
		t.Fatalf("unexpected final line: got %q want %q", line, "next")
	}
}

func TestInspectGitMetaWithCacheReusesCommitEpoch(t *testing.T) {
	repo := initTestRepo(t)
	commitAt(t, repo, "1700000050", "cached")
	worktree := filepath.Join(t.TempDir(), "worktree")
	runGit(t, repo, "worktree", "add", "--detach", "-q", worktree)
	facts, err := collectDirFacts(worktree, true, false)
	if err != nil {
		t.Fatalf("collectDirFacts returned error: %v", err)
	}
	if !facts.hasGit || facts.gitIsDir || facts.gitDir == "" {
		t.Fatalf("unexpected linked worktree facts: %+v", facts)
	}

	cache := &gitEpochCache{}
	first := inspectGitMetaWithKnownDir(worktree, facts.gitIsDir, facts.gitDir, true, true, false, cache)
	if first.epoch != 1700000050 || first.headHash == "" || !first.isWorktree {
		t.Fatalf("unexpected initial metadata: %+v", first)
	}

	objectPath := filepath.Join(repo, ".git", "objects", first.headHash[:2], first.headHash[2:])
	if err := os.Remove(objectPath); err != nil {
		t.Fatalf("remove commit object: %v", err)
	}

	second := inspectGitMetaWithKnownDir(worktree, facts.gitIsDir, facts.gitDir, true, true, false, cache)
	if second.epoch != first.epoch {
		t.Fatalf("cached epoch was not reused: got %d want %d", second.epoch, first.epoch)
	}
}

func TestGitEpochCacheCoalescesConcurrentReads(t *testing.T) {
	cache := &gitEpochCache{}
	var reads atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			epoch, err := cache.load("shared-hash", func() (int64, error) {
				reads.Add(1)
				time.Sleep(5 * time.Millisecond)
				return 1700000050, nil
			})
			if err != nil || epoch != 1700000050 {
				t.Errorf("unexpected cached read: epoch=%d err=%v", epoch, err)
			}
		})
	}
	wg.Wait()
	if got := reads.Load(); got != 1 {
		t.Fatalf("commit epoch was read %d times, want once", got)
	}
}

func TestGitEpochCacheRetriesFailedInflightRead(t *testing.T) {
	failed := &gitEpochLoad{done: make(chan struct{}), err: os.ErrNotExist}
	close(failed.done)
	cache := &gitEpochCache{inflight: map[string]*gitEpochLoad{"shared-hash": failed}}
	read := false
	epoch, err := cache.load("shared-hash", func() (int64, error) {
		read = true
		return 1700000050, nil
	})
	if !read || err != nil || epoch != 1700000050 {
		t.Fatalf("repository did not retry failed shared read: read=%t epoch=%d err=%v", read, epoch, err)
	}
}

func TestInspectGitMetaPackedRefs(t *testing.T) {
	repo := initTestRepo(t)
	commitAt(t, repo, "1700000100", "packed")
	runGit(t, repo, "pack-refs", "--all")

	refPath := filepath.Join(repo, ".git", "refs", "heads", currentBranchName(t, repo))
	if err := os.Remove(refPath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove loose ref: %v", err)
	}

	meta := inspectGitMeta(repo, true, true, true, false)
	if meta.epoch != 1700000100 || meta.branchLabel != currentBranchName(t, repo) {
		t.Fatalf("unexpected packed-ref metadata: %+v", meta)
	}
}

func TestInspectGitMetaRegularRepoBranch(t *testing.T) {
	repo := initTestRepo(t)
	commitAt(t, repo, "1700000300", "base")

	meta := inspectGitMeta(repo, true, true, true, false)

	if !meta.present {
		t.Fatal("expected repo to be marked present")
	}
	if meta.isWorktree {
		t.Fatal("expected regular repo, got worktree")
	}
	if meta.branchLabel != currentBranchName(t, repo) {
		t.Fatalf("unexpected branch label: got %q want %q", meta.branchLabel, currentBranchName(t, repo))
	}
	if meta.epoch != 1700000300 {
		t.Fatalf("unexpected epoch: got %d want %d", meta.epoch, 1700000300)
	}
}

func TestInspectGitMetaDetachedHead(t *testing.T) {
	repo := initTestRepo(t)
	commitAt(t, repo, "1700000300", "base")

	head := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))
	runGit(t, repo, "checkout", "--detach", head)

	meta := inspectGitMeta(repo, true, true, true, false)

	if meta.epoch != 1700000300 {
		t.Fatalf("unexpected detached epoch: %d", meta.epoch)
	}
	if meta.branchLabel != "detached@"+head[:7] {
		t.Fatalf("unexpected detached label: got %q want %q", meta.branchLabel, "detached@"+head[:7])
	}
}

func TestInspectGitMetaUnbornBranch(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "--initial-branch=feature/unborn")
	runGit(t, repo, "config", "user.name", "test")
	runGit(t, repo, "config", "user.email", "test@example.com")

	meta := inspectGitMeta(repo, true, true, true, false)

	if meta.branchLabel != "feature/unborn" {
		t.Fatalf("unexpected unborn branch label: got %q want %q", meta.branchLabel, "feature/unborn")
	}
	if meta.epoch != 0 {
		t.Fatalf("unexpected epoch for unborn repo: got %d want 0", meta.epoch)
	}
}

func TestInspectGitMetaWorktreeBranch(t *testing.T) {
	repo := initTestRepo(t)
	commitAt(t, repo, "1700000300", "base")

	worktree := filepath.Join(t.TempDir(), "wt")
	runGit(t, repo, "worktree", "add", "-b", "feature/worktree-ui", worktree)

	meta := inspectGitMeta(worktree, false, true, true, false)

	if !meta.isWorktree {
		t.Fatal("expected linked worktree")
	}
	if meta.branchLabel != "feature/worktree-ui" {
		t.Fatalf("unexpected worktree branch label: got %q want %q", meta.branchLabel, "feature/worktree-ui")
	}
	if meta.epoch != 1700000300 {
		t.Fatalf("unexpected epoch: got %d want %d", meta.epoch, 1700000300)
	}
}

func TestInspectGitMetaLockedWorktree(t *testing.T) {
	repo := initTestRepo(t)
	commitAt(t, repo, "1700000300", "base")
	worktree := filepath.Join(t.TempDir(), "wt")
	runGit(t, repo, "worktree", "add", "--detach", worktree)
	runGit(t, repo, "worktree", "lock", worktree)

	for _, wantMetadata := range []bool{false, true} {
		meta := inspectGitMeta(worktree, false, wantMetadata, wantMetadata, false)
		if !meta.isWorktree || !meta.isLocked || meta.isSubmodule {
			t.Fatalf("metadata=%t: expected locked worktree, got %+v", wantMetadata, meta)
		}
	}
	runGit(t, repo, "worktree", "unlock", worktree)
	if meta := inspectGitMeta(worktree, false, true, true, false); meta.isLocked {
		t.Fatal("unlocked worktree still marked locked")
	}
}

func TestInspectGitMetaWorktreeUnderModulesPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "modules")
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	runGit(t, repo, "init", "--initial-branch=main")
	runGit(t, repo, "config", "user.name", "test")
	runGit(t, repo, "config", "user.email", "test@example.com")
	commitAt(t, repo, "1700000300", "base")

	worktree := filepath.Join(root, "wt")
	runGit(t, repo, "worktree", "add", "-b", "feature/modules-path", worktree)

	meta := inspectGitMeta(worktree, false, true, true, false)

	if !meta.isWorktree {
		t.Fatal("expected linked worktree")
	}
	if meta.isSubmodule {
		t.Fatal("expected normal worktree, got submodule")
	}
}

func TestClassifyLinkedGitDirUsesLastGitComponent(t *testing.T) {
	base := t.TempDir()
	for _, gitDir := range []string{
		filepath.Join(base, ".git", "modules", "nested", "repo", ".git", "worktrees", "wt"),
		filepath.Join(base, ".git", "modules", "nested", "repo", ".git"),
	} {
		if isSubmodule, _ := classifyLinkedGitDir(gitDir, true); isSubmodule {
			t.Fatalf("unexpected submodule classification for %q", gitDir)
		}
	}
}

func TestBuildCandidatesGitRecencyFallsBackToMtime(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "empty-git")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	runGit(t, repo, "init")

	mtime := time.Unix(1700000450, 0)
	if err := os.Chtimes(repo, mtime, mtime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	cfg := config{
		roots:        []string{root},
		jobs:         2,
		recency:      recencyGit,
		showLanguage: false,
		showGit:      false,
		now:          1700000500,
		nameWidth:    32,
	}
	cands, err := buildCandidates(cfg)
	if err != nil {
		t.Fatalf("buildCandidates returned error: %v", err)
	}
	if len(cands) != 1 {
		t.Fatalf("unexpected candidate count: got %d want 1", len(cands))
	}
	if cands[0].epoch != mtime.Unix() {
		t.Fatalf("unexpected fallback epoch: got %d want %d", cands[0].epoch, mtime.Unix())
	}
}

func TestBuildCandidatesMatchesExpectedOrdering(t *testing.T) {
	root := t.TempDir()
	makeDir(t, filepath.Join(root, "plain-new"), 1700001000, "")
	makeGitRepo(t, filepath.Join(root, "git-old"), 1700000000, "")
	makeGitRepo(t, filepath.Join(root, "git-new"), 1700002000, "")

	cfg := config{
		roots:        []string{root},
		jobs:         4,
		recency:      recencyGit,
		showLanguage: true,
		showGit:      true,
		now:          1700003000,
		nameWidth:    32,
	}

	cands, err := buildCandidates(cfg)
	if err != nil {
		t.Fatalf("buildCandidates returned error: %v", err)
	}

	if len(cands) != 3 {
		t.Fatalf("candidate count = %d, want 3", len(cands))
	}
	sortCandidates(cands)

	got := []string{
		filepath.Base(cands[0].path),
		filepath.Base(cands[1].path),
		filepath.Base(cands[2].path),
	}
	want := []string{"git-new", "plain-new", "git-old"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("unexpected ordering: got %v want %v", got, want)
		}
	}
}

func TestBuildCandidatesIncludesAllRoots(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	makeDir(t, filepath.Join(rootA, "alpha"), 1700001000, "")
	makeDir(t, filepath.Join(rootB, "beta"), 1700002000, "")

	cfg := config{
		roots:      []string{rootA, rootB},
		rootLabels: map[string]string{rootA: "alpha-root", rootB: "beta-root"},
		showRoot:   true,
		jobs:       2,
		recency:    recencyMtime,
		now:        1700003000,
		nameWidth:  32,
	}

	cands, err := buildCandidates(cfg)
	if err != nil {
		t.Fatalf("buildCandidates returned error: %v", err)
	}
	if len(cands) != 2 {
		t.Fatalf("unexpected candidate count: got %d want %d", len(cands), 2)
	}

	got := []string{filepath.Base(cands[0].path), filepath.Base(cands[1].path)}
	sort.Strings(got)
	want := []string{"alpha", "beta"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("unexpected candidates: got %v want %v", got, want)
		}
	}
}

func TestBuildCandidatesSkipsNonDirectories(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	makeDir(t, repo, 1700001000, "")
	file := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(file, []byte("not a workspace"), 0o644); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "repo-alias")
	for link, target := range map[string]string{
		alias:                               repo,
		filepath.Join(root, "file-alias"):   file,
		filepath.Join(root, "broken-alias"): filepath.Join(root, "missing"),
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	for _, jobs := range []int{1, 4} {
		t.Run(strconv.Itoa(jobs), func(t *testing.T) {
			cfg := config{roots: []string{root}, jobs: jobs, recency: recencyMtime, now: 1700003000, cols: 80}
			cands, err := buildCandidates(cfg)
			if err != nil {
				t.Fatal(err)
			}
			paths := make([]string, len(cands))
			for i, c := range cands {
				paths[i] = c.path
			}
			sort.Strings(paths)
			assertRootPaths(t, paths, []string{repo, alias})
		})
	}
}

func TestPickRepoHeadlessSelectsFirstCandidate(t *testing.T) {
	cfg := config{headlessBench: true}
	candidates := []candidate{
		{path: "/tmp/b", display: "beta", matchText: "beta"},
		{path: "/tmp/a", display: "alpha", matchText: "alpha"},
	}

	got, err := pickRepoHeadless(cfg, candidates)
	if err != nil {
		t.Fatalf("pickRepoHeadless returned error: %v", err)
	}
	if got.path != "/tmp/b" {
		t.Fatalf("unexpected selection: %q", got.path)
	}
}

func TestPickRepoHeadlessFiltersByQuery(t *testing.T) {
	cfg := config{headlessBench: true, initialQuery: "alp"}
	candidates := []candidate{
		{path: "/tmp/b", display: "beta", matchText: "beta"},
		{path: "/tmp/a", display: "alpha", matchText: "alpha"},
	}

	got, err := pickRepoHeadless(cfg, candidates)
	if err != nil {
		t.Fatalf("pickRepoHeadless returned error: %v", err)
	}
	if got.path != "/tmp/a" {
		t.Fatalf("unexpected filtered selection: %q", got.path)
	}
}

func TestPickRepoHeadlessMatchesRootField(t *testing.T) {
	cfg := config{headlessBench: true, initialQuery: "archive"}
	candidates := []candidate{
		{path: "/tmp/archive/api", rootText: "archive", display: "archive\tapi", matchText: "api"},
	}

	got, err := pickRepoHeadless(cfg, candidates)
	if err != nil {
		t.Fatalf("pickRepoHeadless returned error: %v", err)
	}
	if got.path != "/tmp/archive/api" {
		t.Fatalf("unexpected root selection: %q", got.path)
	}
}

func TestPickRepoHeadlessMatchesBranchField(t *testing.T) {
	cfg := config{headlessBench: true, initialQuery: "worktree-ui"}
	candidates := []candidate{
		{path: "/tmp/repo", display: "repo", matchText: "repo", branchText: "feature/worktree-ui"},
	}

	got, err := pickRepoHeadless(cfg, candidates)
	if err != nil {
		t.Fatalf("pickRepoHeadless returned error: %v", err)
	}
	if got.path != "/tmp/repo" {
		t.Fatalf("unexpected branch selection: %q", got.path)
	}
}

func TestPickRepoReturnsEmptyOnAbortExit(t *testing.T) {
	fzfPath := writeTestScript(t, "#!/bin/sh\nexit 130\n")

	result, err := pickRepo(config{}, fzfPath, []candidate{{path: "/tmp/repo", display: "repo", matchText: "repo"}})
	if err != nil {
		t.Fatalf("pickRepo returned error: %v", err)
	}
	if result != (pickerResult{}) {
		t.Fatalf("expected empty result on abort, got %+v", result)
	}
}

func TestPickRepoReturnsEmptyOnSuccessfulBlankOutput(t *testing.T) {
	fzfPath := writeTestScript(t, "#!/bin/sh\nexit 0\n")
	rootA := t.TempDir()
	rootB := t.TempDir()

	result, err := pickRepo(config{roots: []string{rootA, rootB}}, fzfPath, []candidate{{path: "/tmp/repo", display: "repo", matchText: "repo"}})
	if err != nil {
		t.Fatalf("pickRepo returned error: %v", err)
	}
	if result != (pickerResult{}) {
		t.Fatalf("expected empty result on successful blank output, got %+v", result)
	}
}

func TestPickRepoPassesHistoryScheme(t *testing.T) {
	argsPath := filepath.Join(t.TempDir(), "args.txt")
	quotedArgsPath := "'" + strings.ReplaceAll(argsPath, "'", "'\\''") + "'"
	fzfPath := writeTestScript(t, "#!/bin/sh\nprintf '%s\n' \"$@\" > "+quotedArgsPath+"\nexit 130\n")
	rootA := t.TempDir()
	rootB := t.TempDir()

	result, err := pickRepo(config{
		showRoot:     true,
		showLanguage: true,
		showGit:      true,
		roots:        []string{rootA, rootB},
		rootLabels: map[string]string{
			rootA: "a/src",
			rootB: "b/src",
		},
	}, fzfPath, []candidate{{path: "/tmp/repo", display: "repo", matchText: "repo"}})
	if err != nil {
		t.Fatalf("pickRepo returned error: %v", err)
	}
	if result != (pickerResult{}) {
		t.Fatalf("expected empty result on abort, got %+v", result)
	}

	args, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatalf("read recorded args: %v", err)
	}
	if !strings.Contains(string(args), "--scheme=history\n") {
		t.Fatalf("expected --scheme=history in fzf args, got %q", string(args))
	}
	if !strings.Contains(string(args), "--with-nth=5..\n") {
		t.Fatalf("expected --with-nth=5.. in fzf args, got %q", string(args))
	}
	if !strings.Contains(string(args), "--nth=1,2,3\n") {
		t.Fatalf("expected --nth=1,2,3 in fzf args, got %q", string(args))
	}
	if !strings.Contains(string(args), "--bind=ctrl-r:transform(") {
		t.Fatalf("expected ctrl-r root switch action binding in fzf args, got %q", string(args))
	}
	if !strings.Contains(string(args), "Ctrl-R switch root") {
		t.Fatalf("expected multi-root footer in fzf args, got %q", string(args))
	}
}

func TestCandidateColumns(t *testing.T) {
	for _, tt := range []struct {
		name    string
		cfg     config
		columns []candidateColumn
		nth     string
	}{
		{"name and age", config{}, []candidateColumn{candidateColumnName, candidateColumnAge}, "1"},
		{"root", config{showRoot: true}, []candidateColumn{candidateColumnRoot, candidateColumnName, candidateColumnAge}, "1,2"},
		{"git", config{showGit: true}, []candidateColumn{candidateColumnName, candidateColumnGit, candidateColumnAge}, "1,2"},
		{"language", config{showLanguage: true}, []candidateColumn{candidateColumnName, candidateColumnLanguage, candidateColumnAge}, "1"},
		{"root and git", config{showRoot: true, showGit: true}, []candidateColumn{candidateColumnRoot, candidateColumnName, candidateColumnGit, candidateColumnAge}, "1,2,3"},
		{"root and language", config{showRoot: true, showLanguage: true}, []candidateColumn{candidateColumnRoot, candidateColumnName, candidateColumnLanguage, candidateColumnAge}, "1,2"},
		{"git and language", config{showGit: true, showLanguage: true}, []candidateColumn{candidateColumnName, candidateColumnGit, candidateColumnLanguage, candidateColumnAge}, "1,2"},
		{"all", config{showRoot: true, showGit: true, showLanguage: true}, []candidateColumn{candidateColumnRoot, candidateColumnName, candidateColumnGit, candidateColumnLanguage, candidateColumnAge}, "1,2,3"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := visibleCandidateColumns(tt.cfg); !slices.Equal(got, tt.columns) {
				t.Fatalf("visible columns = %v, want %v", got, tt.columns)
			}
			if got := fzfSearchNth(tt.cfg); got != tt.nth {
				t.Fatalf("search columns = %q, want %q", got, tt.nth)
			}
		})
	}
}

func TestPickRepoIgnoresBrokenPipeOnAbortExit(t *testing.T) {
	fzfPath := writeTestScript(t, "#!/bin/sh\nexec 0<&-\nexit 130\n")

	candidates := make([]candidate, 4096)
	display := strings.Repeat("x", 256)
	for i := range candidates {
		candidates[i] = candidate{
			path:      filepath.Join("/tmp", strconv.Itoa(i)),
			display:   display,
			matchText: display,
		}
	}

	result, err := pickRepo(config{}, fzfPath, candidates)
	if err != nil {
		t.Fatalf("pickRepo returned error: %v", err)
	}
	if result != (pickerResult{}) {
		t.Fatalf("expected empty result on abort, got %+v", result)
	}
}

func TestRunReturnsZeroWhenPickerClosesWithoutSelection(t *testing.T) {
	root := t.TempDir()
	makeDir(t, filepath.Join(root, "repo"), 1700001000, "")

	t.Setenv("FZF_BIN", writeTestScript(t, "#!/bin/sh\nexit 130\n"))
	t.Setenv("COLUMNS", "80")

	origArgs := os.Args
	defer func() {
		os.Args = origArgs
	}()
	os.Args = []string{"workspace-launcher", root}

	err := run()
	var exitErr exitCodeError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected exitCodeError, got %v", err)
	}
	if exitErr.code != 0 {
		t.Fatalf("unexpected exit code: got %d want 0", exitErr.code)
	}
}

func TestBuildRootLabelsUsesShortestUniqueSuffix(t *testing.T) {
	roots := []string{
		filepath.Join(string(filepath.Separator), "mnt", "a", "src"),
		filepath.Join(string(filepath.Separator), "mnt", "b", "src"),
		filepath.Join(string(filepath.Separator), "mnt", "archive"),
	}

	got := buildRootLabels(roots)

	if got[roots[0]] != filepath.Join("a", "src") {
		t.Fatalf("unexpected label for first root: %q", got[roots[0]])
	}
	if got[roots[1]] != filepath.Join("b", "src") {
		t.Fatalf("unexpected label for second root: %q", got[roots[1]])
	}
	if got[roots[2]] != "archive" {
		t.Fatalf("unexpected label for third root: %q", got[roots[2]])
	}
}

func TestRenderCandidatesRootColumn(t *testing.T) {
	details := []repoDetails{
		{child: childDir{name: "api", path: "/src/api", rootLabel: "src"}, epoch: 1700001000},
		{child: childDir{name: "api", path: "/archive/api", rootLabel: "archive"}, epoch: 1700002000},
	}
	for _, showRoot := range []bool{false, true} {
		cfg := config{cols: 80, fzfStyle: fzfStylePlain, showRoot: showRoot, rootLabelWidth: 12, now: 1700003000}
		for i, c := range renderCandidates(cfg, details) {
			fields := strings.Split(c.display, "\t")
			nameIndex, wantCount := 0, 2
			if showRoot {
				nameIndex, wantCount = 1, 3
			}
			if len(fields) != wantCount {
				t.Fatalf("showRoot=%t: got %d fields, want %d", showRoot, len(fields), wantCount)
			}
			if showRoot && strings.TrimSpace(fields[0]) != details[i].child.rootLabel {
				t.Fatalf("wrong root field: %q", fields[0])
			}
			if !strings.Contains(fields[nameIndex], "api") {
				t.Fatalf("missing name field: %q", fields[nameIndex])
			}
		}
	}
}

func TestPickerRejectsPathDelimiters(t *testing.T) {
	root := t.TempDir()
	validName := "valid workspace "
	for _, name := range []string{validName, "tab\tworkspace", "newline\nworkspace"} {
		makeDir(t, filepath.Join(root, name), 1700001000, "")
		if name == validName {
			continue
		}
		if _, err := resolveRoots([]string{filepath.Join(root, name)}); err == nil {
			t.Errorf("resolveRoots accepted %q", name)
		}
		if err := validateNewName(name); err == nil {
			t.Errorf("validateNewName accepted %q", name)
		}
	}
	candidates, err := buildCandidates(config{roots: []string{root}, jobs: 1, cols: 120})
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0].path != filepath.Join(root, validName) {
		t.Fatalf("expected a single candidate with a trailing space, got %+v", candidates)
	}
}

func TestParsePickerResult(t *testing.T) {
	for _, tt := range []struct {
		name, output string
		want         pickerResult
	}{
		{name: "empty"},
		{name: "selection only", output: "/tmp/fzf\tentry", want: pickerResult{path: "/tmp/fzf"}},
		{name: "query only", output: "new-workspace\n", want: pickerResult{query: "new-workspace"}},
		{name: "empty key", output: "repo\n\n/tmp/fzf \tentry\n", want: pickerResult{query: "repo", path: "/tmp/fzf "}},
		{name: "no key", output: "repo\n/tmp/fzf\tentry\n", want: pickerResult{query: "repo", path: "/tmp/fzf"}},
		{name: "create key", output: "new-workspace\nctrl-n\n/tmp/fzf\tentry", want: pickerResult{query: "new-workspace", key: "ctrl-n", path: "/tmp/fzf"}},
		{name: "unframed query", output: "\n\nnew-workspace", want: pickerResult{query: "new-workspace"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := parsePickerResult(tt.output); got != tt.want {
				t.Fatalf("parsePickerResult(%q) = %+v, want %+v", tt.output, got, tt.want)
			}
		})
	}
}

func TestRenderShellIntegrationDispatch(t *testing.T) {
	binPath := `/tmp/workspace-launcher$bin"test`
	for _, tt := range []struct {
		mode   string
		render func(string, bool) string
	}{
		{modeBash, shellscripts.Bash},
		{modeZsh, shellscripts.Zsh},
		{modeFish, shellscripts.Fish},
	} {
		t.Run(tt.mode, func(t *testing.T) {
			for _, bindings := range []bool{false, true} {
				got, err := renderShellIntegrationForPath(tt.mode, binPath, bindings)
				if err != nil || got != tt.render(binPath, bindings) {
					t.Fatalf("bindings=%t: wrong shell dispatch, err=%v", bindings, err)
				}
			}
		})
	}
	if _, err := renderShellIntegrationForPath("unsupported", binPath, false); err == nil {
		t.Fatal("accepted unsupported shell mode")
	}
}

func TestParseConfigRejectsBindingsWithoutShellMode(t *testing.T) {
	_, err := parseConfig([]string{"--bindings"})
	if err == nil || err.Error() != "--bindings can only be used with --bash, --zsh, or --fish" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseConfigAcceptsBindingsWithShellMode(t *testing.T) {
	cfg, err := parseConfig([]string{"--zsh", "--bindings"})
	if err != nil {
		t.Fatalf("parseConfig returned error: %v", err)
	}
	if cfg.mode != modeZsh {
		t.Fatalf("unexpected mode: got %q want %q", cfg.mode, modeZsh)
	}
	if !cfg.shellBindings {
		t.Fatal("expected shellBindings to be enabled")
	}
}

func TestParseConfigSplitsRootEnvList(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	t.Setenv("WORKSPACE_LAUNCHER_ROOT", rootA+string(os.PathListSeparator)+rootB)

	cfg, err := parseConfig(nil)
	if err != nil {
		t.Fatalf("parseConfig returned error: %v", err)
	}

	if len(cfg.roots) != 2 {
		t.Fatalf("unexpected root count: got %d want %d", len(cfg.roots), 2)
	}
	if cfg.roots[0] != rootA || cfg.roots[1] != rootB {
		t.Fatalf("unexpected roots: got %v want [%q %q]", cfg.roots, rootA, rootB)
	}
}

func TestParseConfigAcceptsMultipleRootArgs(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()

	cfg, err := parseConfig([]string{rootA, rootB})
	if err != nil {
		t.Fatalf("parseConfig returned error: %v", err)
	}

	if len(cfg.roots) != 2 {
		t.Fatalf("unexpected root count: got %d want %d", len(cfg.roots), 2)
	}
	if cfg.roots[0] != rootA || cfg.roots[1] != rootB {
		t.Fatalf("unexpected roots: got %v want [%q %q]", cfg.roots, rootA, rootB)
	}
}

func TestParseConfigTreatsPositionalRootAsSinglePath(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "foo:bar")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}

	cfg, err := parseConfig([]string{root})
	if err != nil {
		t.Fatalf("parseConfig returned error: %v", err)
	}

	if len(cfg.roots) != 1 {
		t.Fatalf("unexpected root count: got %d want %d", len(cfg.roots), 1)
	}
	if cfg.roots[0] != root {
		t.Fatalf("unexpected root: got %q want %q", cfg.roots[0], root)
	}
}

func TestParseConfigSetsMultiRootColumnMetadata(t *testing.T) {
	rootA := filepath.Join(t.TempDir(), "src")
	rootB := filepath.Join(t.TempDir(), "archive")
	if err := os.MkdirAll(rootA, 0o755); err != nil {
		t.Fatalf("mkdir rootA: %v", err)
	}
	if err := os.MkdirAll(rootB, 0o755); err != nil {
		t.Fatalf("mkdir rootB: %v", err)
	}
	t.Setenv("COLUMNS", "40")

	cfg, err := parseConfig([]string{rootA, rootB})
	if err != nil {
		t.Fatalf("parseConfig returned error: %v", err)
	}

	if !cfg.showRoot {
		t.Fatal("expected root column to be enabled")
	}
	if cfg.nameWidth < 16 {
		t.Fatalf("expected nameWidth >= 16, got %d", cfg.nameWidth)
	}
	if cfg.rootLabelWidth < rootFloorWidth || cfg.rootLabelWidth > rootMaxWidth {
		t.Fatalf("unexpected rootLabelWidth: %d", cfg.rootLabelWidth)
	}
	if cfg.rootLabels[rootA] != "src" || cfg.rootLabels[rootB] != "archive" {
		t.Fatalf("unexpected root labels: %v", cfg.rootLabels)
	}
}

func TestResolveRootsExpandsGlobInDeterministicOrder(t *testing.T) {
	parent := t.TempDir()
	rootB := filepath.Join(parent, "beta")
	rootA := filepath.Join(parent, "alpha")
	for _, root := range []string{rootB, rootA} {
		if err := os.Mkdir(root, 0o755); err != nil {
			t.Fatalf("mkdir root: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(parent, "notes.txt"), []byte("not a root"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	got, err := resolveRoots([]string{filepath.Join(parent, "*")})
	if err != nil {
		t.Fatalf("resolveRoots returned error: %v", err)
	}
	assertRootPaths(t, got, []string{rootA, rootB})
}

func TestResolveRootsIgnoresUnmatchedGlobAlongsideLiteralRoot(t *testing.T) {
	root := t.TempDir()

	got, err := resolveRoots([]string{root, filepath.Join(root, "missing-*")})
	if err != nil {
		t.Fatalf("resolveRoots returned error: %v", err)
	}
	assertRootPaths(t, got, []string{root})
}

func TestResolveRootsRejectsOnlyUnmatchedGlobs(t *testing.T) {
	parent := t.TempDir()

	_, err := resolveRoots([]string{filepath.Join(parent, "missing-*")})
	if err == nil || err.Error() != "at least one root is required" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestResolveRootsRejectsMissingLiteralRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")

	_, err := resolveRoots([]string{root})
	if err == nil || !strings.Contains(err.Error(), "root does not exist") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestResolveRootsRejectsMalformedGlob(t *testing.T) {
	pattern := filepath.Join(t.TempDir(), "[")

	_, err := resolveRoots([]string{pattern})
	if err == nil || !strings.Contains(err.Error(), "invalid root pattern") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestResolveRootsCanonicalizesAndDeduplicatesMatches(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}
	alias := filepath.Join(parent, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	got, err := resolveRoots([]string{root, filepath.Join(parent, "*"), alias})
	if err != nil {
		t.Fatalf("resolveRoots returned error: %v", err)
	}
	assertRootPaths(t, got, []string{root})
}

func TestResolveRootsExpandsHomeBeforeGlob(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	rootA := filepath.Join(home, "projects", "alpha")
	rootB := filepath.Join(home, "projects", "beta")
	for _, root := range []string{rootB, rootA} {
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatalf("mkdir root: %v", err)
		}
	}

	got, err := resolveRoots([]string{"~/projects/*"})
	if err != nil {
		t.Fatalf("resolveRoots returned error: %v", err)
	}
	assertRootPaths(t, got, []string{rootA, rootB})
}

func TestParseConfigExpandsRootEnvGlob(t *testing.T) {
	mainRoot := filepath.Join(t.TempDir(), "git-repos")
	worktreesRoot := t.TempDir()
	rootA := filepath.Join(worktreesRoot, "alpha")
	rootB := filepath.Join(worktreesRoot, "beta")
	for _, root := range []string{mainRoot, rootB, rootA} {
		if err := os.Mkdir(root, 0o755); err != nil {
			t.Fatalf("mkdir root: %v", err)
		}
	}
	t.Setenv(
		"WORKSPACE_LAUNCHER_ROOT",
		mainRoot+string(os.PathListSeparator)+filepath.Join(worktreesRoot, "*"),
	)

	cfg, err := parseConfig(nil)
	if err != nil {
		t.Fatalf("parseConfig returned error: %v", err)
	}
	assertRootPaths(t, cfg.roots, []string{mainRoot, rootA, rootB})
	if defaultCreateRoot(cfg) != mainRoot {
		t.Fatalf("unexpected default create root: got %q want %q", defaultCreateRoot(cfg), mainRoot)
	}
	if cfg.rootLabels[mainRoot] != "git-repos" ||
		cfg.rootLabels[rootA] != "alpha" ||
		cfg.rootLabels[rootB] != "beta" {
		t.Fatalf("unexpected root labels: %v", cfg.rootLabels)
	}
}

func TestParseConfigRefreshesRootGlobOnEveryCall(t *testing.T) {
	parent := t.TempDir()
	rootA := filepath.Join(parent, "alpha")
	if err := os.Mkdir(rootA, 0o755); err != nil {
		t.Fatalf("mkdir rootA: %v", err)
	}
	pattern := filepath.Join(parent, "*")

	first, err := parseConfig([]string{pattern})
	if err != nil {
		t.Fatalf("first parseConfig returned error: %v", err)
	}
	assertRootPaths(t, first.roots, []string{rootA})

	rootB := filepath.Join(parent, "beta")
	if err := os.Mkdir(rootB, 0o755); err != nil {
		t.Fatalf("mkdir rootB: %v", err)
	}
	second, err := parseConfig([]string{pattern})
	if err != nil {
		t.Fatalf("second parseConfig returned error: %v", err)
	}
	assertRootPaths(t, second.roots, []string{rootA, rootB})
}

func assertRootPaths(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("unexpected roots: got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("unexpected roots: got %v want %v", got, want)
		}
	}
}

func TestRenderGitFieldIcons(t *testing.T) {
	for _, tt := range []struct {
		name string
		meta gitMeta
		want string
	}{
		{"repository", gitMeta{present: true}, "  main"},
		{"worktree", gitMeta{present: true, isWorktree: true}, "󰙅  main"},
		{"locked worktree", gitMeta{present: true, isWorktree: true, isLocked: true}, "  main"},
		{"submodule", gitMeta{present: true, isSubmodule: true}, "  main"},
		{"non-git", gitMeta{}, "-"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			field := renderGitFieldStyled(tt.meta, "main", 12, false)
			if strings.TrimSpace(field) != tt.want {
				t.Fatalf("git field = %q, want %q", field, tt.want)
			}
		})
	}
}

func TestRenderFooterRootBadgePadsAndColorsBlock(t *testing.T) {
	field := renderFooterRootBadge(config{
		fzfStyle: fzfStyleFull,
		rootLabels: map[string]string{
			"/tmp/archive": "archive",
			"/tmp/src":     "src",
		},
	}, "/tmp/archive")
	if !strings.Contains(field, cRootBadge) {
		t.Fatalf("expected colored footer badge, got %q", field)
	}
	if !strings.Contains(field, " archive ") {
		t.Fatalf("expected padded footer label, got %q", field)
	}
}

func TestRenderFooterRootBadgePlainOmitsAnsi(t *testing.T) {
	field := renderFooterRootBadge(config{
		fzfStyle: fzfStylePlain,
		rootLabels: map[string]string{
			"/tmp/archive": "archive",
			"/tmp/src":     "src",
		},
	}, "/tmp/archive")
	if strings.Contains(field, "\033[") {
		t.Fatalf("expected plain footer badge without ANSI, got %q", field)
	}
	if field != "  archive  " {
		t.Fatalf("unexpected plain footer badge: %q", field)
	}
}

func TestRenderFooterRootBadgeTruncatesLongLabels(t *testing.T) {
	root := "/tmp/this-root-label-is-definitely-longer-than-thirty-columns"
	field := renderFooterRootBadge(config{
		fzfStyle: fzfStylePlain,
		rootLabels: map[string]string{
			root: "this-root-label-is-definitely-longer-than-thirty-columns",
		},
	}, root)
	if !strings.Contains(field, "...") {
		t.Fatalf("expected truncated footer badge, got %q", field)
	}
	if displayWidth(strings.TrimSpace(field)) != footerRootMaxWidth {
		t.Fatalf("expected truncated badge width %d, got %d", footerRootMaxWidth, displayWidth(strings.TrimSpace(field)))
	}
}

func TestComputeFooterRootWidth(t *testing.T) {
	for _, tt := range []struct {
		name   string
		labels map[string]string
		want   int
	}{
		{"all roots minimum", map[string]string{"/src": "src", "/archive": "archive"}, len(activeRootAllLabel)},
		{"longest label", map[string]string{"/short": "short", "/long": "longer-root-label"}, len("longer-root-label")},
		{"maximum", map[string]string{"/long": strings.Repeat("x", 50)}, footerRootMaxWidth},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := computeFooterRootWidth(tt.labels); got != tt.want {
				t.Fatalf("footer width = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestCreateFooterTextIncludesBadgeAndActions(t *testing.T) {
	text := createFooterText(config{
		fzfStyle: fzfStylePlain,
		roots:    []string{"/tmp/src", "/tmp/archive"},
		rootLabels: map[string]string{
			"/tmp/src":     "src",
			"/tmp/archive": "archive",
		},
	}, "/tmp/archive")
	if !strings.HasPrefix(text, "  archive  ") {
		t.Fatalf("expected footer text to start with root badge, got %q", text)
	}
	if !strings.Contains(text, "Ctrl-R switch root") {
		t.Fatalf("expected footer actions in %q", text)
	}
}

func TestCreateFooterTextCentersShortRootLabels(t *testing.T) {
	text := createFooterText(config{
		fzfStyle: fzfStylePlain,
		roots:    []string{"/tmp/src", "/tmp/archive"},
		rootLabels: map[string]string{
			"/tmp/archive": "archive",
			"/tmp/src":     "src",
		},
	}, "/tmp/src")
	if !strings.HasPrefix(text, "    src   ") {
		t.Fatalf("expected centered short root badge, got %q", text)
	}
}

func TestPickerRootLabelUsesAllLabel(t *testing.T) {
	if got := pickerRootLabel(config{}, activeRootAll); got != activeRootAllLabel {
		t.Fatalf("unexpected all root label: %q", got)
	}
}

func TestBuildCandidatesIncludesBranchTextInGitField(t *testing.T) {
	repo := initTestRepo(t)
	commitAt(t, repo, "1700000300", "base")

	cfg := config{
		showLanguage: false,
		showGit:      true,
		now:          1700000400,
		nameWidth:    24,
	}

	cfg.roots = []string{filepath.Dir(repo)}
	cfg.cols = 80
	cands, err := buildCandidates(cfg)
	if err != nil {
		t.Fatalf("buildCandidates returned error: %v", err)
	}

	if len(cands) != 1 {
		t.Fatalf("candidate count = %d, want 1", len(cands))
	}
	fields := strings.Split(cands[0].display, "\t")
	if len(fields) != 3 {
		t.Fatalf("unexpected field count: got %d want %d", len(fields), 3)
	}
	if !strings.Contains(fields[1], currentBranchName(t, repo)) {
		t.Fatalf("expected merged git field in %q", fields[1])
	}
}

func TestRenderGitFieldTruncatesLongNames(t *testing.T) {
	field := renderGitFieldStyled(gitMeta{present: true}, "feature/this-is-a-very-long-branch-name", 12, true)
	if !strings.Contains(field, "...") {
		t.Fatalf("expected truncated git field, got %q", field)
	}
}

func TestComputeGitColumnWidthUsesObservedContent(t *testing.T) {
	width := computeGitColumnWidth([]repoDetails{
		{git: gitMeta{present: true}, matchText: "a"},
		{git: gitMeta{present: true, isWorktree: true, branchLabel: "feature/demo"}},
	})
	if width != displayWidth("󰙅  feature/demo") {
		t.Fatalf("unexpected git width: got %d want %d", width, displayWidth("󰙅  feature/demo"))
	}
}

func TestComputeGitColumnWidthClampsAtMax(t *testing.T) {
	width := computeGitColumnWidth([]repoDetails{
		{git: gitMeta{present: true, branchLabel: "feature/this-is-a-very-long-branch-name-that-should-be-clamped"}},
	})
	if width != gitMaxWidth {
		t.Fatalf("unexpected clamped width: got %d want %d", width, gitMaxWidth)
	}
}

func TestRenderCandidatesUsesObservedNameWidthBeforeShrinkingMetadata(t *testing.T) {
	cfg := config{
		cols:           120,
		fzfStyle:       fzfStylePlain,
		showLanguage:   true,
		showGit:        true,
		showRoot:       true,
		rootLabelWidth: displayWidth("workspace-launcher"),
		nameWidth:      72,
		now:            1700000400,
	}

	branch := "t3code/fix-branch-name-column-sizing"
	cands := renderCandidates(cfg, []repoDetails{
		{
			child: childDir{
				name:      "t3code-30a56418",
				rootLabel: "workspace-launcher",
			},
			lang:  "Go",
			git:   gitMeta{present: true, isWorktree: true, branchLabel: branch},
			epoch: 1700000300,
		},
		{
			child: childDir{
				name:      "workspace-launcher",
				rootLabel: "git-repos",
			},
			lang:  "Go",
			git:   gitMeta{present: true, branchLabel: "main"},
			epoch: 1700000200,
		},
	})

	fields := strings.Split(cands[0].display, "\t")
	if len(fields) != 5 {
		t.Fatalf("unexpected field count: got %d want %d", len(fields), 5)
	}
	if !strings.Contains(fields[2], branch) {
		t.Fatalf("expected full branch label in git field, got %q", fields[2])
	}
	if strings.Contains(fields[2], "...") {
		t.Fatalf("expected git field without ellipsis, got %q", fields[2])
	}
	if !strings.Contains(fields[3], "Go") {
		t.Fatalf("expected language label to remain visible, got %q", fields[3])
	}
}

func TestApplyLayoutWidthsScenarios(t *testing.T) {
	tests := []struct {
		name string
		cfg  config
		want config
	}{
		{
			name: "shrinks language before workspace",
			cfg: config{
				cols:            76,
				showLanguage:    true,
				showGit:         true,
				langColumnWidth: langWidth,
				gitColumnWidth:  24,
			},
			want: config{
				nameWidth:       nameMinWidth,
				ageColumnWidth:  ageWidth,
				langColumnWidth: 8,
				gitColumnWidth:  24,
			},
		},
		{
			name: "shrinks git after language and age",
			cfg: config{
				cols:            60,
				showLanguage:    true,
				showGit:         true,
				ageColumnWidth:  ageWidth,
				langColumnWidth: langWidth,
				gitColumnWidth:  24,
			},
			want: config{
				nameWidth:       nameMinWidth,
				ageColumnWidth:  ageOneWidth,
				langColumnWidth: langMinWidth,
				gitColumnWidth:  22,
			},
		},
		{
			name: "preserves preferred directory width before shrinking workspace",
			cfg: config{
				cols:            80,
				showLanguage:    true,
				showGit:         true,
				showRoot:        true,
				nameWidth:       24,
				ageColumnWidth:  ageWidth,
				langColumnWidth: langWidth,
				gitColumnWidth:  24,
				rootLabelWidth:  12,
			},
			want: config{
				nameWidth:       24,
				ageColumnWidth:  ageOneWidth,
				langColumnWidth: langMinWidth,
				gitColumnWidth:  19,
				rootLabelWidth:  12,
			},
		},
		{
			name: "shrinks age before workspace in simple layouts",
			cfg: config{
				cols:           32,
				nameWidth:      18,
				ageColumnWidth: ageWidth,
			},
			want: config{
				nameWidth:      18,
				ageColumnWidth: ageOneWidth,
			},
		},
		{
			name: "preserves wider compact age block for triple digit days",
			cfg: config{
				cols:           34,
				nameWidth:      18,
				ageColumnWidth: ageWidth + 2,
			},
			want: config{
				nameWidth:      18,
				ageColumnWidth: ageOneWidth + 2,
			},
		},
		{
			name: "shrinks root label before overflowing rows",
			cfg: config{
				cols:            70,
				showLanguage:    true,
				showGit:         true,
				showRoot:        true,
				ageColumnWidth:  ageWidth,
				langColumnWidth: langWidth,
				gitColumnWidth:  24,
				rootLabelWidth:  40,
			},
			want: config{
				nameWidth:       nameMinWidth,
				ageColumnWidth:  ageOneWidth,
				langColumnWidth: langMinWidth,
				gitColumnWidth:  gitMinWidth,
				rootLabelWidth:  27,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.cfg
			applyLayoutWidths(&cfg)

			if cfg.nameWidth != tt.want.nameWidth {
				t.Fatalf("unexpected name width: got %d want %d", cfg.nameWidth, tt.want.nameWidth)
			}
			if cfg.ageColumnWidth != tt.want.ageColumnWidth {
				t.Fatalf("unexpected age width: got %d want %d", cfg.ageColumnWidth, tt.want.ageColumnWidth)
			}
			if cfg.langColumnWidth != tt.want.langColumnWidth {
				t.Fatalf("unexpected language width: got %d want %d", cfg.langColumnWidth, tt.want.langColumnWidth)
			}
			if cfg.gitColumnWidth != tt.want.gitColumnWidth {
				t.Fatalf("unexpected git width: got %d want %d", cfg.gitColumnWidth, tt.want.gitColumnWidth)
			}
			if cfg.rootLabelWidth != tt.want.rootLabelWidth {
				t.Fatalf("unexpected root width: got %d want %d", cfg.rootLabelWidth, tt.want.rootLabelWidth)
			}

			totalWidth := chromeWidth + cfg.ageColumnWidth + cfg.nameWidth
			if cfg.showLanguage {
				totalWidth += cfg.langColumnWidth + gapWidth
			}
			if cfg.showGit {
				totalWidth += cfg.gitColumnWidth + gapWidth
			}
			if cfg.showRoot {
				totalWidth += cfg.rootLabelWidth + gapWidth
			}
			if totalWidth > cfg.cols {
				t.Fatalf("row overflowed terminal: got %d want <= %d", totalWidth, cfg.cols)
			}
		})
	}
}

func TestComputeNameColumnWidthUsesLongestDirectoryName(t *testing.T) {
	width := computeNameColumnWidth([]repoDetails{
		{child: childDir{name: "short"}},
		{child: childDir{name: "longer-directory-name"}},
	})
	if width != len("longer-directory-name") {
		t.Fatalf("unexpected name width: got %d want %d", width, len("longer-directory-name"))
	}
}

func TestComputeAgeColumnWidth(t *testing.T) {
	now := int64(1_700_000_000)

	tests := []struct {
		name    string
		details []repoDetails
		want    int
	}{
		{
			name: "defaults to base width for double digit days",
			details: []repoDetails{
				{epoch: now - 99*86400},
			},
			want: ageWidth,
		},
		{
			name: "grows for triple digit days",
			details: []repoDetails{
				{epoch: now - 100*86400},
			},
			want: ageWidth + 1,
		},
		{
			name: "grows for four digit days",
			details: []repoDetails{
				{epoch: now - 1000*86400},
			},
			want: ageWidth + 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := computeAgeColumnWidth(now, tt.details); got != tt.want {
				t.Fatalf("unexpected age width: got %d want %d", got, tt.want)
			}
		})
	}
}

func TestRenderLanguageIconOnly(t *testing.T) {
	field := renderLangFieldStyled("Go", langMinWidth, true)
	if !strings.Contains(field, "") || strings.Contains(field, "Go") {
		t.Fatalf("expected icon-only language field, got %q", field)
	}
}

func TestResolveSelectionCreatesWorkspace(t *testing.T) {
	for _, tt := range []struct {
		name                string
		multiRoot, selected bool
		key, active         string
		wantRoot            int
	}{
		{name: "single root"},
		{name: "ctrl-n overrides selection", multiRoot: true, selected: true, key: "ctrl-n", active: "first"},
		{name: "ctrl-n without selection", multiRoot: true, key: "ctrl-n", active: "second", wantRoot: 1},
		{name: "all roots uses first", multiRoot: true, key: "ctrl-n", active: "all"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			roots := []string{t.TempDir()}
			if tt.multiRoot {
				roots = append(roots, t.TempDir())
			}
			result := pickerResult{query: "new-workspace", key: tt.key}
			switch tt.active {
			case "first":
				result.createRoot = roots[0]
			case "second":
				result.createRoot = roots[1]
			case "all":
				result.createRoot = activeRootAll
			}
			if tt.selected {
				result.path = filepath.Join(roots[1], "existing")
			}
			target, err := resolveSelection(config{roots: roots}, result)
			want := filepath.Join(roots[tt.wantRoot], result.query)
			if err != nil || target != want {
				t.Fatalf("resolveSelection = %q, %v; want %q", target, err, want)
			}
			if info, err := os.Stat(target); err != nil || !info.IsDir() {
				t.Fatalf("workspace was not created: %v", err)
			}
		})
	}
}

func TestResolveSelectionErrorsWithoutActiveCreateRootForCtrlN(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	cfg := config{roots: []string{rootA, rootB}}

	_, err := resolveSelection(cfg, pickerResult{query: "new-workspace", key: "ctrl-n"})
	if err == nil {
		t.Fatal("expected resolveSelection to fail without an active create root")
	}
	if !strings.Contains(err.Error(), "no active create root selected") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func makeDir(t testing.TB, dir string, epoch int64, marker string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if marker != "" {
		if err := os.WriteFile(filepath.Join(dir, marker), []byte("x"), 0o644); err != nil {
			t.Fatalf("write marker %s: %v", marker, err)
		}
	}
	setDirTime(t, dir, epoch)
}

func makeGitRepo(t testing.TB, dir string, epoch int64, marker string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.name", "test")
	runGit(t, dir, "config", "user.email", "test@example.com")
	if marker != "" {
		if err := os.WriteFile(filepath.Join(dir, marker), []byte("x"), 0o644); err != nil {
			t.Fatalf("write marker %s: %v", marker, err)
		}
	}
	commitAt(t, dir, fmt.Sprintf("%d", epoch), fmt.Sprintf("commit-%d", epoch))
	setDirTime(t, dir, epoch-100)
}

func initTestRepo(t testing.TB) string {
	t.Helper()
	repo := t.TempDir()
	runGit(t, repo, "init")
	runGit(t, repo, "config", "user.name", "test")
	runGit(t, repo, "config", "user.email", "test@example.com")
	return repo
}

func commitAt(t testing.TB, repo, epoch, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, "f.txt"), []byte(contents), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	runGit(t, repo, "add", ".")
	env := append(os.Environ(),
		"GIT_AUTHOR_DATE="+epoch+" +0000",
		"GIT_COMMITTER_DATE="+epoch+" +0000",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=commit.gpgsign",
		"GIT_CONFIG_VALUE_0=false",
	)
	cmd := exec.Command("git", "-C", repo, "commit", "-q", "-m", contents)
	cmd.Env = env
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit in %s failed: %v\n%s", repo, err, output)
	}
}

func currentBranchName(t testing.TB, repo string) string {
	t.Helper()
	branch := strings.TrimSpace(runGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD"))
	if branch == "" || branch == "HEAD" {
		t.Fatalf("unexpected branch name: %q", branch)
	}
	return branch
}

func setDirTime(t testing.TB, dir string, epoch int64) {
	t.Helper()
	ts := time.Unix(epoch, 0)
	if err := os.Chtimes(dir, ts, ts); err != nil {
		t.Fatalf("chtimes %s: %v", dir, err)
	}
}

func runGit(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=commit.gpgsign",
		"GIT_CONFIG_VALUE_0=false",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, output)
	}
	return string(output)
}

func writeTestScript(t testing.TB, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test-script.sh")
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write test script: %v", err)
	}
	return path
}
