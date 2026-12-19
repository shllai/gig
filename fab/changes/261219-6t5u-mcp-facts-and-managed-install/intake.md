# Intake: MCP Facts & Managed Install (G4)

**Change**: 261219-6t5u-mcp-facts-and-managed-install
**Created**: 2026-12-19

## Origin

> Execute step G4 (Pre-approved Constitution XI amendment + mcp: facts + gig mcp ls|status|install|rm + doctor MCP rows) of the plan at /home/ubuntu/code/shllai/gig/fab/plans/sahil/26-12-19-gig-cli-facts-v2.md. Read the whole plan first (Decisions and Rules bind you), then implement only the G4 Brief.

Initiated as Step **G4** of the unattended operator plan `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md` (following G1 `#71`, G2 `#72`, and G3 `#73`). All decisions in the plan's **Decisions**, **Constitution Amendment (Pre-Approved for G4)**, **Reference: the contracts § G4**, **Rules**, **Briefs § G4**, and **Open decisions** sections bind this change. Every per-CLI MCP path, format, schema key, and ownership-mark compatibility claim below was live-verified against the 7 installed CLIs on this machine during intake (`claude 2.1.352`, `codex 0.179.0`, `pi 1.10.0`, `agy 1.6.1`, `copilot 1.0.129`, `opencode 2.5.1`, `kimi 2.10.1`).

## Why

Every agent CLI stores MCP (Model Context Protocol) server definitions in a different file, serialization format (JSON vs TOML), nested key path (`mcpServers`, `mcp_servers`, `mcp.servers`), and server object shape (`command` string + `args` vs `command` array + `environment`). Today, neither users nor downstream toolkit callers (`fab`, `hexokit`, `shll`) have a single way to inspect which MCP servers are configured across installed CLIs, nor a safe, ownership-marked way to install and remove tool-managed MCP servers without risking overwriting user-authored servers or leaking secret env values.

Solving this in `gig` — mirroring the proven `events:` / `gig events` ownership architecture — keeps per-CLI MCP config facts declarative in shipped YAML definitions (Constitution V), enforces content-based ownership marks and non-clobber guarantees (Constitution XI), strictly prevents secret literals or secret echoing (Constitution VII), and surfaces MCP health in `gig doctor`.

## What Changes

Four ordered parts, each developed test-first (Constitution IX — failing `test:` commit before implementation commit):

### Part 1 — Pre-Approved Constitution Amendment (`1.9.1 → 1.10.0`)

Amend `fab/project/constitution.md` (minor version bump `1.9.1 → 1.10.0`, Last Amended `2026-12-19`, with governance changelog comment referencing `261219-6t5u`):

1. **Principle XI** (heading & body):
   - Keep the core rule intact: `gig` writes into an agent CLI's own configuration only through ownership-marked installers (`gig events install` and `gig mcp install`).
   - Add `gig mcp install` / `gig mcp rm` alongside `gig events` with the exact same ownership rules: every entry written carries the installing tool's mark inside the entry's own content (never comments, position, or a surrounding block), leaves user and other-tool entries untouched, refuses to clobber unmarked user-owned entries of the same name, and removes only that tool's entries on `rm`.
   - Preserve the existing `gig chat import` and toolkit telemetry exceptions unchanged.
2. **Principle V**:
   - Update the sentence enumerating definition facts to mention the expanded facts (`meta`, `home`, `auth`, `instructions`, `commands`, `approval`, `install`, `mcp`, `acp`, `quota`).
3. **No other principle changes**: Principle I (no daemon), Principle VII (no secrets), and the no-`net/http`/`crypto/tls` binary rule remain strictly untouched.
4. Update `src/cmd/gig/events.go` Long help where it previously stated `gig events install is the only gig command that writes into another tool's configuration` so help text accurately reflects both `gig events` and `gig mcp`.

### Part 2 — `mcp:` Definition Schema, Shipped Facts & Read-Only `gig mcp ls|status`

#### 2.1 `mcp:` schema on `clis.Definition`

Add an optional `mcp:` block to `clis.Definition` (strict YAML decode, **replace-whole** through `extends` so a child cannot inherit mismatched installer/key/path, surfaced in `Definition.Full()` for `gig clis show --json` and `gig clis --json --full`, and `Definition.YAMLView()` for `gig clis show`, omitted from compact `gig clis --json`):

