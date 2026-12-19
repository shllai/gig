# Plan: Approval Modes & Extended Lifecycle Events (G2)

**Change**: 261219-tx6s-approval-modes-extended-events
**Intake**: `intake.md`

## Requirements

### Non-Goals

- Presets remain strictly `{cli, model, effort}` — approval modes are one-launch flags only and MUST NOT be stored in presets or config files (Constitution VI).
- `gig` MUST NOT link `net/http` or `crypto/tls` (enforced by existing binary link test).
- `fab-kit`, `hexokit`, and `shll-cli` are not edited in this change.
- Horizontal CLI expansion and other plan steps (G3–G6) are out of scope.

### Design Decisions

#### Declarative `events.config_flag` instead of hardcoded Codex branch
**Decision**: Express Codex's `features.codex_hooks = true` toggle declaratively on `clis.Events` via `config_flag: { path, section, key }`, while storing `codex_config_enabled: true` (and optional `codex_config_prev: false`) in `events.d/<tool>.yaml`.
**Why**: Keeps every per-CLI fact in YAML data with zero `if def.Name == "codex"` code paths (Constitution V), reuses `events.path` expansion and `..` safety checks, and keeps the exact `codex_config_enabled: true` ownership record specified by the G2 contract.
**Rejected**: Hardcoding a `def.Name == "codex"` branch inside `src/internal/events/`, which violates Constitution V and makes user-defined or extended Codex definitions unable to inherit or override the path.
*Introduced by*: 261219-tx6s-approval-modes-extended-events

#### Standalone `{approval}` splice preserves preceding flags when empty
**Decision**: `{approval}` MUST be its own element in `start`/`run` and splices 0..N arguments in place; when empty, it drops ONLY the `{approval}` element and never drops a preceding `-`-prefixed flag.
**Why**: Commands like `claude -p {approval}` have a bare flag immediately before `{approval}`; dropping `-p` when `ask: []` would break headless execution, unlike value-taking flags such as `--model {model}`.
**Rejected**: Reusing empty-placeholder adjacent-flag dropping for `{approval}`, which would delete `-p` on `claude run --approval ask`.
*Introduced by*: 261219-tx6s-approval-modes-extended-events

#### Uniform `GIG_HOOKS_DISABLED` wrapper guard across shell and JS installers
**Decision**: Set `events.disable_env: GIG_HOOKS_DISABLED` across all 7 shipped CLIs, surface it in `gig clis show` and `gig events ls --json`, and emit a runtime check in both shell-command wrappers (`[ -n "${VAR:-}" ] || (...)`) and JS-file installers (`if (DISABLE_ENV && process.env[DISABLE_ENV]) return;`).
**Why**: None of the 7 CLIs exposes a portable native hook-disable env var; checking the configured env var inside gig's own generated wrappers lets callers deterministically suppress hooks during automated probes while preserving the observer contract (`exit 0`, optional `reply`) and `MarkedTool` ownership recognition.
**Rejected**: Metadata-only `disable_env` without wrapper enforcement, which would leave callers with no working way to silence hooks during probes.
*Introduced by*: 261219-tx6s-approval-modes-extended-events

---

### Resolution: Agent CLI Definitions — Approval Modes

#### R1: `approval:` Definition Key, Validation, `extends`, and Derived `can.approval`
A CLI definition SHALL support an optional `approval:` map with strict YAML decoding:
- `default`: optional string naming the default approval mode; when omitted, defaults to `bypass` if `bypass` is present in `modes` (otherwise validation fails). When set, MUST be a member of the closed vocabulary `{bypass, ask, plan}` AND a key in `modes`.
- `modes`: required non-empty map from mode name (strictly within `{bypass, ask, plan}`) to `[]string` argv flags. Empty list `[]` is valid and emits zero args; elements in a non-empty list MUST be non-empty strings containing no `{…}` placeholders.
- `approval` SHALL replace whole through `extends` (absent inherits; present replaces whole), and MUST appear in `gig clis show` (YAML and JSON) and `gig clis --json --full` when present (omitted from compact `gig clis --json`).
- `Can.Approval` (`[]string`, `json:"approval,omitempty"`) SHALL be derived after flattening from `approval.modes` in canonical order (`bypass`, `ask`, `plan`). A definition whose explicit `can.approval` disagrees with the derived list SHALL fail validation.

