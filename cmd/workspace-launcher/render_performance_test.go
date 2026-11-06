package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFieldStyled(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		width      int
		right      bool
		want       string
	}{
		{name: "negative width", text: "repo", width: -1},
		{name: "zero width", text: "repo"},
		{name: "empty", width: 3, want: "   "},
		{name: "exact fit", text: "repo", width: 4, want: "repo"},
		{name: "left padding", text: "repo", width: 6, want: "repo  "},
		{name: "right padding", text: "repo", width: 6, right: true, want: "  repo"},
		{name: "short truncation", text: "repo", width: 2, want: "re"},
		{name: "ellipsis", text: "repository", width: 6, want: "rep..."},
		{name: "right truncation", text: "repository", width: 6, right: true, want: "rep..."},
		{name: "accented", text: "café", width: 5, want: "café "},
		{name: "wide runes", text: "界面", width: 3, want: "界"},
		{name: "wide ellipsis", text: "界面界", width: 4, want: "... "},
		{name: "combining", text: "e\u0301", width: 2, want: "e\u0301 "},
		{name: "control characters", text: "a\x00\t\x7fb", width: 3, want: "a\x00\t\x7fb "},
		{name: "invalid utf8", text: "\xffrepo", width: 6, want: "\xffrepo "},
		{name: "large padding", text: "x", width: 130, want: "x" + strings.Repeat(" ", 129)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, styled := range []bool{false, true} {
				want := tt.want
				if styled {
					want = cName + want + cReset
				}
				var got strings.Builder
				got.WriteString("prefix\t")
				writeFieldStyled(&got, styled, cName, tt.text, tt.width, tt.right)
				if got.String() != "prefix\t"+want {
					t.Fatalf("styled=%t: got %q, want %q", styled, got.String(), "prefix\t"+want)
				}
			}
		})
	}
}

func TestDisplayWidth(t *testing.T) {
	for _, tt := range []struct {
		text string
		want int
	}{
		{"", 0}, {"plain ascii", 11}, {"a\x00\t\x7fb", 2},
		{"café", 4}, {"界面", 4}, {"repo-界-e\u0301", 9},
		{"界\x00\t\x7fb", 3},
		{"\xffrepo", 5}, {"\u200d main", 6},
	} {
		t.Run(tt.text, func(t *testing.T) {
			if got := displayWidth(tt.text); got != tt.want {
				t.Fatalf("displayWidth(%q) = %d, want %d", tt.text, got, tt.want)
			}
		})
	}
}

func TestWriteAgeFieldStyled(t *testing.T) {
	for _, tt := range []struct {
		age   string
		width int
		want  string
	}{
		{"12d 03h 04m", 12, "12d 03h 04m "},
		{"12d 03h 04m", 11, "12d 03h 04m"},
		{"12d 03h 04m", 8, "12d 03h "},
		{"12d 03h 04m", 7, "12d 03h"},
		{"12d 03h 04m", 4, "12d "},
		{"12d 03h 04m", 2, "12"},
		{"12d 03h 04m", 1, "1"},
		{"12d 03h 04m", 0, ""},
		{"", 4, "    "},
		{"界", 4, " 界 "},
		{"100d 02h 03m", ageTwoWidth, "100d 02h"},
		{"100d 02h 03m", ageOneWidth, "100d"},
		{"1000d 02h 03m", ageOneWidth + 2, "1000d "},
		{"1000d 02h 03m", ageWidth + 2, "1000d 02h 03m "},
		{"99d 02h 03m", ageWidth + 1, " 99d 02h 03m "},
	} {
		for _, styled := range []bool{false, true} {
			want := tt.want
			if styled && tt.width > 0 {
				want = cTime + want + cReset
			}
			var got strings.Builder
			writeAgeFieldStyled(&got, tt.age, tt.width, styled)
			if got.String() != want {
				t.Fatalf("age=%q width=%d styled=%v: got %q, want %q", tt.age, tt.width, styled, got.String(), want)
			}
		}
	}
}

func TestCollectDirFactsGitOnlyMissingAndInvalidDirectories(t *testing.T) {
	dir := t.TempDir()
	facts, err := collectDirFacts(dir, true, false)
	if err != nil || facts.hasGit {
		t.Fatalf("empty directory: facts=%+v, error=%v", facts, err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, filepath.Join(dir, "missing")} {
		if _, err := collectDirFacts(path, true, false); err == nil {
			t.Fatalf("expected a directory error for %s", path)
		}
	}
}

func TestRemainingDirMarkersPreservesUnseenEntries(t *testing.T) {
	for _, marker := range []string{".git", "go.mod", "Cargo.toml", "package.json", "pyproject.toml", "requirements.txt", "setup.py", "init.lua", ".luarc.json", "Gemfile", "flake.nix", "default.nix"} {
		t.Run(marker, func(t *testing.T) {
			dir := t.TempDir()
			facts, err := collectRemainingDirFacts(dir, dirFacts{}, true, true)
			if err != nil || facts != (dirFacts{}) {
				t.Fatalf("empty directory: facts=%+v, error=%v", facts, err)
			}
			// Enumeration recognizes the entry even when its target is missing.
			if err := os.Symlink(filepath.Join(dir, "missing-target"), filepath.Join(dir, marker)); err != nil {
				t.Fatal(err)
			}
			facts, err = collectRemainingDirFacts(dir, facts, true, true)
			if err != nil || facts == (dirFacts{}) {
				t.Fatalf("unseen marker %s: facts=%+v, error=%v", marker, facts, err)
			}
		})
	}
	// An unseen higher-priority language marker must not disappear just because
	// a lower-priority marker has already been found.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	facts, err := collectRemainingDirFacts(dir, dirFacts{hasCargoToml: true}, true, true)
	if err != nil || detectLanguage(facts) != "Go" {
		t.Fatalf("unseen Go marker: facts=%+v, error=%v", facts, err)
	}
}

func TestCollectDirFactsLargeDirectoryMarkers(t *testing.T) {
	dir := t.TempDir()
	for i := range 3000 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file-%04d", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	facts, err := collectDirFacts(dir, true, true)
	if err != nil || facts != (dirFacts{}) {
		t.Fatalf("large unmarked directory: facts=%+v, error=%v", facts, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: .git-data\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	facts, err = collectDirFacts(dir, true, true)
	if err != nil || !facts.hasGit || facts.gitIsDir || facts.gitDir != filepath.Join(dir, ".git-data") || detectLanguage(facts) != "Go" {
		t.Fatalf("large marked directory: facts=%+v, error=%v", facts, err)
	}
}
