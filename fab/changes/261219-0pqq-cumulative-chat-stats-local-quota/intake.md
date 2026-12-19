# Intake: Cumulative Chat Stats & Local Non-Secret Quota

**Change**: 261219-0pqq-cumulative-chat-stats-local-quota
**Created**: 2026-12-19

## Origin

> Execute step G6 (Cumulative session totals & offline cost on gig chat stats (all 7 CLIs) + optional local non-secret quota: / gig quota) of the plan at /home/ubuntu/code/shllai/gig/fab/plans/sahil/26-12-19-gig-cli-facts-v2.md. Read the whole plan first (Decisions and Rules bind you), then implement only the G6 Brief.

One-shot invocation executing **Step G6** (the final implementation step in the G1 → G6 serial sequence) of `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md`. All decisions in § Decisions, § Reference: G6, § Rules, and § Open decisions bind this change. Live read-only verification was performed against all 7 installed CLIs (`claude 2.1.352`, `codex 0.179.0`, `pi 1.10.0`, `agy 1.6.1`, `copilot 1.0.129`, `opencode 2.5.1`, `kimi 2.10.1`) during intake without reading credentials or conversation text.

## Why

1. **Latest-turn-only stats leave callers blind to session spend and length.** `gig chat stats <cli>:<id>` currently reads only the last 2 MiB of a transcript and reports the latest turn's context-window occupancy (`used_tokens`, `capacity_tokens`, `output_tokens`, `tps`, `model`, `effort`, `observed_at`). Downstream tools (`hexokit` dashboards, `fab` summaries, operators) cannot see how many turns a session ran, total tokens consumed (input, output, cache read, cache write), session duration, or estimated USD cost without parsing 7 incompatible transcript schemas themselves.
2. **No unified local non-secret quota view.** Some CLIs already persist local non-secret rate-limit/quota snapshots on disk (verified live: Codex writes `payload.rate_limits` with `primary`/`secondary` window percentages, window lengths, and reset timestamps into its local rollout `token_count` events), and custom/user CLIs may offer local non-secret quota commands. Without a `quota:` definition fact and `gig quota [cli] [--json]`, callers must hardcode per-CLI paths or skip quota visibility altogether.
3. **Why this approach over alternatives.** Extending `gig chat stats` additively with a `session` sub-object keeps schema `1` 100% backward-compatible for `fab-kit` and `hexokit` while reusing the existing per-CLI reader dispatch in `src/internal/chats/`. Using a bounded line-streaming scan keeps memory O(single line) while strictly upholding Constitution X (only numeric, model, and timestamp fields are decoded; conversation text is never printed, copied, cached, or surfaced in errors). Keeping `quota:` strictly local and non-secret (Constitution VII, zero `net/http` / `crypto/tls`, never called on `who`/`start`/`run` per Constitution III) preserves gig's single-binary offline guarantees.

## What Changes

This change implements the three parts of the **G6 Brief** strictly test-first (Constitution IX: failing `test:` commits precede the implementation commits that make them pass).

### Part 1: Cumulative Session Stats & Offline Cost across All 7 CLIs (`src/internal/chats/`, `src/internal/render/`, `src/cmd/gig/chat.go`)

#### 1.1 Additive `SessionStats` Schema on `chats.Stats`

Preserve every existing field of `chats.Stats` (`chat`, `cli`, `id`, `model`, `effort`, `used_tokens`, `capacity_tokens`, `capacity_source`, `output_tokens`, `tps`, `observed_at`) unchanged in name, type, semantics, and nullability. Add an optional `session` sub-object:

```go
// SessionStats holds cumulative session-wide totals across all turns in a
// transcript. All fields are numeric/metadata only — never conversation text
// (Constitution X).
type SessionStats struct {
	Turns            int      `json:"turns"`
	InputTokens      int      `json:"input_tokens"`
	OutputTokens     int      `json:"output_tokens"`
	CacheReadTokens  int      `json:"cache_read_tokens"`
	CacheWriteTokens int      `json:"cache_write_tokens"`
	DurationMs       *int64   `json:"duration_ms"`
	EstimatedCostUSD *float64 `json:"estimated_cost_usd"`
	CostSource       *string  `json:"cost_source"`
}

type Stats struct {
	Chat           string        `json:"chat"`
	CLI            string        `json:"cli"`
	ID             string        `json:"id"`
	Model          *string       `json:"model"`
	Effort         *string       `json:"effort"`
	UsedTokens     int           `json:"used_tokens"`
	CapacityTokens *int          `json:"capacity_tokens"`
	CapacitySource *string       `json:"capacity_source"`
	OutputTokens   *int          `json:"output_tokens"`
	TPS            *float64      `json:"tps"`
	ObservedAt     string        `json:"observed_at"`
	Session        *SessionStats `json:"session,omitempty"`
}
```

