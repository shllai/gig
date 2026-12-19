---
type: memory
description: "Stateless ACP v1 stdio JSON-RPC 2.0 client in src/internal/acp: process-group isolation via proc.Isolate, os.Pipe stdio with bounded stderr and 16 MiB line reader, closing-channel deadlock guard, initialize/session/new/prompt/cancel lifecycle, approval-aware permission handling, dual-schema model extraction, and schema-1 NDJSON StreamWriter."
---
# ACP Client

**Domain**: resolution

## Overview

`src/internal/acp` (`client.go`, `protocol.go`, `stream.go`) implements a stateless stdio JSON-RPC 2.0 client for Agent Client Protocol v1 (`protocolVersion: 1`). It runs zero daemon, keeps zero cross-invocation state (Constitution I), and imports neither `net/http` nor `crypto/tls`. Both `discover: { reader: acp }` ([model-discovery](/resolution/model-discovery.md)) and `gig run --stream` ([commands](/cli/commands.md)) use it directly.

## Requirements

### Requirement: Stateless stdio transport and process-group teardown
`acp.Start(ctx, path, argv, env, cwd)` SHALL spawn a single ACP child process isolated in its own process group (`proc.Isolate(cmd)` with `Setpgid: true` and `-pid` SIGKILL on context cancellation) and `WaitDelay = 100ms`:

- **Dedicated `os.Pipe()` stdio**: `Start` creates `os.Pipe()` pairs for stdin (`stdinR`, `stdinW`) and stdout (`stdoutR`, `stdoutW`), closes already-opened descriptors if any subsequent pipe or `cmd.Start()` fails, and closes `stdinR` and `stdoutW` in the parent immediately after `cmd.Start()` succeeds. `readLoop` owns `stdoutR` (`defer stdout.Close()`), preventing `cmd.Wait()` from closing stdout concurrently with reading.
- **Bounded streams**: `stderr` is captured into a 64 KiB `boundedBuffer` (`maxStderrBytes = 64 * 1024`) so server logs never pollute stdout and are appended to RPC errors. `readLoop` reads stdout through `readLineBounded` capped at 16 MiB (`maxLineBytes = 16 * 1024 * 1024`), skipping blank lines and non-JSON startup lines (`trimmed[0] != '{'`).
- **Deadlock-free `Close()`**: `Client` holds a `closing chan struct{}` closed at the start of `Close()` inside `closeOnce.Do`, and `readLoop` uses `pushFrame` (`select` on `c.frames <- f` or `<-c.closing`) for every send to `c.frames` (buffer 32). `Close()` closes `stdin`, waits up to `closeGrace` (`100ms`) for polite exit before issuing `syscall.Kill(-pid, syscall.SIGKILL)`, unconditionally issues `syscall.Kill(-pid, syscall.SIGKILL)` after reaping so no background grandchildren survive, waits for `<-c.readerDone`, and records `ExitCode()` via `proc.ExitStatus`.

#### Scenario: Full frames buffer and fast-exiting server
- **GIVEN** an ACP subprocess that emits >64 rapid `session/update` notifications or exits immediately after writing its final JSON-RPC response
- **WHEN** `Client.Close()` is called without draining `c.frames`, or `Prompt` reads a fast-exiting response
- **THEN** `Close()` returns promptly without deadlocking and fast-exiting responses are delivered without pipe-close races

### Requirement: ACP v1 RPC lifecycle and session configuration
`Client` SHALL support:
- `Initialize(ctx, clientVersion)` → `initialize` with `{protocolVersion: 1, clientCapabilities: {}, clientInfo: {name: "gig", version}}`.
- `NewSession(ctx, cwd)` → `session/new` with `{cwd, mcpServers: []}`, capturing interleaved `session/update` notifications (`config_option_update`) into `SessionResult.ConfigOptions` when the response carries an empty `configOptions` list.
- `SetConfigOption(ctx, sessionID, configID, value)` (`session/set_config_option`), `SetModel(ctx, sessionID, modelID)` (`session/set_model`), and `SetMode(ctx, sessionID, modeID)` (`session/set_mode`).
- `ConfigureSession(ctx, sess, ConfigureOptions{Model, Effort, Approval})`, applied only when non-empty and differing from `currentValue`:
  - `Model`: prefers `configOptions` with `category == "model"` or `id == "model"` (`SetConfigOption`), falling back to `sess.Models` (`SetModel`).
  - `Effort`: uses `configOptions` with `category == "thought_level"` or `id` in `{"effort", "thinking", "reasoning_effort"}` (`SetConfigOption`).
  - `Approval`: for `"plan"`, matches `category == "mode"` choice `"plan"` or `"*#plan"` (`SetConfigOption`) or `sess.Modes` (`SetMode`); for `"bypass"`, sets `category == "permissions"` to `"on"` when offered.
- `Cancel(sessionID)` → best-effort `session/cancel` JSON-RPC notification.

