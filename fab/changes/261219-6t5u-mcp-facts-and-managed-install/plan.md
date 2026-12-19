# Plan: MCP Facts & Managed Install (G4)

**Change**: 261219-6t5u-mcp-facts-and-managed-install
**Intake**: `intake.md`

## Requirements

### Constitution & Governance: Principle XI and Principle V Amendment

#### R1: Constitution XI & V Amendment (`1.9.1 → 1.10.0`)
`fab/project/constitution.md` SHALL be amended from version `1.9.1` to `1.10.0` (Last Amended `2026-12-19`, with a governance changelog comment referencing `261219-6t5u`) per the pre-approved amendment in `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md`:
- Principle XI MUST retain its core rule that `gig` writes into an agent CLI's own configuration only through ownership-marked installers, and SHALL add `gig mcp install` / `gig mcp rm` alongside `gig events install` / `gig events rm` under identical ownership rules: every entry written carries the installing tool's mark inside the entry's own content (never comments, position, or a surrounding block), leaves user and other-tool entries untouched, refuses to clobber unmarked user-owned entries of the same name, and removes only that tool's entries on `rm`. Existing `gig chat import` and telemetry exceptions MUST remain verbatim.
- Principle V SHALL mention the expanded definition facts (`meta`, `home`, `auth`, `instructions`, `commands`, `approval`, `install`, `mcp`, `acp`, `quota`).
- Principles I, VII, and the no-`net/http`/`crypto/tls` binary rule MUST remain untouched.
- `src/cmd/gig/events.go` Long help MUST be updated where it previously claimed `gig events install` is the sole command writing another tool's configuration.

- **GIVEN** `fab/project/constitution.md` at version `1.9.1`
- **WHEN** Part 1 is applied
- **THEN** Governance reads `Version: 1.10.0` and `Last Amended: 2026-12-19`
- **AND** Principle XI names both `gig events` and `gig mcp` with content-based ownership rules and non-clobber guarantees
- **AND** Principle V enumerates the expanded definition facts

### CLI Definitions: MCP Facts Schema & Shipped Data

#### R2: Optional `mcp:` Key on `clis.Definition`
`clis.Definition` SHALL support an optional `mcp:` block (`*clis.MCP`) with strict YAML decoding (`KnownFields(true)`):
- `installer`: required `*MCPInstaller` with `reader` in the closed vocabulary `["json-map", "toml-table", "opencode-json"]` (`MCPInstallerJSONMap`, `MCPInstallerTOMLTable`, `MCPInstallerOpenCodeJSON`).
- `path`: required string satisfying `validUserPath` (`~`, `~/...`, `/...`, or `${NAME:-default}...` with no `..` segments and no extra `$`).
- `project`: optional string satisfying `validSkillProject` (relative path, no leading `/` or `~`, no `..`, no `$`).
- `key`: required non-empty dot-separated key path where every segment matches `^[A-Za-z0-9_-]+$` (no empty segments, no leading/trailing `.`).
- `extends` flattening MUST replace `mcp:` whole when set on a child definition so a child cannot inherit mismatched installer/key/path fields.
- `Definition.Full()` (`gig clis show --json`, `gig clis --json --full`) and `Definition.YAMLView()` (`gig clis show`) SHALL surface `mcp` when present; compact `gig clis --json` (`Summary`) MUST omit it.
- Invalid user definitions with bad `mcp:` values MUST fail open with a warning during `clis.Load`.

- **GIVEN** a CLI YAML containing a valid `mcp:` block
- **WHEN** `gig clis show <name> --json` or `gig clis --json --full` runs
- **THEN** the `mcp` object is included with `installer`, `path`, optional `project`, and `key`
- **AND** a user definition with an unknown `mcp.installer.reader`, a `..` segment in `mcp.path`, an absolute `mcp.project`, or an empty/invalid `mcp.key` is skipped with a warning

