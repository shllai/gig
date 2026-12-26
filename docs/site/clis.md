# Supported agent CLIs

gig ships one definition file per agent CLI, embedded in the binary. Adding a
CLI is one YAML file; a user file in `~/.config/gig/clis/` can add or replace
one. Every fact below is reported by `gig clis show <name>` (authoritative),
and `gig clis --json --full` returns them all in one call. The chat columns
describe `gig chat`; the lifecycle columns describe `gig hooks` (legacy alias `gig events`).

`Verified` is the CLI version the definition's facts were last checked
against. `gig doctor` runs each installed CLI's version command and warns when
it is newer. The `run` column says whether the CLI has a headless form.

| CLI | Binary | Process names | Headless run | Prompt | Efforts | Skills (user / project) | Chat locate | Chat live | Resume | Fork | Start prompt | Verified |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| `agy` | `agy` | `agy`, `antigravity` | yes | `flag:-p` | low, medium, high, xhigh | `~/.gemini/config/skills`, `~/.agents/skills` / `.agents/skills` | `agy` | — | `--conversation <id>` | — | `flag:--prompt-interactive` | 1.6.1 |
| `claude` | `claude` | `claude`, `claude-code` | yes | `stdin` | low, medium, high, xhigh, max | `${CLAUDE_CONFIG_DIR:-~/.claude}/skills` / `.claude/skills` | `claude` | `claude` | `--resume <id>` | `--resume <id> --fork-session` | `argument` | 2.1.352 |
| `codex` | `codex` | `codex` | yes | `stdin` | low, medium, high, xhigh | `${CODEX_HOME:-~/.codex}/skills`, `~/.agents/skills` / `.agents/skills` | `codex` | — | `resume <id>` | `fork <id>` | `argument` | 0.179.0 |
| `copilot` | `copilot` | `copilot` | yes | `flag:-p` | none, minimal, low, medium, high, xhigh, max | `${COPILOT_HOME:-~/.copilot}/skills`, `~/.agents/skills` / `.github/skills`, `.agents/skills`, `.claude/skills` | `copilot` | — | `--resume=<id>` | — | `flag:--interactive` | 1.0.129 |
| `kimi` | `kimi` | `kimi`, `kimi-code` | yes | `flag:-p` | — | `${KIMI_CODE_HOME:-~/.kimi-code}/skills`, `~/.agents/skills` / `.kimi-code/skills`, `.agents/skills` | `kimi` | — | `--session <id>` | — | — | 2.10.1 |
| `opencode` | `opencode` | `opencode` | yes | `argument` | — | `${XDG_CONFIG_HOME:-~/.config}/opencode/skills`, `~/.claude/skills`, `~/.agents/skills` / `.opencode/skills`, `.claude/skills`, `.agents/skills` | `session export` | — | `--session <id>` | — | `flag:--prompt` | 2.5.1 |
| `pi` | `pi` | `pi` | yes | `stdin` | off, minimal, low, medium, high, xhigh, max | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/skills`, `~/.agents/skills` / `.pi/skills`, `.agents/skills` | `pi` | — | `--session <id>` | `--fork <id>` | `argument` | 1.10.0 |

See the [install guide](install.md) to add gig to a machine.

## Approval modes

Each definition may declare `approval: { default, modes }` using the closed mode
vocabulary `bypass`, `ask`, and `plan`, and splice `{approval}` as a standalone
argument in `start` and `run`. All 7 shipped CLIs default to `bypass` so default
launches remain unchanged. Pass `--approval <bypass|ask|plan>` to `gig who`,
`gig start`, or `gig run` as a one-launch override (never saved in presets);
requesting a mode a CLI does not declare exits `1` naming its supported modes
(`can.approval`).

| CLI | Supported modes | `bypass` (default) | `ask` | `plan` |
|---|---|---|---|---|
| `agy` | `bypass`, `ask`, `plan` | `--dangerously-skip-permissions` | *(no flags)* | `--mode plan` |
| `claude` | `bypass`, `ask`, `plan` | `--permission-mode bypassPermissions` | *(no flags)* | `--permission-mode plan` |
| `codex` | `bypass`, `ask` | `--dangerously-bypass-approvals-and-sandbox` | *(no flags)* | — |
| `copilot` | `bypass`, `ask`, `plan` | `--yolo` | *(no flags)* | `--plan` |
| `kimi` | `bypass`, `ask`, `plan` | `--auto` *(start only)* | *(no flags)* | `--plan` *(start only)* |
| `opencode` | `bypass`, `ask` | `--auto` | *(no flags)* | — |
| `pi` | `bypass` | *(no flags)* | — | — |

## Lifecycle events

A **moment** is a point in an agent's turn a CLI can run a command at. gig's
vocabulary is `session_start`, `turn_start`, `tool_start`, `tool_end`, `waiting`
(the agent needs a person), `idle` (the turn ended), `session_end`, `compact`
(context compaction), `subagent_start`, and `subagent_end`. Each definition maps
its CLI's own native events onto these moments under `events:`. All 7 shipped
definitions also set `events.disable_env: GIG_HOOKS_DISABLED` so callers can
suppress installed hooks during automated probes by setting `GIG_HOOKS_DISABLED=1`.
Bare `gig hooks install [--adopt <tool>]` (also reachable via the legacy alias
`gig events`) installs `gig`'s own single relay hook (`gig-events:gig`, invoking
`<gig> hooks emit --cli {cli} --moment {moment}`) into every installed CLI (or
the `--cli` named ones), with `--adopt <tool>` atomically migrating legacy
`gig-events:<tool>` entries and transferring Codex `config_flag` ownership to
`events.d/gig.yaml` without toggling `config.toml`. Consumers subscribe once via
`gig hooks subscribe --by <tool> [--moments m1,m2] [--cli C]... -- <argv…>`
(writing strictly to `~/.config/gig/subscribers.d/<tool>.yaml` with zero edits to
agent CLI configs) and unsubscribe via `gig hooks unsubscribe --by <tool>`.
When an agent fires a hook, stateless `gig hooks emit` reads up to 1 MiB from
stdin, normalizes all per-CLI fields (`session_id`, `chat`, `source`, `mid_turn`,
`idle` gated on `idle_field`, `cancelled` on `USER_CANCELED`, and ancestor
`pid` resolved via `process:`) into a schema-1 JSON event, and fans it out
concurrently (5 s timeout, process-group isolated, caller env preserved, stdio
discarded, always exit `0`) to matching subscribers. Legacy direct
`gig hooks install --by <tool> -- <argv…>` remains supported, substituting
`{cli}`, `{moment}`, `{chat_field}`, `{mid_turn_sources}` and `{idle_field}`
at install time. When a CLI declares `events.config_flag` (such as
Codex's `features.codex_hooks` in `${CODEX_HOME:-~/.codex}/config.toml`), install
atomically enables it and records ownership in `events.d/<tool>.yaml`;
bare `gig hooks rm` (defaulting `--by` to `gig`, or `--by <tool>`) removes only
that tool's entries and reverts `config_flag` when no other marked tool remains
and the user had not already set it `true`. Installed entries keep the observer
contract (stdin unchanged, output discarded, always exit 0), so a hook can never
inject context, answer a permission or block a tool. `gig hooks status` reports
both CLI hook entries (current, stale, dangling) and subscriber runnability, and
`gig doctor` adds `hooks:<cli>` and `hook-sub:<tool>` rows. An events path may
not contain a `..` component.

| CLI | Installer | Config | Moments (native events) | Chat field | Activation |
|---|---|---|---|---|---|
| `agy` | `named-json` | `~/.gemini/config/hooks.json` (key `gig-<tool>`) | session_start (`SessionStart`), turn_start (`PreInvocation`), tool_start (`PreToolUse`), tool_end (`PostToolUse`), idle (`Stop`, gated on `fullyIdle`); no waiting, session_end, compact, or subagent events | `conversationId` | restart; prints nothing (a `PreToolUse` hook that prints `{}` denies the tool call) |
| `claude` | `nested-json` | `${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json` | session_start (`SessionStart`), turn_start (`UserPromptSubmit`), tool_start (`PreToolUse`), tool_end (`PostToolUse`), waiting (`Notification`: permission_prompt\|elicitation_dialog\|agent_needs_input), idle (`Notification`: idle_prompt, `Stop`, `StopFailure`), session_end (`SessionEnd`), compact (`PreCompact`, `PostCompact`), subagent_start (`SubagentStart`), subagent_end (`SubagentStop`) | `session_id` | restart |
| `codex` | `nested-json` | `${CODEX_HOME:-~/.codex}/hooks.json` (+ `config.toml`) | session_start, turn_start, tool_start, tool_end (`PostToolUse`), waiting (`PermissionRequest`), idle (`Interrupt`, `Stop`), session_end, compact (`PreCompact`, `PostCompact`), subagent_start (`SubagentStart`), subagent_end (`SubagentStop`) | `session_id` | `features.codex_hooks` auto-enabled; trust under `/hooks`, then restart |
| `copilot` | `hook-file` | `${COPILOT_HOME:-~/.copilot}/hooks/gig-<tool>.json` | session_start (`sessionStart`), turn_start (`userPromptSubmitted`), tool_start (`preToolUse`), tool_end (`postToolUse`), waiting (`permissionRequest`, `notification`), idle (`notification` agent_idle, `agentStop`), session_end (`sessionEnd`), compact (`PreCompact`), subagent_start (`SubagentStart`), subagent_end (`SubagentStop`) | `sessionId` | restart |
| `kimi` | `toml-block` | `${KIMI_CODE_HOME:-~/.kimi-code}/config.toml` | session_start, turn_start (`TurnStarted`), tool_start, tool_end, waiting, idle (`Interrupt`, `Stop`, `StopFailure`), session_end, compact (`PreCompact`, `PostCompact`), subagent_start (`SubagentStart`), subagent_end (`SubagentStop`) | `session_id` | start a new session |
| `opencode` | `opencode-plugin` | `${XDG_CONFIG_HOME:-~/.config}/opencode/plugins/gig-<tool>.js` | session_start (`session.created`), turn_start (`session.status` busy), waiting (`permission.asked`), idle (`session.idle`), compact (`session.compaction.started`, `session.compaction.ended`) | `session_id` | restart |
| `pi` | `pi-extension` | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/extensions/gig-<tool>.js` | session_start, turn_start (`agent_start`), tool_start (`tool_execution_start`), tool_end (`tool_execution_end`), waiting (`ui_prompt_start`), idle (`agent_settled`), session_end (`session_shutdown`), compact (`session_before_compact`, `session_compact`) | `session_id` | `/reload` or restart |

## Static CLI facts and authentication readiness

Each shipped definition also carries display metadata (`meta`), its canonical
configuration home (`home`), user/project instruction files (`instructions`),
custom slash-command or workflow directories (`commands`, omitted on `copilot`),
and non-secret authentication readiness facts (`auth`).

`gig auth status [cli] [--json]` checks `auth.check` in fast-first order —
non-empty env var (`env`), regular non-empty file via `os.Stat` (`file`), then
exit-code-only command probe (`argv`, 3 s timeout, output discarded) — without
ever reading credential files or echoing secrets (Constitution VII). `gig doctor`
also emits a non-fatal `auth:<cli>` row for each installed CLI used by the
active roster. A definition whose probes cannot see every login sets
`auth.check.inconclusive: true`; a miss is then `unknown`, not `unauthenticated`
(`copilot`, which keeps its token in the system credential store).

| CLI | Display name (`meta.icon`) | Home (`env` / `default`) | Instructions (user / project) | Commands (user / project) | Auth check (`env` / `files` / `argv`) & `login` |
|---|---|---|---|---|---|
| `agy` | Antigravity CLI (`agy`) | `—` / `~/.gemini/config` | `~/.gemini/GEMINI.md` / `GEMINI.md`, `AGENTS.md`, `CLAUDE.md` | `~/.gemini/config/workflows`, `~/.gemini/config/global_workflows` / `.agents/workflows` | env (`GOOGLE_APPLICATION_CREDENTIALS`, `GEMINI_API_KEY`), argv (`agy login --status`) · `agy login` |
| `claude` | Claude Code (`claude`) | `CLAUDE_CONFIG_DIR` / `~/.claude` | `${CLAUDE_CONFIG_DIR:-~/.claude}/CLAUDE.md` / `CLAUDE.md`, `CLAUDE.local.md` | `${CLAUDE_CONFIG_DIR:-~/.claude}/commands` / `.claude/commands` | env (`ANTHROPIC_API_KEY`), file (`${CLAUDE_CONFIG_DIR:-~/.claude}/.credentials.json`), argv (`claude auth status`) · `claude auth login` |
| `codex` | OpenAI Codex CLI (`codex`) | `CODEX_HOME` / `~/.codex` | `${CODEX_HOME:-~/.codex}/AGENTS.md`, `AGENTS.override.md` / `AGENTS.md`, `AGENTS.override.md` | `${CODEX_HOME:-~/.codex}/prompts` / `—` | env (`OPENAI_API_KEY`), file (`${CODEX_HOME:-~/.codex}/auth.json`), argv (`codex login status`) · `codex login` |
| `copilot` | GitHub Copilot CLI (`copilot`) | `COPILOT_HOME` / `~/.copilot` | `${COPILOT_HOME:-~/.copilot}/copilot-instructions.md` / `.github/copilot-instructions.md`, `AGENTS.md`, `CLAUDE.md`, `.claude/CLAUDE.md`, `GEMINI.md` | `—` | env (`COPILOT_GITHUB_TOKEN`, `GH_TOKEN`, `GITHUB_TOKEN`) · `copilot login` |
| `kimi` | Kimi Code CLI (`kimi`) | `KIMI_CODE_HOME` / `~/.kimi-code` | `${KIMI_CODE_HOME:-~/.kimi-code}/AGENTS.md` / `AGENTS.md`, `CLAUDE.md` | `—` / `.claude/commands` | env (`KIMI_API_KEY`, `MOONSHOT_API_KEY`), file (`credentials.json`, `config.toml`) · `kimi login` |
| `opencode` | OpenCode (`opencode`) | `OPENCODE_CONFIG_DIR` / `~/.config/opencode` | `${XDG_CONFIG_HOME:-~/.config}/opencode/AGENTS.md` / `AGENTS.md`, `CLAUDE.md` | `${XDG_CONFIG_HOME:-~/.config}/opencode/commands` / `.opencode/commands` | env (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENROUTER_API_KEY`), file (`auth.json`, `openrouter.key`), argv (`opencode auth list`) · `opencode auth login` |
| `pi` | pi (`pi`) | `PI_CODING_AGENT_DIR` / `~/.pi/agent` | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/AGENTS.md`, `CLAUDE.md` / `AGENTS.override.md`, `AGENTS.md`, `CLAUDE.md` | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/prompts` / `.pi/prompts` | env (`ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GEMINI_API_KEY`, `GOOGLE_APPLICATION_CREDENTIALS`, `OPENROUTER_API_KEY`), file (`${PI_CODING_AGENT_DIR:-~/.pi/agent}/auth.json`) · `pi auth login` |

## Install and upgrade

Each definition may declare `install: { methods, acp_adapter? }` using the closed
package-manager vocabulary (`brew`, `npm`, `uv`, `bun`, `pip`, `cargo`, `script`,
`binary`). `gig clis install <cli>` and `gig clis upgrade <cli>` accept
`--method <mgr>` (auto-selecting the first available method on `PATH` or via
`check` probe when omitted), `--acp` (to install or upgrade a separate ACP
adapter where declared), `--dry-run`, and `--json`, executing the declared
package-manager argv directly without a shell and propagating its exit code.
`gig doctor` appends `; run gig clis install <cli>` on missing CLIs and
`; run gig clis upgrade <cli>` on installed CLIs older than `verified` when
matching methods are declared.

| CLI | CLI methods (priority order) | ACP adapter (`--acp`) |
|---|---|---|
| `agy` | `brew` (`--cask antigravity-cli`) | *(native ACP)* |
| `claude` | `brew` (`--cask claude-code`), `npm` (`@anthropic-ai/claude-code`) | `claude-agent-acp` via `npm` (`@agentclientprotocol/claude-agent-acp`) |
| `codex` | `brew` (`--cask codex`), `npm` (`@openai/codex`) | `codex-acp` via `brew` (`codex-acp`), `npm` (`@agentclientprotocol/codex-acp`) |
| `copilot` | `brew` (`--cask copilot-cli`), `npm` (`@github/copilot`) | *(native ACP)* |
| `kimi` | `brew` (`kimi-code`), `npm` (`@moonshot-ai/kimi-code`) | *(native ACP)* |
| `opencode` | `brew` (`opencode`), `npm` (`opencode-ai`) | *(native ACP)* |
| `pi` | `brew` (`pi-coding-agent`), `npm` (`@earendil-works/pi-coding-agent`) | `pi-acp` via `npm` (`pi-acp`) |

## MCP configuration

Each definition may declare `mcp: { installer: { reader }, path, project?, key }`
using the three built-in installers (`json-map`, `toml-table`, `opencode-json`).
`gig mcp ls [cli] [--json]` inspects configured servers read-only (reporting
env and header key names only, and stripping any embedded URL credentials per
Constitution VII). `gig mcp install --by <tool> <name>` writes an entry carrying
`_gig_owner: <tool>` inside its own JSON object or TOML table, refuses to
clobber unmarked user-owned or other-tool servers of the same name (Constitution XI),
accepts only `$NAME` references or boolean toggles (`0`, `1`, `true`, `false`)
via `--env`, and records registrations in `mcp.d/<tool>.yaml`. `gig mcp rm`
removes only entries carrying `_gig_owner == <tool>`. `gig mcp status` checks
installed CLIs for `current`, `stale`, `dangling`, and `missing` entries, and
`gig doctor` emits a non-fatal `mcp:<cli>` row per installed CLI that holds
marked MCP entries.

| CLI | Installer | User config path | Project path | Key path |
|---|---|---|---|---|
| `agy` | `json-map` | `~/.gemini/config/mcp_config.json` | — | `mcpServers` |
| `claude` | `json-map` | `${CLAUDE_CONFIG_DIR:-~}/.claude.json` | `.mcp.json` | `mcpServers` |
| `codex` | `toml-table` | `${CODEX_HOME:-~/.codex}/config.toml` | `.codex/config.toml` | `mcp_servers` |
| `copilot` | `json-map` | `${COPILOT_HOME:-~/.copilot}/mcp-config.json` | `.mcp.json` | `mcpServers` |
| `kimi` | `json-map` | `${KIMI_CODE_HOME:-~/.kimi-code}/mcp.json` | `.mcp.json` | `mcpServers` |
| `opencode` | `opencode-json` | `${XDG_CONFIG_HOME:-~/.config}/opencode/opencode.json` | `opencode.json` | `mcp.servers` |
| `pi` | `json-map` | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/mcp.json` | `.pi/mcp.json` | `mcpServers` |

## ACP and streaming

Each definition may declare `acp: { argv, adapter?, env?, auth? }` describing how to
start an ACP v1 stdio JSON-RPC server (`can.acp` is derived from `acp.argv`,
and `gig who [role] --json` includes `command.acp` when `can.acp` is true).
`acp.env` follows the same `$NAME` reference and boolean toggle rules as `env`.
`acp.auth` maps an API-key variable to an ACP auth method id (`codex`:
`OPENAI_API_KEY` to `api-key`; `agy`: `GEMINI_API_KEY` to `gemini-api-key`). When
`session/new` answers that authentication is required, `gig run --stream` signs in
with it once and retries; the CLI may save that login. Otherwise the stream error
names the CLI's login command and key variable.
`discover: { reader: acp }` uses this stateless stdio client (with a 10 s
timeout) to discover models for `copilot` and `opencode` into the 24 h cache,
still strictly off the resolve path.

`gig run [role] [prompt] --stream` emits one flushed schema-1 NDJSON event per
line on stdout (`start`, `thought`, `text`, `tool_start`, `tool_end`, `usage`,
`done`, `error`). When `acp.argv[0]` is found on `PATH`, `gig` drives the turn
over ACP (`transport: "acp"`, applying `--model`, `--effort`, `--approval`,
and forwarding `session/cancel` on signal); otherwise `gig` falls back
transparently to the headless `run` command (`transport: "cli"`), streaming
UTF-8-safe stdout chunks as `text` events and passing stderr through.

| CLI | `acp.argv` | Adapter | Model discovery | `--stream` fallback when adapter missing |
|---|---|---|---|---|
| `agy` | `["agy", "acp"]` | `false` | `agy` | CLI `run` (`transport: "cli"`) |
| `claude` | `["claude-agent-acp"]` | `true` | `claude` | CLI `run` (`transport: "cli"`) |
| `codex` | `["codex-acp"]` | `true` | `codex` | CLI `run` (`transport: "cli"`) |
| `copilot` | `["copilot", "--acp"]` | `false` | `acp` | CLI `run` (`transport: "cli"`) |
| `kimi` | `["kimi", "acp"]` | `false` | `kimi` | CLI `run` (`transport: "cli"`) |
| `opencode` | `["opencode", "acp"]` | `false` | `acp` | CLI `run` (`transport: "cli"`) |
| `pi` | `["pi-acp"]` | `true` | `pi` | CLI `run` (`transport: "cli"`) |

## Cumulative chat stats and local quota

`gig chat stats <cli>:<id> [--json]` streams regular JSONL transcripts up to
`128 MiB` line-by-line (falling back to a `2 MiB` tail without `session` for
larger files), decoding only numeric token, cost, duration, model, effort, and
timestamp fields (Constitution X). All 11 latest-turn top-level fields remain
unchanged, and `session` adds cumulative `turns`, `input_tokens`,
`output_tokens`, `cache_read_tokens`, `cache_write_tokens`, `duration_ms`,
`estimated_cost_usd` (rounded to 4 decimals), and `cost_source` (`"transcript"`
when native transcript cost is recorded, `"family_table"` when estimated via
gig's offline model-family pricing table, or `null` when any turn's model is
unknown). Human output keeps line 1 unchanged and appends a compact
`session  turns=…` summary line when `session` is present.

Each definition may optionally declare `quota: { reader | argv }` for strictly
local, non-secret quota and rate-limit snapshots (Constitution VII, zero
`net/http` / `crypto/tls`, never invoked on `who`/`start`/`run`). `codex` ships
with `quota: { reader: codex }`, which inspects the local rollout
`payload.rate_limits` snapshots under `${CODEX_HOME:-~/.codex}/sessions/`. User
definitions may configure `quota: { argv: [...] }` returning canonical
`{windows, reset_at?, note?}` JSON (3 s timeout, process-group isolated, fail-open).
`gig quota [cli] [--json]` renders these snapshots.
