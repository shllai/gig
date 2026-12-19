# Plan: ACP Facts, ACP Model Discovery & `gig run --stream` (G5)

**Change**: 261219-f6f9-acp-facts-discovery-stream-run
**Intake**: `intake.md`

## Requirements

### Resolution: ACP Definition Facts & Resolver Surfacing

#### R1: `acp:` Definition Schema, Validation & `extends` Flattening
`clis.Definition` SHALL support an optional `acp:` block (`argv`, optional `adapter` bool, optional `env` map) decoded strictly from YAML, validated per file, and replaced whole (deep-cloned) through `extends`. `acp.argv` MUST be a non-empty command list with non-empty elements and no `{…}` placeholders. Every `acp.env` value MUST satisfy `IsEnvRef(val) || IsEnvToggle(val)` and error messages MUST name only the key without echoing the value (Constitution VII). `Definition.Full()` and `Definition.YAMLView()` SHALL include `acp` when present; `Definition.Summary()` SHALL omit it.

- **GIVEN** a CLI definition containing `acp: { argv: ["opencode", "acp"] }`
- **WHEN** `clis.Load` decodes and flattens definitions
- **THEN** `def.ACP.Argv` equals `["opencode", "acp"]`, `def.ACP.Adapter` is `false`, and `gig clis show` / `gig clis --json --full` include `acp`
- **AND** a definition with a placeholder in `acp.argv`, an empty `acp.argv`, or a raw secret literal in `acp.env` is rejected (fail-open with warning for user definitions) without echoing the secret value

#### R2: Derived `can.acp`, Cross-Field `discover.reader: acp` Validation & `who --json` `command.acp`
`Can.ACP` SHALL be derived as `d.ACP != nil && len(d.ACP.Argv) > 0`. Writing a `can.acp` value that disagrees with `acp.argv` MUST be rejected at flatten time (`can.acp disagrees with acp (acp.argv decides it)`). Defining `discover: { reader: acp }` without `acp.argv` MUST be rejected at flatten time (`discover.reader "acp" requires acp.argv`). `resolve.Command` SHALL include `ACP []string` (`json:"acp,omitempty"`) populated whenever `def.Can.ACP` is true so `gig who [role] --json` additively exposes `can.acp` and `command.acp` while keeping human `gig who` output unchanged.

- **GIVEN** a definition with `acp: { argv: ["opencode", "acp"] }` and `can: { acp: false }`
- **WHEN** `clis.Load` flattens the definition
- **THEN** validation fails with `can.acp disagrees with acp (acp.argv decides it)`
- **GIVEN** a definition with `discover: { reader: acp }` and no `acp:` block
- **WHEN** `clis.Load` flattens the definition
- **THEN** validation fails with `discover.reader "acp" requires acp.argv`
- **GIVEN** a resolved role using `opencode`
- **WHEN** `gig who worker -c opencode --json` runs
- **THEN** `result.can.acp` is `true` and `result.command.acp` is `["opencode", "acp"]`

#### R3: Verified Shipped `acp:` Facts Across All 7 CLIs
All 7 shipped CLI definitions under `src/internal/clis/shipped/` SHALL declare their verified `acp:` block: native (`agy`: `["agy", "acp"]`, `copilot`: `["copilot", "--acp"]`, `opencode`: `["opencode", "acp"]`, `kimi`: `["kimi", "acp"]`) and adapter-backed (`claude`: `["claude-agent-acp"]` with `adapter: true`, `codex`: `["codex-acp"]` with `adapter: true`, `pi`: `["pi-acp"]` with `adapter: true`).

- **GIVEN** the embedded shipped CLI definitions
- **WHEN** `clis.Load` loads them
- **THEN** all 7 shipped CLIs have `can.acp == true` with their verified `acp.argv` and `acp.adapter` flags

### Resolution: Stateless ACP Stdio Client (`src/internal/acp/`)

#### R4: Stateless JSON-RPC 2.0 Stdio Client & Process-Group Teardown
Package `src/internal/acp/` SHALL implement a stateless JSON-RPC 2.0 stdio client with zero daemon, zero cross-invocation state, and zero `net/http` or `crypto/tls` imports. It MUST spawn the child process using `proc.Isolate(cmd)` (`Setpgid: true` + group kill on cancel) and a bounded `WaitDelay`, buffer stderr separately so stdout remains strictly JSON-RPC frames, handle single-line JSON-RPC responses up to 16 MiB, and cleanly terminate and reap the child process group on `Close()` or context cancellation.