```yaml
mcp:
  installer: { reader: json-map }   # required; one of: json-map | toml-table | opencode-json
  path: "${CLAUDE_CONFIG_DIR:-~}/.claude.json"  # required; call-time path grammar
  project: ".mcp.json"              # optional; relative project-level config path
  key: "mcpServers"                 # required; dot-separated key path
```

Types in `src/internal/clis/`:
- `MCPInstaller { Reader string }` with closed constants:
  - `MCPInstallerJSONMap = "json-map"`
  - `MCPInstallerTOMLTable = "toml-table"`
  - `MCPInstallerOpenCodeJSON = "opencode-json"`
  - `MCPInstallers = []string{MCPInstallerJSONMap, MCPInstallerTOMLTable, MCPInstallerOpenCodeJSON}`
- `MCP { Installer *MCPInstaller; Path string; Project string; Key string }`
- Helper `(d *Definition) HasMCP() bool { return d.MCP != nil }`

Validation rules (`checkMCP` in `src/internal/clis/mcp.go`):
- If `mcp` is non-nil:
  - `mcp.installer` is required and `mcp.installer.reader` must be in `MCPInstallers`.
  - `mcp.path` is required and must satisfy `validUserPath` (`~`, `~/...`, `/...`, or `${NAME:-default}...` with no `..` segments and no extra `$`).
  - `mcp.project`, if non-empty, must satisfy `validSkillProject` (relative, no leading `/` or `~`, no `..`, no `$`).
  - `mcp.key` is required, non-empty, dot-separated segments where every segment matches `^[A-Za-z0-9_-]+$` (no empty segments, no leading/trailing dot).
- Invalid user definitions fail open with a warning (existing loader behavior).

#### 2.2 Verified shipped `mcp:` facts (all 7 CLIs)

Live-verified against all 7 installed CLIs in isolated temporary `$HOME` environments on 2026-12-19:

| CLI | Verified Version | `installer.reader` | `path` | `project` | `key` |
|---|---|---|---|---|---|
| `claude` | `2.1.352` | `json-map` | `"${CLAUDE_CONFIG_DIR:-~}/.claude.json"` | `".mcp.json"` | `"mcpServers"` |
| `codex` | `0.179.0` | `toml-table` | `"${CODEX_HOME:-~/.codex}/config.toml"` | `".codex/config.toml"` | `"mcp_servers"` |
| `pi` | `1.10.0` | `json-map` | `"${PI_CODING_AGENT_DIR:-~/.pi/agent}/mcp.json"` | `".pi/mcp.json"` | `"mcpServers"` |
| `agy` | `1.6.1` | `json-map` | `"~/.gemini/config/mcp_config.json"` | *(omitted)* | `"mcpServers"` |
| `copilot` | `1.0.129` | `json-map` | `"${COPILOT_HOME:-~/.copilot}/mcp-config.json"` | `".mcp.json"` | `"mcpServers"` |
| `opencode` | `2.5.1` | `opencode-json` | `"${XDG_CONFIG_HOME:-~/.config}/opencode/opencode.json"` | `"opencode.json"` | `"mcp.servers"` |
| `kimi` | `2.10.1` | `json-map` | `"${KIMI_CODE_HOME:-~/.kimi-code}/mcp.json"` | `".mcp.json"` | `"mcpServers"` |

Key empirical verification notes:
- `claude` writes `~/.claude.json` when `CLAUDE_CONFIG_DIR` is unset and `$CLAUDE_CONFIG_DIR/.claude.json` when set (`${CLAUDE_CONFIG_DIR:-~}/.claude.json` expands both accurately via `ExpandSkillDir`).
- `opencode` 2.5.1 writes `{"mcp": {"servers": { ... }}}` (dot path `mcp.servers`), using `type: "local"` + `command: [argv...]` + `environment: {...}` for stdio and `type: "remote"` + `url: "..."` for HTTP.
- `kimi` 2.10.1 loads `${KIMI_CODE_HOME:-~/.kimi-code}/mcp.json` (plus `.mcp.json` at project root) under `mcpServers` using a non-strict Zod `object` schema that infers `transport` from `command`/`url` and strips unknown keys.
- `agy` 1.6.1 writes `serverUrl` for HTTP servers and accepts both `url` and `serverUrl` in `agy mcp list` — our `json-map` reader recognizes both `url` and `serverUrl` when inspecting configs, and writes `url` (accepted by all 5 `json-map` CLIs).
- `copilot` 1.0.129 accepts standard `{"command", "args", "_gig_owner"}` and `{"url", "_gig_owner"}` cleanly in `copilot mcp list` and `copilot mcp get`, defaulting `type` and `tools: ["*"]`.
- **Content ownership mark**: `_gig_owner` (`"_gig_owner": "<tool>"` in JSON; `_gig_owner = "<tool>"` in TOML) was live-tested against `claude mcp get`, `codex mcp list`, `pi mcp list --json`, `agy mcp list`, `copilot mcp list` / `get`, `opencode debug config --standalone`, and `kimi`'s `McpServerStdioConfigSchema` / `McpServerHttpConfigSchema` — all 7 parse cleanly with zero errors.

