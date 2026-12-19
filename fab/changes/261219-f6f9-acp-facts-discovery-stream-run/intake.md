# Intake: ACP Facts, ACP Model Discovery & `gig run --stream` (G5)

**Change**: 261219-f6f9-acp-facts-discovery-stream-run
**Created**: 2026-12-19

## Origin

> Execute step G5 (acp: facts + stateless internal/acp client + discover: { reader: acp } (copilot, opencode) + gig run --stream NDJSON) of the plan at /home/ubuntu/code/shllai/gig/fab/plans/sahil/26-12-19-gig-cli-facts-v2.md. Read the whole plan first (Decisions and Rules bind you), then implement only the G5 Brief.

Initiated as Step **G5** of the unattended operator plan `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md` (following G1 `#71`, G2 `#72`, G3 `#73`, and G4 `#74`). All decisions in the plan's **Decisions**, **Reference: the contracts § G5**, **Rules**, **Briefs § G5**, and **Open decisions** sections bind this change.

Every per-CLI ACP invocation, flag, protocol version, and `session/new` response schema below was live-verified against the 7 installed CLIs on this machine during intake (`claude 2.1.352`, `codex 0.179.0`, `pi 1.10.0`, `agy 1.6.1`, `copilot 1.0.129`, `opencode 2.5.1`, `kimi 2.10.1`).

## Why

Today, headless runs via `gig run` return raw unstructured text only: callers (`fab` workers, `hexokit`, scripts) receive no structured streaming events for thoughts, text deltas, tool calls, token usage, or turn completion, and have to hardcode CLI-specific flags or parse fragile terminal output if they want structured progress. Meanwhile, `copilot` and `opencode` still have no model discovery (`discover` is unset), because neither exposes a simple local model cache file or `--list-models` command — both instead advertise their model catalogs via ACP (`copilot --acp`, `opencode acp`).

Following the plan's **Option 3 (gig owns agent spawning)** decision:

1. **Declarative ACP facts (`acp:`)** on CLI definitions keep every CLI's ACP invocation (`argv`, `adapter`, `env`) in data (Constitution V) and expose derived `can.acp` and `command.acp` on `gig who --json`.
2. **A stateless stdio JSON-RPC 2.0 client (`src/internal/acp/`)** speaks ACP v1 directly over a single child process's stdin/stdout with process-group isolation and bounded timeouts — zero daemon (Constitution I), zero cross-invocation state, and zero `net/http` or `crypto/tls`.
3. **ACP-backed model discovery (`discover: { reader: acp }`)** unlocks cached model discovery for `copilot` and `opencode` using the exact same `internal/acp` client and existing 24 h cache, while remaining strictly off the resolve path (Constitution III).
4. **Structured streaming (`gig run [role] --stream`)** emits a uniform, gig-owned **schema-1 NDJSON** event stream regardless of whether `gig` drives the CLI over ACP (`transport: "acp"`) or falls back transparently to the CLI's headless `run` command (`transport: "cli"`) when an ACP adapter binary is not installed on `PATH`.

## What Changes

Four ordered parts, each developed test-first (Constitution IX — failing `test:` commit before implementation commit):

### Part 1 — `acp:` Definition Schema, `can.acp`, `command.acp` & Shipped Facts

#### 1.1 `acp:` schema on `clis.Definition`

Add an optional `acp:` block to `clis.Definition` (strict YAML decode, **replace-whole** through `extends` with deep clone, surfaced in `Definition.Full()` for `gig clis show --json` and `gig clis --json --full`, and `Definition.YAMLView()` for `gig clis show`; omitted from compact `Definition.Summary()`):

```yaml
acp:
  argv: ["opencode", "acp"]        # required when acp is set; non-empty command, no {…} placeholders
  adapter: false                   # optional; true when argv[0] is a separate adapter binary
  env: {}                          # optional extra $NAME reference or boolean toggle env entries
```

Types in `src/internal/clis/`:
- New `src/internal/clis/acp.go`:
  ```go
  // ACP describes how to launch a CLI's Agent Client Protocol stdio server.
  type ACP struct {
      Argv    []string          `yaml:"argv" json:"argv"`
      Adapter bool              `yaml:"adapter,omitempty" json:"adapter,omitempty"`
      Env     map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
  }
  ```