Example JSON `result` from `gig chat stats claude:<id> --json`:

```json
{
  "chat": "claude:6f1c2a9e-0000-4000-8000-000000000001",
  "cli": "claude",
  "id": "6f1c2a9e-0000-4000-8000-000000000001",
  "model": "claude-opus-4-6",
  "effort": "high",
  "used_tokens": 41200,
  "capacity_tokens": 1000000,
  "capacity_source": "catalog",
  "output_tokens": 920,
  "tps": null,
  "observed_at": "2026-12-19T12:14:02Z",
  "session": {
    "turns": 14,
    "input_tokens": 182400,
    "output_tokens": 19320,
    "cache_read_tokens": 140000,
    "cache_write_tokens": 12000,
    "duration_ms": 842000,
    "estimated_cost_usd": 0.64,
    "cost_source": "family_table"
  }
}
```

- `cost_source` is `"transcript"` when every costed turn carried native transcript cost, `"family_table"` when estimated via the offline model-family pricing table, or `null` (with `estimated_cost_usd: null`) when cost cannot be determined.
- `estimated_cost_usd` is rounded to 4 decimal places (`math.Round(v*10000) / 10000`) when non-nil so small sessions do not collapse to `0`.
- `duration_ms` is `lastTS.Sub(firstTS).Milliseconds()` across all valid timestamps in the transcript when `lastTS.After(firstTS)`; otherwise, when summed per-turn durations (`durationMs`/`duration`) are positive, `int64(math.Round(sumDurationMs))`; otherwise `null`.
- Latest-turn invalidation semantics remain unchanged: if a chat has no assistant turn or was invalidated after its last turn (e.g. compaction boundary, model switch, rollback), `ReadStats` still returns `ErrNoMeasurement` (exit 1). Compactions earlier in the session reset latest-turn validity until the next turn, while `session` accumulates across **all** turns in the session (before and after compaction).

#### 1.2 Bounded Streaming Scan (Constitution X)

- Define `statsScanLimit = 128 << 20` (128 MiB) for full streaming scans and `statsMaxLineBytes = 16 << 20` (16 MiB) per-line guard, keeping `statsTailLimit = 2 << 20` (2 MiB) for oversized-file tail fallback.
- For regular JSONL chat files (`p.Kind != KindExport`):
  - Open with `openRegularFile(p.Path)` and `f.Stat()`.
  - If `info.Size() <= statsScanLimit`: stream line-by-line via `bufio.Reader` (`ReadBytes('\n')`, discarding any single line exceeding `statsMaxLineBytes` without unbounded allocation) feeding each trimmed non-empty line into the per-CLI streaming scanner, computing both latest-turn `measurement` and cumulative `*SessionStats` in one pass with O(single line) RAM.
  - If `info.Size() > statsScanLimit`: fall back to `readStatsTail(p.Path, statsTailLimit)` to compute only the latest-turn `measurement`, leaving `Session: nil` (omitted in JSON) rather than silently reporting partial cumulative sums.
- For OpenCode exports (`p.Kind == KindExport`): the export file is already bounded to 32 MiB by `export.go`; `parseOpencodeStats` parses the document and computes both latest-turn `measurement` and `*SessionStats` in a single forward pass over `doc.Messages`.
- Every JSON struct decodes **only** numeric token/cost/duration fields, model/effort identifiers, record types, and timestamps — never conversation text, prompts, or tool outputs.

#### 1.3 Per-CLI Cumulative Accumulation Rules (All 7 Shipped CLIs + Legacy `gemini`)