- **GIVEN** a user CLI definition with `approval: { default: bypass, modes: { nope: ["--x"] } }`
- **WHEN** `clis.Load` loads definitions
- **THEN** the file is skipped with a warning naming the unknown mode `"nope"` and allowed modes `bypass, ask, plan`

- **GIVEN** a CLI definition with `approval: { default: bypass, modes: { plan: ["--plan"], bypass: ["--yolo"], ask: [] } }`
- **WHEN** the definition is flattened
- **THEN** `def.Can.Approval` equals `["bypass", "ask", "plan"]` in canonical order

- **GIVEN** a child definition extending a parent with `approval:` without specifying `approval:` itself
- **WHEN** flattened
- **THEN** the child inherits the parent's `approval` and `can.approval` intact

#### R2: `{approval}` Placeholder & Splicing Substitution
`start` and `run` MAY contain `{approval}` alongside `{model}`, `{effort}`, `{dir}`, and `{role}`. `{approval}` MUST appear only as a standalone argument element (embedding it inside a larger string like `--mode={approval}` is a validation error). `clis.Substitute` SHALL splice `Vars.Approval` (`[]string`) in place: 0 elements drops ONLY the `{approval}` element without dropping any preceding `-`-prefixed flag; N elements inserts all N arguments in order. `Definition.StartForInstallCheck` SHALL supply the definition's default approval args so executable lookup remains accurate.

- **GIVEN** `argv = ["claude", "-p", "{approval}", "--model", "{model}"]` and `Vars{Model: "opus", Approval: nil}`
- **WHEN** `clis.Substitute` runs
- **THEN** the result is `["claude", "-p", "--model", "opus"]` (`-p` is preserved)

- **GIVEN** `argv = ["claude", "-p", "{approval}", "--model", "{model}"]` and `Vars{Model: "opus", Approval: []string{"--permission-mode", "bypassPermissions"}}`
- **WHEN** `clis.Substitute` runs
- **THEN** the result is `["claude", "-p", "--permission-mode", "bypassPermissions", "--model", "opus"]`

- **GIVEN** a user CLI definition with `start: ["tool", "--mode={approval}"]`
- **WHEN** `clis.Load` validates the file
- **THEN** the file is rejected with a warning stating `{approval}` must be its own argument element