- Extend `Can` (`src/internal/clis/definition.go`) and `rawCan` (`src/internal/clis/raw.go`):
  - Add `ACP bool` (`yaml:"acp" json:"acp"`) to `Can` and `ACP *bool` (`yaml:"acp"`) to `rawCan`.
  - Derive `can.acp` in `flatten.go`: `acpCap := d.ACP != nil && len(d.ACP.Argv) > 0`.
  - Refuse conflicting written `can.acp`:
    ```go
    if can.ACP != nil && *can.ACP != acpCap {
        return nil, errors.New("can.acp disagrees with acp (acp.argv decides it)")
    }
    ```
- Validation rules (`checkACP` in `src/internal/clis/acp.go`, called from `raw.validate()`):
  - When `acp != nil`:
    - `acp.argv`: must pass `checkArgvCommand("acp.argv", a.Argv)` and `checkNonEmpty("acp.argv", a.Argv)` (non-empty list, non-empty elements, no `{…}` placeholders).
    - `acp.env`: every value must pass `IsEnvRef(val) || IsEnvToggle(val)` — identical no-secrets rule to top-level `env` (on error, name only the key, never echo the value).
- Cross-field validation in `flatten.go`:
  - If `d.Discover != nil && d.Discover.Reader == ReaderACP && !acpCap`, return `errors.New(`discover.reader "acp" requires acp.argv`)`.
- Add `ReaderACP = "acp"` to `clis.Readers` in `src/internal/clis/raw.go`.
- `extends` overlay (`flatten.go`):
  - If `r.ACP != nil`, replace `d.ACP = cloneACP(r.ACP)` (deep-copying `Argv` and `Env`).
  - If `r.Can.ACP != nil`, set `can.ACP = r.Can.ACP`.

#### 1.2 `resolve.Command.ACP` and `gig who --json`

- Extend `resolve.Command` (`src/internal/resolve/resolve.go`):
  ```go
  type Command struct {
      Start  []string `json:"start"`
      Run    []string `json:"run,omitempty"`
      ACP    []string `json:"acp,omitempty"` // absent when can.acp is false
      Prompt string   `json:"prompt"`
  }
  ```
- In `resolve.Resolve`: when `def.Can.ACP` (`def.ACP != nil && len(def.ACP.Argv) > 0`), set `d.Command.ACP = slices.Clone(def.ACP.Argv)`.
- Also expose `def.ACP` (or helper to retrieve merged ACP env) so `gig run --stream` has access to `def.ACP.Env` alongside `def.Env`.
- Keep human `render.Who` output unchanged (existing 9-line format) so existing human-output tests and consumers remain backward-compatible; `gig who --json` additively includes `can.acp` and `command.acp`, and `gig clis show` prints `acp:`.

#### 1.3 Verified shipped `acp:` facts (all 7 CLIs)

Live-verified against all 7 installed CLIs on 2026-12-19 (`--help`, `copilot help acp`, and live `initialize` + `session/new` probes against all 4 native ACP servers):

| CLI | Verified Version | `acp.argv` | `acp.adapter` | Verification Notes |
|---|---|---|---|---|
| `claude` | `2.1.352` | `["claude-agent-acp"]` | `true` | Separate adapter (`@agentclientprotocol/claude-agent-acp`, matches `install.acp_adapter.binary`); `claude --help` has no native ACP flag |
| `codex` | `0.179.0` | `["codex-acp"]` | `true` | Separate adapter (`@agentclientprotocol/codex-acp`, matches `install.acp_adapter.binary`); `codex --help` has no native ACP flag |
| `pi` | `1.10.0` | `["pi-acp"]` | `true` | Separate adapter (`pi-acp`, matches `install.acp_adapter.binary`); `pi --help` has no native ACP flag |
| `agy` | `1.6.1` | `["agy", "acp"]` | `false` (omitted) | Native ACP stdio server (`agy acp --help`); live probe returned `protocolVersion: 1`, `models` (30 entries) + `configOptions` (14 model families, `thought_level`, `mode`) in 4.35 s |
| `copilot` | `1.0.129` | `["copilot", "--acp"]` | `false` (omitted) | Native ACP stdio server (`copilot help acp`); live probe returned `protocolVersion: 1`, `configOptions` + `modes` + `config_option_update` in 4.12 s |
| `opencode` | `2.5.1` | `["opencode", "acp"]` | `false` (omitted) | Native ACP stdio server (`opencode acp --help`); live probe returned `protocolVersion: 1`, `configOptions` (`model`: 346 models, `effort`, `mode`) in 2.27 s |
| `kimi` | `2.10.1` | `["kimi", "acp"]` | `false` (omitted) | Native ACP stdio server (`kimi acp --help`); live probe returned `protocolVersion: 1`, `configOptions` (`model`: 367 models, `thinking`, `mode`) + `modes` in 2.54 s |

