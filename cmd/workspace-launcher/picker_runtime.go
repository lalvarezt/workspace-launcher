package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	pickerPollInterval        = 50 * time.Millisecond
	pickerFlushInterval       = 75 * time.Millisecond
	pickerReloadSettleTimeout = 50 * time.Millisecond
)

type dirtyUpdate struct {
	generation uint64
	path       string
	dirty      bool
	status     dirtyStatus
}

type dirtyBatchDone struct {
	generation uint64
}

type dirtyJob struct {
	path string
}

type pickerRuntime struct {
	cfg            config
	state          pickerState
	candidates     []candidate
	candidateIndex map[string]int
	changedRows    []bool
	renderedWidths [5]int
	renderedCols   int
	layoutDetails  []repoDetails

	mu           sync.RWMutex
	ctx          context.Context
	cancel       context.CancelFunc
	done         chan struct{}
	err          error // Written by the loop and read only after done closes.
	statusCancel context.CancelFunc
	statusWG     sync.WaitGroup

	activeRoot   string
	generation   uint64
	actionMode   string
	actionTarget string
	actionQuery  string
}

func newPickerRuntime(cfg config, state pickerState, candidates []candidate) *pickerRuntime {
	if state.listenSocket == "" {
		return nil
	}

	initial := make([]candidate, len(candidates))
	copy(initial, candidates)
	return &pickerRuntime{
		cfg:        cfg,
		state:      state,
		candidates: initial,
		activeRoot: readActivePickerRoot(state.rootFile, cfg),
		actionMode: actionModeBrowse,
	}
}

func (r *pickerRuntime) Start() {
	r.ctx, r.cancel = context.WithCancel(context.Background())
	r.done = make(chan struct{})
	go r.loop()
}

func (r *pickerRuntime) Stop() error {
	if r == nil || r.cancel == nil {
		return nil
	}
	r.cancel()
	<-r.done
	return r.err
}

func (r *pickerRuntime) recordError(err error) {
	if r.err == nil && err != nil && err != context.Canceled {
		r.err = err
	}
}

func (r *pickerRuntime) loop() {
	defer close(r.done)

	updates := make(chan dirtyUpdate, 128)
	done := make(chan dirtyBatchDone, 2)
	pollTicker := time.NewTicker(pickerPollInterval)
	flushTicker := time.NewTicker(pickerFlushInterval)
	defer pollTicker.Stop()
	defer flushTicker.Stop()

	r.startDirtyStatus(updates, done, false)
	pendingFlush := false

	for {
		select {
		case <-r.ctx.Done():
			r.stopDirtyStatus()
			return
		case update := <-updates:
			if update.generation != r.generation {
				continue
			}
			if r.applyDirtyUpdate(update) {
				pendingFlush = true
			}
		case finished := <-done:
			if finished.generation != r.generation {
				continue
			}
			if pendingFlush {
				err := r.flushCandidates("Git status ready")
				r.recordError(err)
				pendingFlush = err != nil
			} else {
				r.recordError(r.setFooter("Git status ready"))
			}
		case <-flushTicker.C:
			if pendingFlush {
				err := r.flushCandidates()
				r.recordError(err)
				pendingFlush = err != nil
			}
		case <-pollTicker.C:
			if request := r.consumeActionRequest(); request != "" {
				if err := r.handleActionRequest(request, updates, done); err != nil {
					r.recordError(errors.Join(err, r.restoreLifecycleAction("Action failed: "+err.Error())))
				}
			}
			if !r.modalActive() {
				root := readActivePickerRoot(r.state.rootFile, r.cfg)
				if root != "" && root != r.activeRoot {
					r.activeRoot = root
					r.startDirtyStatus(updates, done, true)
					pendingFlush = false
				}
				if r.consumeRefreshRequest() {
					r.refreshActiveRoot(updates, done)
					pendingFlush = false
				}
			}
			if r.updateColumns() {
				pendingFlush = true
			}
		}
	}
}

