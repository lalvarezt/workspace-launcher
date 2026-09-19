package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
)

const defaultScanJobs = 8

func parseConfig(args []string) (config, error) {
	maxJobs := max(runtime.NumCPU(), 1)
	defaultJobs := min(maxJobs, defaultScanJobs)

	cfg := config{
		mode:           modePath,
		fzfStyle:       fzfStyleFull,
		roots:          parseRootList("~/git-repos"),
		jobs:           defaultJobs,
		deferGitDirty:  true,
		refreshEnabled: true,
		recency:        recencyMtime,
		showLanguage:   true,
		showGit:        true,
		headlessBench:  os.Getenv("WORKSPACE_LAUNCHER_BENCH_MODE") == "headless",
		now:            time.Now().Unix(),
	}

	if !argsSkipConfigFile(args) {
		fileCfg, err := loadConfigFile()
		if err != nil {
			return config{}, err
		}
		if err := applyFileConfig(&cfg, fileCfg, maxJobs); err != nil {
			return config{}, err
		}
		if err := applyEnvironmentConfig(&cfg, maxJobs, defaultJobs); err != nil {
			return config{}, err
		}
	}
	rootSet := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--pin" || arg == "--unpin" || arg == "--clear-history":
			if cfg.stateAction != "" {
				return config{}, errors.New("use only one of --pin, --unpin, or --clear-history")
			}
			cfg.stateAction = arg
			if arg != "--clear-history" {
				i++
				if i >= len(args) || args[i] == "" {
					return config{}, fmt.Errorf("missing path for %s", arg)
				}
				cfg.stateTarget = args[i]
			}
		case arg == "--recency" || strings.HasPrefix(arg, "--recency="):
			value := strings.TrimPrefix(arg, "--recency=")
			if arg == "--recency" {
				i++
				if i >= len(args) {
					return config{}, errors.New("missing value for --recency")
				}
				value = args[i]
			}
			if value != recencyMtime && value != recencyGit && value != recencyOpened {
				return config{}, fmt.Errorf("invalid recency: %s", value)
			}
			cfg.recency = value
		case arg == "--bash":
			cfg.mode = modeBash
		case arg == "--zsh":
			cfg.mode = modeZsh
		case arg == "--fish":
			cfg.mode = modeFish
		case arg == "--completion":
			i++
			if i >= len(args) || args[i] == "" {
				return config{}, errors.New("missing value for --completion")
			}
			if !validCompletionShell(args[i]) {
				return config{}, fmt.Errorf("invalid completion shell: %s", args[i])
			}
			cfg.completionShell = args[i]
		case strings.HasPrefix(arg, "--completion="):
			shell := strings.TrimPrefix(arg, "--completion=")
			if !validCompletionShell(shell) {
				return config{}, fmt.Errorf("invalid completion shell: %s", shell)
			}
			cfg.completionShell = shell
		case arg == "--bindings":
			cfg.shellBindings = true
		case arg == "--query":
			i++
			if i >= len(args) {
				return config{}, errors.New("missing value for --query")
			}
			cfg.initialQuery = args[i]
		case strings.HasPrefix(arg, "--query="):
			cfg.initialQuery = strings.TrimPrefix(arg, "--query=")
		case arg == "--fzf-style":
			i++
			if i >= len(args) {
				return config{}, errors.New("missing value for --fzf-style")
			}
			style, err := parseFzfStyle(args[i])
			if err != nil {
				return config{}, err
			}
			cfg.fzfStyle = style
		case strings.HasPrefix(arg, "--fzf-style="):
			style, err := parseFzfStyle(strings.TrimPrefix(arg, "--fzf-style="))
			if err != nil {
				return config{}, err
			}
			cfg.fzfStyle = style
		case arg == "--jobs":
			i++
			if i >= len(args) || args[i] == "" {
				return config{}, errors.New("missing value for --jobs")
			}
			jobs, err := parseJobsArg(args[i])
			if err != nil {
				return config{}, err
			}
			cfg.jobs = clampJobs(jobs, maxJobs)
		case strings.HasPrefix(arg, "--jobs="):
			jobs, err := parseJobsArg(strings.TrimPrefix(arg, "--jobs="))
			if err != nil {
				return config{}, err
			}
			cfg.jobs = clampJobs(jobs, maxJobs)
		case arg == "--language":
			cfg.showLanguage = true
		case arg == "--no-language":
			cfg.showLanguage = false
		case arg == "--git":
			cfg.showGit = true
		case arg == "--no-git":
			cfg.showGit = false
		case arg == "--dirty":
			cfg.gitDirty = true
		case arg == "--no-dirty":
			cfg.gitDirty = false
		case arg == "-v" || arg == "--version":
			if _, err := fmt.Fprintf(os.Stdout, "%s %s\n", appName, version); err != nil {
				return config{}, err
			}
			return config{}, exitCodeError{code: 0}
		case arg == "-h" || arg == "--help":
			if err := printUsage(); err != nil {
				return config{}, err
			}
			return config{}, exitCodeError{code: 0}
		case arg == "--":
			if i+1 < len(args) {
				if !rootSet {
					cfg.roots = nil
					rootSet = true
				}
				cfg.roots = append(cfg.roots, args[i+1:]...)
			}
			i = len(args)
		case strings.HasPrefix(arg, "-"):
			return config{}, fmt.Errorf("unknown option: %s", arg)
		default:
			if !rootSet {
				cfg.roots = nil
				rootSet = true
			}
			cfg.roots = append(cfg.roots, arg)
		}
	}

	if cfg.completionShell != "" {
		return cfg, nil
	}

	if cfg.stateAction != "" {
		if outputsShellIntegration(cfg.mode) || cfg.shellBindings || rootSet {
			return config{}, errors.New("state commands cannot be combined with roots or shell integration")
		}
		return cfg, nil
	}
	if outputsShellIntegration(cfg.mode) {
		return cfg, nil
	}

	if cfg.shellBindings {
		return config{}, errors.New("--bindings can only be used with --bash, --zsh, or --fish")
	}

	resolvedRoots, err := resolveRoots(cfg.roots)
	if err != nil {
		return config{}, err
	}
	cfg.roots = resolvedRoots
	cfg.showRoot = len(cfg.roots) > 1
	if cfg.showRoot {
		cfg.rootLabels = buildRootLabels(cfg.roots)
		cfg.rootLabelWidth = computeRootLabelWidth(cfg.rootLabels)
	}

	cwd, err := os.Getwd()
	if err != nil {
		return config{}, err
	}
	if resolvedCwd, err := filepath.EvalSymlinks(cwd); err == nil {
		cfg.cwd = resolvedCwd
	} else {
		cfg.cwd = cwd
	}

	cfg.cols = resolveColumns()
	applyLayoutWidths(&cfg)

	return cfg, nil
}