#### 2.3 Package `src/internal/mcp/` & Read-Only Commands

Create `src/internal/mcp/` with:
- **Content mark constant**: `OwnerField = "_gig_owner"`.
- **Safe file I/O** (mirroring `src/internal/events/fileio.go`): call-time path expansion refusing any `..` component, regular-file checks (refuse symlinks, FIFOs, directories, oversized files > 4 MiB), atomic writes preserving permissions.
- **Secret redaction (Constitution VII)**: When reading any server entry, extract ONLY:
  - `name` (`string`)
  - `transport` (`"stdio"`, `"http"`, or `"unknown"`)
  - `owner` (`string` — `<tool>` from `_gig_owner`, or `"user"` when absent/empty)
  - `command` (`[]string`, `omitempty` — `[command, args...]` for stdio)
  - `url` (`string`, `omitempty` — URL with any embedded userinfo stripped/redacted if present in a user-written config)
  - `env_keys` (`[]string`, `omitempty` — sorted key names ONLY from `env` / `environment`; **NEVER values**)
  - `header_keys` (`[]string`, `omitempty` — sorted key names ONLY from `headers` / `http_headers`; **NEVER values**)
- **`gig mcp ls [cli] [--json]`**:
  - Without `[cli]`: lists every installed CLI that declares `mcp:`, in `gig clis` order.
  - With `<cli>`: lists that CLI whether installed or not (unknown CLI exits `1` with near-miss suggestion; CLI without `mcp:` produces a row with `installer: null` and empty `servers: []`).
  - JSON row shape (`ListRow`):
    ```json
    {
      "cli": "claude",
      "installed": true,
      "installer": "json-map",
      "path": "/home/user/.claude.json",
      "project": ".mcp.json",
      "key": "mcpServers",
      "found": true,
      "servers": [
        {
          "name": "linear",
          "transport": "stdio",
          "owner": "hexokit",
          "command": ["npx", "-y", "linear-mcp"],
          "env_keys": ["LINEAR_API_KEY"]
        }
      ],
      "detail": ""
    }
    ```
  - Fail-open: an unreadable or malformed config populates `detail` and still prints remaining CLIs.
- **`gig mcp status [--json]`**:
  - Reads `~/.config/gig/mcp.d/<tool>.yaml` records (fail-open with warnings on malformed files) and snapshots every CLI with `mcp:`.
  - Produces one `StatusRow` per `(cli, tool, server)` pair (for every tool-marked entry found in a CLI config, plus every recorded server that is missing on an installed CLI if expected — wait: mirror `gig events status` exactly: iterate recorded tools/servers and marked config entries):
    ```json
    {
      "cli": "claude",
      "tool": "hexokit",
      "server": "linear",
      "path": "/home/user/.claude.json",
      "present": true,
      "current": true,
      "runnable": true,
      "state": "current",
      "detail": ""
    }
    ```
  - State derivation:
    - `missing`: recorded in `mcp.d/<tool>.yaml` for a tool that has entries elsewhere or not present in this CLI's config (`present: false`).
    - `dangling`: `present: true` and `transport == "stdio"` and `exec.LookPath(argv[0])` fails (`runnable: false`). (For HTTP servers, `runnable: null`.)
    - `stale`: `present: true`, `runnable != false`, and either no matching entry exists in `mcp.d/<tool>.yaml` (orphaned mark) OR the entry on disk differs from what `install` would write from the `mcp.d/<tool>.yaml` record (drifted command/args/url/env).
    - `current`: `present: true`, matches record, and runnable (or HTTP).
  - Exit code: `1` when any **installed** CLI has a `stale` or `dangling` row (or unreadable config problem); `0` otherwise.

### Part 3 — Managed Writes (`gig mcp install` & `gig mcp rm`)

#### 3.1 `gig mcp install`

```
gig mcp install --by <tool> <name> [--cli C]... [--dry-run] [--env KEY=$REF]... [--json] (-- <argv...> | --url <url>)
```

