# Plan: Retire Gemini, Add Static CLI Facts & Auth Readiness

**Change**: 261219-v0ix-retire-gemini-cli-facts-auth
**Intake**: `intake.md`

## Requirements

### Resolution: Agent CLI Definitions

#### R1: Retire Shipped `gemini` Definition While Preserving User Extensibility
`gig` SHALL ship exactly 7 verified agent CLI definitions (`agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi`) by deleting `src/internal/clis/shipped/gemini.yaml`. `parseGoogleStats` in `src/internal/chats/stats_gemini.go`, `clis.ChatReaderGemini` in `src/internal/clis/raw.go`, and `geminiReader` in `src/internal/chats/chats.go` MUST remain intact so `agy` stats keep working and a user-supplied `~/.config/gig/clis/gemini.yaml` continues to load, resolve, locate chats, and report stats under Constitution V.

- **GIVEN** an empty `~/.config/gig/clis/` directory
- **WHEN** `gig clis --json` runs
- **THEN** `result` contains exactly 7 entries in sorted order (`agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi`) and `gemini` is absent
- **AND** `gig who --cli gemini` exits 1 with `unknown CLI "gemini"` naming the 7 known CLIs

- **GIVEN** a valid user definition at `~/.config/gig/clis/gemini.yaml`
- **WHEN** `gig clis --json` and `gig who --cli gemini --json` run
- **THEN** `gemini` appears with `source: "user"` and resolves cleanly without errors

#### R2: Static CLI Facts Schema (`meta`, `home`, `instructions`, `commands`)
`clis.Definition`, `clis.raw`, `clis.Full`, and `clis.YAMLView` SHALL support four new optional keys — `meta`, `home`, `instructions`, and `commands` — decoded strictly (`KnownFields(true)`), replaced whole when present in a child definition through `extends` (inherited when absent), surfaced in `gig clis show <name>`, `gig clis show <name> --json`, and `gig clis --json --full`, and omitted from compact `gig clis --json` (`clis.Summary`):

- `meta`: `{display_name?, homepage?, icon?}` — `icon` (when non-empty) MUST match `^[a-z0-9][a-z0-9-]{0,31}$`; `homepage` (when non-empty) MUST match `^https?://\S+$`.
- `home`: `{env?, default}` — `env` (when non-empty) MUST match `^[A-Za-z_][A-Za-z0-9_]*$` (bare variable name, no `$`); `default` is required when `home:` is set and MUST be `~`, `~/…`, or `/…` with no `$` and no `..` path segment. `clis.ExpandHome(h *Home) (string, error)` SHALL expand `os.Getenv(h.Env)` when `h.Env != ""` and the value is an absolute path, otherwise `~`-expand `h.Default`.
- `instructions`: `{user?, project?}` — each `user` entry MUST satisfy the user-path grammar (`~`, `~/…`, `/…`, or `${NAME:-default}…` with a `~`/`~/`/`/` default, no extra `$`, and no `..` segment); each `project` entry MUST be relative (`validSkillProject`: non-empty, no leading `/` or `~`, no `..` segment, no `$`).
- `commands`: `{dirs?, project?}` — each `dirs` entry MUST satisfy the same user-path grammar as `instructions.user`; each `project` entry MUST satisfy `validSkillProject`.

Invalid user definitions MUST fail open (skipped with a warning naming the file and invalid field).

- **GIVEN** a user file `~/.config/gig/clis/bad.yaml` with `meta: { icon: "BAD ICON!" }` or `home: { default: "relative/dir" }` or `instructions: { project: ["../CLAUDE.md"] }`
- **WHEN** `gig clis` runs
- **THEN** `bad` is skipped with a warning naming the file and offending field, while all valid definitions load normally

- **GIVEN** a user file `~/.config/gig/clis/child.yaml` with `extends: claude` and its own `meta: { display_name: "My Claude", icon: "my-claude" }`
- **WHEN** `gig clis show child --json` runs
- **THEN** `result.meta` is replaced whole with child's `meta`, while `result.home`, `result.instructions`, and `result.commands` are inherited from `claude`
- **AND** `gig clis --json` (without `--full`) omits `meta`, `home`, `instructions`, and `commands`

