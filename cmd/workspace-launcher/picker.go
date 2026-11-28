package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

func pickRepo(cfg config, fzfPath string, candidates []candidate) (result pickerResult, err error) {
	if cfg.headlessBench {
		return pickRepoHeadless(cfg, candidates)
	}

	state, err := createPickerState(cfg, candidates)
	if err != nil {
		return pickerResult{}, err
	}
	if state.dir != "" {
		defer func() {
			if cleanupErr := os.RemoveAll(state.dir); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("remove picker state: %w", cleanupErr))
			}
		}()
	}

	args := baseFzfArgs(cfg, state)
	args = append(args, fzfStyleArgs(cfg, state)...)
	cmd := exec.Command(fzfPath, args...)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return pickerResult{}, err
	}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return pickerResult{}, err
	}

	writeErr := writeCandidates(stdin, candidates)
	var runtime *pickerRuntime
	if writeErr == nil && state.listenSocket != "" {
		runtime = newPickerRuntime(cfg, state, candidates)
		runtime.Start()
		defer func() {
			if runtimeErr := runtime.Stop(); runtimeErr != nil {
				if err != nil {
					err = errors.Join(err, runtimeErr)
					return
				}
				// A failed background update must be visible, but must not discard
				// a directory the user successfully selected afterward.
				if _, reportErr := fmt.Fprintf(os.Stderr, "%s: picker update failed: %v\n", appName, runtimeErr); reportErr != nil {
					err = errors.Join(runtimeErr, reportErr)
				}
			}
		}()
	}
	waitErr := cmd.Wait()
	if waitErr == nil || isPickerAbort(waitErr) {
		if created, readErr := os.ReadFile(pickerActionPath(state, "created-path")); readErr == nil && len(created) > 0 {
			return pickerResult{path: string(created)}, nil
		}
	}
	if isPickerAbort(waitErr) {
		if writeErr == nil || isClosedPickerPipe(writeErr) {
			return pickerResult{}, nil
		}
		return pickerResult{}, writeErr
	}
	if waitErr == nil && isClosedPickerPipe(writeErr) {
		writeErr = nil
	}
	if writeErr != nil {
		return pickerResult{}, writeErr
	}
	if waitErr != nil {
		return pickerResult{}, waitErr
	}
	result = parsePickerResult(stdout.String())
	if result == (pickerResult{}) {
		return pickerResult{}, nil
	}
	if result.key == "" {
		if key, err := os.ReadFile(pickerActionPath(state, "action-key")); err == nil {
			result.key = strings.TrimSpace(string(key))
		}
	}
	result.createRoot = readPickerCreateRoot(cfg, state)
	return result, nil
}

func createPickerState(cfg config, candidates []candidate) (_ pickerState, err error) {
	// Lifecycle actions need a listen socket and a small set of request files even
	// when refresh and deferred dirty checks are disabled.
	dir, err := os.MkdirTemp("", "workspace-launcher-fzf-*")
	if err != nil {
		return pickerState{}, err
	}
	// Unix socket addresses have a fixed byte limit, even when TMPDIR accepts
	// much longer paths. Keep all picker files together in a private directory.
	if len(filepath.Join(dir, "fzf.sock")) >= len(syscall.RawSockaddrUnix{}.Path) {
		if err := os.Remove(dir); err != nil {
			return pickerState{}, fmt.Errorf("remove oversized picker socket directory: %w", err)
		}
		dir, err = os.MkdirTemp("/tmp", "workspace-launcher-fzf-*")
		if err != nil {
			return pickerState{}, fmt.Errorf("create short picker socket directory: %w", err)
		}
	}

	created := false
	defer func() {
		if !created {
			if cleanupErr := os.RemoveAll(dir); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("remove incomplete picker state: %w", cleanupErr))
			}
		}
	}()
	state := pickerState{
		dir:            dir,
		rootFile:       filepath.Join(dir, "active-root"),
		footerFile:     filepath.Join(dir, "footer"),
		candidatesFile: filepath.Join(dir, "candidates"),
		filterFile:     filepath.Join(dir, "filter-root.sh"),
	}
	if len(cfg.roots) >= 2 {
		state.cycleFile = filepath.Join(dir, "cycle-root.sh")
	}
	state.refreshFile = filepath.Join(dir, "refresh-request")
	state.listenSocket = filepath.Join(dir, "fzf.sock")

	initialRoot := activeRootAll
	if len(cfg.roots) == 1 {
		initialRoot = cfg.roots[0]
	}
	if err := os.WriteFile(state.rootFile, []byte(initialRoot), 0o600); err != nil {
		return pickerState{}, err
	}
	if err := os.WriteFile(state.footerFile, []byte(createFooterText(cfg, initialRoot)), 0o600); err != nil {
		return pickerState{}, err
	}
	if err := writeCandidateFile(state.candidatesFile, candidates); err != nil {
		return pickerState{}, err
	}
	destinations := make([]candidate, 0, len(cfg.roots))
	for _, root := range cfg.roots {
		destinations = append(destinations, candidate{path: root, display: pickerRootLabel(cfg, root) + "  " + root})
	}
	if err := writeCandidateFile(pickerActionPath(state, "move-roots"), destinations); err != nil {
		return pickerState{}, err
	}
	for name, rows := range map[string][]candidate{
		"action-rename": {{path: "rename", display: "Enter a new directory name above."}},
		"action-delete": {{path: "delete", display: "Move this workspace to recoverable trash. Press Ctrl-Y to confirm."}},
	} {
		if err := writeCandidateFile(pickerActionPath(state, name), rows); err != nil {
			return pickerState{}, err
		}
	}
	if state.refreshFile != "" {
		if err := os.WriteFile(state.refreshFile, nil, 0o600); err != nil {
			return pickerState{}, err
		}
	}
	if err := os.WriteFile(pickerActionPath(state, "files.sh"), []byte(buildFileListingScript(cfg, state)), 0o700); err != nil {
		return pickerState{}, err
	}
	if state.cycleFile != "" {
		if err := os.WriteFile(state.cycleFile, []byte(buildCycleRootScript(cfg)), 0o700); err != nil {
			return pickerState{}, err
		}
	}
	if err := os.WriteFile(state.filterFile, []byte(buildFilterCandidatesScript()), 0o700); err != nil {
		return pickerState{}, err
	}
	for name, contents := range map[string][]byte{
		"action-mode":     []byte(actionModeBrowse),
		"action-request":  nil,
		"action-target":   nil,
		"action-query":    nil,
		"action-input":    nil,
		"created-path":    nil,
		"action-key":      nil,
		"action-position": nil,
		"browse-footer":   []byte(createFooterText(cfg, initialRoot)),
		"browse-nth":      []byte(fzfSearchNth(cfg)),
		"browse-ghost":    []byte(pickerGhostText(cfg, state)),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), contents, 0o600); err != nil {
			return pickerState{}, err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "actions.sh"), []byte(buildActionScript(state)), 0o700); err != nil {
		return pickerState{}, err
	}

	created = true
	return state, nil
}