---

### Part 2 — Stateless `src/internal/acp/` Stdio Client

Create package `src/internal/acp/` with zero daemon, zero cross-invocation state, and zero `net/http` or `crypto/tls` imports.

#### 2.1 Process management & JSON-RPC 2.0 transport (`client.go`)

- `Start(ctx context.Context, path string, argv []string, env []string, cwd string) (*Client, error)`:
  - Starts child via `exec.CommandContext(ctx, path, argv[1:]...)` with `cmd.Args = argv`, `cmd.Env = env`, `cmd.Dir = cwd`, `cmd.WaitDelay = 100 * time.Millisecond`, and `proc.Isolate(cmd)` (`Setpgid: true` + kill `-pid` on cancel).
  - Wires `cmd.Stdin` pipe and `cmd.Stdout` pipe; captures `cmd.Stderr` into a bounded buffer (e.g. 64 KiB cap) so server logs never pollute stdout and are available in error messages on startup/protocol failure.
  - Reads newline-delimited JSON-RPC 2.0 lines from stdout using `bufio.Reader` (supporting lines up to at least 16 MiB so large `session/new` responses like `opencode`'s 346-model or `kimi`'s 367-model payloads never hit `bufio.ErrTooLong`).
  - Skips blank lines cleanly; handles non-JSON stray stdout lines defensively (ignoring or surfacing protocol error cleanly without panicking).
  - `Close() error`: idempotently closes stdin, kills the process group if still running, and reaps the child via `cmd.Wait()`. Returns the child's exit status when relevant.

#### 2.2 ACP v1 RPC methods & message types (`protocol.go`)

Protocol version `1` (integer `1`, verified across all 4 live ACP servers):

1. **`Initialize(ctx context.Context, clientVersion string) (*InitializeResult, error)`**:
   - Sends:
     ```json
     {
       "jsonrpc": "2.0",
       "id": 1,
       "method": "initialize",
       "params": {
         "protocolVersion": 1,
         "clientCapabilities": {},
         "clientInfo": { "name": "gig", "version": "<clientVersion>" }
       }
     }
     ```
   - Parses `protocolVersion`, `agentInfo`, `agentCapabilities`.
2. **`NewSession(ctx context.Context, cwd string) (*SessionResult, error)`**:
   - Sends:
     ```json
     {
       "jsonrpc": "2.0",
       "id": 2,
       "method": "session/new",
       "params": { "cwd": "<cwd>", "mcpServers": [] }
     }
     ```
   - While awaiting the response, captures any interleaved `session/update` notifications (specifically merging `config_option_update` updates into `SessionResult.ConfigOptions`).
   - Parses:
     - `sessionId` (`string`)
     - `configOptions` (`[]ConfigOption` — `id`, `name`, `category`, `type`, `currentValue`, `options` supporting both flat `{value, name, description, _meta}` and grouped `{group, name, options: [...]}`)
     - `models` (`*SessionModels` — legacy/compat `{currentModelId, availableModels: [{modelId, name, description, _meta}]}`)
     - `modes` (`*SessionModes` — `{currentModeId, availableModes: [{id, name, description}]}`)
3. **Session configuration (`ConfigureSession(ctx, sess, opts)`)**:
   - `SetConfigOption(ctx, sessionID, configID, value)` → `session/set_config_option` (`{sessionId, configId, value}`)
   - `SetModel(ctx, sessionID, modelID)` → `session/set_model` (`{sessionId, modelId}`)
   - `SetMode(ctx, sessionID, modeID)` → `session/set_mode` (`{sessionId, modeId}`)
   - Applied after `NewSession` only when requested and different from `currentValue`:
     - **Model**: if `opts.Model != ""`: prefer `configOptions` entry with `category == "model"` or `id == "model"` (`SetConfigOption`); else if `sess.Models != nil` (`SetModel`).
     - **Effort**: if `opts.Effort != ""`: find `configOptions` entry with `category == "thought_level"` or `id` in `{"effort", "thinking", "reasoning_effort"}` (`SetConfigOption`).
     - **Approval**:
       - `plan`: if `configOptions` has `category == "mode"` with an option whose `value` is `"plan"` or ends with `"#plan"` → `SetConfigOption`; else if `sess.Modes` has a matching mode → `SetMode`.
       - `bypass`: if `configOptions` has `category == "permissions"` with an option `"on"` and `currentValue != "on"` → `SetConfigOption`.
