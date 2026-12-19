# Plan: Cumulative Chat Stats & Local Non-Secret Quota

**Change**: 261219-0pqq-cumulative-chat-stats-local-quota
**Intake**: `intake.md`

## Requirements

### Resolution: Cumulative Chat Statistics

#### R1: Additive `SessionStats` Schema on `chats.Stats`
`chats.Stats` SHALL preserve all 11 existing JSON fields (`chat`, `cli`, `id`, `model`, `effort`, `used_tokens`, `capacity_tokens`, `capacity_source`, `output_tokens`, `tps`, `observed_at`) unchanged and SHALL add an optional `session` sub-object (`*SessionStats`, JSON tag `session,omitempty`) holding `turns`, `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens`, `duration_ms` (`*int64`), `estimated_cost_usd` (`*float64`), and `cost_source` (`*string`). Existing invalidation semantics for latest-turn `measurement` MUST remain unchanged (`ErrNoMeasurement` / exit 1 when no valid current-window measurement exists).

- **GIVEN** a multi-turn transcript for any of the 7 shipped CLIs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`)
- **WHEN** `gig chat stats <cli>:<id> --json` runs
- **THEN** stdout prints a schema-1 envelope whose `result` keeps all 11 latest-turn fields unchanged and includes `result.session` with cumulative token totals, turn count, duration, and cost fields
- **AND** a transcript invalidated after its last turn (e.g., trailing Claude `compact_boundary` or Codex `context_compacted`) still exits 1 with `ErrNoMeasurement`

#### R2: Bounded Streaming Scan Without Leaking Conversation Text
`chats.ReadStats` SHALL scan regular JSONL transcripts up to `128 MiB` line-by-line with a `16 MiB` per-line guard in a single pass computing both latest-turn `measurement` and cumulative `SessionStats`, without loading the whole file into memory. For files exceeding `128 MiB`, `ReadStats` SHALL fall back to the `2 MiB` tail reader and omit `session` (`Session: nil`). OpenCode exports (`KindExport`, already bounded to `32 MiB`) SHALL compute both latest-turn and cumulative stats in one forward pass. Parsers MUST decode only numeric token/cost/duration fields, model/effort identifiers, record types, and timestamps — conversation text MUST NEVER appear in stdout, stderr, or errors (Constitution X).

- **GIVEN** a multi-turn JSONL transcript larger than `2 MiB` and at most `128 MiB` containing secret sentinel text in message content
- **WHEN** `gig chat stats <cli>:<id> --json` runs
- **THEN** all turns across the full file are accumulated in `result.session`, the latest turn is reported in top-level fields, and the sentinel text never appears on stdout or stderr

#### R3: Per-CLI Cumulative Accumulation Across All 7 Shipped CLIs (+ Legacy `gemini`)
Each CLI stats parser (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`, plus user-defined `gemini`) SHALL accumulate turns, `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens`, timestamps (`firstTS`/`lastTS` plus per-turn duration fallbacks), and per-turn costs across all turns in the session (including turns prior to an earlier compaction when a valid post-compaction turn exists). Codex replayed `token_count` events (whose `total_token_usage.total_tokens` did not advance), Claude sidechain (`isSidechain: true`) records, and Kimi non-turn `usageScope` records MUST NOT be double-counted.

- **GIVEN** synthetic multi-turn transcripts for each of `claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi` (including a Claude earlier compaction + sidechain, and a Codex replayed `token_count`)
- **WHEN** `chats.ReadStats` parses each transcript
- **THEN** `session.turns`, `session.input_tokens`, `session.output_tokens`, `session.cache_read_tokens`, `session.cache_write_tokens`, and `session.duration_ms` equal the exact cumulative totals across valid main-chain turns

#### R4: Native Transcript Cost & Offline Model-Family Pricing Table
`src/internal/chats/pricing.go` SHALL provide a pure offline USD-per-1M-tokens lookup table for Claude (Opus 4.5+/earlier Opus/Sonnet/Haiku), GPT (standard/mini/nano-luna), Gemini (pro-carbon-argon-neon/flash), and Kimi model families with zero network imports. When all turns carry positive native transcript cost (`pi` `usage.cost.total`/`totalFromProvider`, `opencode` `cost`, `claude` `costUSD`/`total_cost_usd`, `copilot` `usage.cost`), `cost_source` SHALL be `"transcript"`. Otherwise, when every turn can be priced via transcript cost or the offline family table, `cost_source` SHALL be `"family_table"` and `estimated_cost_usd` SHALL be rounded to 4 decimal places. When any turn has an unknown model and no native transcript cost, both `estimated_cost_usd` and `cost_source` SHALL be `null`.

