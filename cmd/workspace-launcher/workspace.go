package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

func resolveSelection(cfg config, result pickerResult) (string, error) {
	switch result.key {
	case "ctrl-e":
		if result.path == "" {
			return "", errors.New("no directory selected")
		}
		return "", openInEditor(result.path)
	case "ctrl-n":
		return createWorkspace(cfg, result.query, result.createRoot)
	case "":
		if result.path != "" {
			return result.path, nil
		}
		return createWorkspace(cfg, result.query, result.createRoot)
	default:
		return "", fmt.Errorf("unknown key: %s", result.key)
	}
}

func createWorkspace(cfg config, name, currentRoot string) (string, error) {
	if err := validateNewName(name); err != nil {
		return "", err
	}

	root, err := resolveCreateRoot(cfg, currentRoot)
	if err != nil {
		return "", err
	}

	target := filepath.Join(root, name)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", err
	}
	return target, nil
}

func defaultCreateRoot(cfg config) string {
	if len(cfg.roots) == 0 {
		return ""
	}
	return cfg.roots[0]
}

func resolveCreateRoot(cfg config, currentRoot string) (string, error) {
	if currentRoot != "" && slices.Contains(cfg.roots, currentRoot) {
		return currentRoot, nil
	}

	if root := defaultCreateRoot(cfg); root != "" && (currentRoot == activeRootAll || len(cfg.roots) == 1) {
		return root, nil
	}

	return "", errors.New("no active create root selected")
}

func validateNewName(name string) error {
	if name == "" {
		return errors.New("empty query")
	}
	if hasPickerRecordDelimiter(name) {
		return errors.New("new directory name cannot contain a tab or newline")
	}
	if strings.ContainsRune(name, filepath.Separator) {
		return errors.New("new directory name cannot contain '/'")
	}
	if name == "." || name == ".." {
		return fmt.Errorf("invalid directory name: %s", name)
	}
	return nil
}

func openInEditor(target string) error {
	if os.Getenv("VISUAL") == "" && os.Getenv("EDITOR") == "" {
		return errors.New("VISUAL or EDITOR is not set")
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open /dev/tty: %w", err)
	}
	// The editor owns its output and reports failures through cmd.Run below.
	defer func() { _ = tty.Close() }()
	shell := os.Getenv("BASH")
	if shell == "" {
		shell = "/bin/bash"
	}
	cmd := exec.Command(shell, "-lc", `exec ${VISUAL:-${EDITOR:-}} "$1"`, "sh", target)
	cmd.Stdin = tty
	cmd.Stdout = tty
	cmd.Stderr = tty
	if err := cmd.Run(); err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return exitCodeError{code: exitErr.ExitCode()}
		}
		return fmt.Errorf("open editor: %w", err)
	}
	return exitCodeError{code: 0}
}
