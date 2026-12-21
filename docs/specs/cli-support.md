# What It Means for a CLI to Be Supported by gig

> **Pre-implementation specification** defining every axis of agent CLI support in `gig` and the
> capability matrix across shipped CLIs.
>
> **Maintenance rule**: Whenever a change adds a capability axis, alters what a shipped CLI
> supports, or adds/retires a shipped CLI, that change **MUST** update the relevant columns of the
> matrix below (and keep `docs/site/clis.md` in sync for shipped facts).

---

## Scope

`gig` ships definitions for **7 actively verified agent CLIs** (`claude`, `codex`, `pi`, `agy`,
`copilot`, `opencode`, `kimi`). Any other CLI (including retired `gemini`, `cursor`, `amp`,
`droid`, etc.) remains user-extensible via `~/.config/gig/clis/<name>.yaml` (Constitution V).

Every fact `gig` holds about a CLI lives in its YAML definition (with named built-in readers or
installers only where file layouts or config formats require code). Downstream tools (`fab`,
`hexokit`, `shll`) consume these facts exclusively through `gig`'s CLI and versioned `--json`
output (Constitution II).

---

## Support Axes

| # | Axis | Definition keys / commands | Status |
|---|---|---|---|
| 1 | **Launch & Execution** | `start`, `run`, `prompt`, `start_prompt`, `env`, `can.run`, `can.native` (`gig who/start/run`) | Shipped |
| 2 | **Roles, Models & Effort** | `roles`, `can.effort`, `discover` (`gig models`), shipped presets | Shipped |
| 3 | **Chat Inspection & Continuation** | `chat.id`, `chat.locate`, `chat.live`, `chat.resume`, `chat.fork`, latest-turn `gig chat stats` | Shipped |
| 4 | **Chat Portability & Switching** | `chat.export`, `chat.import`, `gig chat export/import`, `gig switch` | Shipped |
| 5 | **Lifecycle Events** | `events` (`installer`, `path`, `disable_env`, `config_flag`, `moments`, `payload`, `reply`, `note`) (`gig hooks` relay `install`/`subscribe`/`unsubscribe`/`emit`/`status`/`rm`, alias `gig events`) | Shipped |
| 6 | **Process & Version Identity** | `process` (`binary`, `comm`, `host`, `version`), `verified` (`gig clis`, `gig doctor`) | Shipped |
| 7 | **Skills Integration** | `skills` (`dirs`, `project`), `skill_prefix` (`gig skills dirs`) | Shipped |
| 8 | **Screen / TUI Probing** | `screen` (`composer`, `layouts`, `dialogs`, `walls`, `paste_chips`, `image_chips`, `popups`) | Shipped |
| 9 | **UI & Provenance Metadata** | `meta` (`display_name`, `homepage`, `icon`) | Shipped |
| 10 | **Config Home & Auth Readiness** | `home` (`env`, `default`), `auth` (`check`, `login`) (`gig auth status`, `gig doctor`) | Shipped |
| 11 | **Instructions & Custom Commands** | `instructions` (`user`, `project`), `commands` (`dirs`, `project`) | Shipped |
| 12 | **Approval / Permission Modes** | `approval` (`bypass`, `ask`, `plan`), `--approval` flag on `who`/`start`/`run` | Shipped |
| 13 | **Install & Upgrade** | `install` (`methods`, `acp_adapter`) (`gig clis install\|upgrade`) | Shipped |
| 14 | **MCP Configuration** | `mcp` (`installer`, `path`, `project`, `key`) (`gig mcp ls\|status\|install\|rm`) | Shipped |
| 15 | **ACP & Structured Streaming** | `acp` (`argv`, `adapter`), `can.acp`, `discover: { reader: acp }`, `gig run --stream` | Shipped |
| 16 | **Cumulative Stats & Local Quota** | Cumulative session tokens/turns/duration/cost on `gig chat stats`; local non-secret `quota` | Shipped |

---

## Capability Matrix

Legend: `✓` supported and verified · `—` not supported / not applicable · `planned` targeted in `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md`.

### Core Launch, Models & Chats (Axes 1–4)

| CLI | Preset(s) | Start / Run | Start Prompt | Effort | Discover | Locate / Stats | Live | Resume | Fork | Export | Import |
|---|---|---|---|---|---|---|---|---|---|---|---|
| `claude` | `claude`, `claude-codex-kimi` | ✓ / ✓ | ✓ | ✓ | ✓ | ✓ / ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `codex` | `codex`, `claude-codex-kimi` | ✓ / ✓ | ✓ | ✓ | ✓ | ✓ / ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `pi` | `pi-gemini` | ✓ / ✓ | ✓ | ✓ | ✓ | ✓ / ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `agy` | `antigravity` | ✓ / ✓ | ✓ | ✓ | ✓ | ✓ / ✓ | — | ✓ | — | ✓ | — |
| `copilot` | — | ✓ / ✓ | ✓ | ✓ | ✓ | ✓ / ✓ | — | ✓ | — | ✓ | ✓ |
| `opencode` | `opencode-muse` | ✓ / ✓ | ✓ | — | ✓ | ✓ / ✓ | — | ✓ | — | ✓ | — |
| `kimi` | `claude-codex-kimi` | ✓ / ✓ | — | — | ✓ | ✓ / ✓ | — | ✓ | — | ✓ | — |