func (r *pickerRuntime) updateColumns() bool {
	data, err := os.ReadFile(pickerActionPath(r.state, "resize-columns"))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			r.recordError(fmt.Errorf("read picker dimensions: %w", err))
		}
		return false
	}
	cols, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || cols <= 0 || cols == r.cfg.cols {
		return false
	}
	r.cfg.cols = cols
	return true
}

func (r *pickerRuntime) startDirtyStatus(updates chan<- dirtyUpdate, done chan<- dirtyBatchDone, refreshRows bool) {
	r.stopDirtyStatus()
	r.generation++
	generation := r.generation

	if r.cfg.gitDirty && r.cfg.deferGitDirty {
		if refreshRows && r.markPending(r.activeRoot) {
			r.recordError(r.flushCandidates())
		}
		r.recordError(r.setFooter("Checking git status"))
	}

	if !r.cfg.gitDirty || !r.cfg.deferGitDirty {
		return
	}

	jobs := r.dirtyJobsForRoot(r.activeRoot)
	statusCtx, cancel := context.WithCancel(r.ctx)
	r.statusCancel = cancel
	r.statusWG.Add(1)
	go func() {
		defer r.statusWG.Done()
		runDirtyStatus(statusCtx, r.cfg.jobs, generation, jobs, updates, done)
	}()
}

func (r *pickerRuntime) stopDirtyStatus() {
	if r.statusCancel == nil {
		return
	}
	r.statusCancel()
	r.statusWG.Wait()
	r.statusCancel = nil
}

