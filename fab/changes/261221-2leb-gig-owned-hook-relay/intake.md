# Intake: gig-Owned Hook Relay (`gig hooks install`/`subscribe`/`unsubscribe`/`emit`)

**Change**: 261221-2leb-gig-owned-hook-relay
**Created**: 2026-12-21

## Origin

> Execute step R2 (gig-owned hook relay: default gig hooks install (--adopt), gig hooks subscribe / unsubscribe (subscribers.d/), stateless normalized gig hooks emit (with process: PID walk), status & doctor rows) of the plan at /home/ubuntu/code/shllai/gig/fab/plans/sahil/26-12-20-gig-hooks-relay.md. Read the whole plan first (Decisions and Rules bind you), then implement only the R2 Brief.

Initiated as a one-shot operator execution of step **R2** of `fab/plans/sahil/26-12-20-gig-hooks-relay.md` (following **R1**, `261221-mp9g-gig-context-hooks-rename`, merged as `f127adc` with Constitution XI at `1.10.1`). All plan **Decisions** and **Rules** bind this change; scope is strictly **R2** within `gig` (no edits to `hexokit` or `fab-kit`).

## Why

1. **Duplicated agent-config writes & churn.** Today `gig hooks install --by <tool> -- <argv…>` writes each consumer's command directly into all 7 agent CLI configs. Every new consumer adds 7 more entries; whenever `gig` adds a moment or updates its wrapper, every tool's installed entries go stale across all 7 CLIs and users must re-run tool setup and restart every running agent session.
2. **Per-CLI payload quirks leak into callers.** Every consumer currently has to accept `{chat_field}`, `{mid_turn_sources}`, and `{idle_field}`, parse 7 different raw CLI hook payloads, handle quirks like `agy`'s `fullyIdle` / `USER_CANCELED` or Codex's mid-turn `compact` source, and walk process trees to identify the live agent PID — per-CLI knowledge that belongs inside `gig` (Constitution V).
3. **Why a stateless `gig hooks emit` relay over alternatives.** Installing a single `gig`-owned relay hook (`gig-events:gig`) once into each agent CLI and fanning out to subscribers in `~/.config/gig/subscribers.d/*.yaml` decouples consumer registration from agent CLI configs completely (zero agent config writes and zero agent restarts on `subscribe`/`unsubscribe`). Keeping `emit` as a short-lived stateless invocation (~5–15 ms Go startup, bounded 5 s fan-out, no background daemon, no `net/http`) preserves Constitution I while centralizing all payload normalization and PID resolution inside `gig`.

## What Changes

Implemented in four ordered parts (test-first per Constitution IX — write and commit failing `test:` tests before implementation for every part):

### Part 1 — Subscriber Store (`subscribers.d/`) + `gig hooks subscribe` / `unsubscribe` + `status` & `doctor`