#### R3: All 7 Shipped CLI Definitions Migrated to `approval:` with Byte-Identical Defaults
All 7 shipped YAML definitions (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`) SHALL define `approval:` with `default: bypass` and `{approval}` in `start` (and `run` where the CLI's bypass flag currently appears; `kimi` `run` remains `[kimi, -m, "{model}"]`):
- `claude`: `bypass: ["--permission-mode", "bypassPermissions"]`, `ask: []`, `plan: ["--permission-mode", "plan"]`
- `codex`: `bypass: ["--dangerously-bypass-approvals-and-sandbox"]`, `ask: []` (no `plan`)
- `pi`: `bypass: []` (no `ask`, no `plan`)
- `agy`: `bypass: ["--dangerously-skip-permissions"]`, `ask: []`, `plan: ["--mode", "plan"]`
- `copilot`: `bypass: ["--yolo"]`, `ask: []`, `plan: ["--plan"]`
- `opencode`: `bypass: ["--auto"]`, `ask: []` (no `plan`)
- `kimi`: `bypass: ["--auto"]`, `ask: []`, `plan: ["--plan"]` (in `start` only; `run` unchanged)

Omitting `--approval` SHALL produce byte-identical `start` and `run` argv to prior behavior for all 7 shipped CLIs.

- **GIVEN** any of the 7 shipped CLIs resolved with no `--approval` flag
- **WHEN** `gig who --cli <name> --json` runs
- **THEN** `command.start` and `command.run` are byte-identical to pre-G2 argv, `result.approval` is `"bypass"`, and `can.approval` lists that CLI's declared modes

---

### Resolution & CLI: `--approval` Flag on `who`, `start`, and `run`

#### R4: `--approval <bypass|ask|plan>` Resolution, Errors, Output, and Completion
`gig who`, `gig start`, and `gig run` SHALL accept `--approval <bypass|ask|plan>` (one-launch override, not saved).
- An unknown mode value (outside `bypass`, `ask`, `plan`) SHALL exit `2` (usage error) before reading config.
- Combining `--approval` with `gig who --all` SHALL exit `2` (usage error).
- Requesting a valid mode that the resolved CLI does not declare in `approval.modes` (or when the CLI has no `approval:` block) SHALL exit `1` (operational error) naming the CLI and its supported modes (or that it declares no approval modes).
- `resolve.Decision` SHALL expose `Approval string` (`json:"approval,omitempty"`), `Origin.Approval`, and `sources` entries (`LayerFlag` when `--approval` is passed; `LayerCLI` when defaulted from `approval.default`).
- `render.Who` SHALL display an aligned `approval` row (value + `--approval` or `cli <name>` source) when `Decision.Approval != ""`.
- `valueFlags` in `src/cmd/gig/main.go` SHALL include `"--approval"` so shorthand launches (`gig --approval ask worker`), completion normalization, and `jsonRequested` handle it properly.
- Flag completion (`completeApprovals`) SHALL suggest supported approval modes (filtered by `--cli` when given).

- **GIVEN** `gig who --cli claude --approval ask --json`
- **WHEN** executed
- **THEN** exit code is `0`, `result.approval` is `"ask"`, `result.command.start` omits `--permission-mode` and `bypassPermissions`, and `result.command.run` keeps `-p` while omitting `--permission-mode` and `bypassPermissions`

- **GIVEN** `gig who --cli claude --approval plan --json`
- **WHEN** executed
- **THEN** exit code is `0`, `result.approval` is `"plan"`, and `result.command.start` contains `--permission-mode plan`

- **GIVEN** `gig who --cli codex --approval plan`
- **WHEN** executed
- **THEN** exit code is `1` and stderr names `codex` and its supported modes `bypass, ask`

- **GIVEN** `gig who --approval yolo`
- **WHEN** executed
- **THEN** exit code is `2` naming allowed modes `bypass, ask, plan`

- **GIVEN** `gig start worker --approval ask` with a fake `claude` binary on PATH
- **WHEN** executed
- **THEN** the fake binary receives argv without `--permission-mode bypassPermissions`

---

### Resolution & Events: Extended Moments & `events.disable_env`

#### R5: Extended Moment Vocabulary (`compact`, `subagent_start`, `subagent_end`)
`clis.Moments` SHALL include `compact`, `subagent_start`, and `subagent_end` appended after the existing 7 moments in canonical order (`session_start`, `turn_start`, `tool_start`, `tool_end`, `waiting`, `idle`, `session_end`, `compact`, `subagent_start`, `subagent_end`). Shipped definitions SHALL map only verified native events:
- `claude`: `compact` (`PreCompact`, `PostCompact`), `subagent_start` (`SubagentStart`), `subagent_end` (`SubagentStop`)
- `codex`: `compact` (`PreCompact`, `PostCompact`), `subagent_start` (`SubagentStart`), `subagent_end` (`SubagentStop`)
- `kimi`: `compact` (`PreCompact`, `PostCompact`), `subagent_start` (`SubagentStart`), `subagent_end` (`SubagentStop`)
- `copilot`: `compact` (`PreCompact`), `subagent_start` (`SubagentStart`), `subagent_end` (`SubagentStop`)
- `pi`: `compact` (`session_before_compact`, `session_compact`)
- `opencode`: `compact` (`session.compaction.started`, `session.compaction.ended`)
- `agy`: none of the 3 new moments

`gig events install`, `gig events ls`, `gig events status`, and `gig events rm` SHALL install, inspect, compare, and remove the new moments alongside user and other-tool hooks without disturbing foreign entries.

- **GIVEN** `gig events install --by hexokit --cli claude -- my-hook {moment}`
- **WHEN** executed
- **THEN** `settings.json` contains marked entries for `PreCompact`, `PostCompact`, `SubagentStart`, and `SubagentStop` alongside the existing 9 entries (13 total), `gig events status` reports `current`, and `gig events rm --by hexokit` removes all 13 while leaving user hooks intact

#### R6: Optional `events.disable_env` Schema, Metadata Surfacing & Runtime Suppression
`clis.Events` SHALL support optional `disable_env` (validated as a bare env var name matching `^[A-Za-z_][A-Za-z0-9_]*$`, or empty to clear in `extends` child definitions).
- `events.ListRow` SHALL additively include `DisableEnv string` (`json:"disable_env,omitempty"`).
- `BuildCommand` (used by `nested-json`, `named-json`, `hook-file`, `toml-block`) SHALL emit `/bin/sh -c '[ -n "${<VAR>:-}" ] || ( <quoted argv> ) >/dev/null 2>&1; exit 0' gig-events:<tool>` (or `; printf "%s\n" <quoted reply>` when `reply != ""`) when `disable_env != ""`, preserving exact `MarkedTool` ownership recognition and the observer contract (`exit 0`, stdout/stderr discarded). When `disable_env == ""`, the command string is unchanged.
- `jsFileInstaller` (`opencode-plugin`, `pi-extension`) SHALL emit `const DISABLE_ENV = "<VAR>";` and guard `report()` with `if (DISABLE_ENV && process.env[DISABLE_ENV]) return;` when `disable_env != ""` (unchanged when `disable_env == ""`).
- All 7 shipped CLI YAMLs SHALL set `events.disable_env: GIG_HOOKS_DISABLED`.

- **GIVEN** a hook installed by `gig events install --by hexokit --cli claude -- <marker-script> {moment}`
- **WHEN** the installed shell command runs under `/bin/sh` with `GIG_HOOKS_DISABLED=1`
- **THEN** `<marker-script>` is NOT executed and the shell command exits `0` with empty stdout/stderr

- **GIVEN** the same installed shell command run with `GIG_HOOKS_DISABLED` unset (or empty `""`)
- **WHEN** executed under `/bin/sh`
- **THEN** `<marker-script>` IS executed with stdin passed through and the shell command exits `0`

- **GIVEN** a generated pi extension or OpenCode plugin with `disable_env: GIG_HOOKS_DISABLED`
- **WHEN** executed under `node` with `GIG_HOOKS_DISABLED=1`
- **THEN** the hook command is NOT spawned; when unset, it IS spawned

---

### Resolution & Events: Codex `config.toml` Auto-Enable

#### R7: Declarative `events.config_flag` Schema & Validation
`clis.Events` SHALL support optional `config_flag: { path, section, key }` where:
- `path` is required and follows the `validSkillDir` path grammar (expanded at call time with `..` refusal in both expanded path and symlink targets, identical to `events.path`).
- `section` and `key` are required bare TOML keys matching `^[A-Za-z0-9_-]+$`.
- `overlayEvents` applies child-wins when `config_flag` is present.
- `src/internal/clis/shipped/codex.yaml` SHALL configure `config_flag: { path: "${CODEX_HOME:-~/.codex}/config.toml", section: features, key: codex_hooks }` and update `events.note` to state that `gig` enables `features.codex_hooks` in `config.toml` automatically while keeping the `/hooks` trust guidance.

- **GIVEN** a user definition with `events.config_flag: { path: "relative/config.toml", section: features, key: codex_hooks }`
- **WHEN** `clis.Load` runs
- **THEN** the file is skipped with a warning naming the invalid `events.config_flag.path`

#### R8: Atomic TOML Flag Enable, Ownership Recording, Multi-Tool Handoff, and Clean Revert
When `gig events install` processes a CLI with `events.config_flag` (and hook install succeeds):
- Using line-preserving atomic edits (`withConfig`, 4 MiB cap, `O_NONBLOCK` regular-file check, symlink resolution preserving mode, `..` refusal, never printing file content), ensure `<section>.<key> = true` in `config_flag.path`:
  - Missing file → create with `[<section>]\n<key> = true\n` (`flipped = true`, `prev = "absent"`).
  - File without `[<section>]` (and no dotted `<section>.<key>`) → append `[<section>]\n<key> = true\n` preserving all existing sections/keys/comments (`flipped = true`, `prev = "absent"`).
  - File with `[<section>]` lacking `<key>` → insert `<key> = true` inside `[<section>]` (`flipped = true`, `prev = "absent"`).
  - File with `<key> = false` (under `[<section>]` or dotted `<section>.<key> = false`) → replace `false` with `true` in place preserving indentation and trailing comment (`flipped = true`, `prev = "false"`).
  - File already holding `<key> = true` → leave file untouched (`flipped = false`).
  - Malformed TOML (unclosed string/array/inline table) → refuse without modifying the file (action `failed`, exit 1).
- Under `--dry-run`, write neither `config.toml` nor `events.d/<tool>.yaml`; if hooks were unchanged but `config.toml` would change, report `would-write` (and `written` on a real run).
- In `events.d/<tool>.yaml` (`src/internal/events/record.go`), persist `codex_config_enabled: true` (and `codex_config_prev: false` only when `prev == "false"`) ONLY if `gig` flipped it OR `<tool>`'s prior record already had `codex_config_enabled: true` (idempotent re-install preserves ownership). Existing `{argv: [...]}` records continue to read cleanly.
- When `gig events rm` removes `<tool>` from a CLI with `events.config_flag`:
  - Inspect the CLI's hooks file (`inst.Present(def)`) to check whether any other marked tool still has hooks present.
  - If NO other marked tool remains AND `<tool>`'s record had `codex_config_enabled: true` (and not `--dry-run`): revert `config.toml` cleanly — restore `<key> = false` if `codex_config_prev == "false"`, or delete `<key> = true` (and remove `[<section>]` if it now holds no remaining keys or comments, leaving all other sections intact). If `--cli` was given (keeping `<tool>`'s record), clear `codex_config_enabled`/`codex_config_prev` from `<tool>`'s record.
  - If NO other marked tool remains AND the user already had `<key> = true` before install (`codex_config_enabled` is false): leave `config.toml` untouched.
  - If another marked tool STILL has hooks present in `hooks.json`: leave `config.toml` enabled (`true`); if `<tool>` had `codex_config_enabled: true`, transfer `codex_config_enabled: true` (and `codex_config_prev`) to a remaining present tool's `events.d/<other>.yaml` record so removing the last tool later still reverts cleanly.

- **GIVEN** an existing `~/.codex/config.toml` with `[model]\nname = "gpt-6"\n# user comment\n` and no `[features]`
- **WHEN** `gig events install --by hexokit --cli codex -- my-hook {moment}` runs
- **THEN** `~/.codex/config.toml` preserves `[model]`, `name = "gpt-6"`, and `# user comment`, adds `[features]\ncodex_hooks = true`, and `~/.config/gig/events.d/hexokit.yaml` records `codex_config_enabled: true`
- **AND WHEN** `gig events rm --by hexokit` runs
- **THEN** `[features]` and `codex_hooks = true` are removed while `[model]`, `name = "gpt-6"`, and `# user comment` remain intact

- **GIVEN** `~/.codex/config.toml` already contains `[features]\ncodex_hooks = true\n` before install
- **WHEN** `gig events install --by hexokit --cli codex -- my-hook {moment}` runs and then `gig events rm --by hexokit` runs
- **THEN** `events.d/hexokit.yaml` does NOT set `codex_config_enabled: true`, and `rm` leaves `codex_hooks = true` untouched

- **GIVEN** `~/.codex/config.toml` contains `[features]\nother = 1\ncodex_hooks = false # off\n`
- **WHEN** `gig events install --by hexokit --cli codex -- my-hook {moment}` runs and then `gig events rm --by hexokit` runs
- **THEN** install flips it to `codex_hooks = true # off` keeping `other = 1`, and `rm` restores `codex_hooks = false # off`

- **GIVEN** tool A installs Codex hooks (flipping `codex_hooks = true`), then tool B installs Codex hooks
- **WHEN** tool A runs `gig events rm --by A`
- **THEN** `config.toml` still has `codex_hooks = true` and ownership hands off to tool B
- **AND WHEN** tool B runs `gig events rm --by B`
- **THEN** `codex_hooks = true` is cleanly reverted

---

### Documentation, Skill Sync & PR Evidence

#### R9: Living Support Matrix, Site Docs, Skill Sync, and PR Evidence Demo
Every documentation surface required by plan Rules 6–7 and Constitution § PR Evidence SHALL be updated:
- `docs/specs/cli-support.md`: mark Axes 5 and 12 as `Shipped` and fill in `Approval Modes (G2)` and `Extended Events (G2)` cells for all 7 CLIs with exact caveats.
- `docs/site/clis.md`: document approval modes, extended lifecycle moments, `disable_env`, and Codex `config.toml` auto-enable.
- `docs/site/skill.md`: update skill instructions for `--approval`, extended moments, `disable_env`, and Codex `config.toml` auto-enable, then run `just sync-skill` so `src/cmd/gig/skill.md` matches byte-for-byte.
- `docs/demos/approval-and-events.demo`: commit a self-contained demo script exercising `--approval ask|plan`, unsupported mode refusal, `gig events ls`, and Codex `config.toml` install + revert under an isolated temp `$HOME` and fake CLIs on `PATH`.

- **GIVEN** the updated repo after all code and doc edits
- **WHEN** `just test` runs
- **THEN** all Go tests pass, including the embedded-skill sync test and the no-`net/http`/`crypto/tls` binary link check

## Tasks

> **TDD Rule (Constitution IX)**: Within each implementation phase, write failing tests FIRST and commit them (`test: ...`) before the implementation commit (`feat: ...`) that makes them pass.

### Phase 1: Approval Modes Schema, Substitution & Shipped YAMLs

- [x] T001 Write failing unit tests for `approval:` schema/validation/`extends`/`can.approval` derivation and `{approval}` placeholder splicing (including preserving preceding `-p` flag when empty and rejecting embedded `{approval}`) in `src/internal/clis/approval_test.go` and `src/internal/clis/substitute_test.go`, and commit (`test:`) <!-- R1, R2 -->
- [x] T002 Implement `Approval`, `ApprovalModes`, `Can.Approval`, `PlaceholderApproval`, validation, `extends` flattening, and `{approval}` splicing in `src/internal/clis/definition.go`, `src/internal/clis/raw.go`, `src/internal/clis/flatten.go`, and `src/internal/clis/substitute.go`, and migrate all 7 shipped YAMLs (`src/internal/clis/shipped/{claude,codex,pi,agy,copilot,opencode,kimi}.yaml`) with byte-identical default `start`/`run` argv <!-- R1, R2, R3 -->

### Phase 2: `--approval` Flag Resolution, Rendering, Completion & Binary Tests

- [x] T003 Write failing tests for `--approval` resolution (defaults, `ask`, `plan`, unknown mode exit 2, unsupported mode exit 1 naming CLI + supported modes, `--all` conflict, `who --json` `result.approval` + `can.approval`, human `render.Who`, `start`/`run` launch argv, completion, and shorthand) in `src/internal/resolve/resolve_test.go`, `src/cmd/gig/approval_test.go`, and update affected assertions in `src/cmd/gig/who_test.go` and `src/cmd/gig/clis_test.go`, and commit (`test:`) <!-- R3, R4 -->
- [x] T004 Implement `--approval` resolution, `Decision.Approval`/`Origin.Approval`/sources, `render.Who` `approval` row, CLI flag registration (`lookup.go`, `who.go`, `start.go`, `run.go`, `main.go` `valueFlags`), and `completeApprovals` in `src/internal/resolve/resolve.go`, `src/internal/render/render.go`, `src/cmd/gig/lookup.go`, `src/cmd/gig/who.go`, `src/cmd/gig/main.go`, and `src/cmd/gig/complete.go`, and verify all tests pass <!-- R4 -->

### Phase 3: Extended `events` Moments & `events.disable_env`

- [x] T005 Write failing tests for `compact`, `subagent_start`, `subagent_end` moments, `events.disable_env` validation/`extends`/surfacing in `events ls --json`, and runtime suppression under `GIG_HOOKS_DISABLED=1` for both shell-command wrappers and JS-file installers (`pi`, `opencode`) in `src/internal/clis/events_test.go`, `src/internal/events/command_test.go`, and `src/cmd/gig/events_extended_test.go` (plus updating counts in `src/cmd/gig/events_test.go` and `src/cmd/gig/events_pi_test.go`), and commit (`test:`) <!-- R5, R6 -->
- [x] T006 Implement `MomentCompact`, `MomentSubagentStart`, `MomentSubagentEnd`, `Events.DisableEnv` validation/overlay, `ListRow.DisableEnv`, shell wrapper and JS-file `DISABLE_ENV` runtime checks, and populate verified extended moments + `disable_env: GIG_HOOKS_DISABLED` across all 7 shipped YAMLs in `src/internal/clis/definition.go`, `src/internal/clis/raw.go`, `src/internal/clis/events.go`, `src/internal/events/command.go`, `src/internal/events/events.go`, `src/internal/events/install_jsfile.go`, `src/cmd/gig/events.go`, and `src/internal/clis/shipped/*.yaml` <!-- R5, R6 --> <!-- rework: eliminate jsReportGuarded duplication in install_jsfile.go by building the guarded body from the single jsReport template -->

### Phase 4: Codex `config.toml` Auto-Enable (`events.config_flag`)

- [x] T007 Write failing tests for `events.config_flag` schema validation and atomic TOML enable/revert/idempotency/multi-tool handoff/pre-existing `true`/explicit `false`/dry-run/`..` refusal/malformed TOML refusal in `src/internal/clis/events_test.go`, `src/internal/events/config_flag_test.go`, and `src/cmd/gig/events_codex_test.go`, and commit (`test:`) <!-- R7, R8 --> <!-- rework: add failing tests for revert removing empty [features] before another section, CRLF config.toml without \r\r\n, and [[features]] array-table non-collision -->
- [x] T008 Implement `EventConfigFlag` schema/validation/overlay in `src/internal/clis/`, atomic line-preserving TOML editor in `src/internal/events/config_flag.go`, extended `events.d` record fields (`codex_config_enabled`, `codex_config_prev`) in `src/internal/events/record.go`, install/rm integration with multi-tool handoff in `src/internal/events/events.go`, and `config_flag` + updated `note` in `src/internal/clis/shipped/codex.yaml` <!-- R7, R8 --> <!-- rework: fix scanConfigFlag sectionEnd before next table header, fix CRLF double-\r in ensureConfigFlag, distinguish [[features]] array tables from [features], and share expandEventPath helper with EventPath -->

### Phase 5: Docs, Skill Sync, Demo & Full Verification

- [x] T009 Update `docs/specs/cli-support.md`, `docs/site/clis.md`, and `docs/site/skill.md`, run `just sync-skill`, add committed `docs/demos/approval-and-events.demo`, and verify `just test` (including skill sync and binary link check with no `net/http` or `crypto/tls`) passes cleanly <!-- R9 -->

## Execution Order

- T001 → T002 (TDD: approval schema & substitution)
- T002 → T003 → T004 (TDD: `--approval` resolution, rendering, CLI flag & binary tests)
- T005 → T006 (TDD: extended events moments & `disable_env`; can run after T002)
- T006 → T007 → T008 (TDD: `events.config_flag` & Codex `config.toml` auto-enable/revert)
- T004, T008 → T009 (docs, skill sync, demo, full test verification)

## Acceptance

### Functional Completeness

- [x] A-001 R1: `approval:` schema (`default`, `modes`), strict decode, validation, replace-whole `extends`, `gig clis show` / `--json --full` surfacing, and derived `can.approval` (refusing conflicting explicit `can.approval`) are implemented and tested
- [x] A-002 R2: `{approval}` placeholder is validated as standalone-only and splices 0..N args in `clis.Substitute` without dropping preceding flags when empty
- [x] A-003 R3: All 7 shipped CLIs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`) declare verified `approval:` modes with `default: bypass` and byte-identical default `start`/`run` argv
- [x] A-004 R4: `--approval <bypass|ask|plan>` works on `gig who`, `gig start`, and `gig run` with `result.approval` in `who --json`, aligned `approval` row in human `render.Who`, shorthand/`valueFlags` support, and shell completion
- [x] A-005 R5: `compact`, `subagent_start`, and `subagent_end` are added to `clis.Moments`, mapped per verified CLI across all 7 shipped YAMLs, and handled by `gig events ls|install|status|rm`
- [x] A-006 R6: `events.disable_env` is validated, surfaced in `events ls --json` and `clis show`, set to `GIG_HOOKS_DISABLED` across all 7 shipped CLIs, and suppresses hook execution at runtime in both shell wrappers and JS-file installers
- [x] A-007 R7: `events.config_flag` is declaratively supported on `clis.Events` and configured on `codex.yaml` (`${CODEX_HOME:-~/.codex}/config.toml`, `features`, `codex_hooks`) with updated `events.note`
- [x] A-008 R8: `gig events install` atomically enables `features.codex_hooks = true` preserving all existing TOML sections/comments/keys, records `codex_config_enabled: true` only when flipped by gig, handles multi-tool handoff, and `gig events rm` reverts cleanly when the last tool is removed without touching pre-existing user `true`
- [x] A-009 R9: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md` + `src/cmd/gig/skill.md` (`just sync-skill`), and `docs/demos/approval-and-events.demo` are updated and committed

### Behavioral Correctness

- [x] A-010 R3: Default `who`/`start`/`run` argv without `--approval` is byte-identical to pre-G2 output for all 7 shipped CLIs
- [x] A-011 R6: Installed shell hooks with `disable_env` still match `MarkedTool`, exit `0`, discard stdout/stderr, and print `reply` if configured
- [x] A-012 R8: Idempotent re-install preserves `codex_config_enabled: true` in `events.d/<tool>.yaml`, and `--dry-run` modifies neither `config.toml` nor `events.d`

### Scenario Coverage

- [x] A-013 R4: Binary tests exercise `--approval ask` dropping bypass flags, `--approval plan` emitting plan flags (on `claude`, `agy`, `copilot`, `kimi`), `--approval plan` exiting `1` naming supported modes (on `codex`, `opencode`, `pi`), `--approval ask` exiting `1` on `pi`, unknown mode exiting `2`, and `--all --approval ask` exiting `2`
- [x] A-014 R6: Tests execute installed shell hook command and generated JS (`pi` and `opencode`) hooks with `GIG_HOOKS_DISABLED=1` (suppressed) and unset (executed)
- [x] A-015 R8: Tests cover Codex `config.toml` absent file, existing file without `[features]`, existing `[features]` without `codex_hooks`, explicit `codex_hooks = false` (flipped and restored to `false`), pre-existing `codex_hooks = true` (left untouched on `rm`), and two-tool install + staggered `rm` handoff

### Edge Cases & Error Handling

- [x] A-016 R1: Invalid `approval` definitions (unknown mode, empty modes, missing default when `bypass` absent, placeholder inside mode argv, conflicting `can.approval`, embedded `{approval}`) fail open with clear warnings
- [x] A-017 R8: `config_flag.path` with `..` (direct or via symlink) or malformed TOML in `config.toml` is refused cleanly without modifying the file; surrounding `config.toml` contents are never printed in diagnostics or dry-run output

### Code Quality

- [x] A-018 Pattern consistency: New code follows naming, validation, error-handling, and command-vs-internal separation patterns (Constitution VIII) of surrounding code
- [x] A-019 No unnecessary duplication: Existing utilities (`validSkillDir`, `ExpandSkillDir`, `withConfig`, `resolveConfig`, `tomlContexts`, `parseTOMLTableHeaderParts`, `parseTOMLKeyParts`, `completeCLIOptions`) are reused where applicable
- [x] A-020 Readability and function size: Functions remain focused and maintainable without god functions (>50 lines without clear reason) or unextracted magic strings
- [x] A-021 TDD commit history (Constitution IX): Failing test commits (`test:`) precede implementation commits, and `just test` passes including the binary link test forbidding `net/http` and `crypto/tls`

### Security

- [x] A-022 R8: `config.toml` edits never log, print, or include surrounding file content in error messages or dry-run output (Constitution VII), and tests use only temporary `HOME` and fake CLIs on temporary `PATH`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `src/internal/events/record.go:WriteRecord` — All production callers migrated to `WriteFullRecord`; now a 1-line wrapper called only by `src/internal/events/config_flag_test.go:189`
- `src/internal/events/command.go:BuildCommand` — All production callers migrated to `BuildCommandWithEnv`; now a 1-line wrapper called only by unit tests

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Default `--approval` resolves to `bypass` and produces byte-identical `start`/`run` argv for all 7 shipped CLIs | Bound by plan Decisions and Reference § G2; verified against all 7 shipped YAMLs | S:95 R:90 A:95 D:95 |
| 2 | Certain | Closed approval vocabulary is `bypass`, `ask`, `plan`; unsupported modes exit 1 naming supported modes, unknown modes exit 2 | Bound by plan Reference § G2, Open decisions standing defaults, and Constitution II | S:90 R:90 A:95 D:90 |
| 3 | Certain | `{approval}` is standalone-only and drops only itself when empty (preserving preceding flags like `-p`) | Prevents breaking `claude -p {approval}` under `ask: []` | S:90 R:90 A:95 D:95 |
| 4 | Certain | Extended moments (`compact`, `subagent_start`, `subagent_end`) map only verified native events per CLI | Verified live against all 7 installed binaries/docs per Plan Rule 5 | S:95 R:90 A:95 D:95 |
| 5 | Confident | `events.disable_env: GIG_HOOKS_DISABLED` is set on all 7 shipped CLIs and enforced in both shell and JS hook wrappers | Gives callers a uniform suppression env var while preserving `MarkedTool` and observer contract | S:75 R:75 A:80 D:75 |
| 6 | Confident | Codex `config.toml` toggle uses declarative `events.config_flag` with `codex_config_enabled`/`codex_config_prev` in `events.d` and multi-tool handoff | Satisfies Constitution V (no per-CLI code path) and Plan Reference § G2 ownership/revert rules | S:80 R:75 A:80 D:75 |

6 assumptions (4 certain, 2 confident, 0 tentative).
