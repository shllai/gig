# Plan: Rename `gig hook` to `gig context` and `gig events` to `gig hooks` (R1)

**Change**: 261221-mp9g-gig-context-hooks-rename
**Intake**: `intake.md`

## Requirements

### Governance: Constitution XI Patch

#### R1: Constitution XI names `gig hooks` alongside `gig mcp`
`fab/project/constitution.md` SHALL be amended from version `1.10.0` to `1.10.1` so Principle XI names `gig hooks` (`gig hooks install` and `gig hooks rm`, noting the backward-compatible `gig events` alias) alongside `gig mcp`, and states that `gig hooks install` marks its own relay entries with `gig` (`gig-events:gig`). All existing ownership, non-clobber, `gig chat import`, and Usage Telemetry rules MUST remain intact.

- **GIVEN** `fab/project/constitution.md` at version `1.10.0`
- **WHEN** the patch is applied
- **THEN** Principle XI references `gig hooks` (`gig hooks install` / `gig hooks rm`, with the `gig events` alias) and `gig-events:gig` relay marking
- **AND** Governance records `Version: 1.10.1`, `Last Amended: 2026-12-21`, and an HTML amendment comment citing `261221-mp9g`

### Resolution: Context Provider Storage (`context.d/` + Legacy `hooks.d/` Fallback)

#### R2: Context provider loading, migration, and removal across `context.d/` and `hooks.d/`
`src/internal/hooks` SHALL treat `~/.config/gig/context.d/<name>.yaml` as the primary storage directory and `~/.config/gig/hooks.d/<name>.yaml` as a transparent read-time fallback:

- `Load(root)` MUST read `<root>/context.d/*.yaml` first, then read `<root>/hooks.d/*.yaml` for any `<name>` not already loaded from `context.d/` (`context.d/` wins on name collision). Results MUST be sorted byte-wise by `Name`. Reading MUST remain fail-open (Constitution III), separating `context.d/` diagnostics (`DirError`, `Warnings`) from legacy `hooks.d/` diagnostics (`LegacyDirError`, `LegacyWarnings`, `LegacyNames`) while ensuring lookup/ls callers still receive all skipped-file warnings.
- `Add(root, name, argv)` MUST write `<root>/context.d/<name>.yaml` atomically (`config.AtomicWrite`), return `Hook.Path` pointing to `context.d/<name>.yaml`, and best-effort remove `<root>/hooks.d/<name>.yaml` if present so no duplicate remains.
- `Remove(root, name)` MUST delete `<root>/context.d/<name>.yaml` and/or `<root>/hooks.d/<name>.yaml`; it MUST return a not-found error (exit 1) only when the name is absent from both directories, and MUST propagate non-`ErrNotExist` removal errors.

- **GIVEN** a legacy file `~/.config/gig/hooks.d/hexokit.yaml` and no `context.d/` directory
- **WHEN** `gig context ls` or `gig who` runs
- **THEN** `hexokit` is loaded and executed from `hooks.d/hexokit.yaml` without error
- **AND WHEN** `gig context add hexokit -- xk gig-context` runs
- **THEN** `~/.config/gig/context.d/hexokit.yaml` is written and `~/.config/gig/hooks.d/hexokit.yaml` is removed
- **AND WHEN** `gig context rm hexokit` runs on a hook present only in `hooks.d/` or only in `context.d/` or in both
- **THEN** every copy is deleted and exit code is `0`; a subsequent `gig context rm hexokit` exits `1`

### CLI: Primary Commands, Hidden Aliases, Reservations & Completion

#### R3: `gig context` primary command with hidden `gig hook` alias
`gig` SHALL expose `gig context` (`ls`, `add <name> -- <command> [args...]`, `rm <name>`) as a visible root command with Cobra alias `hook` (`Aliases: []string{"hook"}`). `gig hook ls|add|rm` MUST behave identically to `gig context ls|add|rm` (same flags, JSON schema-1 output, exit codes 0/1/2, and 300 ms runtime contract). Top-level `gig -h` MUST list `context` and MUST NOT list `hook`; `gig help-dump` MUST emit a `context` node with `aliases: ["hook"]` and children `ls`, `add`, `rm`, and MUST NOT emit a separate `hook` node.

