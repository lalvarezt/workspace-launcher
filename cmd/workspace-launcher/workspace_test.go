package main

import "testing"

func TestResolveCreateRootRequiresConfiguredRoot(t *testing.T) {
	if root, err := resolveCreateRoot(config{}, activeRootAll); err == nil || root != "" {
		t.Fatalf("resolveCreateRoot with no roots = %q, %v", root, err)
	}
}