#### R3: Verified Shipped Facts & Refreshed `verified:` Versions
All 7 shipped YAML definitions (`src/internal/clis/shipped/{agy,claude,codex,copilot,kimi,opencode,pi}.yaml`) SHALL populate verified `meta`, `home`, `instructions`, `commands` (omitted on `copilot`), and `auth` values as specified in `intake.md`, and refresh `verified:` to the live-probed versions (`claude: 2.1.352`, `codex: 0.179.0`, `pi: 1.10.0`, `agy: 1.6.1`, `copilot: 1.0.129`, `opencode: 2.5.1`, `kimi: 2.10.1`).

- **GIVEN** the 7 shipped CLI definitions
- **WHEN** `gig clis --json --full` runs
- **THEN** every shipped CLI carries valid `meta`, `home`, `instructions`, `auth`, and refreshed `verified` (and `commands` on all CLIs except `copilot`)

#### R4: `auth` Definition Schema & Validation
`clis.Definition`, `clis.raw`, `clis.Full`, and `clis.YAMLView` SHALL support the optional `auth` key (`{check?: {files?, env?, argv?}, login?}`), decoded strictly, replaced whole through `extends`, surfaced in `gig clis show` and `gig clis --json --full`, and omitted from compact `gig clis --json`:

- `auth.check.files`: each entry MUST satisfy the user-path grammar (same as `instructions.user`, no `..` segment).
- `auth.check.env`: each entry MUST match `^[A-Za-z_][A-Za-z0-9_]*$` (bare variable name, no `$`).
- `auth.check.argv`: when non-nil, MUST be a non-empty argv with a non-empty first element and no `{…}` placeholders.
- `auth.login`: when non-nil, MUST be a non-empty argv with a non-empty first element and no `{…}` placeholders.

- **GIVEN** a user file with `auth: { check: { env: ["$SECRET_VAR"] } }` or `auth: { login: ["cli", "{model}"] }`
- **WHEN** definitions load
- **THEN** the file is skipped with a warning naming the offending `auth.*` field and never echoing secret values

### Resolution & Security: Non-Secret Auth Readiness Checker

#### R5: Non-Secret Auth Checker (`src/internal/auth/`)
Package `src/internal/auth` SHALL evaluate auth readiness for one or more `*clis.Definition` values without EVER reading credential file contents, logging/returning env values, or capturing/printing/logging subprocess output (Constitution VII):

1. If `!installed(def)` → `Status: "not_installed"`, `Installed: false`, `Method: ""`, `Login: def.Auth.Login` (when set).
2. If `def.Auth == nil || def.Auth.Check == nil` or all of `Files`, `Env`, `Argv` are empty → `Status: "unknown"`, `Installed: true`, `Method: ""`.
3. **Env check**: if any name in `Check.Env` satisfies `os.Getenv(name) != ""` → `Status: "ready"`, `Method: "env"`.
4. **File check**: for each entry in `Check.Files`, expand via `clis.ExpandSkillDir` and call `os.Stat` only; if `err == nil && info.Mode().IsRegular() && info.Size() > 0` → `Status: "ready"`, `Method: "file"`.
5. **Argv check** (if `len(Check.Argv) > 0`): run `exec.CommandContext(ctx, argv[0], argv[1:]...)` directly with no shell, `3 * time.Second` timeout, `proc.Isolate(cmd)`, `cmd.WaitDelay = 100 * time.Millisecond`, `cmd.Stdout = io.Discard`, `cmd.Stderr = io.Discard`. Exit 0 (or `exec.ErrWaitDelay` after exit 0) → `Status: "ready"`, `Method: "argv"`. Otherwise → `Status: "unauthenticated"`, `Method: ""`.
6. Otherwise → `Status: "unauthenticated"`, `Method: ""`.

Multi-CLI checks SHALL run concurrently preserving input order. `internal/auth` MUST NOT be invoked on the resolve path (`who`, `start`, `run`) per Constitution III, and MUST NOT link `net/http` or `crypto/tls`.

