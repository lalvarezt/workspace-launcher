package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLifecycleRelocationPreservesHistory(t *testing.T) {
	for _, operation := range []string{"rename", "move"} {
		t.Run(operation, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			root, destination := t.TempDir(), t.TempDir()
			target := filepath.Join(root, "workspace")
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(target, "contents"), []byte("keep me"), 0o600); err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(root, "renamed")
			if operation == "move" {
				want = filepath.Join(destination, "workspace")
			}
			if err := updateWorkspaceState(func(state workspaceState) {
				state[target] = workspaceEntry{Pinned: true, LastOpened: 10}
				state[want] = workspaceEntry{LastOpened: 20}
			}); err != nil {
				t.Fatal(err)
			}
			cfg := config{roots: []string{root, destination}}
			var got string
			var err error
			if operation == "rename" {
				got, err = lifecycleRename(cfg, target, "renamed")
			} else {
				got, err = lifecycleMove(cfg, target, destination)
			}
			if err != nil || got != want {
				t.Fatalf("%s = %q, %v, want %q", operation, got, err, want)
			}
			if _, err := os.Lstat(target); !os.IsNotExist(err) {
				t.Fatalf("old workspace still exists: %v", err)
			}
			data, err := os.ReadFile(filepath.Join(want, "contents"))
			if err != nil || string(data) != "keep me" {
				t.Fatalf("workspace contents = %q, %v", data, err)
			}
			state, err := loadWorkspaceState()
			if err != nil {
				t.Fatal(err)
			}
			if _, found := state[target]; found {
				t.Fatal("history retains old workspace path")
			}
			if got := state[want]; got != (workspaceEntry{Pinned: true, LastOpened: 20}) {
				t.Fatalf("relocated history = %+v", got)
			}
		})
	}
}

func TestLifecycleRejectsProtectedTargets(t *testing.T) {
	for _, kind := range []string{"root", "nested root", "ancestor of root", "outside root", "symlink", "linked worktree", "git symlink", "registered worktree", "file"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, "workspace")
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
			cfg := config{roots: []string{root}}
			switch kind {
			case "root":
				target = root
			case "nested root":
				cfg.roots = append(cfg.roots, target)
			case "ancestor of root":
				nested := filepath.Join(target, "nested")
				if err := os.Mkdir(nested, 0o700); err != nil {
					t.Fatal(err)
				}
				cfg.roots = append(cfg.roots, nested)
			case "outside root":
				cfg.roots = []string{t.TempDir()}
			case "symlink":
				link := filepath.Join(root, "link")
				if err := os.Symlink(target, link); err != nil {
					t.Fatal(err)
				}
				target = link
			case "linked worktree":
				if err := os.WriteFile(filepath.Join(target, ".git"), []byte("gitdir: elsewhere"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "git symlink":
				if err := os.Symlink(t.TempDir(), filepath.Join(target, ".git")); err != nil {
					t.Fatal(err)
				}
			case "registered worktree":
				if err := os.MkdirAll(filepath.Join(target, ".git", "worktrees", "linked"), 0o700); err != nil {
					t.Fatal(err)
				}
			case "file":
				target = filepath.Join(root, "file")
				if err := os.WriteFile(target, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := lifecycleRename(cfg, target, "renamed"); err == nil || got != "" {
				t.Fatalf("renamed protected target: %q, %v", got, err)
			}
			if _, err := os.Lstat(target); err != nil {
				t.Fatalf("protected target was changed: %v", err)
			}
		})
	}
}

func TestLifecycleRelocationRejectsExistingDestination(t *testing.T) {
	for _, operation := range []string{"rename", "move"} {
		t.Run(operation, func(t *testing.T) {
			root, destination := t.TempDir(), t.TempDir()
			target := filepath.Join(root, "workspace")
			existing := filepath.Join(root, "renamed")
			if operation == "move" {
				existing = filepath.Join(destination, "workspace")
			}
			for _, path := range []string{target, existing} {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			cfg := config{roots: []string{root, destination}}
			var err error
			if operation == "rename" {
				_, err = lifecycleRename(cfg, target, "renamed")
			} else {
				_, err = lifecycleMove(cfg, target, destination)
			}
			if err == nil || !strings.Contains(err.Error(), "already exists") {
				t.Fatalf("existing destination error = %v", err)
			}
			for _, path := range []string{target, existing} {
				if _, err := os.Stat(path); err != nil {
					t.Fatalf("directory lost: %s: %v", path, err)
				}
			}
		})
	}
}

func TestLifecycleMovePreservesWhitespaceInConfiguredRoot(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "source")
	target := filepath.Join(root, "workspace")
	plain := filepath.Join(base, "destination")
	spaced := plain + " "
	for _, path := range []string{target, plain, spaced} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config{roots: []string{root, plain, spaced}}
	want := filepath.Join(spaced, "workspace")
	if got, err := lifecycleMove(cfg, target, spaced); err != nil || got != want {
		t.Fatalf("move = %q, %v, want %q", got, err, want)
	}
}

func TestLifecycleRejectsNestedWorktrees(t *testing.T) {
	for _, layout := range []string{"main repository", "linked checkout", "bare repository"} {
		for _, operation := range []string{"rename", "move", "delete"} {
			t.Run(layout+"/"+operation, func(t *testing.T) {
				t.Setenv("XDG_STATE_HOME", t.TempDir())
				root, destination := t.TempDir(), t.TempDir()
				target := filepath.Join(root, "group")
				if err := os.Mkdir(target, 0o700); err != nil {
					t.Fatal(err)
				}
				repo := initTestRepo(t)
				commitAt(t, repo, "1700000000", "initial")
				checkout := filepath.Join(t.TempDir(), "checkout")
				switch layout {
				case "main repository":
					nested := filepath.Join(target, "repo")
					if err := os.Rename(repo, nested); err != nil {
						t.Fatal(err)
					}
					repo = nested
				case "bare repository":
					bare := filepath.Join(target, "repo.git")
					runGit(t, root, "clone", "--bare", repo, bare)
					repo = bare
				default:
					checkout = filepath.Join(target, "checkout")
				}
				runGit(t, repo, "worktree", "add", "--detach", checkout)
				// Never invoke the user's trash program if validation regresses.
				bin := t.TempDir()
				if err := os.WriteFile(filepath.Join(bin, "gio"), []byte("#!/bin/sh\nexit 99\n"), 0o700); err != nil {
					t.Fatal(err)
				}
				originalPath := os.Getenv("PATH")
				t.Setenv("PATH", bin)
				cfg := config{roots: []string{root, destination}}
				var err error
				switch operation {
				case "rename":
					_, err = lifecycleRename(cfg, target, "renamed")
				case "move":
					_, err = lifecycleMove(cfg, target, destination)
				case "delete":
					_, err = lifecycleDeleteWithResult(cfg, target)
				}
				if err == nil || strings.Contains(err.Error(), "trash") {
					t.Fatalf("nested worktree was not protected: %v", err)
				}
				t.Setenv("PATH", originalPath)
				runGit(t, repo, "rev-parse", "--verify", "HEAD")
				runGit(t, checkout, "status", "--porcelain")
			})
		}
	}
}

func TestLifecycleRejectsLinkedCheckoutInsideBareRepository(t *testing.T) {
	root := t.TempDir()
	repo := initTestRepo(t)
	commitAt(t, repo, "1700000000", "initial")
	bare := filepath.Join(root, "workspace")
	runGit(t, root, "clone", "--bare", repo, bare)
	checkout := filepath.Join(bare, "nested")
	runGit(t, repo, "worktree", "add", "--detach", checkout)
	if got, err := lifecycleRename(config{roots: []string{root}}, bare, "renamed"); err == nil || got != "" {
		t.Fatalf("renamed a bare repository containing a linked checkout: %q, %v", got, err)
	}
	runGit(t, checkout, "status", "--porcelain")
}

func TestLifecycleRelocatesNestedRepositoryWithSubmodule(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	target := filepath.Join(root, "group")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	repo := initTestRepo(t)
	commitAt(t, repo, "1700000000", "parent")
	nested := filepath.Join(target, "repo")
	if err := os.Rename(repo, nested); err != nil {
		t.Fatal(err)
	}
	submodule := initTestRepo(t)
	commitAt(t, submodule, "1700000000", "child")
	runGit(t, nested, "-c", "protocol.file.allow=always", "submodule", "add", submodule, "child")
	renamed, err := lifecycleRename(config{roots: []string{root}}, target, "renamed")
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, filepath.Join(renamed, "repo"), "status", "--porcelain")
	runGit(t, filepath.Join(renamed, "repo", "child"), "status", "--porcelain")
}