- **GIVEN** the built `gig` binary
- **WHEN** `gig context add a -- /bin/true`, `gig hook ls --json`, and `gig hook rm a` run
- **THEN** all three succeed with exit `0` and identical schema-1 JSON output
- **AND WHEN** `gig -h` and `gig help-dump` run
- **THEN** `context` appears as a visible command with `aliases: ["hook"]` in `help-dump`, and `hook` does not appear as a separate top-level command

#### R4: `gig hooks` primary command with hidden `gig events` alias
`gig` SHALL expose `gig hooks` (`ls`, `install`, `rm`, `status`) as a visible root command with Cobra alias `events` (`Aliases: []string{"events"}`). `gig events ls|install|rm|status` MUST remain byte-compatible with `gig hooks ls|install|rm|status`. All on-disk lifecycle marks and storage paths (`gig-events:<tool>`, `// managed-by: gig events --by <tool> — do not edit`, `# >>> gig events: <tool> >>>`, `~/.config/gig/events.d/<tool>.yaml`) MUST remain unchanged so pre-existing installs stay `current`. Top-level `gig -h` MUST list `hooks` and MUST NOT list `events`; `gig help-dump` MUST emit a `hooks` node with `aliases: ["events"]` and children `ls`, `install`, `rm`, `status`, and MUST NOT emit a separate `events` node.

- **GIVEN** hooks installed via `gig events install --by hexokit -- fake-hook {cli} {moment}`
- **WHEN** `gig hooks status --json` and `gig events status --json` run
- **THEN** both report every installed entry as `current` with exit `0` and identical output
- **AND WHEN** `gig -h` and `gig help-dump` run
- **THEN** `hooks` appears as a visible command with `aliases: ["events"]` in `help-dump`, and `events` does not appear as a separate top-level command

#### R5: Reserved command names, suggestions, and shell completion
`gig role add` and `gig alias add` SHALL refuse all four names (`context`, `hook`, `hooks`, `events`) with exit `1` as reserved command names. Root completion (`__complete`) MUST offer `context` and `hooks` (and not hidden aliases `hook` or `events`), `gig context rm` and `gig hook rm` MUST complete context provider names from both `context.d/` and legacy `hooks.d/`, and `gig hooks ls|install|rm` and `gig events ls|install|rm` MUST complete CLI names.

- **GIVEN** an isolated temporary `HOME`
- **WHEN** `gig role add <name> --by test` or `gig alias add <name> session` runs for `<name>` in `{context, hook, hooks, events}`
- **THEN** each invocation exits `1` refusing the reserved command name

### CLI: Doctor Reporting

#### R6: `gig doctor` reports `files:context.d`, conditional legacy `files:hooks.d`, and `hooks:<cli>`
`gig doctor` SHALL:
- Replace `files:hooks.d` with `files:context.d` (human label `context.d/`) as the standard context-provider directory check (`ok` with `all read` when absent or clean; `warn` for `context.d/` loader warnings or unreadable/dangling directory).
- Emit conditional non-fatal `Warn` row(s) named `files:hooks.d` ONLY when legacy `hooks.d/` contains loaded entries (noting the legacy names and `gig context add` migration hint), legacy loader warnings, or a non-absent directory error. When `hooks.d/` is absent or empty without errors, no `files:hooks.d` row SHALL appear.
- Rename lifecycle hook doctor rows from `events:<cli>` to `hooks:<cli>` (constant `CheckHooksPrefix = "hooks:"`, human label `hooks <cli>`), updating the warn detail suffix to `; run gig hooks status`. Stale/dangling entries MUST still warn and never fail.
- Keep `hook:<name>` executable checks and `Here` (`origin.preset: "hook"`) unchanged.

- **GIVEN** an isolated `HOME` with no `hooks.d/` directory and Claude hooks installed
- **WHEN** `gig doctor --json` runs
- **THEN** `checks` contains `files:context.d` (`ok`) and `hooks:claude` (`ok`) and does NOT contain `files:hooks.d` or `events:claude`
- **AND GIVEN** a legacy hook file `~/.config/gig/hooks.d/legacy.yaml`
- **WHEN** `gig doctor --json` runs
- **THEN** `checks` contains a non-fatal `warn` row `files:hooks.d` mentioning `legacy` and migration via `gig context add`, and doctor exits `0`

