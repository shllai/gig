# gig Hooks Relay — `gig hooks`, `gig context`, and Normalized Event Subscriptions

> Plan doc, written 2026-12-20 from a design discussion in `gig`. Built against `gig` `v0.6.0`
> (`feaa459`, constitution `1.10.0`). Turns `gig` into the single owner of agent CLI lifecycle
> hook installation, payload normalization, and fan-out — so downstream tools (`hexokit`, `tu`,
> `fab`, user scripts) subscribe to `gig` once instead of writing into 7 agent CLI configs.
>
> Companion follow-on work in `hexokit` will migrate `xk agent setup` / `xk agent hook` onto
> `gig hooks subscribe --by hexokit` and `gig context add` after **RG** (`v0.7.0`) releases.

**Your involvement.** None until **RG** (`just release minor` for `v0.7.0`). The Constitution XI
patch wording in **R1** is pre-approved below, and both steps (**R1 → R2**) run **unattended** in
`merge-auto` mode.

---

## Problem

1. **Unintuitive command naming.** Today `gig hook` (singular) means preset context providers
   (`xk gig-context`), while agent lifecycle hooks live under `gig events`. Humans naturally reach
   for `gig hooks install` ("hooks aren't working? try `gig hooks install`"), and `gig context` is
   far clearer for preset context providers.
2. **Duplicated agent-config writes & churn.** Today `gig events install --by hexokit -- xk agent hook …`
   writes `hexokit`'s command directly into all 7 agent CLI configs. Every new consumer adds 7 more
   entries; whenever `gig` adds a moment or changes its wrapper (as in `v0.6.0`), every tool's
   installed entries go `stale` across all 7 CLIs and users must re-run tool setup and restart
   every running agent session.
3. **Per-CLI payload quirks leak into callers.** Every consumer has to accept `--chat-field`,
   `--mid-turn-sources`, and `--idle-field`, parse 7 different raw CLI hook payloads, and handle
   quirks like `agy`'s `fullyIdle` / `USER_CANCELED` or Codex's mid-turn `compact` source — per-CLI
   knowledge that belongs inside `gig` (Constitution V).

---

## Goal

```
gig context ls | add hexokit -- xk gig-context | rm hexokit
gig hooks install [--adopt hexokit]                 # installs gig's single relay hook into all 7 CLIs
gig hooks subscribe --by hexokit -- xk agent hook   # writes ONLY ~/.config/gig/subscribers.d/hexokit.yaml
gig hooks unsubscribe --by hexokit                  # zero agent CLI config edits, zero agent restarts
gig hooks status                                    # CLI hook install state + registered subscribers
gig hooks rm                                        # removes gig's hooks (and reverts Codex config_flag if gig enabled it)
```

When any agent CLI fires a hook, it runs `gig hooks emit --cli <cli> --moment <moment>`. `gig`
reads the raw payload on stdin, normalizes all per-CLI fields (including resolving the live agent
`pid` from `process:` facts), and pipes one canonical **schema-1 JSON event** to every matching
subscriber in `~/.config/gig/subscribers.d/*.yaml` — short-lived, stateless, zero daemon
(Constitution I), and strictly never-failing (always exits `0`).

---

## Decisions (do not reopen at intake)