| CLI / Reader | Turns counted | Token sums (`in`, `out`, `cache_read`, `cache_write`) | Native transcript cost (`cost_source: "transcript"`) | Duration fallback |
|---|---|---|---|---|
| `claude` | Non-sidechain `assistant` records with `message.usage` and positive token sum | `input_tokens`, `output_tokens`, `cache_read_input_tokens`, `cache_creation_input_tokens` | Record `costUSD` (if `> 0`) or `type: "result"` `total_cost_usd` (if `> 0`) | Sum of `system` `durationMs` |
| `codex` | Accepted (non-replay) `event_msg` `token_count` with `info.last_token_usage.total_tokens > 0` | Sum of `last_token_usage`: `input_tokens` (if 0 while `total_tokens > 0`, fallback `max(total_tokens - out - cached - cache_write, 0)`), `output_tokens + reasoning_output_tokens`, `cached_input_tokens`, `cache_write_input_tokens` | None (uses `family_table` with active `turn_context` `model`) | — |
| `pi` | `type: "message"`, `role: "assistant"` with `usage` and positive token sum | `input`, `output` (reasoning sits inside `output`), `cacheRead`, `cacheWrite` | `usage.cost.total` (else `usage.cost.totalFromProvider`) when `> 0` *(verified live on `pi 1.10.0`)* | Sum of `message.durationMs` |
| `agy` (`parseGoogleStats`) | `type: "PLANNER_RESPONSE"` with positive token sum | `input_tokens`, `output_tokens`, `cache_read_tokens`, optional `cache_write_tokens` | None (uses `family_table` on `splitAgyModelEffort(model)`) | — |
| `gemini` (`parseGoogleStats`, user-defined compat) | `type: "gemini"` with `tokens` and positive sum | `tokens.input`, `tokens.output + tokens.thoughts`, `tokens.cached`, `0` | None (uses `family_table` on `model`) | — |
| `copilot` | `type: "session.usage_record"` with `data.usage` and positive `inputTokens + outputTokens` | `inputTokens`, `outputTokens + reasoningTokens`, optional `cacheReadTokens`, optional `cacheWriteTokens` | Optional `usage.cost` when `> 0` | Sum of `usage.duration` (ms) |
| `opencode` (`statsExport`) | Assistant messages (`type == "assistant" || role == "assistant"`) with `tokens` and positive sum | `tokens.input`, `tokens.output + tokens.reasoning`, `tokens.cache.read`, `tokens.cache.write` | Optional message `cost` when `> 0` | Sum of `completed - created` (ms) |
| `kimi` | Turn-scope `type: "usage.record"` (`usageScope == "" || usageScope == "turn"`) with positive sum | `inputOther`, `output`, `inputCacheRead`, `inputCacheCreation` | None (uses `family_table` on `model`) | — |

*(Live verification note: inspected key shapes on real local files for `claude 2.1.352`, `codex 0.179.0`, `pi 1.10.0`, `agy 1.6.1`, and `kimi 2.10.1` — confirmed `codex` `last_token_usage`/`total_token_usage` include `input_tokens`, `cached_input_tokens`, `cache_write_input_tokens`, `output_tokens`, `reasoning_output_tokens`, `total_tokens`, and `pi` `message.usage.cost` carries `{input, output, cacheRead, cacheWrite, total, totalFromProvider}`.)*

#### 1.4 Offline Model-Family Pricing Table (`src/internal/chats/pricing.go`)

- Pure offline USD-per-1M-tokens lookup `{Input, Output, CacheRead, CacheWrite}` with zero network imports.
- Normalizes model ID via `path.Base(strings.ToLower(model))`, stripping any `#<variant>` suffix and any agy `-<effort>` suffix before matching:
  - `claude-opus-4-5`, `claude-opus-4-6` (and newer `claude-opus-4-[5-9]`, `claude-opus-[5-9]*`, `claude-fable-*`, `claude-mythos-*`): `$5.00` in / `$25.00` out / `$0.50` cache read / `$6.25` cache write
  - `claude-opus-*` (earlier Opus): `$15.00` in / `$75.00` out / `$1.50` cache read / `$18.75` cache write
  - `claude-sonnet-*`: `$3.00` in / `$15.00` out / `$0.30` cache read / `$3.75` cache write
  - `claude-haiku-*`: `$1.00` in / `$5.00` out / `$0.10` cache read / `$1.25` cache write
  - `gpt-*` nano/luna variants (`contains("-nano")` or `contains("-luna")`): `$0.25` in / `$2.00` out / `$0.025` cache read / `$0.25` cache write
  - `gpt-*` mini variants (`contains("-mini")`): `$0.50` in / `$4.00` out / `$0.05` cache read / `$0.50` cache write
  - `gpt-*` standard (including `gpt-5*`, `gpt-6*`, `-sol`, `-astra`, `-codex`): `$2.50` in / `$10.00` out / `$0.25` cache read / `$2.50` cache write
  - `gemini-*` flash variants (`contains("-flash")`): `$0.15` in / `$0.60` out / `$0.0375` cache read / `$0.15` cache write
  - `gemini-*` pro/carbon/argon/neon/standard: `$1.25` in / `$10.00` out / `$0.3125` cache read / `$1.25` cache write
  - `kimi-*`: `$0.60` in / `$2.50` out / `$0.15` cache read / `$0.60` cache write
