# Ghost text prediction

With `[core]` prediction enabled (the default), IRIS renders a second hint after `›`. Right Arrow accepts it at the end of the line. Tab accepts the menu selection. When the prompt is empty and the menu is closed, Tab also accepts a visible prediction. The prediction does not change History or Spec ranking.

## Execution history

IRIS records the confirmed editor text before alias and variable expansion. Each execution has a row in `history_events` with the start time, working directory, project, session, and pane. The completion callback waits for the insert ID before writing duration and exit status. Imported shell history and older rows without session data cannot establish sequence order.

The predictor learns different continuations after successful and failed commands. Interrupts, suspended jobs, and missing outcomes break the chain. Fish can reuse a previous status when a job stops, so its hook compares stopped jobs before and after execution. A later `fg` is a separate shell command. IRIS does not attribute its result to the suspended command.

## Sessions and startup

Each shell has a fallback session ID. In tmux, the server PID, server start time and window ID identify a session. Panes share sequential work. When commands overlap, each pane prefers its own previous command. A new window can use patterns learned in other windows in the project without treating another window's last command as its own.

A background worker preloads up to 1,024 recent execution events per project or directory. It refreshes incrementally, revisiting unfinished events. The prompt uses a snapshot of learned sequences and frequent commands. The current directory takes priority over other directories in the project. A new pane can fall back to frequency when there is little context. After a command, an empty prompt requires a learned continuation. Global history is available only after typing.

IRIS matches up to three previous commands, including their outcomes. It backs off to shorter sequences when fewer than two examples match. Recognized subcommands can match across different arguments. The suggested text always comes from an actual command.

The weight of an observation halves every seven days and every eight newer matching observations. For an empty prompt, a command needs two observations, more than half the eligible weight and a lead of at least 25% over the runner-up. When several destinations match a bare jump command, IRIS waits for a destination prefix unless a contextual prediction clears those thresholds.

The local history database keeps one feedback score per directory and suggested command in `prediction_feedback`. Accepting and running a hint gives the strongest boost. Typing the same command or editing an accepted hint gives a smaller boost. Running something else or dismissing the hint with Esc reduces its weight. Scores older than seven days are ignored. No feedback is recorded for a cancelled input line.

After a successful directory change, IRIS prioritizes the first command usually launched in that exact destination, even across project boundaries. It compares consecutive working directories in the same pane, so aliases and directory jump tools work without resolving their arguments. Running or suspended apps count as launches here. They do not count as successful completions or extend a sequence. An interrupt (Ctrl+C) removes the launch from this count on refresh.

## Core Concepts

### 1. Project Scoping (`project_id`)

A workspace scope is identified by `project_id`, calculated by `workspace.DetectProjectIDCached(cwd)`:
- Traverses upward from `cwd` searching for `.git` (or project markers).
- Canonicalizes paths resolving symlinks (`/var/folders` to `/private/var` on macOS).
- Commands in non-git directories fall back to directory path (`COALESCE(project_id, cwd)`).

### 2. Candidate Tiering

Tiers are calculated in Go during candidate retrieval (`internal/scoring/frecency.go`):
- **Tier 4 (Local CWD)**: Exact directory match (`cwd == current_cwd`).
- **Tier 3 (Subdir to Ancestor)**: Current directory is an ancestor of the command's recorded working directory within the same project.
- **Tier 2 (Ancestor to Subdir)**: Current directory is a descendant of the command's recorded working directory within the same project.
- **Tier 1 (Project Siblings)**: Same project (`project_id`), different directory branch.
- **Tier 0 (Foreign / Global)**: Different project or non-matching directories.

### 3. Scope counts

The global history query counts distinct projects or standalone directories for each command. The snapshot includes those counts so typing a character needs no synchronous prediction query.

### 4. Validation Engine & Verdicts (`internal/ctxcheck`)

The validator parses candidate commands against the local filesystem with a 15ms deadline:
- **`Valid`**: Contextually valid in current directory (e.g. recipe exists in `justfile`, script in `package.json`, target in `Makefile`, executable/directory exists).
- **`Invalid`**: Target explicitly missing (e.g. `just non_existent_recipe`, `cd nonexistent_dir`). Blocked across all tiers.
- **`Free`**: Generic shell commands or commands without known manifests (`cargo run`, `git status`, `./app`).
- **`Unknown`**: Indeterminate or timed-out parsing (e.g. complex compound commands with `cd`, network-mounted slow disks).

### 5. Admission Matrix (`ctxcheck.Allow`)

| Tier | Verdict `Valid` | Verdict `Invalid` | Verdict `Free` | Verdict `Unknown` |
| :--- | :--- | :--- | :--- | :--- |
| **Tier 4** (Exact CWD) | Allowed | Blocked | Allowed | Allowed |
| **Tier 1–3** (Same Project) | Allowed | Blocked | Allowed | Blocked |
| **Tier 0** (Foreign Project) | Allowed | Blocked | ScopeCount >= 3 | Blocked |

### 6. Known Limitations

- **Non-existent destination targets**: Commands like `cp source ./dest` where `dest` does not yet exist are classified as `Invalid`.
- **Non-git directories**: If `cwd` is outside a git repository, cross-directory sharing relies on exact directory paths or global scope threshold (Case 2 requires `project_id`).
- **Shell aliases and functions**: Custom shell aliases or functions without matching binaries are treated as `Free`.
- **Nested monorepos**: Repositories containing nested `.git` directories or submodules treat each git boundary as a distinct project scope.

## Debugging & Observability

### `IRIS_DEBUG_PREDICT`

Set `IRIS_DEBUG_PREDICT=1` to log selected predictions.
- Logs the working directory and chosen command.
- **Warning**: Log entries include verbatim command strings, which may contain sensitive arguments, tokens, or passwords.
- Only enable during dogfooding/troubleshooting sessions and remove log files after analysis.