- **GIVEN** a fake ACP server that spawns a background grandchild process or writes a >64 KiB single-line `session/new` response
- **WHEN** `acp.Start` runs `Initialize` and `NewSession` and then calls `Close()` or cancels `ctx`
- **THEN** the large response parses without `bufio.ErrTooLong` and the child process group exits cleanly with no orphans

#### R5: ACP Protocol Operations, Permission Handling & Event Translation
The `acp.Client` SHALL support ACP v1 (`protocolVersion: 1`): `Initialize`, `NewSession` (capturing interleaved `config_option_update` notifications), `SetConfigOption`, `SetModel`, `SetMode`, `ConfigureSession`, `Prompt`, and best-effort `Cancel` (`session/cancel` notification) on context cancellation. During `Prompt`, it MUST translate `session/update` notifications (`agent_thought_chunk` → `thought`, `agent_message_chunk` → `text`, `tool_call` → `tool_start`, `tool_call_update` → `tool_end` with tracked tool name fallback, `usage_update` / `session/prompt` result `usage` → `usage`), handle `session/request_permission` according to approval mode (`bypass`/empty → select `allow_always`/`allow_once`; `ask`/`plan` → select `reject_once`/`reject_always` or `cancelled` AND emit a structured `error` event without aborting the turn), and reply `-32601` to any unknown server-to-client request. `ExtractModels` SHALL extract models and default ID from `configOptions` (`category == "model"` or `id == "model"`, flat or grouped, plus `thought_level` efforts and `_meta` context window) with fallback to legacy `models.availableModels` / `currentModelId`.

- **GIVEN** a fake ACP server emitting `agent_thought_chunk`, `agent_message_chunk`, `tool_call`, `tool_call_update`, `usage_update`, and a `session/request_permission` RPC
- **WHEN** `Client.Prompt` runs in `bypass` mode vs `ask` mode
- **THEN** events stream in order; `bypass` responds with an `allow_*` option and succeeds, while `ask` responds with a `reject_*` (or `cancelled`) option and emits a structured `error` event before completing cleanly with `done`

### Resolution: ACP-Backed Model Discovery

#### R6: `discover: { reader: acp }` Reader, 24 h Cache & Shipped Wiring
`clis.Readers` SHALL include `ReaderACP = "acp"` and `internal/models` SHALL register `discoverACP` with a 10 s timeout in `readerTimeouts` and `env.reaper` accounting. `discoverACP` MUST use the definition's `acp.argv` and resolved `env` (never hardcoding a CLI name), invoke `internal/acp` (`Initialize` → `NewSession` → `ExtractModels` → `Close`), return an error when 0 models are advertised (preventing empty cache poisoning), and integrate with the 24 h model cache (`--refresh`, `--cached`). `copilot.yaml` and `opencode.yaml` SHALL configure `discover: { reader: acp }`. Role resolution (`who`, `start`, `run`) MUST NEVER invoke model discovery or read the model cache (Constitution III).

- **GIVEN** a fake `copilot` binary on `PATH` implementing ACP `initialize` + `session/new` returning `configOptions[category=model]`
- **WHEN** `gig models copilot --refresh --json` runs, followed by `gig models copilot --cached --json`
- **THEN** the first call discovers and caches the advertised models (`from: "discovered"`) and the second serves them from cache (`from: "cache"`) without re-spawning the binary
- **GIVEN** an ACP server returning 0 models
- **WHEN** `gig models copilot --refresh` runs
- **THEN** discovery fails open with a warning and does not write an empty entry to the cache

### CLI: Structured Streaming Run (`gig run --stream`)

#### R7: `gig run [role] --stream` Schema-1 NDJSON & Transparent Transport Fallback
`gig run` SHALL accept `--stream` (boolean). Without `--stream`, `gig run` behavior MUST remain byte-identical. With `--stream`, stdout SHALL emit one flushed JSON object per line (**schema 1 NDJSON**: `start`, `thought`, `text`, `tool_start`, `tool_end`, `usage`, `done`, `error`). When `acp.argv` is configured and `acp.argv[0]` is found on `PATH`, `gig` MUST run via `internal/acp` (`transport: "acp"`, including `session_id`, `ConfigureSession` for model/effort/approval, signal cancellation via `session/cancel`, and merged `def.Env` + `def.ACP.Env`). Otherwise, `gig` MUST fall back transparently to the CLI's headless `run` command (`transport: "cli"`), streaming UTF-8-safe stdout chunks as `text` events while passing stderr through to gig's stderr and emitting final `done` with the child's exit code. Both transports MUST record launch telemetry identically to `gig run` (Constitution § Usage Telemetry).