- Per-turn cost aggregation rule:
  - If a turn carries a positive native transcript cost, use it and mark turn as transcript-priced.
  - Otherwise look up the turn's model (or last known model if blank on a turn) in `familyPrice(model)`; if found, compute `(in*r.Input + out*r.Output + cacheRead*r.CacheRead + cacheWrite*r.CacheWrite) / 1e6` and mark turn as table-priced.
  - If any turn cannot be priced (unknown model and no transcript cost), set `EstimatedCostUSD = nil` and `CostSource = nil` so gig never returns an understated partial cost.
  - If all turns were priced exclusively from transcript costs, `CostSource = "transcript"`; if any turn used the family table, `CostSource = "family_table"`.

#### 1.5 Human Output for `gig chat stats` (`src/internal/render/render.go`)

- Keep line 1 identical to today's format:
  `pi:<id>  87379/1000000 (8.7%)  out=758  model=google-vertex/gemini-4-argon  effort=high  2026-12-12T05:07:46Z`
- When `s.Session != nil`, append a newline and a second summary line:
  `session  turns=14  in=182400  out=19320  cache_read=140000  cache_write=12000  duration=14m2s  cost=$0.64`
  - Omit `cache_read=` when 0, `cache_write=` when 0, `duration=` when `DurationMs == nil`, and `cost=` when `EstimatedCostUSD == nil`.
  - Format duration concisely (`<1s` → `<N>ms`, else rounded to whole seconds e.g. `12s`, `14m2s`, `1h5m3s`).
  - Format cost as `$%.2f` when `>= 0.01` or `== 0`, and `$%.4f` when `0 < cost < 0.01`.
- Update `gig chat stats --help` description in `src/cmd/gig/chat.go` to describe both latest-turn occupancy and cumulative session totals.

---

### Part 2: Optional Local Non-Secret `quota:` Fact & `gig quota [cli] [--json]`

#### 2.1 `quota:` Definition Key (`src/internal/clis/`)

Add optional `Quota` to `clis.Definition`, `raw`, `Full`, and `YAMLView` (omitted from compact `Summary` / `gig clis --json`, shown in `gig clis show` and `gig clis --json --full`):

```go
// Built-in local non-secret quota readers.
const QuotaReaderCodex = "codex"

// QuotaReaders lists the closed built-in quota reader vocabulary.
var QuotaReaders = []string{QuotaReaderCodex}

// Quota says how a CLI's local non-secret quota is read: by a built-in reader
// (Reader) or by running a local command (Argv). Exactly one is set.
type Quota struct {
	Reader string   `yaml:"reader,omitempty" json:"reader,omitempty"`
	Argv   []string `yaml:"argv,omitempty" json:"argv,omitempty"`
}
```

- **Strict YAML validation (`checkQuota` in `src/internal/clis/raw.go`)**:
  - When `quota:` is non-nil, require **exactly one** of `reader` or `argv` (setting both or neither is a validation error).
  - `reader` must be in `QuotaReaders` (`codex`).
  - `argv` must be non-empty, contain no empty elements, and contain no `{…}` placeholders (matching `discover.argv` / `auth.check.argv`).
- **`extends` semantics (`src/internal/clis/flatten.go`)**: replaced whole (child `quota:` replaces parent `quota:`).
- **Shipped CLI YAML updates (`src/internal/clis/shipped/`)**:
  - **`codex.yaml`**: add `quota: { reader: codex }`. Verified live against `codex-cli 0.179.0`: local rollout files under `${CODEX_HOME:-~/.codex}/sessions/*/*/*/rollout-*.jsonl` record `payload.rate_limits` (`primary`/`secondary` windows with `used_percent`, `window_minutes`, `resets_at` epoch seconds, plus `plan_type` and `credits`) on `event_msg` `token_count` records — 100% local and non-secret.
  - **`claude.yaml`, `pi.yaml`, `agy.yaml`, `copilot.yaml`, `opencode.yaml`, `kimi.yaml`**: leave `quota:` unset. Live verification confirmed none of these 6 expose a verifiable local non-secret quota source (`agy usage --json` returned `Error: no quota summary is available for this account` with no verifiable success schema; `opencode stats --json` reports local spend/token totals rather than quota windows; `claude`, `pi`, `copilot`, `kimi` have no local non-secret quota file or subcommand).