func baseFzfArgs(cfg config, state pickerState) []string {
	args := []string{
		// Internal callbacks use POSIX shell syntax and must not pay for the
		// user's shell startup on every keypress, result, and label update.
		"--with-shell=/bin/sh -c",
		"--scheme=history",
		"--layout=reverse",
		"--tabstop=1",
		"--info=hidden",
		"--delimiter=\t",
		"--with-nth=5..",
		"--nth=" + fzfSearchNth(cfg),
		"--print-query",
		"--query=" + cfg.initialQuery,
	}
	actionFile := shellSingleQuote(pickerActionPath(state, "actions.sh"))
	args = append(args,
		"--bind=load:transform("+actionFile+" footer)",
		"--bind=resize:execute-silent("+actionFile+" resize)",
		"--bind=result:transform("+actionFile+" result)",
		"--bind=enter:transform("+actionFile+" enter {s1})",
		"--bind=esc:transform("+actionFile+" escape {s1})",
		"--bind=ctrl-e:transform("+actionFile+" edit {s1})",
		"--bind=ctrl-n:transform("+actionFile+" create {s1})",
		"--bind=alt-x:transform("+actionFile+" menu {s1})",
		"--bind=alt-r:transform("+actionFile+" begin-rename {s1})",
		"--bind=alt-m:transform("+actionFile+" begin-move {s1})",
		"--bind=alt-d:transform("+actionFile+" begin-delete {s1})",
		"--bind=ctrl-y:transform("+actionFile+" confirm {s1})",
		"--bind=ctrl-r:transform("+actionFile+" root {s1})",
		"--bind=f5:transform("+actionFile+" refresh {s1})",
	)

	if state.listenSocket != "" {
		args = append(args, "--track", "--id-nth=1", "--listen="+state.listenSocket)
	}

	return args
}

func fzfStyleArgs(cfg config, state pickerState) []string {
	footerText := defaultFooterText()
	if state.footerFile != "" {
		footerText = createFooterText(cfg, activeRootAll)
	}

	ghostText := pickerGhostText(cfg, state)

	switch effectiveFzfStyle(cfg.fzfStyle) {
	case fzfStyleFull:
		return []string{
			"--ansi",
			"--prompt=",
			"--pointer=▌",
			"--color=bg:-1,bg+:#1d252c,fg:#d8d0c4,fg+:#f6efe2",
			"--color=hl:#e0a65b,hl+:#ffd08a,prompt:#8ecfd0,query:#f6efe2,ghost:#6d7d88",
			"--color=border:#50606b,label:#91c7c8,list-border:#5d7282,list-label:#a4d5d6",
			"--color=input-border:#8a6c4f,input-label:#efbf7a,footer-border:#44515c",
			"--color=pointer:#efbf7a,separator:#36434d,scrollbar:#55636e",
			"--ghost=" + ghostText,
			"--input-border",
			"--input-label= Search/New ",
			"--list-border",
			"--list-label= Folders ",
			"--footer=" + footerText,
			"--footer-border=line",
		}
	case fzfStyleMinimal:
		return []string{
			"--ansi",
			"--prompt=",
			"--pointer=▌",
			"--ghost=" + ghostText,
			"--input-border",
			"--input-label= Search/New ",
			"--list-border",
			"--list-label= Folders ",
			"--footer=" + footerText,
			"--footer-border=line",
		}
	case fzfStylePlain:
		return []string{"--ansi", "--list-border=top", "--list-label= Folders "}
	default:
		return nil
	}
}

