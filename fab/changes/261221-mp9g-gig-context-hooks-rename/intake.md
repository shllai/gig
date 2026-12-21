# Intake: Rename `gig hook` to `gig context` and `gig events` to `gig hooks` (R1)

**Change**: 261221-mp9g-gig-context-hooks-rename
**Created**: 2026-12-21

## Origin

> Execute step R1 (Rename gig hook -> gig context (context.d/ + legacy hooks.d/ fallback) and gig events -> gig hooks (with hidden aliases + Constitution XI patch 1.10.0 -> 1.10.1)) of the plan at /home/ubuntu/code/shllai/gig/fab/plans/sahil/26-12-20-gig-hooks-relay.md. Read the whole plan first (Decisions and Rules bind you), then implement only the R1 Brief.

This change implements **Step R1** (and strictly only R1 — R2 is a separate subsequent change) of `fab/plans/sahil/26-12-20-gig-hooks-relay.md`. All design decisions, the Constitution XI patch (`1.10.0 → 1.10.1`), and execution rules are locked in the plan doc and pre-approved for unattended execution.

## Why

1. **Unintuitive command naming.** Today `gig hook` (singular) manages preset context providers (`xk gig-context`), while agent CLI lifecycle hooks live under `gig events`. Users naturally reach for `gig hooks install` when managing agent lifecycle hooks, and `gig context` is far clearer for preset context providers.
2. **Zero-collision directory separation before the relay (R2).** Moving context providers from `~/.config/gig/hooks.d/` to `~/.config/gig/context.d/` (with transparent read-time fallback to legacy `hooks.d/`) eliminates naming confusion with lifecycle hooks while keeping every existing installation working without manual migration.
3. **Backward compatibility during transition.** Downstream consumers (`hexokit`, user scripts) currently invoke `gig hook ls|add|rm` and `gig events ls|install|rm|status` and expect existing on-disk `gig-events:<tool>` marks and `events.d/<tool>.yaml` records to remain valid. Keeping `hook` and `events` as hidden Cobra aliases and preserving on-disk lifecycle marks ensures zero breakage before downstream migration.

## What Changes

Implementation follows the three parts of the R1 Brief in order, strictly **tests-first** (Constitution IX: failing `test:` commit before implementation per part).

### Part 1 — Constitution XI Patch (`1.10.0 → 1.10.1`) & `gig context` (`context.d/` + Legacy `hooks.d/` Fallback)

#### 1.1 Constitution XI Patch (`fab/project/constitution.md`)
- Update Principle XI heading and body to name `gig hooks` (`gig hooks install` / `gig hooks rm`, noting the backward-compatible `gig events` alias) alongside `gig mcp`.
- Note that `gig hooks install` marks its own relay entries with `gig` (`gig-events:gig`).
- Preserve all existing ownership, non-clobber, `gig chat import`, and Usage Telemetry rules verbatim.
- Bump Governance version `1.10.0 → 1.10.1`, update `Last Amended` to `2026-12-21`, and append an HTML amendment comment referencing `261221-mp9g`.

#### 1.2 Storage & Fallback (`src/internal/hooks/files.go`, `src/internal/hooks/hooks.go`)
- Primary directory: `~/.config/gig/context.d/<name>.yaml` (`dirName = "context.d"`).
- Legacy fallback directory: `~/.config/gig/hooks.d/<name>.yaml` (`legacyDirName = "hooks.d"`).
- `hooks.Set`: retain `Hooks []Hook`, `Warnings []string`, `DirError error`, and add `LegacyNames []string`, `LegacyWarnings []string`, `LegacyDirError error` so `gig doctor` can distinguish `context.d/` diagnostics from legacy `hooks.d/` entries/errors while lookups stay fail-open.
- `hooks.Load(root string) *Set`:
  1. Read `<root>/context.d/*.yaml` with existing rules (skip dirs, non-`.yaml`, dotfiles; validate name via `roles.ValidName`; parse `argv` via `readArgv`; fail-open warnings in `Set.Warnings`; store `os.ReadDir` error in `Set.DirError`). Track loaded names in a `seen` map (`context.d/` wins if the same `<name>` exists in both directories).
  2. Read `<root>/hooks.d/*.yaml` as fallback:
     - If missing (`os.ErrNotExist` and absent, not a dangling symlink), treat silently as empty (`LegacyDirError` nil).
     - On a non-absent read error (e.g., permission denied, dangling symlink), store in `Set.LegacyDirError` (fail-open; never fail lookups).
     - For each `*.yaml` file not already in `seen`: apply the same validation and `readArgv` rules; warnings go to `Set.LegacyWarnings` (and are included in `Set.Warnings` for `ls`/lookup stderr reporting, or merged without duplication — ensure `gig context ls` / `gig who` emit warnings on stderr/envelope while `doctor` attributes `context.d/` warnings to `files:context.d` and `hooks.d/` warnings to `files:hooks.d`). Append valid legacy hooks to `Set.Hooks` with `Path` pointing to `<root>/hooks.d/<name>.yaml`, and append `name` to `Set.LegacyNames`.
  3. Sort `Set.Hooks` byte-wise by `Name` (and `Set.LegacyNames` sorted) so run order is deterministic across both directories.
