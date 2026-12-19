---
type: memory
description: "Configured model discovery, bounded runs, merge order, the 24-hour cache, cached-only gig models lookups and context_window metadata with its family fallback. Covers the menu picker, read-only cache use by completion and preset validation, and cache-free role resolution."
---
# Model Discovery

**Domain**: resolution

## Overview

`gig models` lists, per agent CLI, the models it offers and the efforts each accepts, so a settings page can offer them as choices. Which models a CLI offers is found by *discovery*, declared as data in the CLI's definition (the `discover` key, [agent-cli-definitions](/resolution/agent-cli-definitions.md)) and run by `src/internal/models`. The readers are ported from fab-kit's `agentmodels` package but are chosen by the definition's `discover` value, never by the CLI's name (Constitution V). Discovery is slow and can fail, so the answer is cached per CLI and a failure is a warning, never a reason to blank the rest. The command's arguments, flags, output and exit rule are in [commands](/cli/commands.md); the JSON shape is in [json-envelope](/cli/json-envelope.md).

`gig models --cached` answers from the cache and definitions alone. The role menu looks up the highlighted CLI's models on demand. Shell completion reads cached model IDs. Preset documents and write validation read cached effort levels for the role's effective model.

## Requirements

### Requirement: Discovery is chosen by the `discover` key
A definition's flattened `discover` says how its CLI is discovered: `{reader: acp|agy|claude|codex|kimi|pi}` runs a built-in reader, `{argv: [...]}` runs a command. A definition with no `discover` has no discovery and lists only the models its definition names. `lookup.go` treats a `discover` with neither field as no discovery. The reader is looked up by the name the definition gives it, so a CLI that `extends: codex` is discovered like codex and a user CLI can name any reader or its own command.

All seven shipped CLIs configure discovery: `agy`, `claude`, `codex`, `kimi` and `pi` use their named readers, while `copilot` and `opencode` use `{reader: acp}`.

### Requirement: Built-in readers
Each reader returns rows in the tool's order and the id the tool says is its default (empty when it does not say). A reader may return rows together with an error.

| Reader | Reads | Rows | Default |
|--------|-------|------|---------|
| `agy` | `agy models` (bounded run, no shell): stdout lines `<id>\t<label>`; its `Fetching available models...` banner is on stderr | folded as below, source `tool`. Blank lines and lines without a tab are skipped | none (`agy models` names none) |
| `claude` | `$CLAUDE_CONFIG_DIR` else `$HOME/.claude`: `settings.json` overlaid by `settings.local.json` (`model`, `modelPicker`) | aliases `opus`, `sonnet`, `haiku`, `fable` (source `alias`) unless `modelPicker.replaceBuiltInOptions`; then each `modelPicker.options[]` `{model, label}` (source `tool`). A missing file is not an error; a malformed one is | the effective `model` |
| `codex` | `codex debug models` (bounded run) and `$CODEX_HOME/config.toml` else `$HOME/.codex/config.toml` | each `models[]` entry with `visibility == "list"` and a non-empty `slug`: id `slug`, label `display_name`, efforts `supported_reasoning_levels[].effort`, `context_window` from `context_window`, else `max_context_window` when that is zero or absent (source `tool`) | top-level `model` of the config; a missing config means none |
| `pi` | `pi --offline --list-models` (bounded run) and `$PI_CODING_AGENT_DIR/settings.json` else `$HOME/.pi/agent/settings.json` | the table's rows after its `provider model context max-out thinking images` header: id `<provider>/<model>` (the form `--model` takes), empty label, `context_window` from the `context` column (`1.0M` is 1000000, `131.1K` is 131100, `200K` is 200000, a plain integer as is; a dash or zero is none), source `tool`. A row whose `thinking` column is `yes` carries no efforts of its own, so the merge gives it the definition's `can.effort`; a row whose `thinking` is `no` carries `["off"]`. A line without a `yes`/`no` fifth column is skipped | `<defaultProvider>/<defaultModel>` when both are strings in `settings.json`; a missing, unreadable or malformed file, or either key absent, means none |
| `kimi` | `$HOME/.kimi-code/config.toml` | each non-array table `[models.<name>]` (quoted names unquoted): id `<name>`, label `display_name`, efforts `support_efforts`, `context_window` from the table's positive integer `max_context_size` (source `tool`). A missing file means no rows and no error | top-level `default_model` |
| `acp` | `acp.argv` stdio server (`src/internal/models/acp.go`, bounded 10 s via `internal/acp`): `Initialize` + `NewSession` + `ExtractModels` with merged `def.Env` + `def.ACP.Env` | each extracted `DiscoveredModel`: `ID`, `Label`, `Efforts`, optional `ContextWindow`, source `tool`; returns an error when 0 models are advertised so unauthenticated/empty sessions never poison the 24 h cache | `defaultID` from `configOptions` `currentValue` or legacy `models.currentModelId` |