- **GIVEN** a CLI whose credential file contains `"SUPER_SECRET_TOKEN_12345"` and whose `argv` prints `"STDOUT_SECRET_67890"` to stdout and `"STDERR_SECRET_ABCDE"` to stderr
- **WHEN** auth status is evaluated via file, env, or argv
- **THEN** neither the JSON output, human output, nor stderr contains any secret string or command output, and a 0-byte credential file is NOT treated as `ready`

- **GIVEN** a CLI whose `auth.check.argv` sleeps longer than 3 s
- **WHEN** auth status runs
- **THEN** the probe times out within the 3 s budget, kills the process group, and reports `unauthenticated`

### CLI: `gig auth status` Command & `gig doctor` Integration

#### R6: `gig auth status [cli] [--json]` Command
`gig` SHALL expose `gig auth status [cli] [--json]` (implemented thinly in `src/cmd/gig/auth.go` calling `src/internal/auth` and `src/internal/render`, registered in `src/cmd/gig/main.go`, with shell completion via `completeCLIs`):

- Unnamed form returns one row per known CLI in `defs.List()` order (including uninstalled CLIs as `not_installed`).
- Named form looks up `<cli>` via `defs.Lookup(cli)` (exit 1 on unknown CLI including `""`, naming the 7 known CLIs) and returns a 1-row result.
- `--json` emits a schema-1 success envelope (`schema: 1`, `result: [{cli, installed, status, method?, login?}]`, `warnings: [...]`, no top-level `sources`).
- Human output renders an aligned table with columns `CLI`, `INSTALLED`, `STATUS`, `METHOD`, `LOGIN` (`yes`/`no`, `-` for empty `METHOD`/`LOGIN`, shell-quoted `LOGIN`).
- Exit codes: `0` on success (even when CLIs are `unauthenticated` or `not_installed`), `1` on unknown CLI or missing `$HOME`, `2` on usage error (e.g., >1 positional arg or unknown flag).
- `gig who`, `gig start`, and `gig run` MUST NEVER execute `auth.check`.

- **GIVEN** a temporary `$HOME` and fake `PATH` with `claude` installed (credential file present), `codex` installed (no auth), and `pi` not installed
- **WHEN** `gig auth status --json` runs
- **THEN** exit code is 0, `claude` has `status: "ready", method: "file"`, `codex` has `status: "unauthenticated", login: ["codex", "login"]`, and `pi` has `installed: false, status: "not_installed"`

- **GIVEN** a fake `claude` binary that writes a marker file whenever `claude auth status` is invoked
- **WHEN** `gig who session --cli claude` runs
- **THEN** the marker file is NOT created (resolve path never invokes `auth.check`)

#### R7: Non-Fatal `auth:<cli>` Rows in `gig doctor`
`gig doctor` SHALL emit non-fatal `auth:<cli>` checks in `src/internal/doctor/` for each distinct CLI used by the resolved active roster (`len(used[def.Name]) > 0`) that is installed AND configures `auth.check`:

- Placed after `events:<cli>` checks and before `files:` checks, in `c.definitions` order.
- `ready` → `Status: OK`, detail `ready (<method>)`.
- `unauthenticated` → `Status: Warn` (MUST NEVER be `Fail`), detail `not signed in; run <login>` when `login` is set, else `not signed in`.
- Uninstalled CLIs, CLIs unused by the active roster, CLIs without `auth.check`, and runs with `cwdErr != nil` (empty roster) emit no `auth:<cli>` row.
- `doctorCmd().Long` help text SHALL document `auth:<cli>`.

- **GIVEN** an active roster using `claude` (installed, no credentials, `auth.check.argv` exits 1) and `codex` (installed, unused by roster)
- **WHEN** `gig doctor --json` runs
- **THEN** exit code is 0 (non-fatal), `result.checks` includes `{name: "auth:claude", status: "warn", detail: "not signed in; run claude auth login"}`, and no `auth:codex` row is emitted

### Documentation, Living Matrix & PR Evidence