#### R3: Verified Shipped `mcp:` Facts for All 7 CLIs
All 7 shipped CLI definitions under `src/internal/clis/shipped/` SHALL declare their live-verified `mcp:` blocks:
- `claude.yaml`: `installer: { reader: json-map }`, `path: "${CLAUDE_CONFIG_DIR:-~}/.claude.json"`, `project: ".mcp.json"`, `key: "mcpServers"`
- `codex.yaml`: `installer: { reader: toml-table }`, `path: "${CODEX_HOME:-~/.codex}/config.toml"`, `project: ".codex/config.toml"`, `key: "mcp_servers"`
- `pi.yaml`: `installer: { reader: json-map }`, `path: "${PI_CODING_AGENT_DIR:-~/.pi/agent}/mcp.json"`, `project: ".pi/mcp.json"`, `key: "mcpServers"`
- `agy.yaml`: `installer: { reader: json-map }`, `path: "~/.gemini/config/mcp_config.json"`, `key: "mcpServers"`
- `copilot.yaml`: `installer: { reader: json-map }`, `path: "${COPILOT_HOME:-~/.copilot}/mcp-config.json"`, `project: ".mcp.json"`, `key: "mcpServers"`
- `opencode.yaml`: `installer: { reader: opencode-json }`, `path: "${XDG_CONFIG_HOME:-~/.config}/opencode/opencode.json"`, `project: "opencode.json"`, `key: "mcp.servers"`
- `kimi.yaml`: `installer: { reader: json-map }`, `path: "${KIMI_CODE_HOME:-~/.kimi-code}/mcp.json"`, `project: ".mcp.json"`, `key: "mcpServers"`

- **GIVEN** the 7 shipped CLI YAMLs loaded via `clis.Load`
- **WHEN** inspected via `HasMCP()` and `gig clis --json --full`
- **THEN** all 7 shipped definitions load without error and carry their verified `mcp` configuration

### MCP Inspection: Read-Only Listing, Status & Secret Redaction

#### R4: `gig mcp ls [cli] [--json]` with Secret Redaction
`gig mcp ls [cli] [--json]` SHALL inspect MCP configurations read-only via `src/internal/mcp/`:
- Without `[cli]`: returns one `ListRow` per installed CLI that declares `mcp:`, in `gig clis` order.
- With `<cli>`: returns one row for that CLI whether installed or not; an unknown CLI exits `1` with a near-miss suggestion; a CLI without `mcp:` returns a row with `installer: null` and empty `servers: []`.
- Each `ListRow` includes `cli`, `installed`, `installer` (`*string`), `path`, optional `project`, `key`, `found` (`bool`), `servers` (`[]ServerSummary`), and optional `detail` (fail-open diagnostic on unreadable/malformed config or non-regular file).
- Each `ServerSummary` reports `name`, `transport` (`stdio`, `http`, or `unknown`), `owner` (`<tool>` from `_gig_owner`, or `"user"` when unmarked), optional `command` (`[]string`), optional `url` (with any embedded `user:pass@` userinfo redacted/stripped), optional sorted `env_keys` (`[]string`), and optional sorted `header_keys` (`[]string`).
- `json-map` reader MUST recognize both `url` and `serverUrl` (used by `agy`) when inspecting existing configs.
- **Principle VII**: Environment variable values, HTTP header values, and URL credentials MUST NEVER appear in stdout, stderr, JSON output, or error messages.
- Safe file I/O MUST refuse symlinks, FIFOs, directories, files > 4 MiB, and expanded paths containing `..` components without blocking.

- **GIVEN** a CLI config containing a user server with literal secret values in `env` and `headers` plus a tool-owned server with `_gig_owner: "hexokit"`
- **WHEN** `gig mcp ls <cli> --json` and human `gig mcp ls <cli>` run
- **THEN** both servers are listed with `owner: "user"` and `owner: "hexokit"` respectively
- **AND** only sorted `env_keys` / `header_keys` are emitted while no secret values appear anywhere in stdout or stderr