1. **Subscriber storage (`src/internal/events/subscribers.go`)**:
   - Strictly under `~/.config/gig/subscribers.d/<tool>.yaml` — **never touches any agent CLI config**.
   - File schema:
     ```yaml
     argv:
       - /home/ubuntu/.local/share/shll/bin/xk
       - agent
       - hook
       - --gig-event
     moments: []          # optional allowlist; empty means all moments
     clis: []             # optional allowlist; empty means all CLIs
     ```
   - `SubscriberPath(root, tool string) string`: `filepath.Join(root, "subscribers.d", tool+".yaml")`.
   - `ValidateSubscriberArgv(argv []string) error`: requires non-empty `argv` with non-empty `argv[0]` and no control characters (`< 0x20` or `0x7f`) in any element (does not reject `{...}` since subscribers receive normalized JSON on stdin rather than placeholder-substituted argv).
   - `ValidateMoments(moments []string) ([]string, error)`: splits comma-separated items, validates every moment against `clis.Moments` (closed 10-moment vocabulary: `session_start`, `turn_start`, `tool_start`, `tool_end`, `waiting`, `idle`, `session_end`, `compact`, `subagent_start`, `subagent_end`), deduplicates, and returns them in canonical `clis.Moments` order; unknown or empty element returns a usage error (exit 2).
   - `ReadSubscribers(root string) ([]Subscriber, []string)`: fail-open read of `subscribers.d/*.yaml` sorted by tool name (`Tool`). Missing directory returns empty slice with no warnings. Ignores directories, dotfiles, and non-`.yaml` files. Uses `readConfig` (4 MiB cap, `O_NONBLOCK` non-regular/FIFO refusal) so malformed/unreadable/non-regular files are skipped with a warning and never block. Validates `argv` (via `hooks.ArgvList`), optional `moments`, and optional `clis`.
   - `WriteSubscriber(root, tool string, sub Subscriber) error`: encodes YAML (2-space indent) and writes atomically via `config.AtomicWrite`. Idempotently replaces `<tool>`.
   - `RemoveSubscriber(root, tool string) (bool, error)`: deletes `subscribers.d/<tool>.yaml`; returns `(false, nil)` when `os.ErrNotExist`.
   - `SubscriberStatus` struct:
     ```go
     type SubscriberStatus struct {
         Tool     string   `json:"tool"`
         Argv     []string `json:"argv"`
         Moments  []string `json:"moments"`
         CLIs     []string `json:"clis"`
         Runnable bool     `json:"runnable"`
         Detail   string   `json:"detail"`
     }
     ```
     `Moments` and `CLIs` are always non-null `[]` in JSON. `Runnable` checks `isRunnable(argv)` (absolute executable regular file or `exec.LookPath(argv[0])`). When `Runnable` is false, `Detail` explains `command "<argv[0]>" not found on PATH` (or not executable).
   - Helper `RelayInstalled(root string) bool`: checks whether `~/.config/gig/events.d/gig.yaml` exists and is readable (i.e. `gig` relay record is present).

2. **Commands (`src/cmd/gig/events.go`)**:
   - **`gig hooks subscribe --by <tool> [--moments m1,m2] [--cli C]… [--json] -- <argv…>`**:
     - Validates `--by <tool>` with `events.ValidTool(tool)` AND rejects `"gig"` (usage error, exit 2).
     - Requires `-- <argv…>` (`ArgsLenAtDash()` rules identical to `install`) and validates `ValidateSubscriberArgv(argv)` (exit 2).
     - Validates `--moments` against `clis.Moments` (repeatable and/or comma-separated; exit 2 on invalid moment).
     - Validates each `--cli` against loaded definitions (`defs.Lookup`; unknown CLI exits 1 with near-miss suggestion via `withSuggestion`, deduplicated & sorted).
     - Atomically writes `~/.config/gig/subscribers.d/<tool>.yaml`.
     - Does **not** require `gig hooks install` to have run yet: checks `events.RelayInstalled(root)`; if false, prints a helpful hint to stderr in human mode (`note: gig relay hooks are not installed yet — run 'gig hooks install'`) and sets `"hooks_installed": false` in JSON (`true` when installed).
     - JSON envelope `result`:
       ```json
       {
         "by": "hexokit",
         "path": "/.../.config/gig/subscribers.d/hexokit.yaml",
         "argv": ["xk", "agent", "hook", "--gig-event"],
         "moments": [],
         "clis": [],
         "hooks_installed": true
       }
       ```
     - Shell completion: `--cli` uses `completeCLIs`; `--moments` completes from `clis.Moments`.
   - **`gig hooks unsubscribe --by <tool> [--json]`**:
     - Validates `--by <tool>` (required, `events.ValidTool(tool)`, rejects `"gig"` with exit 2).
     - Deletes `~/.config/gig/subscribers.d/<tool>.yaml`. If not subscribed, returns operational error (exit 1).
     - JSON envelope `result`: `{"by": "<tool>", "path": "...", "removed": true}`.