4. **`Prompt(ctx, sessionID, text, approvalMode, emit func(StreamEvent)) (*PromptResult, error)`**:
   - Sends `session/prompt`:
     ```json
     {
       "jsonrpc": "2.0",
       "id": <n>,
       "method": "session/prompt",
       "params": {
         "sessionId": "<sessionID>",
         "prompt": [{ "type": "text", "text": "<text>" }]
       }
     }
     ```
   - Continuously reads incoming JSON-RPC frames until the matching response `id` arrives:
     - **`session/update` notifications** (`params.update.sessionUpdate`):
       - `"agent_thought_chunk"` (`content.text` non-empty) → emit `thought` event.
       - `"agent_message_chunk"` (`content.text` non-empty) → emit `text` event.
       - `"tool_call"` → record `toolCallId → name` (using `kind` if non-empty, else `title`, else `toolCallId`) and emit `tool_start` (`id`, `name`, `title`). If initial `status` is already terminal (`"completed"` → `"ok"`, `"failed"`/`"cancelled"` → `"error"`), also emit `tool_end`.
       - `"tool_call_update"` → when `status` is `"completed"` emit `tool_end` with `status: "ok"`; when `"failed"` or `"cancelled"` emit `tool_end` with `status: "error"` (resolving `name` from the tracked `toolCallId` map when omitted).
       - `"usage_update"` → emit `usage` event (`input_tokens`, `output_tokens`, `capacity_tokens`), accepting standard ACP `{used, size}` (mapping `used` → `input_tokens` when `inputTokens` absent, `size` → `capacity_tokens`) and `{inputTokens, outputTokens, capacityTokens}` / nested `usage`.
       - Other valid ACP updates (`config_option_update`, `available_commands_update`, `plan`, `current_mode_update`, `user_message_chunk`, `session_info_update`) → safely ignored.
     - **`session/request_permission` requests** (server → client RPC with `id`):
       - Parse `params.toolCall` and `params.options` (`[{optionId, name, kind}]`).
       - When `approvalMode == ""` or `approvalMode == "bypass"`: choose first option with `kind == "allow_always"` or `"allow_once"` (fallback: first option if non-empty) and reply:
         ```json
         {"jsonrpc":"2.0","id":<reqID>,"result":{"outcome":{"outcome":"selected","optionId":"<optID>"}}}
         ```
         (If `options` is empty, reply `{"outcome":{"outcome":"cancelled"}}`.)
       - When `approvalMode == "ask"` or `"plan"`: choose first option with `kind == "reject_once"` or `"reject_always"` and reply `selected`, or `{"outcome":{"outcome":"cancelled"}}` if no reject option exists, AND emit a structured `error` event:
         `{"schema":1,"type":"error","message":"permission declined in headless <mode> mode: <title>"}`.
     - **Any other server → client request** (`id != nil && method != ""`): reply with JSON-RPC `-32601` (`"method not found"`) so the server never deadlocks.
   - **`Cancel(sessionID)`**: on `ctx.Done()` during `Prompt`, best-effort send notification:
     ```json
     {"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"<sessionID>"}}
     ```
     before tearing down the child process group.
   - On `session/prompt` response: if `result.usage` carries token counters (`inputTokens`, `outputTokens`, `capacityTokens`), emit a `usage` event; return `&PromptResult{StopReason: result.StopReason}`.

#### 2.3 Model extraction helper (`ExtractModels`)

`ExtractModels(sess *SessionResult) (models []DiscoveredModel, defaultID string)`:
- Checks `sess.ConfigOptions` first for an option with `category == "model"` (or `id == "model"`):
  - Flattens both direct `options` and grouped `options[].options`.
  - Extracts `ID = opt.Value`, `Label = opt.Name`, `defaultID = configOpt.CurrentValue`.
  - Extracts optional `ContextWindow` from `opt._meta` (`contextWindow` / `context_window` / `maxContextTokens`) if present and positive.
  - Also checks for a `category == "thought_level"` (or `id` in `{"effort", "thinking", "reasoning_effort"}`) option to extract advertised effort levels (excluding meta-values like `"default"` if empty/ambiguous, keeping valid levels).