#### R8: Docs, Living Support Matrix, Skill Sync & Demo
The change SHALL update all required documentation and PR evidence artifacts:

- `docs/specs/cli-support.md`: mark Axes 9, 10, 11 as `Shipped`, update `Verified` versions, and replace `planned` with `✓` (noting `copilot` omits `commands`) for the G1 columns.
- `docs/site/clis.md`: remove `gemini` row and unverified prose, update `Verified` versions, and document `meta`, `home`, `instructions`, `commands`, and `auth` for all 7 CLIs.
- `docs/site/skill.md` + `just sync-skill` (keeping `src/cmd/gig/skill.md` identical, verified by test): update shipped CLI list to 7, document `gig auth status`, the new definition keys, and `doctor` `auth:<cli>` rows.
- `README.md` and `fab/project/context.md`: update shipped CLI count (`8 → 7`, remove `gemini`) and document `gig auth status` and the new static CLI facts.
- `docs/demos/auth-and-facts.demo`: committed demo script exercising `gig clis`, `gig clis show claude`, `gig auth status`, `gig auth status --json`, and `gig doctor` under the isolated rig.

- **GIVEN** the updated repository
- **WHEN** `just test` runs
- **THEN** all unit, binary, skill-sync, demo, and no-`net/http`/`crypto/tls` link-check tests pass

### Deprecated Requirements

#### Shipped `gemini` CLI Definition
**Reason**: `gemini` was never installed or verified on the authoring machine and lacked discovery, effort, resume, fork, export, import, `start_prompt`, and a shipped preset; retiring it focuses the shipped roster on the 7 actively verified CLIs.
**Migration**: Users who run Gemini CLI can place a definition at `~/.config/gig/clis/gemini.yaml`; `ChatReaderGemini` and `parseGoogleStats` remain built-in so user-supplied `gemini.yaml` works unchanged.

### Design Decisions

#### Auth Check Evaluation Order (`env` → `files` → `argv`)
**Decision**: Evaluate `auth.check` in fast-first order: non-empty env var (`env`), then regular file with size > 0 via `os.Stat` (`file`), then exit-code-only subprocess with 3 s timeout and `io.Discard` (`argv`).
**Why**: Env and `os.Stat` checks are sub-millisecond, zero-subprocess, and non-secret; `argv` serves as fallback for OS-keychain or non-file credential stores (e.g., macOS keychain for `claude`/`codex`, ADC for `agy`, `opencode auth list`) without penalizing common file/env setups.
**Rejected**: Running `argv` unconditionally first (adds 100–600 ms per CLI even when env or credential file is already present) or reading JSON inside credential files (violates Constitution VII).
*Introduced by*: 261219-v0ix-retire-gemini-cli-facts-auth

#### Roster-Scoped Non-Fatal `auth:<cli>` Rows in `gig doctor`
**Decision**: Emit `auth:<cli>` in `gig doctor` only for installed CLIs used by the active roster that declare `auth.check`, with `Warn` (never `Fail`) when unauthenticated.
**Why**: Avoids spawning slow `argv` probes for unused CLIs and avoids turning an optional or currently logged-out CLI into a hard `doctor` exit-1 failure, while surfacing actionable `login` commands for CLIs the current repo actually resolves to.
**Rejected**: Checking all 7 CLIs unconditionally in `doctor` (noisy warnings for unused CLIs) or making unauthenticated `Fail` (breaks setups where credentials are injected at launch or via another machine).
*Introduced by*: 261219-v0ix-retire-gemini-cli-facts-auth

### Non-Goals

- Adding `approval:`, `install:`, `mcp:`, `acp:`, or `quota:` facts — deferred to G2–G6 of `26-12-19-gig-cli-facts-v2.md`.
- Amending `fab/project/constitution.md` — Constitution XI amendment belongs to G4.
- Modifying `fab-kit`, `hexokit`, or `shll-cli`.
- Linking `net/http` or `crypto/tls` in the `gig` binary.

## Tasks

> **TDD Mandate (Constitution IX)**: For each implementation part, write and commit the failing `test:` tests BEFORE the implementation commit that makes them pass.