3. **`gig hooks status [--json]` & `render.EventsStatus`**:
   - Reads both CLI hook status rows (`events.Status`) AND subscriber status rows (`events.SubscribersStatus(root)`).
   - JSON envelope `result` shape:
     ```json
     {
       "clis": [ ...StatusRow... ],
       "subscribers": [
         {
           "tool": "hexokit",
           "argv": ["xk", "agent", "hook", "--gig-event"],
           "moments": [],
           "clis": [],
           "runnable": true,
           "detail": ""
         }
       ]
     }
     ```
     Both `clis` and `subscribers` are always non-null JSON arrays (`[]`). Update existing `events*_test.go` helpers (`eventsStatusRows` / `eventsRows`) that unmarshal `status --json` to read `result.clis`.
   - Text output renders the CLI hooks table (`CLI  TOOL  STATE  PATH  DETAIL`) and, when subscribers exist, a `Subscribers` section (`TOOL  STATE  MOMENTS  CLIS  ARGV  DETAIL`, where `STATE` is `runnable` or `dangling`, empty `moments`/`clis` render as `all`).
   - Exit code: `0` when all installed CLI rows are non-failing and all subscribers are runnable; `1` when any installed CLI has a stale/dangling row OR any subscriber has `runnable: false`.

4. **`gig doctor` (`src/internal/doctor/events.go`)**:
   - Adds constant `CheckHookSubPrefix = "hook-sub:"`.
   - After `hooks:<cli>` rows in `captureEventsChecks`, reads subscribers (`events.SubscribersStatus(root)`) and checks whether `gig` relay hooks are installed (`events.RelayInstalled(root)` and/or `gig` present in `events.Status`).
   - Emits one `hook-sub:<tool>` check per subscriber (in sorted tool order):
     - `OK` when `sub.Runnable` is true AND `gig` relay hooks are installed (e.g., detail `runnable (<argv[0]>)`).
     - `Warn` (never `Fail`) when `!sub.Runnable` (e.g., `command "<argv[0]>" not found on PATH; run gig hooks status`) and/or when `gig` relay hooks are not installed (e.g., `gig relay hooks not installed; run gig hooks install`). When both hold, join with `; `.
   - Existing `doctorCheckLabel` splits `hook-sub:<tool>` on `:` into `hook-sub <tool>`.

---

### Part 2 — Default `gig hooks install` (gig-Owned Relay) & `--adopt` + Default `gig hooks rm`