func pickerGhostText(cfg config, state pickerState) string {
	if effectiveFzfStyle(cfg.fzfStyle) == fzfStylePlain {
		return ""
	}
	text := "Type to filter, Enter to open, Ctrl-E to edit, Ctrl-N to create"
	if state.cycleFile != "" {
		text += ", Ctrl-R to switch root"
	}
	if state.refreshFile != "" {
		text += ", F5 to refresh"
	}
	return text
}

func effectiveFzfStyle(style string) string {
	if style == "" {
		return fzfStyleFull
	}
	return style
}

func fzfSearchNth(cfg config) string {
	// --nth applies to the fields exposed by --with-nth, not the hidden serialized
	// prefix fields. Build the search indexes from the same visible-column
	// definition used to render candidates so search and display stay aligned.
	columns := visibleCandidateColumns(cfg)
	indexes := make([]string, 0, len(columns))
	for i, column := range columns {
		if candidateColumnSearchable(column) {
			indexes = append(indexes, strconv.Itoa(i+1))
		}
	}
	return strings.Join(indexes, ",")
}

func pickRepoHeadless(cfg config, candidates []candidate) (pickerResult, error) {
	query := strings.ToLower(cfg.initialQuery)
	for i := range candidates {
		cand := &candidates[i]
		if query == "" || strings.Contains(candidateSearchText(cand), query) {
			return pickerResult{path: cand.path, createRoot: defaultCreateRoot(cfg)}, nil
		}
	}
	return pickerResult{}, exitCodeError{code: 1}
}

func writeCandidates(w io.WriteCloser, candidates []candidate) error {
	writeErr := writeSerializedCandidates(w, candidates)
	closeErr := w.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func writeSerializedCandidates(w io.Writer, candidates []candidate) error {
	buf := bufio.NewWriterSize(w, 64<<10)
	for i := range candidates {
		cand := &candidates[i]
		for _, field := range [...]string{cand.path, "\t", cand.matchText, "\t\t", cand.branchText, "\t", cand.display} {
			if _, err := buf.WriteString(field); err != nil {
				return err
			}
		}
		if err := buf.WriteByte('\n'); err != nil {
			return err
		}
	}
	return buf.Flush()
}

func writeCandidateFile(path string, candidates []candidate) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	return writeCandidates(file, candidates)
}

func isPickerAbort(err error) bool {
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	return ok && (exitErr.ExitCode() == 1 || exitErr.ExitCode() == 130)
}

func isClosedPickerPipe(err error) bool {
	return errors.Is(err, io.ErrClosedPipe) || errors.Is(err, os.ErrClosed) || errors.Is(err, syscall.EPIPE)
}

func serializeCandidate(cand *candidate) string {
	return cand.path + "\t" + cand.matchText + "\t\t" + cand.branchText + "\t" + cand.display
}

func candidateSearchText(cand *candidate) string {
	if cand.searchText != "" {
		return cand.searchText
	}
	return buildCandidateSearchText(cand.rootText, cand.matchText, cand.branchText)
}

func buildCandidateSearchText(parts ...string) string {
	filtered := parts[:0]
	for _, part := range parts {
		if part != "" {
			filtered = append(filtered, part)
		}
	}
	return strings.ToLower(strings.Join(filtered, " "))
}

func branchSearchText(branch string) string {
	if branch == "" || branch == "-" {
		return ""
	}
	return branch
}

func defaultFooterText() string {
	return "Enter open | Ctrl-E edit | Alt-X actions | Esc quit"
}

func createFooterText(cfg config, root string) string {
	refreshText := ""
	if cfg.refreshEnabled {
		refreshText = " | F5 refresh"
	}
	if len(cfg.roots) < 2 {
		return "Enter open | Ctrl-E edit | Ctrl-N create | Alt-X actions" + refreshText + " | Esc quit"
	}

	return renderFooterRootBadge(cfg, root) + "  Enter open | Ctrl-E edit | Ctrl-N create | Alt-X actions | Ctrl-R switch root" + refreshText + " | Esc quit"
}

func pickerRootLabel(cfg config, root string) string {
	if root == activeRootAll {
		return activeRootAllLabel
	}
	if cfg.rootLabels != nil {
		if label := cfg.rootLabels[root]; label != "" {
			return label
		}
	}
	base := filepath.Base(root)
	if base != "." && base != string(filepath.Separator) && base != "" {
		return base
	}
	return root
}