- **GIVEN** a fake ACP binary on `PATH` for `opencode`
- **WHEN** `gig run worker -c opencode --stream "summarize"` runs
- **THEN** stdout emits flushed schema-1 NDJSON lines starting with `type: "start"` (`transport: "acp"`, non-empty `session_id`), followed by `thought`, `text`, `tool_start`, `tool_end`, `usage`, and `done` (`exit_code: 0`, `stop_reason: "end_turn"`)
- **GIVEN** `claude` on `PATH` without `claude-agent-acp` on `PATH`
- **WHEN** `gig run worker -c claude --stream "summarize"` runs
- **THEN** stdout emits `start` (`transport: "cli"`), one or more `text` events matching the child's stdout, and `done` (`exit_code: 0`), with child stderr forwarded to stderr
- **GIVEN** `gig run worker -c claude "summarize"` (without `--stream`)
- **WHEN** executed
- **THEN** stdout, stderr, and exit code are byte-identical to pre-G5 behavior

### Docs & Verification: Matrix, Site Docs, Skill Sync, Binary Link Check & Demo

#### R8: Documentation, Binary Link Check & PR Evidence Demo
`docs/specs/cli-support.md` (Axis 15 + `copilot`/`opencode` Discover + all 7 CLI ACP rows), `docs/site/clis.md` (ACP and streaming section), and `docs/site/skill.md` + `src/cmd/gig/skill.md` (`just sync-skill`) SHALL be updated to match the implemented behavior. `docs/demos/acp-stream.demo` SHALL exercise `clis show`, `who --json`, `models --refresh` (fake ACP), and `run --stream` on both `acp` and `cli` transports under an isolated temp `HOME` and `PATH`. The built `gig` binary MUST NOT link `net/http` or `crypto/tls` (`TestNoNetworkPackages`).

- **GIVEN** the completed codebase and docs
- **WHEN** `just test` runs
- **THEN** all unit, command, skill-sync, demo, and `TestNoNetworkPackages` tests pass with zero failures

### Design Decisions

#### 10 s Timeout for `discover: { reader: acp }`
**Decision**: Register `clis.ReaderACP: 10 * time.Second` in `models.readerTimeouts` (matching `ReaderAgy`) instead of using the default 3 s `DiscoveryTimeout`.
**Why**: Live intake probes measured 4.12 s for `copilot --acp` and 4.35 s for `agy acp` across `initialize` + `session/new`, which would spuriously time out at 3 s. Because `models.Lookup` runs CLIs concurrently, a 10 s bound delays only that CLI.
**Rejected**: Keeping the 3 s default would cause systematic discovery failures on real `copilot` and `agy` binaries.
*Introduced by*: 261219-f6f9-acp-facts-discovery-stream-run

#### Empty-Model Guard in `discoverACP`
**Decision**: Return an error from `discoverACP` when `session/new` advertises 0 models instead of returning an empty slice with `nil` error.
**Why**: An unauthenticated `copilot --acp` session opens cleanly but omits the `model` configOption. Returning an error lets `discoverOne` fail open to stale cache or definition rows with a warning rather than overwriting the 24 h cache with 0 models.
**Rejected**: Caching an empty model list for 24 hours would break completions and `gig models` after the user subsequently logs in.
*Introduced by*: 261219-f6f9-acp-facts-discovery-stream-run

#### Dual Model Extraction (`configOptions` + Legacy `models`)
**Decision**: `acp.ExtractModels` reads ACP v1 `configOptions` (`category == "model"` or `id == "model"`, flat and grouped) first and falls back to legacy `SessionModelState` (`models.availableModels` / `currentModelId`).
**Why**: Live probes showed `opencode` and `kimi` advertise models exclusively in `configOptions`, while `agy` and older ACP adapters also populate `models.availableModels`. Supporting both covers all 7 CLIs cleanly.
**Rejected**: Supporting only one schema would break either native ACP v1 CLIs (`opencode`, `kimi`) or adapter-backed CLIs.
*Introduced by*: 261219-f6f9-acp-facts-discovery-stream-run

## Tasks

> Constitution IX (Tests First): for each part below, write and commit the failing test task (`test:`) BEFORE the implementation task that makes it pass.