#### R5: `gig mcp status [--json]` Drift & Dangling Detection
`gig mcp status [--json]` SHALL read `~/.config/gig/mcp.d/<tool>.yaml` records (fail-open with warnings on malformed files) and snapshot all CLIs with `mcp:`:
- Emits `StatusRow` entries (`cli`, `tool`, `server`, `path`, `present`, `current`, `runnable` (`*bool`, nil for HTTP servers or unrecorded marks), `state`, `detail`) covering every tool-marked server in CLI configs and every recorded server in `mcp.d/`.
- States:
  - `current`: present in config, matches what `install` would write from `mcp.d/<tool>.yaml`, and runnable (`exec.LookPath(argv[0])` succeeds for stdio; `runnable: null` for HTTP).
  - `stale`: present in config with `_gig_owner` but either absent from `mcp.d/<tool>.yaml` (orphaned mark) OR on-disk fields differ from the `mcp.d/<tool>.yaml` record.
  - `dangling`: present stdio server whose recorded `argv[0]` does not resolve on `PATH` (`runnable: false`).
  - `missing`: recorded in `mcp.d/<tool>.yaml` but absent from the CLI's config (`present: false`).
- Exits `1` when any **installed** CLI has a `stale` or `dangling` row (or a config read problem); exits `0` otherwise.

- **GIVEN** an installed CLI whose marked MCP entry was edited externally (stale) or whose stdio binary is missing from `PATH` (dangling)
- **WHEN** `gig mcp status [--json]` runs
- **THEN** the row reports `stale` or `dangling` and the command exits `1`

### MCP Management: Ownership-Marked Install & Removal

#### R6: `gig mcp install` Validation & Secret Prevention
`gig mcp install --by <tool> <name> [--cli C]... [--dry-run] [--env KEY=$REF]... [--json] (-- <argv...> | --url <url>)` SHALL validate all arguments before reading or writing any file, exiting `2` on usage errors:
- `--by <tool>` is required and MUST match `^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`.
- `<name>` is required as the single positional argument before `--` and MUST match `^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`.
- Exactly one of `-- <argv...>` (stdio: non-empty `argv`, non-empty `argv[0]`, no control chars) OR `--url <url>` (HTTP/SSE: valid `http://` or `https://` URL with non-empty host, no whitespace/control chars, no embedded userinfo) MUST be supplied.
- `--env KEY=VAL` (repeatable): refused with exit `2` when combined with `--url`; `KEY` MUST match `^[A-Za-z_][A-Za-z0-9_]*$`; `VAL` MUST satisfy `clis.IsEnvRef(val)` (`$NAME`) or `clis.IsEnvToggle(val)` (`0`, `1`, `true`, `false`).
- On rejected `--env` values or rejected URL credentials, error output MUST NOT echo the rejected secret value (Constitution VII).

- **GIVEN** `gig mcp install --by hexokit linear --env LINEAR_API_KEY=sk-secret-12345 -- npx linear-mcp`
- **WHEN** the command executes
- **THEN** it exits `2` without touching any file
- **AND** `sk-secret-12345` does NOT appear anywhere in stdout or stderr

#### R7: `gig mcp install` Atomic Multi-Format Writers & Collision Protection
For each targeted CLI (all installed CLIs with `mcp:` by default, or the `--cli` named CLIs where unknown/non-MCP names record a failed row and exit `1`):
- Every written server entry embeds `_gig_owner` = `<tool>` inside its own JSON object or TOML table (Constitution XI).
- **Collision protection**:
  - If `<name>` already exists with NO `_gig_owner` (unmarked user-owned) → MUST refuse that CLI (`action: "failed"` explaining user-owned conflict), leave the file byte-unchanged, continue remaining CLIs, and exit `1`.
  - If `<name>` already exists with `_gig_owner == <otherTool>` → MUST refuse that CLI (`action: "failed"` naming `<otherTool>`), leave the file byte-unchanged, continue remaining CLIs, and exit `1`.
  - If `<name>` already exists with `_gig_owner == <tool>` → idempotently update (`action: "written"` if changed, `action: "unchanged"` if identical).
- **Per-installer formats** (preserving all unrelated top-level keys, comments in TOML, and sibling servers):
  - `json-map`: navigates/creates dot-separated `key` (`mcpServers`); stdio writes `{"command": argv[0], "args": argv[1:] (if len>1), "env": {...} (if non-empty), "_gig_owner": "<tool>"}`; http writes `{"url": "<url>", "_gig_owner": "<tool>"}`.
  - `toml-table`: line-preserving atomic TOML edit on `config.toml`; writes `[<key>.<name>]` (quoting `<name>` if not a bare TOML key) with `command`/`args` or `url`, `_gig_owner = "<tool>"`, and `[<key>.<name>.env]` subtable when env is non-empty.
  - `opencode-json`: navigates/creates dot-separated `key` (`mcp.servers`); stdio writes `{"type": "local", "command": argv, "environment": {...} (if non-empty), "_gig_owner": "<tool>"}`; http writes `{"type": "remote", "url": "<url>", "_gig_owner": "<tool>"}`.