### Documentation, Skill Sync, & Verification

#### R7: Docs, living spec matrix, skill sync, PR evidence demo, and binary constraints
The change MUST update `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md` (synced to `src/cmd/gig/skill.md` via `just sync-skill`), and `README.md` to reflect `gig context` (`context.d/`, `gig hook` alias) and `gig hooks` (`gig events` alias, `hooks:<cli>` doctor row). A committed `docs/demos/hooks-context-rename.demo` MUST exist and run cleanly via `just demo hooks-context-rename --before`. The binary link-check test (no `net/http` or `crypto/tls`) MUST pass, and read-only `gig hooks install --dry-run` MUST be verified against installed CLIs without modifying real user configs.

- **GIVEN** the built `gig` binary and updated docs
- **WHEN** `just test`, `just sync-skill`, and `just demo hooks-context-rename --before` run
- **THEN** all tests pass (including `TestSkillPage_*` and the binary link check), `src/cmd/gig/skill.md` matches `docs/site/skill.md`, and the demo produces a clean Before/After transcript

### Non-Goals

- Bare `gig hooks install` (gig-owned relay mode), `--adopt`, `gig hooks subscribe`/`unsubscribe`/`emit`, and `subscribers.d/` — deferred to Step R2.
- Changes to `hexokit` or `fab-kit` — outside this repository's scope.
- Releasing `v0.7.0` — user action at Step RG.

### Design Decisions

#### Cobra `Aliases` for `gig hook` and `gig events`
**Decision**: Register `hook` as `Aliases: []string{"hook"}` on `contextCmd()` and `events` as `Aliases: []string{"events"}` on `hooksCmd()` rather than separate hidden commands.
**Why**: Cobra natively dispatches aliases to the exact same command tree, hides them from parent help and root completion, reserves them automatically via `reservedCommandNames` in `src/cmd/gig/shorthand.go`, and surfaces them in `HelpNode.Aliases` in `gig help-dump` without duplicating nodes.
**Rejected**: Separate hidden commands duplicating subcommand wiring — risks flag/behavior drift and hides alias metadata from `help-dump`.
*Introduced by*: 261221-mp9g-gig-context-hooks-rename

#### Keep on-disk lifecycle marks (`gig-events:<tool>`, `events.d/`) unchanged in R1
**Decision**: Retain `gig-events:<tool>`, `// managed-by: gig events --by <tool> — do not edit`, `# >>> gig events: <tool> >>>`, and `~/.config/gig/events.d/<tool>.yaml` verbatim.
**Why**: Changing on-disk marks during the rename would turn every existing user's installed hooks `stale` across all 7 agent CLIs and break byte-compatibility for `gig events` callers before R2 and downstream `hexokit` migration.
**Rejected**: Renaming on-disk marks to `gig-hooks:<tool>` — causes unnecessary churn and breaks `--adopt` expectations in R2.
*Introduced by*: 261221-mp9g-gig-context-hooks-rename

#### Conditional `files:hooks.d` warning in `gig doctor`
**Decision**: Emit `files:context.d` unconditionally (replacing `files:hooks.d` in the baseline check list) and emit `files:hooks.d` with `Warn` only when legacy `hooks.d/` entries, warnings, or non-absent directory errors exist.
**Why**: New installs see only `context.d/` with no confusing legacy row, while existing installs with files left in `hooks.d/` receive a clear non-fatal migration hint pointing to `gig context add`.
**Rejected**: Always emitting `files:hooks.d` even when absent — clutters clean installs with a deprecated directory.
*Introduced by*: 261221-mp9g-gig-context-hooks-rename

## Tasks

### Phase 1: Governance & Setup

- [x] T001 Patch `fab/project/constitution.md` (`1.10.0 → 1.10.1`) Principle XI wording (`gig hooks` with `gig events` alias alongside `gig mcp`, and `gig-events:gig` relay marking) and Governance amendment block <!-- R1 -->

### Phase 2: Core Implementation (Tests First per Constitution IX)