| Decision | Choice |
|---|---|
| **Command naming (Option A)** | Agent lifecycle hooks move to **`gig hooks`** (`ls`, `install`, `rm`, `status`, `subscribe`, `unsubscribe`, `emit`). Preset context providers move to **`gig context`** (`ls`, `add`, `rm`). |
| **Backward-compatible aliases** | Keep **`gig hook`** as a hidden alias for `gig context` and **`gig events`** as a hidden alias for `gig hooks` so existing `hexokit` installs never break before migrating. |
| **Directory separation (zero collision)** | Context providers (`gig context`) write to **`~/.config/gig/context.d/<name>.yaml`** with transparent read-time fallback to legacy `~/.config/gig/hooks.d/<name>.yaml` (`add` migrates & cleans legacy duplicate; `rm` removes from both). Lifecycle subscribers (`gig hooks subscribe`) write strictly to **`~/.config/gig/subscribers.d/<tool>.yaml`**. CLI hook install records remain in **`~/.config/gig/events.d/`** (`events.d/gig.yaml` for gig's own relay install; legacy `events.d/<tool>.yaml` remains readable for `status`, `rm`, and `--adopt`). |
| **Install default vs legacy `--by`** | Bare `gig hooks install` (no `--by`, no `-- <argv>`) installs `gig`'s own relay entry marked `gig-events:gig`. Legacy `gig hooks install --by <tool> -- <argv…>` (and `gig events install --by …`) continues to work during transition. |
| **Adoption flag** | `gig hooks install --adopt <tool>` (repeatable) atomically removes legacy `gig-events:<tool>` entries from each CLI's config (and deletes `events.d/<tool>.yaml`, transferring `codex_config_enabled` ownership to `events.d/gig.yaml` if needed) as it writes `gig`'s own relay entries. |
| **Daemonless relay (Constitution I)** | `gig hooks emit` is a short-lived single invocation (~5–15 ms Go startup), reads `subscribers.d/*.yaml`, normalizes stdin, invokes matching subscribers concurrently (bounded 5 s timeout, process-group isolated), and exits `0`. No background daemon, no `net/http`. |
| **Never-fail & zero-leak contract** | `gig hooks emit` MUST ALWAYS exit `0`, discard subscriber stdout/stderr, never print or log raw hook stdin (Constitution VII & X), and honor `GIG_HOOKS_DISABLED` in both the wrapper and `emit` itself. |
| **Normalized event payload** | Schema-1 JSON object delivered on subscriber stdin carrying `cli`, `moment`, `chat`, `session_id`, `mid_turn`, `idle`, `cancelled`, `pid`, `observed_at`, `source`, and `raw` (parsed JSON object if stdin was valid JSON, else omitted). |
| **Constitution XI patch (pre-approved)** | Patch `fab/project/constitution.md` (`1.10.0 → 1.10.1`) in **R1** to name `gig hooks` (with `gig events` alias) alongside `gig mcp`, and note that `gig hooks install` marks its own relay entries with `gig` (`gig-events:gig`). |

---

## Reference: the contracts

### R1 — `gig context` + `gig hooks` Rename & Compatibility Aliases

1. **Context providers (`gig context`)**:
   - New visible root command `gig context` with subcommands `ls`, `add <name> -- <argv…>`, `rm <name>` (same flags, JSON schema-1 output, exit codes, and 300 ms runtime contract as `gig hook`).
   - Storage:
     - Primary directory: `~/.config/gig/context.d/<name>.yaml`.
     - Read path (`hooks.Load` / `context.Load`): reads `context.d/*.yaml` first, then falls back to any `<name>.yaml` in legacy `~/.config/gig/hooks.d/` whose `<name>` is not already in `context.d/`. Sorted by name.
     - `gig context add <name> -- <argv…>`: writes `context.d/<name>.yaml` atomically; if legacy `hooks.d/<name>.yaml` exists, removes it best-effort so no duplicate remains.
     - `gig context rm <name>`: removes from `context.d/` and/or legacy `hooks.d/`; exit 1 only when absent from both.
   - Hidden alias: `gig hook` remains registered (hidden from top-level help / roster, or marked deprecated alias pointing to `gig context`) with identical `ls|add|rm` behavior so existing `xk agent setup` and `xk doctor` calls to `gig hook ls|add|rm` pass unchanged.
   - `gig doctor`: reports `context.d/` (and notes legacy `hooks.d/` entries if any exist).

2. **Lifecycle hooks (`gig hooks`)**:
   - Promote `eventsCmd()` to primary command `gig hooks` (`Use: "hooks"`), keeping `events` as a hidden Cobra alias (`Aliases: []string{"events"}` or hidden alias command so `gig events ls|install|rm|status` continues working byte-identically!).
   - Update `gig doctor` check labels (`hooks:<cli>` or keep backward-compatible display — ensure JSON `name` stays clean and documented in `docs/memory/cli/json-envelope.md`).
   - Ensure `gig role add` / `gig alias add` reserve both `context`, `hooks`, `hook`, and `events` as command names (`names_test.go`).
   - Patch `fab/project/constitution.md` (`1.10.0 → 1.10.1`) Principle XI wording (`gig hooks` / `gig events` alias).

---

### R2 — `gig`-Owned Hook Relay (`install` default, `subscribe`, `unsubscribe`, `emit`)

1. **Bare `gig hooks install` (gig-owned relay mode)**:
   - Signature:
     ```
     gig hooks install [--cli C]… [--adopt <tool>]… [--dry-run] [--json]
     gig hooks install --by <tool> [--cli C]… [--dry-run] [--json] -- <argv…>   # legacy direct mode
     ```
   - When `--by` and `-- <argv…>` are both omitted:
     - Installs under tool mark `gig` (`gig-events:gig`), recorded in `~/.config/gig/events.d/gig.yaml`.
     - Resolves gig's executable path once at install time: prefer `exec.LookPath(os.Args[0])` when `os.Args[0]` resolves cleanly (so in-place upgrades via `shll`/Homebrew symlink stay valid), falling back to `os.Executable()`.
     - Default relay argv: `[<gig-bin>, "hooks", "emit", "--cli", "{cli}", "--moment", "{moment}"]`.
     - Uses the exact same 6 built-in installers, `disable_env` (`GIG_HOOKS_DISABLED`), observer contract, path/symlink safety, and Codex `config.toml` `config_flag` auto-enable/revert logic!
   - When `--adopt <tool>` is passed (one or more times):
     - For each targeted CLI, removes legacy `gig-events:<tool>` entries before/alongside writing `gig-events:gig`.
     - If `events.d/<tool>.yaml` held `codex_config_enabled: true`, transfers `codex_config_enabled` / `codex_config_prev` ownership cleanly to `events.d/gig.yaml` without toggling `config.toml` off and back on.
     - Removes `events.d/<tool>.yaml` once all CLIs (no `--cli` filter) are adopted (unless `--dry-run`).
     - Rejects `--adopt gig` (usage error, exit 2).
   - Bare `gig hooks rm [--cli C]… [--dry-run] [--json]` (without `--by`) defaults `--by` to `gig`, removing `gig-events:gig` entries (and reverting Codex `config.toml` if `gig` enabled it and no other marked tools remain). `gig hooks rm --by <tool>` continues removing `<tool>`'s entries.

2. **Subscriber management (`gig hooks subscribe` / `unsubscribe`)**:
   - Storage: `~/.config/gig/subscribers.d/<tool>.yaml` (strictly under gig's config root — **never touches any agent CLI config**!):
     ```yaml
     argv:
       - /home/ubuntu/.local/share/shll/bin/xk
       - agent
       - hook
       - --gig-event
     moments: []          # optional allowlist; empty means all moments
     clis: []             # optional allowlist; empty means all CLIs
     ```
   - `gig hooks subscribe --by <tool> [--moments m1,m2] [--cli C]… [--json] -- <argv…>`:
     - Validates `<tool>` (CLI-name grammar, rejects `"gig"`), validates every moment against `clis.Moments`, validates non-empty argv with no control characters.
     - Atomically writes `~/.config/gig/subscribers.d/<tool>.yaml` (idempotent replacement for `<tool>`).
     - Does **not** require `gig hooks install` to have run yet (prints a helpful hint/warning in human mode and `"hooks_installed": false` in JSON if `events.d/gig.yaml` is absent).
   - `gig hooks unsubscribe --by <tool> [--json]`:
     - Deletes `~/.config/gig/subscribers.d/<tool>.yaml`; exit 1 if not subscribed.
   - `gig hooks ls [--json]` & `gig hooks status [--json]`:
     - `status` reports both the CLI hook rows (`clis` / existing rows) AND a `subscribers` list (`{tool, argv, moments, clis, runnable, detail}`) checking `exec.LookPath(argv[0])`!
     - `gig doctor` adds a `hook-sub:<tool>` check for each subscriber (warns if `argv[0]` is not runnable; warns if subscribers exist while `gig` relay hooks are not installed).

3. **Stateless event relay (`gig hooks emit`)**:
   - Signature (hidden from bare help or clearly documented as internal hook entrypoint):
     `gig hooks emit --cli <cli> --moment <moment>`
   - **Never-fail contract**:
     - `ArbitraryArgs`, `SilenceUsage: true`, `SilenceErrors: true`, `FParseErrWhitelist.UnknownFlags: true`, custom flag error handler returning nil — **every code path exits `0`**.
     - If `GIG_HOOKS_DISABLED` (or the CLI's `events.disable_env`) is non-empty, returns immediately (exit 0).
     - If `~/.config/gig/subscribers.d/` has no matching subscribers, exits `0` immediately without reading stdin or walking `/proc` (zero wasted work!).
   - **Payload normalization** (`src/internal/events/emit.go`):
     - Reads stdin up to **1 MiB** (`io.LimitReader`). Parses JSON object if valid (`payloadOK`). Never prints or logs stdin bytes.
     - Loads the CLI's flattened `clis.Definition` (fail-open).
     - Builds one canonical **schema-1 JSON event**:
       ```json
       {
         "schema": 1,
         "cli": "claude",
         "moment": "tool_start",
         "session_id": "6f1c2a9e-...",
         "chat": "claude:6f1c2a9e-...",
         "source": "startup",
         "mid_turn": false,
         "idle": true,
         "cancelled": false,
         "pid": 48123,
         "observed_at": "2026-12-20T03:45:12.345Z",
         "raw": { ... }
       }
       ```
       Field rules:
       - `session_id`: string extracted from `raw[events.payload.chat_field]` (empty if missing or non-string).
       - `chat`: `"<cli>:<session_id>"` when `session_id` is non-empty and matches `def.ChatIDMatches(session_id)`, else `""`.
       - `source`: string extracted from `raw["source"]` (if present).
       - `mid_turn`: `true` when `moment == "session_start"` and `source` is in `events.payload.mid_turn_sources`.
       - `idle`: when `moment == "idle"` and `events.payload.idle_field != ""` (e.g. agy's `fullyIdle`), equals the boolean value of `raw[idle_field]` (false when missing/non-bool); `true` for ordinary `idle` without `idle_field`; omitted/false for non-idle moments.
       - `cancelled`: `true` when `raw["terminationReason"] == "USER_CANCELED"` (agy cancel signal).
       - `pid`: live agent process PID resolved by walking `os.Getppid()` up to 6 ancestors and matching `def.Process` (`binary`, `comm`, `host` interpreter rule), or `null` when undetermined. Implemented using `/proc/<pid>/stat` + `/proc/<pid>/cmdline` on Linux and `ps` fallback on non-Linux — zero external dependencies, fast (< 1 ms on Linux).
       - `raw`: the parsed raw JSON object when stdin was valid JSON (omitted when stdin was empty or unparseable).
   - **Fan-out**:
     - Filters subscribers in `subscribers.d/` (sorted by tool name) by optional `moments` and `clis` allowlists.
     - Invokes all matching subscribers **concurrently** via `exec.CommandContext` with a **5 s timeout**, process-group isolation (`internal/proc`), inheriting the caller's environment (so `$TMUX`, `$TMUX_PANE`, etc. pass straight through!), passing the marshaled schema-1 JSON + `\n` on stdin, and routing subscriber stdout & stderr to `io.Discard`.
     - One failing, missing, or slow subscriber never blocks or affects any other subscriber, and `emit` still exits `0`.

---

## Rules for the operator executing this plan

1. **Plan path.** `/home/ubuntu/code/shllai/gig/fab/plans/sahil/26-12-20-gig-hooks-relay.md`
   (`fab/plans/sahil/26-12-20-gig-hooks-relay.md` in the `gig` repo).
2. **Serial execution, unattended.** Run **R1 → R2** one fab change per step in a fresh worktree on
   `main`. No human pause gates; the Constitution XI patch in R1 is pre-approved above.
3. **Tests first (Constitution IX).** Every part writes and commits failing tests (`test:`) before
   implementation. All command tests run the built binary under a temporary `HOME` and fake CLIs on
   a temporary `PATH`.
4. **No `net/http` or `crypto/tls`.** Existing binary link-check test MUST continue passing.
5. **Verify against the real installed CLIs.** Verify `gig hooks install --dry-run` against all 7
   installed CLIs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`). Never modify the
   real `~/.config/gig/` or real agent configs during tests.
6. **Docs & living spec matrix.** Every step MUST update:
   - `docs/specs/cli-support.md`
   - `docs/site/clis.md`
   - `docs/site/skill.md` + `just sync-skill`
   - `README.md`
   - `docs/memory/` via `/fab-continue` hydrate
7. **PR evidence.** Each step includes a committed `docs/demos/<name>.demo` transcript generated via
   `just demo <name> --before`.
8. **Scope boundary.** Do not edit `hexokit` or `fab-kit` in this plan.

---

## Steps and dependencies

| ID | Step | Depends on | Size | Gate |
|---|---|---|---|---|
| **R1** | Rename `gig hook` → `gig context` (`context.d/` + legacy `hooks.d/` fallback) and `gig events` → `gig hooks` (with hidden aliases + Constitution XI patch `1.10.0 → 1.10.1`) | — | M | pre-approved |
| **R2** | `gig`-owned hook relay: default `gig hooks install` (`--adopt`), `gig hooks subscribe` / `unsubscribe` (`subscribers.d/`), stateless normalized `gig hooks emit` (with `process:` PID walk), status & doctor rows | R1 | L | — |
| **RG** | Release `gig v0.7.0` (`just release minor`) | R2 merged | S | **user action** |

```
R1 ──▶ R2 ──▶ RG
```

---

## Briefs

### R1 — `gig context` + `gig hooks` Rename & Compatibility Aliases

Three parts, in order:

- **Part 1 — Constitution XI patch & `gig context` (`context.d/` + `hooks.d/` fallback).**
  Patch `fab/project/constitution.md` (`1.10.0 → 1.10.1`) so Principle XI names `gig hooks` (with
  `gig events` alias) alongside `gig mcp`. Update `src/internal/hooks/` to read `context.d/` with
  fail-open fallback to legacy `hooks.d/`, write new entries to `context.d/` (removing legacy
  `hooks.d/<name>.yaml` if present), and remove from both on `rm`. Expose `gig context ls|add|rm`
  and keep `gig hook` as a hidden backward-compatible alias.
- **Part 2 — `gig hooks` primary command + hidden `gig events` alias.**
  Promote `eventsCmd` to `hooks` (`gig hooks ls|install|rm|status`) with hidden `events` alias so
  every `gig events …` invocation stays byte-compatible. Reserve `context`, `hooks`, `hook`, and
  `events` in role/alias name checks (`names_test.go`), update shell completions and `gig doctor`.
- **Part 3 — Docs & demo.**
  Update `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md` (`just sync-skill`),
  `README.md`, and add `docs/demos/hooks-context-rename.demo`.

Behavior to test: `gig context add/ls/rm` writes to `context.d/`; a legacy file in `hooks.d/` is
still loaded by `gig context ls` and `gig who`; `gig context add` on the same name migrates it to
`context.d/` and removes the legacy copy; `gig hook ls|add|rm` still works identically; `gig hooks`
and `gig events` both work identically; `gig role add hooks` and `gig role add context` are refused.

---

### R2 — `gig`-Owned Hook Relay (`install` default, `subscribe`/`unsubscribe`, `emit`)

Four parts, in order:

- **Part 1 — Subscriber store (`subscribers.d/`) + `gig hooks subscribe` / `unsubscribe`.**
  Implement fail-open atomic subscriber storage under `~/.config/gig/subscribers.d/<tool>.yaml`
  (`argv`, optional `moments`, optional `clis`). Add `gig hooks subscribe --by <tool> [--moments …]
  [--cli …] -- <argv…>` and `gig hooks unsubscribe --by <tool>`, plus `subscribers` reporting on
  `gig hooks status` and `hook-sub:<tool>` rows on `gig doctor`. Zero edits to any agent CLI config.
- **Part 2 — Default `gig hooks install` (gig-owned relay) & `--adopt`.**
  Make bare `gig hooks install` (no `--by`, no `-- <argv>`) install `gig-events:gig` invoking
  `<resolved-gig-bin> hooks emit --cli {cli} --moment {moment}` across installed CLIs, recorded in
  `events.d/gig.yaml`. Implement `--adopt <tool>` (removing legacy `gig-events:<tool>` entries and
  cleanly transferring Codex `codex_config_enabled` ownership to `events.d/gig.yaml` when held).
  Default bare `gig hooks rm` to `--by gig`. Keep legacy `--by <tool> -- <argv…>` working.
- **Part 3 — Stateless normalized `gig hooks emit` + ancestor PID walk.**
  Implement `src/internal/events/emit.go` and `gig hooks emit --cli <cli> --moment <moment>`:
  never-fail exit-0 contract, `GIG_HOOKS_DISABLED` guard, zero-subscriber fast path, 1 MiB bounded
  stdin read, schema-1 normalization (`chat_field`, `mid_turn_sources`, `idle_field`, `cancelled`,
  `pid` ancestor walk using `def.Process` via `/proc` on Linux / `ps` fallback), concurrent 5 s
  bounded fan-out to matching subscribers with stdout/stderr discarded and caller env preserved.
- **Part 4 — Docs & demo.**
  Update `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md` (`just sync-skill`),
  `README.md`, and add `docs/demos/hooks-relay.demo`.

Behavior to test: bare `gig hooks install` writes `gig-events:gig` entries for all installed CLIs;
`--adopt hexokit` removes legacy `gig-events:hexokit` entries and transfers Codex `config_flag`
ownership cleanly; `gig hooks subscribe` writes only `subscribers.d/<tool>.yaml` and touches zero
CLI configs; `gig hooks emit` normalizes Claude/Codex/agy/pi payloads (including `mid_turn`,
`idle` gated on `fullyIdle`, `cancelled`, `chat` id validation, and `pid`), fans out to multiple
subscribers concurrently, filters by `moments`/`clis`, preserves `$TMUX_PANE`, survives bad JSON /
missing subscriber / hanging subscriber / unknown flags while ALWAYS exiting `0`, honors
`GIG_HOOKS_DISABLED`, and never leaks raw stdin to stdout/stderr; binary-link test passes (no
`net/http`).

---

## Parked & Follow-on Work

- **Companion `hexokit` plan (post-`v0.7.0`)**: migrate `xk agent setup` to `gig hooks install --adopt hexokit`
  + `gig hooks subscribe --by hexokit -- xk agent hook --gig-event` + `gig context add`; simplify
  `xk agent hook` to read gig's normalized schema-1 event and handle `compact`, `subagent_start`,
  and `subagent_end`; then adopt `v0.6.0` features (`meta`, `auth`, `clis install|upgrade`,
  cumulative `chat stats`, `quota`, `--approval`, `mcp`, `run --stream`).
- **Removing hidden aliases (`gig hook`, `gig events`, legacy `hooks.d/` fallback)**: consider after
  one full release cycle once `hexokit` has migrated.

## Non-goals

- No background daemon or persistent socket for hook delivery (Constitution I).
- No `net/http` or `crypto/tls` in the `gig` binary.
- No changes to `hexokit` or `fab-kit` in this plan.