- **Dry-run & records**: `--dry-run` emits `would-write` / `unchanged` / `failed` and writes neither any CLI config nor `~/.config/gig/mcp.d/<tool>.yaml`. On real install, upserts `<name>` into `~/.config/gig/mcp.d/<tool>.yaml` atomically when at least one CLI succeeded/was unchanged.

- **GIVEN** an existing config with a user-owned server `linear`, another tool's server `github`, and an empty/new server slot `sentry`
- **WHEN** `gig mcp install --by hexokit linear -- /bin/echo hi` runs
- **THEN** the CLI is refused without modifying the config file and exit code is `1`
- **AND** installing `sentry` succeeds atomically, preserving both `linear` and `github` byte-cleanly, and re-running reports `unchanged`

#### R8: `gig mcp rm` Ownership-Scoped Removal
`gig mcp rm --by <tool> [<name>] [--cli C]... [--dry-run] [--json]` SHALL remove ONLY entries whose on-disk content carries `_gig_owner == <tool>` (Constitution XI):
- Not gated on the CLI binary being installed on `PATH` (visits all CLIs with `mcp:` when `--cli` is omitted).
- When `<name>` is supplied, removes `<name>` only if marked `_gig_owner == <tool>`; an unmarked user server or another tool's server of the same name is left untouched (`action: "absent"`).
- When `<name>` is omitted, removes all entries marked `_gig_owner == <tool>`, leaving all user and other-tool servers intact.
- For `toml-table`, removes both `[<key>.<name>]` and any nested subtables (`[<key>.<name>.env]`, `[<key>.<name>.*]`) while preserving surrounding tables and comments cleanly.
- `--dry-run` reports `would-remove` / `absent` and modifies nothing.
- When `--cli` is omitted and not `--dry-run`, removes `<name>` from `~/.config/gig/mcp.d/<tool>.yaml` (deleting the file if empty, or deleting the whole file when `<name>` is omitted). With `--cli`, leaves `mcp.d/<tool>.yaml` intact.

- **GIVEN** a CLI config containing a user server, tool A's server, and tool B's two servers
- **WHEN** `gig mcp rm --by toolB` runs
- **THEN** only tool B's two servers (and any TOML `.env` subtables) are removed, leaving the user server and tool A's server intact and cleanly formatted

### Diagnostics & Documentation: Doctor Rows, Support Matrix, Docs & PR Evidence

#### R9: `gig doctor` MCP Rows
`src/internal/doctor/` SHALL add `CheckMCPPrefix = "mcp:"` and `captureMCPChecks(root, defs)` in `PathChecks`, rendered in `Report` after `events:<cli>` rows:
- For each installed CLI that holds marked MCP entries (read-only + `LookPath`, no agent exec), emits one `mcp:<cli>` check:
  - `ok` when all marked entries are current and runnable.
  - `warn` (non-fatal, mirroring `events:<cli>`) when any marked entry is stale, dangling, or unreadable, appending `; run gig mcp status`.
- Resolve path (`who`, `start`, `run`) MUST NOT call `internal/mcp`.

- **GIVEN** an installed CLI with current marked MCP entries and another installed CLI with a stale marked MCP entry
- **WHEN** `gig doctor --json` runs
- **THEN** the report contains `mcp:<cli1>` with `status: "ok"` and `mcp:<cli2>` with `status: "warn"` (non-fatal)

