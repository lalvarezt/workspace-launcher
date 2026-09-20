package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompletionShellSyntax(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			if _, err := exec.LookPath(shell); err != nil {
				t.Skip(err)
			}
			script, err := renderCompletions(shell)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(shell, "-n")
			cmd.Stdin = strings.NewReader(script)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("syntax: %v\n%s", err, out)
			}
		})
	}
	if _, err := renderCompletions("unsupported"); err == nil {
		t.Fatal("accepted unknown shell")
	}
}

func TestBashCompletionValuesAndPaths(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "space directory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "space file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ words, want string }{
		{`workspace-launcher --recency g`, "git"},
		{`workspace-launcher --fzf-style=mi`, "--fzf-style=minimal"},
		{`workspace-launcher --completion = f`, "fish"},
		{`workspace-launcher --recency =`, "mtime\ngit\nopened"},
		{`workspace-launcher --no-l`, "--no-language"},
		{`workspace-launcher --query ''`, ""},
		{`workspace-launcher --jobs ''`, ""},
		{`workspace-launcher --pin 'space d'`, "space directory"},
		{`wl --recency git 'space d'`, "space directory"},
		{`workspace-launcher -- 'space d'`, "space directory"},
	} {
		t.Run(tc.words, func(t *testing.T) {
			cmd := exec.Command("bash", "--noprofile", "--norc")
			cmd.Dir = dir
			cmd.Stdin = strings.NewReader(bashCompletion + "\nCOMP_WORDS=(" + tc.words + "); COMP_CWORD=$((${#COMP_WORDS[@]}-1)); _workspace_launcher_complete; printf '%s\\n' \"${COMPREPLY[@]}\"\n")
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != tc.want {
				t.Fatalf("got %q, %v; want %q", out, err, tc.want)
			}
		})
	}
}

func TestFishCompletionRuntime(t *testing.T) {
	if _, err := exec.LookPath("fish"); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sample-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	script, _ := renderCompletions("fish")
	for _, tc := range []struct{ input, want string }{
		{"workspace-launcher --recency g", "git"},
		{"workspace-launcher --fzf-style=mi", "--fzf-style=minimal"},
		{"wl --completion f", "fish"},
		{"workspace-launcher --pin sample", "sample-dir/"},
		{"workspace-launcher --recency git sample", "sample-dir/"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			cmd := exec.Command("fish", "--no-config")
			cmd.Dir = dir
			cmd.Stdin = strings.NewReader(script + "\ncomplete -C '" + tc.input + "'\n")
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), tc.want) {
				t.Fatalf("got %q, %v; want %q", out, err, tc.want)
			}
		})
	}
}

func TestZshCompletionRegistration(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip(err)
	}
	cmd := exec.Command("zsh", "-f")
	// Load the real completion system without writing its dump to the user's home.
	cmd.Stdin = strings.NewReader("autoload -Uz compinit\ncompinit -D\n" + zshCompletion + "\nprint -r -- $_comps[workspace-launcher] $_comps[wl]\n")
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "_workspace_launcher _workspace_launcher" {
		t.Fatalf("registration: %v\n%s", err, out)
	}
}

func TestZshCompletionRuntime(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "space directory"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "space file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	startup := "autoload -Uz compinit\ncompinit -D\n" + zshCompletion + `
PS1='__READY__> '
bindkey -e
bindkey '^I' complete-word
capture_completion() {
    print -r -- "$BUFFER" > "$COMPLETION_RESULT"
    BUFFER=''
    zle accept-line
}
zle -N capture_completion
bindkey '^X^O' capture_completion
`
	if err := os.WriteFile(filepath.Join(dir, ".zshrc"), []byte(startup), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{
		{"workspace-launcher --recency g", "workspace-launcher --recency git"},
		{"workspace-launcher --fzf-style=mi", "workspace-launcher --fzf-style=minimal"},
		{"wl --completion f", "wl --completion fish"},
		{"workspace-launcher-cd --no-l", "workspace-launcher-cd --no-language"},
		{"workspace-launcher --pin space", `workspace-launcher --pin space\ directory/`},
		{"workspace-launcher --recency git space", `workspace-launcher --recency git space\ directory/`},
	} {
		t.Run(tc.input, func(t *testing.T) {
			result := filepath.Join(t.TempDir(), "completed")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, zsh, "-f")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "ZDOTDIR="+dir, "TERM=dumb", "COMPLETION_INPUT="+tc.input, "COMPLETION_RESULT="+result)
			cmd.Stdin = strings.NewReader("zmodload zsh/zpty || exit 1\nzpty completion " + shellSingleQuote(zsh) + " -d -i\n" + `
zpty -r completion reply '*__READY__> '
zpty -w -n completion "$COMPLETION_INPUT"$'\t\030\017'
zpty -r completion reply '*__READY__> '
zpty -d completion
`)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("zsh completion: %v\n%s", err, output)
			}
			data, err := os.ReadFile(result)
			if err != nil || strings.TrimSpace(string(data)) != tc.want {
				t.Fatalf("completed input = %q, %v; want %q", data, err, tc.want)
			}
		})
	}
}

func TestCompletionRunHasNoRuntimeDependencies(t *testing.T) {
	path := isolatedConfig(t)
	writeConfigJSON(t, path, `{broken`)
	t.Setenv("WORKSPACE_LAUNCHER_ROOT", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("FZF_BIN", "/nonexistent/fzf")
	stateDir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateDir)
	for _, shell := range []string{"bash", "zsh", "fish"} {
		func() {
			oldArgs, oldStdout := os.Args, os.Stdout
			defer func() { os.Args, os.Stdout = oldArgs, oldStdout }()
			output, err := os.CreateTemp(t.TempDir(), "completion")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = output.Close() }()
			os.Stdout = output
			os.Args = []string{appName, "--completion", shell}
			if err := run(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(output.Name())
			if err != nil || len(data) == 0 {
				t.Fatalf("missing script: %v", err)
			}
		}()
	}
	entries, err := os.ReadDir(stateDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("completion changed state: %v, %v", entries, err)
	}
}
