# Plan: gig-Owned Hook Relay (`gig hooks install`/`subscribe`/`unsubscribe`/`emit`)

**Change**: 261221-2leb-gig-owned-hook-relay
**Intake**: `intake.md`

## Requirements

### Lifecycle Events: Subscriber Store & Management (`subscribers.d/`)

#### R1: Fail-open atomic subscriber storage in `~/.config/gig/subscribers.d/`
`gig` SHALL store lifecycle hook subscribers strictly under `~/.config/gig/subscribers.d/<tool>.yaml` with schema `{argv: [...], moments: [...], clis: [...]}` using `config.AtomicWrite` and NEVER modify any agent CLI configuration when managing subscribers. `ReadSubscribers(root)` SHALL read `subscribers.d/*.yaml` fail-open, sorted by tool name, skipping directories, dotfiles, non-`.yaml` files, and non-regular/oversized/malformed files with a warning without blocking (reusing `readConfig` 4 MiB cap / `O_NONBLOCK`).

- **GIVEN** `~/.config/gig/subscribers.d/hexokit.yaml` holds a valid subscriber YAML and `~/.config/gig/subscribers.d/broken.yaml` holds invalid YAML (or a FIFO)
- **WHEN** `ReadSubscribers(root)` runs
- **THEN** `hexokit` is returned, `broken.yaml` is skipped with a warning without blocking, and no agent CLI config file is touched

#### R2: `gig hooks subscribe` and `gig hooks unsubscribe` commands
`gig hooks subscribe --by <tool> [--moments m1,m2] [--cli C]... [--json] -- <argv...>` SHALL validate `<tool>` via `events.ValidTool` while rejecting `"gig"` (exit 2), validate every moment against `clis.Moments` (comma-separated and/or repeatable, deduplicated in vocabulary order; exit 2 on unknown moment), validate each `--cli` against loaded definitions (exit 1 with near-miss suggestion on unknown CLI), require non-empty `argv` after `--` with non-empty `argv[0]` and no control characters (`< 0x20` or `0x7f`) (exit 2), and atomically write `subscribers.d/<tool>.yaml` (idempotent replacement). It SHALL NOT require `gig hooks install` first, instead reporting `"hooks_installed": false` in JSON and a stderr note in human mode when `events.d/gig.yaml` is absent. `gig hooks unsubscribe --by <tool> [--json]` SHALL validate `--by` (rejecting `"gig"` with exit 2), delete `subscribers.d/<tool>.yaml`, and exit 1 if `<tool>` is not subscribed.

- **GIVEN** `gig hooks install` has not run yet and no agent CLI config exists
- **WHEN** the user runs `gig hooks subscribe --by hexokit --moments turn_start,idle --cli claude --json -- xk agent hook --gig-event`
- **THEN** exit is 0, `~/.config/gig/subscribers.d/hexokit.yaml` is written atomically, zero agent CLI config files are created or modified, and JSON `result` carries `by: "hexokit"`, `moments: ["turn_start", "idle"]`, `clis: ["claude"]`, and `hooks_installed: false`

- **GIVEN** `hexokit` is subscribed in `subscribers.d/hexokit.yaml`
- **WHEN** the user runs `gig hooks unsubscribe --by hexokit` and then runs it a second time
- **THEN** the first run deletes `subscribers.d/hexokit.yaml` and exits 0; the second run exits 1

#### R3: `gig hooks status` subscriber reporting and `gig doctor` `hook-sub:<tool>` rows
`gig hooks status [--json]` SHALL report both CLI hook rows (`clis`) and subscriber status rows (`subscribers`, each `{tool, argv, moments, clis, runnable, detail}` with `runnable` checked via `isRunnable(argv)`) under JSON `result: {"clis": [...], "subscribers": [...]}` (both non-null arrays), render a `Subscribers` table in text mode when subscribers exist, and exit 1 when any installed CLI row is stale/dangling OR any subscriber is not runnable (`runnable: false`). `gig doctor` SHALL emit one `hook-sub:<tool>` check per subscriber (constant `CheckHookSubPrefix = "hook-sub:"`) in `captureEventsChecks`: `OK` when runnable and `gig` relay hooks are installed, or non-fatal `Warn` (never `Fail`) when `argv[0]` is not runnable and/or `gig` relay hooks are not installed.