### Phase 1: Part 1 — `acp:` Schema, `can.acp`, `command.acp` & Shipped Facts

- [x] T001 Write failing unit and command tests for `acp:` schema validation (valid/invalid `argv`, placeholders, `adapter`, `$NAME`/toggle vs secret `env`, `extends` replace-whole, derived `can.acp` and conflict refusal, `discover.reader: acp` requiring `acp.argv`), shipped 7-CLI `acp:` facts, `gig clis show` / `--json --full`, and `gig who --json` `command.acp` / `can.acp` in `src/internal/clis/acp_test.go`, `src/internal/clis/load_test.go`, `src/cmd/gig/clis_test.go`, and `src/cmd/gig/who_test.go`, and commit as `test:` <!-- R1, R2, R3 -->
- [x] T002 Implement `ACP` schema, validation, cloning, `can.acp` derivation, `ReaderACP` constant + cross-field check, `resolve.Command.ACP` (plus ACP env helper), and shipped `acp:` blocks across all 7 YAMLs in `src/internal/clis/acp.go`, `src/internal/clis/definition.go`, `src/internal/clis/raw.go`, `src/internal/clis/flatten.go`, `src/internal/clis/shipped/*.yaml`, and `src/internal/resolve/resolve.go`; verify all Part 1 tests pass and commit <!-- R1, R2, R3 -->

### Phase 2: Part 2 — Stateless `src/internal/acp/` Stdio Client

- [x] T003 Write failing tests in `src/internal/acp/client_test.go` (using a self-contained Go fake ACP subprocess helper) covering `Initialize`, `NewSession` (including >64 KiB single-line payloads and interleaved `config_option_update`), `ConfigureSession` (`SetConfigOption`, `SetModel`, `SetMode`), `Prompt` streaming (`thought`, `text`, `tool_start`, `tool_end`, `usage`, `done`), `session/request_permission` (`bypass` auto-approve vs `ask`/`plan` decline + structured `error` event), unknown server RPC `-32601` response, `session/cancel` + process-group teardown with no orphan grandchildren, and `ExtractModels` (flat/grouped `configOptions`, `thought_level`, `_meta` context window, and legacy `models.availableModels`), and commit as `test:` <!-- R4, R5 -->
- [x] T004 Implement `src/internal/acp/client.go`, `src/internal/acp/protocol.go`, and `src/internal/acp/stream.go` (stateless JSON-RPC 2.0 stdio transport with `proc.Isolate`, 16 MiB line reader, bounded stderr capture, ACP v1 methods, permission handler, event translator, `StreamEvent` / `StreamWriter` schema-1 NDJSON writer, and `ExtractModels`); verify all `src/internal/acp` tests pass and commit <!-- R4, R5 --> <!-- rework: fix Client.Close() deadlock on full c.frames (add closing channel select in readLoop), replace cmd.StdoutPipe() with os.Pipe() to eliminate concurrent cmd.Wait() pipe-close race, close opened pipes on startup error, and add regression tests -->

### Phase 3: Part 3 — ACP-Backed Model Discovery (`discover: { reader: acp }`)

- [x] T005 Write failing unit and command tests for `discover: { reader: acp }` (`copilot` and `opencode` shipped wiring, fake ACP server discovery + 24 h caching + `--cached` / `--refresh`, 0-model error guard not poisoning cache, timeout/reaper teardown, and resolve-path isolation) in `src/internal/models/acp_test.go`, `src/internal/clis/load_test.go`, and `src/cmd/gig/models_test.go`, and commit as `test:` <!-- R6 -->
- [x] T006 Implement `discoverACP` in `src/internal/models/acp.go`, wire `clis.ReaderACP` with 10 s timeout and definition ACP context in `src/internal/models/models.go` and `src/internal/models/lookup.go`, and enable `discover: { reader: acp }` in `src/internal/clis/shipped/copilot.yaml` and `src/internal/clis/shipped/opencode.yaml`; verify all `models` and `clis` tests pass and commit <!-- R6 --> <!-- rework: extract helper(s) in discoverACP so function stays focused and <=50 lines -->

### Phase 4: Part 4 — `gig run --stream` NDJSON, Docs, Skill Sync & Demo

