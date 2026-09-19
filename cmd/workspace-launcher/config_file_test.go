package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Existing parseConfig tests must never read the developer's personal config.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "workspace-launcher-test-config-*")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("XDG_CONFIG_HOME", dir); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func isolatedConfig(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, key := range []string{"WORKSPACE_LAUNCHER_ROOT", "WORKSPACE_LAUNCHER_JOBS", "WORKSPACE_LAUNCHER_RECENCY", "WORKSPACE_LAUNCHER_SHOW_LANGUAGE", "WORKSPACE_LAUNCHER_SHOW_GIT", "WORKSPACE_LAUNCHER_GIT_DIRTY", "WORKSPACE_LAUNCHER_FZF_STYLE"} {
		old, exists := os.LookupEnv(key)
		os.Unsetenv(key)
		t.Cleanup(func() {
			if exists {
				os.Setenv(key, old)
			} else {
				os.Unsetenv(key)
			}
		})
	}
	path, err := configFilePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeConfigJSON(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestConfigFilePrecedence(t *testing.T) {
	path := isolatedConfig(t)
	fileRoot, envRoot, cliRoot := t.TempDir(), t.TempDir(), t.TempDir()
	data, _ := json.Marshal(map[string]any{"roots": []string{fileRoot}, "recency": "git", "fzf_style": "plain", "show_language": false, "show_git": false, "git_dirty": true, "jobs": 1})
	writeConfigJSON(t, path, string(data))
	cfg, err := parseConfig(nil)
	if err != nil {
		t.Fatal(err)
	}
	assertRootPaths(t, cfg.roots, []string{fileRoot})
	if cfg.recency != "git" || cfg.fzfStyle != "plain" || cfg.showLanguage || cfg.showGit || !cfg.gitDirty || cfg.jobs != 1 {
		t.Fatalf("file settings not applied: %+v", cfg)
	}
	t.Setenv("WORKSPACE_LAUNCHER_ROOT", envRoot)
	t.Setenv("WORKSPACE_LAUNCHER_RECENCY", "mtime")
	t.Setenv("WORKSPACE_LAUNCHER_FZF_STYLE", "minimal")
	t.Setenv("WORKSPACE_LAUNCHER_SHOW_LANGUAGE", "1")
	t.Setenv("WORKSPACE_LAUNCHER_SHOW_GIT", "1")
	t.Setenv("WORKSPACE_LAUNCHER_GIT_DIRTY", "0")
	t.Setenv("WORKSPACE_LAUNCHER_JOBS", "2")
	cfg, err = parseConfig(nil)
	if err != nil {
		t.Fatal(err)
	}
	assertRootPaths(t, cfg.roots, []string{envRoot})
	if cfg.recency != "mtime" || cfg.fzfStyle != "minimal" || !cfg.showLanguage || !cfg.showGit || cfg.gitDirty || cfg.jobs != min(2, runtime.NumCPU()) {
		t.Fatalf("env settings not applied: %+v", cfg)
	}
	cfg, err = parseConfig([]string{"--recency=opened", "--fzf-style=full", "--no-language", "--no-git", "--dirty", "--jobs=1", cliRoot})
	if err != nil {
		t.Fatal(err)
	}
	assertRootPaths(t, cfg.roots, []string{cliRoot})
	if cfg.recency != "opened" || cfg.fzfStyle != "full" || cfg.showLanguage || cfg.showGit || !cfg.gitDirty || cfg.jobs != 1 {
		t.Fatalf("CLI settings not applied: %+v", cfg)
	}
}

func TestConfigFilePathXDG(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, value := range []string{"", "relative", "~/config", t.TempDir()} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", value)
			want := filepath.Join(home, ".config", appName, "config.json")
			if filepath.IsAbs(value) {
				want = filepath.Join(value, appName, "config.json")
			}
			got, err := configFilePath()
			if err != nil || got != want {
				t.Fatalf("got %q, %v; want %q", got, err, want)
			}
		})
	}
}

func TestConfigFileValidation(t *testing.T) {
	for _, data := range []string{``, `null`, `[]`, `{`, `{} {}`, `{"unknown":true}`, `{"show_git":"false"}`, `{"jobs":0}`, `{"jobs":1.5}`, `{"roots":[""]}`, `{"recency":"bad"}`, `{"fzf_style":"bad"}`} {
		t.Run(data, func(t *testing.T) {
			path := isolatedConfig(t)
			writeConfigJSON(t, path, data)
			if _, err := parseConfig([]string{t.TempDir()}); err == nil {
				t.Fatalf("accepted %q", data)
			}
		})
	}
}

func TestConfigFileMissingAndDefaults(t *testing.T) {
	path := isolatedConfig(t)
	for _, exists := range []bool{false, true} {
		if exists {
			writeConfigJSON(t, path, `{}`)
		}
		cfg, err := parseConfig([]string{t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.recency != recencyMtime || cfg.fzfStyle != fzfStyleFull || !cfg.showLanguage || !cfg.showGit || cfg.gitDirty || cfg.jobs != min(defaultScanJobs, runtime.NumCPU()) {
			t.Fatalf("defaults changed: %+v", cfg)
		}
	}
}

func TestOutputModesIgnoreBrokenConfig(t *testing.T) {
	path := isolatedConfig(t)
	writeConfigJSON(t, path, `{broken`)
	t.Setenv("WORKSPACE_LAUNCHER_ROOT", "/nonexistent/workspace-launcher-test")
	t.Setenv("WORKSPACE_LAUNCHER_FZF_STYLE", "invalid")
	for _, args := range [][]string{{"--completion", "bash"}, {"--completion=zsh"}, {"--completion", "fish"}, {"--bash", "--bindings"}, {"--zsh"}, {"--fish"}, {"--help"}, {"--version"}, {"--clear-history"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			_, err := parseConfig(args)
			var exit exitCodeError
			if err != nil && !(errors.As(err, &exit) && exit.code == 0) {
				t.Fatal(err)
			}
		})
	}
	for _, args := range [][]string{{"--query", "--help", t.TempDir()}, {"--", "--help"}} {
		if _, err := parseConfig(args); err == nil || !strings.Contains(err.Error(), "config file") {
			t.Fatalf("option value bypassed config: %v", err)
		}
	}
}

func TestConfigJobsValidationAndClamp(t *testing.T) {
	isolatedConfig(t)
	for _, value := range []string{"0", "-1", "bad", ""} {
		if _, err := parseConfig([]string{"--jobs=" + value, t.TempDir()}); err == nil {
			t.Fatalf("accepted jobs %q", value)
		}
	}
	cfg, err := parseConfig([]string{"--jobs", "100000", t.TempDir()})
	if err != nil || cfg.jobs != runtime.NumCPU() {
		t.Fatalf("clamp: %d, %v", cfg.jobs, err)
	}
}