- **GIVEN** subscriber `hexokit` points to a missing executable and `gig` relay hooks are not installed
- **WHEN** `gig hooks status --json` and `gig doctor --json` run
- **THEN** `gig hooks status --json` exits 1 with `result.subscribers[0].runnable == false`, and `gig doctor --json` exits 0 with a `hook-sub:hexokit` check at status `warn` noting both the missing command and uninstalled relay hooks

### Lifecycle Events: `gig`-Owned Relay Install (`install` default, `--adopt`, `rm` default)

#### R4: Default bare `gig hooks install` (gig-owned relay) and bare `gig hooks rm`
Bare `gig hooks install [--cli C]... [--adopt <tool>]... [--dry-run] [--json]` (with neither `--by` nor `-- <argv...>`) SHALL install under tool mark `gig` (`gig-events:gig`), recorded in `~/.config/gig/events.d/gig.yaml`, resolving `gig`'s binary via `ResolveGigBinary()` (`exec.LookPath(os.Args[0])` made absolute via `filepath.Abs` WITHOUT resolving symlinks, falling back to `os.Executable()`) and using argv `[<gig-bin>, "hooks", "emit", "--cli", "{cli}", "--moment", "{moment}"]` across all 6 built-in installers with existing `disable_env`, observer contract, path/symlink safety, and `config_flag` rules. Legacy `gig hooks install --by <tool> -- <argv...>` SHALL continue working, while mixed/invalid flags (`--by` without `--`, `--` without `--by`, `--by gig` in legacy mode, or `--adopt` in legacy mode) SHALL exit 2. Bare `gig hooks rm [--cli C]... [--dry-run] [--json]` (without `--by`) SHALL default `--by` to `"gig"`, removing `gig-events:gig` entries and reverting Codex `config_flag` when `gig` enabled it and no other marked tools remain.

