package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCollectDirFactsLanguagePriority(t *testing.T) {
	for _, markers := range [][]string{
		{"package.json", "go.mod"},
		{"go.mod", "package.json"},
		{"default.nix", "Cargo.toml"},
		{"Cargo.toml", "default.nix"},
	} {
		t.Run(markers[0]+"_"+markers[1], func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
			for _, name := range markers {
				if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want := "Go"
			if markers[0] == "Cargo.toml" || markers[1] == "Cargo.toml" {
				want = "Rust"
			}
			for _, needGit := range []bool{false, true} {
				facts, err := collectDirFacts(dir, needGit, true)
				if err != nil || detectLanguage(facts) != want {
					t.Errorf("needGit=%t: language=%s, error=%v, want %s", needGit, detectLanguage(facts), err, want)
				}
			}
		})
	}
}
