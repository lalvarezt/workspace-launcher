# workspace-launcher

Use the compiler pinned in `package.blood`. Read its bundled Blood skill
at `~/.blood/toolchains/v0.0.23/share/skill/SKILL.md` because the [tagged
source](https://github.com/anomalyco/blood/blob/v0.0.23/skills/blood/SKILL.md)
still names the previous release. Run `blood guide std` for standard library
signatures.

Keep the picker on the controlling terminal so command substitution
receives only the selected directory.

## Scope

- Fix demonstrated problems. Reuse existing code and avoid speculative
  abstractions or compatibility layers. Explain any net growth during cleanup.
- For shell changes, edit `src/shell.blood` and check each affected shell
  (Bash, Zsh, Fish). Update `README.md` when user-facing behavior changes.

## Tests

- Use the `justfile` for common tasks. Run the existing suite with `just test`
  while editing. Finish with `just lint build`.
- Prefer temporary checks. Remove them before committing.
- Add a permanent test only when explicitly requested or when you can name
  a concrete, ongoing risk and explain why existing coverage misses it.
  A bug fix alone is insufficient justification.
- Never commit rollback, legacy or regression tests.

## Commits

- Commit completed work in focused commits before switching tasks or handing off.
- Review the full diff before each commit. Stage only your changes, preserve
  unrelated edits and keep secrets out of Git.