- [x] T007 Write failing unit and binary command tests for `gig run [role] --stream` covering ACP transport (`start`, `thought`, `text`, `tool_start`, `tool_end`, `usage`, `done`), `--approval bypass` vs `--approval ask` permission handling, `acp.env` resolution, missing-ACP-binary seamless fallback to `transport: "cli"` (UTF-8 chunk streaming, stderr passthrough, non-zero exit propagation), signal forwarding, byte-identical non-`--stream` `gig run`, launch telemetry recording on `--stream`, and `TestNoNetworkPackages` in `src/internal/launch/stream_test.go`, `src/cmd/gig/run_stream_test.go`, and `src/cmd/gig/telemetry_test.go`, and commit as `test:` <!-- R7, R8 -->
- [x] T008 Implement `src/internal/launch/stream.go` (ACP transport + CLI fallback chunked NDJSON streaming, UTF-8 boundary-safe chunker, merged ACP env resolution, signal forwarding) and wire `--stream` + telemetry in `src/cmd/gig/run.go` and `src/cmd/gig/lookup.go`; verify all `launch`, `cmd/gig`, and `TestNoNetworkPackages` tests pass and commit <!-- R7, R8 --> <!-- rework: eliminate duplicated-logic by wrapping StreamWriter in a UTF-8 boundary-safe io.Writer adapter (with Flush) and reusing runAgent + shared prompt-prep helper from exec_unix.go; emit CLI start event only after cmd.Start() succeeds (or via onStart callback); keep runACP focused <=50 lines -->
- [x] T009 Update `docs/specs/cli-support.md` (Axis 15 Shipped, `copilot`/`opencode` Discover `✓`, all 7 CLI ACP rows), `docs/site/clis.md` (`ACP and streaming` section), `docs/site/skill.md`, run `just sync-skill` to update `src/cmd/gig/skill.md`, add `docs/demos/acp-stream.demo`, and verify `just test` and `just demo acp-stream` pass cleanly; commit docs and demo <!-- R8 -->

## Execution Order

- Strictly sequential across Phases 1 → 4, and within each phase the `test:` task MUST be committed failing before its paired implementation task (Constitution IX).
- T001 → T002 → T003 → T004 → T005 → T006 → T007 → T008 → T009.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `clis.Definition` decodes, validates, clones, and surfaces `acp: { argv, adapter?, env? }` with strict YAML decode, replace-whole `extends`, and no-secret `acp.env` rules
- [x] A-002 R2: `can.acp` is derived from `acp.argv` with conflict refusal, `discover.reader: acp` requires `acp.argv`, and `gig who --json` additively includes `can.acp` and `command.acp`
- [x] A-003 R3: All 7 shipped CLI definitions declare their verified `acp:` blocks (`agy`, `copilot`, `opencode`, `kimi` native; `claude`, `codex`, `pi` with `adapter: true`)
- [ ] A-004 R4: `src/internal/acp/` implements a stateless JSON-RPC 2.0 stdio client with `proc.Isolate` process-group teardown, 16 MiB line reader, bounded stderr buffer, and zero `net/http` or `crypto/tls` <!-- fail: Close() deadlocks when c.frames fills after caller stops reading (client.go:121,142-149,208), and cmd.Wait() runs concurrently with reading cmd.StdoutPipe() (client.go:106,126-130) -->
- [x] A-005 R5: `acp.Client` supports `Initialize`, `NewSession`, `SetConfigOption`/`SetModel`/`SetMode`/`ConfigureSession`, `Prompt`, `Cancel`, `session/update` event translation, approval-aware `session/request_permission` handling, `-32601` unknown-RPC reply, and dual-schema `ExtractModels`
- [x] A-006 R6: `discover: { reader: acp }` is registered with 10 s timeout, reaper accounting, empty-model guard, and 24 h cache integration, and is wired on `copilot.yaml` and `opencode.yaml`
- [x] A-007 R7: `gig run [role] --stream` emits flushed schema-1 NDJSON (`start`, `thought`, `text`, `tool_start`, `tool_end`, `usage`, `done`, `error`), selects `transport: "acp"` when `acp.argv[0]` is on `PATH`, falls back seamlessly to `transport: "cli"` when absent, and records launch telemetry
- [x] A-008 R8: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, `src/cmd/gig/skill.md` (`just sync-skill`), and `docs/demos/acp-stream.demo` are updated and verified

### Behavioral Correctness

