---
type: memory
description: "Locating, listing, measuring, exporting and importing agent CLI chats: reader roots and env overrides, layered id guards, bounded header reads, Claude live detection, Kimi/Codex/pi/Copilot layouts, chat ls dedupe, OpenCode export, cumulative chat stats and offline pricing, portable snapshot bundles, read-only manifest peeking, canonical transcript schema, 7 export readers, redaction, .tar.gz archives, .lineage.jsonl, Markdown render, pre-validation, and native/canonical/prompt import writers."
---
# Chats

**Domain**: resolution

## Overview

A chat is a conversation an agent CLI keeps. `src/internal/chats` locates one chat's path, lists recent chats and reports the latest turn's context use plus cumulative session totals (`gig chat stats`) passively without printing, copying or caching conversation content (Constitution X). For portability, explicit user-invoked commands (`gig chat export`, `gig chat export render`, `gig chat import`, `gig switch`) normalize transcripts into immutable snapshot bundles under gig's state home, render Markdown, atomically create new native session files, and compose transfer with target launch resolution (Constitution X & XI). A definition's `chat` block selects built-in locate, live, export and import readers or an export argv ([agent-cli-definitions](/resolution/agent-cli-definitions.md)); the commands are in [commands](/cli/commands.md) and their JSON in [json-envelope](/cli/json-envelope.md).

## Requirements

### Requirement: Chat reference and id guards
A chat reference SHALL be `<cli>:<id>`, split at the first colon; a missing colon or an empty side is a usage error. Every id SHALL pass these guards before any path or argv is built:

1. the hard code floor `^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$` — no leading dash, nothing path- or glob-bearing, at most 128 bytes;
2. the definition's `chat.id` RE2 grammar;
3. for a file reader, that reader's own ported guard (Claude and Gemini lowercase UUID, Codex, Copilot, agy and pi any-case UUID, Kimi a safe token).

`chats.CheckToken` applies the floor alone, before definitions load; `CheckID` applies the floor and `chat.id`; `CheckLocatorID` adds the reader guard. Resolution calls `CheckLocatorID`, so a widened user definition can narrow but never widen what the reader admits. A definition with no `chat` has no grammar to reject.

### Requirement: File readers
A built-in reader locates one id's file and, where the CLI's store is enumerable, scans candidate files. Each keeps its id guard in front of every path it builds and refuses a non-regular file: `openRegularFile` opens with `O_RDONLY|O_NONBLOCK` and checks the open descriptor, so a FIFO or a directory never blocks. A root honors the CLI's own home variable; a relative override resolves against the process working directory, so returned paths are absolute.

| Reader | Root | Locate | `ls` cwd |
|---|---|---|---|
| `claude` | `$CLAUDE_CONFIG_DIR` else `~/.claude` | `projects/*/<id>.jsonl`, first regular file | first record carrying `cwd` |
| `codex` | `$CODEX_HOME` else `~/.codex` | `sessions/*/*/*/rollout-*-<id>.jsonl` | `payload.cwd` of the first-line `session_meta` record |
| `copilot` | `$COPILOT_HOME` else `~/.copilot` | `session-state/<id>/events.jsonl`, a regular file | `cwd` line of the sibling `workspace.yaml`, else `data.context.cwd` of the `session.start` event |
| `gemini` | `~/.gemini` | `tmp/*/chats/session-*-<id[:8]>.jsonl`, confirmed by the full `sessionId` in the first record | null |
| `kimi` | `$KIMI_CODE_HOME` else `~/.kimi-code` | an index record's `sessionDir`, then the `agents/main/wire.jsonl` tree | the index record's `workDir` |
| `pi` | `$PI_CODING_AGENT_SESSION_DIR`, else `$PI_CODING_AGENT_DIR/sessions`, else `~/.pi/agent/sessions` | `<root>/*/<timestamp>_<id>.jsonl`, confirmed by the first line | `cwd` of the first-line `type: "session"` header |
| `agy` | `~/.gemini/antigravity-cli/brain` | `<lower id>/.system_generated/logs/transcript.jsonl` | null |

Claude's `--cwd` filter narrows the scan to `projects/<slug(cwd)>/`, where the slug replaces every byte outside `[A-Za-z0-9]` with `-`; the row's own `cwd` disambiguates a slug collision.

A header read parses only `sessionId`/`id`/`session_id` and `cwd` from at most the first 1 MiB; an unreadable file yields no row. Nothing else read is printed, logged or written.