### Phase 1: Retire Shipped `gemini`

- [x] T001 Write failing tests (`test:`) asserting the 7-CLI shipped roster (excluding `gemini`) and user-supplied `~/.config/gig/clis/gemini.yaml` loading/resolution, updating shipped-roster assertions across `src/internal/clis/*_test.go`, `src/internal/events/ownership_content_test.go`, `src/internal/chats/*_test.go`, `src/cmd/gig/*_test.go`, and `src/cmd/gig/testdata/{clis-before,models-all}.json` <!-- R1 -->
- [x] T002 Delete `src/internal/clis/shipped/gemini.yaml` while keeping `parseGoogleStats` (`src/internal/chats/stats_gemini.go`), `ChatReaderGemini` (`src/internal/clis/raw.go`), and `geminiReader` (`src/internal/chats/chats.go`) intact; verify `just test` passes <!-- R1 -->

### Phase 2: Static CLI Facts (`meta`, `home`, `instructions`, `commands`)

- [x] T003 Write failing unit and binary tests (`test:`) in `src/internal/clis/` and `src/cmd/gig/clis_test.go` covering `meta`, `home` (+ `ExpandHome`), `instructions`, `commands` strict decoding, validation failures (fail-open with warning), replace-whole `extends`, `clis show` / `clis --json --full` surfacing, compact `clis --json` omission, and the 7 shipped YAMLs carrying verified facts and refreshed `verified:` versions <!-- R2, R3 -->
- [x] T004 Implement `Meta`, `Home`, `Instructions`, `Commands` types, validation, `ExpandHome`, `extends` overlay, and `Full`/`YAMLView` fields in `src/internal/clis/{definition,raw,flatten,skills}.go` <!-- R2 -->
- [x] T005 Populate verified `meta`, `home`, `instructions`, `commands` (omitted on `copilot`), and refreshed `verified:` versions on all 7 shipped YAMLs in `src/internal/clis/shipped/{agy,claude,codex,copilot,kimi,opencode,pi}.yaml` and verify `just test` passes <!-- R3 -->

### Phase 3: `auth` Facts, Non-Secret Checker & `gig auth status`

- [x] T006 Write failing tests (`test:`) for `auth` definition schema/validation in `src/internal/clis/`, non-secret auth checker in `src/internal/auth/auth_test.go` (covering `env`, `file` size > 0 vs 0-byte, `argv` exit 0/non-zero/timeout, `not_installed`, `unknown`, and verifying secrets/output never leak), and binary tests in `src/cmd/gig/auth_test.go` (covering `gig auth status [cli] [--json]`, human output, exit codes, completion, and proving `gig who` never runs `auth.check`) <!-- R4, R5, R6 -->
- [x] T007 Implement `Auth` and `AuthCheck` schema, strict decode, validation, `extends` overlay, and `Full`/`YAMLView` surfacing in `src/internal/clis/{definition,raw,flatten}.go`, and add verified `auth:` blocks to all 7 shipped YAMLs in `src/internal/clis/shipped/*.yaml` <!-- R4, R3 -->
- [x] T008 Implement package `src/internal/auth/auth.go` (non-secret `env` → `os.Stat` → 3 s isolated `io.Discard` `argv` checker with concurrent multi-CLI evaluation) <!-- R5 -->
- [x] T009 Implement `gig auth status [cli] [--json]` in `src/cmd/gig/auth.go`, `render.AuthStatus` in `src/internal/render/render.go`, and register `authCmd()` in `src/cmd/gig/main.go` (updating any root-command / help / completion tests if affected); verify `just test` passes <!-- R6 -->

### Phase 4: `gig doctor` `auth:<cli>` Rows, Docs & Demo

