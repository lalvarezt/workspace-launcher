# workspace-launcher

[![License](https://img.shields.io/badge/license-MIT-3d3d3d.svg)](LICENSE)
[![Version](https://img.shields.io/badge/version-v2.5.0-cb8d43.svg)](VERSION)
[![Last Commit](https://img.shields.io/github/last-commit/lalvarezt/workspace-launcher)](https://github.com/lalvarezt/workspace-launcher/commits/main)
[![Language](https://img.shields.io/badge/language-go-00ADD8.svg)](go.mod)

`workspace-launcher` is a native Go `fzf`-powered workspace picker for the terminal. It
scans the direct children of one or more root directories, sorts them by recent activity,
shows lightweight metadata, and lets you either select an existing workspace or
create a new one from the current query.

By default it scans `~/git-repos`, but it also works well for generic directory
trees such as `~/.config` or `~/src`.

## Screenshots

### Browse git repositories

![workspace-launcher browsing git repos](docs/images/workspace-launcher-git-repos.png)

### Browse config directories

![workspace-launcher browsing config directories](docs/images/workspace-launcher-config.png)

## Why Use It

- Recent-first workspace switching without typing full paths.
- Inline metadata for age, detected language, and git/worktree metadata.
- `Ctrl-N` creates a new directory from the active query.
- `Ctrl-E` opens the selected directory in `$VISUAL` or `$EDITOR`.
- `Ctrl-R` cycles the active create root in multi-root mode.
- `F5` refreshes the active root while keeping the current query and selection.
- Supports native bash, zsh, and fish shell integration.

## Requirements

- Go 1.26 or newer to build or install from source
- A recent `fzf` in `PATH` with `--listen` and `--track` support, unless you provide a vendored binary at `bin/fzf`
- `git` if you want git/worktree metadata or git-based recency sorting

## Usage

`workspace-launcher` scans the direct children of one or more root directories, sorts them
by recency, and opens `fzf`. By default it prints the selected path, which
makes it easy to plug into shell workflows.

Jump to a workspace:

```sh
cd "$(workspace-launcher)"
```

Enable shell integration:

```sh
source <(workspace-launcher --bash)
```

```sh
source <(workspace-launcher --zsh)
```

```fish
workspace-launcher --fish | source
```

Each integration defines `workspace-launcher-cd` and `workspace-launcher-widget`.
Add `--bindings` if you also want the default `Ctrl-G` binding:

```sh
source <(workspace-launcher --bash --bindings)
```

Rebind it with normal shell commands after sourcing:

```fish
bind --erase \cg
bind \eg workspace-launcher-widget
```

Search under a different root:

```sh
workspace-launcher ~/src
```

Search across several roots:

```sh
workspace-launcher ~/src ~/.config
```

Root arguments also accept Go filepath glob patterns. Quote patterns so your
shell passes them to `workspace-launcher` unchanged:

```sh
workspace-launcher "$HOME/projects/*"
```

When multiple roots are configured, the picker shows a left-side root context
column to disambiguate duplicate workspace names. Filtering still matches the
workspace-name column only.

Seed the query:

```sh
workspace-launcher --query fzf ~/src
```

Use it as a generic picker for config directories:

```sh
workspace-launcher --no-language --no-git ~/.config
```

For git roots, the picker shows a single git metadata column:

- `` for regular repos
- `` for submodules
- `󰙅` for linked worktrees
- `` for locked worktrees

The icon is followed by the current branch or detached HEAD label when available. Non-git directories still show `-`. Filtering matches the workspace name plus the branch/ref text. Root labels remain informational only.

## Recency Modes

Recency sorting is controlled with `WORKSPACE_LAUNCHER_RECENCY` or `--recency MODE`.
The command-line option takes precedence.

- `mtime` (default): sorts by each child directory's modification time. This is
  the fastest mode and works well for generic directory trees.
- `git`: sorts git repositories by the latest commit timestamp. For directories
  without `.git`, or when git metadata cannot be read, it falls back to
  directory `mtime`.
- `opened`: sorts by the last successful selection, newest first. Unvisited
  directories follow in modification-time order. The age column continues to
  show directory modification age in this mode.

Use git-based recency when your root mostly contains repositories and you want
recent commit activity to matter more than filesystem `mtime`:

```sh
WORKSPACE_LAUNCHER_RECENCY=git workspace-launcher --query fzf ~/src
```

## Favorites and visit history

Pin a workspace to keep it above unpinned entries in every recency mode:

```sh
workspace-launcher --pin ~/git-repos/workspace-launcher
workspace-launcher --recency opened
workspace-launcher --unpin ~/git-repos/workspace-launcher
workspace-launcher --clear-history
```

Pinned rows use a `P` marker, which takes precedence over the current-directory
`*` marker. Pins have a stable full-path order. They appear only when the directory
is included in the current roots. Deleted directories do not appear in the picker;
you can unpin a deleted directory by its original absolute path.

The launcher records successful path selections and directory creation in every
recency mode. It also records editor opens when the editor exits successfully.
Cancelling the picker, failed actions, and headless benchmarks do not record visits.
A path selection records the launcher returning a path, not confirmation that the
parent shell changed directory.

State uses canonical paths so symlink aliases share history and pins. It is stored
in `$XDG_STATE_HOME/workspace-launcher/history.json`, or
`~/.local/state/workspace-launcher/history.json` when `XDG_STATE_HOME` is unset or
relative. The file contains local paths and last-selection timestamps. Writes use
a lock and atomic replacement. History errors go to stderr without preventing a
successful selection. Malformed state files are preserved and reported.

`--clear-history` removes visit timestamps and keeps pins. New selections start
recording history again. State commands run without fzf or configured scan roots.

## Key Bindings

- `Enter`: select the current workspace
- `Ctrl-N`: create a new directory from the current query
- `Ctrl-E`: open the selected directory in `$VISUAL` or `$EDITOR`
- `Ctrl-R`: cycle the active create root in multi-root mode
- `F5`: rescan the active root without clearing the query or selection
- `Alt-X`: open or close the action menu for the selected workspace
- `Alt-R`: open rename from the action menu; press again to return to the menu
- `Alt-M`: open move from the action menu; press again to return to the menu
- `Alt-D`: open delete confirmation from the action menu; press again to return to the menu
- `Ctrl-Y`: confirm deletion while the delete prompt is open
- `Esc`: return from an action prompt to the menu, close the menu, or quit while browsing

The action menu shows a read-only listing of the selected workspace's files. The
section title shows the workspace path. Arrow keys scroll the listing; Alt-R, Alt-M,
and Alt-D act on the workspace. Enter does nothing in this view. Closing the menu
restores the browsing query and selection.

Set `file_list_command` in `config.json` to customize this listing, for example
`"file_list_command": "tree -C"`. The command runs through `sh` in the selected
workspace; its output appears in the file section. If the setting is absent or
blank, the launcher uses `loc` when available, otherwise
`eza --long --group-directories-first --color=always`, otherwise `ls`.
Command failures appear in the listing; a configured command never falls back
to another command.

Rename accepts a new directory name. Move lists the other configured roots. Type
to filter destinations, use the arrow keys to select one, and press `Enter` to move.
Press `Esc` to return to the action menu without moving. Successful actions refresh
the picker and preserve the browsing query. Rename and move transfer pins and visit
history to the new path.

Delete moves the workspace to recoverable trash and removes its pins and visit
history. It uses the first available command: `gio trash`, `trash-put`, or `trash`.
If no command is available or the command fails, deletion reports an error.

Actions reject configured roots, folders containing configured roots, symlink
workspaces, and Git layouts that cannot be relocated safely. This includes nested
linked worktrees and repositories with linked worktrees. A submodule cannot be
mutated on its own, but it can move with its parent when its relative Git directory
remains inside the workspace. Move destinations must be configured roots and cannot
be symlinks. Rename and move fail if the destination exists or the filesystem
cannot rename the directory, including moves across filesystems.

## Picker Styling

`workspace-launcher` supports three picker style modes:

- `full` (default): current launcher styling, including custom `fzf` chrome, palette, and ANSI-colored rows
- `minimal`: keeps the custom chrome and ANSI-colored rows, but drops the custom `fzf` color palette
- `plain`: removes the custom `fzf` chrome and workspace row colors; file-listing command colors are preserved

Examples:

```sh
workspace-launcher --fzf-style=minimal
workspace-launcher --fzf-style=plain --no-language --no-git ~/.config
```

## CLI Options

```text
Usage: workspace-launcher [--bash|--zsh|--fish] [--bindings] [--query TEXT] [--fzf-style STYLE] [--[no-]language] [--[no-]git] [--[no-]dirty] [-v|--version] [ROOT...]
```

- `--bash`: print bash shell integration; load with `source <(workspace-launcher --bash)`
- `--zsh`: print zsh shell integration; load with `source <(workspace-launcher --zsh)`
- `--fish`: print fish shell integration; load with `workspace-launcher --fish | source`
- `--bindings`: add the default `Ctrl-G` bindings; only valid with `--bash`, `--zsh`, or `--fish`
- `--completion SHELL`: print completions for `bash`, `zsh`, or `fish`
- `--query TEXT`: start with an initial query
- `--recency MODE`: sort by `mtime`, `git`, or `opened`
- `--jobs N`: use a positive number of metadata workers, clamped to the CPU count
- `--pin PATH` / `--unpin PATH`: add or remove a workspace pin
- `--clear-history`: clear visit history, keeping pins
- `--fzf-style STYLE`: picker style: `full` (default), `minimal`, or `plain`
- `--language` / `--no-language`: show or hide the language column
- `--git` / `--no-git`: show or hide the git metadata column
- `--dirty`: enable deferred dirty-worktree checks
- `--no-dirty`: disable dirty-worktree checks, including those enabled by the environment
- `-h` / `--help`: show help text
- `-v` / `--version`: show version
- `ROOT...`: override the default root directories for this run; each value may
  be a literal directory or a quoted filepath glob pattern

## Configuration

The launcher reads `$XDG_CONFIG_HOME/workspace-launcher/config.json`. If
`XDG_CONFIG_HOME` is unset, empty, or relative, it uses
`~/.config/workspace-launcher/config.json`. A missing file uses the defaults.

Settings take precedence in this order: command-line options, environment
variables, config file, then built-in defaults. Positional roots replace the
configured root list.

Example config file:

```json
{
	"roots": ["~/git-repos", "~/.t3/worktrees/*"],
	"recency": "opened",
	"fzf_style": "minimal",
	"show_language": true,
	"show_git": true,
	"git_dirty": false,
	"jobs": 4
}
```

All fields are optional. `roots` is an array of directory paths or glob patterns.
Home expansion and glob matching follow the same rules as positional roots.
Relative roots are relative to the launcher's working directory.

`recency` accepts `mtime`, `git`, or `opened`. `fzf_style` accepts `full`,
`minimal`, or `plain`. The three display and dirty-status fields are JSON
booleans. `jobs` is a positive integer, clamped to the CPU count. The built-in
defaults are `~/git-repos`, `mtime`, `full`, visible language and git columns,
disabled dirty checks, and at most eight workers.

Malformed JSON, unknown fields, and invalid setting values produce an error.
Help, version, shell integration, completions, and history commands do not read
the config file or require valid scan roots. Editor selection uses `VISUAL`,
then `EDITOR`, as before. There is no config-file editor setting.

Environment overrides:

| Variable                             | Description                                                                |
|--------------------------------------|----------------------------------------------------------------------------|
| `WORKSPACE_LAUNCHER_ROOT`            | Default root directories or filepath glob patterns. Use the OS path list separator (`:` on Unix, `;` on Windows). Defaults to `~/git-repos`. |
| `WORKSPACE_LAUNCHER_RECENCY`         | Recency mode: `mtime` (default), `git`, or `opened`.                                  |
| `WORKSPACE_LAUNCHER_FZF_STYLE`       | Picker style: `full`, `minimal`, or `plain`. |
| `WORKSPACE_LAUNCHER_SHOW_LANGUAGE=0` | Hides the language column by default.                                      |
| `WORKSPACE_LAUNCHER_SHOW_GIT=0`      | Hides the git metadata column by default.                                  |
| `WORKSPACE_LAUNCHER_JOBS`            | Parallel metadata workers. Defaults to at most `8`; explicit values are clamped between `1` and the detected CPU count. |
| `WORKSPACE_LAUNCHER_GIT_DIRTY=1`     | Enables deferred dirty-worktree checks and highlights dirty git entries.   |
| `FZF_BIN`                            | Overrides the `fzf` binary path.                                           |

The existing environment switches retain their behavior: only `0` hides a
column, and only `1` enables dirty checks. Invalid job counts fall back to the
built-in worker default. Unrecognized recency values select `mtime`.

### Shell completions

Load completions for the current shell:

```bash
source <(workspace-launcher --completion bash)
```

```zsh
autoload -Uz compinit
compinit
source <(workspace-launcher --completion zsh)
```

```fish
workspace-launcher --completion fish | source
```

Add the corresponding command to your shell's startup file to load completions
in new sessions. Completions cover `workspace-launcher`, `wl`, and
`workspace-launcher-cd`, including options, recency and style values, shell
names, and directory paths. Generating or using completions does not launch the
picker or scan workspace roots. Shell integration and completions load
separately.

### Dynamic roots

Glob roots are expanded every time the launcher starts, so new matching
directories appear without a refresh command or cache. For example, Fish users
can include both regular repositories and T3 worktree containers with a
one-time universal variable:

```fish
set --universal --export WORKSPACE_LAUNCHER_ROOT "$HOME/git-repos:$HOME/.t3/worktrees/*"
```

If you previously used a `workspace-launcher-refresh-root` function to populate
that variable, the literal pattern above replaces the refresh step.

Patterns use Go filepath glob syntax: `*`, `?`, and character classes such as
`[a-z]` are supported. Recursive shell-style `**` matching is not supported.
Valid patterns that currently match no directories are ignored, while missing
literal roots remain errors. Non-directory matches are ignored. If no usable
roots remain, the launcher exits with an error.

## Install

Use `just` for the common local workflows:

```sh
just test
just build
just bench
just run -- --query fzf ~/src
just install
just bump-version patch
just set-version v1.0.5
```

`just install` builds the local checkout and installs `workspace-launcher` and
`bench-setup` into `${XDG_BIN_HOME:-$HOME/.local/bin}` by default, then creates
`wl` as a symlink to `workspace-launcher`.

The install logic also lives in `install.sh`, so the direct GitHub installer can
look like this:

```sh
curl -fsSL https://raw.githubusercontent.com/lalvarezt/workspace-launcher/main/install.sh | bash
```

If no matching release archive is available for the current system, `install.sh`
falls back to `go install` when `go` is present.

You can also install with Go:

```sh
go install github.com/lalvarezt/workspace-launcher/cmd/workspace-launcher@latest
go install github.com/lalvarezt/workspace-launcher/cmd/bench-setup@latest
ln -sfn workspace-launcher "${XDG_BIN_HOME:-$HOME/.local/bin}/wl"
```

## Local Build

Build every local binary from a checkout:

```sh
just build
```

That produces:

- `./.build/workspace-launcher`
- `./.build/bench-setup`

Run the launcher directly after building:

```sh
just run
```

If you prefer direct Go commands, the launcher binaries use the shared version
ldflag path:

```sh
mkdir -p .build
go build -ldflags "-X main.version=$(cat VERSION)" -o ./.build/workspace-launcher ./cmd/workspace-launcher
go build -o ./.build/bench-setup ./cmd/bench-setup
```

Generate a large synthetic workspace tree for performance testing:

```sh
go run ./cmd/bench-setup
```

## Testing

Run the test suite with the race detector and run both Go linters:

```sh
go test -race -count=1 ./...
just lint
```

The lint recipe installs golangci-lint v2.13.2 when needed and installs
staticcheck if it is missing.

Run only the interactive picker tests:

```sh
just test-tmux
```

These tests require `tmux` and `fzf` on `PATH`. To test a specific fzf binary,
set `WORKSPACE_LAUNCHER_TEST_FZF` to its path. Missing tools cause the interactive
tests to skip; an invalid explicit fzf override fails the tests. Each test uses
a private tmux server with an empty configuration. Delete tests use a temporary
trash directory.

Shell completion tests run when their corresponding shell is installed. Zsh
tests exercise real Tab completion through a pseudo-terminal.

## Notes

- The launcher only scans the direct children of the selected roots.
- When multiple roots are configured, the picker shows the shortest unique root label on the left.
- Multi-root filtering only matches workspace names, not the root-context column.
- When multiple roots are configured, the footer shows the active create root and `Ctrl-R` cycles it.
- In multi-root mode, create actions use the active create root.
- Language detection is heuristic-based and checks for common project files.
- Git metadata is only shown for directories that contain `.git`.
- Dirty-worktree checks are opt-in (`--dirty` or `WORKSPACE_LAUNCHER_GIT_DIRTY=1`).
  They run after the picker opens and update rows in small batches, so large roots
  stay responsive. Use `--no-dirty` to override the environment setting.

## Benchmarking

Two benchmarking workflows are documented in
[`docs/benchmarking.md`](docs/benchmarking.md):

- `just bench-go` for native `go test -bench` coverage of core hot paths
- `just bench` for end-to-end headless timing with `hyperfine`

## Acknowledgements

This launcher was influenced by prior work on terminal project and workspace pickers, especially:

- [`tobi/try`](https://github.com/tobi/try)
- [`tassiovirginio/try-rs`](https://github.com/tassiovirginio/try-rs)