Input validation (all checked before reading or writing any file; invalid inputs exit `2` usage error):
- `--by <tool>` is required; must match `^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$` (same rule as `events.ValidTool`).
- `<name>` is required as the single positional argument before `--`; must match `^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$` (no whitespace, slashes, control chars, or TOML/JSON structural hazards).
- Transport selection:
  - Either `-- <argv...>` (stdio, with non-empty `argv`, non-empty `argv[0]`, no control chars in any element) OR `--url <url>` (HTTP/SSE).
  - Providing both or neither is exit `2`.
  - `--url` must parse as `http://` or `https://` with non-empty host, no control chars, no whitespace, and no embedded credentials (`user:pass@` rejected with exit `2` without echoing the secret).
- `--env KEY=VAL` (repeatable):
  - Only valid for stdio (`-- <argv...>`); combining `--env` with `--url` is exit `2`.
  - `KEY` must match `^[A-Za-z_][A-Za-z0-9_]*$`.
  - `VAL` MUST satisfy `clis.IsEnvRef(val)` (`$NAME`) or `clis.IsEnvToggle(val)` (`0`, `1`, `true`, `false`).
  - Reject any non-conforming value (such as a literal API key or token) with exit `2` and **MUST NOT echo the rejected value** in stderr or JSON error output (Constitution VII — print only the key name, e.g. `--env API_KEY: value must be a $NAME reference or boolean toggle (0, 1, true, false)`).

Target selection (mirroring `gig events install`):
- With `--cli C` (repeatable): target the named CLIs (installed or not). Unknown CLI or CLI with no `mcp:` produces a `failed` action for that CLI while other CLIs proceed, and command exits `1`.
- Without `--cli`: target all installed CLIs that declare `mcp:`, reporting uninstalled or non-MCP CLIs as `skipped`.

Per-CLI write semantics & collision protection (Principle XI):
- Read existing config file (if missing, treat as empty document).
- Inspect existing server entry at `<key>.<name>`:
  - Absent → write new marked entry; action `written` (or `would-write` under `--dry-run`).
  - Present with `_gig_owner == <tool>` → compare desired vs existing; if identical, action `unchanged`; otherwise update in place, action `written` (or `would-write`).
  - Present with NO `_gig_owner` (unmarked user-owned) → **REFUSE** with action `failed` (`server "<name>" already exists in <path> and is user-owned; refusing to overwrite`), leave file untouched, exit `1`.
  - Present with `_gig_owner == <other>` → **REFUSE** with action `failed` (`server "<name>" in <path> is owned by "<other>"; refusing to overwrite`), leave file untouched, exit `1`.
- Per-installer wire formats:
  - **`json-map`** (`claude`, `pi`, `agy`, `copilot`, `kimi`): navigates/creates dot-separated `key` object (`mcpServers`), preserves all unrelated top-level keys and sibling servers; writes:
    - stdio: `{"command": argv[0], "args": argv[1:] (if len>1), "env": {...} (if non-empty), "_gig_owner": "<tool>"}`
    - http: `{"url": "<url>", "_gig_owner": "<tool>"}`
  - **`toml-table`** (`codex`): line-preserving atomic TOML edit on `config.toml` that preserves all comments, unrelated top-level keys, `[features]`, and sibling `[mcp_servers.<other>]` tables; writes:
    - stdio: `[mcp_servers.<quoted-or-bare-name>]` with `command = "..."`, optional `args = [...]`, `_gig_owner = "<tool>"`, and optional `[mcp_servers.<quoted-or-bare-name>.env]` table (`KEY = "$REF"`).
    - http: `[mcp_servers.<quoted-or-bare-name>]` with `url = "..."` and `_gig_owner = "<tool>"`.
  - **`opencode-json`** (`opencode`): navigates/creates dot-separated `key` (`mcp.servers`), preserves all unrelated top-level keys and sibling servers; writes:
    - stdio: `{"type": "local", "command": argv, "environment": {...} (if non-empty), "_gig_owner": "<tool>"}`
    - http: `{"type": "remote", "url": "<url>", "_gig_owner": "<tool>"}`
- Record persistence (`~/.config/gig/mcp.d/<tool>.yaml`):
  - Under `--dry-run`, writes neither any CLI config nor `mcp.d/<tool>.yaml`.
  - On real install (when at least one target succeeded or was unchanged and no usage error occurred), upserts `<name>` into `~/.config/gig/mcp.d/<tool>.yaml` atomically (`servers: { <name>: { transport, argv?, url?, env? } }`, where `env` holds only validated `$REF`/toggle strings).