- [x] T010 Write failing tests (`test:`) in `src/cmd/gig/doctor_test.go` (and `src/internal/doctor/` if appropriate) covering `auth:<cli>` rows: `OK` when ready, non-fatal `Warn` with login command when unauthenticated, omission for unused/uninstalled/unconfigured CLIs, and exit 0 on auth warning <!-- R7 -->
- [x] T011 Implement `src/internal/doctor/auth.go` (`CheckAuthPrefix = "auth:"`), wire into `PathChecks.Report` in `src/internal/doctor/report.go`, and update `doctorCmd().Long` in `src/cmd/gig/doctor.go`; verify `just test` passes <!-- R7 -->
- [x] T012 [P] Update `docs/specs/cli-support.md`, `docs/site/clis.md`, `README.md`, and `fab/project/context.md` to reflect the 7 shipped CLIs, refreshed `verified:` versions, G1 completed columns, and `gig auth status` / `auth:<cli>` <!-- R8 -->
- [x] T013 [P] Update `docs/site/skill.md` for the 7 shipped CLIs, new definition facts, `gig auth status`, and `doctor` `auth:<cli>`, and run `just sync-skill` to update `src/cmd/gig/skill.md` <!-- R8 -->
- [x] T014 Add `docs/demos/auth-and-facts.demo` covering `gig clis`, `gig clis show claude`, `gig auth status`, `gig auth status --json`, and `gig doctor` under the isolated rig, run `just demo auth-and-facts`, and verify full `just test` (including binary-link check for no `net/http`/`crypto/tls` and skill-sync check) passes <!-- R8 -->

## Execution Order