func runDirtyStatus(ctx context.Context, jobs int, generation uint64, entries []dirtyJob, updates chan<- dirtyUpdate, done chan<- dirtyBatchDone) {
	if len(entries) == 0 {
		select {
		case done <- dirtyBatchDone{generation: generation}:
		case <-ctx.Done():
		}
		return
	}

	workerCount := jobs
	if workerCount < 1 {
		workerCount = 1
	}
	if workerCount > len(entries) {
		workerCount = len(entries)
	}

	var next int
	var nextMu sync.Mutex
	var workers sync.WaitGroup
	workers.Add(workerCount)
	for range workerCount {
		go func() {
			defer workers.Done()
			for {
				nextMu.Lock()
				if next >= len(entries) {
					nextMu.Unlock()
					return
				}
				entry := entries[next]
				next++
				nextMu.Unlock()

				dirty, status := readDirtyStatus(ctx, entry.path)
				select {
				case updates <- dirtyUpdate{generation: generation, path: entry.path, dirty: dirty, status: status}:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	workers.Wait()
	select {
	case done <- dirtyBatchDone{generation: generation}:
	case <-ctx.Done():
	}
}

func (r *pickerRuntime) applyDirtyUpdate(update dirtyUpdate) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.candidateIndex == nil {
		r.candidateIndex = make(map[string]int, len(r.candidates))
		for i := range r.candidates {
			path := r.candidates[i].path
			if _, exists := r.candidateIndex[path]; !exists {
				r.candidateIndex[path] = i
			}
		}
	}
	i, ok := r.candidateIndex[update.path]
	if !ok {
		return false
	}
	detail := r.candidates[i].detail
	if detail == nil || !detail.git.present {
		return false
	}
	detail.git.dirty = update.dirty
	detail.git.dirtyStatus = update.status
	r.markRowChanged(i)
	return true
}

// Called with r.mu held. Only status updates change rows between refreshes.
func (r *pickerRuntime) markRowChanged(i int) {
	if len(r.changedRows) != len(r.candidates) {
		r.changedRows = make([]bool, len(r.candidates))
	}
	r.changedRows[i] = true
}

func (r *pickerRuntime) markPending(root string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	changed := false
	for i := range r.candidates {
		if !candidateBelongsToRoot(&r.candidates[i], root) || r.candidates[i].detail == nil || !r.candidates[i].detail.git.present {
			continue
		}
		detail := r.candidates[i].detail
		if detail.git.dirtyStatus == dirtyStatusPending && !detail.git.dirty {
			continue
		}
		detail.git.dirty = false
		detail.git.dirtyStatus = dirtyStatusPending
		r.markRowChanged(i)
		changed = true
	}
	return changed
}

func (r *pickerRuntime) dirtyJobsForRoot(root string) []dirtyJob {
	r.mu.RLock()
	defer r.mu.RUnlock()
	jobs := make([]dirtyJob, 0, len(r.candidates))
	for i := range r.candidates {
		candidate := &r.candidates[i]
		if candidateBelongsToRoot(candidate, root) && candidate.detail != nil && candidate.detail.git.present {
			jobs = append(jobs, dirtyJob{path: candidate.path})
		}
	}
	return jobs
}

func (r *pickerRuntime) flushCandidates(footerStatus ...string) error {
	r.mu.Lock()
	recomputeLayout := r.renderedWidths == [5]int{} || r.renderedCols != r.cfg.cols || len(r.layoutDetails) != len(r.candidates)
	if len(r.layoutDetails) != len(r.candidates) {
		r.layoutDetails = make([]repoDetails, len(r.candidates))
	}
	details := r.layoutDetails
	for i, changed := range r.changedRows {
		if !changed || i >= len(r.candidates) {
			continue
		}
		detail := r.candidates[i].detail
		if detail == nil {
			recomputeLayout = true
			continue
		}
		old := &details[i]
		// Dirty status changes color, not field width. Recompute dimensions
		// only when content affecting width changes, or after resize/refresh.
		if old.child.name != detail.child.name || old.ageText != detail.ageText || old.epoch != detail.epoch || old.git.present != detail.git.present || old.git.branchLabel != detail.git.branchLabel {
			recomputeLayout = true
		}
		details[i] = *detail
	}
	cfg := r.cfg
	if recomputeLayout {
		for i := range r.candidates {
			if r.candidates[i].detail != nil {
				details[i] = *r.candidates[i].detail
			} else {
				details[i] = repoDetails{}
			}
		}
		cfg = candidateLayout(cfg, details)
	} else {
		cfg.nameWidth, cfg.ageColumnWidth, cfg.langColumnWidth, cfg.gitColumnWidth, cfg.rootLabelWidth = r.renderedWidths[0], r.renderedWidths[1], r.renderedWidths[2], r.renderedWidths[3], r.renderedWidths[4]
	}
	widths := [5]int{cfg.nameWidth, cfg.ageColumnWidth, cfg.langColumnWidth, cfg.gitColumnWidth, cfg.rootLabelWidth}
	layoutChanged := widths != r.renderedWidths
	snapshot := make([]candidate, len(r.candidates))
	for i := range r.candidates {
		if layoutChanged {
			detail := r.candidates[i].detail
			if detail == nil {
				detail = &repoDetails{}
			}
			snapshot[i] = renderCandidate(cfg, detail)
		} else if i < len(r.changedRows) && r.changedRows[i] {
			// Candidate details must not point into the reusable layout buffer.
			snapshot[i] = renderCandidate(cfg, r.candidates[i].detail)
		} else {
			snapshot[i] = r.candidates[i]
		}
	}
	r.candidates = snapshot
	r.renderedWidths = widths
	r.renderedCols = cfg.cols
	clear(r.changedRows)
	r.mu.Unlock()

	if err := writeCandidateFileAtomic(r.state.candidatesFile, snapshot); err != nil {
		return err
	}
	if r.modalActive() {
		return nil
	}
	action := r.reloadAction()
	if len(footerStatus) > 0 && footerStatus[0] != "" && !r.modalActive() {
		if err := r.writeFooter(footerStatus[0]); err != nil {
			return err
		}
		if err := r.sendAction(action); err != nil {
			return err
		}
		timer := time.NewTimer(pickerReloadSettleTimeout)
		defer timer.Stop()
		select {
		case <-r.ctx.Done():
			return r.ctx.Err()
		case <-timer.C:
		}
		return r.sendAction(r.footerAction())
	}
	err := r.sendAction(action)
	return err
}

func (r *pickerRuntime) refreshActiveRoot(updates chan<- dirtyUpdate, done chan<- dirtyBatchDone) {
	r.recordError(r.refreshActiveRootWithResult(updates, done))
}

func (r *pickerRuntime) refreshActiveRootWithResult(updates chan<- dirtyUpdate, done chan<- dirtyBatchDone) error {
	return r.refreshRoot(r.activeRoot, updates, done)
}

func (r *pickerRuntime) refreshRoot(root string, updates chan<- dirtyUpdate, done chan<- dirtyBatchDone) error {
	r.recordError(r.setFooter("Refreshing workspaces"))
	r.stopDirtyStatus()
	r.generation++

	// Mutations and other launcher processes can change pins and visit times.
	// Keep the last readable history if a concurrent update is unavailable.
	if state, err := loadWorkspaceState(); err == nil {
		r.cfg.state = state
	} else {
		r.recordError(fmt.Errorf("reload workspace history: %w", err))
	}
	scanCfg := r.cfg
	if root != activeRootAll {
		scanCfg.roots = []string{root}
	}
	fresh, err := buildCandidates(scanCfg)
	if err != nil {
		return errors.Join(err, r.setFooter("Refresh failed"))
	}

	r.mu.Lock()
	if root == activeRootAll {
		r.candidates = fresh
	} else {
		merged := make([]candidate, 0, len(r.candidates)+len(fresh))
		for i := range r.candidates {
			candidate := &r.candidates[i]
			if !candidateBelongsToRoot(candidate, root) {
				merged = append(merged, *candidate)
			}
		}
		merged = append(merged, fresh...)
		details := make([]repoDetails, len(merged))
		for i := range merged {
			if merged[i].detail != nil {
				details[i] = *merged[i].detail
			}
		}
		r.candidates = renderCandidates(r.cfg, details)
	}
	sortCandidates(r.candidates)
	// Refresh can add, remove, and reorder candidates. Flushes preserve order.
	r.candidateIndex = nil
	r.changedRows = nil
	r.renderedWidths = [5]int{}
	r.layoutDetails = nil
	snapshot := make([]candidate, len(r.candidates))
	copy(snapshot, r.candidates)
	r.mu.Unlock()

	if err := writeCandidateFileAtomic(r.state.candidatesFile, snapshot); err != nil {
		return errors.Join(err, r.setFooter("Refresh failed"))
	}
	if !r.modalActive() {
		if err := r.sendAction(r.reloadAction()); err != nil {
			return err
		}
	}

	r.startDirtyStatus(updates, done, false)
	return nil
}

func (r *pickerRuntime) consumeRefreshRequest() bool {
	if r.state.refreshFile == "" {
		return false
	}
	content, err := os.ReadFile(r.state.refreshFile)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			r.recordError(fmt.Errorf("read refresh request: %w", err))
		}
		return false
	}
	if len(content) == 0 {
		return false
	}
	if err := os.WriteFile(r.state.refreshFile, nil, 0o600); err != nil {
		r.recordError(fmt.Errorf("acknowledge refresh request: %w", err))
		return false
	}
	return true
}

func (r *pickerRuntime) modalActive() bool {
	if mode, err := r.readActionMode(); err == nil {
		return mode != "" && mode != actionModeBrowse
	} else if r.state.dir != "" {
		r.recordError(fmt.Errorf("read action mode: %w", err))
		return true
	}
	return r.actionMode != "" && r.actionMode != actionModeBrowse
}

func (r *pickerRuntime) consumeActionRequest() string {
	path := pickerActionPath(r.state, "action-request")
	if path == "" {
		return ""
	}
	// The shell publishes requests with rename. Claim the current file before
	// reading it so a later transition cannot be erased by acknowledgement.
	claimed := path + ".processing"
	if err := os.Rename(path, claimed); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			r.recordError(fmt.Errorf("claim action request: %w", err))
		}
		return ""
	}
	defer func() {
		if err := os.Remove(claimed); err != nil && !errors.Is(err, os.ErrNotExist) {
			r.recordError(fmt.Errorf("remove processed action request: %w", err))
		}
	}()
	content, err := os.ReadFile(claimed)
	if err != nil {
		r.recordError(fmt.Errorf("read action request: %w", err))
		return ""
	}
	if len(content) == 0 {
		return ""
	}
	return strings.TrimSpace(string(content))
}