#### Kimi index and tree
Kimi's `session_index.jsonl` holds `{sessionId, sessionDir, workDir}` records, read bounded to 1 MiB. A record's `sessionDir` counts only when it is clean and strictly under `<root>/sessions/`; a relative directory resolves against the process working directory before the containment check, so the two are compared in one coordinate system. The index is read first — its `sessionId` is authoritative and it carries `workDir` — then the `sessions/*/<id>/agents/main/wire.jsonl` tree, keyed by directory name. Both guards run on a known id or directory name before a path under it is built, and repeated paths are dropped. Locate tries each matching index record in turn, so a stale record whose directory is gone does not hide a later readable one.

#### Codex filename convention
A Codex rollout is `rollout-<timestamp>-<uuid>.jsonl` under `sessions/YYYY/MM/DD/`. The `rollout-` prefix and `.jsonl` extension are literal lowercase; the UUID is matched case-insensitively against the reference, but the guards apply to the UUID as spelled in the filename. Scan and locate share this one convention, so a filename spelling the definition excludes is skipped before it is stat'ed or opened.

#### Copilot session layout
A Copilot session is a directory `session-state/<uuid>/` holding `events.jsonl` (the transcript) and `workspace.yaml` (flat `key: value` text). The directory name is the id; it must be a UUID (any case) passing the floor, the reader's grammar and the definition's `chat.id` before any path under it is built, and a session without a regular `events.jsonl` is not a chat. The cwd read keeps only the `cwd:` line of `workspace.yaml` (bounded to 1 MiB) and falls back to the first `session.start` event's `context.cwd`; nothing else is kept. `live` is `null`.

#### pi session layout
A pi session is `<timestamp>_<id>.jsonl` in a directory named `--<cwd with separators replaced>--` under pi's default session store. That directory name is lossy, so the cwd is never decoded from it: it comes from the file's first line, a `{"type":"session","id":…,"cwd":…}` header, which is the only line read (bounded to 1 MiB). The id in the filename must be a UUID (any case) that passes the floor, the reader's grammar and the definition's `chat.id` before a path is built; the first `_` ends the timestamp. A file is the chat only when its header is a `type: "session"` record whose `id` equals the filename's id case-insensitively. A file whose first line is another record type, or whose header id differs from the filename, is not located and yields no `ls` row. `live` is `null`: pi keeps no per-process session file.

The reader scans exactly one level below the root (`<root>/*/*.jsonl`). That is pi's layout under the default store. When `PI_CODING_AGENT_SESSION_DIR` is set, pi writes its session files directly in that directory, with no `--<path>--` level, so the reader finds none of them there; `PI_CODING_AGENT_DIR` moves the default store and is followed correctly. pi's `--session-dir` flag and `settings.json` `sessionDir` are not read. A custom `--session-id` that is not a UUID is not a chat gig locates.

### Requirement: Claude live detection
For `chat.live: {reader: claude}`, each `<root>/sessions/*.json` SHALL be read boundedly for `pid` and `sessionId`. A chat is live when a file names it and the pid is alive: `kill(pid, 0)` succeeds or fails with `EPERM`. A file with a dead pid marks the chat not live; a chat with no session file is not live. Every row for a CLI without `chat.live` reports `live: null`.

### Requirement: OpenCode sanitized export
A CLI whose store has no per-chat file (`chat.locate: {export: argv}`) has its own export command write the chat into a private file, which gig returns as `kind: export`. gig substitutes `{id}` into the argv and runs it directly, with no shell, discarding stderr:

- The binary is looked up on `PATH`; a miss is exit 1 naming it.
- The exporter's whole budget is 15 s. An exporter that finishes inside it succeeds; at the deadline gig kills the exporter's process group and closes the read end at that same deadline, so no pipe drain outlives it.
- stdout is captured to a 32 MiB bound; over the bound is an error and no file is written. A non-zero exit or empty stdout is not found.

The destination is `<state home>/gig/chats/<cli>/`, where `<state home>` is an absolute `$XDG_STATE_HOME` else `~/.local/state`. Each component is created `0700`; an existing component must be a real directory owned by the current uid, otherwise the export is refused (a symlink or a foreign owner), and owner permissions are tightened to `0700`. Under an exclusive `flock` on `.lock` — opened `O_NOFOLLOW` and verified as an owned regular file before locking, because gig has no daemon to serialize from memory (Constitution I) — artifacts past the one-hour grace are pruned and the in-grace count is checked against a cap of 16. At the cap the export is refused rather than evicting a path already handed out. The data is written to a `CreateTemp` sibling (`.export-*`, `0600`) and atomically renamed onto `<id>.json`. A later export prunes artifacts past the hour.