### Requirement: Prompt event translation and permission handling
`Prompt(ctx, sessionID, text, approvalMode, emit)` SHALL send `session/prompt` (`{sessionId, prompt: [{type: "text", text}]}`), stream incoming frames until the matching response `id` arrives (or send `Cancel` on `ctx.Done()`), and:
- Translate `session/update` notifications:
  - `agent_thought_chunk` (`content.text != ""`) → `thought`
  - `agent_message_chunk` (`content.text != ""`) → `text`
  - `tool_call` → tracks `toolCallId -> name` (`kind`, else `title`, else `toolCallId`) and emits `tool_start`; if initial `status` is terminal (`completed` → `"ok"`, `failed`/`cancelled` → `"error"`), also emits `tool_end`
  - `tool_call_update` → on terminal status emits `tool_end` using tracked `toolCallId` name fallback
  - `usage_update` (and `session/prompt` result `usage`) → `usage` (`inputTokens`/`input_tokens`/`used`, `outputTokens`/`output_tokens`, `capacityTokens`/`capacity_tokens`/`size`)
  - Other valid ACP updates (`config_option_update`, `available_commands_update`, `plan`, `current_mode_update`, `user_message_chunk`, `session_info_update`) → ignored safely
- Handle `session/request_permission` server-to-client RPCs:
  - `approvalMode == ""` or `"bypass"` → selects first `allow_always` or `allow_once` (fallback: first option) and replies `selected` (or `cancelled` if empty)
  - `approvalMode == "ask"` or `"plan"` → selects first `reject_once` or `reject_always` (or `cancelled` if none exist) AND emits a structured `error` event (`permission declined in headless <mode> mode: <title>`) without aborting the turn
- Reply `-32601` (`"method not found"`) to any other server-to-client RPC request so the server never deadlocks.

#### Scenario: Permission handling by approval mode
- **GIVEN** an ACP server issuing `session/request_permission` during `session/prompt`
- **WHEN** `Prompt` runs with `approvalMode: "bypass"` vs `"ask"`
- **THEN** `"bypass"` replies with an `allow_*` option and emits no `error` event, while `"ask"` replies with a `reject_*` (or `cancelled`) option and emits a structured `error` event before completing normally

### Requirement: Dual-schema model extraction
`ExtractModels(sess)` SHALL return `([]DiscoveredModel, defaultID)`:
1. Checks `sess.ConfigOptions` for `category == "model"` or `id == "model"`, flattening both direct choices and grouped `options[].options`, extracting `ID`, `Label`, `defaultID = currentValue`, `ContextWindow` from `_meta` (`contextWindow`, `context_window`, `maxContextTokens`), and `Efforts` from `thought_level` / `effort` / `thinking` / `reasoning_effort` options (omitting `"default"`).
2. Falls back to `sess.Models` (`availableModels` + `currentModelId`) when `configOptions` contains no model entries.

### Requirement: Schema-1 NDJSON StreamWriter
`NewStreamWriter(w)` SHALL emit mutex-protected, newline-terminated JSON lines with `schema: 1` and flush when `w` implements `Flush() error`. `StreamEvent.Type` uses the closed vocabulary `start`, `thought`, `text`, `tool_start`, `tool_end`, `usage`, `done`, `error`. `ExitCode` is `*int` (`json:"exit_code,omitempty"`) so `"exit_code":0` is preserved on `done` events and omitted on all other events.

## Design Decisions

### Dedicated os.Pipe stdio and closing channel over cmd.StdoutPipe
**Decision**: Wire stdin/stdout via explicit `os.Pipe()` pairs (`stdinR`/`stdinW`, `stdoutR`/`stdoutW`) instead of `cmd.StdoutPipe()`, and guard every `c.frames` send with `select { case <-c.closing: }`.
**Why**: Go's `cmd.Wait()` closes a `StdoutPipe` read end as soon as the child exits, racing with a concurrent reader goroutine on fast-exiting ACP servers; additionally, an unguarded send to bounded `c.frames` deadlocks `Close()` (`<-c.readerDone`) when the caller cancels before draining.
**Rejected**: `cmd.StdoutPipe()` or unbuffered/blocking sends without a `closing` channel.
*Introduced by*: 261219-f6f9-acp-facts-discovery-stream-run

### Dual model extraction (`configOptions` + legacy `models`)
**Decision**: `ExtractModels` prefers ACP v1 `configOptions` (`category == "model"` or `id == "model"`, flat and grouped) and falls back to `SessionModelState` (`models.availableModels`).
**Why**: Live probes confirmed `opencode` and `kimi` advertise models solely in `configOptions`, while `agy` and legacy adapters also populate `models.availableModels`.
**Rejected**: Supporting only one schema, which would break either native ACP v1 CLIs or legacy adapters.
*Introduced by*: 261219-f6f9-acp-facts-discovery-stream-run