1. **Command signatures (`src/cmd/gig/events.go`)**:
   ```
   gig hooks install [--cli C]… [--adopt <tool>]… [--dry-run] [--json]
   gig hooks install --by <tool> [--cli C]… [--dry-run] [--json] -- <argv…>   # legacy direct mode
   gig hooks rm [--by <tool>] [--cli C]… [--dry-run] [--json]
   ```
   - **Relay mode (default)** for `install`: triggered when `--by == ""` AND `cmd.ArgsLenAtDash() < 0` (no `-- <argv…>`).
     - Uses `by = events.RelayTool` (`"gig"`, constant `"gig"`).
     - Resolves gig's executable path once at install time via `events.ResolveGigBinary()`:
       1. If `os.Args[0]` is non-empty, run `exec.LookPath(os.Args[0])`. If it succeeds, convert to an absolute path via `filepath.Abs` **without** resolving symlinks (`filepath.EvalSymlinks` MUST NOT be called, so in-place upgrades through `shll`/Homebrew symlinks remain valid).
       2. Fall back to `os.Executable()` if `LookPath` fails.
     - Builds default relay argv: `[gigBin, "hooks", "emit", "--cli", "{cli}", "--moment", "{moment}"]`.
     - Installs `gig-events:gig` through the exact same 6 built-in installers, `disable_env` (`GIG_HOOKS_DISABLED`), observer contract, path/symlink safety, and `events.config_flag` (Codex `config.toml`) logic.
     - Records registration in `~/.config/gig/events.d/gig.yaml`.
   - **Legacy direct mode** for `install`: triggered when `--by` is non-empty AND `-- <argv…>` is provided.
     - Continues working identically for backward compatibility (`gig hooks install --by <tool> -- <argv…>` and `gig events install --by …`).
     - Rejects mixed/invalid combinations (exit 2 usage error):
       - `--by` set without `-- <argv…>`, OR `-- <argv…>` given without `--by`.
       - Positional arguments before `--` (or unexpected positional args without `--`).
       - `--by gig` in legacy direct mode (reserved for gig's own relay).
       - `--adopt` combined with legacy `--by <tool> -- <argv…>`.
   - **Default `gig hooks rm`**:
     - When `--by` is omitted (empty), defaults to `events.RelayTool` (`"gig"`), removing `gig-events:gig` entries across all CLIs with events (or `--cli` targets), reverting Codex `config.toml` if `gig` held `codex_config_enabled` and no other marked tools remain, and deleting `events.d/gig.yaml` when `--cli` is not passed.
     - `gig hooks rm --by <tool>` continues working unchanged for any valid `<tool>`.

2. **`--adopt <tool>` (`src/internal/events/events.go`)**:
   - Repeatable `--adopt <tool>` flag (`StringArrayVar`, deduplicated preserving order).
   - Validates every `<tool>` with `events.ValidTool(tool)` AND rejects `--adopt gig` (usage error, exit 2).
   - Extends `InstallOptions` with `Adopt []string` and `Explicit bool` (`len(clisIn) > 0`).
   - Behavior during `events.Install`:
     - Loads `prevRecords` (`ReadFullRecords(o.Root)`). Before/alongside writing `gig-events:gig`, if any adopted `<tool>`'s record in `prevRecords` holds `CodexConfigEnabled: true`, transfers `CodexConfigEnabled = true` and `CodexConfigPrev` (if `rec.CodexConfigPrev == ""`) onto `rec` (`events.d/gig.yaml`) **without** calling `revertConfigFlag` — so Codex `config.toml` is never toggled off and back on.
     - For each targeted CLI `def` (not conflicted):
       - For each `adoptTool` in `o.Adopt`: runs `inst.Remove(def, adoptTool, o.DryRun)`. If an adopt removal fails on `def`, records `ActionFailed` for `def` (does not silently lose the error). Tracks total adopted entries removed (`CLIAction.AdoptedRemoved` or `Removed`).
       - Then runs `inst.Install(def, o.By, o.Argv, o.DryRun)` and `ensureConfigFlag` as usual.
     - When `!o.Explicit` (no `--cli` filter):
       - Also cleans up any stray `gig-events:<adoptTool>` entries on non-targeted (uninstalled) CLIs that have `events` and are not conflicted, so deleting `events.d/<adoptTool>.yaml` never leaves orphaned marked entries behind.
       - When `!o.DryRun` and no removal/install failure occurred for that adopted tool, deletes `events.d/<adoptTool>.yaml` via `RemoveRecord(o.Root, adoptTool)` and records it in `InstallOutcome.AdoptedRemoved`.
     - When `o.Explicit` (`--cli` filter given): keeps `events.d/<adoptTool>.yaml` (clearing its `CodexConfigEnabled`/`CodexConfigPrev` if ownership was transferred to `gig.yaml` on a `--cli` targeting the config-flag CLI).
     - Under `--dry-run`: writes neither CLI configs nor `events.d/gig.yaml` and deletes no `events.d/<adoptTool>.yaml` files.
   - JSON envelope for `install` preserves `{by, argv, dry_run, record, record_error?, clis}` and adds `adopted` (`omitempty`, list of adopted tool names) and `adopted_records_removed` (`omitempty`, list of deleted legacy record paths/tools).

---

### Part 3 — Stateless Normalized `gig hooks emit` + Ancestor PID Walk

1. **Command (`src/cmd/gig/events.go`)**:
   - Subcommand `emit` on `hooksCmd()` (hidden via `Hidden: true`, documented in `docs/site/skill.md` and `docs/memory/`):
     `gig hooks emit --cli <cli> --moment <moment>`
   - **Never-fail contract (every code path exits `0`)**:
     - `Args: cobra.ArbitraryArgs`
     - `SilenceUsage: true`
     - `SilenceErrors: true`
     - `FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true}`
     - `cmd.SetFlagErrorFunc(func(*cobra.Command, error) error { return nil })`
     - `RunE` ALWAYS returns `nil` and writes nothing to stdout or stderr (not even warnings).
     - Never records usage telemetry (it is not an agent launch — Constitution § Usage Telemetry).

2. **Relay & Normalization Engine (`src/internal/events/emit.go` + `src/internal/events/pid_linux.go` / `pid_other.go`)**:
   - **Disable guard**:
     - Immediately returns `nil` if `os.Getenv("GIG_HOOKS_DISABLED") != ""`.
     - Loads CLI definitions fail-open (ignoring warnings and errors); if `def` is found and `def.Events != nil && def.Events.DisableEnv != "" && os.Getenv(def.Events.DisableEnv) != ""`, immediately returns `nil`.
   - **Zero-subscriber fast path**:
     - Resolves `config.Root()` (fail-open: if `$HOME` missing, returns immediately).
     - Reads `subscribers.d/*.yaml` fail-open via `ReadSubscribers(root)` (sorted by tool name).
     - Filters to matching subscribers:
       - `len(sub.CLIs) == 0 || slices.Contains(sub.CLIs, cli)`
       - `len(sub.Moments) == 0 || slices.Contains(sub.Moments, moment)`
     - If zero matching subscribers → returns immediately **without reading stdin and without walking `/proc`**.
   - **Bounded stdin read & zero-leak**:
     - Reads stdin up to **1 MiB** (`const MaxEmitStdin = 1 << 20`, `io.ReadAll(io.LimitReader(in, MaxEmitStdin))`).
     - Attempts `json.Unmarshal` into `map[string]any` (`raw`). If stdin is empty or not a JSON object, `raw` is `nil` (`payloadOK = false`) and normalization continues cleanly.
     - NEVER prints, logs, or formats raw stdin bytes to stdout, stderr, or errors (Constitution VII & X).
   - **Schema-1 Normalized Event (`NormalizedEvent`)**:
     ```json
     {
       "schema": 1,
       "cli": "claude",
       "moment": "tool_start",
       "session_id": "6f1c2a9e-...",
       "chat": "claude:6f1c2a9e-...",
       "source": "startup",
       "mid_turn": false,
       "idle": false,
       "cancelled": false,
       "pid": 48123,
       "observed_at": "2026-12-20T03:45:12.345Z",
       "raw": { ... }
     }
     ```
     Exact field rules:
     - `schema`: always `1`.
     - `cli`: `--cli` value.
     - `moment`: `--moment` value.
     - `session_id`: string extracted from `raw[def.Events.Payload.ChatField]` (empty `""` if definition/payload/`chat_field` absent, key missing, or value non-string).
     - `chat`: `"<cli>:<session_id>"` when `session_id != ""` AND `def != nil && def.ChatIDMatches(session_id)`, else `""`.
     - `source`: string extracted from `raw["source"]` (empty `""` if missing or non-string).
     - `mid_turn`: `true` when `moment == "session_start"` AND `source != ""` AND `def != nil && def.Events != nil && def.Events.Payload != nil && slices.Contains(def.Events.Payload.MidTurnSources, source)`, else `false`.
     - `idle`: when `moment == "idle"`:
       - If `def != nil && def.Events != nil && def.Events.Payload != nil && def.Events.Payload.IdleField != ""`: equals boolean value of `raw[idle_field]` (`false` when missing or non-bool).
       - Otherwise (`idle_field == ""`): `true`.
       - For all non-`idle` moments: `false`.
     - `cancelled`: `true` when `raw["terminationReason"]` is the string `"USER_CANCELED"`, else `false`.
     - `pid`: `*int` (integer PID or JSON `null` when undetermined). Resolved by walking ancestors starting from `os.Getppid()` up to **6 ancestors** (stopping if `pid <= 1` or cycle detected) and matching against `def.Process`:
       - Match rule (from `docs/memory/resolution/agent-cli-definitions.md` § `process`):
         - `comm` matches if `procComm` equals any entry in `def.Process.Comm` (which defaults to `[def.Process.Binary]` once flattened) OR `filepath.Base(cmdline[0]) == def.Process.Binary`.
         - `host` interpreter rule: when `def.Process.Host != ""` and `procComm == def.Process.Host`, matches when `len(cmdline) > 1` and `filepath.Base(cmdline[1]) == def.Process.Binary` (also checking `cmdline[0]` basename if no args).
       - Linux implementation (`pid_linux.go`): reads `/proc/<pid>/stat` (handling parens in `comm` via `strings.LastIndexByte(stat, ')')` to extract `comm` and `ppid`) and `/proc/<pid>/cmdline` (NUL-separated argv) — zero subprocesses, < 1 ms.
       - Non-Linux fallback (`pid_other.go`): bounded `ps -o ppid=,comm=,args= -p <pid>` lookup — zero external Go dependencies.
       - Testable via injectable ancestor-reader function so unit tests can verify multi-hop ancestor matching, `comm` aliases (`claude-code`, `antigravity`, `kimi-code`), `host` interpreter matching, depth limit (6), and `null` when unmatched without fragile OS process trees, plus binary integration test verifying real parent PID resolution!
     - `observed_at`: UTC timestamp formatted with millisecond precision (`"2006-01-02T15:04:05.000Z"`).
     - `raw`: `map[string]any` with `json:"raw,omitempty"` — included when stdin was a valid JSON object, omitted when stdin was empty or unparseable.
   - **Concurrent bounded fan-out**:
     - Marshals `NormalizedEvent` once to JSON + `'\n'`.
     - Spawns one goroutine per matching subscriber under a shared `sync.WaitGroup`.
     - Each goroutine creates `ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)` (`defer cancel()`), builds `cmd := exec.CommandContext(ctx, sub.Argv[0], sub.Argv[1:]...)`, calls `proc.Isolate(cmd)` for process-group isolation (kills child trees on timeout), leaves `cmd.Env = nil` (inherits caller environment so `$TMUX`, `$TMUX_PANE`, etc. pass straight through), sets `cmd.Stdin = bytes.NewReader(payload)`, `cmd.Stdout = io.Discard`, `cmd.Stderr = io.Discard`, and runs `cmd.Run()` discarding any error.
     - One failing, missing, or slow/hanging subscriber never blocks or affects any other subscriber; `emit` always exits `0`.
   - **No `net/http` or `crypto/tls`**: binary link-check test continues passing.

---

### Part 4 — Docs, Living Spec Matrix, Real-CLI Dry-Run Verification & Demo

1. **Documentation updates**:
   - `docs/specs/cli-support.md`: update lifecycle-hooks / relay capability description (`gig hooks install`, `subscribe`/`unsubscribe`, normalized `emit`).
   - `docs/site/clis.md`: update lifecycle hooks section with relay install / subscribe / emit details.
   - `docs/site/skill.md` + run `just sync-skill` to sync embedded `src/cmd/gig/skill.md`.
   - `README.md`: update lifecycle hooks quick-reference (`gig hooks install`, `subscribe`/`unsubscribe`, `status`).
2. **Real-CLI dry-run verification**:
   - Verify `gig hooks install --dry-run` against all 7 installed CLIs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`) without modifying real `~/.config/gig/` or real agent configs.
3. **PR Evidence**:
   - Add committed `docs/demos/hooks-relay.demo` and generate transcript via `just demo hooks-relay --before` showing bare `gig hooks install`, `--adopt`, `gig hooks subscribe`/`unsubscribe`, `gig hooks status`, `gig hooks emit` normalized fan-out, and `gig doctor`.

## Affected Memory

- `resolution/lifecycle-events`: (modify) Document gig-owned relay install (`gig-events:gig`, `events.d/gig.yaml`, `ResolveGigBinary`), `--adopt <tool>` with Codex `config_flag` ownership transfer, default `gig hooks rm` (`--by gig`), `subscribers.d/<tool>.yaml` store, `gig hooks subscribe`/`unsubscribe`, `gig hooks emit` never-fail contract, schema-1 normalized payload, `process:` ancestor PID walk, concurrent 5 s isolated fan-out, `status` subscribers list, and `doctor` `hook-sub:<tool>` rows.
- `cli/commands`: (modify) Document `gig hooks install` default relay mode & `--adopt`, default `gig hooks rm`, new subcommands `gig hooks subscribe`, `gig hooks unsubscribe`, and hidden `gig hooks emit`, updated `gig hooks status` output/exit code, and `gig doctor` `hook-sub:<tool>` checks.
- `cli/json-envelope`: (modify) Document `gig hooks subscribe --json`, `gig hooks unsubscribe --json`, updated `gig hooks install --json` (`adopted`), updated `gig hooks status --json` (`{clis, subscribers}`), `gig hooks emit` schema-1 normalized stdin payload delivered to subscribers, and `gig doctor --json` `hook-sub:<tool>` rows.

## Impact

- **New files**:
  - `src/internal/events/subscribers.go` + `subscribers_test.go`
  - `src/internal/events/emit.go` + `emit_test.go`
  - `src/internal/events/pid_linux.go`, `src/internal/events/pid_other.go` + `pid_test.go`
  - `src/cmd/gig/events_relay_test.go` (binary integration tests for subscribe/unsubscribe, default install + `--adopt`, default rm, emit normalization/fan-out/timeout/never-fail/env-passthrough/zero-leak, status subscribers, doctor `hook-sub:<tool>`)
  - `docs/demos/hooks-relay.demo`
- **Modified files**:
  - `src/internal/events/events.go` (relay constants, `ResolveGigBinary`, `--adopt` logic & Codex `config_flag` transfer)
  - `src/internal/doctor/events.go` (`CheckHookSubPrefix = "hook-sub:"` subscriber checks)
  - `src/internal/render/render.go` (`EventsStatus` rendering CLI hooks + Subscribers section)
  - `src/cmd/gig/events.go` (bare `install` default + `--adopt`, bare `rm` default, `subscribe`, `unsubscribe`, hidden `emit`, updated `status`)
  - `src/cmd/gig/events*_test.go` (update existing `status --json` assertions to read `result.clis`)
  - `src/cmd/gig/complete.go` (if subcommand/flag completion needs updates for `subscribe`/`unsubscribe`/`--moments`)
  - `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, `src/cmd/gig/skill.md`, `README.md`
- **Dependencies**: Zero new Go dependencies; no `net/http` or `crypto/tls` (existing binary link-check test enforced).
- **Constitution compliance**: Principles I (stateless short-lived relay, no daemon), II (schema-1 JSON envelopes, exit codes), III (fail-open reads), IV (caller-neutral), V (all per-CLI payload/process facts driven by YAML definitions), VII & X (never print/log raw hook stdin), VIII (thin Cobra commands, binary tests), IX (tests committed before implementation), XI (writes to CLI configs strictly through `gig hooks install` with `gig-events:gig` mark; `subscribers.d/` writes strictly inside `~/.config/gig/`).

## Open Questions

None — all architectural and contract decisions are bound by `fab/plans/sahil/26-12-20-gig-hooks-relay.md` (Decisions and Rules).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Default bare `gig hooks install` installs `gig-events:gig` invoking `[<resolved-gig-bin>, "hooks", "emit", "--cli", "{cli}", "--moment", "{moment}"]` recorded in `events.d/gig.yaml`, preferring `exec.LookPath(os.Args[0])` (abs without resolving symlinks) with `os.Executable()` fallback | Explicitly specified in plan Decisions and R2 contract §1 | S:95 R:85 A:95 D:95 |
| 2 | Certain | `--adopt <tool>` (repeatable, rejecting `gig`) removes legacy `gig-events:<tool>` entries alongside writing `gig-events:gig`, transfers `codex_config_enabled`/`codex_config_prev` ownership to `events.d/gig.yaml` without toggling `config.toml`, and deletes `events.d/<tool>.yaml` when no `--cli` filter is set (unless `--dry-run`) | Explicitly specified in plan Decisions and R2 contract §1 | S:95 R:85 A:95 D:95 |
| 3 | Certain | Subscribers live strictly in `~/.config/gig/subscribers.d/<tool>.yaml` (`{argv, moments, clis}`), managed by `gig hooks subscribe` / `unsubscribe` with zero agent CLI config edits; `subscribe` rejects `--by gig` and validates moments against `clis.Moments` | Explicitly specified in plan Decisions and R2 contract §2 | S:95 R:90 A:95 D:95 |
| 4 | Certain | `gig hooks emit --cli <cli> --moment <moment>` is stateless, never fails (always exits 0, unknown flags ignored, stdout/stderr silent), honors `GIG_HOOKS_DISABLED` and CLI `disable_env`, short-circuits with zero stdin/proc work when no subscriber matches, reads at most 1 MiB stdin, normalizes to schema-1 JSON with 6-ancestor `def.Process` PID walk, and fans out concurrently with 5 s timeout, `proc.Isolate`, discarded stdio, and inherited caller env | Explicitly specified in plan Decisions and R2 contract §3 | S:95 R:85 A:95 D:95 |
| 5 | Confident | `gig hooks status --json` wraps `result` as `{"clis": [...StatusRow...], "subscribers": [...SubscriberStatus...]}` (both non-null arrays), updating existing status tests to read `result.clis`, and exits 1 when any installed CLI row is stale/dangling OR any subscriber is not runnable | Plan R2 contract §2 specifies "`status` reports both the CLI hook rows (`clis` / existing rows) AND a `subscribers` list"; `envelope.Success` puts all payload inside `result`, and exiting 1 on dangling subscribers matches existing dangling-hook status semantics | S:80 R:70 A:85 D:75 |
| 6 | Confident | `gig hooks emit` is registered as a `Hidden: true` subcommand on `hooksCmd()` and normalizes `idle` as a JSON `bool` (`true` for ordinary `idle`, boolean value of `raw[idle_field]` defaulting `false` when `idle_field` is set, `false` for non-idle moments) | Plan R2 §3 notes "(hidden from bare help or clearly documented as internal hook entrypoint)" and specifies `idle` is "omitted/false for non-idle moments"; a non-nullable `bool` gives downstream consumers a uniform type | S:70 R:75 A:80 D:70 |
| 7 | Confident | Legacy `gig hooks install --by <tool> -- <argv…>` rejects `--by gig` and rejects `--adopt` with exit 2; `gig hooks subscribe --cli <name>` validates `<name>` against loaded definitions (exit 1 with near-miss suggestion) | Prevents clobbering `gig`'s own relay mark or mixing relay-only `--adopt` with legacy direct installs; `--cli` validation matches `gig hooks ls` and `gig hooks install --cli` | S:65 R:75 A:80 D:75 |
| 8 | Confident | `gig doctor` emits `hook-sub:<tool>` rows inside `captureEventsChecks` immediately after `hooks:<cli>`, warning (never failing) when `argv[0]` is not runnable and/or when `gig` relay hooks are not installed | Plan R2 §2 specifies "`gig doctor` adds a `hook-sub:<tool>` check for each subscriber (warns if `argv[0]` is not runnable; warns if subscribers exist while `gig` relay hooks are not installed)"; grouping in `captureEventsChecks` matches existing `hooks:<cli>` non-fatal Warn pattern | S:75 R:75 A:80 D:75 |

8 assumptions (4 certain, 4 confident, 0 tentative, 0 unresolved).