#### 2.2 Package `src/internal/quota/`

Create `src/internal/quota/` (no `net/http`, no `crypto/tls`, no credential reads, never imported by `resolve` / `who` / `start` / `run`):

```go
// Window describes one rate-limit or quota window.
type Window struct {
	Name          string   `json:"name"`
	UsedPercent   *float64 `json:"used_percent,omitempty"`
	WindowMinutes *int     `json:"window_minutes,omitempty"`
	ResetAt       string   `json:"reset_at,omitempty"`
}

// Result is one CLI's local non-secret quota snapshot.
type Result struct {
	CLI       string   `json:"cli"`
	Available bool     `json:"available"`
	Windows   []Window `json:"windows"`
	ResetAt   string   `json:"reset_at,omitempty"`
	Note      string   `json:"note,omitempty"`
}
```

- `Windows` is always initialized to `[]Window{}` (never `nil` in JSON).
- `CheckAll(ctx, defs, installed)` evaluates each definition (concurrently or in order, returning rows in `defs` order) and `CheckOne(ctx, def, installed)` handles one definition:
  1. If `def.Quota == nil`: return `Result{CLI: def.Name, Available: false, Windows: []Window{}, Note: "no local non-secret quota source"}`.
  2. If `def.Quota.Reader == clis.QuotaReaderCodex` (`src/internal/quota/codex.go`):
     - Resolve Codex root (`$CODEX_HOME` if non-empty, else `$HOME/.codex`).
     - Scan `<root>/sessions/*/*/*/rollout-*.jsonl` for regular files (using `O_RDONLY|O_NONBLOCK` + `f.Stat()` regular-file check, never touching `auth.json`), sort newest first by mtime, and inspect up to the 5 newest files' last 2 MiB (`tail`) for the latest `event_msg` `token_count` carrying non-nil `payload.rate_limits` with at least one window (`primary` or `secondary`).
     - Convert `primary` and (when present) `secondary` into `Window` rows (`used_percent` rounded to 1 decimal, `window_minutes`, `reset_at` from Unix epoch seconds formatted as RFC 3339 UTC when `> 0`).
     - Set top-level `ResetAt` to the earliest non-empty window `ResetAt`.
     - Set `Note` from non-secret `plan_type` if present (e.g. `plan: pro`), never leaking any balance/credential strings.
     - If no snapshot is found, return `Available: false, Windows: []Window{}, Note: "no local rate-limit snapshot found"`.
  3. If `len(def.Quota.Argv) > 0` (`src/internal/quota/argv.go`):
     - If `installed != nil && !installed(def)`: return `Available: false, Windows: []Window{}, Note: "not installed"`.
     - Run `def.Quota.Argv` directly (no shell), process-group isolated via `proc.Isolate(cmd)`, 3 s timeout (`CheckTimeout = 3 * time.Second`), stdout bounded to 1 MiB, stderr discarded (`io.Discard`).
     - Unmarshal stdout strictly into `{Windows []Window, ResetAt string, Note string}` (only non-empty `Name` windows kept; derive top-level `ResetAt` from earliest window if unset).
     - On non-zero exit, missing executable, timeout, or invalid JSON: fail open with `Available: false, Windows: []Window{}, Note: "<concise error>"` without echoing raw stdout/stderr.

#### 2.3 Command `gig quota [cli] [--json]` (`src/cmd/gig/quota.go`, `src/cmd/gig/main.go`, `src/internal/render/render.go`)

- Add `quotaCmd()` registered on root in `src/cmd/gig/main.go`:
  - `Use: "quota [cli]"`
  - `Args: usageArgs(cobra.MaximumNArgs(1))`
  - `ValidArgsFunction: firstArgCompletion(completeCLIs)`
  - `--json` flag printing a schema-1 envelope `{schema: 1, result: [...], warnings: [...]}` (omitting top-level `sources`).
  - Without `[cli]`: checks all definitions in `defs.List()` order.
  - With `[cli]`: looks up the named CLI (exit 1 with near-miss suggestion on unknown CLI, matching `gig auth status [cli]`).
  - Never invoked on `who`, `start`, or `run` (Constitution III) and never triggers telemetry (Constitution § Usage Telemetry).
