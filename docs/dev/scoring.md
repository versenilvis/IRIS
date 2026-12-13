# Scoring & ranking architecture (`internal/scoring/`)

The scoring engine ranks suggestions and completion candidates by combining frecency algorithms, workflow sequence learning, workspace tiering, and item-type priority rules.

## Core concepts

### 1. Spec mode composite scoring (`internal/scoring/scorer.go`)

In spec mode, suggestions from static command specs are evaluated against runtime signals and ranked through a composite score:

$$\text{FinalScore} = \sum w_i \cdot S_i$$

Default weights:
- **BasePriority** ($w_1 = 0.20$): Subcommands default to 30, flags default to 10 (boosted to 80 when typing `-` or `--`).
- **ContextBonus** ($w_2 = 0.20$): Active directory context and argument hints.
- **Frecency** ($w_3 = 0.20$): Normalized frecency score from execution history.
- **Transition** ($w_4 = 0.20$): Sequential pattern match based on previous command skeleton.
- **MatchQuality** ($w_5 = 0.20$): Exact match vs prefix match vs substring proximity.

### 2. Frecency decay calculation (`internal/scoring/frecency.go`)

Frecency combines execution count with step-based recency weights (`RawScore`):

$$\text{Score} = \text{Count} \times \text{Weight}(\Delta t)$$

- **$\le 1$ hour**: weight = 100
- **$\le 24$ hours**: weight = 50
- **$\le 7$ days**: weight = 20
- **$\le 30$ days**: weight = 5
- **$> 30$ days**: weight = 1
- Successful commands contribute to frequency. The execution log also preserves failures.

### 3. Workflow learning

Spec scoring uses skeleton transitions in `command_transitions`. The [independent prediction hint](prediction.md) uses confirmed execution events in the current project and learns separate continuations by outcome.

### 4. Workspace candidate tiering for predictions

When retrieving candidates for ghost text prediction (`PredictionHistory.Refresh` and `QueryHistoryCandidates`), results are categorized into workspace tiers calculated in Go:

- **Tier 4 (Exact CWD)**: Recorded working directory matches `cwd` exactly.
- **Tier 3 (Descendant)**: Recorded working directory is beneath the current directory within the same project.
- **Tier 2 (Ancestor)**: Recorded working directory is above the current directory within the same project.
- **Tier 1 (Project Siblings)**: Different directory branches sharing the same `project_id`.
- **Tier 0 (Foreign Scope)**: Outside the current project scope or different non-git directories.

### 5. Storage and migration

IRIS uses SQLite in WAL mode under the user data directory. Schema upgrades create a private `history.db.bak` snapshot before adding missing columns. Existing rows retain their timestamps. Project IDs for legacy frequency records are filled in the background.
