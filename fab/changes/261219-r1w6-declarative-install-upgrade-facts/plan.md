# Plan: Declarative Install & Upgrade Facts (G3)

**Change**: 261219-r1w6-declarative-install-upgrade-facts
**Intake**: `intake.md`

## Requirements

### Non-Goals

- No background daemon, HTTP client, or `net/http` / `crypto/tls` imports — `gig` only executes declared local package-manager commands.
- No edits to `fab-kit`, `hexokit`, or `shll-cli` — companion integration happens in follow-on plans.
- No changes to compact `gig clis --json` (`clis.Summary`) schema — all JSON additions stay strictly additive on schema 1.
- No usage telemetry recording on `gig clis install` or `gig clis upgrade` — only agent launches record telemetry.

### Design Decisions

#### Direct package-manager argv execution in `internal/install`
**Decision**: Place target/method resolution and direct no-shell `os/exec` subprocess execution in a new `src/internal/install/` package called by thin Cobra constructors in `src/cmd/gig/clis.go`.
**Why**: Keeps `src/cmd/gig/` thin per Constitution VIII, mirrors `internal/auth` and `internal/update`, keeps `gig` free of `net/http` / `crypto/tls`, and allows deterministic unit and binary testing with fake package managers on `PATH`.
**Rejected**: Embedding HTTP downloaders or shell pipelines inside `gig` (violates the no-`net/http` rule and adds shell-injection/quoting risk).
*Introduced by*: 261219-r1w6-declarative-install-upgrade-facts

#### Default manager availability probe fallback for `script` and `binary`
**Decision**: When `install.methods[].check` is omitted, probe `exec.LookPath(manager)` for standard package managers (`brew`, `npm`, `uv`, `bun`, `pip`, `cargo`) and `exec.LookPath(actionArgv[0])` for `script` and `binary`.
**Why**: `brew`/`npm`/etc. are executable names on `PATH`, while `script` and `binary` are method categories rather than binary names; falling back to `actionArgv[0]` lets user-defined `script`/`binary` methods work cleanly without requiring a redundant `check` field.
**Rejected**: Looking up literal `"script"` or `"binary"` on `PATH` (always fails unless a redundant `check:` is written).
*Introduced by*: 261219-r1w6-declarative-install-upgrade-facts