- Add `render.Quota(rows []quota.Result) string` in `src/internal/render/render.go` rendering aligned columns `CLI`, `AVAILABLE`, `WINDOWS`, `RESET`, `NOTE`:
  - `AVAILABLE`: `yes` or `no`
  - `WINDOWS`: comma-separated `<name> <pct>% (<window>)` (e.g. `primary 12.5% (7d), secondary 4.0% (5h)`), or `-` when empty
  - `RESET`: `row.ResetAt` or `-`
  - `NOTE`: escaped `row.Note` or `-`
- Update root `Long` description in `src/cmd/gig/main.go` to mention `quota` alongside `auth`.

---

### Part 3: Documentation, Support Matrix & PR Evidence Demo

1. **`docs/specs/cli-support.md`**:
   - Flip Axis 16 (`Cumulative Stats & Local Quota`) from `Planned *(G6)*` to `Shipped`.
   - Replace every `planned` cell in the `Cumulative Stats (G6)` column (renamed `Cumulative Stats & Quota (G6)`) across all 7 CLIs:
     - `codex`: `✓` (cumulative stats + family cost; quota: ✓ local `rate_limits`)
     - `pi`: `✓` (cumulative stats + transcript cost; quota: —)
     - `opencode`: `✓` (cumulative stats + transcript/family cost; quota: —)
     - `claude`, `agy`, `copilot`, `kimi`: `✓` (cumulative stats + family cost; quota: —)
2. **`docs/site/clis.md`**:
   - Add a section documenting cumulative `gig chat stats` session totals & offline cost and local non-secret `quota:` / `gig quota`.
3. **`docs/site/skill.md`** + `just sync-skill`:
   - Document `gig chat stats` cumulative `session` totals and `gig quota [cli] [--json]` in `docs/site/skill.md`, and run `just sync-skill` to update embedded `src/cmd/gig/skill.md`.
4. **`docs/demos/chat-stats-quota.demo`**:
   - Add a committed demo script (isolated temp `HOME`, synthetic multi-turn transcripts + synthetic Codex rollout `rate_limits`, zero real user files or secrets) demonstrating `gig chat stats`, `gig chat stats --json`, `gig quota`, `gig quota --json`, and `gig clis show codex`. Generate Before/After evidence via `just demo chat-stats-quota --before`.
5. **Existing test & invariant checks**:
   - Update `TestChatStats_HumanLine` in `src/cmd/gig/chat_stats_test.go` to assert both line 1 (unchanged) and line 2 (`session  turns=...`).
   - Verify the existing `net/http` / `crypto/tls` binary-link test continues to pass.
   - Verify `TestSkillSynced` passes after `just sync-skill`.

## Affected Memory

- `resolution/chats`: (modify) Document bounded streaming stats scan, additive `session` cumulative fields (`turns`, `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens`, `duration_ms`, `estimated_cost_usd`, `cost_source`), per-CLI cumulative accumulation rules, and offline model-family pricing table.
- `resolution/agent-cli-definitions`: (modify) Document the optional `quota: { reader | argv }` definition key, validation rules, `extends` replace-whole behavior, and shipped `codex` wiring.
- `resolution/quota`: (new) Document `src/internal/quota`: strictly local non-secret quota readers (`codex` rollout `rate_limits`, bounded `argv` command), fail-open behavior, and Principle III/VII boundaries.
- `cli/commands`: (modify) Document `gig quota [cli] [--json]` and the cumulative `session` summary line on `gig chat stats`.
- `cli/json-envelope`: (modify) Document the additive `session` sub-object on `gig chat stats --json`, `quota` on `gig clis show --json` / `gig clis --json --full`, and the `gig quota --json` envelope.

## Impact