#### R10: Living Support Matrix, Site Docs, Skill Sync, Demo Evidence & Binary Link Invariant
- `docs/specs/cli-support.md`: Axis 14 status updated `Planned (G4)` → `Shipped`; all 7 CLIs' `MCP (G4)` column updated from `planned` to `✓` with config path/format notes.
- `docs/site/clis.md`: add `## MCP configuration` section and 7-CLI summary table.
- `docs/site/skill.md`: document `gig mcp ls|status|install|rm` and doctor `mcp:<cli>` rows; run `just sync-skill` so `src/cmd/gig/skill.md` matches byte-for-byte.
- `fab/project/context.md`: update overview and repository layout for `internal/mcp/` and `gig mcp`.
- `src/cmd/gig/main.go` and `src/cmd/gig/complete.go`: register `mcpCmd()` and shell completion for `mcp` subcommands and `--cli`.
- `docs/demos/mcp.demo`: commit isolated-rig demo exercising `gig mcp ls`, `install` (stdio + `--env` + `--url` + `--dry-run`), `status`, `doctor`, and `rm`.
- The existing binary link-check test MUST pass (zero `net/http` or `crypto/tls` symbols linked).

- **GIVEN** the completed build
- **WHEN** `just test` runs
- **THEN** all unit, binary, skill-sync, demo, and no-`net/http`/`crypto/tls` tests pass

### Design Decisions

