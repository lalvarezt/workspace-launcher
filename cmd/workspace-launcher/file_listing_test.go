package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileListCommand(t *testing.T) {
	for _, tt := range []struct {
		name, configured, available, want string
	}{
		{"configured", "printf custom | cat", "loc eza", "printf custom | cat"},
		{"eza preferred", "", "loc eza", "eza --long --group-directories-first --color=always ."},
		{"eza", "", "eza", "eza --long --group-directories-first --color=always ."},
		{"ls", "", "", "ls"},
		{"loc ignored", "", "loc", "ls"},
		{"blank", " \t", "eza", "eza --long --group-directories-first --color=always ."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := fileListCommand(tt.configured, func(name string) (string, error) {
				if tt.configured != "" && strings.TrimSpace(tt.configured) != "" {
					t.Fatal("configured command must bypass lookup")
				}
				if strings.Contains(tt.available, name) {
					return "/bin/" + name, nil
				}
				return "", exec.ErrNotFound
			})
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFileListingOutput(t *testing.T) {
	state := pickerState{dir: t.TempDir()}
	root := filepath.Join(t.TempDir(), "workspace ' with spaces")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pickerActionPath(state, "action-target"), []byte(root), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ command, want string }{
		{"pwd", root},
		{"printf '\\033[31mred\\033[0m\\n' | cat", "\x1b[31mred\x1b[0m"},
		{"printf 'one\\ttwo\\nthree'", "one\ttwo\nfile:2\t\t\t\tthree"},
		{"true", "[No output]"},
		{"echo broken >&2; exit 7", "[File listing failed: exit 7]"},
	} {
		cmd := exec.Command("sh", "-c", buildFileListingScript(config{fileListCommand: tt.command}, state))
		output, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(output), tt.want) || !strings.HasPrefix(string(output), "file:1\t\t\t\t") && tt.command != "true" {
			t.Fatalf("command %q: %v, output %q", tt.command, err, output)
		}
	}
}

func TestFileListConfig(t *testing.T) {
	path := isolatedConfig(t)
	writeConfigJSON(t, path, `{"file_list_command":"tree -C | head"}`)
	fileCfg, err := loadConfigFile()
	if err != nil {
		t.Fatal(err)
	}
	var cfg config
	if err := applyFileConfig(&cfg, fileCfg, 1); err != nil {
		t.Fatal(err)
	}
	if cfg.fileListCommand != "tree -C | head" {
		t.Fatal("file listing command was not applied")
	}
}