- [x] T002 Implement `context.d/` + legacy `hooks.d/` fallback in `src/internal/hooks/files.go` & `hooks.go` and promote `hookCmd()` to `contextCmd()` (`gig context` + hidden `hook` alias) in `src/cmd/gig/hook.go` & `main.go`, committing failing tests first in `src/internal/hooks/hooks_test.go` and `src/cmd/gig/hook_test.go` <!-- R2, R3 -->
- [x] T003 Promote `eventsCmd()` to `hooksCmd()` (`gig hooks` + hidden `events` alias) in `src/cmd/gig/events.go` & `main.go` (preserving on-disk `gig-events:<tool>`/`events.d/` marks), and verify reserved names (`context`, `hook`, `hooks`, `events`), `help-dump` aliases, and completion, committing failing tests first in `src/cmd/gig/events_test.go`, `src/cmd/gig/events_doctor_test.go`, `src/cmd/gig/names_test.go`, `src/cmd/gig/role_test.go`, `src/cmd/gig/alias_test.go`, `src/cmd/gig/complete_test.go`, and `src/cmd/gig/main_test.go` <!-- R4, R5 -->

### Phase 3: Integration & Doctor

- [x] T004 Update `gig doctor` in `src/internal/doctor/report.go`, `src/internal/doctor/events.go`, `src/internal/doctor/paths.go`, and `src/cmd/gig/doctor.go` to report `files:context.d`, conditional `Warn` `files:hooks.d`, and `hooks:<cli>` (with `; run gig hooks status`), committing failing tests first in `src/cmd/gig/doctor_test.go` and `src/cmd/gig/events_*_test.go` <!-- R6 -->

### Phase 4: Documentation, Skill Sync & Demo

- [x] T005 Update `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md` (run `just sync-skill` for `src/cmd/gig/skill.md`), `README.md`, add `docs/demos/hooks-context-rename.demo`, verify `just demo hooks-context-rename --before`, full `just test` (including binary link check), and read-only `gig hooks install --dry-run` against installed CLIs <!-- R7 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `fab/project/constitution.md` is at version `1.10.1`, Principle XI names `gig hooks` (`gig hooks install` / `gig hooks rm`, with `gig events` alias) alongside `gig mcp` and notes `gig-events:gig` relay marking
- [x] A-002 R2: `gig context add/ls/rm` reads and writes `~/.config/gig/context.d/<name>.yaml`, falls back fail-open to legacy `~/.config/gig/hooks.d/<name>.yaml` (`context.d/` wins on collision), `add` migrates and removes the legacy duplicate, and `rm` deletes from both directories (exit 1 only when absent from both)
- [x] A-003 R3: `gig context ls|add|rm` is the visible primary command, `gig hook ls|add|rm` works identically as a hidden alias, and `gig help-dump` exposes `context` with `aliases: ["hook"]` and no separate `hook` node
- [x] A-004 R4: `gig hooks ls|install|rm|status` is the visible primary command, `gig events ls|install|rm|status` works byte-identically as a hidden alias, on-disk `gig-events:<tool>`/`events.d/` formats are unchanged, and `gig help-dump` exposes `hooks` with `aliases: ["events"]` and no separate `events` node
- [x] A-005 R5: `gig role add` and `gig alias add` refuse `context`, `hook`, `hooks`, and `events` (exit 1); root completion offers `context` and `hooks` (not hidden aliases), and subcommand completions work on both primary commands and aliases
- [x] A-006 R6: `gig doctor` reports `files:context.d` (`ok` when clean/absent), emits conditional `Warn` `files:hooks.d` only when legacy `hooks.d/` entries, warnings, or directory errors exist, and reports lifecycle hook checks as `hooks:<cli>` with `; run gig hooks status` on warn
- [x] A-007 R7: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, `src/cmd/gig/skill.md` (synced via `just sync-skill`), `README.md`, and `docs/demos/hooks-context-rename.demo` are updated and verified

### Behavioral Correctness

- [x] A-008 R2: A hook present only in legacy `hooks.d/` still executes on `gig who` and appears in `gig context ls`, and re-adding it via `gig context add` or `gig hook add` migrates it to `context.d/` and deletes the legacy file
- [x] A-009 R4: Lifecycle hooks installed via `gig events install` report `current` under `gig hooks status` (and vice versa) with zero stale drift