### Facts, Events & Environment (Axes 5–8)

| CLI | Events (core 7) | Process | Skills | Screen | Verified |
|---|---|---|---|---|---|
| `claude` | ✓ | ✓ | ✓ | ✓ | 2.1.352 |
| `codex` | ✓ | ✓ | ✓ | ✓ | 0.179.0 |
| `pi` | ✓ | ✓ | ✓ | ✓ | 1.10.0 |
| `agy` | ✓ *(5 of 7)* | ✓ | ✓ | ✓ | 1.6.1 |
| `copilot` | ✓ | ✓ | ✓ | ✓ | 1.0.129 |
| `opencode` | ✓ *(4 of 7)* | ✓ | ✓ | ✓ | 2.5.1 |
| `kimi` | ✓ | ✓ | ✓ | ✓ | 2.10.1 |

### Planned Expansion (Axes 9–16)

> Each step in `26-12-19-gig-cli-facts-v2.md` replaces `planned` with `✓` or `—` (and notes any
> per-CLI caveats) when its change lands.

| CLI | Meta / Home / Auth (G1) | Instructions / Cmds (G1) | Approval Modes (G2) | Extended Events (G2) | Install / Upgrade (G3) | MCP (G4) | ACP / `--stream` (G5) | Cumulative Stats & Quota (G6) |
|---|---|---|---|---|---|---|---|---|
| `claude` | ✓ | ✓ | ✓ (`bypass`, `ask`, `plan`) | ✓ (10/10 + `disable_env`) | ✓ (brew, npm; ACP: npm) | ✓ (`json-map`, `${CLAUDE_CONFIG_DIR:-~}/.claude.json`, `mcpServers`) | ✓ (`adapter: claude-agent-acp`; CLI fallback) | ✓ (cumulative stats + family cost; quota: —) |
| `codex` | ✓ | ✓ | ✓ (`bypass`, `ask`) | ✓ (10/10 + `disable_env` + auto `config.toml`) | ✓ (brew, npm; ACP: brew, npm) | ✓ (`toml-table`, `${CODEX_HOME:-~/.codex}/config.toml`, `mcp_servers`) | ✓ (`adapter: codex-acp`; CLI fallback) | ✓ (cumulative stats + family cost; quota: ✓ local `rate_limits`) |
| `pi` | ✓ | ✓ | ✓ (`bypass`) | ✓ (8/10: `compact` + `disable_env`) | ✓ (brew, npm; ACP: npm) | ✓ (`json-map`, `${PI_CODING_AGENT_DIR:-~/.pi/agent}/mcp.json`, `mcpServers`) | ✓ (`adapter: pi-acp`; CLI fallback) | ✓ (cumulative stats + transcript cost; quota: —) |
| `agy` | ✓ | ✓ | ✓ (`bypass`, `ask`, `plan`) | — (`disable_env` only; no compact/subagent hooks) | ✓ (brew; native ACP) | ✓ (`json-map`, `~/.gemini/config/mcp_config.json`, `mcpServers`) | ✓ (`native: agy acp`) | ✓ (cumulative stats + family cost; quota: —) |
| `copilot` | ✓ | ✓ *(instructions only; omits `commands`)* | ✓ (`bypass`, `ask`, `plan`) | ✓ (10/10 + `disable_env`) | ✓ (brew, npm; native ACP) | ✓ (`json-map`, `${COPILOT_HOME:-~/.copilot}/mcp-config.json`, `mcpServers`) | ✓ (`native: copilot --acp`) | ✓ (cumulative stats + family cost; quota: —) |
| `opencode` | ✓ | ✓ | ✓ (`bypass`, `ask`) | ✓ (5/10: `compact` + `disable_env`) | ✓ (brew, npm; native ACP) | ✓ (`opencode-json`, `${XDG_CONFIG_HOME:-~/.config}/opencode/opencode.json`, `mcp.servers`) | ✓ (`native: opencode acp`) | ✓ (cumulative stats + transcript/family cost; quota: —) |
| `kimi` | ✓ | ✓ | ✓ (`bypass`, `ask`, `plan`) | ✓ (10/10 + `disable_env`) | ✓ (brew, npm; native ACP) | ✓ (`json-map`, `${KIMI_CODE_HOME:-~/.kimi-code}/mcp.json`, `mcpServers`) | ✓ (`native: kimi acp`) | ✓ (cumulative stats + family cost; quota: —) |