- Phase 1 (T001 → T002) completes first so all downstream tests target the 7-CLI roster.
- Phase 2 (T003 → T004 → T005) establishes the shared user-path validation helper reused by `auth.check.files` in Phase 3.
- Phase 3 (T006 → T007 → T008 → T009) builds `auth` facts, `internal/auth`, and `gig auth status`.
- Phase 4 (T010 → T011) wires `internal/auth` into `gig doctor`; T012 and T013 can run in parallel once T011 passes, followed by T014.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `src/internal/clis/shipped/gemini.yaml` is deleted, exactly 7 shipped CLIs load (`agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi`), and `parseGoogleStats` / `ChatReaderGemini` / `geminiReader` remain intact
- [x] A-002 R2: `meta`, `home`, `instructions`, and `commands` decode strictly, validate all field rules, replace whole through `extends`, and appear in `gig clis show` (YAML & JSON) and `gig clis --json --full` while remaining absent from compact `gig clis --json`
- [x] A-003 R3: All 7 shipped YAML definitions carry verified `meta`, `home`, `instructions`, `commands` (except `copilot`), `auth`, and refreshed `verified:` versions
- [x] A-004 R4: `auth` (`check: {files, env, argv}`, `login`) decodes strictly, validates all field rules, replaces whole through `extends`, and appears in `gig clis show` / `gig clis --json --full` while remaining absent from compact `gig clis --json`
- [x] A-005 R5: `src/internal/auth` evaluates `not_installed`, `unknown`, `env`, `file` (`os.Stat` regular file size > 0), `argv` (exit-code-only, 3 s timeout, process-group isolated, `io.Discard`), and `unauthenticated`, executing multi-CLI probes concurrently
- [x] A-006 R6: `gig auth status [cli] [--json]` renders human table and schema-1 JSON envelope with `{cli, installed, status, method?, login?}`, completes CLI names, and returns exit codes 0/1/2 per spec
- [x] A-007 R7: `gig doctor` emits non-fatal `auth:<cli>` rows (`OK` or `Warn` with login hint) for installed active-roster CLIs that configure `auth.check`, positioned after `events:<cli>` and before `files:`
- [x] A-008 R8: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md` + `src/cmd/gig/skill.md`, `README.md`, `fab/project/context.md`, and `docs/demos/auth-and-facts.demo` are updated and synced

### Behavioral Correctness

- [x] A-009 R1: A user-supplied `~/.config/gig/clis/gemini.yaml` loads with `source: "user"`, resolves via `gig who --cli gemini`, and supports `chat.locate: {reader: gemini}`
- [x] A-010 R2: `clis.ExpandHome` resolves `$ENV` when set and absolute, falling back to `~`-expanded `default` when unset, empty, or relative
- [x] A-011 R6: `gig who`, `gig start`, and `gig run` never invoke `auth.check` (Constitution III)
- [x] A-012 R7: `gig doctor` exits 0 when an active-roster CLI is `unauthenticated` and emits no `auth:<cli>` row for unused, uninstalled, or unconfigured CLIs

### Removal Verification

- [x] A-013 R1: `src/internal/clis/shipped/gemini.yaml` does not exist and no test or doc asserts 8 shipped CLIs

### Scenario Coverage

- [x] A-014 R5: Tests exercise `ready` via `env`, `file`, and `argv`, `unauthenticated` via missing file / 0-byte file / non-zero argv / timed-out argv, `not_installed`, and `unknown`
- [x] A-015 R6: Binary tests exercise `gig auth status`, `gig auth status <cli>`, `gig auth status --json`, unknown CLI exit 1, and extra arg exit 2
- [x] A-016 R7: Binary tests exercise `gig doctor` and `gig doctor --json` with ready, unauthenticated (with and without `login`), unused, and uninstalled CLIs

### Edge Cases & Error Handling

- [x] A-017 R2: Invalid `meta.icon`, `meta.homepage`, `home.env`, `home.default`, `instructions.*`, or `commands.*` in a user YAML fails open with a warning naming the file and field
- [x] A-018 R4: Invalid `auth.check.files`, `auth.check.env`, `auth.check.argv`, or `auth.login` (including `{…}` placeholders or `$` in env var names) fails open with a warning naming the field
- [x] A-019 R5: A slow `auth.check.argv` exceeding the 3 s budget is terminated cleanly via process-group isolation and reported as `unauthenticated`

### Security

- [x] A-020 R5: Credential file contents, env var values, and `auth.check.argv` stdout/stderr NEVER appear in stdout, stderr, JSON envelopes, or diagnostics (Constitution VII)
- [x] A-021 R8: Existing binary-link test confirms `gig` links neither `net/http` nor `crypto/tls`

### Code Quality

- [x] A-022 Pattern consistency: New packages, commands, validation helpers, and rendering follow existing `gig` conventions (`src/cmd/gig/` thin Cobra constructors, logic in `src/internal/`, `envelope` error/success formatting)
- [x] A-023 Reuse over duplication: Path grammar validation and expansion reuse existing helpers in `src/internal/clis/` without duplicating path-expansion logic
- [x] A-024 TDD history: Git history shows failing `test:` commits preceding implementation commits for each part (Constitution IX), and `just test` passes cleanly

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Retire shipped `gemini.yaml` while preserving `parseGoogleStats`, `ChatReaderGemini`, and `geminiReader` | Explicitly required by Plan G1 Brief and Constitution V | S:95 R:90 A:95 D:95 |
| 2 | Certain | Place `auth:<cli>` rows in `gig doctor` after `events:<cli>` and before `files:` checks, in `c.definitions` order | Matches existing `doctor` grouping of CLI-specific checks (`cli:`, `env:`, `version:`, `events:`, `auth:`) before config-file checks (`files:`) | S:90 R:95 A:90 D:90 |
| 3 | Certain | Format `auth:<cli>` login hint inside `internal/doctor` without importing `internal/render` (which imports `internal/doctor`) | Prevents a Go circular import between `internal/doctor` and `internal/render` | S:90 R:95 A:100 D:95 |
| 4 | Certain | `gig auth status` prints a human table with columns `CLI`, `INSTALLED`, `STATUS`, `METHOD`, `LOGIN` and exits 0 even when CLIs are `unauthenticated` or `not_installed` | Consistent with `gig clis` and `gig skills dirs` read-only status reporting | S:85 R:90 A:90 D:85 |

4 assumptions (4 certain, 0 confident, 0 tentative, 0 unresolved).

## Deletion Candidates

- None — this change adds new functionality (and executes the planned removal of `src/internal/clis/shipped/gemini.yaml` tracked under `### Removal Verification`) without making additional existing code redundant (`parseGoogleStats`, `ChatReaderGemini`, and `geminiReader` remain required for `agy` and user-supplied `gemini.yaml`).