func (r *pickerRuntime) setActionMode(mode string) error {
	path := pickerActionPath(r.state, "action-mode")
	if path != "" {
		if err := replaceFile(path, func(file *os.File) error {
			_, err := file.WriteString(mode)
			return err
		}); err != nil {
			return err
		}
	}
	r.actionMode = mode
	return nil
}

func (r *pickerRuntime) readActionMode() (string, error) {
	value, err := r.actionValue("action-mode")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(value), nil
}

func (r *pickerRuntime) actionValue(name string) (string, error) {
	path := pickerActionPath(r.state, name)
	if path == "" {
		return "", os.ErrNotExist
	}
	content, err := os.ReadFile(path)
	return string(content), err
}

func (r *pickerRuntime) writeActionFooter(footer string) error {
	path := r.state.footerFile
	if path == "" {
		return nil
	}
	return os.WriteFile(path, []byte(footer), 0o600)
}

func (r *pickerRuntime) handleActionRequest(request string, updates chan<- dirtyUpdate, done chan<- dirtyBatchDone) error {
	mode, err := r.readActionMode()
	if err != nil {
		return fmt.Errorf("read action mode: %w", err)
	}
	r.actionMode = mode
	if request == "create" && mode == actionModeBusy {
		return r.createWorkspace()
	}
	if submittedMode, submitted := strings.CutPrefix(request, "submit:"); submitted {
		if mode != actionModeBusy {
			return nil
		}
		switch submittedMode {
		case actionModeRename, actionModeMove, actionModeDelete:
			mode = submittedMode
			r.actionMode = mode
			request = "submit"
		default:
			return fmt.Errorf("invalid submitted action: %s", submittedMode)
		}
	}
	if mode == actionModeMenu || mode == actionModeRename || mode == actionModeMove || mode == actionModeDelete {
		// UI transitions can replace one another between polls. The files hold
		// the locked selection even when the runtime never observed menu entry.
		target, err := r.actionValue("action-target")
		if err != nil {
			return fmt.Errorf("read action target: %w", err)
		}
		if strings.TrimSpace(target) == "" {
			return errors.New("no workspace selected")
		}
		r.actionTarget = target
		r.actionQuery, err = r.actionValue("action-query")
		if err != nil {
			return fmt.Errorf("read saved query: %w", err)
		}
	}
	switch request {
	case "menu":
		if mode != actionModeMenu {
			return nil
		}
		r.actionMode = actionModeMenu
	case "rename":
		if mode != actionModeRename {
			return nil
		}
		r.actionMode = actionModeRename
	case "move":
		if mode != actionModeMove {
			return nil
		}
		r.actionMode = actionModeMove
	case "delete":
		if mode != actionModeDelete {
			return nil
		}
		r.actionMode = actionModeDelete
	case "cancel":
		if mode != actionModeBrowse {
			return nil
		}
		r.actionMode = actionModeBrowse
		r.actionTarget = ""
		r.actionQuery = ""
	case "submit":
		return r.submitLifecycleAction(updates, done)
	}
	return nil
}