- **GIVEN** fake agent CLIs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`) are on `PATH`
- **WHEN** bare `gig hooks install --json` runs
- **THEN** exit is 0, each CLI config receives `gig-events:gig` entries invoking `[<gig-bin>, "hooks", "emit", "--cli", "<cli>", "--moment", "<moment>"]`, `~/.config/gig/events.d/gig.yaml` is written, and subsequent bare `gig hooks rm` removes all `gig-events:gig` entries and deletes `events.d/gig.yaml`

#### R5: `--adopt <tool>` atomic migration and Codex `config_flag` ownership transfer
`gig hooks install --adopt <tool>` (repeatable, rejecting `--adopt gig` and invalid tool names with exit 2) SHALL remove legacy `gig-events:<tool>` entries from each targeted CLI before writing `gig-events:gig`, transfer `codex_config_enabled` and `codex_config_prev` ownership from `events.d/<tool>.yaml` to `events.d/gig.yaml` WITHOUT toggling Codex `config.toml` off and back on, and (when no `--cli` filter is passed and not `--dry-run`) also clean up any stray `gig-events:<tool>` entries on non-targeted CLIs with events and delete `events.d/<tool>.yaml`. Under `--dry-run`, no CLI configs or `events.d/` records are modified.

- **GIVEN** legacy `gig hooks install --by hexokit -- ...` previously installed hooks into `claude` and `codex` (enabling `features.codex_hooks = true` in `codex/config.toml` with `codex_config_enabled: true` in `events.d/hexokit.yaml`)
- **WHEN** `gig hooks install --adopt hexokit` runs
- **THEN** exit is 0, `gig-events:hexokit` entries are removed, `gig-events:gig` entries are installed, `codex/config.toml` keeps `codex_hooks = true` untouched, `events.d/gig.yaml` holds `codex_config_enabled: true`, and `events.d/hexokit.yaml` is deleted

### Lifecycle Events: Stateless Normalized `gig hooks emit` & Ancestor PID Walk

#### R6: Never-fail, disable-guarded, zero-subscriber fast-path `gig hooks emit`
`gig hooks emit --cli <cli> --moment <moment>` (hidden subcommand on `hooksCmd()`) SHALL ALWAYS exit `0` across all inputs and error conditions (unknown flags ignored via `FParseErrWhitelist` + custom `FlagErrorFunc`, `ArbitraryArgs`, `SilenceUsage`, `SilenceErrors`, silent stdout and stderr, zero telemetry). It SHALL return immediately without reading stdin or walking processes when `GIG_HOOKS_DISABLED` (or the CLI's `events.disable_env`) is non-empty, or when zero subscribers in `subscribers.d/` match the `(cli, moment)` allowlists. Raw stdin bytes MUST NEVER be printed, logged, or leaked to stdout/stderr (Constitution VII & X).

- **GIVEN** unknown flags, invalid JSON stdin, missing `$HOME`, or `GIG_HOOKS_DISABLED=1`
- **WHEN** `gig hooks emit --cli claude --moment idle --unknown-flag foo` runs
- **THEN** exit is 0, stdout is empty, stderr is empty, and no stdin bytes are leaked

#### R7: Schema-1 payload normalization and `process:` ancestor PID walk
When at least one subscriber matches, `gig hooks emit` SHALL read stdin bounded to 1 MiB (`io.LimitReader`), parse JSON object if valid (`raw` included when valid JSON object, omitted otherwise), load the CLI's flattened `clis.Definition` fail-open, and emit one schema-1 JSON event (`schema: 1`, `cli`, `moment`, `session_id`, `chat`, `source`, `mid_turn`, `idle`, `cancelled`, `pid`, `observed_at`, `raw?`):
- `session_id`: `raw[events.payload.chat_field]` (string, else `""`)
- `chat`: `"<cli>:<session_id>"` when `session_id != ""` and `def.ChatIDMatches(session_id)`, else `""`
- `source`: `raw["source"]` (string, else `""`)
- `mid_turn`: `true` when `moment == "session_start"` and `source` is in `events.payload.mid_turn_sources`
- `idle`: for `moment == "idle"`, boolean value of `raw[idle_field]` (default `false`) when `idle_field != ""` else `true`; `false` for non-idle moments
- `cancelled`: `true` when `raw["terminationReason"] == "USER_CANCELED"`
- `pid`: `*int` (integer or `null`) resolved by walking `os.Getppid()` up to 6 ancestors and matching `def.Process` (`comm` / `binary` / `host` interpreter rule) via `/proc/<pid>/stat` + `/proc/<pid>/cmdline` on Linux and `ps` fallback on non-Linux.

- **GIVEN** an `agy` `idle` hook payload `{"conversationId": "abc-123", "fullyIdle": false, "terminationReason": "USER_CANCELED"}` and a `codex` `session_start` payload `{"session_id": "550e8400-e29b-41d4-a716-446655440000", "source": "compact"}`
- **WHEN** `NormalizeEvent` / `gig hooks emit` processes each payload
- **THEN** `agy` normalizes to `idle: false`, `cancelled: true`, `session_id: "abc-123"`, and `codex` normalizes to `mid_turn: true`, `chat: "codex:550e8400-e29b-41d4-a716-446655440000"`, `source: "compact"`

#### R8: Concurrent bounded subscriber fan-out with env passthrough and process-group isolation
`gig hooks emit` SHALL fan out the marshaled schema-1 JSON event (`+ "\n"`) on stdin to all matching subscribers (filtered by optional `moments` and `clis` allowlists) concurrently via goroutines, each bounded by a 5 s `exec.CommandContext` timeout with `proc.Isolate(cmd)` process-group isolation, inheriting the caller's environment (so `$TMUX`, `$TMUX_PANE`, etc. pass straight through), and discarding subscriber stdout and stderr (`io.Discard`). One failing, missing, or hanging subscriber MUST NOT block or prevent delivery to healthy sibling subscribers, and `emit` MUST still exit `0`. The built binary MUST NOT link `net/http` or `crypto/tls`.

- **GIVEN** three subscribers: one healthy (recording stdin + `$TMUX_PANE`), one missing binary, and one hanging (`sleep 30`)
- **WHEN** `gig hooks emit --cli claude --moment tool_start` runs with `TMUX_PANE=%42`
- **THEN** the healthy subscriber receives the normalized JSON event and `TMUX_PANE=%42` promptly, the hanging subscriber's process group is killed at the 5 s timeout, and `emit` exits 0 with empty stdout/stderr

### Documentation, Verification & PR Evidence

#### R9: Docs, living spec matrix, real-CLI dry-run, and PR demo transcript
`docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md` (synced to `src/cmd/gig/skill.md` via `just sync-skill`), and `README.md` SHALL document the gig-owned hook relay (`gig hooks install` default & `--adopt`, `subscribe`/`unsubscribe`, normalized `emit`, `status` subscribers, `doctor` `hook-sub:<tool>`). `gig hooks install --dry-run` SHALL be verified against all 7 installed CLIs without touching real `~/.config/gig/` or real agent configs. A committed `docs/demos/hooks-relay.demo` SHALL exercise the relay workflow under `just demo hooks-relay --before`.

- **GIVEN** the completed R2 build
- **WHEN** `just sync-skill`, `just test`, `gig hooks install --dry-run` (in an isolated temp HOME), and `just demo hooks-relay --before` run
- **THEN** all tests (including skill-sync and no-`net/http` link check) pass and the demo transcript succeeds cleanly

### Non-Goals
- No background daemon or persistent socket for hook delivery (Constitution I).
- No `net/http` or `crypto/tls` in the `gig` binary.
- No edits to `hexokit` or `fab-kit`.
- No removal of hidden aliases (`gig hook`, `gig events`, legacy `hooks.d/` fallback).

### Design Decisions

#### Single gig-owned relay mark (`gig-events:gig`) with `subscribers.d/` fan-out
**Decision**: Bare `gig hooks install` writes one `gig-events:gig` relay entry per moment invoking `<gig-bin> hooks emit --cli {cli} --moment {moment}`, while consumers register solely in `~/.config/gig/subscribers.d/<tool>.yaml` via `gig hooks subscribe` / `unsubscribe`.
**Why**: Eliminates N×7 agent config writes, prevents stale-entry churn across all 7 CLIs when gig updates moments or wrappers, avoids restarting running agent sessions on consumer changes, and centralizes per-CLI payload normalization and PID lookup inside gig (Constitution V) without introducing a daemon (Constitution I).
**Rejected**: Keeping per-consumer direct agent config installs (causes config bloat, churn, and duplicated payload parsing across every consumer) or adding a background socket daemon (violates Constitution I).
*Introduced by*: 261221-2leb-gig-owned-hook-relay

#### `--adopt <tool>` adopts gig's own `gig-events:<tool>` marks only
**Decision**: `gig hooks install --adopt <tool>` removes legacy `gig-events:<tool>` entries installed by gig itself, transfers `codex_config_enabled` ownership to `events.d/gig.yaml` without toggling `config.toml`, and deletes `events.d/<tool>.yaml` when no `--cli` filter is set.
**Why**: Gives existing gig-managed tools (like `hexokit`) an atomic, zero-flicker migration path onto gig's relay without teaching gig any caller-private mark format (preserving Constitution IV).
**Rejected**: Teaching gig to recognize foreign non-gig hook formats (violates Constitution IV) or forcing two-step `rm` + `install` (which toggles Codex `config.toml` off and back on and leaves a window with no hooks).
*Introduced by*: 261221-2leb-gig-owned-hook-relay

## Tasks

### Phase 1: Part 1 — Subscriber Store, `subscribe`/`unsubscribe`, `status` & `doctor` (TDD)

- [x] T001 Write and commit failing tests (`test:`) for subscriber storage (`src/internal/events/subscribers_test.go`) and binary tests (`src/cmd/gig/events_relay_test.go`) covering `gig hooks subscribe` / `unsubscribe`, zero CLI config edits, `--by gig` refusal, moment/CLI validation, `hooks_installed: false` hint, `gig hooks status` `{clis, subscribers}` + exit 1 on dangling subscriber, and `gig doctor` `hook-sub:<tool>` rows <!-- R1, R2, R3 -->
- [x] T002 Implement `src/internal/events/subscribers.go`, wire `subscribe` / `unsubscribe` and updated `status` (`{clis, subscribers}`) in `src/cmd/gig/events.go` (plus flag completion in `src/cmd/gig/complete.go`), update `render.EventsStatus` in `src/internal/render/render.go`, add `CheckHookSubPrefix` / `hook-sub:<tool>` checks in `src/internal/doctor/events.go`, and update existing `status --json` test helpers in `src/cmd/gig/events*_test.go` so all Part 1 tests pass <!-- R1, R2, R3 -->

### Phase 2: Part 2 — Default `gig hooks install` (Relay), `--adopt` & Default `gig hooks rm` (TDD)

- [x] T003 Write and commit failing tests (`test:`) in `src/cmd/gig/events_relay_test.go` (and `src/internal/events/`) covering bare `gig hooks install` (`gig-events:gig`, `events.d/gig.yaml`, symlink-preserving `ResolveGigBinary`), `--adopt <tool>` across CLIs including Codex `config_flag` ownership transfer without toggling `config.toml`, `--adopt gig` / mixed-flag exit-2 refusals, `--dry-run`, bare `gig hooks rm` defaulting to `--by gig`, and legacy `--by <tool> -- <argv...>` compatibility <!-- R4, R5 -->
- [x] T004 Implement `RelayTool`, `ResolveGigBinary`, `--adopt` removal + Codex `config_flag` ownership transfer + record cleanup in `src/internal/events/events.go`, and wire default relay `install`, `--adopt`, usage guards, and default `rm` in `src/cmd/gig/events.go` so all Part 2 tests pass <!-- R4, R5 -->

### Phase 3: Part 3 — Stateless Normalized `gig hooks emit` & Ancestor PID Walk (TDD)

- [x] T005 Write and commit failing tests (`test:`) in `src/internal/events/emit_test.go`, `src/internal/events/pid_test.go`, and `src/cmd/gig/events_relay_test.go` covering schema-1 normalization (Claude, Codex `mid_turn`, agy `fullyIdle`/`USER_CANCELED`, pi, `chat` id validation, invalid/empty JSON omitting `raw`, >1 MiB stdin cap), 6-ancestor `def.Process` PID walk (`comm`, `binary`, `host` interpreter, depth limit, unmatched `null`, real parent process), concurrent fan-out with `moments`/`clis` filtering, `$TMUX_PANE` env passthrough, failing/missing/hanging subscriber isolation (5 s timeout), `GIG_HOOKS_DISABLED`, zero-subscriber fast path, unknown flags / bad env never-fail exit 0, and zero raw-stdin leak <!-- R6, R7, R8 -->
- [x] T006 Implement `src/internal/events/pid_linux.go`, `src/internal/events/pid_other.go`, `src/internal/events/emit.go`, and hidden `emit` subcommand in `src/cmd/gig/events.go` using `proc.Isolate`, verifying all Part 3 tests and the no-`net/http` binary link-check test pass <!-- R6, R7, R8 -->

### Phase 4: Part 4 — Docs, Real-CLI Dry-Run Verification & Demo

- [x] T007 Update `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md` (run `just sync-skill` to sync `src/cmd/gig/skill.md`), and `README.md` with the gig-owned hook relay commands and normalized schema-1 event contract <!-- R9 -->
- [x] T008 Verify `gig hooks install --dry-run` against all 7 installed CLIs under an isolated temporary `HOME`, add `docs/demos/hooks-relay.demo`, verify `just demo hooks-relay` runs cleanly, and run full `just test` (including skill-sync and binary link-check tests) <!-- R9 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `subscribers.d/<tool>.yaml` read/write/remove is atomic, sorted, fail-open (skipping malformed/non-regular files with warnings without blocking), and never touches any agent CLI config
- [x] A-002 R2: `gig hooks subscribe` and `gig hooks unsubscribe` validate `--by` (rejecting `"gig"`), `--moments` (against `clis.Moments`), `--cli`, and argv (no control chars), report `hooks_installed` when `events.d/gig.yaml` is absent, and return the documented schema-1 JSON envelopes and exit codes
- [x] A-003 R3: `gig hooks status [--json]` reports both `clis` and `subscribers` (with `runnable` check) and exits 1 on stale/dangling CLI rows or non-runnable subscribers; `gig doctor` emits non-fatal `hook-sub:<tool>` rows warning on non-runnable `argv[0]` and/or missing gig relay hooks
- [x] A-004 R4: Bare `gig hooks install` writes `gig-events:gig` invoking `[<resolved-gig-bin>, "hooks", "emit", "--cli", "{cli}", "--moment", "{moment}"]` across all 6 installers and records `events.d/gig.yaml`; bare `gig hooks rm` defaults to `--by gig`; legacy `install --by <tool> -- <argv...>` keeps working
- [x] A-005 R5: `gig hooks install --adopt <tool>` removes legacy `gig-events:<tool>` entries alongside writing `gig-events:gig`, transfers `codex_config_enabled`/`codex_config_prev` ownership to `events.d/gig.yaml` without toggling Codex `config.toml`, and deletes `events.d/<tool>.yaml` when no `--cli` filter is given
- [x] A-006 R6: `gig hooks emit --cli <cli> --moment <moment>` always exits 0 with silent stdout/stderr across all error conditions (including unknown flags, missing `$HOME`, corrupt files), honors `GIG_HOOKS_DISABLED` and CLI `disable_env`, and short-circuits with zero stdin/proc work when no subscriber matches
- [x] A-007 R7: `gig hooks emit` reads at most 1 MiB of stdin and normalizes payloads into schema-1 JSON (`schema`, `cli`, `moment`, `session_id`, `chat` validated via `ChatIDMatches`, `source`, `mid_turn`, `idle`, `cancelled`, `pid` via 6-ancestor `def.Process` walk, `observed_at`, optional `raw`)
- [x] A-008 R8: `gig hooks emit` fans out concurrently to matching subscribers with a 5 s timeout, `proc.Isolate` process-group isolation, inherited caller env (`$TMUX_PANE`), discarded stdout/stderr, and binary links neither `net/http` nor `crypto/tls`
- [x] A-009 R9: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md` + `src/cmd/gig/skill.md`, `README.md`, and `docs/demos/hooks-relay.demo` are updated, `gig hooks install --dry-run` is verified against all 7 installed CLIs, and full `just test` passes