func buildCycleRootScript(cfg config) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\nset -eu\n")
	b.WriteString("root_file=$1\n")
	b.WriteString("footer_file=$2\n")
	b.WriteString("mode_file=${3-}\n")
	b.WriteString("if [ -n \"$mode_file\" ] && [ -f \"$mode_file\" ] && [ \"$(cat \"$mode_file\")\" != " + shellSingleQuote(actionModeBrowse) + " ]; then exit 0; fi\n")
	fmt.Fprintf(&b, "current=%s\n", shellSingleQuote(activeRootAll))
	b.WriteString("if [ -f \"$root_file\" ]; then\n")
	b.WriteString("  current=$(cat \"$root_file\")\n")
	b.WriteString("fi\n")
	b.WriteString("case \"$current\" in\n")
	fmt.Fprintf(&b, "  %s)\n", shellSingleQuote(activeRootAll))
	fmt.Fprintf(&b, "    next_root=%s\n", shellSingleQuote(cfg.roots[0]))
	fmt.Fprintf(&b, "    next_footer=%s\n", shellSingleQuote(createFooterText(cfg, cfg.roots[0])))
	b.WriteString("    ;;\n")
	for i, root := range cfg.roots {
		nextRoot := activeRootAll
		if i < len(cfg.roots)-1 {
			nextRoot = cfg.roots[i+1]
		}
		fmt.Fprintf(&b, "  %s)\n", shellSingleQuote(root))
		fmt.Fprintf(&b, "    next_root=%s\n", shellSingleQuote(nextRoot))
		fmt.Fprintf(&b, "    next_footer=%s\n", shellSingleQuote(createFooterText(cfg, nextRoot)))
		b.WriteString("    ;;\n")
	}
	fmt.Fprintf(&b, "  *)\n    next_root=%s\n    next_footer=%s\n    ;;\n", shellSingleQuote(activeRootAll), shellSingleQuote(createFooterText(cfg, activeRootAll)))
	b.WriteString("esac\n")
	b.WriteString("printf '%s' \"$next_root\" > \"$root_file\"\n")
	b.WriteString("printf '%s' \"$next_footer\" > \"$footer_file\"\n")
	return b.String()
}

