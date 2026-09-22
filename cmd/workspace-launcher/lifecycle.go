package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	actionModeBrowse = "browse"
	actionModeMenu   = "menu"
	actionModeRename = "rename"
	actionModeMove   = "move"
	actionModeDelete = "delete"
	actionModeBusy   = "busy"
)

func pickerActionPath(state pickerState, name string) string {
	if state.dir == "" {
		return ""
	}
	return filepath.Join(state.dir, name)
}

func pickerFooterAction(state pickerState) string {
	return "transform-footer(cat " + shellSingleQuote(pickerActionPath(state, "browse-footer")) + ")"
}

func pickerModalFooterAction(state pickerState) string {
	return "transform-footer(cat " + shellSingleQuote(state.footerFile) + ")"
}

func lifecycleActionMenuFooter() string {
	return "Actions: Alt-R rename | Alt-M move | Alt-D delete | Up/Down scroll files | Esc back"
}

func lifecycleRenameFooter() string {
	return "Rename: type a new name | Enter apply | Esc back"
}

func lifecycleMoveFooter() string {
	return "Move: type to filter roots | Up/Down select | Enter move | Esc back"
}

func lifecycleDeleteFooter() string {
	return "Delete selected workspace? Ctrl-Y confirm | Esc back"
}

func lifecycleErrorFooter(message string) string {
	return fmt.Sprintf("%s | Alt-X actions | Esc quit", message)
}

func lifecycleIsWithin(parent, path string) bool {
	parent = filepath.Clean(parent)
	path = filepath.Clean(path)
	return path == parent || strings.HasPrefix(path, parent+string(os.PathSeparator))
}

func lifecycleRootForTarget(cfg config, target string) (string, error) {
	cleanTarget, err := filepath.Abs(filepath.Clean(target))
	if err != nil {
		return "", err
	}
	protectedRoots := make([]string, 0, len(cfg.roots))
	for _, root := range cfg.roots {
		cleanRoot, rootErr := filepath.EvalSymlinks(root)
		if rootErr == nil {
			cleanRoot, rootErr = filepath.Abs(cleanRoot)
		} else {
			cleanRoot, rootErr = filepath.Abs(filepath.Clean(root))
		}
		if rootErr != nil {
			continue
		}
		protectedRoots = append(protectedRoots, filepath.Clean(cleanRoot))
	}
	// Check every configured root before looking for the containing parent. A
	// nested root is still protected even when it is also a child of another
	// configured root. Ancestors of configured roots are protected as well,
	// because mutating one would invalidate the nested root.
	for _, cleanRoot := range protectedRoots {
		if cleanTarget == cleanRoot {
			return "", errors.New("cannot mutate a configured root directory")
		}
		if lifecycleIsWithin(cleanTarget, cleanRoot) {
			return "", errors.New("cannot mutate a workspace containing a configured root")
		}
	}
	for _, cleanRoot := range protectedRoots {
		if filepath.Dir(cleanTarget) == cleanRoot {
			return cleanRoot, nil
		}
	}
	return "", errors.New("workspace is outside the configured roots")
}

func validateLifecycleTarget(cfg config, target string) (string, error) {
	if strings.TrimSpace(target) == "" {
		return "", errors.New("no workspace selected")
	}
	target, err := filepath.Abs(filepath.Clean(target))
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(target)
	if err != nil {
		return "", fmt.Errorf("inspect workspace %s: %w", target, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("symlink workspaces cannot be mutated")
	}
	if !info.IsDir() {
		return "", errors.New("selected workspace is not a directory")
	}
	resolvedTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", fmt.Errorf("resolve workspace %s: %w", target, err)
	}
	target, err = filepath.Abs(resolvedTarget)
	if err != nil {
		return "", err
	}
	if _, err := lifecycleRootForTarget(cfg, target); err != nil {
		return "", err
	}
	if err := validateLifecycleGitTree(target); err != nil {
		return "", err
	}
	return target, nil
}

func validateLifecycleGitTree(target string) error {
	return filepath.WalkDir(target, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("inspect workspace contents: %w", err)
		}
		// Bare repositories have no .git entry. HEAD sorts before the object
		// database, so recognizing it also avoids walking every Git object.
		if entry.Name() == "HEAD" && entry.Type().IsRegular() {
			gitDir := filepath.Dir(path)
			for _, name := range []string{"objects", "refs"} {
				info, err := os.Stat(filepath.Join(gitDir, name))
				if errors.Is(err, os.ErrNotExist) {
					return nil
				}
				if err != nil {
					return fmt.Errorf("inspect bare Git directory: %w", err)
				}
				if !info.IsDir() {
					return nil
				}
			}
			if err := validateLifecycleGitWorktrees(gitDir); err != nil {
				return err
			}
			return filepath.SkipDir
		}
		if entry.Name() != ".git" {
			return nil
		}
		gitDir := path
		if !entry.IsDir() {
			if filepath.Dir(path) == target || !entry.Type().IsRegular() {
				return errors.New("linked Git worktrees, submodules, and symlink Git directories cannot be mutated")
			}
			// A nested submodule can move with its parent when its relative Git
			// directory remains inside the selected workspace.
			data, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("read Git directory reference: %w", err)
			}
			reference, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
			if !ok || reference == "" || filepath.IsAbs(reference) {
				return errors.New("workspace contains a Git directory reference that cannot be relocated")
			}
			gitDir, err = filepath.EvalSymlinks(filepath.Join(filepath.Dir(path), reference))
			if err != nil {
				return fmt.Errorf("resolve Git directory reference: %w", err)
			}
			if !lifecycleIsWithin(target, gitDir) {
				return errors.New("workspace contains an external Git directory reference")
			}
			if _, err := os.Lstat(filepath.Join(gitDir, "commondir")); !errors.Is(err, os.ErrNotExist) {
				return errors.New("linked Git worktrees cannot be mutated")
			}
		}
		if err := validateLifecycleGitWorktrees(gitDir); err != nil {
			return err
		}
		if entry.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
}