func (r *pickerRuntime) createWorkspace() error {
	name, err := r.actionValue("action-input")
	if err != nil {
		return err
	}
	root, err := r.actionValue("create-root")
	if err != nil {
		return err
	}
	target, createErr := createWorkspace(r.cfg, name, root)
	if createErr != nil {
		footer := "Create failed: " + createErr.Error() + " | Ctrl-N retry | Esc quit"
		if err := os.WriteFile(pickerActionPath(r.state, "browse-footer"), []byte(footer), 0o600); err != nil {
			return err
		}
		if err := r.setActionMode(actionModeBrowse); err != nil {
			return err
		}
		return r.sendAction("transform-query(cat " + shellSingleQuote(pickerActionPath(r.state, "action-input")) + ")+" + r.footerAction())
	}
	if err := os.WriteFile(pickerActionPath(r.state, "created-path"), []byte(target), 0o600); err != nil {
		return err
	}
	return r.sendAction("accept")
}

func (r *pickerRuntime) submitLifecycleAction(updates chan<- dirtyUpdate, done chan<- dirtyBatchDone) error {
	if r.actionMode != actionModeRename && r.actionMode != actionModeMove && r.actionMode != actionModeDelete {
		return nil
	}
	mode := r.actionMode
	input := ""
	if mode != actionModeDelete {
		var err error
		input, err = r.actionValue("action-input")
		if err != nil {
			return fmt.Errorf("read action input: %w", err)
		}
	}
	if err := r.setActionMode(actionModeBusy); err != nil {
		return fmt.Errorf("store busy action mode: %w", err)
	}

	var (
		changed   bool
		newPath   string
		mutateErr error
		message   string
	)
	switch mode {
	case actionModeRename:
		newPath, mutateErr = lifecycleRename(r.cfg, r.actionTarget, strings.TrimSpace(input))
		changed = newPath != ""
		message = "Renamed workspace"
	case actionModeMove:
		newPath, mutateErr = lifecycleMove(r.cfg, r.actionTarget, strings.TrimSpace(input))
		changed = newPath != ""
		message = "Moved workspace"
	case actionModeDelete:
		changed, mutateErr = lifecycleDeleteWithResult(r.cfg, r.actionTarget)
		message = "Deleted workspace"
	}

	if !changed && mutateErr != nil {
		if err := r.setActionMode(mode); err != nil {
			return errors.Join(mutateErr, fmt.Errorf("restore action mode: %w", err))
		}
		guidance := "Enter retry | Esc back"
		if mode == actionModeDelete {
			guidance = lifecycleDeleteFooter()
		}
		if err := r.writeActionFooter(guidance + " | Action failed: " + mutateErr.Error()); err != nil {
			return errors.Join(mutateErr, fmt.Errorf("write action error: %w", err))
		}
		if err := r.sendAction(r.modalFooterAction()); err != nil {
			return errors.Join(mutateErr, fmt.Errorf("display action error: %w", err))
		}
		return nil
	}
	if newPath != "" {
		r.actionTarget = newPath
	}
	if mutateErr != nil {
		message += " (warning: " + mutateErr.Error() + ")"
	}
	// A move changes two roots, including when the picker currently displays
	// only the source. Rescan all roots while retaining the active root filter.
	if err := r.refreshRoot(activeRootAll, updates, done); err != nil {
		message += " (warning: refresh failed: " + err.Error() + ")"
	}
	if err := r.restoreLifecycleAction(message); err != nil {
		return fmt.Errorf("%s; restore picker: %w", message, err)
	}
	return nil
}