#### Content-Based `_gig_owner` Field for MCP Ownership
**Decision**: Embed `"_gig_owner": "<tool>"` (JSON) or `_gig_owner = "<tool>"` (TOML) directly inside each managed MCP server entry, paired with `~/.config/gig/mcp.d/<tool>.yaml` registration records for drift detection.
**Why**: Constitution XI forbids relying on comments, position, or surrounding blocks because CLIs rewrite their own configs and drop comments. Live probes during intake confirmed all 7 shipped CLIs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`) parse configs containing `_gig_owner` cleanly without error.
**Rejected**: Comment markers (stripped on JSON/TOML rewrite), env-var markers (`GIG_MCP_OWNER`, which don't work on HTTP servers and pollute `codex mcp list` env output), or tracking ownership solely in `mcp.d/` (violates Constitution XI content-recognition rule).
*Introduced by*: 261219-6t5u-mcp-facts-and-managed-install

#### Replace-Whole `extends` Semantics for `mcp:`
**Decision**: Treat `mcp:` as replace-whole when flattening `extends` chains in `src/internal/clis/flatten.go`.
**Why**: `installer.reader`, `path`, and `key` are tightly coupled to one CLI's config schema; inheriting one field while overriding another would produce silent corruption (e.g., `toml-table` paired with `mcp.servers` JSON path). Matches `meta`, `home`, `instructions`, `commands`, and `install`.
**Rejected**: Per-field merging of `mcp:` across `extends` (risks mismatched installer/path/key combinations).
*Introduced by*: 261219-6t5u-mcp-facts-and-managed-install

#### Standard `url` Writes with Dual `url`/`serverUrl` Reads in `json-map`
**Decision**: `json-map` writes `"url"` for HTTP MCP servers across all 5 JSON-map CLIs (`claude`, `pi`, `agy`, `copilot`, `kimi`), while its reader extracts URLs from either `"url"` or `"serverUrl"`.
**Why**: Live testing showed `agy mcp list` accepts both `"url"` and `"serverUrl"`, while user-authored `agy mcp add` writes `"serverUrl"`. Reading both avoids blind spots on existing `agy` configs without introducing a fourth installer variant.
**Rejected**: Adding a separate `agy-json` installer solely for `serverUrl` (unnecessary code duplication).
*Introduced by*: 261219-6t5u-mcp-facts-and-managed-install

### Non-Goals

- Project-level MCP writes (`.mcp.json`, `.pi/mcp.json`, etc.) — G4 manages user-scope configs and exposes `mcp.project` as a declarative fact on definitions and `gig mcp ls`.
- OAuth login flows or live HTTP probing of remote MCP servers — `gig` never links `net/http` or `crypto/tls` and makes zero network calls.
- Changes to `fab-kit`, `hexokit`, or `shll-cli` — out of scope for this plan.

## Tasks

> **TDD rule (Constitution IX & Plan Rule 3)**: Every behavioral part MUST write and commit failing tests (`test:`) before the implementation commit that makes them pass. All command tests run the built binary under a temporary `HOME` and fake agent CLIs on a temporary `PATH`.

### Phase 1: Constitution Amendment (Part 1)

- [x] T001 Amend `fab/project/constitution.md` (`1.9.1 → 1.10.0`, Principles XI & V, governance changelog comment) and update the sole-writer phrasing in `src/cmd/gig/events.go` Long help <!-- R1 -->

### Phase 2: `mcp:` Definition Schema & Shipped Facts (Part 2a)

- [x] T002 Write failing unit tests in `src/internal/clis/mcp_test.go` covering `mcp:` schema validation (known installers, `validUserPath`, `validSkillProject`, dot-key segments, unknown fields, `extends` replace-whole, fail-open warnings, `Full()`/`YAMLView()`/`Summary()`, and all 7 shipped YAMLs) and commit `test:` <!-- R2, R3 -->
- [x] T003 Implement `MCP`/`MCPInstaller` types, `HasMCP()`, `checkMCP` validation, `extends` flattening, and `Full()`/`YAMLView()` surfacing across `src/internal/clis/definition.go`, `src/internal/clis/raw.go`, `src/internal/clis/flatten.go`, and new `src/internal/clis/mcp.go`, and populate verified `mcp:` blocks in all 7 `src/internal/clis/shipped/*.yaml` files; commit implementation <!-- R2, R3 -->

### Phase 3: `internal/mcp` Core, Read-Only `ls`/`status` & Managed `install`/`rm` (Parts 2b & 3)

- [x] T004 Write failing unit tests in `src/internal/mcp/mcp_test.go` covering safe file I/O (symlinks, FIFOs, `..` paths), secret redaction (env/header key names only, URL userinfo stripping), `json-map` / `toml-table` / `opencode-json` readers & writers, `_gig_owner` collision refusal (user-owned & other-tool), `$REF`/toggle-only env validation without secret echoing, TOML comment/sibling preservation and subtable cleanup, `mcp.d/<tool>.yaml` records, and `List`/`Status`/`Install`/`Remove` semantics; commit `test:` <!-- R4, R5, R6, R7, R8 -->
- [x] T005 Implement `src/internal/mcp/` core infrastructure: `types.go`, `fileio.go` (safe path expansion, regular-file & symlink/FIFO/size guards, atomic writes), `record.go` (`mcp.d/<tool>.yaml` fail-open read + atomic write/remove), and `validate.go` (`--by`, server `<name>`, `--env` `$REF`/toggle check without echoing secrets, `--url` validation refusing credentials) <!-- R4, R5, R6 -->
- [x] T006 Implement the three built-in MCP installers in `src/internal/mcp/`: `install_json.go` (`json-map` and `opencode-json` dot-path JSON readers/writers with `url`/`serverUrl` read support and key-preserving edits) and `install_toml.go` (`toml-table` line-preserving atomic reader/writer/remover preserving comments, unrelated tables, and handling `[<key>.<name>.*]` subtables) <!-- R4, R7, R8 --> <!-- rework: extract shared jsonedit & tomledit packages reused by both internal/events and internal/mcp; remove unused fields (hasArgs or include in canonical key, tomlContext.outside/finalDepth); fix TOML header subtables to set extraKeys=true and strip trailing comments in parseTOMLInlineTable -->
- [x] T007 Implement high-level operations in `src/internal/mcp/mcp.go` (`ListRows`, `Status`, `Install`, `Remove`) and verify all `src/internal/mcp/` tests pass; commit implementation <!-- R4, R5, R6, R7, R8 --> <!-- rework: add tests for TOML header subtable drift, empty args=[] drift, and inline table trailing comments; remove unreachable ErrNotExist branch in record.go if clean -->

### Phase 4: CLI Surface, Rendering & Doctor Integration (Parts 2b, 3, 4a)

- [x] T008 Write failing binary end-to-end tests in `src/cmd/gig/mcp_test.go` and `src/cmd/gig/mcp_doctor_test.go` (isolated temp `HOME` + fake CLIs on `PATH`) testing `gig mcp ls`, `gig mcp status`, `gig mcp install` (stdio, `--env`, `--url`, `--dry-run`, `--cli`, user/other-tool collision refusal, secret-literal refusal with zero secret echo), `gig mcp rm` (single server & all-for-tool, user/other-tool preservation, uninstalled CLI removal), `gig doctor` `mcp:<cli>` ok/warn rows, and `gig clis show --json` / `--full` `mcp` field; commit `test:` <!-- R4, R5, R6, R7, R8, R9 -->
- [x] T009 Implement `src/internal/render/mcp.go`, `src/cmd/gig/mcp.go`, register `mcpCmd()` in `src/cmd/gig/main.go`, and wire completions in `src/cmd/gig/complete.go` <!-- R4, R5, R6, R7, R8, R10 --> <!-- rework: reuse validateBy from src/cmd/gig/events.go instead of duplicating validateMCPBy -->
- [x] T010 Implement `src/internal/doctor/mcp.go` (`CheckMCPPrefix = "mcp:"`, `captureMCPChecks`) and wire into `src/internal/doctor/paths.go` and `src/internal/doctor/report.go`; verify all `src/cmd/gig/` and `src/internal/doctor/` tests pass; commit implementation <!-- R9 -->

### Phase 5: Living Support Matrix, Docs, Skill Sync & Demo Evidence (Part 4b)

- [x] T011 [P] Update `docs/specs/cli-support.md` (Axis 14 → Shipped; all 7 CLIs' G4 column → `✓` with exact config path/format notes), `docs/site/clis.md` (`## MCP configuration` section + 7-CLI table), and `fab/project/context.md` <!-- R10 -->
- [x] T012 [P] Update `docs/site/skill.md` with `gig mcp ls|status|install|rm` and doctor `mcp:<cli>` rows, then run `just sync-skill` to sync `src/cmd/gig/skill.md` <!-- R10 -->
- [x] T013 Add `docs/demos/mcp.demo` exercising `gig mcp ls`, `install` (stdio + `--env` + `--url` + `--dry-run`), `status`, `doctor`, and `rm` under the isolated rig; run `just test` (verifying all tests including skill-sync, demo validation, and no-`net/http`/`crypto/tls` binary link check pass) <!-- R10 -->

## Execution Order

- T001 (Constitution amendment) executes first as Part 1.
- T002 → T003 (test-first `mcp:` schema & shipped YAMLs).
- T004 → T005 → T006 → T007 (test-first `internal/mcp`).
- T008 → T009 → T010 (test-first CLI commands & doctor rows).
- T011 and T012 can run in parallel after T010, followed by T013.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `fab/project/constitution.md` is bumped to `1.10.0` with Principle XI covering `gig mcp` alongside `gig events` under content-based ownership rules, Principle V naming the expanded facts, and `src/cmd/gig/events.go` help updated
- [x] A-002 R2: `clis.Definition` parses, validates, flattens (replace-whole), and surfaces `mcp:` in `gig clis show` and `gig clis --json --full` while omitting it from compact `gig clis --json`
- [x] A-003 R3: All 7 shipped CLI YAMLs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`) carry their verified `mcp:` blocks and load cleanly
- [x] A-004 R4: `gig mcp ls [cli] [--json]` lists installed MCP-capable CLIs (or a named CLI) with format, path, existence, and server summaries (`owner`, `transport`, `env_keys`, `header_keys`) without exposing any secret values
- [x] A-005 R5: `gig mcp status [--json]` reports `current`, `stale`, `dangling`, and `missing` rows from `mcp.d/` and on-disk configs and exits `1` when an installed CLI has stale/dangling/unreadable state
- [x] A-006 R6: `gig mcp install` enforces all flag/arg validations (`--by`, `<name>`, stdio vs `--url`, `--env` `$REF`/toggle only) with exit `2` before touching files
- [x] A-007 R7: `gig mcp install` writes `_gig_owner`-marked entries atomically across `json-map`, `toml-table`, and `opencode-json`, updates `mcp.d/<tool>.yaml`, supports `--dry-run`, and refuses user-owned or other-tool collisions without touching the file
- [x] A-008 R8: `gig mcp rm` removes only entries carrying `_gig_owner == <tool>` (single server or all-for-tool), cleans TOML subtables and `mcp.d/` records appropriately, preserves user and other-tool servers, and works on uninstalled CLIs
- [x] A-009 R9: `gig doctor` emits `mcp:<cli>` checks (`ok` or non-fatal `warn`) for installed CLIs with marked MCP entries, and `who`/`start`/`run` never invoke `internal/mcp`
- [x] A-010 R10: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, `src/cmd/gig/skill.md`, `fab/project/context.md`, and `docs/demos/mcp.demo` are updated and synced

### Behavioral Correctness

- [x] A-011 R7: Installing into an empty config, a config with existing user servers, and a config with another tool's servers succeeds cleanly and is idempotent (`unchanged` on repeat)
- [x] A-012 R7: `toml-table` install and removal preserve existing Codex comments, `[features]`, and sibling `[mcp_servers.<other>]` tables without corruption
- [x] A-013 R4: `json-map` reader recognizes both `url` and `serverUrl` (e.g., user-authored `agy` configs)

### Scenario Coverage

- [x] A-014 R2, R3, R4, R5, R6, R7, R8, R9: Unit and binary tests cover all GIVEN/WHEN/THEN scenarios under isolated temp `HOME` and fake `PATH` with git history showing failing `test:` commits ahead of implementation commits (Constitution IX)

### Edge Cases & Error Handling

- [x] A-015 R4, R7, R8: Symlinks, FIFOs, oversized files, malformed JSON/TOML, and `..` path components are safely refused or reported fail-open without blocking or corrupting user files
- [x] A-016 R7, R8: `--dry-run` writes zero files (neither CLI config nor `mcp.d/<tool>.yaml`), and per-CLI failures (unknown `--cli`, collision) do not abort sibling targets

### Code Quality

- [x] A-017 Pattern consistency: New packages and commands mirror `internal/events`, `cmd/gig/events.go`, and `internal/doctor/events.go` naming, error handling, and JSON envelope conventions
- [x] A-018 No unnecessary duplication: Reuses existing helpers (`clis.ExpandSkillDir`, `clis.IsEnvRef`, `clis.IsEnvToggle`, `config.AtomicWrite`, `envelope`, `toolkit`, `launch.Installed`) without duplicating utilities
- [x] A-019 Focused functions & named constants: Avoids god functions (>50 lines without clear reason) and magic strings (`OwnerField`, installer/action/state constants named cleanly) per `fab/project/code-quality.md`
- [x] A-020 TDD discipline: Test strategy (`tdd` in `fab/project/code-quality.md` / Constitution IX) followed across all behavioral parts

### Security

- [x] A-021 R4, R6: Literal secrets passed to `--env` or embedded credentials in `--url` are refused without echoing the secret value; `gig mcp ls` never outputs env values or HTTP header values (Constitution VII)
- [x] A-022 R10: Built binary links zero `net/http` or `crypto/tls` symbols (existing link-check test passes)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use `_gig_owner` string field inside each server object/table as the content mark across all 3 installers | Live-verified against all 7 installed CLIs with zero parser errors; satisfies Constitution XI | S:95 R:85 A:95 D:95 |
| 2 | Certain | Make `mcp:` replace-whole through `extends` | Prevents inheriting mismatched `installer`/`path`/`key` combinations; matches G1–G3 blocks | S:85 R:85 A:90 D:85 |
| 3 | Certain | Refuse `--env` combined with `--url` (exit 2) and refuse URL userinfo (`user:pass@`) without echoing | Stdio env vars do not apply to remote HTTP servers, and embedded URL credentials violate Constitution VII | S:90 R:90 A:95 D:90 |
| 4 | Certain | `json-map` reads both `url` and `serverUrl` while writing standard `url` | Live-verified `agy mcp list` accepts `url` while user `agy mcp add` writes `serverUrl` | S:85 R:90 A:95 D:85 |
| 5 | Confident | On `gig mcp rm --by <tool> <name>`, if `<name>` exists but is user-owned or owned by another tool, leave it untouched and report `absent` (no error) | Mirrors `gig events rm` ownership semantics: `rm` removes only entries carrying `<tool>`'s mark without treating user-owned entries as errors | S:75 R:85 A:85 D:75 |

5 assumptions (4 certain, 1 confident, 0 tentative).