- **GIVEN** a `pi` multi-turn transcript carrying `usage.cost.total` on each turn, a `claude` transcript using `claude-sonnet-4-6` without native cost, and a `claude` transcript using `"mystery-model"`
- **WHEN** `chats.ReadStats` runs on each
- **THEN** `pi` reports `cost_source: "transcript"` with the summed native cost, `claude-sonnet-4-6` reports `cost_source: "family_table"` with the computed USD estimate, and `"mystery-model"` reports `estimated_cost_usd: null` and `cost_source: null`

#### R5: Human Output Summary Line for `gig chat stats`
`render.ChatStats` SHALL keep line 1 byte-identical to its existing format and, when `s.Session != nil`, append a second line `session  turns=<N>  in=<N>  out=<N>[  cache_read=<N>][  cache_write=<N>][  duration=<fmt>][  cost=$<fmt>]` omitting zero cache fields and nil duration/cost fields.

- **GIVEN** a `chats.Stats` with non-nil `Session` containing turns, tokens, cache counts, duration, and cost
- **WHEN** `gig chat stats <cli>:<id>` runs without `--json`
- **THEN** line 1 matches the existing latest-turn format and line 2 prints the compact `session  turns=...` summary

### Resolution: Definition `quota:` Fact & Local Non-Secret Quota Readers

#### R6: `quota:` Key on `clis.Definition`
`clis.Definition` SHALL support an optional `quota:` key (`{reader?: string, argv?: []string}`) decoded strictly, replaced whole through `extends`, surfaced on `gig clis show` and `gig clis --json --full`, and omitted from compact `gig clis --json`. Validation MUST require exactly one of `reader` (from closed vocabulary `QuotaReaders = ["codex"]`) or `argv` (non-empty, no empty elements, no `{…}` placeholders). Shipped `src/internal/clis/shipped/codex.yaml` SHALL set `quota: { reader: codex }`; the other 6 shipped YAMLs SHALL omit `quota:`.

- **GIVEN** valid `quota: { reader: codex }` and `quota: { argv: ["tool", "quota"] }` definitions, plus invalid definitions setting both `reader` and `argv`, an unknown reader, empty `argv`, or a `{model}` placeholder in `argv`
- **WHEN** `clis.Load` loads them
- **THEN** valid definitions load cleanly (with `extends` replacing `quota:` whole), and invalid definitions fail open with a warning naming the validation violation

#### R7: Strictly Local Non-Secret `src/internal/quota/` Readers
`src/internal/quota/` SHALL implement `CheckAll` and `CheckOne` returning `{cli, available, windows, reset_at?, note?}` (`windows` always a non-nil array `[]` when empty) without importing `net/http` or `crypto/tls`, without reading credential files, and without ever being called on `who`, `start`, or `run` (Constitution III & VII).
- `reader: codex` SHALL inspect up to the 5 newest regular rollout files under `${CODEX_HOME:-~/.codex}/sessions/*/*/*/rollout-*.jsonl` (last `2 MiB` tail via `O_RDONLY|O_NONBLOCK` + regular-file check) for the latest `event_msg` `token_count` carrying `payload.rate_limits`, mapping `primary`/`secondary` windows (`used_percent`, `window_minutes`, RFC 3339 UTC `reset_at`) and non-secret `plan_type` note; missing files or snapshots yield `available: false` with a concise note.
- `argv` reader SHALL skip un-installed CLIs (`available: false, note: "not installed"`), run the argv directly with no shell, process-group isolation (`proc.Isolate`), a `3s` timeout, `1 MiB` stdout cap, and `io.Discard` stderr, unmarshaling canonical `{windows, reset_at?, note?}` JSON and failing open to `available: false` on any command/parse error without echoing raw output.
- Definitions without `quota:` SHALL return `available: false, windows: [], note: "no local non-secret quota source"`.

- **GIVEN** a temp `HOME` containing a synthetic Codex rollout with `payload.rate_limits`, a user CLI with a fake `quota.argv` script emitting canonical JSON, and a shipped CLI with no `quota:`
- **WHEN** `quota.CheckAll` runs
- **THEN** `codex` returns `available: true` with `primary` window and RFC 3339 UTC `reset_at`, the custom CLI returns `available: true` with its parsed windows, and the CLI without `quota:` returns `available: false` with `windows: []`

### CLI: `gig quota` Command & Documentation