### Requirement: Listing chats
`gig chat ls` SHALL scan every listable definition and return rows newest-first by file modification time. A chat reference (`cli:id`) yields one row however many sources name it — repeated Kimi index records, two paths to one wire file, two Codex rollouts with one session id — because candidates are deduplicated before the limit and the truncation notice count; the newest row wins. Both id guards apply to every emitted row. A missing root is zero rows; an unreadable file is skipped. Work is bounded: files are stat'ed and sorted, and header reads happen newest-first.

#### Scenario: Duplicate sources
- **GIVEN** a Kimi index naming one session twice and two Codex rollouts with one session id
- **WHEN** `gig chat ls --limit 1 --json` runs
- **THEN** each chat appears once and the repeats do not cause a truncation notice

### Requirement: Chat statistics
`chats.ReadStats(def, id, capacity)` SHALL locate a chat as `Locate` does and extract both the latest valid current-window measurement and cumulative session totals (`SessionStats`).

For regular JSONL chat files (`p.Kind != KindExport`):
- When `info.Size() <= statsScanLimit` (`128 MiB`), `ReadStats` streams line-by-line via `streamJSONLLines` (with a `16 MiB` per-line guard `statsMaxLineBytes`, discarding oversized lines without unbounded allocation) through a per-CLI `statsScanner`, computing both latest-turn `measurement` and cumulative `*SessionStats` in a single O(single line) pass.
- When `info.Size() > statsScanLimit`, `ReadStats` falls back to `readStatsTail` (the last `2 MiB`, dropping a partial first line when cut mid-line) to compute only the latest-turn `measurement` and leaves `Session: nil` (`session` omitted in JSON) rather than silently reporting partial cumulative sums.

For an exported chat (OpenCode, `p.Kind == KindExport`), `ReadStats` reads the already-bounded export file and computes both latest-turn `measurement` and `*SessionStats` in one forward pass (`parseOpencodeFullStats`).

Scanners are keyed by `chat.locate.reader` (or `export`), and each decodes only numeric token/cost/duration fields, model/effort identifiers, record types, and timestamps; malformed JSON lines are skipped and conversation text is never surfaced (Constitution X). A transcript with no valid measurement, or one invalidated since its last measurement, yields `ErrNoMeasurement` (exit 1). Earlier compactions reset latest-turn validity until the next valid turn, while `session` accumulates across all main-chain turns in the session (before and after compaction). The result is `{chat, cli, id, model, effort, used_tokens, capacity_tokens, capacity_source, output_tokens, tps, observed_at, session?}`; `used_tokens` is the latest request's window, never a session total, and `model`, `effort`, `capacity_tokens`, `capacity_source`, `output_tokens` and `tps` are null when unknown. `observed_at` is the record's UTC time; a transcript with no usable timestamp is dated by its file's modification time.

