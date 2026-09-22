package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPickerFooterActionUsesAFlatCommand(t *testing.T) {
	state := pickerState{
		dir:        "/tmp/workspace-launcher-fzf-test",
		footerFile: "/tmp/workspace-launcher-fzf-test/footer",
	}

	got := pickerFooterAction(state)
	want := "transform-footer(cat '/tmp/workspace-launcher-fzf-test/browse-footer')"
	if got != want {
		t.Fatalf("picker footer action = %q, want %q", got, want)
	}

	got = pickerModalFooterAction(state)
	want = "transform-footer(cat '/tmp/workspace-launcher-fzf-test/footer')"
	if got != want {
		t.Fatalf("picker modal footer action = %q, want %q", got, want)
	}
}

func TestActionMenuTogglesWithAltX(t *testing.T) {
	dir := t.TempDir()
	state := pickerState{
		dir:        dir,
		footerFile: filepath.Join(dir, "footer"),
	}
	if err := os.WriteFile(filepath.Join(dir, "actions.sh"), []byte(buildActionScript(state)), 0o700); err != nil {
		t.Fatalf("write action script: %v", err)
	}
	if err := os.WriteFile(pickerActionPath(state, "action-mode"), []byte(actionModeMenu), 0o600); err != nil {
		t.Fatalf("write action mode: %v", err)
	}

	runAction := func(op string) string {
		t.Helper()
		if err := os.WriteFile(pickerActionPath(state, "action-request"), nil, 0o600); err != nil {
			t.Fatalf("reset action request: %v", err)
		}
		cmd := exec.Command(filepath.Join(dir, "actions.sh"), op, "/tmp/example")
		output, err := cmd.CombinedOutput()
		if err != nil {
			script, _ := os.ReadFile(filepath.Join(dir, "actions.sh"))
			t.Fatalf("run %s action: %v\n%s\nscript:\n%s", op, err, output, script)
		}
		return string(output)
	}

	if got := runAction("menu"); !strings.Contains(got, "enable-search") {
		t.Fatalf("toggle action output = %q, want immediate restore", got)
	}
	request, err := os.ReadFile(pickerActionPath(state, "action-request"))
	if err != nil {
		t.Fatalf("read toggle request: %v", err)
	}
	if string(request) != "cancel" {
		t.Fatalf("toggle request = %q, want cancel", request)
	}

	for _, item := range []struct {
		op       string
		contains string
	}{
		{op: "enter", contains: "ignore"},
		{op: "escape", contains: "enable-search"},
	} {
		if err := os.WriteFile(pickerActionPath(state, "action-mode"), []byte(actionModeMenu), 0o600); err != nil {
			t.Fatalf("reset action mode for %s: %v", item.op, err)
		}
		if got := runAction(item.op); !strings.Contains(got, item.contains) {
			t.Fatalf("%s action output = %q, want %q", item.op, got, item.contains)
		}
		request, err := os.ReadFile(pickerActionPath(state, "action-request"))
		if err != nil {
			t.Fatalf("read %s request: %v", item.op, err)
		}
		if item.op == "enter" && len(request) != 0 {
			t.Fatalf("%s queued request %q, want none", item.op, request)
		}
		if item.op == "escape" && string(request) != "cancel" {
			t.Fatalf("%s queued request %q, want cancel", item.op, request)
		}
	}

	for _, item := range []struct {
		op     string
		prompt string
	}{
		{op: "begin-rename", prompt: "Rename: "},
	} {
		if err := os.WriteFile(pickerActionPath(state, "action-mode"), []byte(actionModeMenu), 0o600); err != nil {
			t.Fatalf("reset action mode for %s: %v", item.op, err)
		}
		got := runAction(item.op)
		if !strings.Contains(got, "disable-search+transform-query(cat '") || !strings.Contains(got, "change-prompt("+item.prompt+")+") {
			t.Fatalf("%s action = %q, want editable non-filtering reference", item.op, got)
		}
	}

	if got := lifecycleActionMenuFooter(); got != "Actions: Alt-R rename | Alt-M move | Alt-D delete | Up/Down scroll files | Esc back" {
		t.Fatalf("menu footer = %q", got)
	}
}