- Falls back to `sess.Models` (`availableModels` + `currentModelId`) when `configOptions` has no model entry (supporting adapter-based servers and legacy ACP `SessionModelState`).

---

### Part 3 — ACP-Backed Model Discovery (`discover: { reader: acp }`)

1. **Register `acp` reader in `src/internal/models/`**:
   - Add `clis.ReaderACP: discoverACP` to `readers` in `src/internal/models/models.go`.
   - Add `clis.ReaderACP: 10 * time.Second` to `readerTimeouts` (empirically verified: `copilot --acp` takes ~4.1 s and `agy acp` takes ~4.35 s for `initialize` + `session/new`, so the default 3 s timeout would spuriously fail).
   - Pass the definition's `ACP` config, CLI `Name`, and CLI `Env` into `models.environment` from `discoverOne(def, ...)` so `discoverACP` never hardcodes a CLI name or binary (Constitution V).
   - Account for the ACP subprocess in `env.reaper` (`Begin()`/`End()`) and honor `env.ctx` + `env.timeout` identically to `runBounded`.
2. **Behavior of `discoverACP(env environment)` (`src/internal/models/acp.go`)**:
   - Verifies `env.acp != nil && len(env.acp.Argv) > 0`.
   - Resolves `env.acp.Argv[0]` on `PATH` and resolves merged `env.cliEnv` + `env.acp.Env` against `os.Environ()` (using `$NAME`/toggle semantics without leaking values).
   - Starts `acp.Start(ctx, path, argv, resolvedEnv, cwd)` (using current working directory, falling back to temp dir if `os.Getwd()` fails), calls `Initialize`, calls `NewSession`, calls `ExtractModels`, and unconditionally `Close()`s the client via `defer`.
   - Maps discovered models into `[]models.Row` (`Source: SourceTool`).
   - If 0 models were returned (for example, an unauthenticated `copilot --acp` session returning only `mode`/`allow_all` config options), returns an error (`acp discovery returned no models`) so `discoverOne` warns and falls back to stale cache / definition rows without overwriting the 24 h cache with an empty list.
   - Integrates with existing 24 h cache (`models.Entry`), `--cached`, `--refresh`, and concurrent `models.Lookup`.
3. **Wire shipped definitions**:
   - Add `discover: { reader: acp }` to `src/internal/clis/shipped/copilot.yaml` and `src/internal/clis/shipped/opencode.yaml`.
4. **Resolve-path invariant (Constitution III)**:
   - `gig who`, `gig start`, and `gig run` remain strictly free of `models.Lookup` and model cache reads.

---

### Part 4 — Structured Streaming Run (`gig run [role] --stream`), Docs & Demo

#### 4.1 Schema-1 NDJSON event contract (`src/internal/acp/stream.go`)

Every line emitted on stdout by `gig run [role] --stream` is a single JSON object terminated by `\n` and flushed immediately after each event:

```json
{"schema":1,"type":"start","cli":"opencode","role":"worker","model":"openrouter/anthropic/claude-sonnet-5","effort":"","transport":"acp","session_id":"ses_abc"}
{"schema":1,"type":"thought","text":"Let me inspect the diff..."}
{"schema":1,"type":"text","text":"Here is the summary."}
{"schema":1,"type":"tool_start","id":"call_1","name":"read","title":"Read README.md"}
{"schema":1,"type":"tool_end","id":"call_1","name":"read","status":"ok"}
{"schema":1,"type":"usage","input_tokens":1200,"output_tokens":340,"capacity_tokens":200000}
{"schema":1,"type":"done","exit_code":0,"stop_reason":"end_turn"}
{"schema":1,"type":"error","message":"permission declined in headless ask mode: Run shell command"}
```

Field rules:
- `schema`: always `1`.
- `type`: closed set — `"start"`, `"thought"`, `"text"`, `"tool_start"`, `"tool_end"`, `"usage"`, `"done"`, `"error"`.
- `start`: `cli`, `role`, `transport` (`"acp"` or `"cli"`), plus `model`, `effort`, `session_id` (`omitempty` when empty).
- `thought`, `text`: `text` (`string`).
- `tool_start`: `id`, `name`, `title` (`title` `omitempty`).
- `tool_end`: `id`, `name`, `status` (`"ok"` or `"error"`).
- `usage`: `input_tokens`, `output_tokens`, `capacity_tokens` (`*int`, `omitempty` so absent fields are omitted while reported `0` is preserved).
- `done`: `exit_code` (`int`, always emitted — NOT `omitempty`), `stop_reason` (`string`, `omitempty`, e.g. `"end_turn"`, `"max_tokens"`, `"cancelled"`, `"error"`).
- `error`: `message` (`string`).