func TestLifecycleRenameReportsHistoryFailureAfterMutation(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	target := filepath.Join(root, "workspace")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	history, err := workspaceStatePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(history), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(history, []byte("invalid JSON"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := lifecycleRename(config{roots: []string{root}}, target, "renamed")
	if got != filepath.Join(root, "renamed") || err == nil || !strings.Contains(err.Error(), "rename succeeded") {
		t.Fatalf("rename with broken history = %q, %v", got, err)
	}
	if _, err := os.Stat(got); err != nil {
		t.Fatalf("renamed directory missing: %v", err)
	}
}

func TestLifecycleDeleteUsesRecoverableTrash(t *testing.T) {
	for _, kind := range []string{"success", "history failure", "trash failure", "no trash command"} {
		t.Run(kind, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			root, trash, bin := t.TempDir(), t.TempDir(), t.TempDir()
			target := filepath.Join(root, "workspace with spaces")
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := updateWorkspaceState(func(state workspaceState) {
				state[target] = workspaceEntry{Pinned: true, LastOpened: 10}
			}); err != nil {
				t.Fatal(err)
			}
			if kind == "history failure" {
				path, err := workspaceStatePath()
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("invalid JSON"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if kind != "no trash command" {
				script := "#!/bin/sh\n[ \"$#\" = 2 ] && [ \"$1\" = trash ] || exit 2\n/bin/mv -- \"$2\" " + shellSingleQuote(trash) + "\n"
				if kind == "trash failure" {
					script = "#!/bin/sh\nprintf '%s' 'trash unavailable' >&2\nexit 1\n"
				}
				if err := os.WriteFile(filepath.Join(bin, "gio"), []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin)
			changed, err := lifecycleDeleteWithResult(config{roots: []string{root}}, target)
			wantChanged := kind == "success" || kind == "history failure"
			if changed != wantChanged || (err == nil) != (kind == "success") {
				t.Fatalf("delete = %v, %v", changed, err)
			}
			if wantChanged {
				if _, err := os.Stat(filepath.Join(trash, filepath.Base(target))); err != nil {
					t.Fatalf("workspace is not recoverable from trash: %v", err)
				}
				if _, err := os.Lstat(target); !os.IsNotExist(err) {
					t.Fatalf("deleted workspace remains at source: %v", err)
				}
			} else if _, err := os.Stat(target); err != nil {
				t.Fatalf("failed deletion changed the workspace: %v", err)
			}
			if kind != "history failure" {
				state, err := loadWorkspaceState()
				if err != nil {
					t.Fatal(err)
				}
				if _, found := state[target]; found == wantChanged {
					t.Fatalf("history entry exists = %v after changed = %v", found, wantChanged)
				}
			}
		})
	}
}