#### R8: `gig quota [cli] [--json]` Command
`gig` SHALL expose a top-level `quota [cli]` command (`src/cmd/gig/quota.go`, registered in `src/cmd/gig/main.go`) supporting `--json` (schema-1 envelope omitting top-level `sources`), optional single-CLI lookup (exit 1 with near-miss suggestion when unknown, matching `gig auth status`), CLI name shell completion, and aligned human table rendering (`CLI`, `AVAILABLE`, `WINDOWS`, `RESET`, `NOTE`) via `render.Quota`. `gig quota` MUST NOT record usage telemetry, and `gig who`/`start`/`run` MUST NEVER invoke quota readers.

- **GIVEN** a built `gig` binary under a temp `HOME` with synthetic Codex rollout `rate_limits`
- **WHEN** `gig quota`, `gig quota codex --json`, and `gig quota nope` run
- **THEN** `gig quota` prints the aligned table for all 7 CLIs (exit 0), `gig quota codex --json` returns a schema-1 envelope with `available: true` (exit 0), and `gig quota nope` exits 1 with a diagnostic on stderr

#### R9: Living Support Matrix, Site Docs, Skill Sync & PR Evidence Demo
`docs/specs/cli-support.md` SHALL mark Axis 16 `Shipped` and replace all `planned` cells in the G6 column across all 7 CLIs with verified `✓` notes. `docs/site/clis.md`, `docs/site/skill.md` (synced via `just sync-skill` to `src/cmd/gig/skill.md`), and `fab/project/context.md` SHALL document cumulative `gig chat stats` and `gig quota`. A committed `docs/demos/chat-stats-quota.demo` using only synthetic fixtures and a temporary `HOME` SHALL exercise `gig chat stats` and `gig quota` for PR evidence. The existing binary-link test (no `net/http`, no `crypto/tls`) and `TestSkillSynced` MUST pass.

- **GIVEN** the updated documentation, synced skill file, and `docs/demos/chat-stats-quota.demo`
- **WHEN** `just test` and `just demo chat-stats-quota --before` run
- **THEN** all unit, binary, link-check, and skill-sync tests pass and the demo produces clean Before/After transcripts with no secret leakage

### Design Decisions

#### Single-Pass Bounded Streaming Scan for Stats
**Decision**: Stream regular JSONL chat files up to `128 MiB` line-by-line (with a `16 MiB` per-line guard) through per-CLI streaming accumulators, falling back to the `2 MiB` tail (`session: nil`) only for files larger than `128 MiB`.
**Why**: Computing cumulative session totals requires scanning turns earlier than the last `2 MiB`, while Constitution X and memory safety forbid unbounded `io.ReadAll` on huge files; omitting `session` above `128 MiB` avoids silently reporting partial totals.
**Rejected**: Reading the entire file with `io.ReadAll` (unbounded RAM); computing cumulative totals from only the last `2 MiB` (silently undercounts long sessions).
*Introduced by*: 261219-0pqq-cumulative-chat-stats-local-quota

#### Local-Only Rollout Snapshot for Codex Quota
**Decision**: Ship `quota: { reader: codex }` reading `payload.rate_limits` from the tail of the newest local Codex rollout file, leaving `quota:` unset on the other 6 shipped CLIs while supporting `quota: { argv: [...] }` for custom/user CLIs.
**Why**: Verified live across all 7 installed CLIs — Codex is the only CLI that persists a non-secret rate-limit snapshot locally without reading OAuth tokens or calling provider HTTP APIs (Constitution VII & no-`net/http` rule).
**Rejected**: Calling provider quota APIs with OAuth tokens (violates Constitution VII and no-`net/http`); guessing an unverified JSON schema for `agy usage --json` (returned no quota summary on live check).
*Introduced by*: 261219-0pqq-cumulative-chat-stats-local-quota

## Tasks

### Phase 1: Part 1 — Cumulative Session Stats & Offline Cost (TDD)

- [x] T001 Write failing unit and binary tests (`test:` commit first per Constitution IX) for `SessionStats`, offline family pricing, streaming scan bounds, all 7 CLI multi-turn cumulative parsers + legacy `gemini`, secret-leak prevention, and 2-line human rendering in `src/internal/chats/stats_test.go`, `src/internal/render/render_test.go`, and `src/cmd/gig/chat_stats_test.go` <!-- R1, R2, R3, R4, R5 -->
- [x] T002 Implement `src/internal/chats/pricing.go` (offline USD/MTok model-family pricing table & per-turn cost aggregator) <!-- R4 -->
- [x] T003 Implement `SessionStats`, bounded streaming line scanner (`128 MiB` / `16 MiB` line guard / `2 MiB` tail fallback), and cumulative accumulation across `src/internal/chats/stats.go`, `stats_claude.go`, `stats_codex.go`, `stats_pi.go`, `stats_gemini.go`, `stats_copilot.go`, `stats_opencode.go`, and `stats_kimi.go` <!-- R1, R2, R3, R4 -->
- [x] T004 Update `render.ChatStats` in `src/internal/render/render.go` and help text in `src/cmd/gig/chat.go`, verify all Part 1 tests pass, and commit Part 1 implementation <!-- R1, R5 -->