func buildActionScript(state pickerState) string {
	modeFile := pickerActionPath(state, "action-mode")
	requestFile := pickerActionPath(state, "action-request")
	targetFile := pickerActionPath(state, "action-target")
	queryFile := pickerActionPath(state, "action-query")
	inputFile := pickerActionPath(state, "action-input")
	keyFile := pickerActionPath(state, "action-key")
	positionFile := pickerActionPath(state, "action-position")
	moveFile := pickerActionPath(state, "move-candidates")
	actionFooterFile := state.footerFile
	browseFooterAction := pickerFooterAction(state)
	modalFooterAction := pickerModalFooterAction(state)
	listLabelAction := "transform-list-label(" + shellSingleQuote(pickerActionPath(state, "actions.sh")) + " list-label)"
	reloadAction := "transform(" + shellSingleQuote(pickerActionPath(state, "actions.sh")) + " reload)"
	rootAction := "ignore"
	if state.cycleFile != "" {
		rootAction = "execute-silent(" + shellSingleQuote(state.cycleFile) + " " + shellSingleQuote(state.rootFile) + " " + shellSingleQuote(pickerActionPath(state, "browse-footer")) + " " + shellSingleQuote(modeFile) + ")+reload(" + shellSingleQuote(state.filterFile) + " " + shellSingleQuote(state.rootFile) + " " + shellSingleQuote(state.candidatesFile) + ")+" + browseFooterAction
	}

	var b strings.Builder
	b.WriteString("#!/bin/sh\nset -eu\n")
	b.WriteString("op=${1-}\n")
	b.WriteString("target=${2-}\n")
	fmt.Fprintf(&b, "mode_file=%s\n", shellSingleQuote(modeFile))
	fmt.Fprintf(&b, "request_file=%s\n", shellSingleQuote(requestFile))
	fmt.Fprintf(&b, "target_file=%s\n", shellSingleQuote(targetFile))
	fmt.Fprintf(&b, "query_file=%s\n", shellSingleQuote(queryFile))
	fmt.Fprintf(&b, "input_file=%s\n", shellSingleQuote(inputFile))
	fmt.Fprintf(&b, "key_file=%s\n", shellSingleQuote(keyFile))
	fmt.Fprintf(&b, "footer_file=%s\n", shellSingleQuote(actionFooterFile))
	fmt.Fprintf(&b, "move_file=%s\n", shellSingleQuote(moveFile))
	fmt.Fprintf(&b, "restore_target_file=%s\n", shellSingleQuote(pickerActionPath(state, "restore-target")))
	// read assigns the value even when these single-line files have no newline.
	// Avoid spawning cat for state that every callback needs.
	b.WriteString("mode=browse\nif [ -f \"$mode_file\" ]; then IFS= read -r mode < \"$mode_file\" || :; fi\n")
	b.WriteString(`write_file() {
  value=$1
  path=$2
  tmp="$path.tmp.$$"
  printf '%s' "$value" > "$tmp"
  mv -f "$tmp" "$path"
}
request() {
  write_file "$1" "$request_file"
}
submit_action() {
  case "$mode" in
    rename) status='Renaming workspace...' ;;
    move) status='Moving workspace...' ;;
    delete) status='Moving workspace to trash...' ;;
  esac
  write_file "$status" "$footer_file"
  write_file busy "$mode_file"
  request "submit:$mode"
}
`)

	fmt.Fprintf(&b, "footer_action=%s\n", shellSingleQuote(modalFooterAction))
	b.WriteString("create_action() {\n")
	b.WriteString("  write_file \"${FZF_QUERY-}\" \"$input_file\"\n")
	fmt.Fprintf(&b, "  write_file \"$(cat %s)\" %s\n", shellSingleQuote(state.rootFile), shellSingleQuote(pickerActionPath(state, "create-root")))
	b.WriteString("  write_file 'Creating workspace...' \"$footer_file\"\n  write_file busy \"$mode_file\"\n  request create\n  printf '%s' \"$footer_action\"\n}\n")
	b.WriteString("restore_action() {\n")
	fmt.Fprintf(&b, "  browse_nth='..'\n  if [ -f %s ]; then IFS= read -r browse_nth < %s || :; fi\n", shellSingleQuote(pickerActionPath(state, "browse-nth")), shellSingleQuote(pickerActionPath(state, "browse-nth")))
	// Change labels before a tracked reload, which can defer prompt redraws.
	b.WriteString("  printf '%s' \"change-prompt()+change-input-label( Search/New )+change-header()+change-nth($browse_nth)+\"\n")
	fmt.Fprintf(&b, "  printf '%%s' %s\n", shellSingleQuote("transform-ghost(cat "+shellSingleQuote(pickerActionPath(state, "browse-ghost"))+")+"))
	fmt.Fprintf(&b, "  position=$(cat %s 2>/dev/null || printf '1')\n", shellSingleQuote(positionFile))
	b.WriteString("  case \"$position\" in ''|*[!0-9]*) position=1;; esac\n")
	fmt.Fprintf(&b, "  printf '%%s' \"transform-query(cat %s)+pos($position)+enable-search+%s+%s\"\n", shellSingleQuote(queryFile), reloadAction, browseFooterAction)
	b.WriteString("}\n")
	b.WriteString("menu_action() {\n")
	b.WriteString("  write_file '' \"$restore_target_file\"\n")
	fmt.Fprintf(&b, "  write_file %s \"$mode_file\"\n", shellSingleQuote(actionModeMenu))
	fmt.Fprintf(&b, "  write_file %s \"$footer_file\"\n", shellSingleQuote(lifecycleActionMenuFooter()))
	b.WriteString("  request menu\n")
	fmt.Fprintf(&b, "  if [ \"$mode\" = browse ]; then write_file off %s; printf '%%s' 'toggle-track+'; fi\n", shellSingleQuote(pickerActionPath(state, "tracking")))
	fmt.Fprintf(&b, "  printf '%%s' %s\n", shellSingleQuote("change-prompt()+change-query()+change-input-label( Actions )+change-ghost(Workspace files; use Alt-R, Alt-M or Alt-D)+disable-search+change-nth(..)+reload("+shellSingleQuote(pickerActionPath(state, "files.sh"))+")+"+listLabelAction+"+"+modalFooterAction))
	b.WriteString("}\n")
	b.WriteString("leave_action() {\n")
	b.WriteString("  write_file \"$(cat \"$target_file\")\" \"$restore_target_file\"\n")
	fmt.Fprintf(&b, "  write_file %s \"$mode_file\"\n", shellSingleQuote(actionModeBrowse))
	fmt.Fprintf(&b, "  request cancel\n  write_file '' %s\n  printf '%%s' 'toggle-track+'\n  restore_action\n", shellSingleQuote(pickerActionPath(state, "tracking")))
	b.WriteString("}\n")
	b.WriteString("case \"$op\" in\n")
	fmt.Fprintf(&b, "  restore-tracking)\n    if [ -s %s ]; then write_file '' %s; printf '%%s' toggle-track; fi\n    ;;\n", shellSingleQuote(pickerActionPath(state, "tracking")), shellSingleQuote(pickerActionPath(state, "tracking")))
	fmt.Fprintf(&b, "  resize)\n    write_file \"${FZF_COLUMNS-}\" %s\n    ;;\n", shellSingleQuote(pickerActionPath(state, "resize-columns")))
	b.WriteString("  list-label)\n    case \"$mode\" in\n      browse) printf ' Folders (%s) ' \"${FZF_MATCH_COUNT-0}\" ;;\n      move) printf ' Destinations (%s) | %s ' \"${FZF_MATCH_COUNT-0}\" \"$(cat \"$target_file\")\" ;;\n      *) printf ' %s ' \"$(cat \"$target_file\")\" ;;\n    esac\n    ;;\n")
	b.WriteString("  result)\n")
	// Only browse and move have counts that change with results. Keep arbitrary
	// workspace paths in transform output, never interpolate them as actions.
	b.WriteString("    case \"$mode\" in\n      browse)\n        count=${FZF_MATCH_COUNT-0}\n        case \"$count\" in ''|*[!0-9]*) count=0 ;; esac\n        printf 'change-list-label( Folders (%s) )' \"$count\"\n        ;;\n")
	fmt.Fprintf(&b, "      move) printf '%%s' %s ;;\n      *) printf '%%s' ignore ;;\n    esac\n", shellSingleQuote("transform-list-label("+shellSingleQuote(pickerActionPath(state, "actions.sh"))+" list-label)"))
	// Only materialize matched rows while restoring a saved selection.
	fmt.Fprintf(&b, "    if [ -s \"$restore_target_file\" ]; then printf '%%s' %s; fi\n    ;;\n", shellSingleQuote("+transform("+shellSingleQuote(pickerActionPath(state, "actions.sh"))+" restore-selection {*f})"))
	b.WriteString("  restore-selection)\n")
	b.WriteString("    if [ -s \"$restore_target_file\" ] && [ -n \"$target\" ] && { [ \"$mode\" = menu ] || [ \"$mode\" = browse ]; }; then\n")
	b.WriteString("      position=$(WORKSPACE_LAUNCHER_RESTORE_TARGET=\"$(cat \"$restore_target_file\")\" awk -F '\\t' '$1 == ENVIRON[\"WORKSPACE_LAUNCHER_RESTORE_TARGET\"] { print NR; exit }' \"$target\")\n")
	b.WriteString("      if [ -n \"$position\" ]; then write_file '' \"$restore_target_file\"; printf 'pos(%s)' \"$position\"; fi\n    fi\n    ;;\n")
	b.WriteString("  footer)\n")
	fmt.Fprintf(&b, "    if [ \"$mode\" = browse ]; then printf '%%s' %s; else printf '%%s' %s; fi\n    ;;\n", shellSingleQuote(browseFooterAction), shellSingleQuote(modalFooterAction))
	b.WriteString("  reload)\n")
	reload := "reload(" + shellSingleQuote(state.filterFile) + " " + shellSingleQuote(state.rootFile) + " " + shellSingleQuote(state.candidatesFile) + ")"
	fmt.Fprintf(&b, "    if [ \"$mode\" = browse ]; then printf '%%s' %s; fi\n    ;;\n", shellSingleQuote(reload))
	b.WriteString("  menu)\n")
	b.WriteString("    case \"$mode\" in\n")
	b.WriteString("      browse)\n")
	b.WriteString("        if [ -z \"$target\" ]; then write_file " + shellSingleQuote(lifecycleErrorFooter("No directory selected")) + " \"$footer_file\"; printf '%s' \"$footer_action\"; exit 0; fi\n")
	b.WriteString("        write_file \"$target\" \"$target_file\"\n")
	b.WriteString("        write_file '' \"$restore_target_file\"\n")
	b.WriteString("        write_file \"${FZF_QUERY-}\" \"$query_file\"\n")
	fmt.Fprintf(&b, "        write_file \"${FZF_POS-1}\" %s\n", shellSingleQuote(pickerActionPath(state, "action-position")))
	b.WriteString("        menu_action\n        ;;\n")
	b.WriteString("      menu) leave_action ;;\n")
	b.WriteString("      rename|move|delete) menu_action ;;\n")
	b.WriteString("      *) printf '%s' ignore ;;\n")
	b.WriteString("    esac\n    ;;")
	b.WriteByte('\n')

	b.WriteString("  begin-rename)\n    if [ \"$mode\" = menu ]; then\n")
	b.WriteString("      write_file rename \"$mode_file\"\n")
	fmt.Fprintf(&b, "      write_file %s \"$footer_file\"\n", shellSingleQuote(lifecycleRenameFooter()))
	fmt.Fprintf(&b, "      current_value=$(cat %s 2>/dev/null || true)\n", shellSingleQuote(targetFile))
	b.WriteString("      current_value=${current_value##*/}\n")
	fmt.Fprintf(&b, "      write_file \"$current_value\" %s\n", shellSingleQuote(inputFile))
	b.WriteString("      request rename\n")
	fmt.Fprintf(&b, "      printf '%%s' %s\n", shellSingleQuote("disable-search+transform-query(cat "+shellSingleQuote(inputFile)+")+change-prompt(Rename: )+change-input-label( Rename )+change-ghost(New directory name)+reload-sync(cat "+shellSingleQuote(pickerActionPath(state, "action-rename"))+")+"+listLabelAction+"+"+modalFooterAction))
	b.WriteString("    elif [ \"$mode\" = rename ]; then menu_action; else printf '%s' ignore; fi\n    ;;\n")

	b.WriteString("  begin-move)\n")
	b.WriteString("    if [ \"$mode\" = menu ]; then\n")
	fmt.Fprintf(&b, "      locked_target=$(cat %s)\n", shellSingleQuote(targetFile))
	fmt.Fprintf(&b, "      if [ -f %s ]; then\n", shellSingleQuote(pickerActionPath(state, "move-roots")))
	fmt.Fprintf(&b, "        WORKSPACE_LAUNCHER_MOVE_TARGET=\"$locked_target\" awk -F '\\t' 'BEGIN { target = ENVIRON[\"WORKSPACE_LAUNCHER_MOVE_TARGET\"]; parent = target; sub(/\\/[^/]*$/, \"\", parent); if (parent == \"\") parent = \"/\" } $1 != parent && $1 != target && index($1, target \"/\") != 1 { print }' %s > \"$move_file\"\n", shellSingleQuote(pickerActionPath(state, "move-roots")))
	b.WriteString("      else : > \"$move_file\"; fi\n")
	b.WriteString("      write_file move \"$mode_file\"\n")
	fmt.Fprintf(&b, "      if [ -s \"$move_file\" ]; then write_file %s \"$footer_file\"; else write_file %s \"$footer_file\"; fi\n", shellSingleQuote(lifecycleMoveFooter()), shellSingleQuote("Move: no other configured roots | Esc back"))
	b.WriteString("      request move\n")
	fmt.Fprintf(&b, "      printf '%%s' %s\n", shellSingleQuote("change-query()+change-nth(..)+enable-search+change-prompt(Move: )+change-input-label( Move )+change-ghost(Type to filter destination roots)+reload-sync(cat "+shellSingleQuote(moveFile)+")+"+modalFooterAction))
	b.WriteString("    elif [ \"$mode\" = move ]; then menu_action; else printf '%s' ignore; fi\n    ;;\n")

	b.WriteString("  begin-delete)\n")
	b.WriteString("    if [ \"$mode\" = " + shellSingleQuote(actionModeMenu) + " ]; then\n")
	fmt.Fprintf(&b, "      write_file %s \"$footer_file\"\n", shellSingleQuote(lifecycleDeleteFooter()))
	fmt.Fprintf(&b, "      write_file %s \"$mode_file\"\n", shellSingleQuote(actionModeDelete))
	b.WriteString("      request delete\n")
	fmt.Fprintf(&b, "      printf '%%s' %s\n", shellSingleQuote("change-input-label( Delete )+change-ghost(Ctrl-Y confirms deletion; Esc goes back)+reload-sync(cat "+shellSingleQuote(pickerActionPath(state, "action-delete"))+")+"+listLabelAction+"+"+modalFooterAction))
	b.WriteString("    elif [ \"$mode\" = " + shellSingleQuote(actionModeDelete) + " ]; then\n")
	b.WriteString("      menu_action\n")
	b.WriteString("    else\n      printf '%s' ignore\n    fi\n    ;;")
	b.WriteByte('\n')

	b.WriteString("  submit)\n")
	b.WriteString("    case \"$mode\" in\n")
	b.WriteString("      rename) write_file \"${FZF_QUERY-}\" \"$input_file\"; submit_action; printf '%s' \"$footer_action\" ;;\n")
	b.WriteString("      move) if [ -n \"$target\" ]; then write_file \"$target\" \"$input_file\"; submit_action; fi; printf '%s' \"$footer_action\" ;;\n")
	b.WriteString("      menu) leave_action ;;")
	b.WriteByte('\n')
	b.WriteString("      *) printf '%s' ignore ;;")
	b.WriteByte('\n')
	b.WriteString("    esac\n    ;;")
	b.WriteByte('\n')

	b.WriteString("  confirm)\n")
	b.WriteString("    if [ \"$mode\" = " + shellSingleQuote(actionModeDelete) + " ]; then submit_action; printf '%s' \"$footer_action\"; else printf '%s' ignore; fi\n    ;;")
	b.WriteByte('\n')
	b.WriteString("  cancel)\n")
	b.WriteString("    case \"$mode\" in menu|rename|move|delete) leave_action ;; *) printf '%s' ignore ;; esac\n    ;;")
	b.WriteByte('\n')

	b.WriteString("  enter)\n")
	b.WriteString("    case \"$mode\" in\n")
	b.WriteString("      browse) if [ -n \"$target\" ]; then printf '%s' accept; else create_action; fi ;;")
	b.WriteByte('\n')
	b.WriteString("      menu) printf '%s' ignore ;;")
	b.WriteByte('\n')
	b.WriteString("      rename) write_file \"${FZF_QUERY-}\" \"$input_file\"; submit_action; printf '%s' \"$footer_action\" ;;\n")
	b.WriteString("      move) if [ -n \"$target\" ]; then write_file \"$target\" \"$input_file\"; submit_action; fi; printf '%s' \"$footer_action\" ;;\n")
	b.WriteString("      *) printf '%s' ignore ;;")
	b.WriteByte('\n')
	b.WriteString("    esac\n    ;;")
	b.WriteByte('\n')

	b.WriteString("  escape)\n")
	b.WriteString("    case \"$mode\" in\n      browse) printf '%s' abort ;;\n      menu) leave_action ;;\n      rename|move|delete) menu_action ;;\n      *) printf '%s' ignore ;;\n    esac\n")
	b.WriteString("    ;;")
	b.WriteByte('\n')

	for _, item := range []struct {
		op  string
		key string
	}{
		{op: "edit", key: "ctrl-e"},
	} {
		fmt.Fprintf(&b, "  %s)\n", item.op)
		b.WriteString("    if [ \"$mode\" = " + shellSingleQuote(actionModeBrowse) + " ]; then\n")
		fmt.Fprintf(&b, "      write_file %s \"$key_file\"\n", shellSingleQuote(item.key))
		b.WriteString("      printf '%s' accept\n")
		b.WriteString("    else\n      printf '%s' ignore\n    fi\n    ;;")
		b.WriteByte('\n')
	}
	b.WriteString("  create)\n    if [ \"$mode\" = browse ]; then create_action; else printf '%s' ignore; fi\n    ;;\n")

	b.WriteString("  root)\n")
	b.WriteString("    if [ \"$mode\" = " + shellSingleQuote(actionModeBrowse) + " ]; then printf '%s' " + shellSingleQuote(rootAction) + "; else printf '%s' ignore; fi\n")
	b.WriteString("    ;;")
	b.WriteByte('\n')
	b.WriteString("  refresh)\n")
	b.WriteString("    if [ \"$mode\" = " + shellSingleQuote(actionModeBrowse) + " ]; then printf 1 > " + shellSingleQuote(state.refreshFile) + "; fi\n")
	b.WriteString("    printf '%s' ignore\n")
	b.WriteString("    ;;")
	b.WriteString("\n  *) printf '%s' ignore\n    ;;")
	b.WriteByte('\n')
	b.WriteString("esac\n")
	return b.String()
}