func printUsage() error {
	_, err := fmt.Fprintf(os.Stdout, `Usage: %s [--bash|--zsh|--fish] [--bindings] [--query TEXT] [--fzf-style STYLE] [--[no-]language] [--[no-]git] [--[no-]dirty] [-v|--version] [ROOT...]

Launch an fzf-based directory picker for directories under one or more roots.
Selecting an existing entry opens that directory; submitting a new query creates it.
In multi-root mode, creation uses the current root. Ctrl-R cycles that root, and
the footer shows the active target.

Options:
  --bash           Print bash shell integration
  --zsh            Print zsh shell integration
  --fish           Print fish shell integration
  --bindings       Include default Ctrl-G shell bindings with shell integration
  --completion SHELL
                   Print completions for bash, zsh, or fish
  --jobs N         Parallel jobs, clamped to the CPU count
  --query TEXT     Start with an initial query
  --recency MODE   Sort by mtime (default), git, or opened
  --pin PATH       Pin a workspace above unpinned entries
  --unpin PATH     Remove a workspace pin
  --clear-history  Clear visit history, keeping pins
  --fzf-style STYLE
                   Picker style: full (default), minimal, or plain
  --language       Show the language column (default)
  --no-language    Hide the language column
  --git             Show the git metadata column (default)
  --no-git          Hide the git metadata column
  --dirty           Check and highlight dirty git entries after launch
  --no-dirty        Disable dirty git checks
  -v, --version    Show version
  -h, --help       Show this help text
  ROOT...          Root directories or filepath glob patterns

Shell integration:
  bash/zsh         source <(workspace-launcher --bash|--zsh [--bindings])
  fish             workspace-launcher --fish [--bindings] | source

Configuration:
  $XDG_CONFIG_HOME/workspace-launcher/config.json (absolute XDG_CONFIG_HOME)
  Otherwise ~/.config/workspace-launcher/config.json
  Precedence: CLI options > environment > config file > defaults

Environment:
  WORKSPACE_LAUNCHER_ROOT           Default root directories or glob patterns, split with the OS path list separator (default: ~/git-repos)
  WORKSPACE_LAUNCHER_JOBS           Parallel jobs (default: up to 8), clamped to 1..CPU count
  WORKSPACE_LAUNCHER_GIT_DIRTY      Highlight dirty git entries when set to 1 (default: 0)
  WORKSPACE_LAUNCHER_RECENCY        Sort recency by mtime, git, or opened
  WORKSPACE_LAUNCHER_FZF_STYLE      Picker style: full, minimal, or plain
  WORKSPACE_LAUNCHER_SHOW_LANGUAGE  Show the language column when set to 1 (default: 1)
  WORKSPACE_LAUNCHER_SHOW_GIT       Show the git metadata column when set to 1 (default: 1)
`, filepath.Base(os.Args[0]))
	return err
}

// Inspect options without treating their values or roots after -- as options.
func argsSkipConfigFile(args []string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--":
			return false
		case "--help", "-h", "--version", "-v", "--bash", "--zsh", "--fish", "--completion", "--pin", "--unpin", "--clear-history":
			return true
		case "--query", "--recency", "--fzf-style", "--jobs":
			i++
		default:
			if strings.HasPrefix(arg, "--completion=") {
				return true
			}
		}
	}
	return false
}