func TestActionModesCanBeReentered(t *testing.T) {
	dir := t.TempDir()
	state := pickerState{
		dir:        dir,
		footerFile: filepath.Join(dir, "footer"),
	}
	if err := os.WriteFile(filepath.Join(dir, "actions.sh"), []byte(buildActionScript(state)), 0o700); err != nil {
		t.Fatalf("write action script: %v", err)
	}
	for name, contents := range map[string]string{
		"action-mode":     actionModeBrowse,
		"action-request":  "",
		"action-target":   "/tmp/example",
		"action-query":    "initial",
		"action-position": "1",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	runAction := func(op string) string {
		t.Helper()
		if err := os.WriteFile(pickerActionPath(state, "action-request"), nil, 0o600); err != nil {
			t.Fatalf("reset action request: %v", err)
		}
		output, err := exec.Command(filepath.Join(dir, "actions.sh"), op, "/tmp/example").CombinedOutput()
		if err != nil {
			script, _ := os.ReadFile(filepath.Join(dir, "actions.sh"))
			t.Fatalf("run %s action: %v\n%s\nscript:\n%s", op, err, output, script)
		}
		return string(output)
	}
	assertMode := func(want string) {
		t.Helper()
		got, err := os.ReadFile(pickerActionPath(state, "action-mode"))
		if err != nil {
			t.Fatalf("read action mode: %v", err)
		}
		if string(got) != want {
			t.Fatalf("action mode = %q, want %q", got, want)
		}
	}

	if got := runAction("menu"); !strings.Contains(got, "disable-search") {
		t.Fatalf("first menu action = %q, want search disabled", got)
	}
	assertMode(actionModeMenu)
	if got := runAction("escape"); !strings.Contains(got, "enable-search") {
		t.Fatalf("menu escape action = %q, want immediate restore", got)
	}
	assertMode(actionModeBrowse)

	if got := runAction("menu"); !strings.Contains(got, "disable-search") {
		t.Fatalf("re-entered menu action = %q, want search disabled", got)
	}
	assertMode(actionModeMenu)
	if got := runAction("menu"); !strings.Contains(got, "enable-search") {
		t.Fatalf("menu toggle action = %q, want immediate restore", got)
	}
	assertMode(actionModeBrowse)

	for _, item := range []struct {
		begin string
		mode  string
		input string
	}{
		{begin: "begin-rename", mode: actionModeRename, input: "example"},
		{begin: "begin-move", mode: actionModeMove},
		{begin: "begin-delete", mode: actionModeDelete},
	} {
		if got := runAction("menu"); !strings.Contains(got, "disable-search") {
			t.Fatalf("%s menu entry = %q, want search disabled", item.begin, got)
		}
		assertMode(actionModeMenu)
		if got := runAction(item.begin); item.mode == actionModeRename {
			if !strings.Contains(got, "disable-search+transform-query(cat '") {
				t.Fatalf("%s action = %q, want editable non-filtering reference", item.begin, got)
			}
			input, err := os.ReadFile(pickerActionPath(state, "action-input"))
			if err != nil {
				t.Fatalf("read %s reference: %v", item.begin, err)
			}
			if string(input) != item.input {
				t.Fatalf("%s reference = %q, want %q", item.begin, input, item.input)
			}
		}
		assertMode(item.mode)
		if got := runAction(item.begin); !strings.Contains(got, "disable-search") {
			t.Fatalf("%s toggle-to-menu = %q, want search disabled", item.begin, got)
		}
		assertMode(actionModeMenu)
		got := runAction(item.begin)
		if item.mode == actionModeDelete {
			if !strings.Contains(got, "transform-footer") {
				t.Fatalf("%s re-entry = %q, want delete footer", item.begin, got)
			}
		} else if item.mode == actionModeMove {
			if !strings.Contains(got, "enable-search") || !strings.Contains(got, "reload-sync(") {
				t.Fatalf("move re-entry = %q, want searchable destinations", got)
			}
		} else if !strings.Contains(got, "disable-search+transform-query(cat '") {
			t.Fatalf("%s re-entry = %q, want editable non-filtering reference", item.begin, got)
		}
		assertMode(item.mode)
		if got := runAction("escape"); !strings.Contains(got, "disable-search") {
			t.Fatalf("%s escape = %q, want action menu", item.begin, got)
		}
		assertMode(actionModeMenu)
		if got := runAction("menu"); !strings.Contains(got, "enable-search") {
			t.Fatalf("%s menu close = %q, want main menu", item.begin, got)
		}
		assertMode(actionModeBrowse)
	}
}

func TestPickerBindsAltXActionToggle(t *testing.T) {
	state := pickerState{dir: "/tmp/workspace-launcher-fzf-test"}
	args := baseFzfArgs(config{}, state)
	hasAltX := false
	hasCtrlX := false
	for _, arg := range args {
		hasAltX = hasAltX || strings.HasPrefix(arg, "--bind=alt-x:transform(")
		hasCtrlX = hasCtrlX || strings.HasPrefix(arg, "--bind=ctrl-x:transform(")
	}
	if !hasAltX {
		t.Fatalf("missing Alt-X action toggle binding in %v", args)
	}
	if hasCtrlX {
		t.Fatalf("unexpected Ctrl-X action toggle binding in %v", args)
	}
}

func TestConsumeActionRequestPreservesNewerTransition(t *testing.T) {
	dir := t.TempDir()
	state := pickerState{dir: dir}
	requestFile := pickerActionPath(state, "action-request")
	if err := os.WriteFile(requestFile, []byte("menu"), 0o600); err != nil {
		t.Fatalf("write newer action request: %v", err)
	}

	runtime := &pickerRuntime{state: state}
	if got := runtime.consumeActionRequest(); got != "menu" {
		t.Fatalf("first request = %q, want menu", got)
	}
	// A repeated transition is still a new request, even with identical text.
	if err := os.WriteFile(requestFile, []byte("menu"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := runtime.consumeActionRequest(); got != "menu" {
		t.Fatalf("second request = %q, want menu", got)
	}
	if got := runtime.consumeActionRequest(); got != "" {
		t.Fatalf("consumed request again: %q", got)
	}
}

func TestActionMenuOpensBeforeTargetMutationValidation(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "workspace")
	if err := os.MkdirAll(filepath.Join(target, ".git", "worktrees", "linked"), 0o700); err != nil {
		t.Fatalf("create linked-worktree target: %v", err)
	}

	dir := t.TempDir()
	state := pickerState{
		dir:        dir,
		footerFile: filepath.Join(dir, "footer"),
	}
	for name, contents := range map[string]string{
		"action-mode":   actionModeMenu,
		"action-target": target,
		"action-query":  "",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	runtime := &pickerRuntime{
		cfg:        config{roots: []string{root}},
		state:      state,
		actionMode: actionModeBrowse,
	}
	if err := runtime.handleActionRequest("menu", make(chan dirtyUpdate), make(chan dirtyBatchDone)); err != nil {
		t.Fatal(err)
	}

	if runtime.actionMode != actionModeMenu {
		t.Fatalf("action mode = %q, want menu", runtime.actionMode)
	}
	if runtime.actionTarget != target {
		t.Fatalf("action target = %q, want %q", runtime.actionTarget, target)
	}
	mode, err := os.ReadFile(filepath.Join(dir, "action-mode"))
	if err != nil {
		t.Fatalf("read action mode: %v", err)
	}
	if string(mode) != actionModeMenu {
		t.Fatalf("stored action mode = %q, want menu", mode)
	}
}

func TestActionRequestUsesModeFileAsSourceOfTruth(t *testing.T) {
	dir := t.TempDir()
	state := pickerState{dir: dir}
	for name, contents := range map[string]string{
		"action-mode":   actionModeRename,
		"action-target": "/tmp/example",
		"action-query":  "initial",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	runtime := &pickerRuntime{
		state:        state,
		actionMode:   actionModeMenu,
		actionTarget: "/tmp/example",
	}
	if err := runtime.handleActionRequest("rename", make(chan dirtyUpdate), make(chan dirtyBatchDone)); err != nil {
		t.Fatal(err)
	}
	if runtime.actionMode != actionModeRename {
		t.Fatalf("action mode after rename request = %q, want rename", runtime.actionMode)
	}

	if err := os.WriteFile(filepath.Join(dir, "action-mode"), []byte(actionModeBrowse), 0o600); err != nil {
		t.Fatalf("write browse action mode: %v", err)
	}
	if err := runtime.handleActionRequest("cancel", make(chan dirtyUpdate), make(chan dirtyBatchDone)); err != nil {
		t.Fatal(err)
	}
	if runtime.actionMode != actionModeBrowse {
		t.Fatalf("action mode after cancel request = %q, want browse", runtime.actionMode)
	}
	if runtime.actionTarget != "" || runtime.actionQuery != "" {
		t.Fatalf("stale action state = target %q, query %q", runtime.actionTarget, runtime.actionQuery)
	}
}

func TestActionRequestLoadsTargetAfterCoalescedTransitions(t *testing.T) {
	for _, mode := range []string{actionModeRename, actionModeMove, actionModeDelete} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			state := pickerState{dir: dir, footerFile: filepath.Join(dir, "footer")}
			script := filepath.Join(dir, "actions.sh")
			if err := os.WriteFile(script, []byte(buildActionScript(state)), 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(t.TempDir(), "selected")
			for _, op := range []string{"menu", "begin-" + mode} {
				cmd := exec.Command(script, op, target)
				cmd.Env = append(os.Environ(), "FZF_QUERY=saved query")
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s: %v\n%s", op, err, output)
				}
			}
			// Both shell transitions complete before the runtime gets a poll.
			runtime := &pickerRuntime{state: state, actionTarget: "/stale/selection"}
			request := runtime.consumeActionRequest()
			if err := runtime.handleActionRequest(request, make(chan dirtyUpdate), make(chan dirtyBatchDone)); err != nil {
				t.Fatal(err)
			}
			if runtime.actionTarget != target {
				t.Fatalf("selected target = %q, want %q", runtime.actionTarget, target)
			}
			if runtime.actionQuery != "saved query" {
				t.Fatalf("saved query = %q", runtime.actionQuery)
			}
		})
	}
}

func TestReloadAndFooterRespectActionMode(t *testing.T) {
	dir := t.TempDir()
	state := pickerState{
		dir:            dir,
		footerFile:     filepath.Join(dir, "footer"),
		filterFile:     filepath.Join(dir, "filter.sh"),
		rootFile:       filepath.Join(dir, "root"),
		candidatesFile: filepath.Join(dir, "candidates"),
	}
	script := filepath.Join(dir, "actions.sh")
	if err := os.WriteFile(script, []byte(buildActionScript(state)), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{actionModeBrowse, actionModeMenu, actionModeRename, actionModeMove, actionModeDelete, actionModeBusy} {
		t.Run(mode, func(t *testing.T) {
			if err := os.WriteFile(pickerActionPath(state, "action-mode"), []byte(mode), 0o600); err != nil {
				t.Fatal(err)
			}
			output, err := exec.Command(script, "reload").CombinedOutput()
			if err != nil {
				t.Fatalf("reload: %v\n%s", err, output)
			}
			if mode == actionModeBrowse {
				want := "reload(" + shellSingleQuote(state.filterFile) + " " + shellSingleQuote(state.rootFile) + " " + shellSingleQuote(state.candidatesFile) + ")"
				if string(output) != want {
					t.Fatalf("reload = %q, want %q", output, want)
				}
			} else if len(output) != 0 {
				t.Fatalf("reload disturbed modal mode: %s", output)
			}
			output, err = exec.Command(script, "footer").CombinedOutput()
			if err != nil {
				t.Fatalf("footer: %v\n%s", err, output)
			}
			want := pickerModalFooterAction(state)
			if mode == actionModeBrowse {
				want = pickerFooterAction(state)
			}
			if string(output) != want {
				t.Fatalf("footer = %q, want %q", output, want)
			}
		})
	}
}

func TestSubmittedActionLocksSelectionUntilProcessed(t *testing.T) {
	for _, mode := range []string{actionModeRename, actionModeMove, actionModeDelete} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			state := pickerState{dir: dir, footerFile: filepath.Join(dir, "footer")}
			script := filepath.Join(dir, "actions.sh")
			if err := os.WriteFile(script, []byte(buildActionScript(state)), 0o700); err != nil {
				t.Fatal(err)
			}
			run := func(op, target string) {
				t.Helper()
				cmd := exec.Command(script, op, target)
				cmd.Env = append(os.Environ(), "FZF_QUERY=new value")
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s: %v\n%s", op, err, output)
				}
			}
			run("menu", "/selected/workspace")
			run("begin-"+mode, "/selected/workspace")
			op := "enter"
			if mode == actionModeDelete {
				op = "confirm"
			}
			run(op, "/selected/workspace")
			// These keys arrive before the runtime's next poll.
			for _, op := range []string{"escape", "cancel", "menu", "begin-delete", "confirm", "enter"} {
				run(op, "/different/workspace")
			}
			runtime := &pickerRuntime{state: state}
			if got := runtime.consumeActionRequest(); got != "submit:"+mode {
				t.Fatalf("pending submission = %q, want submit:%s", got, mode)
			}
			if got, _ := runtime.actionValue("action-target"); got != "/selected/workspace" {
				t.Fatalf("submitted selection changed to %q", got)
			}
			if got, _ := runtime.readActionMode(); got != actionModeBusy {
				t.Fatalf("submitted mode = %q, want busy", got)
			}
		})
	}
}

func TestRootFilterTreatsBackslashesLiterally(t *testing.T) {
	dir := t.TempDir()
	script, rootFile, candidates := filepath.Join(dir, "filter.sh"), filepath.Join(dir, "root"), filepath.Join(dir, "candidates")
	root := `/repos/team\new`
	if err := os.WriteFile(script, []byte(buildFilterCandidatesScript()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rootFile, []byte(root), 0o600); err != nil {
		t.Fatal(err)
	}
	want := root + "/workspace\tworkspace\n"
	if err := os.WriteFile(candidates, []byte(want+"/repos/other/workspace\tother\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(script, rootFile, candidates).CombinedOutput()
	if err != nil || string(output) != want {
		t.Fatalf("filtered rows = %q, %v; want %q", output, err, want)
	}
}