- **Packages modified**: `src/internal/chats/` (`stats.go`, `stats_claude.go`, `stats_codex.go`, `stats_pi.go`, `stats_gemini.go`, `stats_copilot.go`, `stats_opencode.go`, `stats_kimi.go`, new `pricing.go`, `stats_test.go`), `src/internal/clis/` (`definition.go`, `raw.go`, `flatten.go`, `shipped/codex.yaml`, new `quota_test.go`), `src/internal/render/` (`render.go`, `render_test.go`), `src/cmd/gig/` (`main.go`, `chat.go`, new `quota.go`, `chat_stats_test.go`, new `quota_test.go`, `skill.md`).
- **New package**: `src/internal/quota/` (`quota.go`, `codex.go`, `argv.go`, `quota_test.go`).
- **Docs & demos**: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, `docs/demos/chat-stats-quota.demo`, `fab/project/context.md`.
- **No external dependencies added**; zero `net/http` or `crypto/tls` imports; zero changes outside `gig` (no edits to `fab-kit`, `hexokit`, or `shll-cli`).
- **Backward compatibility**: Schema stays `1`; all existing `gig chat stats --json` fields are untouched; `who`, `start`, and `run` remain completely untouched on the resolve path.

## Open Questions

None — all design choices are governed by `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md` (§ Decisions, § Reference: G6, § Open decisions) and verified live against the 7 installed CLIs.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Keep all 11 existing `chats.Stats` JSON fields unchanged and add `session` as an optional additive sub-object under schema `1` | Explicitly required by plan § Decisions ("JSON compatibility") and § Reference: G6 | S:95 R:90 A:95 D:95 |
| 2 | Certain | Stream JSONL transcripts line-by-line up to `128 MiB` (`16 MiB` per-line guard) to compute latest-turn + cumulative totals in one O(line) pass, falling back to the `2 MiB` tail (`session: null/omitted`) for files > `128 MiB` | Satisfies plan § Reference: G6 ("bounded full-file / streaming scan — never loading unbounded gigabytes into RAM") and preserves `TestChatStats_OnlyTheTailIsRead` behavior without silent undercounting | S:80 R:85 A:85 D:80 |
| 3 | Confident | Render human `gig chat stats` with line 1 unchanged and an appended second `session  turns=...` summary line when `Session != nil` | Plan specifies "summary line in human output"; keeping line 1 intact preserves readability while surfacing cumulative totals cleanly | S:75 R:90 A:75 D:70 |
| 4 | Certain | Use native transcript cost (`cost_source: "transcript"`) when recorded (`pi` `usage.cost.total`, `opencode` `cost`, `claude` `costUSD`/`total_cost_usd`, `copilot` `usage.cost`), else offline family table (`cost_source: "family_table"`), else `null` when any turn's model is unknown | Verified live on `pi 1.10.0` (`usage.cost.total`); explicitly matches plan § Reference: G6 (`transcript` or `family_table`, nullable when unknown) | S:85 R:85 A:85 D:80 |
| 5 | Certain | Wire `quota: { reader: codex }` on shipped `codex.yaml` (reading local rollout `payload.rate_limits`) and leave `quota:` unset on the other 6 shipped CLIs | Live verification across all 7 installed CLIs confirmed Codex rollouts carry non-secret `rate_limits`; `agy usage --json` returned no quota summary; `opencode stats --json` is local usage totals; matches plan § Open decisions standing default | S:90 R:85 A:90 D:85 |
| 6 | Certain | Support `quota: { argv: [...] }` in `Definition` (3 s bounded timeout, process-group isolated, stderr discarded, fail-open to `available: false`) parsing canonical `{windows, reset_at?, note?}` JSON | Mirrors `discover:` (`reader` or `argv`) as specified in plan § Reference: G6 and respects Constitution III & VII | S:80 R:85 A:85 D:75 |
| 7 | Confident | Use approximate offline USD/MTok family rates in `src/internal/chats/pricing.go` for Claude (Opus/Sonnet/Haiku), GPT (standard/mini/nano), Gemini (pro/flash), and Kimi families | Isolated data table easily tuned later; explicitly labeled `estimated_cost_usd` with `cost_source: "family_table"` | S:65 R:95 A:70 D:65 |
| 8 | Confident | Derive `session.duration_ms` from earliest-to-latest valid transcript timestamps (`lastTS - firstTS`), falling back to summed per-turn durations (`durationMs`/`duration`) when only a single timestamp exists | Accurate wall-clock duration for multi-turn sessions while still reporting timing on single-turn transcripts that carry per-turn duration | S:70 R:90 A:75 D:70 |

8 assumptions (5 certain, 3 confident, 0 tentative, 0 unresolved).