- `hooks.Add(root, name string, argv []string) (Hook, error)`:
  - Atomically writes `<root>/context.d/<name>.yaml` via `config.AtomicWrite`.
  - Best-effort migration cleanup: if `<root>/hooks.d/<name>.yaml` exists, remove it (`_ = os.Remove(legacyPath)`) so no duplicate remains.
  - Returns `Hook{Name: name, Argv: argv, Path: filepath.Join(root, "context.d", name+".yaml")}`.
- `hooks.Remove(root, name string) error`:
  - Removes `<root>/context.d/<name>.yaml` and/or `<root>/hooks.d/<name>.yaml`.
  - If removing an existing file fails with any error other than `os.ErrNotExist`, return that error.
  - If absent from both directories, return `fmt.Errorf("hook %q does not exist", name)` (exit 1).
  - If removed from either (or both), return `nil` (exit 0).
- The 300 ms runtime contract, stdin/stdout JSON contract, `{"builtin": true}` support, and `resolve.OriginHook` (`"hook"`) remain unchanged.

#### 1.3 `gig context` Command & Hidden `gig hook` Alias (`src/cmd/gig/hook.go` or `context.go`, `src/cmd/gig/main.go`)
- Promote `hookCmd()` to `contextCmd()` with:
  - `Use: "context"`
  - `Aliases: []string{"hook"}`
  - Subcommands: `ls`, `add <name> -- <command> [args...]`, `rm <name>` (identical flags `--json`, identical JSON schema-1 output `{name, argv, path}` / `{name, removed}`, identical exit codes 0/1/2, identical `completeHooks` tab-completion on `rm`).
- Update `Short`, `Long`, `Example`, and usage error text to present `gig context` and `~/.config/gig/context.d/<name>.yaml` (mentioning legacy `hooks.d/` fallback and `gig hook` compatibility alias).
- Cobra `Aliases: []string{"hook"}` keeps `gig hook ls|add|rm` working identically while omitting `hook` from `gig -h` Available Commands and root completion, and emitting `aliases: ["hook"]` on the `context` node in `gig help-dump`.

---

### Part 2 — `gig hooks` Primary Command, Hidden `gig events` Alias, Reservations, Completion & `gig doctor`

#### 2.1 `gig hooks` Command & Hidden `gig events` Alias (`src/cmd/gig/events.go`, `src/cmd/gig/main.go`)
- Promote `eventsCmd()` to `hooksCmd()` with:
  - `Use: "hooks"`
  - `Aliases: []string{"events"}`
  - Subcommands: `ls [cli]`, `install --by <tool> [--cli C]... [--dry-run] [--json] -- <argv...>`, `rm --by <tool> [--cli C]... [--dry-run] [--json]`, `status [--json]`.
