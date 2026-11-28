package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectGitMetaSymbolicBranch(t *testing.T) {
	for _, packed := range []bool{false, true} {
		t.Run(map[bool]string{false: "loose", true: "packed"}[packed], func(t *testing.T) {
			repo := initTestRepo(t)
			commitAt(t, repo, "1700000300", "initial")
			hash := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))
			branch := currentBranchName(t, repo)
			runGit(t, repo, "symbolic-ref", "refs/heads/alias", "refs/heads/"+branch)
			runGit(t, repo, "symbolic-ref", "HEAD", "refs/heads/alias")
			if packed {
				runGit(t, repo, "pack-refs", "--all")
				runGit(t, repo, "repack", "-ad")
				runGit(t, repo, "prune-packed")
			}
			meta := inspectGitMeta(repo, true, true, true, false)
			if meta.headHash != hash || meta.epoch != 1700000300 {
				t.Fatalf("symbolic branch metadata = %+v, want hash %s and epoch 1700000300", meta, hash)
			}
		})
	}
}

func TestResolveHeadHashRejectsSymbolicCycle(t *testing.T) {
	repo := initTestRepo(t)
	gitDir := filepath.Join(repo, ".git")
	for name, target := range map[string]string{"a": "b", "b": "a"} {
		if err := os.WriteFile(filepath.Join(gitDir, "refs", "heads", name), []byte("ref: refs/heads/"+target+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if hash, err := resolveHeadHashFromHead(gitLayout{gitDir: gitDir, commonDir: gitDir}, "ref: refs/heads/a"); err == nil || hash != "" {
		t.Fatalf("symbolic cycle: hash=%q, error=%v", hash, err)
	}
}

func TestInspectGitMetaLinkedWorktreeOfSubmodule(t *testing.T) {
	source := initTestRepo(t)
	const epoch = 1700000300
	commitAt(t, source, "1700000300", "initial")
	superproject := initTestRepo(t)
	runGit(t, superproject, "-c", "protocol.file.allow=always", "submodule", "add", "--", source, "sub")
	submodule := filepath.Join(superproject, "sub")
	worktree := filepath.Join(t.TempDir(), "linked")
	runGit(t, submodule, "worktree", "add", "--detach", worktree)
	runGit(t, submodule, "worktree", "lock", worktree)

	for _, wantRefDetails := range []bool{false, true} {
		meta := inspectGitMeta(worktree, false, wantRefDetails, wantRefDetails, false)
		if !meta.isWorktree || meta.isSubmodule || !meta.isLocked {
			t.Fatalf("linked worktree metadata = %+v, want locked worktree", meta)
		}
		if wantRefDetails && meta.epoch != epoch {
			t.Fatalf("linked worktree epoch = %d, want %d", meta.epoch, epoch)
		}
	}
	if meta := inspectGitMeta(submodule, false, true, true, false); !meta.isSubmodule || meta.isWorktree || meta.isLocked {
		t.Fatalf("submodule metadata = %+v, want submodule", meta)
	}
}
