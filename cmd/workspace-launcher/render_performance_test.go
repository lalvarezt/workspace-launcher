package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFieldStyledMatchesFormatting(t *testing.T) {
	for _, text := range []string{"", "repo", "café", "界面", "e\u0301", "  main", "a\x00\t\x7fb", "\xffrepo", strings.Repeat("x", 100)} {
		for _, fieldWidth := range []int{-1, 0, 1, 2, 3, 4, 8, 32, 130} {
			for _, right := range []bool{false, true} {
				for _, styled := range []bool{false, true} {
					want := fitField(text, fieldWidth)
					if right {
						want = fitFieldRight(text, fieldWidth)
					}
					want = paintFieldStyled(styled, cName, want)
					var got strings.Builder
					got.WriteString("prefix\t")
					writeFieldStyled(&got, styled, cName, text, fieldWidth, right)
					if got.String() != "prefix\t"+want {
						t.Fatalf("text=%q width=%d right=%v styled=%v: got %q, want %q", text, fieldWidth, right, styled, got.String(), "prefix\t"+want)
					}
				}
			}
		}
	}
}

func TestDisplayWidthMatchesRuneWidths(t *testing.T) {
	for _, text := range []string{"", "plain ascii", "a\x00\t\x7fb", "café", "界面", "repo-界-e\u0301", "\xffrepo", "\u200d main"} {
		want := 0
		for _, r := range text {
			want += runeDisplayWidth(r)
		}
		if got := displayWidth(text); got != want {
			t.Fatalf("displayWidth(%q)=%d, want %d", text, got, want)
		}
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
			if !remainingDirMarkersAbsent(dir, dirFacts{}, true, true) {
				t.Fatal("empty directory must have no remaining markers")
			}
			// Enumeration recognizes the entry even when its target is missing.
			if err := os.Symlink(filepath.Join(dir, "missing-target"), filepath.Join(dir, marker)); err != nil {
				t.Fatal(err)
			}
			if remainingDirMarkersAbsent(dir, dirFacts{}, true, true) {
				t.Fatalf("unseen marker %s must prevent early termination", marker)
			}
		})
	}
	// An unseen higher-priority language marker must not disappear just because
	// a lower-priority marker has already been found.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if remainingDirMarkersAbsent(dir, dirFacts{hasCargoToml: true}, true, true) {
		t.Fatal("unseen Go marker must preserve the remaining enumeration")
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
