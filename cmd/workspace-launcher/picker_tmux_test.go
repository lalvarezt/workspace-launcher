package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

type tmuxPicker struct {
	socket  string
	target  string
	root    string
	alpha   string
	tempDir string
}

func newTmuxPicker(t *testing.T, extraRoots ...string) *tmuxPicker {
	t.Helper()
	return newTmuxPickerWithStyle(t, "plain", extraRoots...)
}

func newTmuxPickerWithStyle(t *testing.T, style string, extraRoots ...string) *tmuxPicker {
	t.Helper()
	return newTmuxPickerWithListing(t, style, `{"file_list_command":"ls"}`, extraRoots...)
}

func newTmuxPickerWithListing(t *testing.T, style, configJSON string, extraRoots ...string) *tmuxPicker {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skipf("tmux is unavailable: %v", err)
	}

	fzfPath := os.Getenv("WORKSPACE_LAUNCHER_TEST_FZF")
	if fzfPath == "" {
		var err error
		fzfPath, err = exec.LookPath("fzf")
		if err != nil {
			t.Skipf("fzf is unavailable: %v", err)
		}
	}
	fzfPath, err := exec.LookPath(fzfPath)
	if err != nil {
		t.Fatalf("invalid WORKSPACE_LAUNCHER_TEST_FZF: %v", err)
	}
	fzfPath, err = filepath.Abs(fzfPath)
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	for _, name := range []string{"alpha", "bravo", "charlie"} {
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatalf("create picker fixture %s: %v", name, err)
		}
		// Equal epochs make the launch order deterministic; sortCandidates then
		// puts alpha first by path.
		stamp := time.Unix(1700000000, 0)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatalf("set picker fixture time %s: %v", name, err)
		}
	}

	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate picker package")
	}
	binary := filepath.Join(t.TempDir(), "workspace-launcher")
	build := exec.Command("go", "build", "-o", binary, ".")
	build.Dir = filepath.Dir(sourceFile)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build launcher for tmux test: %v\n%s", err, output)
	}

	session := fmt.Sprintf("workspace-launcher-tmux-%d", time.Now().UnixNano())
	picker := &tmuxPicker{
		target: session,
		root:   root,
		alpha:  filepath.Join(root, "alpha"),
	}
	tempDir, err := os.MkdirTemp("/tmp", "wl-test-")
	if err != nil {
		t.Fatal(err)
	}
	picker.tempDir = tempDir
	picker.socket = filepath.Join(tempDir, "tmux.sock")
	t.Cleanup(func() {
		_, _ = picker.runTmux("kill-server")
		_ = os.RemoveAll(picker.tempDir)
	})
	if _, err := picker.runTmux("new-session", "-d", "-s", session, "-x", "140", "-y", "45", "/bin/sh"); err != nil {
		t.Fatalf("create tmux test session: %v", err)
	}

	configHome := t.TempDir()
	if err := os.MkdirAll(filepath.Join(configHome, appName), 0o700); err != nil {
		t.Fatal(err)
	}
	writeConfigJSON(t, filepath.Join(configHome, appName, "config.json"), configJSON)
	dataHome := t.TempDir()
	command := strings.Join([]string{
		"env",
		"PATH=" + shellQuote(os.Getenv("PATH")),
		"SHELL=" + shellQuote(os.Getenv("SHELL")),
		"FZF_BIN=" + shellQuote(fzfPath),
		"FZF_DEFAULT_OPTS_FILE=" + shellQuote("/dev/null"),
		"FZF_DEFAULT_OPTS=''",
		"HOME=" + shellQuote(configHome),
		"XDG_CONFIG_HOME=" + shellQuote(configHome),
		"XDG_DATA_HOME=" + shellQuote(dataHome),
		"XDG_STATE_HOME=" + shellQuote(t.TempDir()),
		"TMPDIR=" + shellQuote(picker.tempDir),
		shellQuote(binary),
		"--fzf-style", shellQuote(style),
		"--no-git", "--no-language", "--no-dirty", "--jobs", "1",
		shellQuote(root),
	}, " ")
	for _, extraRoot := range extraRoots {
		command += " " + shellQuote(extraRoot)
	}
	picker.sendLiteral(t, command)
	picker.key(t, "Enter")
	picker.waitFor(t, "initial picker", func(screen string) bool {
		return hasAll(screen, "alpha", "bravo", "charlie")
	})
	return picker
}