func validateLifecycleGitWorktrees(gitDir string) error {
	entries, err := os.ReadDir(filepath.Join(gitDir, "worktrees"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect Git worktree registrations: %w", err)
	}
	if len(entries) > 0 {
		return errors.New("git repositories with linked worktrees cannot be mutated")
	}
	return nil
}

func lifecycleRename(cfg config, target, name string) (string, error) {
	target, err := validateLifecycleTarget(cfg, target)
	if err != nil {
		return "", err
	}
	if err := validateNewName(name); err != nil {
		return "", err
	}
	newPath := filepath.Join(filepath.Dir(target), name)
	if filepath.Clean(newPath) == filepath.Clean(target) {
		return "", errors.New("new name is unchanged")
	}
	if _, err := os.Lstat(newPath); err == nil {
		return "", fmt.Errorf("destination already exists: %s", newPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect rename destination: %w", err)
	}
	if err := os.Rename(target, newPath); err != nil {
		return "", fmt.Errorf("rename workspace: %w", err)
	}
	if err := updateWorkspaceIdentity(target, newPath); err != nil {
		return newPath, fmt.Errorf("rename succeeded but history update failed: %w", err)
	}
	return newPath, nil
}

func lifecycleDestination(cfg config, input string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", errors.New("empty move destination")
	}
	input = expandHome(input)
	if !filepath.IsAbs(input) {
		base := cfg.cwd
		if base == "" {
			var err error
			base, err = os.Getwd()
			if err != nil {
				return "", err
			}
		}
		input = filepath.Join(base, input)
	}
	input, err := filepath.Abs(filepath.Clean(input))
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(input)
	if err != nil {
		return "", fmt.Errorf("inspect move destination: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("symlink move destinations are not supported")
	}
	if !info.IsDir() {
		return "", errors.New("move destination is not a directory")
	}
	resolved, err := filepath.EvalSymlinks(input)
	if err != nil {
		return "", fmt.Errorf("resolve move destination: %w", err)
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return "", err
	}
	for _, root := range cfg.roots {
		resolvedRoot, rootErr := filepath.EvalSymlinks(root)
		if rootErr != nil {
			continue
		}
		resolvedRoot, rootErr = filepath.Abs(resolvedRoot)
		if rootErr == nil && resolvedRoot == resolved {
			return resolved, nil
		}
	}
	return "", errors.New("move destination must be a configured root")
}

func lifecycleMove(cfg config, target, destination string) (string, error) {
	target, err := validateLifecycleTarget(cfg, target)
	if err != nil {
		return "", err
	}
	destination, err = lifecycleDestination(cfg, destination)
	if err != nil {
		return "", err
	}
	if lifecycleIsWithin(target, destination) {
		return "", errors.New("cannot move a workspace into itself")
	}
	if filepath.Dir(target) == destination {
		return "", errors.New("workspace is already in that root")
	}
	newPath := filepath.Join(destination, filepath.Base(target))
	if _, err := os.Lstat(newPath); err == nil {
		return "", fmt.Errorf("destination already exists: %s", newPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect move destination: %w", err)
	}
	if err := os.Rename(target, newPath); err != nil {
		return "", fmt.Errorf("move workspace: %w", err)
	}
	if err := updateWorkspaceIdentity(target, newPath); err != nil {
		return newPath, fmt.Errorf("move succeeded but history update failed: %w", err)
	}
	return newPath, nil
}

func lifecycleDeleteWithResult(cfg config, target string) (bool, error) {
	target, err := validateLifecycleTarget(cfg, target)
	if err != nil {
		return false, err
	}
	if err := moveWorkspaceToTrash(target); err != nil {
		return false, err
	}
	if err := removeWorkspaceIdentity(target); err != nil {
		return true, fmt.Errorf("delete succeeded but history update failed: %w", err)
	}
	return true, nil
}

func moveWorkspaceToTrash(target string) error {
	commands := []struct {
		name string
		args []string
	}{
		{name: "gio", args: []string{"trash", target}},
		{name: "trash-put", args: []string{target}},
		{name: "trash", args: []string{target}},
	}
	for _, candidate := range commands {
		path, err := exec.LookPath(candidate.name)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, candidate.args...)
		if output, err := cmd.CombinedOutput(); err != nil {
			message := strings.TrimSpace(string(output))
			if message == "" {
				message = err.Error()
			}
			return fmt.Errorf("move workspace to trash: %s", message)
		}
		return nil
	}
	return errors.New("no recoverable trash command found; install gio or trash-cli")
}