### Behavioral Correctness

- [x] A-010 R3: Existing `gig hooks status` / `gig events status` tests and `TestHooksCommand_PrimaryAndHiddenEventsAlias` pass with the updated `{"clis": [...], "subscribers": [...]}` result shape
- [x] A-011 R4: `ResolveGigBinary()` preserves symlink paths returned by `exec.LookPath(os.Args[0])` (converting relative paths via `filepath.Abs` without `EvalSymlinks`) so in-place Homebrew/`shll` upgrades remain valid

### Scenario Coverage

- [x] A-012 R5: Adoption test verifies Codex `config.toml` keeps `codex_hooks = true` untouched while `codex_config_enabled` transfers from `events.d/<tool>.yaml` to `events.d/gig.yaml` and later bare `gig hooks rm` reverts it cleanly
- [x] A-013 R7: Normalization tests exercise Claude, Codex (`mid_turn: true` on `compact`), agy (`idle` gated on `fullyIdle`, `cancelled` on `USER_CANCELED`), pi, invalid `chat` id rejection, and ancestor PID resolution (`comm`, `binary`, `host`, depth > 6 → `null`)
- [x] A-014 R8: Fan-out test exercises concurrent delivery across multiple subscribers where one is missing and one hangs past timeout, confirming healthy subscribers still receive normalized JSON + `$TMUX_PANE` and `emit` exits 0