#### 3.2 `gig mcp rm`

```
gig mcp rm --by <tool> [<name>] [--cli C]... [--dry-run] [--json]
```

- `--by <tool>` is required (same validation).
- Optional `<name>` (0 or 1 positional arg):
  - When `<name>` is given: remove `<name>` ONLY if its content carries `_gig_owner == <tool>`. If `<name>` exists without `_gig_owner` or owned by another tool, leave it untouched and report action `absent` (never clobber or remove user/other-tool servers; never fail just because user owns a server of that name — or report `skipped`/`absent` cleanly; specifically, when removing `<name>`, only entries marked with `<tool>` are eligible for removal).
  - When `<name>` is omitted: remove ALL server entries in each target CLI whose content carries `_gig_owner == <tool>`, leaving all user and other-tool servers intact.
- Not gated on CLI being installed on `PATH` (works even after a CLI binary is uninstalled, mirroring `gig events rm`).
- Preserves clean JSON indentation and clean TOML formatting (including removing `[mcp_servers.<name>.env]` and any other subtables under `[mcp_servers.<name>.*]` when removing `<name>`).
- Record cleanup (when `--cli` is NOT given and not `--dry-run`):
  - With `<name>`: remove `<name>` from `mcp.d/<tool>.yaml`, and delete the file if `servers` becomes empty.
  - Without `<name>`: delete `mcp.d/<tool>.yaml`.
  - With `--cli`: keep `mcp.d/<tool>.yaml` intact (mirroring `gig events rm --cli`).

### Part 4 — `gig doctor` MCP Rows, Documentation & Demo Evidence

1. **`gig doctor` (`src/internal/doctor/mcp.go`)**:
   - Add `CheckMCPPrefix = "mcp:"` and `captureMCPChecks(root, defs)` in `PathChecks`, appended in `Report` right after `c.events`.
   - For each installed CLI that holds marked MCP entries (read-only, no exec beyond `LookPath`), emit one `mcp:<cli>` check:
     - `ok` when all marked entries are current and runnable (detail e.g. `hexokit/linear current`).
     - `warn` (non-fatal, mirroring `events:<cli>`) when any marked entry is stale or dangling or config is unreadable (detail naming affected entries + `; run gig mcp status`).
2. **Living spec matrix (`docs/specs/cli-support.md`)**:
   - Update Axis 14 (`MCP Configuration`) status from `Planned (G4)` to `Shipped`.
   - Replace `planned` in the `MCP (G4)` column for all 7 CLIs with `✓` and concise format/path notes.
3. **Site & skill docs**:
   - Update `docs/site/clis.md` with an `## MCP configuration` section and 7-CLI table.
   - Update `docs/site/skill.md` with `gig mcp ls|status|install|rm` and doctor `mcp:<cli>` rows, then run `just sync-skill` to keep `src/cmd/gig/skill.md` identical.
   - Update `src/cmd/gig/main.go` root Long description and `complete.go` shell completion for `mcp` subcommands and `--cli` flag.
4. **PR evidence (`docs/demos/mcp.demo`)**:
   - Add `docs/demos/mcp.demo` exercising `gig mcp ls`, `gig mcp install --by ...` (stdio + `--env` + `--url` + `--dry-run`), `gig mcp status`, `gig doctor`, and `gig mcp rm` under the isolated rig (`HOME` + fake CLIs on `PATH`), and run `just demo mcp --before`.
5. **Binary link check**: Verify `go test ./...` passes including the no-`net/http` / no-`crypto/tls` binary link-check test.

## Affected Memory

- `cli/commands`: (modify) Document `gig mcp ls|status|install|rm`, `gig doctor` `mcp:<cli>` rows, and updated `events` help note.
- `cli/json-envelope`: (modify) Document schema-1 JSON envelopes for `gig mcp ls`, `gig mcp status`, `gig mcp install`, `gig mcp rm`, and `mcp` field on `gig clis show --json` / `gig clis --json --full`.
- `resolution/agent-cli-definitions`: (modify) Document the `mcp:` definition block (`installer`, `path`, `project`, `key`), validation rules, `extends` replace-whole semantics, and the 7 shipped CLI entries.
- `resolution/mcp`: (new) Document MCP config management: the three built-in installers (`json-map`, `toml-table`, `opencode-json`), `_gig_owner` content-based ownership mark, collision refusal, `$REF`/toggle env-only policy & secret redaction, `mcp.d/<tool>.yaml` records, status drift/dangling detection, and `gig doctor` `mcp:<cli>` rows.

