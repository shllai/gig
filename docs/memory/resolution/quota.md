---
type: memory
description: "Strictly local, non-secret quota and rate-limit readers in src/internal/quota: Codex rollout rate_limits scanner, bounded isolated quota.argv runner, fail-open Result/Window contract, and Constitution III/VII network and credential boundaries."
---
# Quota Readers

**Domain**: resolution

## Overview

`src/internal/quota` evaluates strictly local, non-secret quota and rate-limit snapshots declared by a CLI definition's `quota` key ([agent-cli-definitions](/resolution/agent-cli-definitions.md#requirement-quota)). It never reads credential files, never makes network requests (`net/http` and `crypto/tls` are never linked), and is never called on the resolve path (`who`, `start`, `run`) per Constitution III and VII. The CLI surface is documented in [commands](/cli/commands.md#requirement-gig-quota-cli) and [json-envelope](/cli/json-envelope.md#requirement-gig-quota-result).

## Requirements

### Requirement: `CheckAll` and `CheckOne` contract
`quota.CheckAll(ctx, defs, installed)` SHALL evaluate `CheckOne` concurrently across all definitions and return `[]Result` in `defs` order. Each `Result` is `{cli, available, windows, reset_at?, note?}`, where `windows` is always initialized to a non-nil slice (`[]` in JSON when empty) and each `Window` is `{name, used_percent?, window_minutes?, reset_at?}`.

1. When `def.Quota == nil`, `CheckOne` returns `{CLI: def.Name, Available: false, Windows: []Window{}, Note: "no local non-secret quota source"}`.
2. When `def.Quota.Reader == clis.QuotaReaderCodex`, `CheckOne` runs the built-in local Codex rollout reader (`checkCodex`).
3. When `len(def.Quota.Argv) > 0`, `CheckOne` skips un-installed CLIs (`installed != nil && !installed(def)`) with `{Available: false, Windows: []Window{}, Note: "not installed"}`, and otherwise runs `checkArgv`.

### Requirement: Built-in `codex` rollout `rate_limits` reader
`checkCodex` SHALL resolve the Codex root (`$CODEX_HOME` when non-empty, else `$HOME/.codex`) and walk `<root>/sessions/<Y>/<M>/<D>/rollout-*.jsonl` via literal `os.ReadDir` calls (never globbing `$CODEX_HOME`), filtering regular files and sorting newest first by modification time. It inspects up to the 5 newest rollout files' last `2 MiB` tail (opened with `O_RDONLY|syscall.O_NONBLOCK` and checked via `f.Stat().Mode().IsRegular()`), selecting the newest rollout containing an `event_msg` `token_count` record with non-nil `payload.rate_limits` having at least one window (`primary` or `secondary`):

- Maps `primary` and (when present) `secondary` windows into `Window` entries (`used_percent` rounded to 1 decimal place, `window_minutes`, and RFC 3339 UTC `reset_at` from positive `resets_at` epoch seconds).
- Sets top-level `ResetAt` to the earliest non-empty window `ResetAt`.
- Sets `Note` to `"plan: " + plan_type` when `plan_type` is non-empty, and never inspects `auth.json` or echoes `credits` / balance strings.
- Returns `{Available: false, Windows: []Window{}, Note: "no local rate-limit snapshot found"}` when no rollout carries a snapshot.

#### Scenario: Newest rollout has no snapshot yet
- **GIVEN** a newer Codex rollout file with only `session_meta` and an older rollout file carrying `payload.rate_limits`
- **WHEN** `quota.CheckOne` runs for `codex`
- **THEN** it inspects the newest files in order and returns the older rollout's `rate_limits` snapshot with `available: true`

### Requirement: Bounded fail-open `quota.argv` runner
`checkArgv` SHALL run `def.Quota.Argv` directly (no shell) under `CheckTimeout = 3 * time.Second`, process-group isolation via `proc.Isolate` (`WaitDelay = 100 * time.Millisecond`), `io.Discard` on stderr, and a `1 MiB` stdout cap (`limitedWriter`). It unmarshals stdout into `{windows, reset_at?, note?}`, keeping only windows with non-empty `name` and deriving top-level `reset_at` from the earliest window when omitted.

On non-zero exit, missing binary, timeout, > `1 MiB` stdout, or invalid JSON, `checkArgv` fails open with `Available: false`, `Windows: []Window{}`, and a concise static `Note` (`"quota command timed out"`, `"not installed"`, `"quota command failed"`, `"quota output exceeded 1 MiB"`, or `"invalid quota JSON"`), never echoing raw stdout or stderr.

#### Scenario: Failing `quota.argv` never leaks raw output
- **GIVEN** a custom CLI with `quota: { argv: ["tool", "quota"] }` whose binary prints secret text to stdout/stderr and exits `1`
- **WHEN** `quota.CheckOne` runs
- **THEN** it returns `available: false`, `windows: []`, and `note: "quota command failed"` with no secret text

## Design Decisions

### Local-only rollout snapshot for Codex quota
**Decision**: Ship `quota: { reader: codex }` reading `payload.rate_limits` from the tail of the newest local Codex rollout file, leaving `quota:` unset on the other 6 shipped CLIs while supporting `quota: { argv: [...] }` for custom/user CLIs.
**Why**: Codex is the only shipped CLI that persists a non-secret rate-limit snapshot locally without reading OAuth tokens or calling provider HTTP APIs (Constitution VII and zero-`net/http` invariant).
**Rejected**: Calling provider quota HTTP APIs with local OAuth tokens (violates Constitution VII and links `net/http`/`crypto/tls`); guessing an unverified JSON schema for `agy usage --json` (returned no quota summary on live check).
*Introduced by*: 261219-0pqq-cumulative-chat-stats-local-quota