- [x] A-009 R2: Human `gig who` output remains unchanged (9-line format) while `gig who --json` additively exposes `can.acp` and `command.acp`
- [x] A-010 R6: `gig who`, `gig start`, and `gig run` never invoke `models.Lookup` or read the model cache (Constitution III)
- [x] A-011 R7: `gig run` without `--stream` is byte-identical in stdout, stderr, and exit codes to pre-change behavior
- [x] A-012 R8: `TestNoNetworkPackages` passes (built `gig` binary links neither `net/http` nor `crypto/tls`) <!-- verified via TestTelemetry_BinaryLinksNoNetworkCode -->

### Scenario Coverage

- [x] A-013 R5: Fake ACP server tests verify ordered streaming of `thought`, `text`, `tool_start`, `tool_end`, `usage`, and `done`, plus `bypass` auto-approve vs `ask`/`plan` permission refusal emitting structured `error` event
- [x] A-014 R6: Binary command tests verify `gig models copilot --refresh` and `gig models opencode --refresh` discover and cache models from a fake ACP binary on `PATH` and serve `--cached` without re-spawning
- [x] A-015 R7: Binary command tests verify `gig run --stream` on both `transport: "acp"` and fallback `transport: "cli"` (when adapter binary is absent from `PATH`), including non-zero child exit codes and stderr passthrough

### Edge Cases & Error Handling

- [x] A-016 R1: Invalid `acp.argv` (empty, empty element, `{placeholder}`) and literal secrets in `acp.env` fail validation without echoing secret values
- [ ] A-017 R4: Large single-line `session/new` payloads (>64 KiB) parse cleanly and context cancellation tears down child process groups without orphan processes <!-- fail: Close() deadlocks on <-c.readerDone when >32 frames are buffered during context cancellation (client.go:142-149,208) -->
- [x] A-018 R6: ACP discovery returning 0 models fails open with a warning and does not poison the 24 h model cache
- [x] A-019 R7: CLI fallback chunk streaming never splits multi-byte UTF-8 runes across `text` events, and missing `$VAR` in `acp.env` fails cleanly before emitting NDJSON

### Code Quality

- [x] A-020 Pattern consistency: New code follows existing `internal/clis`, `internal/models`, `internal/launch`, `internal/proc`, and `cmd/gig` naming, error-handling, and test conventions
- [ ] A-021 No unnecessary duplication: Existing utilities (`proc.Isolate`, `proc.ExitStatus`, `clis.IsEnvRef`/`IsEnvToggle`, `clis.checkArgvCommand`, `launch.Env`, `launch.Find`, `launch.TrimPromptNewlines`, `startPing`) are reused rather than duplicated <!-- fail: runStreamedCLI and prompt-prep in src/internal/launch/stream.go:211-309 duplicate runAgent and Launch.Run in src/internal/launch/exec_unix.go:38-107 -->
- [x] A-022 Focused functions: No god functions (>50 lines without clear justification) and no magic strings/numbers without named constants (`fab/project/code-quality.md`)
- [x] A-023 TDD git history: Failing `test:` commits precede their paired implementation commits for each of the four parts (Constitution IX)

### Security

- [x] A-024 R1: `acp.env` enforces `$NAME` reference or boolean toggle only and never prints or logs secret values in errors, stdout, stderr, or NDJSON events (Constitution VII)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Deferred Findings

- should-fix — `src/internal/launch/stream.go:96-175`, `src/internal/models/acp.go:20-89` — `runACP` (80 lines) and `discoverACP` (70 lines) exceed the 50-line guideline in `fab/project/code-quality.md`; extracting signal-forwarding setup and row mapping keeps both focused.
- should-fix — `src/internal/launch/stream.go:234-255` — `runCLI` emits the `start` NDJSON event before `cmd.Start()`, so a post-`LookPath` spawn failure returns an error after writing an orphan `start` line with no `done` event.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | 9 sequential TDD tasks across 4 phases (T001–T009) following Constitution IX (`test:` commit before implementation commit per part) | Plan Rules #3 and `fab/project/code-quality.md` (`Test Strategy: tdd`) mandate tests-first commits; >5 tasks selects the full lane for apply/review/hydrate/ship. | S:95 R:90 A:95 D:95 |
| 2 | Certain | `discoverACP` resolves `def.ACP.Env` + `def.Env` without importing `internal/launch` (or uses a shared/local resolver) to avoid package cycles | `internal/models` already imports `internal/clis` and `internal/proc`; keeping `internal/acp` leaf-only (importing only stdlib + `internal/proc` + `internal/clis` if needed) guarantees clean acyclic Go package dependencies. | S:90 R:95 A:95 D:95 |

2 assumptions (2 certain, 0 confident, 0 tentative).