| CLI | Source record | `effort` | `used_tokens` | `output_tokens` | `tps` | Invalidated by |
|---|---|---|---|---|---|---|
| `claude` | latest non-sidechain `assistant` with `message.usage` | `effort`, else `perTurnEffort` | `input + cache_read + cache_creation + output` | `output` | null | a `summary` record or a `system`/`compact_boundary` record |
| `codex` | latest `event_msg` `token_count`; model and effort from the latest `turn_context` | `turn_context` `effort` | `last_token_usage.total_tokens` | `output_tokens + reasoning_output_tokens` | null | a `turn_context` model switch, an `event_msg` of `turn_started`, `task_started`, `context_compacted` or `thread_rolled_back`, or a `compacted` record, after the last `token_count` |
| `pi` | latest `message` with `role: assistant` and `usage` | `message.thinkingLevel`, else latest `thinking_level_change` `thinkingLevel` | `totalTokens`, else `input + cacheRead + cacheWrite + output` | `output` (pi's reasoning count sits inside it) | `output / (durationMs/1000)` when both are positive | a `compaction` or `model_change` record |
| `kimi` | latest turn-scope `usage.record` | `thinkingEffort` from the latest `profile.bind` | `inputOther + inputCacheRead + inputCacheCreation + output`, replaced by a later `token_counting.turn_recorded`/`measured` `tokens > 0` (which also takes its time) | `output` | `output` over the time since the latest `turn.prompt` or `tools.settled` | — |
| `copilot` | latest `session.usage_record` | null | `inputTokens + outputTokens` | `outputTokens + reasoningTokens` | `output` over `duration` less `timeToFirstTokenMs` when that is positive and shorter, else over `duration` | — |
| `agy` | latest `PLANNER_RESPONSE` | trailing `-<level>` (`none, low, medium, high, xhigh, max`) split from `model`, else null | `input_tokens + cache_read_tokens + cache_write_tokens + output_tokens` | `output_tokens` | null | — |
| `gemini` | latest `type: gemini` record with `tokens` | null | `tokens.total`, else `input + output + thoughts + tool` | `output + thoughts` | null | — |
| `opencode` | latest assistant message with `tokens` in the export | `#<variant>` split from the resolved model id, else message or session `variant` | `input + cache.read + cache.write + output + reasoning` | `output + reasoning` | `output` over first token (else creation) to completion | — |

`codex` capacity is the `token_count`'s `model_context_window` and `copilot` capacity is `maxPromptTokens`; both are used when positive. A codex `token_count` whose cumulative `total_token_usage.total_tokens` equals the accepted one is a replay: it neither refreshes `observed_at` nor revives an invalidated reading, and is not double-counted in `session`. A `usage.record` with a non-turn `usageScope`, a record with no counted tokens and a claude sidechain or `<synthetic>` model never become a measurement or cumulative turn (a synthetic model with real usage reads as no model). pi qualifies a bare model with its provider (`provider/model`); opencode uses `providerID/id`, and an `auto` model id reads as the session's own `info.model.id`, else no model. `tps` is set only from timing the transcript records, rounded to one decimal, and only for positive output and elapsed time.

Cumulative `SessionStats` (`{turns, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, duration_ms, estimated_cost_usd, cost_source}`) accumulates across valid main-chain turns per CLI:

| CLI / Reader | Token sums (`in`, `out`, `cache_read`, `cache_write`) | Native transcript cost | Duration fallback |
|---|---|---|---|
| `claude` | `input_tokens`, `output_tokens`, `cache_read_input_tokens`, `cache_creation_input_tokens` | `costUSD > 0`, else `type: "result"` `total_cost_usd > 0` | sum of `system` `durationMs` |
| `codex` | `last_token_usage.input_tokens` (if 0 while `total_tokens > 0`, fallback `max(total_tokens - out - cached - cache_write, 0)`), `output_tokens + reasoning_output_tokens`, `cached_input_tokens`, `cache_write_input_tokens` | — | — |
| `pi` | `input`, `output`, `cacheRead`, `cacheWrite` | `usage.cost.total`, else `usage.cost.totalFromProvider` (`> 0`) | sum of `message.durationMs` |
| `agy` | `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens` | — | — |
| `gemini` | `tokens.input`, `tokens.output + tokens.thoughts`, `tokens.cached`, `0` | — | — |
| `copilot` | `inputTokens`, `outputTokens + reasoningTokens`, `cacheReadTokens`, `cacheWriteTokens` | `usage.cost > 0` | sum of `usage.duration` |
| `opencode` | `tokens.input`, `tokens.output + tokens.reasoning`, `tokens.cache.read`, `tokens.cache.write` | message `cost > 0` | sum of `completed - created` |
| `kimi` | `inputOther`, `output`, `inputCacheRead`, `inputCacheCreation` | — | — |

`duration_ms` is `lastTS.Sub(firstTS).Milliseconds()` across all valid timestamps in the transcript when `lastTS.After(firstTS)`; otherwise `int64(math.Round(sumDurationMs))` when positive; otherwise `null`.

`src/internal/chats/pricing.go` provides a pure offline USD-per-1M-tokens lookup (`familyPrice`, zero network imports) normalizing `path.Base(strings.ToLower(model))` and stripping `#<variant>` and agy `-<effort>` suffixes across Claude (`claude-opus-4-5+`/`claude-fable-*`/`claude-mythos-*` $5/$25, earlier `claude-opus-*` $15/$75, `claude-sonnet-*` $3/$15, `claude-haiku-*` $1/$5), GPT (`-nano`/`-luna` $0.25/$2, `-mini` $0.50/$4, standard $2.50/$10), Gemini (`-flash` $0.15/$0.60, pro/carbon/argon/neon $1.25/$10), and Kimi ($0.60/$2.50) families. Each turn uses native transcript cost when positive, else `familyPrice` on the turn's model (or last known model when blank). If every turn carries native transcript cost (or Claude `result.total_cost_usd` supplies cost when assistant turns omit `costUSD`), `cost_source` is `"transcript"`; if any turn uses `familyPrice` and all turns resolve, `cost_source` is `"family_table"`; if any turn has an unknown model and no native cost, both `estimated_cost_usd` and `cost_source` are `null`. Non-null `estimated_cost_usd` is rounded to 4 decimal places.

The `capacity_source` field identifies a transcript measurement (`reported`), an exact model capacity (`catalog`), or a predecessor or line default (`inferred`). Capacity resolves in order: the transcript's own, then the `capacity` function the caller passes for the measured model, else null. The `gig chat stats` command passes the models package's `ContextWindowFor` ([model-discovery](/resolution/model-discovery.md)); `internal/chats` does not import the models package.

#### Scenario: Compaction after the last turn
- **GIVEN** a Claude chat whose last record is a `compact_boundary` after its newest assistant turn
- **WHEN** `gig chat stats claude:<id>` runs
- **THEN** it exits 1 with no output on stdout

#### Scenario: Multi-turn transcript spanning before the 2 MiB tail
- **GIVEN** a `3 MiB` Claude transcript with an early turn before the 2 MiB tail and a latest turn at the end
- **WHEN** `chats.ReadStats` runs
- **THEN** `UsedTokens` reflects the latest turn while `Session` accumulates both turns, wall-clock `duration_ms`, and offline `estimated_cost_usd` (`cost_source: "family_table"`)

### Requirement: Principle X and XI boundaries
Passive inspection commands (`gig chat path`, `gig chat ls`, `gig chat stats`) SHALL locate chats and MUST NOT print, copy or cache conversation text. A passive reader may read only enough of a chat file to confirm an id, the directory the chat belongs to, and the latest turn's token, model, effort and timing statistics; the one passive exception is OpenCode's sanitized export under `<state>/gig/chats/<cli>/` (pruned after an hour).

Explicit portability commands (`gig chat export`, `gig chat export render`, `gig chat import`) MAY read chat files, normalize turns, copy native files, render Markdown, store private (`0700`/`0600`) snapshot bundles under `<state>/gig/exports/`, and write requested `.tar.gz` archives or Markdown files. `gig chat import` MAY atomically create a **new** session file (with a freshly minted UUIDv4, never overwriting an existing file or editing CLI configuration) in a target CLI's session store. Conversation text MUST never appear in logs, diagnostics, error messages or telemetry (Constitution VII).

### Requirement: Snapshot export store, IDs, and bundle layout
`src/internal/chats` SHALL store immutable snapshot bundles under `${XDG_STATE_HOME:-$HOME/.local/state}/gig/exports/<id>/`, strictly separate from `<state>/gig/chats/<cli>/`. Directory components are created `0700` and files `0600`, verified via `os.Lstat` and uid checks (symlinks and foreign-owned directories are refused). Read-only operations (`ListBundles`, `LoadBundle`, `RemoveBundle`, `LookupParentExport`) inspect `<state>/gig/exports/` only if it already exists and MUST NOT create directories when absent.

Each snapshot ID matches `^[0-9]{6}-[0-9a-z]{6}$` (UTC `YYMMDD` plus 6 unbiased `crypto/rand` lowercase base36 characters), allocated exclusively under `.lock` `flock` with up to 64 collision retries and atomic staging directory rename. Each bundle contains:

- `manifest.yaml`: schema `1`, `id`, `exported_at` (UTC RFC3339), `origin: {cli, id, cwd?, host?, model?}`, optional `parent`, `turn_count`, `digest` (`sha256:<hex>` of `transcript.jsonl`), `redacted`, `has_native`, `has_summary`, `native_files`.
- `transcript.jsonl`: canonical provider-neutral JSONL turns `{seq, ts?, role, model?, parts}` where `role` is `user|assistant|system`, `seq` is 1-based, and `parts` holds `text`, plain unsigned `thinking`, `tool_use` (with full `input`), and `tool_result` (with full `output` and `is_error`).
- `native/`: raw source session file(s) copied unless `--no-native` is passed.
- `summary.md`: optional sidecar supplied explicitly via `--summary <file|->` (non-empty valid UTF-8, bounded to 1 MiB).

### Requirement: Opt-in redaction, portable archives, and fail-open lineage
- **Redaction (`--redact`)**: Raw content is preserved verbatim by default (`redacted: false`). When `--redact` is passed, common credential patterns (PEM private keys, AWS `AKIA`/`ASIA` keys, GitHub `ghp_`/`gho_`/`ghs_`/`ghu_`/`ghr_`/`github_pat_`, `sk-...`, `AIza...`, Bearer tokens, and `password`/`secret`/`api_key`/`token` assignments and JSON keys) are scrubbed to `[REDACTED]` across `transcript.jsonl`, `summary.md`, and `native/` while keeping JSON/JSONL valid, and `redacted: true` is recorded.
- **Portable `.tar.gz` (`--out`) and external import**: `PackArchive` writes a deterministic `.tar.gz` rooted at `<id>/` (`0700`/`0600`) atomically via temp+rename alongside saving into `<state>/gig/exports/<id>/`. `ImportExternalBundle` accepts a `.tar.gz` or external bundle directory (rejecting symlinks via `os.Lstat` at entry, path traversal `..`, absolute paths, non-regular entries, > 128 MiB uncompressed payloads, invalid manifest/ID, and SHA-256 digest mismatch). Archive traversal uses the shared `walkTarArchive` / `openArchiveReader` helpers in `src/internal/chats/archive.go`, and manifest verification uses the shared `parseAndValidateManifest` helper across `readAndVerifyBundleDir` and `PeekSourceManifest`. If `<id>` exists locally with a matching digest it reuses it; if the digest differs it fails with exit 1 without overwriting.
- **Read-only manifest peek (`PeekSourceManifest`)**: Reads and validates `manifest.yaml` from a stored export ID, external bundle directory, or `.tar.gz` archive without creating directories or writing files under `<state>/gig/exports/`. Stored IDs use `existingExportsRoot()` + `verifyOwnedDir`; directories refuse symlinks on both the directory and `manifest.yaml`; archives traverse through `walkTarArchive` enforcing identical path-safety, entry-type, and uncompressed-size limits as `ImportExternalBundle`.
- **Lineage (`.lineage.jsonl`)**: When `ImportChat` creates a native/canonical session `<cli>:<new-id>` from export `<id>`, `RecordLineage` appends `{"chat":"<cli>:<new-id>","export_id":"<id>","imported_at":"..."}` to `<state>/gig/exports/.lineage.jsonl` (`0600`) under `flock`. Subsequent `ExportChat` calls populate `manifest.yaml`'s `parent` from the newest valid matching record; missing, symlinked, or corrupt `.lineage.jsonl` data fails open (`""`).

### Requirement: Canonical export readers and Markdown renderer
`ExportChat` SHALL normalize native transcripts (bounded to 64 MiB) into canonical `transcript.jsonl` + `native/` copies for all 7 non-gemini shipped CLIs (`claude`, `codex`, `pi`, `copilot`, `opencode`, `kimi`, `agy`). CLIs without `chat.export` (such as `gemini`) fail with exit 1 naming the CLI.

| Reader | Source files | Extracted turns & metadata |
|---|---|---|
| `claude` | `<id>.jsonl` (`native/session.jsonl`) | Skips sidechains and snapshot/meta records; extracts `user`/`assistant`, unsigned `thinking`, `tool_use`, `tool_result`, `cwd`, `model` |
| `codex` | `rollout-*-<id>.jsonl` (`native/session.jsonl`) | Reads `session_meta`, `turn_context`, and `response_item` messages, `reasoning`, `function_call`/`custom_tool_call`, outputs |
| `pi` | `<timestamp>_<id>.jsonl` (`native/session.jsonl`) | Reads `session` header, `message` (`user`, `assistant`, `toolResult`), `model_change`, and `compaction` (`system`); strips `thinkingSignature` |
| `copilot` | `events.jsonl` + optional `workspace.yaml` | Extracts `session.start`, `user.message`, `assistant.message` (`toolRequests`), `tool.execution_complete`/`tool.result`, `session.usage_record` model |
| `opencode` | Sanitized `Locate` export (`native/session.json`) | Extracts `info` directory/model and `messages[].parts[]` (`text`, `reasoning`, `tool`/`tool-invocation`) |
| `kimi` | `wire.jsonl` + index `workDir` (`native/wire.jsonl`) | Extracts `turn.prompt`/`TurnBegin`, `ContentPart`, `ToolCall`, `ToolResult`, and `usage.record` model |
| `agy` | `.system_generated/logs/transcript.jsonl` (`native/transcript.jsonl`) | Extracts `USER_INPUT`, `PLANNER_RESPONSE` (stripping effort suffix via `splitAgyModelEffort`), and `TOOL_RESPONSE` |

`RenderMarkdown` formats any loaded bundle into Markdown (`# Chat Export <id>`, metadata list, `## Summary` when `summary.md` is present, and ordered `## User` / `## Assistant` / `## System` turns with full tool inputs and outputs in safely fenced blocks). `WriteRenderedMarkdown` writes rendered Markdown atomically (`0600`, `tmp.Sync()`) via `writePrivateAtomic`.

### Requirement: Chat import writers, pre-validation, and `gig switch` composition
`CheckImportMode` validates `auto`, `native`, `canonical`, and `prompt` (`envelope.Usage` on invalid input) and is shared across `ImportChat`, `PrevalidateImport`, `gig chat import`, and `gig switch`. `PrevalidateImport` shares `resolveImportModeParams` with `ImportChat` to check mode compatibility against a target CLI definition, origin CLI, and native-file availability without touching disk.

`ImportChat` resolves `--mode auto|native|canonical|prompt` (default `auto`) against the target CLI definition and bundle:

- **`native` mode**: Requires `target == origin.cli`, `has_native: true`, and target `chat.import`. Mints a fresh RFC 4122 UUIDv4, remaps session ID and absolute `--cwd` (default `os.Getwd()`), and writes atomically without overwriting (`writeExclusiveSession` via temp + `os.Link`). Supported for `claude`, `codex`, `pi`, and `copilot`.
- **`canonical` mode**: Requires target `chat.import` (`claude`, `codex`, `pi`, `copilot`). Mints a fresh UUIDv4 and synthesizes schema-valid target session files from `transcript.jsonl` (prepending `summary.md` when present) with full tool inputs and outputs folded into message text, chaining `parentUuid` (Claude) and `parentId` (pi v3), omitting unsigned thinking signatures, and encoding Copilot `workspace.yaml` via `yaml.Marshal` with directory cleanup on error.
- **`prompt` mode**: Selected when `--mode prompt` is passed or when target lacks `chat.import` (`kimi`, `opencode`, `agy`, `gemini`, custom CLIs). Materializes `<state>/gig/exports/<id>/transcript.md` (`0600`), leaves target CLI stores untouched, writes no lineage record, and returns `chat: null` with a ready-to-use `prompt` referencing the Markdown file (and `summary.md` when present).

Every session created by `native` or `canonical` mode is immediately locatable via `Locate` / `gig chat path <target>:<new-id>` and records lineage in `.lineage.jsonl`. Explicit `--mode native` on cross-CLI or `--no-native` bundles, and `--mode canonical` on a CLI without `chat.import`, fail with exit 1.

`gig switch` composes `PeekSourceManifest` (for non-live default target CLI and Step A pre-validation), `ExportChat` (for live `<cli>:<id>` sources), `ImportChat`, and target launch handoff: appending `clis.ChatArgv(targetDef.Chat.Resume, newID)` + extra args in `native`/`canonical` modes, or delivering `prompt` via `launch.RunArgv` when `targetDef.StartPrompt != ""` (or printing a stderr notice when `start_prompt` is empty).

## Design Decisions

### A CLI's own sanitized export stands in for reading
**Decision**: Where a CLI keeps chats in a store with no per-chat file, gig runs the CLI's own `session export --sanitize` into a private file under its state home and returns the path.
**Why**: A path is all a caller needs, and the CLI's own sanitizer strips secrets the way its author intends (Constitution VII); Constitution X carries this narrow exception.
**Rejected**: Reading the CLI's own store directly, which would make gig own the redaction; returning the export argv to the caller, which would have to run it itself.
*Introduced by*: 261205-xj3j-agent-cli-chats-resume-fork

### The pi reader trusts the header, not the directory name
**Decision**: The pi reader takes a session's id and cwd from the first-line header and uses the filename only to pick candidates.
**Why**: The `--<path>--` directory name replaces `/`, `\` and `:` with `-`, so it cannot be decoded back to a cwd; the header is the one place pi records the directory, and reading only that line stays within Constitution X.
**Rejected**: Decoding the cwd from the directory name, which mislabels any path containing a dash; reading further into the file, which would read conversation content.
*Introduced by*: 261211-d39m-ship-pi-agent-cli

### Id guards layer before any path
**Decision**: The hard code floor, the definition's `chat.id` and the reader's own grammar all run before a path or argv is built; a user definition can narrow what the reader admits but never widen it.
**Why**: Chat ids reach paths and argv, so a user override must not turn a data file into a traversal, and the reader keeps the guard hexokit established.
**Rejected**: Trusting the definition alone, which lets a widened override reach the filesystem; trusting the reader alone, which leaves no grammar for CLIs without a reader.
*Introduced by*: 261205-xj3j-agent-cli-chats-resume-fork

### Export serialization is a file lock
**Decision**: Concurrent exports serialize prune-check-write with an exclusive `flock` on `<dir>/.lock`.
**Why**: gig keeps no state between invocations (Constitution I), so an in-process mutex does not span processes.
**Rejected**: Relying on rename atomicity alone, because two exporters could both pass the cap check.
*Introduced by*: 261205-xj3j-agent-cli-chats-resume-fork

### Per-CLI streaming stats scanners with bounded tail fallback
**Decision**: Each JSONL CLI uses a focused `statsScanner` in `src/internal/chats/stats_*.go` (and `parseOpencodeFullStats` for OpenCode exports) that streams lines up to `128 MiB` (with a `16 MiB` per-line guard) to compute both latest-turn `measurement` and cumulative `SessionStats` in one pass, falling back to the `2 MiB` tail (`session: nil`) for files above `128 MiB`.
**Why**: Constitution V keeps CLI facts in definitions and readers, transcript schemas differ too much for one generic walker, single-pass streaming computes cumulative session totals with O(line) RAM, and omitting `session` above `128 MiB` avoids silently reporting partial totals.
**Rejected**: Reading entire transcripts via `io.ReadAll` (unbounded RAM); computing cumulative totals from only the `2 MiB` tail (silently undercounts long sessions); a single generic JSON walker across eight schemas.
*Introduced by*: 261212-1o3y-chat-stats-model-context-window
*Introduced by*: 261219-0pqq-cumulative-chat-stats-local-quota

### pi reasoning is not added to output
**Decision**: pi's output count is `usage.output` alone.
**Why**: Real pi transcripts show `totalTokens` equals input, cache and output tokens with `reasoning` already inside `output`, so adding it double counts.
**Rejected**: `output + reasoning`, which overstates output by the reasoning count.
*Introduced by*: 261212-1o3y-chat-stats-model-context-window

### Separate portable snapshot IDs (`YYMMDD-xxxxxx`) from native chat refs (`<cli>:<id>`)
**Decision**: Mint an immutable `YYMMDD-xxxxxx` snapshot ID for every export under `<state>/gig/exports/<id>/`, recording `origin: {cli, id, ...}` in `manifest.yaml` and tracking cross-CLI lineage in fail-open `.lineage.jsonl`.
**Why**: Native IDs follow incompatible per-CLI grammars, cross-CLI import mints new native IDs, and snapshotting/forking across machines requires collision-free immutable checkpoint IDs without touching agent CLI stores.
**Rejected**: Reusing `<cli>:<id>` (breaks on cross-CLI resume and multi-point checkpoints) or HexoKit tab IDs (violates Constitution IV and breaks when one tab hosts multiple chats).
*Introduced by*: 261215-5wye-chat-export-import

### Lossless same-CLI `native/` round-trip vs. safe cross-CLI `canonical` synthesis
**Decision**: Same-CLI import copies `native/` with `cwd` and session ID remapping (`mode: native`); cross-CLI import synthesizes native turns from canonical `transcript.jsonl` with full tool inputs and outputs folded into message text and unsigned thinking stripped (`mode: canonical`); CLIs without a writer fall back to `mode: prompt` pointing at materialized `transcript.md`.
**Why**: Preserves 100% fidelity when moving a CLI session across machines while preventing HTTP 400 rejections from mismatched tool schemas or invalid cryptographic thinking signatures when resuming across different CLIs, and guarantees every CLI has a working import path.
**Rejected**: Synthesizing raw foreign `tool_use` blocks or thinking signatures across CLIs (rejected by provider APIs); failing hard on CLIs without native writers.
*Introduced by*: 261215-5wye-chat-export-import

### Decouple summary attachment from fast deterministic export
**Decision**: `gig chat export` performs zero LLM calls; `summary.md` is an optional sidecar supplied explicitly via `--summary <file|->` in addition to `transcript.jsonl`.
**Why**: Keeps `export` fast (milliseconds), deterministic, and offline (Constitution III), while supporting agent- or skill-authored handoff summaries alongside the full canonical transcript.
**Rejected**: Implicitly invoking `gig run fast` during export (slow, nondeterministic, costs tokens, and breaks offline/fail-open expectations).
*Introduced by*: 261215-5wye-chat-export-import

### Read-only `chats.PeekSourceManifest` for default target CLI and Step A validation
**Decision**: Add `chats.PeekSourceManifest(source)` in `src/internal/chats/archive.go` to inspect `manifest.yaml` from stored exports, bundle dirs, and `.tar.gz` archives without writing to `<state>/gig/exports/`.
**Why**: Step A must validate target CLI/mode/binary before any export or import write, and when neither `--preset` nor `--cli` is passed for a bundle/archive, target CLI defaults to `manifest.Origin.CLI`. Calling `ImportExternalBundle` during validation would write to `<state>/gig/exports/` even when validation fails.
**Rejected**: Calling `ImportExternalBundle` early and deleting on error — leaves race-prone side effects on validation errors and violates Step A's zero-write guarantee.
*Introduced by*: 261216-vby2-gig-switch-preset-session