func applyEnvironmentConfig(cfg *config, maxJobs, defaultJobs int) error {
	if value := os.Getenv("WORKSPACE_LAUNCHER_ROOT"); value != "" {
		cfg.roots = parseRootList(value)
	}
	if value := os.Getenv("WORKSPACE_LAUNCHER_JOBS"); value != "" {
		cfg.jobs = clampJobs(parsePositiveEnvInt("WORKSPACE_LAUNCHER_JOBS", defaultJobs), maxJobs)
	}
	if value := os.Getenv("WORKSPACE_LAUNCHER_RECENCY"); value != "" {
		cfg.recency = recencyMtime
		if value == recencyGit || value == recencyOpened {
			cfg.recency = value
		}
	}
	if value, ok := os.LookupEnv("WORKSPACE_LAUNCHER_SHOW_LANGUAGE"); ok {
		cfg.showLanguage = value != "0"
	}
	if value, ok := os.LookupEnv("WORKSPACE_LAUNCHER_SHOW_GIT"); ok {
		cfg.showGit = value != "0"
	}
	if value, ok := os.LookupEnv("WORKSPACE_LAUNCHER_GIT_DIRTY"); ok {
		cfg.gitDirty = value == "1"
	}
	if value := os.Getenv("WORKSPACE_LAUNCHER_FZF_STYLE"); value != "" {
		style, err := parseFzfStyle(value)
		if err != nil {
			return err
		}
		cfg.fzfStyle = style
	}
	return nil
}

func parseJobsArg(value string) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("invalid value for --jobs: %s (expected a positive integer)", value)
	}
	return n, nil
}

func parseFzfStyle(style string) (string, error) {
	switch style {
	case fzfStyleFull, fzfStyleMinimal, fzfStylePlain:
		return style, nil
	default:
		return "", fmt.Errorf("invalid value for --fzf-style: %s", style)
	}
}

func resolveRoot(root string) (string, error) {
	root = expandHome(root)
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("root does not exist: %s", root)
		}
		return "", err
	}
	info, err := os.Stat(resolvedRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("root does not exist: %s", root)
		}
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("root does not exist: %s", root)
	}
	return resolvedRoot, nil
}

func resolveRoots(roots []string) ([]string, error) {
	if len(roots) == 0 {
		return nil, errors.New("at least one root is required")
	}

	resolved := make([]string, 0, len(roots))
	seen := make(map[string]struct{}, len(roots))
	for _, root := range roots {
		root = expandHome(root)
		matches := []string{root}
		isPattern := strings.ContainsAny(root, "*?[")
		if isPattern {
			var err error
			matches, err = filepath.Glob(root)
			if err != nil {
				return nil, fmt.Errorf("invalid root pattern %q: %w", root, err)
			}
		}

		for _, match := range matches {
			if isPattern {
				info, err := os.Stat(match)
				if err != nil {
					return nil, fmt.Errorf("inspect root match %q: %w", match, err)
				}
				if !info.IsDir() {
					continue
				}
			}

			resolvedRoot, err := resolveRoot(match)
			if err != nil {
				return nil, err
			}
			if _, ok := seen[resolvedRoot]; ok {
				continue
			}
			seen[resolvedRoot] = struct{}{}
			resolved = append(resolved, resolvedRoot)
		}
	}
	if len(resolved) == 0 {
		return nil, errors.New("at least one root is required")
	}
	return resolved, nil
}

func expandHome(path string) string {
	if path == "~" {
		home, err := os.UserHomeDir()
		if err == nil {
			return home
		}
		return path
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
	}
	return path
}

func parseRootList(value string) []string {
	if value == "" {
		return nil
	}
	parts := filepath.SplitList(value)
	if len(parts) == 0 {
		parts = []string{value}
	}
	roots := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		roots = append(roots, part)
	}
	return roots
}

func getenvDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func resolveColumns() int {
	if _, ok := os.LookupEnv("COLUMNS"); ok {
		return parsePositiveEnvInt("COLUMNS", 120)
	}

	if cols, err := terminalColumns(int(os.Stdout.Fd())); err == nil && cols > 0 {
		return cols
	}

	tty, err := os.Open("/dev/tty")
	if err == nil {
		defer tty.Close()
		if cols, ttyErr := terminalColumns(int(tty.Fd())); ttyErr == nil && cols > 0 {
			return cols
		}
	}

	return 120
}

func terminalColumns(fd int) (int, error) {
	if !term.IsTerminal(fd) {
		return 0, errors.New("not a terminal")
	}
	cols, _, err := term.GetSize(fd)
	if err != nil {
		return 0, err
	}
	if cols <= 0 {
		return 0, errors.New("invalid terminal width")
	}
	return cols, nil
}

func parsePositiveEnvInt(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 {
		return fallback
	}
	return n
}

func clampJobs(jobs, maxJobs int) int {
	if jobs < 1 {
		return 1
	}
	if jobs > maxJobs {
		return maxJobs
	}
	return jobs
}
