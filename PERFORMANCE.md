# When the launcher reads the filesystem

The picker takes a snapshot when it opens. It prepares folder names, root
labels and, unless disabled, Git branches up front so the first keystroke
can search them without another scan. Language badges only affect display.
When the language column is visible, the picker checks each displayed
folder once and remembers missing badges too.

An unfiltered `--list` needs only paths and modification times. A filtered
list uses the same search text and ranking as the picker. Neither list mode
needs language badges or a terminal.

## Keeping the picker responsive

A single directory can hold many checkouts. A worktree glob can instead
produce many directories with one checkout each. The scan distributes work
at both levels and runs small batches on the calling thread. Listing roots
justifies starting workers sooner than reading Git metadata. Plain path
checks and search text preparation stay inline for larger batches. Sorting
by modification time and then path keeps worker timing out of the results.

For patterns such as `projects/*/worktrees`, each wildcard match already
has a resolved path. The launcher checks the next component in parallel
across large groups of matches. It collects results and errors in directory
order. An ordinary directory keeps the resolved prefix. A symlink or `..`
can change that prefix, so the launcher resolves it again when needed.

Typing changes the ranking. Switching roots only narrows that ranking, so
Ctrl-R can reuse it. F5 replaces the snapshot only after a successful scan.
The picker checks the selected directory again on Enter because it may have
disappeared since the scan.

## Comparing release builds

Build both revisions with `just build`. Check that list output matches
byte for byte, then alternate timed runs on the same host with warm caches.
Use `hyperfine -N` for `--list` and a query that matches a known branch or
folder. Compare a flat root, one linked worktree per root under `groups/*`,
and nested roots reached through `projects/*/worktrees` and `projects/*/*`.
Include small directories and a few hundred entries as well as large scans.

Measure the picker on a 110 × 36 pseudo-terminal with stdout redirected.
Reply to the paste and cursor probes with paste off and the cursor at 1,1.
Time launch to the first complete frame, then send the query in one write
and time the next frame. Check that Enter prints only the selected path.

Profile allocations separately from wall time. For example, to profile a
worktree glob, quote the pattern so the launcher expands it.

```sh
blood profile launcher.main --release --alloc -- --list "$HOME/.t3/worktrees/*"
```
