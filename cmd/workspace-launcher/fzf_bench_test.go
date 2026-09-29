package main

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// Include scanning, sorting, picker setup, serialization, and the real fzf
// process. Filter mode removes terminal interaction and human response time.
func BenchmarkLaunchFzf(b *testing.B) {
	fzfPath, err := exec.LookPath("fzf")
	if err != nil {
		b.Skip("fzf is not installed")
	}
	b.Setenv("FZF_DEFAULT_OPTS", "--filter=repo-0999")
	b.Setenv("FZF_DEFAULT_OPTS_FILE", "")
	b.Setenv("XDG_STATE_HOME", b.TempDir())
	root := b.TempDir()
	createBenchWorkspaceRoot(b, root, 1000, false)
	for _, style := range []string{fzfStylePlain, fzfStyleFull} {
		b.Run(style, func(b *testing.B) {
			cfg := benchmarkConfig(root, 8, recencyMtime)
			cfg.fzfStyle = style
			b.ReportAllocs()
			for b.Loop() {
				candidates, err := buildCandidates(cfg)
				if err != nil {
					b.Fatal(err)
				}
				sortCandidates(candidates)
				result, err := pickRepo(cfg, fzfPath, candidates)
				if err != nil {
					b.Fatal(err)
				}
				selected, ok := selectedPath(result.selection)
				if !ok || selected != filepath.Join(root, "repo-0999") {
					b.Fatalf("unexpected fzf selection: %q", result.selection)
				}
				benchPickerSink = result
			}
		})
	}
}