func TestTmuxActionMenuToggleAndRename(t *testing.T) {
	picker := newTmuxPicker(t)

	picker.key(t, "C-x")
	picker.waitFor(t, "Ctrl-X to leave the browse screen unchanged", func(screen string) bool {
		return browseVisible(screen)
	})

	picker.openActionMenu(t)
	picker.key(t, "Enter")
	picker.waitFor(t, "Enter leaves the file tree unchanged", actionMenuVisible)
	picker.key(t, "M-r")
	screen := picker.waitFor(t, "rename mode with the current name", func(screen string) bool {
		return hasAll(screen, "Rename: alpha", "Enter a new directory name above.") && !strings.Contains(screen, "bravo")
	})
	assertContainsAll(t, screen, "rename instructions and target", "Rename: alpha", picker.alpha)

	picker.key(t, "C-u")
	picker.literal(t, "renamed")
	screen = picker.waitFor(t, "rename input to remain editable without filtering", func(screen string) bool {
		return hasAll(screen, "Rename: renamed", "Enter a new directory name above.")
	})
	assertContainsAll(t, screen, "rename context", "Rename: renamed", picker.alpha)

	picker.key(t, "M-r")
	picker.waitFor(t, "Alt-R to return to the action menu", actionMenuVisible)
	picker.key(t, "M-r")
	picker.waitFor(t, "Alt-R to re-enter rename mode", func(screen string) bool {
		return strings.Contains(screen, "Rename: alpha")
	})
	picker.key(t, "Escape")
	picker.waitFor(t, "Escape from rename to return to the action menu", actionMenuVisible)
	picker.key(t, "Escape")
	picker.waitFor(t, "Escape from the action menu to return to browse", browseVisible)
}

func TestTmuxActionLabelsAndLockedTarget(t *testing.T) {
	for _, style := range []string{"full", "minimal", "plain"} {
		t.Run(style, func(t *testing.T) {
			picker := newTmuxPickerWithStyle(t, style)
			picker.openActionMenu(t)
			picker.key(t, "Down")
			picker.waitFor(t, "locked target section title", func(screen string) bool {
				return actionTargetVisible(screen, picker.alpha)
			})
			for _, mode := range []struct{ key, label string }{{"M-r", "Rename"}, {"M-m", "Move"}, {"M-d", "Delete"}} {
				picker.key(t, mode.key)
				picker.waitFor(t, mode.label+" label and target", func(screen string) bool {
					return !actionMenuVisible(screen) && !strings.Contains(screen, "Enter to open") && actionTargetVisible(screen, picker.alpha) &&
						(style == "plain" || strings.Contains(screen, " "+mode.label+" ") && !strings.Contains(screen, "Search/New"))
				})
				picker.key(t, "Escape")
				picker.waitFor(t, "action menu", actionMenuVisible)
			}
			picker.key(t, "Escape")
			picker.waitFor(t, "restored browse labels", func(screen string) bool {
				return browseVisible(screen) && !strings.Contains(screen, "Target:") &&
					(style == "plain" || hasAll(screen, "Search/New", "Enter to open"))
			})
		})
	}
}

func TestTmuxSlowFileListingCanBeCancelled(t *testing.T) {
	picker := newTmuxPickerWithListing(t, "full", `{"file_list_command":"sleep 30; echo late output"}`)
	picker.openActionMenu(t)
	picker.key(t, "M-r")
	picker.waitFor(t, "rename while listing is still running", func(screen string) bool {
		return strings.Contains(screen, "Rename: alpha")
	})
	picker.key(t, "Escape")
	picker.waitFor(t, "return to menu", actionMenuVisible)
	picker.key(t, "Escape")
	picker.waitFor(t, "browse while listing is still running", func(screen string) bool {
		return hasAll(screen, "Folders (3)", "alpha", "bravo", "charlie")
	})
}