### Phase 2: Part 2 — `quota:` Definition Key, `src/internal/quota/` & `gig quota` (TDD)

- [x] T005 Write failing tests (`test:` commit first per Constitution IX) for `quota:` YAML schema/validation/`extends`/`clis show` in `src/internal/clis/quota_test.go`, `src/internal/quota/quota_test.go` (Codex rollout `rate_limits` reader, `argv` reader timeout/fail-open/not-installed, unset CLI), `src/internal/render/render_test.go`, and `src/cmd/gig/quota_test.go` (human table, `--json`, single CLI, unknown CLI suggestion, no-resolve-path / no-telemetry / no-secret checks) <!-- R6, R7, R8 -->
- [x] T006 Add `Quota` type, validation (`checkQuota`), `extends` flattening, `Full`/`YAMLView` exposure in `src/internal/clis/definition.go`, `raw.go`, `flatten.go`, and add `quota: { reader: codex }` to `src/internal/clis/shipped/codex.yaml` <!-- R6 -->
- [x] T007 Implement `src/internal/quota/quota.go`, `src/internal/quota/codex.go`, and `src/internal/quota/argv.go` <!-- R7 -->
- [x] T008 Implement `render.Quota` in `src/internal/render/render.go`, `src/cmd/gig/quota.go`, and register `quotaCmd()` in `src/cmd/gig/main.go`; verify all Part 2 tests and the binary `net/http`/`crypto/tls` link test pass, and commit Part 2 implementation <!-- R8 -->

### Phase 3: Part 3 — Docs, Living Support Matrix, Skill Sync & Demo

- [x] T009 Update `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, run `just sync-skill` (`src/cmd/gig/skill.md`), update `fab/project/context.md`, add `docs/demos/chat-stats-quota.demo`, and verify `just test` passes cleanly <!-- R9 -->

## Execution Order

- T001 (failing `test:` commit) precedes T002 → T003 → T004 (Part 1 implementation commit).
- T005 (failing `test:` commit) precedes T006 → T007 → T008 (Part 2 implementation commit).
- T009 runs after Part 1 and Part 2 pass so docs, `skill.md`, and the demo match the exact built binary behavior.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `gig chat stats <cli>:<id> --json` preserves all 11 existing fields unchanged and includes additive `result.session` (`turns`, `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens`, `duration_ms`, `estimated_cost_usd`, `cost_source`)
- [x] A-002 R2: Regular JSONL transcripts up to `128 MiB` are scanned line-by-line in one pass without whole-file `io.ReadAll`, and files above `128 MiB` fall back to the `2 MiB` tail with `session` omitted
- [x] A-003 R3: All 7 shipped CLIs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`) plus legacy user-defined `gemini` accumulate accurate multi-turn session totals without double-counting replays, sidechains, or non-turn records
- [x] A-004 R4: Native transcript cost sets `cost_source: "transcript"`, offline family pricing sets `cost_source: "family_table"` rounded to 4 decimals, and unknown models yield `estimated_cost_usd: null` and `cost_source: null`
- [x] A-005 R5: Human `gig chat stats` prints line 1 unchanged and appends a compact `session  turns=...` second line when `Session != nil`
- [x] A-006 R6: `clis.Definition` strictly decodes and validates optional `quota: { reader | argv }`, replaces whole via `extends`, surfaces it in `gig clis show` and `gig clis --json --full`, and ships `quota: { reader: codex }` on `codex.yaml` only
- [x] A-007 R7: `src/internal/quota/` reads Codex rollout `payload.rate_limits` locally, runs `quota.argv` bounded to 3 s with process-group isolation and fail-open behavior, and returns `available: false` with `windows: []` for CLIs without `quota:`
- [x] A-008 R8: `gig quota [cli] [--json]` renders aligned human columns and schema-1 JSON envelopes (omitting top-level `sources`), handles unknown CLIs with exit 1 + suggestion, and never runs on `who`/`start`/`run`
- [x] A-009 R9: `docs/specs/cli-support.md` marks Axis 16 `Shipped` with all 7 G6 cells populated, `docs/site/clis.md`, `docs/site/skill.md` + `src/cmd/gig/skill.md` (`just sync-skill`), `fab/project/context.md`, and `docs/demos/chat-stats-quota.demo` are updated and consistent