#### 4.2 `gig run [role] --stream` behavior (`src/cmd/gig/run.go` + `src/internal/launch/stream.go`)

- Add `--stream` boolean flag (`"emit structured schema-1 NDJSON events on stdout (ACP when available, CLI fallback otherwise)"`) to `runCmd()`.
- Without `--stream`: `gig run` code path is **100% unchanged** (byte-identical stdout, stderr, exit codes).
- With `--stream`:
  1. Resolve role, overrides (`--cli`, `--model`, `--effort`, `--approval`, `--preset`), and warnings identically to `gig run`. Warnings continue to go to stderr. Pre-launch errors (unknown preset/CLI, unsupported approval mode, missing `$ENV` ref, missing binary when neither ACP nor CLI is available) return errors before any NDJSON line is written (honoring `--json` error envelope just like `gig run`).
  2. Read prompt: if positional prompt argument was given, use it verbatim; otherwise read stdin (emitting the existing terminal hint on stderr if stdin is a TTY, and calling `launch.TrimPromptNewlines` for ACP / argument / flag modes).
  3. **Transparent backend selection**:
     - Look up the resolved CLI's `acp.argv` (`out.Decision.Command.ACP`). If non-empty AND `exec.LookPath(acpArgv[0])` succeeds:
       - **`transport: "acp"`**:
         - Merge `out.Decision.Env` with `def.ACP.Env` (ACP env overrides base on key collision) and resolve through `launch.Env`.
         - Append any `extra` args (after `--`) to `acpArgv`.
         - Record launch telemetry (`ping := startPing()`, `defer ping.wait()` — Constitution § Usage Telemetry).
         - Set up signal forwarding (`SIGINT`, `SIGTERM`, `SIGHUP`, `SIGQUIT`) wired to context cancellation (`sigCh`).
         - Start `acp.Start` → `Initialize` → `NewSession(cwd)` → `ConfigureSession(model, effort, approval)`.
         - Emit `start` event (`transport: "acp"`, `session_id: sess.SessionID`).
         - Call `Prompt` streaming events via `StreamWriter` (thread-safe, flushed per line).
         - On normal completion: emit `done` (`exit_code: 0`, `stop_reason` defaulting to `"end_turn"`).
         - On signal cancellation: send `session/cancel`, kill process group, emit `done` (`exit_code: 128+sig`, `stop_reason: "cancelled"`), exit `128+sig`.
         - On mid-run ACP protocol/process error: emit `error` event + `done` (`exit_code: code` where `code` is non-zero child exit code or `1`, `stop_reason: "error"`), exit `code`.
     - Otherwise (no `acp.argv` configured OR `acp.argv[0]` is not found on `PATH` — e.g. `claude-agent-acp` not installed):
       - **`transport: "cli"`**:
         - Prepare via `launch.Prepare(out.Decision, launch.Run, extra, os.Environ())` (checks headless `run`, env refs, and CLI binary on `PATH`).
         - Record launch telemetry (`ping := startPing()`, `defer ping.wait()`).
         - Emit `start` event (`transport: "cli"`).
         - Spawn the headless CLI child (same prompt delivery and signal forwarding as `Launch.Run`), reading child stdout in chunks (UTF-8 boundary-safe chunking so multi-byte runes are never split mid-character) and emitting `{"schema":1,"type":"text","text":"..."}` per chunk while passing child stderr through to gig's stderr.
         - On exit: emit `done` (`exit_code: code`, `stop_reason: "end_turn"` if `code == 0` else `"error"`), and exit with `code`.
  4. Binary-link invariant: `TestNoNetworkPackages` in `src/cmd/gig/telemetry_test.go` MUST continue to pass (zero `net/http` or `crypto/tls`).

#### 4.3 Documentation & PR Evidence