### Edge Cases & Error Handling

- [x] A-015 R2: `gig hooks subscribe` rejects `--by gig`, invalid tool names, unknown moments, control characters in argv, and missing `-- <argv...>` with exit 2; `gig hooks install` rejects `--adopt gig`, `--by gig` in legacy mode, `--adopt` in legacy mode, and mixed `--by`/`--` with exit 2
- [x] A-016 R6: `gig hooks emit` handles empty stdin, non-JSON stdin (omitting `raw`), >1 MiB stdin (truncated safely), unknown CLI names, and unreadable `subscribers.d/` entries while exiting 0 with empty stdout/stderr

### Code Quality

- [x] A-017 Pattern consistency: New code follows existing `src/internal/events/` and `src/cmd/gig/` naming, error handling (`envelope.Usage`), and thin-command patterns (Constitution VIII)
- [x] A-018 No unnecessary duplication: Reuses existing `readConfig`, `config.AtomicWrite`, `hooks.ArgvList`, `isRunnable`, `proc.Isolate`, `events.ValidTool`, and `clis.Moments` instead of duplicating utilities
- [x] A-019 Focused functions & named constants: Functions remain focused (no unnecessary god functions >50 lines) and magic strings/numbers (e.g. `RelayTool`, `CheckHookSubPrefix`, `MaxEmitStdin`, `emitTimeout`, `maxAncestorDepth`) use named constants
- [x] A-020 TDD order (Constitution IX): Git history shows failing `test:` commits preceding implementation commits for each behavior part