func (r *pickerRuntime) restoreLifecycleAction(message string) error {
	if err := os.WriteFile(pickerActionPath(r.state, "restore-target"), []byte(r.actionTarget), 0o600); err != nil {
		return fmt.Errorf("store restored selection: %w", err)
	}
	if err := r.setActionMode(actionModeBrowse); err != nil {
		return fmt.Errorf("restore browse mode: %w", err)
	}
	footer := createFooterText(r.cfg, r.activeRoot)
	if message != "" {
		footer = message + " | " + footer
	}
	if err := os.WriteFile(pickerActionPath(r.state, "browse-footer"), []byte(footer), 0o600); err != nil {
		return fmt.Errorf("write browse footer: %w", err)
	}
	if err := r.sendAction(r.restoreAction()); err != nil {
		return err
	}
	r.actionTarget = ""
	r.actionQuery = ""
	return nil
}

func (r *pickerRuntime) restoreAction() string {
	// Query text is data, never fzf action syntax. The result handler restores
	// the target after workspace rows replace the action list.
	position, _ := r.actionValue("action-position")
	n, err := strconv.Atoi(position)
	if err != nil || n < 1 {
		n = 1
	}
	queryAction := "transform-query(cat " + shellSingleQuote(pickerActionPath(r.state, "action-query")) + ")"
	ghostAction := "transform-ghost(cat " + shellSingleQuote(pickerActionPath(r.state, "browse-ghost")) + ")"
	trackingAction := "transform(" + shellSingleQuote(pickerActionPath(r.state, "actions.sh")) + " restore-tracking)"
	return trackingAction + "+change-prompt()+change-input-label( Search/New )+change-header()+change-nth(" + fzfSearchNth(r.cfg) + ")+" + ghostAction + "+" + queryAction + fmt.Sprintf("+pos(%d)+enable-search+", n) + r.reloadAction() + "+" + r.footerAction()
}