### Behavioral Correctness

- [x] A-010 R1: Existing invalidation rules (`compact_boundary`, Codex `context_compacted`/model-switch/rollback, pi `compaction`/`model_change`) still return `ErrNoMeasurement` (exit 1) when no turn follows, while earlier compactions in a session still include pre-compaction turns in `session` totals
- [x] A-011 R6: Compact `gig clis --json` continues to omit `quota`, while `gig clis show codex --json` and `gig clis --json --full` include `quota: {"reader":"codex"}`

### Scenario Coverage

- [x] A-012 R3: Unit and binary tests cover synthetic multi-turn transcripts for all 7 shipped CLIs (plus legacy `gemini`), verifying both latest-turn fields and cumulative `session` totals
- [x] A-013 R7: Unit and binary tests cover Codex local rollout `rate_limits` (present, absent, multiple rollout files picking newest snapshot), fake `quota.argv` (valid JSON, non-zero exit, invalid JSON, timeout, not installed), and unconfigured CLIs

### Edge Cases & Error Handling

- [x] A-014 R2: Transcripts > `2 MiB` with line cuts and pathological lines do not fail or OOM; transcripts with malformed JSON lines skip them cleanly
- [x] A-015 R8: `gig quota` usage errors (extra args, unknown flag) exit 2 (with error envelope under `--json`), unknown CLI exits 1 with near-miss suggestion, and `quota` is reserved from role registration / shorthand

### Code Quality

- [x] A-016 Pattern consistency: New code in `internal/chats`, `internal/clis`, `internal/quota`, `internal/render`, and `cmd/gig` follows neighboring naming, error handling, and structure patterns
- [x] A-017 No unnecessary duplication: Existing helpers (`openRegularFile`, `proc.Isolate`, `suggest.Nearest`, `writeEnvelope`, `columns`, `EscapeCell`) are reused rather than duplicated
- [x] A-018 Focused functions & named constants: Functions stay concise (no god functions >50 lines without clear reason) and limits/keys use named constants per `fab/project/code-quality.md`
- [x] A-019 TDD commit order: Git history shows failing `test:` commits preceding implementation commits for both Part 1 and Part 2 (Constitution IX)

### Security

- [x] A-020 R2: Conversation text sentinels (`ZZCHATSECRETZZ`) never appear in stdout, stderr, or errors on success or failure of `gig chat stats` (Constitution X)
- [x] A-021 R7: `gig quota` never reads credential files (`auth.json`, `.credentials.json`), never echoes raw subprocess output on error, and the built binary links neither `net/http` nor `crypto/tls` (Constitution VII)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Deferred Findings

- should-fix — `src/internal/quota/codex.go:179-219` — `reuse-existing-utility`: `readRegularTail` and `forEachTailLine` mirror the unexported `readStatsTail` and `forEachLine` helpers in `src/internal/chats/stats.go:261-340`; consider extracting a small shared internal tail/line helper if a third package needs bounded JSONL tail scanning.
- should-fix — `src/internal/chats/stats_test.go` — Add a direct unit test for `streamJSONLLines` with lines exceeding the `bufio.Reader` 64 KiB buffer and exceeding `maxLine` to lock down the oversized-line drain branch directly.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Accumulate cumulative `session` totals across all turns in a session (including turns before an earlier compaction) while preserving exact latest-turn invalidation behavior | Compaction shrinks the active context window (`used_tokens`), not the tokens already spent in the session | S:85 R:90 A:90 D:85 |
| 2 | Confident | Bound `codex` quota rollout inspection to the 5 newest regular rollout files' last `2 MiB` tail | Handles the common case where the very newest session has not emitted a `token_count` yet without scanning hundreds of old rollouts | S:75 R:90 A:85 D:80 |
| 3 | Confident | When Codex `last_token_usage.input_tokens` is omitted (0) in minimal transcripts while `total_tokens > 0`, derive `input = max(total_tokens - out - cached - cache_write, 0)` | Keeps synthetic minimal fixtures and older rollout shapes accurate alongside full Codex 0.179.0 rollouts | S:75 R:90 A:85 D:80 |

3 assumptions (1 certain, 2 confident, 0 tentative).