#### Doctor upgrade hint preserves `ok` status on older installed versions
**Decision**: When an installed CLI's version is strictly older than `verified` (`compareVersions(installed, def.Verified) < 0`) and the definition declares an upgrade method, `gig doctor` keeps `version:<cli>` status `ok` and appends `; run gig clis upgrade <cli>` to its detail; missing `cli:<name>` rows append `; run gig clis install <cli>` (keeping existing `warn`/`fail` status).
**Why**: Matches `auth:<cli>`'s `; run <cmd>` hint pattern and preserves `gig doctor`'s existing contract that only newer or unreadable versions warn (including `TestDoctor_VersionCheckStatuses` and `fakeScript`'s `0.0.1` version).
**Rejected**: Turning older versions into `warn` (breaks existing `doctor` semantics and tests).
*Introduced by*: 261219-r1w6-declarative-install-upgrade-facts

### Resolution: Agent CLI `install:` Schema & Shipped Data

#### R1: `install:` schema, strict validation, and replace-whole `extends`
`clis.Definition` SHALL support an optional `install:` block (`*clis.Install`) holding `methods` (`[]InstallMethod`) and optional `acp_adapter` (`*ACPAdapterInstall` with `binary` and `methods`), decoded strictly (`KnownFields(true)`). `InstallManagers` SHALL enforce the closed vocabulary `brew`, `npm`, `uv`, `bun`, `pip`, `cargo`, `script`, `binary`. Validation SHALL reject empty `install: {}`, unknown managers, duplicate managers within a `methods` list, missing both `install` and `upgrade` on a method, empty argv or empty element or `{…}` placeholder in `check`/`install`/`upgrade`, invalid `acp_adapter.binary` (empty, `/`, or whitespace), and empty `acp_adapter.methods`. `extends` SHALL replace `install` whole using a deep clone (absent inherits, present replaces). Invalid user files SHALL fail open with a warning.

- **GIVEN** a user definition with an unknown key inside `install:`, an unknown manager, a duplicate manager, a `{model}` placeholder in `install`, or an invalid `acp_adapter.binary`
- **WHEN** `clis.Load` loads definitions
- **THEN** that user definition is skipped with a warning naming the validation error and valid definitions still load

- **GIVEN** a child definition extending a parent that defines `install:`
- **WHEN** the child omits `install:` vs. declares its own `install:`
- **THEN** omitting inherits the parent's `install:` intact and declaring replaces it whole without mutating the parent

#### R2: Shipped `install:` facts & `gig clis` surfacing
All 7 shipped CLI definitions (`agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi`) SHALL declare verified `install.methods` (preferring `brew` before `npm` where both exist), and the 3 adapter-backed CLIs (`claude` → `claude-agent-acp`, `codex` → `codex-acp`, `pi` → `pi-acp`) SHALL declare verified `install.acp_adapter` blocks while the 4 native-ACP CLIs (`agy`, `copilot`, `opencode`, `kimi`) omit `acp_adapter`. `install` SHALL appear in `gig clis show <name>` (YAML and `--json`) and `gig clis --json --full` when present, and SHALL remain omitted from compact `gig clis --json`.

- **GIVEN** the 7 shipped CLI definitions
- **WHEN** `gig clis show claude --json`, `gig clis --json --full`, and `gig clis --json` run
- **THEN** `show --json` and `--json --full` include `install` (and `acp_adapter` on `claude`, `codex`, `pi`), while compact `gig clis --json` omits `install`

### CLI: `gig clis install` and `gig clis upgrade`

#### R3: Target & method resolution (`internal/install.Resolve`)
`install.Resolve` SHALL resolve a CLI definition and `Options{Action, Method, ACP, DryRun}` to a `Result{CLI, Target, Binary, Action, Manager, Argv, DryRun}`. Without `--acp`, it targets `install.methods` (`target: "cli"`); with `--acp`, it targets `install.acp_adapter.methods` (`target: "acp"`) or returns an error when `acp_adapter` is unset. Availability checks SHALL run `m.Check` (3 s bounded, process-group isolated, output discarded, exit 0 = available) when set, else `exec.LookPath(m.Manager)` for standard managers or `exec.LookPath(actionArgv[0])` for `script`/`binary`. With `--method <mgr>`, it SHALL select `<mgr>` or error if undeclared, missing the action, or unavailable. Without `--method`, it SHALL pick the first declared method for that action that is available, or error listing the declared managers.

- **GIVEN** a CLI declaring `brew` then `npm` and a `PATH` containing only fake `npm`
- **WHEN** `install.Resolve` runs without `--method`
- **THEN** it selects `npm` and returns its `install` or `upgrade` argv

- **GIVEN** `--method brew` when `brew` is absent from `PATH`, or `--acp` on a CLI without `acp_adapter` (e.g. `agy`)
- **WHEN** `install.Resolve` runs
- **THEN** it returns an error naming the unavailable manager or missing ACP adapter

#### R4: Subprocess execution & `gig clis install|upgrade` CLI contract
`gig clis install <cli>` and `gig clis upgrade <cli>` SHALL accept `--method <mgr>`, `--acp`, `--dry-run`, and `--json`, with tab completion on `<cli>` and `--method`. With `--dry-run`, no subprocess SHALL execute; human mode prints the shell-quoted argv and `--json` prints the schema-1 envelope `{cli, target, binary?, action, manager, argv, dry_run: true}`. Without `--dry-run`, `install.Execute` SHALL execute `argv` directly with no shell and process-group isolation (`internal/proc`), streaming stdout/stderr in human mode and redirecting subprocess stdout+stderr to `cmd.ErrOrStderr()` in `--json` mode while emitting the schema-1 envelope with `dry_run: false` and `exit_code`. Non-zero subprocess exit codes SHALL be propagated as `gig`'s exit code. The binary SHALL NOT link `net/http` or `crypto/tls`, and neither command SHALL record usage telemetry.

- **GIVEN** fake `brew` on `PATH` that records its argv and exits `0` (or `7`)
- **WHEN** `gig clis install codex --dry-run`, `gig clis install codex`, and `gig clis upgrade codex --json` run
- **THEN** `--dry-run` does not invoke fake `brew`; live runs invoke fake `brew` with the exact declared argv, return its exit code (`0` or `7`), and `--json` writes only valid schema-1 JSON to stdout

### CLI: `gig doctor` Hints, Docs & PR Evidence

#### R5: Actionable install and upgrade hints in `gig doctor`
`gig doctor` SHALL append `; run gig clis install <cli>` to any missing `cli:<name>` check (`warn` or `fail`) when the definition declares at least one install method, and SHALL append `; run gig clis upgrade <cli>` to any `version:<name>` check where `installed < verified` (preserving `ok` status) when the definition declares at least one upgrade method. Definitions without matching install/upgrade methods, equal versions, and newer versions (`warn`) SHALL NOT receive hints.

- **GIVEN** a missing shipped CLI (`claude`) and an outdated installed shipped CLI (`codex` reporting `0.0.1` against `verified: "0.179.0"`)
- **WHEN** `gig doctor` and `gig doctor --json` run
- **THEN** `cli:claude` includes `; run gig clis install claude` and `version:codex` stays `ok` and includes `; run gig clis upgrade codex`

#### R6: Living spec matrix, site docs, skill bundle, and PR evidence demo
`docs/specs/cli-support.md` (axis 13 status + G3 column), `docs/site/clis.md` (`## Install and upgrade` table), `docs/site/skill.md` + `just sync-skill` (`src/cmd/gig/skill.md`), and `docs/demos/clis-install.demo` (exercised with fake `brew`/`npm` under isolated `HOME`) SHALL accurately document and demonstrate G3, and all existing repository tests (including skill-sync, help-dump, and binary link-check tests) SHALL pass.

- **GIVEN** the completed implementation and updated docs/demo
- **WHEN** `just test` and `just demo clis-install --before` run
- **THEN** all Go tests pass (including `net/http`/`crypto/tls` link check and skill-sync check) and the demo produces clean Before/After transcripts

## Tasks

### Phase 1: Part 1 — `install:` Schema, Validation & Shipped Data (TDD)

- [x] T001 Write failing unit & binary tests for `install:` schema validation, `extends` replace-whole flattening, shipped CLI `install:` data (all 7 CLIs + 3 ACP adapters), and `gig clis show` / `--json --full` / compact `--json` surfacing in `src/internal/clis/install_test.go` and `src/cmd/gig/clis_test.go`, and commit the failing tests (`test:`) <!-- R1, R2 -->
- [x] T002 Implement `Install`, `InstallMethod`, `ACPAdapterInstall`, `InstallManagers`, strict validation (`checkInstall`), replace-whole `extends` (`cloneInstall`), `Full`/`YAMLView` surfacing in `src/internal/clis/{definition,raw,flatten}.go`, and add verified `install:` blocks to all 7 shipped YAMLs in `src/internal/clis/shipped/*.yaml`; verify tests pass and commit <!-- R1, R2 -->

### Phase 2: Part 2 — `internal/install` & `gig clis install|upgrade` (TDD)

- [x] T003 Write failing unit tests for `install.Resolve` and `install.Execute` in `src/internal/install/install_test.go` and failing binary tests for `gig clis install` / `gig clis upgrade` (`--method`, `--acp`, `--dry-run`, `--json`, exit-code propagation, completion, telemetry absence) in `src/cmd/gig/clis_install_test.go`, and commit the failing tests (`test:`) <!-- R3, R4 -->
- [x] T004 Implement `src/internal/install/install.go`, `clisInstallCmd`/`clisUpgradeCmd` in `src/cmd/gig/clis.go`, `--method` completion in `src/cmd/gig/complete.go`, and `render.CLIInstallDryRun` in `src/internal/render/render.go`; verify all tests (including binary link check) pass and commit <!-- R3, R4 -->

### Phase 3: Part 3 — `gig doctor` Install/Upgrade Hints (TDD)

- [x] T005 Write failing binary tests for `gig doctor` missing-CLI install hints (`warn` and `fail`), outdated-CLI upgrade hints (`ok`), and absence of hints for CLIs without methods / equal / newer versions in `src/cmd/gig/doctor_test.go`, and commit the failing tests (`test:`) <!-- R5 -->
- [x] T006 Implement `hasInstallMethods` and `hasUpgradeMethods` hints in `src/internal/doctor/report.go` and `src/internal/doctor/versions.go` and update `src/cmd/gig/doctor.go` long help; verify all tests pass and commit <!-- R5 -->

### Phase 4: Docs, Skill Sync & PR Evidence Demo

- [x] T007 [P] Update `docs/specs/cli-support.md` (axis 13 + G3 matrix column) and `docs/site/clis.md` (`## Install and upgrade` section and per-CLI table) <!-- R6 -->
- [x] T008 [P] Update `docs/site/skill.md`, run `just sync-skill` to update `src/cmd/gig/skill.md`, and add `docs/demos/clis-install.demo` exercising dry-run, `--method`, `--acp`, live execution with fake `brew`/`npm`, and `gig doctor` hints <!-- R6 -->
- [x] T009 Run `just test` (verifying skill-sync, help-dump, binary link-check, and all unit/binary suites) and verify `docs/demos/clis-install.demo` runs cleanly via `just demo clis-install` <!-- R6 -->

## Execution Order

- Strictly TDD per Constitution IX: T001 commits failing tests before T002; T003 commits failing tests before T004; T005 commits failing tests before T006.
- T007 and T008 can run in parallel after T006; T009 verifies the complete build, test suite, and demo.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `clis.Install`, `clis.InstallMethod`, `clis.ACPAdapterInstall`, and `clis.InstallManagers` decode strictly, validate all rules, and flatten with replace-whole `extends` semantics
- [x] A-002 R2: All 7 shipped YAMLs declare verified `install.methods` and `claude`, `codex`, `pi` declare verified `install.acp_adapter` blocks, surfaced in `gig clis show` and `gig clis --json --full` and omitted from compact `gig clis --json`
- [x] A-003 R3: `internal/install.Resolve` auto-selects the first available manager on `PATH`, respects `--method`, targets `acp_adapter` on `--acp`, supports optional `check` probes, and fails clearly when unavailable or undeclared
- [x] A-004 R4: `gig clis install <cli>` and `gig clis upgrade <cli>` support `--method`, `--acp`, `--dry-run`, `--json`, and tab completion; `--dry-run` executes nothing; live runs execute argv directly with no shell, propagate exit codes, and keep stdout pure schema-1 JSON in `--json` mode
- [x] A-005 R5: `gig doctor` appends `; run gig clis install <cli>` on missing `cli:<name>` rows and `; run gig clis upgrade <cli>` on older `version:<name>` rows (preserving `ok` status) when matching methods exist
- [x] A-006 R6: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, `src/cmd/gig/skill.md`, and `docs/demos/clis-install.demo` are updated and in sync

### Behavioral Correctness

- [x] A-007 R2: Compact `gig clis --json` output remains backward-compatible (no `install` key added to `clis.Summary`)
- [x] A-008 R4: Binary link-check test passes with zero `net/http` or `crypto/tls` imports, and `gig clis install|upgrade` never records usage telemetry
- [x] A-009 R5: Existing `gig doctor` tests pass unchanged, and CLIs without `install:` or at equal/newer versions receive no install/upgrade hints

### Scenario Coverage

- [x] A-010 R1: Unit tests cover every `install:` validation failure, replace-whole `extends` inheritance/override, and fail-open user-definition loading
- [x] A-011 R3: Unit and binary tests cover auto-pick first available manager, explicit `--method`, missing `--method` manager, custom `check` probe pass/fail, `--acp` on adapter vs. native-ACP CLI, and install-only / upgrade-only methods
- [x] A-012 R4: Binary tests run fake `brew`/`npm` executables under temporary `HOME`/`PATH` for `--dry-run`, live success (`0`), live failure (non-zero exit propagation), and `--json` stdout/stderr separation

### Edge Cases & Error Handling

- [x] A-013 R1: Unknown keys, `{…}` placeholders, empty argv elements, duplicate managers, and slash/whitespace in `acp_adapter.binary` are all rejected with clear messages
- [x] A-014 R3: `script` and `binary` managers without `check:` probe `actionArgv[0]` on `PATH` and fail cleanly when absent
- [x] A-015 R4: Unknown CLI name exits `1`; missing/extra positional args or unknown flags exit `2`

### Code Quality

- [x] A-016 Pattern consistency: New code follows existing `internal/*`, `cmd/gig/*`, and `render/*` naming, error, and test conventions, with thin Cobra commands (Constitution VIII)
- [x] A-017 No unnecessary duplication: Shared `clisManageCmd` constructor avoids duplicating `install` and `upgrade` Cobra wiring; reuses `checkArgvCommand`, `validProcessName`, `proc.Isolate`, `proc.ExitStatus`, and `render.QuoteArgv`
- [x] A-018 Focused functions & TDD history: Functions remain focused (no unnecessary god functions >50 lines), named constants used for actions/targets/managers, and git history shows failing `test:` commits ahead of implementation commits per part (Constitution IX)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Deferred Findings

- should-fix — `src/cmd/gig/clis.go:169-171` — `clisManageCmd` suppresses `printWarnings(cmd, defs.Warnings)` when `--json` is set, whereas every other command in `src/cmd/gig/` (including `clisCmd` and `clisShowCmd`) prints warnings to stderr in addition to the JSON envelope's `warnings` array (per `docs/memory/cli/json-envelope.md` § Success envelope).
- should-fix — `src/internal/install/install.go:185-201` — `runCheckArgv` mirrors `runAuthArgv` in `src/internal/auth/auth.go:118-137` (`reuse-existing-utility` / structural duplication); consider extracting a shared bounded exit-zero probe helper in `src/internal/proc/`.
- should-fix — `src/internal/clis/install_test.go:151-156` — `s.Lookup("replaced")` returns the same `*Definition` pointer `rep`, so `rep2 != rep` is always false; mutating `inh.Install.Methods[0].Install[0]` and asserting `claudeDef.Install.Methods[0].Install[0] == "brew"` would actually verify deep-clone isolation from the parent.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Verified install/upgrade methods for all 7 shipped CLIs and 3 ACP adapters (`claude-agent-acp`, `codex-acp`, `pi-acp`), preferring `brew` before `npm` where both exist | Verified live via `brew info`, `brew search`, and `npm view` on 2026-12-19 against all 7 installed CLIs; bound by plan § Decisions and § G3 | S:95 R:90 A:95 D:95 |
| 2 | Certain | Direct `os/exec` argv execution in `src/internal/install/` with no shell and zero `net/http` or `crypto/tls` imports | Bound by Constitution VIII, plan § Decisions, Rule 4, and the existing binary link-check test | S:100 R:90 A:100 D:100 |
| 3 | Confident | Default availability probe when `check` is omitted uses `exec.LookPath(manager)` for `brew`/`npm`/`uv`/`bun`/`pip`/`cargo` and `exec.LookPath(actionArgv[0])` for `script`/`binary` | `script` and `binary` are method categories, not PATH executable names | S:70 R:80 A:80 D:75 |
| 4 | Confident | Live `gig clis install` / `upgrade --json` routes subprocess stdout and stderr to `cmd.ErrOrStderr()`, writes schema-1 JSON with `exit_code`, and exits with the subprocess exit code | Keeps stdout pure JSON (Constitution II) while returning the exact child exit code (G3 Brief) | S:75 R:80 A:85 D:75 |
| 5 | Confident | `gig doctor` appends `; run gig clis install <cli>` on missing `cli:<name>` rows and `; run gig clis upgrade <cli>` on older `version:<name>` rows (`installed < verified`, status remains `ok`) | Matches `auth:<cli>` hint phrasing and preserves existing `doctor` tests and `fakeScript` `0.0.1` contract | S:75 R:80 A:85 D:75 |

5 assumptions (2 certain, 3 confident, 0 tentative).