- Update `Short`, `Long`, `Example` across `hooks` and its subcommands to present `gig hooks` (while `gig events ls|install|rm|status` continues working byte-identically via Cobra's alias dispatch).
- Update root `Long` description in `src/cmd/gig/main.go` to reference `(hooks)` for lifecycle hooks and `(context)` for context providers.
- **Wire-compatibility invariant (CRITICAL):** Do NOT change any on-disk lifecycle marks or paths in R1. `gig-events:<tool>`, `// managed-by: gig events --by <tool> — do not edit`, `# >>> gig events: <tool> >>>`, and `~/.config/gig/events.d/<tool>.yaml` MUST stay byte-identical so existing installs remain `current` under `gig hooks status` / `gig events status`.

#### 2.2 Reserved Command Names & Suggestions (`src/cmd/gig/shorthand.go`, `names_test.go`, `role_test.go`, `alias_test.go`, `complete_test.go`)
- `reservedCommandNames(root)` already collects both `cmd.Name()` and `cmd.Aliases` for every root command, reserving all four names: `context`, `hook`, `hooks`, and `events`.
- Add explicit tests verifying:
  - `gig role add context --by t`, `gig role add hook --by t`, `gig role add hooks --by t`, `gig role add events --by t` are all refused (exit 1).
  - `gig alias add context session`, `gig alias add hook session`, `gig alias add hooks session`, `gig alias add events session` are all refused (exit 1).
  - `gig help-dump` exposes `context` (`aliases: ["hook"]`, children `ls`, `add`, `rm`) and `hooks` (`aliases: ["events"]`, children `ls`, `install`, `rm`, `status`), with no separate `hook` or `events` root nodes.
  - Shell completion (`__complete`) offers `context` and `hooks` at root, completes context provider names (from `context.d/` and legacy `hooks.d/`) on `gig context rm` and `gig hook rm`, and completes CLIs on `gig hooks ls` / `gig hooks install --cli` / `gig events ls`.
  - Unknown subcommand errors on `gig context` / `gig hook` / `gig hooks` / `gig events` report cleanly (exit 2).

#### 2.3 `gig doctor` Updates (`src/internal/doctor/report.go`, `src/internal/doctor/events.go`, `src/cmd/gig/doctor.go`)
- Context directory check:
  - Rename `checkHookFiles` from `files:hooks.d` to `files:context.d` (human label `context.d/`).
  - Report `context.d/` warnings / directory errors on `files:context.d` (`ok` with `all read` when absent or clean).
  - When legacy `hooks.d/` has any loaded entries, warnings, or a non-absent directory error, add non-fatal `Warn` row(s) under `files:hooks.d` noting the legacy entries (e.g. `legacy entries (<names>); re-add with gig context add to migrate to context.d/`) or the specific `hooks.d/` warning/error. When `hooks.d/` is absent or empty with no errors, emit no `files:hooks.d` row.
- Lifecycle hook check:
  - Rename `CheckEventsPrefix` from `"events:"` to `"hooks:"` (`hooks:<cli>`, rendered in human output as `hooks <cli>`), updating its warning hint from `; run gig events status` to `; run gig hooks status`. Update `doctorCmd()` help text accordingly.
- Keep `hook:<name>` executable checks (for loaded context providers) and `Here` (`origin.preset: "hook"`) unchanged so `gig who --json` and `doctor` `Here` consumers do not break.

---

### Part 3 — Docs, Living Spec Matrix, Skill Sync & PR Evidence Demo

- Update `docs/specs/cli-support.md`: Capability Axis 5 (`gig hooks`, noting `gig events` alias) and any `gig hook` references.
- Update `docs/site/clis.md`: `gig hooks` commands, `gig events` alias note, `hooks:<cli>` doctor row.
- Update `docs/site/skill.md` and run `just sync-skill` (updates embedded `src/cmd/gig/skill.md` so the sync test passes).
- Update `README.md`: command summary, feature bullets, and examples for `gig context` (`context.d/`, `gig hook` alias) and `gig hooks` (`gig events` alias).
- Add `docs/demos/hooks-context-rename.demo` and run `just demo hooks-context-rename --before` to verify PR evidence under isolated temporary `HOME`/`PATH`.
- Verify `gig hooks install --dry-run` against the real installed CLIs on the host (read-only) without modifying real `~/.config/gig/` or real agent configs.
- Verify the existing binary link-check test (no `net/http` or `crypto/tls`) passes.

## Affected Memory

- `cli/commands`: (modify) Document `gig context` (with `gig hook` alias) and `gig hooks` (with `gig events` alias), updated `gig doctor` rows (`files:context.d`, conditional `files:hooks.d`, `hooks:<cli>`), reserved command names, completion, and exit codes.
- `cli/json-envelope`: (modify) Update command headings (`gig context`, `gig hooks`), `doctor` check names (`files:context.d`, conditional `files:hooks.d`, `hooks:<cli>`), and `help-dump` aliases.
- `resolution/context-hooks`: (modify) Document `context.d/` primary storage, fail-open legacy `hooks.d/` fallback, `add` migration cleanup, `rm` removal from both dirs, `gig context` / `gig hook` alias, and `doctor` reporting.
- `resolution/lifecycle-events`: (modify) Document `gig hooks` primary command, hidden `gig events` alias, unchanged on-disk `gig-events:<tool>` / `events.d/` formats, and `doctor` `hooks:<cli>` row.
- `resolution/roles-and-resolver`: (modify) Update config root directory list (`context.d/` + legacy `hooks.d/` fallback) and reserved command names (`context`, `hook`, `hooks`, `events`).

## Impact

- **Constitution**: `fab/project/constitution.md` (`1.10.0 → 1.10.1`, pre-approved patch in plan).
- **Internal packages**: `src/internal/hooks/` (`files.go`, `hooks.go`, `hooks_test.go`), `src/internal/doctor/` (`report.go`, `events.go`, `paths.go`, `report_test.go`).
- **Command layer & tests**: `src/cmd/gig/` (`main.go`, `hook.go`/`context.go`, `events.go`, `doctor.go`, `main_test.go`, `hook_test.go`, `events_*_test.go`, `doctor_test.go`, `names_test.go`, `role_test.go`, `alias_test.go`, `complete_test.go`, `skill.md`).
- **Docs & demo**: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, `README.md`, `docs/demos/hooks-context-rename.demo`.
- **Out of scope**: R2 (`gig hooks subscribe`/`unsubscribe`/`emit`, bare `gig hooks install` relay mode, `--adopt`, `subscribers.d/`), `hexokit`, `fab-kit`, and releasing `v0.7.0`.

## Open Questions

None — all design decisions and the Constitution XI patch wording are locked in `fab/plans/sahil/26-12-20-gig-hooks-relay.md`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Primary commands are `gig context` (with Cobra alias `hook`) and `gig hooks` (with Cobra alias `events`), hiding aliases from top-level help and root completion while exposing them via `HelpNode.Aliases` in `help-dump`. | Explicitly locked in plan Decisions and Reference § R1; `src/internal/toolkit/helpdump.go` already supports `Aliases` on `HelpNode` and `src/cmd/gig/shorthand.go` reserves both `cmd.Name()` and `cmd.Aliases`. | S:95 R:90 A:95 D:95 |
| 2 | Certain | Context providers use `~/.config/gig/context.d/<name>.yaml` with read-time fallback to legacy `~/.config/gig/hooks.d/<name>.yaml` (`context.d/` wins on collision; `add` writes `context.d/` and best-effort removes legacy copy; `rm` deletes from both and exits 1 only if absent from both). | Explicitly specified in plan Decisions, Reference § R1, and Brief R1 Part 1. | S:95 R:90 A:95 D:95 |
| 3 | Certain | On-disk lifecycle hook marks (`gig-events:<tool>`, `// managed-by: gig events --by <tool> — do not edit`, `# >>> gig events: <tool> >>>`) and `~/.config/gig/events.d/` stay byte-identical in R1. | Plan Decisions explicitly keep `events.d/` and `gig-events:<tool>` marks unchanged so existing installed hooks do not go stale on upgrade and `gig events` remains byte-compatible. | S:95 R:95 A:95 D:95 |
| 4 | Certain | Patch `fab/project/constitution.md` (`1.10.0 → 1.10.1`) Principle XI in R1 to name `gig hooks` (with `gig events` alias) alongside `gig mcp` and note `gig-events:gig` relay marking. | Pre-approved in plan header, Decisions table, and R1 Brief Part 1. | S:95 R:95 A:95 D:95 |
| 5 | Confident | Update `gig doctor` check names to `files:context.d` (with conditional `Warn` `files:hooks.d` only when legacy entries, warnings, or directory errors exist) and `hooks:<cli>` (with `; run gig hooks status` hint), while preserving `hook:<name>` binary checks and `origin.preset: "hook"` in `who`/`Here` JSON. | Plan § R1 calls for reporting `context.d/` (noting legacy `hooks.d/` entries if present) and updating doctor lifecycle labels (`hooks:<cli>` or backward-compatible display) with `json-envelope.md` updated; preserving `origin.preset: "hook"` avoids breaking downstream `gig who --json` consumers. | S:85 R:85 A:80 D:65 |
| 6 | Certain | Follow Constitution IX (failing `test:` commit before implementation per part), keep `net/http` and `crypto/tls` unlinked, update all 4 doc targets + `just sync-skill`, and add `docs/demos/hooks-context-rename.demo`. | Bound by plan Rules #3–#7 and Constitution IX. | S:95 R:95 A:95 D:95 |

6 assumptions (5 certain, 1 confident, 0 tentative, 0 unresolved).