func buildFilterCandidatesScript() string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\nset -eu\n")
	b.WriteString("root_file=$1\n")
	b.WriteString("candidates_file=$2\n")
	fmt.Fprintf(&b, "active_root=%s\n", shellSingleQuote(activeRootAll))
	b.WriteString("if [ -f \"$root_file\" ]; then\n")
	b.WriteString("  active_root=$(cat \"$root_file\")\n")
	b.WriteString("fi\n")
	fmt.Fprintf(&b, "if [ \"$active_root\" = %s ]; then\n", shellSingleQuote(activeRootAll))
	b.WriteString("  cat \"$candidates_file\"\n")
	b.WriteString("  exit 0\n")
	b.WriteString("fi\n")
	// The scanner lists direct children, including when configured roots overlap.
	// Match their parent so the visible rows and the runtime's refresh agree.
	b.WriteString("WORKSPACE_LAUNCHER_FILTER_ROOT=\"$active_root\" awk -F '\\t' 'BEGIN { root = ENVIRON[\"WORKSPACE_LAUNCHER_FILTER_ROOT\"]; prefix = root == \"/\" ? root : root \"/\" } index($1, prefix) == 1 && substr($1, length(prefix) + 1) ~ /^[^/]+$/ { print }' \"$candidates_file\"\n")
	return b.String()
}

func shellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func readPickerCreateRoot(cfg config, state pickerState) string {
	if root := readConfiguredPickerRoot(state.rootFile, cfg.roots); root != "" {
		return root
	}
	return defaultCreateRoot(cfg)
}

func readConfiguredPickerRoot(path string, roots []string) string {
	content, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	root := string(content)
	if root == activeRootAll || slices.Contains(roots, root) {
		return root
	}
	return ""
}

func parsePickerResult(result string) pickerResult {
	result = strings.TrimRight(result, "\n")
	if result == "" {
		return pickerResult{}
	}

	lines := strings.Split(result, "\n")
	if len(lines) == 1 {
		if path := pickerRowPath(lines[0]); path != "" {
			return pickerResult{path: path}
		}
		return pickerResult{query: lines[0]}
	}

	parsed := pickerResult{query: lines[0]}
	lines = lines[1:]
	if lines[0] == "" || isPickerKey(lines[0]) {
		parsed.key = lines[0]
		lines = lines[1:]
	}
	if len(lines) > 0 {
		parsed.path = pickerRowPath(lines[0])
		if parsed.path == "" && parsed.query == "" && parsed.key == "" {
			parsed.query = lines[0]
		}
	}
	return parsed
}

func pickerRowPath(row string) string {
	path, _, found := strings.Cut(row, "\t")
	if !found {
		return ""
	}
	return path
}

func isPickerKey(key string) bool {
	switch key {
	case "ctrl-e", "ctrl-n":
		return true
	default:
		return false
	}
}
