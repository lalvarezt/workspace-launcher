# workspace-launcher

Press **Ctrl-G** to search your workspace folders and switch directories.
Type part of a folder name, Git branch, or root label. An empty query shows
the most recently modified folders first.

## Install

Build with [Blood 0.0.25](https://github.com/anomalyco/blood/blob/v0.0.25/README.md#get-started)
and Clang 16 or newer. Run `./install.sh` to install `workspace-launcher`
and its shortcut `wl` in `$XDG_BIN_HOME` or `~/.local/bin`.

Add the line for your shell to its startup file.

```sh
# Fish
workspace-launcher --fish --bindings | source

# Bash
source <(workspace-launcher --bash --bindings)

# Zsh
source <(workspace-launcher --zsh --bindings)
```

## Switch directories

Ctrl-G starts with the text at your prompt. A `*` before a folder name
marks the current directory.

| Key | Action |
| --- | --- |
| ↑ / ↓ or Ctrl-P / Ctrl-N | Move the selection |
| Ctrl-R | Cycle through nonempty roots and back to **All roots**, keeping the query |
| Enter or Ctrl-J | Open the selected folder |
| Ctrl-U / Ctrl-K | Delete to the start or end of the query |
| F5 | Rescan and keep the selected folder if it still matches |
| Esc | Cancel and restore the command line |

F5 returns to **All roots** if the active root becomes empty or drops out
of a glob. If the scan fails, the picker keeps the previous results.
If the selected folder disappears, Enter refreshes the list. The picker
shows the notice alongside the new selection. On terminals with only one
or two lines, the notice temporarily replaces the search prompt.

## Choose folders

The default root is `~/git-repos`. Set `WORKSPACE_LAUNCHER_ROOT` to a
colon-separated list such as `~/git-repos:~/.t3/worktrees/*`. Each root
contributes its immediate subdirectories. Explicit paths override this setting.
The launcher expands a glob only if the exact path names no directory.

```sh
workspace-launcher-cd ~/src ~/work       # Switch in the current shell
wl "$HOME/.t3/worktrees/*"               # Print the chosen path
wl --list -q 'launcher rewrite'          # List matches without the picker
```

Use `--no-git` to disable branches and branch search, or `--no-language` to
hide languages. The corresponding environment variables are
`WORKSPACE_LAUNCHER_SHOW_GIT` and `WORKSPACE_LAUNCHER_SHOW_LANGUAGE`
(`true` or `false`).