### Scenario Coverage

- [x] A-010 R2: Unit and binary tests cover `context.d/` precedence over `hooks.d/`, fail-open warnings in either directory, `add` migration cleanup, and `rm` across `context.d/`-only, `hooks.d/`-only, both, and neither
- [x] A-011 R5: Binary tests cover `gig role add` and `gig alias add` refusals for all four reserved names (`context`, `hook`, `hooks`, `events`), unknown subcommand errors, and completion on primary commands and aliases
- [x] A-012 R7: Full `just test` (including binary link check for no `net/http` or `crypto/tls`), `just demo hooks-context-rename --before`, and read-only `gig hooks install --dry-run` against installed CLIs all succeed

### Edge Cases & Error Handling

- [x] A-013 R2: Unreadable or dangling-symlink `hooks.d/` stays fail-open on `gig who`/`gig context ls` and surfaces a non-fatal `Warn` `files:hooks.d` row in `gig doctor`
- [x] A-014 R6: Stale or dangling `hooks:<cli>` rows in `gig doctor` remain `Warn` (never `Fail`, doctor exits `0`) and direct the user to `gig hooks status`

### Code Quality

- [x] A-015 Pattern consistency: New and modified Go code follows surrounding command/internal separation (Constitution VIII) and naming conventions
- [x] A-016 No unnecessary duplication: Shared helper logic is reused across `context.d/` and `hooks.d/` loading and across primary commands and aliases (no duplicated command wiring)
- [x] A-017 Principles & Anti-Patterns (`code-quality.md`): Functions remain focused (≤50 lines without clear reason), no magic strings without named constants, and tests-first TDD git commit order (Constitution IX) is respected

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality and renames commands via Cobra aliases without making existing code redundant.

## Deferred Findings

- should-fix — `src/internal/hooks/files.go:86-89` — `loadDir` marks `seen[name] = true` before validating `roles.ValidName(name)` and parsing `readArgv(path)`. A malformed `context.d/<name>.yaml` therefore suppresses loading a valid fallback `hooks.d/<name>.yaml` (and masks duplicate invalid-name warnings in `hooks.d/`). Moving `seen[name] = true` after `readArgv` succeeds aligns strictly with R2 ("not already loaded from `context.d/`").
- should-fix — `src/cmd/gig/events.go:234,297` — stderr record write/remove failure messages still use the `"events: "` prefix (`"events: cannot record..."` / `"events: cannot remove..."`) instead of `"hooks: "` after promoting `gig events` to `gig hooks`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use Cobra `Aliases` (`context` ← `hook`, `hooks` ← `events`) instead of duplicate hidden command trees. | Matches `helpdump.go` (`HelpNode.Aliases`), `shorthand.go` (`reservedCommandNames`), and plan Reference § R1 with zero code duplication. | S:95 R:90 A:95 D:95 |
| 2 | Confident | Track legacy `hooks.d/` names, warnings, and directory errors on `hooks.Set` (`LegacyNames`, `LegacyWarnings`, `LegacyDirError`) so `gig doctor` emits `files:hooks.d` only when legacy state exists, while `Set.AllWarnings()` (or merged `Warnings`) still surfaces legacy file warnings to `gig context ls` and `gig who`. | Keeps clean installs free of deprecated `files:hooks.d` rows while accurately attributing `hooks.d/` warnings/errors in `doctor` and keeping `who`/`ls` fail-open warning reporting unchanged. | S:85 R:85 A:85 D:80 |
| 3 | Confident | Rename `CheckEventsPrefix` (`"events:"`) to `CheckHooksPrefix` (`"hooks:"`) and update existing `events_*_test.go` assertions accordingly, while keeping `hook:<name>` executable checks and `origin.preset: "hook"` unchanged. | Matches plan § R1 (`hooks:<cli>`) and R2's upcoming `hook-sub:<tool>` doctor naming while avoiding breaking `gig who --json` consumers. | S:85 R:85 A:80 D:65 |

3 assumptions (1 certain, 2 confident, 0 tentative).