- **`docs/specs/cli-support.md`**:
  - Update Support Axes table row 15 (`ACP & Structured Streaming`): `Planned (G5)` → `Shipped`.
  - Update Core Launch, Models & Chats matrix `Discover` column for `copilot` and `opencode`: `*planned (G5)*` → `✓`.
  - Update Planned Expansion matrix `ACP / --stream (G5)` column for all 7 CLIs:
    - `claude`: `✓ (adapter: claude-agent-acp; CLI fallback)`
    - `codex`: `✓ (adapter: codex-acp; CLI fallback)`
    - `pi`: `✓ (adapter: pi-acp; CLI fallback)`
    - `agy`: `✓ (native: agy acp)`
    - `copilot`: `✓ (native: copilot --acp)`
    - `opencode`: `✓ (native: opencode acp)`
    - `kimi`: `✓ (native: kimi acp)`
- **`docs/site/clis.md`**:
  - Add an `ACP and streaming` section summarizing `acp:` facts (`argv`, `adapter`), `can.acp`, `discover: { reader: acp }` (`copilot`, `opencode`), and `gig run --stream` (ACP + CLI fallback).
- **`docs/site/skill.md`** + `just sync-skill`:
  - Document `gig run --stream` and `acp:` / `can.acp` / `command.acp` / `discover: { reader: acp }` and sync `src/cmd/gig/skill.md` (enforced by test).
- **`docs/demos/acp-stream.demo`** + `just demo acp-stream --before`:
  - Isolated demo with temporary `HOME` and fake ACP server + fake CLI binaries on `PATH`, exercising:
    1. `gig clis show opencode` (`acp:` + `discover: { reader: acp }`)
    2. `gig who worker -c opencode --json` (`can.acp`, `command.acp`)
    3. `gig models copilot --refresh --json` (against fake ACP `copilot` binary)
    4. `gig run worker -c opencode --stream "summarize"` (`transport: "acp"` emitting `start`, `thought`, `text`, `tool_start`, `tool_end`, `usage`, `done`)
    5. `gig run worker -c claude --stream "summarize"` (without `claude-agent-acp` on `PATH` → seamless fallback to `transport: "cli"` emitting `start`, `text`, `done`)

## Affected Memory

- `resolution/agent-cli-definitions`: (modify) Document the `acp:` definition block (`argv`, `adapter`, `env`), validation rules, `extends` replace-whole semantics, derived `can.acp` with conflict refusal, `discover.reader: acp` requirement on `acp.argv`, and verified shipped values for all 7 CLIs.
- `resolution/acp`: (new) Document the stateless `src/internal/acp/` stdio JSON-RPC 2.0 client (process-group isolation, `initialize`, `session/new`, `session/set_config_option`/`set_model`/`set_mode`, `session/prompt`, `session/cancel`, `session/update` translation, `session/request_permission` handling per `--approval` mode, and `ExtractModels`).
- `resolution/model-discovery`: (modify) Document the built-in `acp` discovery reader (`ReaderACP`), its 10 s timeout, `configOptions` + legacy `models` extraction, empty-result guard, 24 h cache integration, and wiring on `copilot` and `opencode`.
- `resolution/roles-and-resolver`: (modify) Document `command.acp` and `can.acp` on `resolve.Decision` / `gig who --json`.
- `cli/commands`: (modify) Document `gig run [role] --stream` (schema-1 NDJSON events, transparent ACP vs CLI fallback transport selection, signal handling, telemetry recording, and unchanged non-stream behavior).
- `cli/json-envelope`: (modify) Document additive `can.acp` and `command.acp` on `who --json`, `acp` on `clis show --json` / `clis --json --full`, and the schema-1 NDJSON streaming event shapes emitted by `gig run --stream`.

## Impact

- **New packages/files**:
  - `src/internal/clis/acp.go` (+ `acp_test.go`)
  - `src/internal/acp/` (`client.go`, `protocol.go`, `stream.go`, `client_test.go`, fake ACP test server helper)
  - `src/internal/models/acp.go` (+ `acp_test.go`)
  - `src/internal/launch/stream.go` (+ `stream_test.go`)
  - `src/cmd/gig/run_stream_test.go`
  - `docs/demos/acp-stream.demo`
- **Modified code files**:
  - `src/internal/clis/definition.go`, `raw.go`, `flatten.go`
  - `src/internal/clis/shipped/{agy,claude,codex,copilot,kimi,opencode,pi}.yaml`
  - `src/internal/models/models.go`, `lookup.go`
  - `src/internal/resolve/resolve.go`
  - `src/cmd/gig/run.go`, `lookup.go` (if needed for passing `def.ACP.Env` alongside `resolve.Decision`), `skill.md` (via `just sync-skill`)