func TestTmuxPickerDoesNotRunUserShell(t *testing.T) {
	userShell := filepath.Join(t.TempDir(), "user-shell")
	if err := os.WriteFile(userShell, []byte("#!/bin/sh\nexit 91\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", userShell)
	picker := newTmuxPicker(t)
	picker.openActionMenu(t)
	picker.key(t, "M-r")
	picker.waitFor(t, "rename without starting the user's shell", func(screen string) bool {
		return strings.Contains(screen, "Rename: alpha")
	})
}

func TestTmuxActionMenuShowsWorkspaceFiles(t *testing.T) {
	destination := t.TempDir()
	picker := newTmuxPickerWithStyle(t, "full", destination)
	target := filepath.Join(picker.root, "bravo")
	if err := os.MkdirAll(filepath.Join(target, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"README.md", "src/main.go"} {
		if err := os.WriteFile(filepath.Join(target, name), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	picker.literal(t, "br")
	picker.waitFor(t, "filtered workspace", func(screen string) bool {
		return hasAll(screen, "Folders (1)", "bravo")
	})
	picker.openActionMenu(t)
	picker.waitFor(t, "file tree replaces workspace rows", func(screen string) bool {
		return actionMenuVisible(screen) && actionTargetVisible(screen, target) &&
			hasAll(screen, "src", "README.md") &&
			!strings.Contains(screen, "Folders") && !strings.Contains(screen, "charlie") && !strings.Contains(screen, "Rename    Alt-R")
	})
	picker.key(t, "Down")
	picker.key(t, "Enter")
	picker.waitFor(t, "Enter does not act on a file", actionMenuVisible)
	picker.key(t, "M-m")
	picker.waitFor(t, "move shortcut from file tree", func(screen string) bool {
		return hasAll(screen, "Destinations (1)", destination, target)
	})
	picker.key(t, "Escape")
	picker.waitFor(t, "file tree after move", func(screen string) bool {
		return actionMenuVisible(screen) && hasAll(screen, "src", "README.md")
	})
	picker.key(t, "M-d")
	picker.waitFor(t, "delete shortcut from file tree", func(screen string) bool {
		return hasAll(screen, target, "Delete selected workspace?", "recoverable trash")
	})
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("choosing delete removed workspace without confirmation: %v", err)
	}
	picker.key(t, "Escape")
	picker.waitFor(t, "file tree after delete", actionMenuVisible)
	picker.key(t, "M-r")
	picker.waitFor(t, "rename keeps the workspace target", func(screen string) bool {
		return hasAll(screen, target, "Rename: bravo", "Enter a new directory name above.")
	})
	picker.key(t, "Escape")
	picker.waitFor(t, "actions after rename", actionMenuVisible)
	picker.key(t, "Escape")
	picker.waitFor(t, "original filtered workspace restored", func(screen string) bool {
		return browseVisible(screen) && hasAll(screen, "Folders (1)", "bravo") && !strings.Contains(screen, "charlie")
	})
}

func TestTmuxMoveMode(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "destination root")
	if err := os.Mkdir(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	picker := newTmuxPickerWithStyle(t, "full", destination)
	picker.literal(t, "br")
	picker.waitFor(t, "filtered browse results", func(screen string) bool {
		return strings.Contains(screen, "bravo") && !strings.Contains(screen, "charlie")
	})
	picker.openActionMenu(t)

	picker.key(t, "M-m")
	picker.waitFor(t, "searchable destination list", func(screen string) bool {
		return hasAll(screen, "Destinations (1)", destination, filepath.Join(picker.root, "bravo")) && !strings.Contains(screen, "charlie")
	})
	picker.literal(t, "no matching destination")
	picker.waitFor(t, "empty destination search", func(screen string) bool {
		return strings.Contains(screen, "Destinations (0)")
	})
	picker.key(t, "Enter")
	picker.key(t, "C-u")
	picker.literal(t, "destination")
	picker.waitFor(t, "destination search after empty Enter", func(screen string) bool {
		return hasAll(screen, "Destinations (1)", "Move: destination", destination)
	})

	picker.key(t, "M-m")
	picker.waitFor(t, "restored file tree", func(screen string) bool {
		return actionMenuVisible(screen) && actionTargetVisible(screen, filepath.Join(picker.root, "bravo")) && !strings.Contains(screen, destination)
	})
	picker.key(t, "M-m")
	picker.waitFor(t, "move mode re-entry", func(screen string) bool {
		return hasAll(screen, "Destinations (1)", destination) && !strings.Contains(screen, "Move: destination")
	})
	picker.key(t, "Escape")
	picker.waitFor(t, "Escape from move to return to the action menu", actionMenuVisible)
	picker.key(t, "Escape")
	picker.waitFor(t, "restored browse query", func(screen string) bool {
		return browseVisible(screen) && hasAll(screen, "Folders (1)", "bravo") && !strings.Contains(screen, "charlie")
	})
	if _, err := os.Stat(filepath.Join(picker.root, "bravo")); err != nil {
		t.Fatalf("cancelled move changed source: %v", err)
	}
}

func TestTmuxMoveWithoutDestinations(t *testing.T) {
	picker := newTmuxPicker(t)
	picker.openActionMenu(t)
	picker.key(t, "M-m")
	picker.waitFor(t, "no available roots", func(screen string) bool {
		return strings.Contains(screen, "Move: no other configured roots | Esc back")
	})
	picker.key(t, "Enter")
	picker.key(t, "Escape")
	picker.waitFor(t, "empty move returns to menu", actionMenuVisible)
}

func TestTmuxMoveRestoresSelection(t *testing.T) {
	picker := newTmuxPicker(t, t.TempDir())
	picker.key(t, "Down")
	picker.openActionMenu(t)
	picker.waitFor(t, "bravo selected", func(screen string) bool {
		return actionTargetVisible(screen, filepath.Join(picker.root, "bravo"))
	})
	picker.key(t, "M-m")
	picker.waitFor(t, "move destinations", func(screen string) bool {
		return strings.Contains(screen, "Move: type to filter roots")
	})
	picker.key(t, "Escape")
	picker.waitFor(t, "returned to actions", actionMenuVisible)
	picker.key(t, "Escape")
	picker.waitFor(t, "returned to browse", browseVisible)
	picker.openActionMenu(t)
	picker.waitFor(t, "restored bravo selection", func(screen string) bool {
		return actionTargetVisible(screen, filepath.Join(picker.root, "bravo"))
	})
}

func TestTmuxMoveRetry(t *testing.T) {
	conflict := t.TempDir()
	destination := filepath.Join(t.TempDir(), "team's + (projects)")
	if err := os.Mkdir(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(conflict, "alpha"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	picker := newTmuxPicker(t, conflict, destination)
	picker.openActionMenu(t)
	picker.key(t, "M-m")
	picker.waitFor(t, "destination choices", func(screen string) bool {
		return hasAll(screen, "Move:", conflict, destination)
	})
	picker.key(t, "Enter")
	picker.waitFor(t, "move collision", func(screen string) bool {
		return strings.Contains(screen, "already exists")
	})
	picker.key(t, "Down")
	picker.key(t, "Enter")
	picker.waitFor(t, "move retry succeeded", func(screen string) bool {
		_, err := os.Stat(filepath.Join(destination, "alpha"))
		return browseVisible(screen) && strings.Contains(screen, "Moved workspace") && err == nil
	})
	if _, err := os.Stat(filepath.Join(destination, "alpha")); err != nil {
		t.Fatalf("selected destination was not used: %v", err)
	}
	if contents, err := os.ReadFile(filepath.Join(conflict, "alpha")); err != nil || string(contents) != "keep" {
		t.Fatalf("move changed conflicting file: %q, %v", contents, err)
	}
}

func TestTmuxDeleteMode(t *testing.T) {
	picker := newTmuxPicker(t)
	picker.openActionMenu(t)

	picker.key(t, "M-d")
	picker.waitFor(t, "delete mode", func(screen string) bool {
		return hasAll(screen, picker.alpha, "Delete selected workspace? Ctrl-Y confirm | Esc back")
	})

	picker.key(t, "M-d")
	picker.waitFor(t, "Alt-D to return to the action menu", actionMenuVisible)
	picker.key(t, "M-d")
	picker.waitFor(t, "Alt-D to re-enter delete mode", func(screen string) bool {
		return hasAll(screen, picker.alpha, "Delete selected workspace? Ctrl-Y confirm | Esc back")
	})
	picker.key(t, "Escape")
	picker.waitFor(t, "Escape from delete to return to the action menu", actionMenuVisible)
	picker.key(t, "Escape")
	picker.waitFor(t, "Escape from the action menu to return to browse", browseVisible)
}

func TestTmuxAltXRepeatedMenuToggle(t *testing.T) {
	picker := newTmuxPicker(t)

	picker.key(t, "M-x")
	picker.waitFor(t, "Alt-X to open the action menu", actionMenuVisible)
	picker.key(t, "M-x")
	picker.waitFor(t, "Alt-X to close the action menu", browseVisible)
	picker.key(t, "M-x")
	picker.waitFor(t, "Alt-X to re-enter the action menu", actionMenuVisible)
	picker.key(t, "M-x")
	picker.waitFor(t, "Alt-X to close the action menu again", browseVisible)
}

func TestTmuxRenameSubmission(t *testing.T) {
	picker := newTmuxPicker(t)
	picker.openActionMenu(t)
	picker.key(t, "M-r")
	picker.waitFor(t, "rename input", func(screen string) bool {
		return strings.Contains(screen, "Rename: alpha")
	})
	picker.key(t, "C-u")
	picker.literal(t, "bravo")
	picker.key(t, "Enter")
	picker.waitFor(t, "existing destination error with editable rename input", func(screen string) bool {
		return hasAll(screen, "already exists", "Rename: bravo")
	})
	picker.key(t, "C-u")
	picker.literal(t, "renamed workspace")
	picker.key(t, "Enter")
	picker.waitFor(t, "renamed workspace in browse results", func(screen string) bool {
		return browseVisible(screen) && hasAll(screen, "Renamed workspace", "renamed workspace", "bravo", "charlie")
	})
	if _, err := os.Stat(filepath.Join(picker.root, "renamed workspace")); err != nil {
		t.Fatalf("rename did not create destination: %v", err)
	}
	if _, err := os.Lstat(picker.alpha); !os.IsNotExist(err) {
		t.Fatalf("rename retained source directory: %v", err)
	}
}

func TestTmuxMoveSubmission(t *testing.T) {
	destination := t.TempDir()
	picker := newTmuxPicker(t, destination)
	picker.openActionMenu(t)
	picker.key(t, "M-m")
	picker.waitFor(t, "move input", func(screen string) bool {
		return hasAll(screen, "Move:", destination, picker.alpha)
	})
	picker.key(t, "Enter")
	picker.waitFor(t, "moved workspace in browse results", func(screen string) bool {
		return browseVisible(screen) && hasAll(screen, "Moved workspace", "alpha", "bravo", "charlie")
	})
	if _, err := os.Stat(filepath.Join(destination, "alpha")); err != nil {
		t.Fatalf("move did not create destination: %v", err)
	}
	if _, err := os.Lstat(picker.alpha); !os.IsNotExist(err) {
		t.Fatalf("move retained source directory: %v", err)
	}
}

func TestTmuxDeleteSubmission(t *testing.T) {
	bin, trash := t.TempDir(), t.TempDir()
	script := "#!/bin/sh\n[ \"$#\" = 2 ] && [ \"$1\" = trash ] || exit 2\nsleep 0.3\n/bin/mv -- \"$2\" " + shellQuote(trash) + "\n"
	if err := os.WriteFile(filepath.Join(bin, "gio"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	picker := newTmuxPicker(t)
	picker.openActionMenu(t)
	picker.key(t, "M-d")
	picker.waitFor(t, "delete confirmation", func(screen string) bool {
		return hasAll(screen, picker.alpha, "Delete selected workspace?")
	})
	picker.key(t, "Enter")
	if _, err := os.Stat(picker.alpha); err != nil {
		t.Fatalf("Enter deleted workspace without confirmation: %v", err)
	}
	picker.key(t, "C-y")
	picker.waitFor(t, "deletion progress", func(screen string) bool {
		return strings.Contains(screen, "Moving workspace to trash...")
	})
	picker.waitFor(t, "deleted workspace removed from browse results", func(screen string) bool {
		return browseVisible(screen) && hasAll(screen, "Deleted workspace", "bravo", "charlie") && !strings.Contains(screen, "alpha")
	})
	if _, err := os.Stat(filepath.Join(trash, "alpha")); err != nil {
		t.Fatalf("deleted workspace is not recoverable: %v", err)
	}
	for _, name := range []string{"bravo", "charlie"} {
		picker.openActionMenu(t)
		picker.key(t, "M-d")
		picker.waitFor(t, "delete confirmation for "+name, func(screen string) bool {
			return hasAll(screen, filepath.Join(picker.root, name), "Delete selected workspace?")
		})
		picker.key(t, "C-y")
		picker.waitFor(t, name+" removed from browse results", func(screen string) bool {
			return browseVisible(screen) && strings.Contains(screen, "Deleted workspace") && !strings.Contains(screen, name)
		})
		if _, err := os.Stat(filepath.Join(trash, name)); err != nil {
			t.Fatalf("%s is not recoverable: %v", name, err)
		}
	}
	entries, err := os.ReadDir(picker.root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("root after deleting all workspaces: %d entries, %v", len(entries), err)
	}
}

func TestTmuxRefreshCompletesWithoutDirtyChecks(t *testing.T) {
	picker := newTmuxPicker(t)
	if err := os.Mkdir(filepath.Join(picker.root, "new workspace"), 0o700); err != nil {
		t.Fatal(err)
	}
	picker.key(t, "F5")
	picker.waitFor(t, "refreshed results and completion footer", func(screen string) bool {
		return browseVisible(screen) && strings.Contains(screen, "new workspace") && !strings.Contains(screen, "Refreshing workspaces")
	})
}

func TestTmuxCreateErrorsCanBeCorrected(t *testing.T) {
	picker := newTmuxPicker(t)
	picker.key(t, "C-n")
	picker.waitFor(t, "empty create query stays in picker", func(screen string) bool {
		return hasAll(screen, "Create failed: empty query", "alpha", "bravo", "charlie")
	})
	picker.literal(t, "bad/name")
	picker.waitFor(t, "invalid name has no workspace matches", func(screen string) bool {
		return hasAll(screen, "bad/name", "Folders (0)")
	})
	picker.key(t, "Enter")
	picker.waitFor(t, "invalid name stays editable", func(screen string) bool {
		return hasAll(screen, "bad/name", "Create failed: new directory name cannot contain")
	})
	if err := os.WriteFile(filepath.Join(picker.root, "blocked"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	picker.key(t, "C-u")
	picker.literal(t, "blocked")
	picker.key(t, "C-n")
	picker.waitFor(t, "filesystem error stays editable", func(screen string) bool {
		return hasAll(screen, "Create failed:", "blocked", "not a directory")
	})
	picker.key(t, "C-u")
	picker.literal(t, "created workspace")
	picker.key(t, "Enter")
	target := filepath.Join(picker.root, "created workspace")
	picker.waitFor(t, "corrected create exits with destination", func(screen string) bool {
		_, err := os.Stat(target)
		return err == nil && strings.Contains(screen, target) && !strings.Contains(screen, "Create failed:")
	})
	contents, err := os.ReadFile(filepath.Join(picker.root, "blocked"))
	if err != nil || string(contents) != "keep" {
		t.Fatalf("creation changed existing file: %q, %v", contents, err)
	}
}

func TestTmuxCreateInActiveRoot(t *testing.T) {
	destination := t.TempDir()
	picker := newTmuxPicker(t, destination)
	// All roots -> fixture root -> destination.
	picker.key(t, "C-r")
	picker.waitFor(t, "fixture root", func(screen string) bool {
		return strings.Contains(screen, "alpha") && !strings.Contains(screen, "All roots")
	})
	picker.key(t, "C-r")
	picker.waitFor(t, "empty destination root", func(screen string) bool {
		return !strings.Contains(screen, "alpha") && strings.Contains(screen, "Ctrl-R switch root")
	})
	picker.literal(t, "new workspace")
	picker.key(t, "C-n")
	target := filepath.Join(destination, "new workspace")
	picker.waitFor(t, "created in selected root", func(screen string) bool {
		_, err := os.Stat(target)
		return err == nil && strings.Contains(screen, target)
	})
	if _, err := os.Stat(filepath.Join(picker.root, "new workspace")); !os.IsNotExist(err) {
		t.Fatalf("created in wrong root: %v", err)
	}
}

func TestTmuxResizeReflowsColumns(t *testing.T) {
	picker := newTmuxPickerWithStyle(t, "full")
	picker.key(t, "Down")
	age := regexp.MustCompile(`\d+d\s+\d+h\s+\d+m`)
	ageColumn := func(screen string) int {
		for _, line := range strings.Split(screen, "\n") {
			if strings.Contains(line, "alpha") {
				if match := age.FindStringIndex(line); match != nil {
					return displayWidth(line[:match[0]])
				}
			}
		}
		return -1
	}
	initial := ageColumn(picker.capture(t))
	if initial < 0 {
		t.Fatal("missing initial age column")
	}
	for _, cols := range []int{130, 180, 140} {
		if _, err := picker.runTmux("resize-window", "-t", picker.target, "-x", fmt.Sprint(cols), "-y", "45"); err != nil {
			t.Fatal(err)
		}
		picker.waitFor(t, fmt.Sprintf("age column reflow at %d columns", cols), func(screen string) bool {
			return ageColumn(screen) == initial+cols-140 && browseVisible(screen)
		})
	}
	picker.openActionMenu(t)
	picker.waitFor(t, "selected workspace survives resizing", func(screen string) bool {
		return actionTargetVisible(screen, filepath.Join(picker.root, "bravo"))
	})
}

func TestTmuxResizePreservesAction(t *testing.T) {
	picker := newTmuxPickerWithStyle(t, "full", t.TempDir())
	picker.literal(t, "br")
	picker.waitFor(t, "filtered workspace", func(screen string) bool {
		return hasAll(screen, "Folders (1)", "bravo")
	})
	picker.openActionMenu(t)
	picker.key(t, "M-r")
	picker.waitFor(t, "rename action", func(screen string) bool {
		return strings.Contains(screen, "Rename: bravo")
	})
	picker.key(t, "C-u")
	picker.literal(t, "new name")
	if _, err := picker.runTmux("resize-window", "-t", picker.target, "-x", "130", "-y", "45"); err != nil {
		t.Fatal(err)
	}
	picker.waitFor(t, "rename input after resize", func(screen string) bool {
		return hasAll(screen, "Rename: new name", filepath.Join(picker.root, "bravo"))
	})
	picker.key(t, "Escape")
	picker.waitFor(t, "action menu after resize", actionMenuVisible)
	picker.key(t, "Escape")
	picker.waitFor(t, "browse query restored after resize", func(screen string) bool {
		return browseVisible(screen) && hasAll(screen, "Folders (1)", "bravo") && !strings.Contains(screen, "charlie")
	})
	if _, err := os.Stat(filepath.Join(picker.root, "bravo")); err != nil {
		t.Fatalf("resizing changed workspace: %v", err)
	}
}

func TestTmuxClosingActionsReloadsDeferredRows(t *testing.T) {
	picker := newTmuxPicker(t)
	picker.openActionMenu(t)
	files, err := filepath.Glob(filepath.Join(picker.tempDir, "workspace-launcher-fzf-*", "candidates"))
	if err != nil || len(files) != 1 {
		t.Fatalf("candidate file: %v, %v", files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(string(data), "\n")
	fields := strings.Split(rows[0], "\t")
	if len(fields) < 5 {
		t.Fatalf("invalid candidate row: %q", rows[0])
	}
	// Deferred status flushes update this file while keeping modal rows frozen.
	fields[4] = strings.Replace(fields[4], "alpha", "updated alpha", 1)
	rows[0] = strings.Join(fields, "\t")
	if err := os.WriteFile(files[0], []byte(strings.Join(rows, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	picker.key(t, "Escape")
	picker.waitFor(t, "deferred rows after closing actions", func(screen string) bool {
		return browseVisible(screen) && strings.Contains(screen, "updated alpha")
	})
}

func (p *tmuxPicker) openActionMenu(t *testing.T) {
	t.Helper()
	p.key(t, "M-x")
	p.waitFor(t, "action menu", actionMenuVisible)
}

func (p *tmuxPicker) key(t *testing.T, key string) {
	t.Helper()
	if _, err := p.runTmux("send-keys", "-t", p.target, key); err != nil {
		t.Fatalf("send tmux key %s: %v", key, err)
	}
}

func (p *tmuxPicker) literal(t *testing.T, value string) {
	t.Helper()
	if _, err := p.runTmux("send-keys", "-t", p.target, "-l", value); err != nil {
		t.Fatalf("send tmux text %q: %v", value, err)
	}
}

func (p *tmuxPicker) sendLiteral(t *testing.T, value string) {
	t.Helper()
	if _, err := p.runTmux("send-keys", "-t", p.target, "-l", value); err != nil {
		t.Fatalf("send tmux command: %v", err)
	}
}

func (p *tmuxPicker) waitFor(t *testing.T, description string, predicate func(string) bool) string {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	screen := ""
	for time.Now().Before(deadline) {
		screen = p.capture(t)
		if predicate(screen) {
			return screen
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s\n--- tmux screen ---\n%s\n--- end screen ---", description, screen)
	return screen
}

func (p *tmuxPicker) capture(t *testing.T) string {
	t.Helper()
	output, err := p.runTmux("capture-pane", "-p", "-J", "-t", p.target)
	if err != nil {
		t.Fatalf("capture tmux pane: %v", err)
	}
	return output
}

func browseVisible(screen string) bool {
	if actionMenuVisible(screen) || strings.Contains(screen, "Rename:") || strings.Contains(screen, "Move:") || strings.Contains(screen, "Delete ") {
		return false
	}
	return strings.Contains(screen, "Alt-X actions") || strings.HasPrefix(screen, "> ") || strings.Contains(screen, "\n> ")
}

func actionMenuVisible(screen string) bool {
	return strings.Contains(screen, "Actions: Alt-R rename | Alt-M move | Alt-D delete | Up/Down scroll files | Esc back")
}

func actionTargetVisible(screen, target string) bool {
	return strings.Contains(screen, target) && !strings.Contains(screen, "Target:")
}

func hasAll(screen string, values ...string) bool {
	for _, value := range values {
		if !strings.Contains(screen, value) {
			return false
		}
	}
	return true
}

func assertContainsAll(t *testing.T, screen, description string, values ...string) {
	t.Helper()
	for _, value := range values {
		if !strings.Contains(screen, value) {
			t.Fatalf("%s missing %q\n--- tmux screen ---\n%s\n--- end screen ---", description, value, screen)
		}
	}
}

func (p *tmuxPicker) runTmux(args ...string) (string, error) {
	command := exec.Command("tmux", append([]string{"-S", p.socket, "-f", "/dev/null"}, args...)...)
	command.Env = append(os.Environ(), "SHELL=/bin/sh", "ENV=/dev/null", "BASH_ENV=/dev/null", "TMUX=")
	output, err := command.CombinedOutput()
	return string(output), err
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}
