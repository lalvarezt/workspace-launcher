package main

import (
	"errors"
	"fmt"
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
	return "Actions: Alt-R rename | Alt-M move | Alt-D delete | Alt-X close"
}

func lifecycleRenameFooter() string {
	return "Rename: type a new name | Enter apply | Alt-R menu"
}

func lifecycleMoveFooter() string {
	return "Move: type a configured root path | Enter apply | Alt-M menu"
}

func lifecycleDeleteFooter(target string) string {
	return fmt.Sprintf("Delete %s? Ctrl-Y confirm | Alt-D menu", target)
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
	gitInfo, err := os.Lstat(filepath.Join(target, ".git"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect Git directory: %w", err)
	}
	if err == nil && !gitInfo.IsDir() {
		return "", errors.New("linked Git worktrees, submodules, and symlink Git directories cannot be mutated")
	}
	entries, err := os.ReadDir(filepath.Join(target, ".git", "worktrees"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect Git worktree registrations: %w", err)
	}
	if len(entries) > 0 {
		return "", errors.New("Git repositories with linked worktrees cannot be mutated")
	}
	return target, nil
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

func lifecycleDelete(cfg config, target string) error {
	_, err := lifecycleDeleteWithResult(cfg, target)
	return err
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