- **Existing tests needing updates**:
  - `src/internal/clis/load_test.go` (lines 255–256 expect `copilot` and `opencode` to have `Discover == nil`; update to `ReaderACP` and add `can.acp` assertions)
  - `src/cmd/gig/models_test.go` (lines 324, 886–905 expect `copilot` and `opencode` to have `discovery: none`; update to test `acp` discovery on `copilot`/`opencode` and keep a user no-discovery CLI test for `discovery: none`)
  - `src/cmd/gig/clis_test.go`, `src/cmd/gig/who_test.go`, `src/cmd/gig/launch_test.go`, `src/cmd/gig/telemetry_test.go` (verify `TestNoNetworkPackages` and `--stream` telemetry)
- **Docs**:
  - `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, `docs/memory/`

## Open Questions

None — all design decisions are locked by `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md` (Decisions, Reference § G5, Rules, Briefs § G5, Open decisions) and verified live against all 7 installed CLIs.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Shipped `acp:` facts cover all 7 CLIs: native (`agy acp`, `copilot --acp`, `opencode acp`, `kimi acp`) and adapter-backed (`claude-agent-acp`, `codex-acp`, `pi-acp` with `adapter: true`) | Live-verified via `--help` and live `initialize` + `session/new` JSON-RPC probes against all 4 native ACP CLIs on 2026-12-19; adapter binary names match `install.acp_adapter.binary` from G3. | S:95 R:95 A:95 D:95 |
| 2 | Certain | Zero `net/http`, zero `crypto/tls`, zero daemon; `src/internal/acp/` is a stateless stdio JSON-RPC 2.0 client using `proc.Isolate` | Explicitly mandated by plan Decisions, Rules #4, Constitution I, and enforced by `TestNoNetworkPackages`. | S:100 R:95 A:100 D:100 |
| 3 | Certain | `discover: { reader: acp }` uses a 10 s timeout in `readerTimeouts` and extracts models from both ACP v1 `configOptions[category=model]` and legacy `models.availableModels` | Live probes measured 4.12 s (`copilot --acp`) and 4.35 s (`agy acp`) — exceeding the 3 s default — and revealed `opencode`/`kimi` use `configOptions` while `agy` also returns `models.availableModels`. | S:90 R:90 A:95 D:90 |
| 4 | Certain | `discoverACP` returns an error (failing open to stale cache or definition models) when `session/new` advertises 0 models | Live probe of unauthenticated `copilot --acp` returned `session/new` with only `mode` and `allow_all` configOptions; refusing to cache an empty list prevents poisoning the 24 h model cache before login. | S:80 R:90 A:85 D:80 |
| 5 | Certain | Keep `--resume` and `--fork` on `gig who` and `gig start` only (do not add to `gig run --stream`) | Plan Open Decisions table standing default for G5: keep `--resume`/`--fork` on `start`/`who` and defer multi-turn streaming unless trivially needed; matches existing `addChatFlags` contract. | S:85 R:85 A:90 D:85 |
| 6 | Certain | Keep human `gig who` output at its existing 9-line format; surface `can.acp` and `command.acp` additively on `gig who --json` and `acp:` on `gig clis show` | Matches plan Reference § G5.1 wording ("`gig who [role] --json` additively includes `command.acp` when `can.acp` is true") and preserves existing `who_test.go` human-format assertions. | S:85 R:90 A:90 D:85 |
| 7 | Certain | On `session/request_permission`, `bypass` auto-selects `allow_always`/`allow_once`; `ask`/`plan` selects `reject_once`/`reject_always` (or `cancelled`) and emits a structured `error` event without aborting the stream | Matches plan Reference § G5.2 ("`bypass` → auto-allow; `ask`/`plan` → deny/refuse in headless mode with a clear structured event") and allows the agent to finish cleanly with `done`. | S:85 R:90 A:90 D:85 |
| 8 | Certain | `gig run --stream` uses a 16 MiB line-read cap in `internal/acp` and passes `extra` args (after `--`) to the spawned argv on both `acp` and `cli` transports | Live probes showed `opencode` (346 models) and `kimi` (367 models) return >64 KiB single-line `session/new` responses that would overflow `bufio.Scanner`'s 64 KiB default; passing `extra` matches existing `gig run` ergonomics. | S:80 R:90 A:90 D:85 |

8 assumptions (8 certain, 0 confident, 0 tentative, 0 unresolved).