### Security

- [x] A-021 R6: `gig hooks emit` never prints, logs, or leaks raw hook stdin bytes to stdout, stderr, or error diagnostics (Constitution VII & X), and bounds stdin reads to 1 MiB

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant

## Deferred Findings

- should-fix — `src/internal/events/events.go:426-478` — In `Install` with `--adopt`, an early error in `removeAdoptedOnCLI`, a `cfErr` from `ensureConfigFlag`, or a `WriteFullRecord` failure (`out.RecordErr != ""`) can leave remaining adopted tools unmarked in `adoptFailed`, causing `finalizeAdoptedRecords` to delete or clear `events.d/<tool>.yaml` on partial failure; mark all adopt tools failed on those error paths and guard `finalizeAdoptedRecords` on `out.RecordErr == ""`.
- should-fix — `src/cmd/gig/events.go:43-47,308` — `eventsRmCmd` still describes `--by` as `"the installing tool's name (required)"` even though `--by` now defaults to `"gig"`, and `hooksCmd` `Example` still shows only legacy `--by hexokit` invocations instead of bare relay `install`/`subscribe`/`rm`.
- should-fix — `src/cmd/gig/events.go:441-455` — `eventsEmitCmd` calls `clis.Load(root)` eagerly before `events.Emit(...)`; wrapping it lazily inside `LookupDef` keeps the zero-subscriber and `GIG_HOOKS_DISABLED` fast paths free of CLI definition disk reads.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Default bare `gig hooks install` installs `gig-events:gig` invoking `[<resolved-gig-bin>, "hooks", "emit", "--cli", "{cli}", "--moment", "{moment}"]` recorded in `events.d/gig.yaml`, resolving binary via `exec.LookPath(os.Args[0])` + `filepath.Abs` (no `EvalSymlinks`) with `os.Executable()` fallback | Bound by plan Decisions and R2 contract §1 | S:95 R:85 A:95 D:95 |
| 2 | Certain | `--adopt <tool>` removes legacy `gig-events:<tool>` entries alongside writing `gig-events:gig`, transfers `codex_config_enabled`/`codex_config_prev` to `events.d/gig.yaml` without toggling `config.toml`, and removes `events.d/<tool>.yaml` when no `--cli` filter is set (unless `--dry-run`) | Bound by plan Decisions and R2 contract §1 | S:95 R:85 A:95 D:95 |
| 3 | Certain | Subscribers live strictly in `~/.config/gig/subscribers.d/<tool>.yaml` (`{argv, moments, clis}`), managed by `gig hooks subscribe` / `unsubscribe` with zero agent CLI config edits | Bound by plan Decisions and R2 contract §2 | S:95 R:90 A:95 D:95 |
| 4 | Certain | `gig hooks emit` is stateless, always exits 0, honors `GIG_HOOKS_DISABLED` and CLI `disable_env`, short-circuits when zero subscribers match, caps stdin at 1 MiB, normalizes to schema-1 JSON with 6-ancestor `def.Process` PID walk, and fans out concurrently with 5 s timeout and `proc.Isolate` | Bound by plan Decisions and R2 contract §3 | S:95 R:85 A:95 D:95 |
| 5 | Confident | `gig hooks status --json` wraps `result` as `{"clis": [...StatusRow...], "subscribers": [...SubscriberStatus...]}` and exits 1 on stale/dangling installed CLI rows or non-runnable subscribers | Matches plan R2 §2 field names (`clis`, `subscribers`) and `envelope.Success` contract while keeping dangling-subscriber exit status consistent with dangling hooks | S:80 R:70 A:85 D:75 |
| 6 | Confident | `gig hooks emit` is `Hidden: true` on `hooksCmd()` and normalizes `idle` as a JSON `bool` (`true` for ordinary `idle`, boolean value of `raw[idle_field]` defaulting `false` when set, `false` for non-idle moments) | Matches plan R2 §3 guidance and provides uniform boolean typing for consumers | S:70 R:75 A:80 D:70 |
| 7 | Confident | Legacy `gig hooks install --by <tool> -- <argv...>` rejects `--by gig` and `--adopt` (exit 2); `gig hooks subscribe --cli <name>` validates against loaded definitions (exit 1 with near-miss suggestion) | Prevents clobbering `gig`'s relay mark or mixing incompatible flags; `--cli` lookup matches `ls` and `install --cli` | S:65 R:75 A:80 D:75 |
| 8 | Confident | `gig doctor` emits `hook-sub:<tool>` rows inside `captureEventsChecks` immediately after `hooks:<cli>`, warning (never failing) when `argv[0]` is not runnable and/or when `gig` relay hooks are not installed | Matches plan R2 §2 and existing `hooks:<cli>` non-fatal Warn pattern | S:75 R:75 A:80 D:75 |

8 assumptions (4 certain, 4 confident, 0 tentative).