func (r *pickerRuntime) setFooter(status string) error {
	if r.state.footerFile == "" {
		return nil
	}
	if r.modalActive() {
		return nil
	}
	if err := r.writeFooter(status); err != nil {
		return err
	}
	err := r.sendAction(r.footerAction())
	return err
}

func (r *pickerRuntime) writeFooter(status string) error {
	footer := createFooterText(r.cfg, r.activeRoot)
	if r.cfg.gitDirty && status != "" {
		footer += " | " + status
	}
	return os.WriteFile(pickerActionPath(r.state, "browse-footer"), []byte(footer), 0o600)
}

func (r *pickerRuntime) footerAction() string {
	return pickerFooterAction(r.state)
}

func (r *pickerRuntime) modalFooterAction() string {
	return pickerModalFooterAction(r.state)
}

func (r *pickerRuntime) reloadAction() string {
	// The mode check runs inside fzf so an already queued reload cannot disturb
	// an action opened after the runtime's own mode check.
	return "transform(" + shellSingleQuote(pickerActionPath(r.state, "actions.sh")) + " reload)"
}

func (r *pickerRuntime) sendAction(action string) error {
	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return postFzfAction(ctx, r.state.listenSocket, action)
}

func postFzfAction(ctx context.Context, socketPath, action string) error {
	if socketPath == "" {
		return errors.New("empty fzf listen socket")
	}

	deadline := time.Now().Add(2 * time.Second)
	var lastErr error
	for {
		attemptCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		err := postFzfActionOnce(attemptCtx, socketPath, action)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err

		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return lastErr
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func postFzfActionOnce(ctx context.Context, socketPath, action string) error {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
	if err != nil {
		return err
	}
	// The response read below determines the action outcome. Closing this
	// transport afterward has no buffered application data to commit.
	defer func() { _ = conn.Close() }()

	closed := make(chan struct{})
	defer close(closed)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-closed:
		}
	}()

	var request strings.Builder
	request.Grow(len(action) + 128)
	request.WriteString("POST / HTTP/1.1\r\nHost: localhost\r\nContent-Type: text/plain\r\nContent-Length: ")
	request.WriteString(strconv.Itoa(len(action)))
	request.WriteString("\r\nConnection: close\r\n\r\n")
	request.WriteString(action)
	if _, err := conn.Write([]byte(request.String())); err != nil {
		return err
	}

	reader := bufio.NewReader(conn)
	statusLine, err := reader.ReadString('\n')
	if err != nil {
		return err
	}
	fields := strings.SplitN(strings.TrimSpace(statusLine), " ", 3)
	if len(fields) < 2 {
		return errors.New("invalid fzf action response")
	}
	statusCode, err := strconv.Atoi(fields[1])
	if err != nil {
		return errors.New("invalid fzf action response status")
	}
	if statusCode < 200 || statusCode >= 300 {
		return fmt.Errorf("fzf action returned HTTP status %d", statusCode)
	}
	return nil
}

func writeCandidateFileAtomic(path string, candidates []candidate) error {
	return replaceFile(path, func(file *os.File) error {
		return writeSerializedCandidates(file, candidates)
	})
}

func readActivePickerRoot(path string, cfg config) string {
	content, err := os.ReadFile(path)
	if err == nil {
		if root := strings.TrimSpace(string(content)); root != "" {
			return root
		}
	}
	if len(cfg.roots) == 1 {
		return cfg.roots[0]
	}
	return activeRootAll
}

func candidateBelongsToRoot(candidate *candidate, root string) bool {
	if candidate == nil {
		return false
	}
	if root == activeRootAll {
		return true
	}
	if candidate.detail != nil && candidate.detail.child.root != "" {
		return candidate.detail.child.root == root
	}
	cleanRoot := filepath.Clean(root)
	cleanPath := filepath.Clean(candidate.path)
	return cleanPath == cleanRoot || strings.HasPrefix(cleanPath, cleanRoot+string(os.PathSeparator))
}