## Impact

- **Constitution**: `fab/project/constitution.md` (`1.9.1 → 1.10.0`, Principles V & XI).
- **CLI Definitions**: `src/internal/clis/definition.go`, `raw.go`, `flatten.go`, new `mcp.go`, `mcp_test.go`, and all 7 `src/internal/clis/shipped/*.yaml`.
- **New internal package**: `src/internal/mcp/` (types, fileio, record, readers/writers for `json-map`, `toml-table`, `opencode-json`, list/status/install/remove operations, unit tests).
- **Commands & rendering**: `src/cmd/gig/mcp.go`, `src/cmd/gig/mcp_test.go`, `src/cmd/gig/main.go`, `src/cmd/gig/events.go` (help note), `src/cmd/gig/complete.go`, `src/internal/render/mcp.go`.
- **Doctor**: `src/internal/doctor/mcp.go`, `src/internal/doctor/paths.go`, `src/internal/doctor/report.go`, `src/cmd/gig/doctor_test.go` (or `mcp_doctor_test.go`).
- **Docs & demo**: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, `src/cmd/gig/skill.md` (`just sync-skill`), `docs/demos/mcp.demo`, `fab/project/context.md`.
- **Invariants preserved**: Zero `net/http` or `crypto/tls` imports; zero network calls; zero secret storage/echoing; resolve path (`who`, `start`, `run`) completely untouched.

## Open Questions

None — all design decisions are settled by `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md` (including pre-approved Constitution XI amendment and standing defaults) and all 7 CLIs' MCP formats and mark tolerances were verified live at intake.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Amend Constitution XI & V (`1.9.1 → 1.10.0`) as Part 1 | Explicitly pre-approved in `26-12-19-gig-cli-facts-v2.md` § Constitution Amendment (Pre-Approved for G4) | S:100 R:85 A:100 D:100 |
| 2 | Certain | Use `_gig_owner` string field inside each server's JSON object or TOML table as the content-based ownership mark | Required by Constitution XI (content-based mark, never comments/position) and live-verified against all 7 installed CLIs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`) with zero parser errors | S:95 R:85 A:95 D:95 |
| 3 | Certain | Ship `mcp:` facts for all 7 CLIs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`), including `kimi` (`${KIMI_CODE_HOME:-~/.kimi-code}/mcp.json`) and `opencode` (`key: mcp.servers`) | Empirically verified against all 7 installed CLI binaries during intake (`claude 2.1.352`, `codex 0.179.0`, `pi 1.10.0`, `agy 1.6.1`, `copilot 1.0.129`, `opencode 2.5.1`, `kimi 2.10.1`) | S:95 R:90 A:100 D:95 |
| 4 | Certain | Enforce `clis.IsEnvRef` (`$NAME`) or `clis.IsEnvToggle` (`0`/`1`/`true`/`false`) on `--env`, refuse embedded URL credentials, and redact all env/header values in `gig mcp ls` | Explicitly mandated by Plan § G4 and Constitution Principle VII (no secrets stored, printed, or logged) | S:100 R:90 A:100 D:100 |
| 5 | Certain | Make `mcp:` replace-whole through `extends` (same as `meta`, `home`, `instructions`, `commands`, `install`) | Prevents a child definition from inheriting a mismatched `installer` / `key` / `path` combination while matching recent G1–G3 definition blocks | S:80 R:85 A:90 D:85 |
| 6 | Certain | `json-map` writes standard `url` for HTTP servers while its reader recognizes both `url` and `serverUrl` | Live-verified that `agy mcp list`, `claude`, `pi`, `copilot`, and `kimi` all accept `url`, while existing user-authored `agy` configs use `serverUrl` | S:85 R:90 A:95 D:85 |
| 7 | Certain | Mirror `gig events` CLI conventions for `gig mcp` (`--by <tool>`, `--cli`, `--dry-run`, `--json`, `mcp.d/<tool>.yaml`, `mcp:<cli>` non-fatal doctor rows, exit 1 on stale/dangling on installed CLIs) | Plan § G4 explicitly specifies mirroring `events.d/<tool>.yaml` and `events:<cli>` doctor rows for toolkit consistency | S:90 R:85 A:95 D:90 |

7 assumptions (7 certain, 0 confident, 0 tentative, 0 unresolved).