Reading `CLAUDE_CONFIG_DIR` and `CODEX_HOME` locates another tool's files; it is not a gig preference (Constitution VI). The pi settings file is read as JSON, bounded to 1 MiB, and only `defaultProvider` and `defaultModel` are taken from it. The codex and kimi configs are read by a minimal TOML reader in `toml.go` (top-level strings, tables, string arrays, positive integers under a model table, multi-line values skipped), so there is no third-party dependency.

The `agy` reader folds effort variants. An id ending in `-<level>`, with `<level>` one of `none, low, medium, high, xhigh, max`, belongs to the family `<prefix>`; each family is one row at the position it is first seen, with id the family, efforts its levels in that vocabulary order, and label the first variant's label minus a trailing ` (<Level>)` that names its own level (`Gemini 4 Carbon (Medium)` becomes `Gemini 4 Carbon`). An id with no level that equals a family name (`gemini-3.5-flash`, agy's default level for it) merges into the family's row and adds no effort. Any other id (`gemini-3.1-pro-low-thinking`, `gemini-pro-orchestrator`) is its own row with its label verbatim and no efforts. The fold exists because agy takes a family id plus a separate `--effort`, and an id that already carries a level conflicts with `--effort`.

Claude's alias rows carry no efforts of their own; they get claude's `can.effort` in the merge, which is where its per-model efforts come from. pi's thinking rows work the same way.

pi runs with `--offline` so discovery never starts pi's startup network work; the table takes about 0.2 s. pi ships no role models, so a failed pi discovery with no cache leaves the definition with no rows: the named form `gig models pi` then exits 1 (nothing answered) with the discovery warning, while the bare form still lists pi with zero models and exits 0 when another CLI answers.

### Requirement: The argv reader
`discover.argv` SHALL be run directly (no shell, no placeholders) with the caller's environment and working directory. Its stdout is a JSON array of `{id, label?, efforts?, default?}`. Rows with an empty `id` are dropped, every row is source `tool`, and the first `default: true` wins with later ones cleared. A non-zero exit, invalid JSON, or JSON that is not an array is a failure; the process's stderr is appended to the error.

#### Scenario: Two defaults
- **GIVEN** an argv command printing `[{"id":"m1","default":true},{"id":"m2","default":true},{"id":""}]`
- **WHEN** it is discovered
- **THEN** the rows are `m1` (default) and `m2` (not default)

### Requirement: Process runs are bounded and concurrent
Every process discovery (the `acp`, `agy`, `codex` and `pi` readers and `argv`) SHALL be limited to its timeout: `DiscoveryTimeout`, 3 s, unless the reader has its own in the `readerTimeouts` table beside the reader registry. `agy` and `acp` each have 10 s, because `agy models` and ACP `initialize` + `session/new` probes take ~4.1–4.4 s on live CLIs. `discoveryEnvironment` builds the environment for a lookup from the definition's `discover` value (populating `cliName`, `cliEnv`, and `acp` for `acp`), so a test that sets `env.timeout` directly still controls a reader call. The process starts in its own process group (`proc.Isolate`, shared with the hook runner and `internal/acp`) and the whole group is killed when the limit ends; `WaitDelay` of 100 ms bounds how long its pipes may stay open afterwards. `discoverACP` also registers with `env.reaper` (`Begin()`/`End()`) identically to `runBounded`. Expiry fails with `timed out after <timeout>` (`3s`, or `10s` for `agy` and `acp`). CLIs that have discovery are discovered concurrently, one goroutine each, so `gig models` takes about one timeout at worst, not the sum, and one slow or broken CLI never delays or hides the others.

