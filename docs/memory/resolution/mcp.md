---
type: memory
description: "MCP server configuration across shipped CLIs: the three built-in installers (json-map, toml-table, opencode-json), content-based _gig_owner ownership marks, collision refusal, $NAME/toggle-only env policy and secret redaction, safe file I/O, mcp.d records, drift/dangling status detection, shared jsonedit/tomledit helpers, and doctor mcp:<cli> rows."
---
# MCP Configuration

**Domain**: resolution

## Overview

Each agent CLI stores MCP (Model Context Protocol) server definitions in a different config file, serialization format, nested key path, and server object shape. Each CLI definition declares its MCP layout under `mcp:` ([agent-cli-definitions](/resolution/agent-cli-definitions.md#requirement-mcp)), while `src/internal/mcp/` implements read-only inspection, ownership-marked installation/removal, and drift/dangling detection exposed via `gig mcp ls|status|install|rm` (`src/cmd/gig/mcp.go`, [commands](/cli/commands.md#requirement-gig-mcp)) and `gig doctor` `mcp:<cli>` rows (`src/internal/doctor/mcp.go`). Low-level order-preserving JSON editing and line-preserving TOML scanning live in shared packages `src/internal/jsonedit/` and `src/internal/tomledit/`, reused by both `internal/mcp` and `internal/events`.

## Requirements

### Requirement: Content-based `_gig_owner` ownership and collision protection
Every MCP server entry written by `gig mcp install --by <tool> <name>` SHALL embed `OwnerField` (`"_gig_owner": "<tool>"` in JSON; `_gig_owner = "<tool>"` in TOML) directly inside the server entry's own object or table (Constitution XI). Recognition during `install`, `rm`, `ls`, and `status` MUST use the `_gig_owner` field in the CLI's config file, never comments, position, or `mcp.d/` alone:

- If `<name>` is absent, `install` writes the new marked entry (`written` or `would-write`).
- If `<name>` exists with `_gig_owner == <tool>`, `install` is idempotent (`unchanged` when canonical content matches, `written` otherwise).
- If `<name>` exists with no `_gig_owner` (unmarked user-owned) or with `_gig_owner == <otherTool>`, `install` MUST refuse that CLI (`action: "failed"` explaining the owner), leave the file byte-unchanged, continue remaining `--cli` targets, and exit `1`.
- `gig mcp rm --by <tool> [<name>]` removes ONLY entries whose on-disk content carries `_gig_owner == <tool>`, leaving user-owned and other-tool servers untouched (`action: "absent"` when `<name>` is absent or owned elsewhere).

### Requirement: Built-in installers and wire formats
Three built-in installers are registered for `mcp.installer.reader`:

| Installer | CLIs | Key navigation | Stdio wire shape | HTTP wire shape |
|---|---|---|---|---|
| `json-map` | `claude`, `pi`, `agy`, `copilot`, `kimi` | Dot-separated `mcp.key` (`mcpServers`) | `{"command": argv[0], "args"?: argv[1:], "env"?: {...}, "_gig_owner": tool}` | `{"url": url, "_gig_owner": tool}` |
| `toml-table` | `codex` | `[<key>.<name>]` (bare or TOML-quoted `<name>`) | `command`, optional `args`, `_gig_owner`, optional `[<key>.<name>.env]` | `url`, `_gig_owner` |
| `opencode-json` | `opencode` | Dot-separated `mcp.key` (`mcp.servers`) | `{"type": "local", "command": argv, "environment"?: {...}, "_gig_owner": tool}` | `{"type": "remote", "url": url, "_gig_owner": tool}` |

- **`json-map` dual URL read**: While `install` always writes `"url"`, the reader recognizes both `"url"` and `"serverUrl"` (used by user-authored `agy` configs) during `gig mcp ls`.
- **`json-map` / `opencode-json` cleanup**: Implemented via `src/internal/jsonedit/`. Preserves unrelated top-level keys, key order, indent unit, trailing newline, and non-HTML-escaped strings; deletes empty parent maps created along `mcp.key` when `rm` leaves them empty.
- **`toml-table` line-preserving edits**: Implemented via `src/internal/tomledit/`. Preserves comments, unrelated tables (`[features]`, `[mcp_servers.<other>]`), and line endings; removes `[<key>.<name>]` together with any nested `[<key>.<name>.*]` subtables cleanly and collapses joined blank runs. `ParseInlineTable` strips trailing `#` comments outside quotes so inline `env`/`headers` tables with end-of-line comments surface their keys in `gig mcp ls`. Hand-added header subtables (`[mcp_servers.<name>.http_headers]` or `headers`) or hand-edited empty `args = []` (`hasArgs` tracked in `tomlCanonicalKey`) mark the entry `stale` in `status`.

### Requirement: Secret prevention and redaction (Constitution VII)
`gig mcp` SHALL never accept, store, log, or print secret values:

- `gig mcp install` validates `--by` (`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`), `<name>` (`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`), transport exclusivity (`-- <argv...>` vs `--url <url>`), non-empty `argv` without control chars, HTTP(S) URL with host and no whitespace/control chars/userinfo, and `--env KEY=VAL` (stdio only) where `KEY` matches `^[A-Za-z_][A-Za-z0-9_]*$` and `VAL` satisfies `clis.IsEnvRef` (`$NAME`) or `clis.IsEnvToggle` (`0`, `1`, `true`, `false`). All usage validations run before any file I/O (exit `2`), and error messages MUST NEVER echo rejected `--env` values or URL credentials.
- `gig mcp ls` extracts only sorted `env_keys` (from `env` or `environment`) and sorted `header_keys` (from `headers` or `http_headers`), never values, and strips any embedded userinfo from URLs (`RedactURL`).

### Requirement: Safe file I/O and path checks
`ExpandMCPPath` expands `mcp.path` at call time via `clis.ExpandSkillDir` and refuses any expanded path containing a `..` component (`DotDotPathError`). `readConfig` and `withConfig` check `os.Lstat` and open with `O_RDONLY|O_NONBLOCK|O_NOFOLLOW`, refusing symlinks, FIFOs, directories, devices, and files exceeding `MaxConfigSize` (4 MiB) without blocking. Real writes serialize under an advisory `flock` keyed on the target path in `$XDG_STATE_HOME/gig/mcp-locks/` (`~/.local/state/gig/mcp-locks/`) and write atomically via temp file + `chmod` + `fsync` + `rename` preserving file permissions (`0600` default for new files).

### Requirement: `mcp.d` records, `status`, and `gig doctor` rows
- **Records**: `~/.config/gig/mcp.d/<tool>.yaml` stores `{servers: {<name>: {transport, argv?, url?, env?}}}` (updated atomically on real `install` when at least one target ended `written` or `unchanged`, never on `--dry-run`). `rm` without `--cli` removes `<name>` from `mcp.d/<tool>.yaml` (deleting the file if empty, or deleting the whole file when `<name>` is omitted); `rm --cli` leaves the record intact. `ReadRecords` is fail-open with warnings on malformed/non-regular files.
- **Status (`mcp.Status`)**: Produces one `StatusRow` per `(cli, tool, server)` covering all marked on-disk entries and (for installed CLIs) all `mcp.d/` records. States are `current` (matches `mcp.d/` and runnable), `stale` (orphaned mark without `mcp.d/` record, or on-disk fields/subtables differ from `mcp.d/`), `dangling` (stdio `argv[0]` missing from `PATH` or non-executable absolute path; `runnable: false`, while HTTP servers use `runnable: null`), and `missing` (`present: false`). `gig mcp status` exits `1` when any installed CLI has a `stale` or `dangling` row or unreadable config (emitted with `tool: "*"`, `server: "*"`).
- **Doctor (`src/internal/doctor/mcp.go`)**: Emits one `mcp:<cli>` row (`CheckMCPPrefix = "mcp:"`) per installed CLI holding marked MCP entries (`OK` when all are `current`; `Warn` appending `; run gig mcp status` when stale, dangling, or unreadable; never `Fail`). `who`, `start`, and `run` never call `internal/mcp`.

## Design Decisions

### Content-Based `_gig_owner` Field for MCP Ownership
**Decision**: Embed `"_gig_owner": "<tool>"` (JSON) or `_gig_owner = "<tool>"` (TOML) directly inside each managed MCP server entry, paired with `~/.config/gig/mcp.d/<tool>.yaml` registration records for drift detection.
**Why**: Constitution XI forbids relying on comments, position, or surrounding blocks because CLIs rewrite their own configs and drop comments. Live probes against all 7 shipped CLIs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`) confirmed all 7 parse configs containing `_gig_owner` cleanly without error.
**Rejected**: Comment markers (stripped on JSON/TOML rewrite), env-var markers (`GIG_MCP_OWNER`, which do not work on HTTP servers and pollute `codex mcp list` env output), or tracking ownership solely in `mcp.d/` (violates Constitution XI content-recognition rule).
*Introduced by*: 261219-6t5u-mcp-facts-and-managed-install

### Replace-Whole `extends` Semantics for `mcp:`
**Decision**: Treat `mcp:` as replace-whole when flattening `extends` chains in `src/internal/clis/flatten.go`.
**Why**: `installer.reader`, `path`, and `key` are tightly coupled to one CLI's config schema; inheriting one field while overriding another would produce silent corruption (e.g., `toml-table` paired with `mcp.servers` JSON path). Matches `meta`, `home`, `instructions`, `commands`, and `install`.
**Rejected**: Per-field merging of `mcp:` across `extends` (risks mismatched installer/path/key combinations).
*Introduced by*: 261219-6t5u-mcp-facts-and-managed-install

### Standard `url` Writes with Dual `url`/`serverUrl` Reads in `json-map`
**Decision**: `json-map` writes `"url"` for HTTP MCP servers across all 5 JSON-map CLIs (`claude`, `pi`, `agy`, `copilot`, `kimi`), while its reader extracts URLs from either `"url"` or `"serverUrl"`.
**Why**: Live testing showed `agy mcp list` accepts both `"url"` and `"serverUrl"`, while user-authored `agy mcp add` writes `"serverUrl"`. Reading both avoids blind spots on existing `agy` configs without introducing a fourth installer variant.
**Rejected**: Adding a separate `agy-json` installer solely for `serverUrl` (unnecessary code duplication).
*Introduced by*: 261219-6t5u-mcp-facts-and-managed-install

### Shared `internal/jsonedit` and `internal/tomledit` Packages
**Decision**: Extract the order-preserving JSON AST/parser/encoder/canonicalizer into `src/internal/jsonedit/` and the line-preserving TOML scanner/decoder/blank-gap helpers into `src/internal/tomledit/`, consumed by both `src/internal/events/` and `src/internal/mcp/`.
**Why**: Both lifecycle hooks and MCP configs perform non-destructive, format-preserving, credential-safe JSON and TOML edits across the same agent config files; sharing one implementation eliminates drift and duplicated parsers while preserving byte-exact `events` round-tripping.
**Rejected**: Maintaining separate copies inside `internal/events` and `internal/mcp` (duplicates ~800 lines of subtle parser/escaping logic).
*Introduced by*: 261219-6t5u-mcp-facts-and-managed-install
