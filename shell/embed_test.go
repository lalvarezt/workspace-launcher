package shellscripts

import (
	"strings"
	"testing"
)

func TestGeneratedScriptPrelude(t *testing.T) {
	binPath := `/tmp/workspace-launcher$bin"test's\path`
	for _, tt := range []struct {
		name   string
		render func(string, bool) string
		want   string
	}{
		{"bash", Bash, `__workspace_launcher_bin='/tmp/workspace-launcher$bin"test'\''s\path'`},
		{"zsh", Zsh, `__workspace_launcher_bin='/tmp/workspace-launcher$bin"test'\''s\path'`},
		{"fish", Fish, `set -g __workspace_launcher_bin "/tmp/workspace-launcher\$bin\"test's\\path"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			script := tt.render(binPath, false)
			prelude := strings.SplitN(script, "\n", 2)[0]
			if prelude != tt.want {
				t.Fatalf("prelude = %q, want %q", prelude, tt.want)
			}
			if !strings.Contains(script, "workspace-launcher-widget") {
				t.Fatal("missing shell widget")
			}
		})
	}
}

func TestBashScriptUsesAcceptLineRefreshFlow(t *testing.T) {
	script := Bash("/tmp/workspace-launcher", true)
	for _, want := range []string{
		`__workspace_launcher_widget_key='\C-x\C-_W1\a'`,
		`__workspace_launcher_accept_key='\C-x\C-_W0\a'`,
		`accept-line`,
		`$__workspace_launcher_widget_key$__workspace_launcher_accept_key`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("bash script missing %q in %q", want, script)
		}
	}
}

func TestGeneratedScriptBindings(t *testing.T) {
	for _, tt := range []struct {
		name    string
		render  func(string, bool) string
		binding string
	}{
		{"bash", Bash, `bind -m emacs-standard`},
		{"zsh", Zsh, `bindkey -M emacs '^G' workspace-launcher-widget`},
		{"fish", Fish, `bind \cg workspace-launcher-widget`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, bindings := range []bool{false, true} {
				script := tt.render("/tmp/workspace-launcher", bindings)
				if strings.Contains(script, tt.binding) != bindings {
					t.Fatalf("bindings=%t: wrong binding inclusion in script", bindings)
				}
			}
		})
	}
}