#### Scenario: One slow CLI
- **GIVEN** CLI `b` whose argv sleeps 10 s, CLI `a` that exits 1 and CLI `c` that answers
- **WHEN** `gig models --json` runs
- **THEN** it returns in under about 5 s with `c`'s models, and `a` and `b` each listed with their definition models and one warning

### Requirement: Merge with definition models
Per CLI, after discovery or a cache read, the shown models are the discovered rows plus one row per distinct non-empty `model` in the definition's `roles` (sorted, source `definition`), merged by id with source rank `tool > alias > definition`. The higher-ranked row wins and an empty label, efforts or context window is filled from the other. A reader default id not among the rows is added as a `tool` row; `default` is true only on that id. Then each row is normalized: `label` defaults to the id; `efforts` is the row's own set when non-empty, else the definition's `can.effort`, else `[]`. Order is discovered rows in reader order, then definition-only rows sorted. There is no reserved `tool-default` row: an empty model already means the CLI's own default and a UI offers that itself.

#### Scenario: Codex with a definition-only model
- **GIVEN** codex discovery returning `gpt-6.2-sol` as its default and the shipped codex definition naming `gpt-6.3-astra`, `gpt-5.6-sol` and `gpt-5.6-luna`
- **WHEN** the models are merged
- **THEN** `gpt-6.2-sol` (source `tool`, default) comes first, followed by the three definition models sorted (source `definition`, efforts from codex's `can.effort`)

### Requirement: Cache location
The cache lives under the state dir at `$XDG_STATE_HOME/gig/` when `XDG_STATE_HOME` is set to an absolute path, else `$HOME/.local/state/gig/`. A relative `XDG_STATE_HOME` is ignored. Gig reads this XDG variable only for the model cache. The config root is `$HOME/.config/gig` ([roles-and-resolver](/resolution/roles-and-resolver.md)). Each CLI has one file, `models/<cli>.json`, replaced atomically. `gig models` locates the state dir only when some requested CLI has discovery. If the state dir is unavailable, the lookup warns and proceeds without the cache.

### Requirement: Cache entries
An entry is `{"schema": 1, "cli", "fetched_at" (RFC3339 UTC, to the second), "discover" (the spec), "default", "models" (the raw discovered rows)}`. It stores what discovery returned *before* the merge, so a definition edit shows on the next call without `--refresh`.

For `gig models`, an entry is **fresh** when it matches the definition's current `discover` spec (same reader, same argv), is less than `CacheTTL` (24 h) old and is dated at or before the current time. A normal lookup serves a fresh entry as `cache` and runs discovery on a miss. `--refresh` skips the freshness check and replaces the entry on successful discovery. A CLI without discovery uses only its definition models.

#### Scenario: Miss, then hit
- **GIVEN** a user CLI `x` whose argv counts its invocations and prints one model
- **WHEN** `gig models x --json` runs twice
- **THEN** the first reports `from: discovered` and writes `models/x.json`; the second reports `from: cache` and the counter is still 1

#### Scenario: Expiry and spec change
- **GIVEN** an entry 25 h old, or one whose stored argv differs from the definition's
- **WHEN** `gig models x` runs
- **THEN** discovery runs again; an entry 23 h old with the same spec is served

### Requirement: Context window
`models.Row` SHALL carry `context_window` (a pointer, omitted from JSON when nil) holding the capacity in tokens a discovery source reported. The merge keeps a source's value and never invents one, so `gig models --json` shows only what a source reported. Claude discovery also caches capacities from the newest usable published Claude Code catalog without adding picker rows. `models.ContextWindowFor` reads only cached evidence and built-in defaults. It prefers an exact model capacity, then the nearest known release at or below the requested version in the same line and variant. Cached rows used for inheritance must share the requested provider prefix. Documented offline capacities cover Claude releases; established line defaults cover GPT, Gemini and Kimi. An ambiguous ID with no matching capacity or default yields null.

#### Scenario: Cache beats the family table
- **GIVEN** a cached kimi row `kimi-for-coding` with `context_window` 300000
- **WHEN** `ContextWindowFor` resolves `kimi-for-coding`
- **THEN** it returns 300000, and `kimi-k2` with no cached row returns 262144

### Requirement: Cached-only model lookup
`gig models --cached` SHALL read only the cache and definitions. It runs no discovery reader or command and creates no state directories or files. It uses the same cache reader, spec and freshness checks, and model merge as a normal lookup. A fresh matching entry gives `cache`. A matching entry outside the freshness window, including one dated in the future, gives `stale-cache` without an age warning. A missing or mismatched entry, or a CLI without discovery, gives `definition` with no cache warning. An unusable state directory or a corrupt, unreadable or wrong-schema entry gives `definition` with a cache warning.

### Requirement: Failures are never cached
Only a discovery that returned no error writes or replaces an entry. A reader that returns rows together with an error is a failure: its rows are shown for this call with the warning but are not cached. On failure:

- An existing entry for the same spec is served as `from: stale-cache` with the warning `<cli>: model discovery failed: <err>; using models cached at <fetched_at>`, leaving the file intact.
- Otherwise the definition's models are shown (plus any rows the failed reader returned) as `from: definition` with the warning `<cli>: model discovery failed: <err>; showing the models in its definition`, or `…; showing what it returned and the models in its definition` when the reader returned rows.

A corrupt, unreadable or wrong-schema entry is a miss with a warning naming the file. A cache that cannot be written (`<cli>: cannot write the model cache: <err>`) is a warning and the discovered answer is still returned.

### Requirement: Answers, `from` and the exit rule
Each CLI answer carries `discovery` with the configured reader name, `command` for argv, or `none`, and a `from` value with the source of the models.

- `discovered` means discovery succeeds on this lookup.
- `cache` means the lookup serves a fresh matching entry.
- `stale-cache` means the lookup serves a matching entry after failed discovery or uses a matching entry outside the freshness window under `--cached`.
- `definition` means the definition supplies the fallback. This covers CLIs without discovery, cache misses under `--cached`, and failed discovery with no matching entry. In the failed-discovery case the result can include partial rows from the reader.

`fetched_at` is present for `discovered`, `cache` and `stale-cache`. It comes from the entry for both cache sources.

Every requested CLI **answers** under `--cached`. In a normal or `--refresh` lookup, a CLI answers when discovery succeeds, a cache entry is served, or the CLI has no discovery. The command exits 0 when at least one requested CLI answers. A CLI whose discovery failed is still listed with a warning when other CLIs answer. If no CLI answers, it exits 1 with each CLI's error. See [commands](/cli/commands.md#requirement-gig-models-cli) for command and usage errors.

### Requirement: Completion reads the cache
`models.Known` SHALL merge a CLI's definition models with the cached rows and default ID when the CLI has discovery and its `models/<cli>.json` entry is readable, schema 1 and matches the current `discover` spec. It accepts an entry of any age. The row IDs reach the [model completion callback](/cli/commands.md#requirement-shell-completion) in merge order.

A CLI without discovery, a missing, unreadable, corrupt or mismatched entry, or an unusable state directory yields only the rows for distinct models named in the definition's `roles`, sorted by ID. `models.Known` SHALL NOT run a reader or discovery command, write or refresh an entry, or report a warning about the state directory or cache.

### Requirement: Preset documents and validation read the cache

`models.KnownEfforts` finds the effective model's ID in the same merged rows and returns its efforts. A cache entry matching the CLI's discovery spec is eligible at any age. Definition-only rows contribute only the levels in `can.effort`. A cache miss or read failure adds no warning.

`preset show --json` and stored or checked preset documents use this lookup when a role has a model and its effective CLI declares `can.effort`. Preset validation uses it when a stored effort needs a model-level check. Both paths use the same [effort list](/resolution/presets.md#requirement-write-validation). These cache readers SHALL NOT run discovery, start the agent CLI, use the network or modify the state directory.

### Requirement: Resolution never discovers
Ordinary execution of `who`, `start`, `run`, `hook`, `role` and `clis` SHALL NOT run discovery, call into `internal/models` or access the state directory (Constitution III). A binary test uses a CLI whose `discover.argv` writes a marker file and a corrupt `models/<cli>.json` under `XDG_STATE_HOME`. Resolving that CLI with `gig who`, `gig start` or `gig run` leaves the marker absent and the state directory untouched, with no cache warning.

The bare `gig` roster and menu follow the same rule when resolving roles, visiting preset tabs, building previews or launching an agent. The model picker is the menu action that accesses the model cache and can run discovery.

### Requirement: The menu reads models on demand
Pressing `m` in the [role menu](/cli/menu.md#requirement-model-picker-and-key-input) SHALL schedule `models.Lookup` for the selected row's CLI. It uses the same merge and cache policy as `gig models <cli>` with no flags. A fresh matching entry supplies the list. On a miss the lookup runs bounded discovery and caches a successful result. On failure it uses a matching stale entry when available, or merges any partial result with definition models. The picker shows the source and the discovery error or first warning.

The lookup runs outside the menu event loop. Esc leaves the loading view and makes its result ineligible for display. The lookup can still finish and update the cache while the menu is open. When the menu closes, it cancels the shared lookup context and stops its `proc.Reaper`. Process discovery inherits that context as well as its 3 s limit. The reaper refuses new process registrations and waits up to one second for registered children to be reaped. Menu shutdown can return while a file-only lookup is blocked.

## Design Decisions

### Discovery is declared in the CLI definition
**Decision**: An optional `discover: {reader: <name>} | {argv: [...]}` key selects a built-in reader or a command, and is inherited through `extends`.
**Why**: Constitution V (agent CLIs are data): a definition extending codex inherits its discovery, and users can add discovery for their own CLIs.
**Rejected**: Switching on the CLI's name as fab-kit does (a per-CLI code path with no inheritance that users cannot extend); argv only (claude and kimi have no command that lists models).
*Introduced by*: 261202-51oe-gig-models-discovery-cache

### A 24-hour cache keyed by the discover spec
**Decision**: Per-CLI cache files hold the raw discovery output, fresh for 24 h and only while the stored `discover` spec matches the definition's; failures are never cached and a stale entry is served when discovery fails.
**Why**: A settings page calls often while discovery is slow and fallible; 24 h picks up a CLI upgrade within a day; raw storage lets definition edits show immediately; caching a failure would hide recovery for 24 h.
**Rejected**: No expiry (new models stay hidden until someone refreshes); 7 days (upgrades take too long to show).
*Introduced by*: 261202-51oe-gig-models-discovery-cache

### Cached-only reads serve matching entries at any age
**Decision**: `--cached` serves entries for the current discovery spec at any age and otherwise uses the definition. It shares the freshness and merge rules with normal lookup. An out-of-window timestamp alone produces no warning.
**Why**: A settings page can load the available model choices without waiting on discovery. Cache warnings identify read failures that a caller can investigate.
**Rejected**: Refreshing on a miss or on expiry can block the read. Warning on age alone would add a warning every time a caller opens settings with a stale cache.
*Introduced by*: 261204-mcja-models-cached-builtin-preset-mark

### Exit 1 only when nothing answered
**Decision**: A models lookup exits 0 when any requested CLI answers and exits 1 when none does. In cached mode, the definition alone counts as an answer.
**Why**: A failing CLI should leave other results available. A single-CLI discovery request with a broken reader and no usable cache signals that discovery failed.
**Rejected**: Always exiting 0 in discovery mode hides a broken single-CLI request.
*Introduced by*: 261202-51oe-gig-models-discovery-cache

### The process-group runner is shared
**Decision**: The hook runner and discovery use `proc.Isolate` in `src/internal/proc` to kill the whole child process group when the context ends.
**Why**: One tested implementation of a subtle technique; a child's children must not hold its pipes open past the limit.
**Rejected**: A copy in `internal/models` (duplicated utility).
*Introduced by*: 261202-51oe-gig-models-discovery-cache

### The menu bounds discovery cleanup before exit or exec
**Decision**: The menu passes a context and a `proc.Reaper` to each model lookup. Shutdown cancels the context and waits on the reaper within a fixed bound. The reaper tracks child processes and leaves file-only reads and cache writes outside that wait. Cache entries are replaced atomically.
**Why**: Cancellation ends process groups, and the reaper closes the race between menu shutdown and deferred discovery starting a new child. Waiting only on children lets gig close when a settings file or cache operation stalls.
**Rejected**: Waiting for the whole lookup can hold menu exit open on a blocked file. Cancellation without waiting for children leaves their cleanup racing with `exec`.
*Introduced by*: 261203-4z12-bare-gig-interactive-role-menu

### A non-thinking pi model reports only `off`
**Decision**: The `pi` reader leaves a thinking model's efforts empty and gives a model whose `thinking` column is `no` the single effort `off`.
**Why**: The merge treats an empty efforts list as "fill from the definition", so `[]` can never mean "none"; `off` is the one level pi accepts for such a model and is a member of `can.effort`, so no second copy of the level list lives in the reader.
**Rejected**: Hard-coding the seven levels in the reader, a second copy of a fact the definition holds (Constitution V).
*Introduced by*: 261211-d39m-ship-pi-agent-cli

### Fold agy effort variants into family rows
**Decision**: The agy reader folds `<family>-<level>` ids into one `<family>` row whose efforts are the observed levels, matching the definition's separate `--model` and `--effort` arguments.
**Why**: agy validates efforts per family and names exactly the suffix levels as available; listing variant ids would offer ids that conflict with `--effort` (`--model gemini-4-carbon-medium --effort high` fails).
**Rejected**: Listing the ids verbatim. It is simpler, but a chosen id plus any effort fails at launch.
*Introduced by*: 261211-onot-reverify-agy-definition

### Per-reader discovery timeout
**Decision**: Readers may declare their own timeout in a table beside the reader registry; agy gets 10 s and everything else keeps 3 s.
**Why**: `agy models` is a network fetch that took 4.15 s; raising the global bound would slow every CLI's failure path, and discovery stays concurrent.
**Rejected**: Raising `DiscoveryTimeout` globally (it slows every broken CLI); a user-facing `discover.timeout` field (new schema surface for one reader's need); keeping agy under 3 s (it would always time out).
*Introduced by*: 261211-onot-reverify-agy-definition

### Per-model efforts are not narrower than the CLI union
**Decision**: `can.effort` is one list per CLI, and `Merge` fills a row that has no efforts of its own from it. For agy that list is the union of the levels its models accept (`low, medium, high, xhigh`). A discovered non-variant row (`gemini-3-flash-preview`, `gemini-pro-orchestrator`) therefore lists those levels although agy refuses `--effort` for it, and a role default such as gemini-4-carbon accepts `--effort xhigh` in gig although agy refuses it for that family. A definition-only row in `gig models agy --cached` lists the union too.
**Why**: Narrowing per model needs a per-role or per-model effort list in the definition schema and different merge and cache semantics for every CLI; the known limit is cheaper than that and the launch failure names the available levels.
**Rejected**: Narrowing `can.effort` to the intersection (it would refuse levels the neon and hydrogen families accept); listing agy's full validator vocabulary (`none`, `max` are accepted by no listed model).
*Introduced by*: 261211-onot-reverify-agy-definition

### Family context windows match on bare model ID across all CLIs
**Decision**: Resolve built-in release capacities by model ID across CLIs. Scope inheritance from discovery rows to the same provider prefix and variant.
**Why**: Multi-provider CLIs (`pi`, `opencode`, `copilot`) run models from multiple families (e.g. `google-vertex/gemini-4-argon` on `pi`) and need a fallback capacity before `gig models` populates the model cache.
**Rejected**: Gating each family on a fixed list of CLIs, which leaves `capacity_tokens: null` whenever a multi-provider CLI uses a model family without a cached discovery entry.
*Introduced by*: 261212-xzxy-chat-stats-effort-and-family-window

### 10 s timeout for `discover: { reader: acp }`
**Decision**: Register `clis.ReaderACP: 10 * time.Second` in `models.readerTimeouts` (matching `ReaderAgy`) instead of using the 3 s `DiscoveryTimeout`.
**Why**: Live probes measured ~4.12 s for `copilot --acp` and ~4.35 s for `agy acp` across `initialize` + `session/new`, which would systematically time out at 3 s; concurrent `Lookup` bounds the delay to that CLI alone.
**Rejected**: Keeping the 3 s default, which breaks real `copilot` and `agy` ACP discovery.
*Introduced by*: 261219-f6f9-acp-facts-discovery-stream-run

### Empty-model guard in `discoverACP`
**Decision**: Return an error from `discoverACP` when `session/new` advertises 0 models instead of returning an empty slice with `nil` error.
**Why**: An unauthenticated `copilot --acp` session opens cleanly but omits the `model` configOption; failing allows `discoverOne` to fall back to stale cache or definition rows with a warning rather than caching 0 models for 24 h.
**Rejected**: Caching an empty model list, which would break completions and `gig models` until manual `--refresh` after login.
*Introduced by*: 261219-f6f9-acp-facts-discovery-stream-run
