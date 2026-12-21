---
type: memory
description: "Schema-1 JSON success and error envelopes plus gig run --stream NDJSON events for role decisions, rosters, CLI definitions and install/upgrade, auth status, local quota, chat path/stats/export/import, switch --prepare, skill directories, lifecycle hooks (gig hooks / gig events), MCP server configs, doctor checks, models, presets, context providers (gig context / gig hook), roles and aliases. Covers export bundles, cached models, built-in marks and write refusals."
---
# JSON Envelope

**Domain**: cli

## Overview

Gig's `--json` responses are indented schema-1 objects on stdout, built by `src/internal/envelope`. Command behavior is in [commands](/cli/commands.md).

## Requirements

### Requirement: Success envelope
A success envelope SHALL contain `schema: 1`, `result` and `warnings`. The `warnings` array contains strings and is `[]` when empty. Warnings in that array also go to stderr as `warning: <text>`. Doctor reports warning checks in `result.checks` and sets `warnings` to `[]`. A single-role `gig who` response has a top-level `sources` array. `gig who --all`, `gig clis`, `gig clis show`, `gig clis install`, `gig clis upgrade`, `gig auth status`, `gig quota`, `gig chat`, `gig switch --prepare`, `gig skills dirs`, `gig hooks` (alias `gig events`), `gig mcp`, `gig doctor`, `gig models` and every `gig preset`, `gig context` (alias `gig hook`), `gig role` and `gig alias` subcommand omit top-level `sources`.

### Requirement: `gig who` single-role result
`result` SHALL carry `role`, `registered`, `preset`, `cli`, `model`, `effort`, `command`, `env`, `can` and `skill_prefix`, plus `approval`, `start_prompt` and `chat` when set.

- `approval` is the resolved approval mode (`"bypass"`, `"ask"`, or `"plan"`) and is omitted when the definition declares no `approval` block.
- `command` is `{start, run?, acp?, prompt}`. `start`, `run`, and `acp` are JSON arrays of strings (`start` and `run` after placeholder substitution). `run` is omitted when the definition has no headless form; `acp` is omitted when `can.acp` is false.
- `env` is the definition's `env` map of `$NAME` references and boolean toggle literals (`"0"`, `"1"`, `"true"`, `"false"`), `{}` when none. `$NAME` references are never expanded.
- `can` is `{run, effort?, approval?, resume, fork, export, import, acp, native}`.
- `start_prompt` is the definition's `start_prompt` (`argument` or `flag:<name>`) and is omitted when the definition sets none.
- `chat` is the `<cli>:<id>` reference given to `--resume`/`--fork`, and is omitted when neither is given. `command.run` is unchanged by resume or fork.
- `model` and `effort` are empty strings when nothing set them.
- `preset` is the selected preset's name (`claude` when no source named one; the hook's preset when a hook won).
- `registered` is `true` for a shipped or registered role and `false` for an unknown one.

When the resolver [warns about an unlisted override](/resolution/roles-and-resolver.md#requirement-effort-override-warnings), `warnings` includes `CLI "<cli>" does not list effort "<value>" (lists: <a, b, c>); passing it through`. The success envelope carries the effective value in `result.effort` and the substituted command arguments.

### Requirement: `gig who --all` result
`gig who --all --json` SHALL print one schema-1 envelope with `result` as an array in roster order. For the same inputs, each entry carries the fields and values from `gig who <role> --json`'s `result` plus that lookup's six-layer `sources` array. Every entry has `registered: true`. The envelope omits top-level `sources`.

`warnings` is the de-duplicated union of loading and resolution warnings in order of first appearance. Loading warnings for CLI definitions, presets, role registrations and hook files come first, followed by resolution warnings in roster order. Stderr prints the same list, one `warning: <text>` per entry.

### Requirement: Sources
`sources` SHALL list the layers in precedence order: `flag`, `hook`, `config`, `repo`, `preset`, `cli`. Each entry is `{layer, name?, path?, detail?, set}`. Shadowed values stay visible in lower layers. The resolver applies field precedence and the `--cli` override rule to produce `result`.

- `flag`: no name; `set` holds the `preset`, `cli`, `model`, `effort` and `approval` given as flags, `{}` when none were.
- `hook`: `name` is the hook whose answer won or, when none won, the first hook that named an undefined preset, and is omitted when neither happened. `detail` is that answer's `source` text, omitted when empty. `set` is `{preset: <name it gave>}` or `{}` when no hook answers. A non-empty `--preset` skips hooks and yields `{layer: hook, set: {}}`. See [context-hooks](/resolution/context-hooks.md).
- `config`: no name; `set` is `{preset: <name>}` when `config.yaml` names a preset, else `{}`.
- `repo`: `path` is the nearest `gig.yaml` and is omitted when none was found; `set` is `{preset: <name>}` when it names one, else `{}`.
- `preset` names the selected preset. Its `set` holds the preset's CLI selection for the role when it supplies one, plus any model and effort from the preset's `roles.<role>` entry. The CLI can come from the session or worker fallback. The preset's model and effort stay visible if `--cli` changes the CLI.
- `cli` names the resolved CLI. Its `set` holds the model and effort from the role's definition entry or its fallback entry, plus `approval` from `def.DefaultApproval()` when `approval` is configured. Both layers use the fallback rules in [roles-and-resolver](/resolution/roles-and-resolver.md).

A layer appears even when its `set` is empty. `hook`, `config` and `repo` are shown even when a higher source shadows them, and a source whose name was skipped as undefined still shows the name it holds (the warning says why it did not win).

#### Scenario: Flag shadows the stored sources
- **GIVEN** `config.yaml` naming `claude` and `gig who review --preset claude-codex-kimi --json`
- **WHEN** the envelope is printed
- **THEN** `sources` is `[{flag, {preset: claude-codex-kimi}}, {hook, {}}, {config, {preset: claude}}, {repo, {}}, {preset claude-codex-kimi, {cli: codex}}, {cli codex, {model: gpt-5.6-sol, effort: xhigh, approval: bypass}}]` and `result.preset` is `claude-codex-kimi`

#### Scenario: A hook names the preset
- **GIVEN** hook `hexokit` answering `{"preset":"claude-codex-kimi","source":"group g"}` and `gig who review --json`
- **WHEN** the envelope is printed
- **THEN** `sources[1]` is `{layer: hook, name: hexokit, detail: "group g", set: {preset: claude-codex-kimi}}` and `result.preset` is `claude-codex-kimi`

#### Scenario: Flag shadows preset
- **GIVEN** `gig who review --cli codex --json`
- **WHEN** the envelope is printed
- **THEN** `flag.set` is `{cli: codex}`, the `preset` layer is `{preset claude, {cli: claude}}`, and `result` model and effort come from the `cli` layer

### Requirement: `gig clis` result
`result` SHALL be an array in CLI name order with entries of the form `{name, source, path?, description, extends?, can, installed}`. `source` is `shipped` or `user`, `path` appears only for a user definition, `extends` appears when set and `can` is `{run, effort?, approval?, resume, fork, export, import, acp, native}`. The boolean `installed` is always present and uses the same launch executable check as the human list. Skipped definition warnings appear in `warnings`. See [commands](/cli/commands.md#requirement-gig-clis).

With `--full`, `result` is an array in the same order whose entries are exactly the [definition object](/cli/json-envelope.md#requirement-gig-clis-show-result) that `gig clis show <name> --json` returns, including `installed`. `--full` requires `--json`.

### Requirement: `gig clis show` result
`result` SHALL be the flattened definition: `{name, source, path?, description, extends?, meta?, home?, instructions?, commands?, start, run?, approval?, prompt, roles, can, env, skill_prefix, discover?, process?, skills?, screen?, chat?, events?, mcp?, acp?, auth?, install?, quota?, start_prompt?, verified?, installed}`. Each optional key is omitted when the flattened definition has none and is otherwise present:

- `approval` is `{default?, modes}`.

- `meta` is `{display_name?, homepage?, icon?}`.
- `home` is `{env?, default}`.
- `instructions` is `{user?, project?}`.
- `commands` is `{dirs?, project?}`.
- `discover` is `{"reader": "<name>"}` or `{"argv": [...]}`.
- `process` is `{binary, comm, host?, version?}`; `comm` defaults to `[binary]` and `version` to `[binary, --version]`.
- `skills` is `{dirs, project}`, with both arrays always present under the key when `skills` is set.
- `screen` is `{composer?, walls?, paste_chips?, image_chips?, popups?}`, each array present when set and a wall `{kind, text}`.
- `chat` is `{id, locate?, live?, export?, import?, resume?, fork?}` with the set sub-keys present; `locate` is `{"reader": "<name>"}` or `{"export": [...]}`; `export` and `import` are `{"reader": "<name>"}`.
- `events` is `{installer: {"reader": "<name>"}, path, disable_env?, config_flag?: {path, section, key}, moments: {<moment>: [{"event", "matcher"?}]}, payload?: {chat_field?, mid_turn_sources?, idle_field?}, reply?, note?}`.
- `mcp` is `{installer: {"reader": "<name>"}, path, project?, key}`.
- `acp` is `{argv, adapter?, env?}`.
- `auth` is `{check?: {files?, env?, argv?}, login?}`.
- `install` is `{methods?: [{manager, check?, install?, upgrade?}], acp_adapter?: {binary, methods}}`.
- `quota` is `{"reader": "<name>"}` or `{"argv": [...]}`.
- `start_prompt` is the configured prompt mode.
- `verified` is the version string.
- `installed` is the boolean launch lookup, the same value the `gig clis` list uses.

The compact `gig clis` list entries omit these optional keys, while `gig clis --json --full` carries the full object above on each row.

### Requirement: `gig clis install` and `gig clis upgrade` results
`gig clis install <cli> --json` and `gig clis upgrade <cli> --json` SHALL print a schema-1 envelope (`schema: 1`, `result`, `warnings`, omitting top-level `sources`) whose `result` is `{cli, target, binary?, action, manager, argv, dry_run, exit_code?}`:

- `cli` is the definition name.
- `target` is `"cli"` or `"acp"` (when `--acp` is passed).
- `binary` is the target CLI binary or `acp_adapter.binary`, omitted when empty.
- `action` is `"install"` or `"upgrade"`.
- `manager` is the selected manager from `clis.InstallManagers`.
- `argv` is the resolved argument list.
- `dry_run` is `true` with `--dry-run` (and `exit_code` is omitted), or `false` on live execution (with `exit_code` holding the integer subprocess exit status).

On live runs with `--json`, subprocess stdout and stderr are redirected to `gig`'s stderr so stdout remains pure schema-1 JSON, and any non-zero `exit_code` is propagated as `gig`'s exit code.

### Requirement: `gig auth status` result
`gig auth status [cli] --json` SHALL print a schema-1 envelope (`schema: 1`, `result`, `warnings`, omitting top-level `sources`) whose `result` is an array of `{cli, installed, status, method?, login?}` objects:

- `cli` is the definition name.
- `installed` is a boolean matching `launch.Installed`.
- `status` is one of `"ready"`, `"unauthenticated"`, `"not_installed"`, or `"unknown"`.
- `method` is `"env"`, `"file"`, or `"argv"` when `status` is `"ready"`, and omitted otherwise.
- `login` is the configured `auth.login` command list, omitted when empty.

### Requirement: `gig quota` result
`gig quota [cli] --json` SHALL print a schema-1 envelope (`schema: 1`, `result`, `warnings`, omitting top-level `sources`) whose `result` is an array of `{cli, available, windows, reset_at?, note?}` objects:

- `cli` is the definition name.
- `available` is a boolean indicating whether a local non-secret snapshot was obtained.
- `windows` is always a JSON array (`[]` when empty) of `{name, used_percent?, window_minutes?, reset_at?}` objects.
- `reset_at` is an RFC 3339 UTC timestamp string (earliest window reset), omitted when unknown.
- `note` is a short non-secret status or plan note, omitted when empty.

### Requirement: `gig skills dirs` result
`gig skills dirs [cli] --json` SHALL print a schema-1 envelope whose `result` is an array of `{cli, dirs, project}` in `gig clis` order:

- `cli` is the definition name.
- `dirs` is the user-scope directories expanded to absolute paths at call time, `[]` when the definition has none.
- `project` is the project-scope directories as written (relative to a repository root), `[]` when none.

Both arrays are always present. An explicitly empty CLI argument is an unknown-CLI error, not the list form. See [commands](/cli/commands.md#requirement-gig-skills-dirs-cli).

### Requirement: `gig chat` results
`gig chat path <cli>:<id> --json` SHALL print a schema-1 envelope whose `result` is one object:

```json
{ "chat": "claude:6f1c2a9e-0000-4000-8000-000000000001", "cli": "claude",
  "id": "6f1c2a9e-0000-4000-8000-000000000001", "path": "/abs/path.jsonl", "kind": "file" }
```

`kind` is `file` for a per-chat file and `export` for the OpenCode sanitized export. `gig chat ls --json` SHALL print `result` as an array of rows newest first:

```json
{ "chat": "<cli>:<id>", "cli": "<cli>", "id": "<id>", "path": "/abs/path",
  "cwd": "/a/dir" , "modified": "2026-12-05T09:14:03Z", "live": true }
```

`cwd` is a string or `null`; `live` is `true`, `false` or `null`. `modified` is RFC 3339 UTC. When rows were cut, `warnings` carries `showing the <N> most recent chats; raise --limit to see more`; the skip warning for an export-only CLI and loading warnings are there too. No chat command emits top-level `sources`.

`gig chat stats <cli>:<id> --json` SHALL print `result` as one object with the 11 latest-turn fields always present and an optional additive `session` sub-object:

```json
{ "chat": "pi:01a268a0-bbfd-77ea-ad8a-ce211267067f", "cli": "pi",
  "id": "01a268a0-bbfd-77ea-ad8a-ce211267067f", "model": "google-vertex/gemini-4-argon",
  "effort": "high", "used_tokens": 87379, "capacity_tokens": 1000000, "capacity_source": "inferred", "output_tokens": 758,
  "tps": null, "observed_at": "2026-12-12T05:07:46Z",
  "session": { "turns": 2, "input_tokens": 89621, "output_tokens": 958,
    "cache_read_tokens": 0, "cache_write_tokens": 0, "duration_ms": 120000,
    "estimated_cost_usd": 0.1419, "cost_source": "family_table" } }
```

`used_tokens` is an integer above 0: the latest request's context occupancy, never a session total. `model`, `effort`, `capacity_tokens`, `capacity_source`, `output_tokens` and `tps` are `null` when unknown; `output_tokens` is 0 or more, `tps` is a number above 0 rounded to one decimal and set only from timing the transcript records, and `observed_at` is RFC 3339 UTC. `session` is present when the transcript fits within the `128 MiB` streaming scan (or OpenCode export) and omitted (`Session == nil`) when an oversized regular file falls back to the `2 MiB` tail; inside `session`, `duration_ms`, `estimated_cost_usd` and `cost_source` (`"transcript"`, `"family_table"`, or `null`) are always present and nullable. A chat with no current measurement is exit 1 with the operational error envelope, not a success envelope.

`gig chat export <cli>:<id> --json` returns `{id, path, archive?, origin, parent, turn_count, digest, redacted, has_native, has_summary, exported_at}` (`parent` is string or `null`, `archive` is omitted unless `--out` is passed, `origin` is `{cli, id, cwd?, host?, model?}`). `gig chat export ls --json` returns an array of `{id, origin, parent, turn_count, has_native, has_summary, redacted, exported_at, path}`. `gig chat export show <id> --json` returns `{schema: 1, id, path, transcript_path, summary_path, native_dir, native_files?, origin, parent, turn_count, digest, redacted, has_native, has_summary, exported_at}` (`summary_path`, `native_dir`, `parent` nullable). `gig chat export rm <id> --json` returns `{id, path, removed: true}`. `gig chat export render <id> --json` returns `{id, format, markdown, out?}`.

`gig chat import <id-or-path> --cli <target> --json` returns `{mode, cli, id, chat, path, from_export, origin, cwd, transcript_path, summary_path, prompt}`. In `native`/`canonical` modes `id` and `chat` are strings and `prompt` is `null`; in `prompt` mode `id` and `chat` are `null`, `path` is `<bundle>/transcript.md`, and `prompt` is the instruction string. See [commands](/cli/commands.md#requirement-gig-chat) and [chats](/resolution/chats.md).

### Requirement: `gig switch --prepare` result
`gig switch <source> --prepare --json` SHALL emit a schema-1 envelope (`schema: 1`, `result`, `warnings`, omitting top-level `sources`) without exec'ing the target CLI or recording usage telemetry:

```json
{
  "schema": 1,
  "result": {
    "mode": "canonical",
    "export_id": "261215-k8m2p4",
    "origin": { "cli": "claude", "id": "6f1c2a9e-...", "cwd": "/repo", "host": "...", "model": "..." },
    "cli": "codex",
    "model": "gpt-6.3-astra",
    "effort": "high",
    "chat": "codex:9a12b3c4-...",
    "path": "/home/user/.codex/sessions/.../rollout-...-9a12b3c4.jsonl",
    "cwd": "/repo-wt",
    "argv": ["codex", "--dangerously-bypass-approvals-and-sandbox", "-m", "gpt-6.3-astra", "-c", "model_reasoning_effort=high", "resume", "9a12b3c4-..."],
    "env": {},
    "start_prompt": "argument",
    "prompt": null,
    "transcript_path": "/home/user/.local/state/gig/exports/261215-k8m2p4/transcript.jsonl",
    "summary_path": null
  },
  "warnings": []
}
```

- `mode` is `"native"`, `"canonical"`, or `"prompt"`.
- `export_id` is the `YYMMDD-xxxxxx` snapshot bundle ID; `origin` is `{cli, id, cwd?, host?, model?}`.
- `cli`, `model` and `effort` are the resolved target strings (`""` when unset).
- `chat` is `"<target>:<new-uuid>"` in `native`/`canonical` modes and `null` in `prompt` mode.
- `path` is the created native session file path in `native`/`canonical` modes and `<bundle>/transcript.md` in `prompt` mode.
- `cwd` is the absolute target working directory; `argv` is the final target executable argument list.
- `env` is the target CLI definition's `$NAME` reference map (`{}` when none); secret values are never expanded to stdout (Constitution VII), while referenced variables are validated via `launch.Env` during pre-I/O validation and expanded only for the exec'd child.
- `start_prompt` is always emitted as a JSON string (`""`, `"argument"`, or `"flag:<name>"`).
- `prompt` is `null` in `native`/`canonical` modes and the handoff instruction string in `prompt` mode.
- `transcript_path` is `<bundle>/transcript.jsonl` and `summary_path` is `<bundle>/summary.md` or `null`.

### Requirement: `gig hooks` (alias `gig events`) results
Every visible `gig hooks` (and `gig events`) subcommand with `--json` prints a schema-1 envelope with `result` and no `sources`; skipped definition and malformed-record/subscriber warnings are in `warnings`.

- `ls`: an array of rows `{cli, installed, installer, path, disable_env?, found, moments, tools, note, detail?}`. `installer` is `null` for a CLI without `events`; `moments` is in vocabulary order and `tools` is sorted, both `[]` when empty; `detail` appears for a `..` path, a read problem or a shared config path.
- `install`: `{by, argv, dry_run, record, record_error?, adopted?, adopted_records_removed?, clis}`. `adopted` lists adopted tool names when `--adopt` is given (`omitempty`); `adopted_records_removed` lists deleted legacy `events.d/<tool>.yaml` paths (`omitempty`). Each `clis` entry is `{cli, path?, action, entries?, removed?, note?, reason?, error?}`; `action` is `written`, `unchanged`, `would-write`, `skipped` or `failed`. An `entries` element is `{moment, event, matcher?, command}`.
- `rm`: `{by, dry_run, record, record_removed, record_error?, clis}`; each `clis` entry is `{cli, path?, action, removed?}`, `action` one of `removed`, `absent`, `would-remove`, `failed`.
- `subscribe`: `{by, path, argv, moments, clis, hooks_installed}` where `moments` and `clis` are non-null arrays and `hooks_installed` reports whether `events.d/gig.yaml` exists and is readable.
- `unsubscribe`: `{by, path, removed: true}`.
- `status`: `{clis, subscribers}` (both non-null arrays). Each `clis` entry is `{cli, tool, path?, present, current, runnable, detail}` (`runnable` is `true`, `false` or `null` when no `events.d` record exists; a config-wide parse error carries tool `*` or empty). Each `subscribers` entry is `{tool, argv, moments, clis, runnable, detail}`. `gig doctor`'s `hooks:<cli>` and `hook-sub:<tool>` rows are computed from the same data.
- `emit` stdin delivery: `gig hooks emit` delivers one compact schema-1 JSON line `{schema: 1, cli, moment, session_id, chat, source, mid_turn, idle, cancelled, pid, observed_at, raw?}` on each matching subscriber's stdin (`pid` is integer or `null`; `raw` is omitted when stdin was empty or not a JSON object).

Text mode renders `ls` as `CLI INSTALLER PATH MOMENTS TOOLS DETAIL` and `status` as `CLI TOOL STATE PATH DETAIL` plus a `Subscribers` table (`TOOL STATE MOMENTS CLIS ARGV DETAIL`) when subscribers exist; neither prints a config file's content.

### Requirement: `gig mcp` results
Every `gig mcp` subcommand with `--json` prints a schema-1 envelope with `result` and no `sources`; skipped definition and malformed-record warnings are in `warnings`:

- `ls`: an array of rows `{cli, installed, installer, path, project?, key, found, servers, detail?}`. `installer` is `null` for a CLI without `mcp`; `servers` is an array (empty `[]` when none) of `{name, transport, owner, command?, url?, env_keys?, header_keys?}` with `env_keys` and `header_keys` sorted and URL userinfo stripped (no secret values ever emitted).
- `install`: `{by, name, spec: {transport, argv?, url?, env?}, dry_run, record, record_error?, clis}`. Each `clis` entry is `{cli, path?, action, server?, reason?, error?}` with `action` in `written`, `unchanged`, `would-write`, `skipped`, `failed`.
- `rm`: `{by, name?, dry_run, record, record_removed, record_error?, clis}`; each `clis` entry is `{cli, path?, action, server?, removed?, reason?, error?}` with `action` in `removed`, `absent`, `would-remove`, `skipped`, `failed`.
- `status`: an array of rows `{cli, tool, server, path?, present, current, runnable, state, detail}`. `runnable` is `true`, `false`, or `null` (HTTP servers or unrecorded marks); `state` is `current`, `stale`, `dangling`, or `missing`. Unreadable configs emit a row with `tool: "*"` and `server: "*"`. `gig doctor`'s `mcp:<cli>` rows derive from the same status rows.

### Requirement: `gig doctor` result
`gig doctor --json` SHALL print one schema-1 success envelope with `warnings: []` and the following `result`.

- `checks` is an array of `{name, status, detail}` in report order. Each `status` is `ok`, `warn` or `fail`, and `detail` is a string. Check identifiers and their order are defined in [commands](/cli/commands.md#checks). A missing `cli:<name>` detail appends `; run gig clis install <cli>` when install methods are declared. A `version:<cli>` detail carries `<installed> (verified <verified>)` (appending `; run gig clis upgrade <cli>` when `installed < verified` and upgrade methods are declared) or `<installed>, newer than the verified <verified>`; an unreadable read carries `could not read a version from "<argv>": <reason>`, where the reason can be a timeout, an exit status or `output exceeded 64 KiB before a complete version line`. A `hooks:<cli>` detail lists each tool's `current` state, or names a stale/dangling tool and appends `; run gig hooks status`. A `hook-sub:<tool>` row has `status: "ok"` (`runnable (<argv[0]>)`) when runnable and `gig` relay hooks are installed, or `status: "warn"` naming missing executables (`; run gig hooks status`) and/or `gig relay hooks not installed; run gig hooks install`. A `mcp:<cli>` detail lists `<tool>/<server> current` or names stale/dangling entries and appends `; run gig mcp status`. An `auth:<cli>` row has `status: "ok"` with `detail: "ready (<method>)"` when ready or `status: "warn"` (never `"fail"`) with `detail: "not signed in; run <login>"` (or `"not signed in"` when `login` is unset) when unauthenticated. File checks include `files:context.d` unconditionally and conditional `warn` `files:hooks.d` rows only when legacy `hooks.d/` entries, warnings, or directory errors exist.
- `here` is `{role, preset, sources}` with `role: "session"` and the selected preset's name. The key is always present. Its value is `null` when `$HOME` is unset or empty or the working directory cannot be read.
- Each `here.sources` entry is `{source, name?, outcome, used}`. `source` is `hook`, `config`, `repo` or `built-in`, in the lookup order of the human report. The `name` key appears only for hooks and contains the hook name. Hook source text is used in the human label. `outcome` is the human outcome string, and `used` is always present as a boolean with exactly one `true` in the array.

If any check has `status: "fail"`, doctor prints the complete success envelope and exits 1 with stderr empty. A usage error prints the error envelope and exits 2.

### Requirement: `gig models` result
`result` SHALL be an array with one entry per requested CLI, in `gig clis` order, and `sources` is omitted:

```json
{ "schema": 1,
  "result": [
    { "cli": "agy", "discovery": "agy", "from": "cache", "fetched_at": "2026-12-11T09:14:03Z",
      "models": [ { "id": "gemini-4-carbon", "label": "Gemini 4 Carbon", "efforts": ["low","medium","high"], "default": false, "source": "tool" } ] },
    { "cli": "codex", "discovery": "codex", "from": "cache", "fetched_at": "2026-12-02T09:14:03Z",
      "models": [
        { "id": "gpt-6.2-sol", "label": "GPT-6.2-Sol", "efforts": ["low","medium","high","xhigh"], "default": true, "source": "tool" },
        { "id": "gpt-6.3-astra", "label": "gpt-6.3-astra", "efforts": ["low","medium","high","xhigh"], "default": false, "source": "definition" } ] } ],
  "warnings": [] }
```

- `discovery` is the reader name (`acp`, `agy`, `claude`, `codex`, `kimi`, `pi`), `command` for an `argv` discovery, or `none`.
- `from` is `discovered`, `cache`, `stale-cache` or `definition`. `fetched_at` (RFC3339 UTC) is present for the first three and omitted for `definition`.
- With `--cached`, `from` is `cache` for a fresh matching entry, `stale-cache` for a matching entry outside the freshness window (including a future timestamp), and `definition` for a cache miss or a CLI without discovery. The first two carry the entry's `fetched_at`.
- Each model is `{id, label, efforts, default, source}` plus `context_window` (an integer count of tokens) only when a discovery source reported one, which the codex, kimi and pi readers do. `efforts` is an array (`[]` when none), `source` is `tool`, `alias` or `definition`, and `default` is true on at most one model. Order is discovered models in reader order, then definition-only models sorted.
- Discovery failures, cache errors and skipped definition files appear in `warnings`. A stale entry served under `--cached` adds no warning for age. A request where no CLI answered prints the error envelope ([commands](/cli/commands.md#requirement-gig-models-cli)).

Discovery behavior is in [model-discovery](/resolution/model-discovery.md).

### Requirement: `gig preset` results

Successful `gig preset` responses include `result` and omit top-level `sources`.

- `ls` returns an array of `{name, source, path?, description, extends?, default, builtin, session}`. Both booleans appear on every row. `builtin` is true only for the [built-in fallback](/resolution/presets.md#requirement-shipped-presets). `default` independently marks the machine default. `session` is `{cli, model, effort}` resolved via `resolve.Resolve(roles.Session, resolve.Flags{Preset: name}, ...)` without running context hooks (matching `show`'s `applies.session`), or `null` fail-open when unresolvable.
- `show` returns the named preset document.
- `put`, `set`, `unset`, `cp` and `mv` return the stored preset document. `put --check` returns the document as it would be stored.
- `use` returns `{preset: "<name>"}` with an empty string as the preset value when clearing the default.
- `rm` returns `{name, removed: true}`.

The preset document is `{name, source, path?, default, description, extends?, roles, editable, applies, options}`.

- `source` is `shipped`, `user` or `repo`. `path` is the user preset file or the repo's `gig.yaml` and is omitted for shipped presets. A checked draft has `source: "user"` and the path it would be saved to.
- `default` marks the machine default. `editable` is true for user presets, including checked drafts, and false for shipped and repo presets.
- `description`, `extends` and `roles` are the raw definition. An empty `extends` is omitted. `roles` maps role names to `{cli?, model?, effort?}` with unset fields omitted, and is `{}` when empty.
- `applies` maps each resolvable role to `{cli, model, effort}` as returned by `gig who <role> --preset <name> --json` from the same directory. Resolution takes the explicitly named preset and skips hooks. Model and effort can be empty strings.
- `options` maps the same roles to `{efforts: [...]}`. The array is empty when `can.effort` is empty. For a CLI with declared effort levels, the array matches the validator's `offers:` list. It contains `can.effort` followed by the additional cached levels for the role's effective model. See [write validation](/resolution/presets.md#requirement-write-validation).

The document resolves roles in `gig role ls` order. A resolution failure omits that role from both maps and adds a warning naming the role. Each map is `{}` when no role resolves. Warnings list CLI, preset and registry load diagnostics followed by role diagnostics, with duplicate strings emitted once. For a stored or checked preset the document and its preset warnings describe the resulting or previewed namespace, including the effects of any rename.

### Requirement: `gig context` (alias `gig hook`) and `gig role` results
Every `gig context` (`gig hook`) and `gig role` subcommand with `--json` prints a schema-1 envelope with `result` and no `sources`; load warnings (skipped files) are in `warnings`:

- `context ls` (`hook ls`): an array of `{name, argv, path}` in name order, `[]` when none (`path` points to `context.d/<name>.yaml` or legacy `hooks.d/<name>.yaml`).
- `context add` (`hook add`): `{name, argv, path}` (`path` under `context.d/`).
- `context rm` (`hook rm`): `{name, removed: true}`.
- `role ls`: an array of `{name, source: "shipped"|"registered", by: [<tool>…], about}`, shipped roles first; a shipped role has `by: ["gig"]`.
- `role add`: the role's `ls` entry after the write.
- `role rm`: `{name, by: "<tool>", removed: true}`; the warning that user presets still assign the role is in `warnings`.

### Requirement: `gig alias` results
Every `gig alias` subcommand with `--json` prints a schema-1 envelope with `result` and no `sources`; alias read warnings go to stderr and `warnings`:

- `alias ls`: an array of `{name, role, source}` sorted by alias name. `source` is `shipped`, `user`, `disabled` or `shadowed`; a disabled or shadowed shipped alias carries its shipped target as `role`. An ignored user entry is absent and appears only as a warning.
- `alias add` and `alias rm`: the resulting alias list in the same shape as `ls`.

A refused `add` (a command or role name, an unknown role) or `rm` (not an alias) uses the [error envelope](#requirement-error-envelope); an invalid alias name or wrong positional count is a `usage` error.

### Requirement: Error envelope

With `--json` on, a command error SHALL print `{schema: 1, error: {code, message, field?}}` on stdout. Code `usage` exits 2 and `operational` exits 1. Stderr prints `gig: <message>`. In human mode a command error leaves stdout empty. The `gig start`, `gig run` and `gig switch` (without `--prepare`) envelopes cover gig's own pre-launch failures. Once the agent starts, it supplies its own output and exit status. Doctor check failures use the success envelope and exit 1. Detection of `--json` for errors raised before a command runs is in [commands](/cli/commands.md).

Field-specific refusals from `put`, `put --check`, `set`, `unset`, `cp` and `mv` include a string `error.field`.

| Field | Refusal |
|---|---|
| `name` | Invalid candidate name, invalid move source name, write to a shipped preset, or a shipped or existing user target for `cp` or `mv` |
| `description` | Empty description from `set` or `cp --description` |
| `extends` | Empty `set` value, invalid name, an unknown or repo-only parent, or an invalid inheritance chain for the candidate or a dependent preset |
| `roles.<role>` | Invalid or unknown role in the candidate preset |
| `roles.<role>.cli` | Unknown CLI or empty `set` value |
| `roles.<role>.model` | Multi-line model, model longer than 128 characters or empty `set` value |
| `roles.<role>.effort` | Effort outside the offered levels or empty `set` value |

Errors without a specific write field omit `field`. These include malformed stdin JSON, invalid field paths, argument and flag errors, missing `$HOME`, file failures, unknown sources of `cp` or `mv`, and attempts to move a shipped or repo-only source. Errors from `show`, `use` and `rm` omit it as well.

### Requirement: `gig run --stream` NDJSON events
With `--stream`, `gig run [role] [prompt] --stream` SHALL emit one flushed JSON object per line on stdout (schema 1 NDJSON) once pre-launch checks succeed:

| `type` | Fields (`schema: 1` always present) |
|---|---|
| `start` | `cli`, `role`, `transport` (`"acp"` or `"cli"`), plus `model?`, `effort?`, `session_id?` (`omitempty`) |
| `thought` | `text` |
| `text` | `text` |
| `tool_start` | `id`, `name`, `title?` |
| `tool_end` | `id`, `name`, `status` (`"ok"` or `"error"`) |
| `usage` | `input_tokens?`, `output_tokens?`, `capacity_tokens?` (`*int` pointers so `0` is preserved when reported) |
| `error` | `message` |
| `done` | `exit_code` (always emitted, including `0`), `stop_reason?` (`"end_turn"`, `"max_tokens"`, `"cancelled"`, `"error"`) |

Pre-launch failures (unknown preset/CLI, unsupported `--approval`, missing `$ENV` ref, missing binary when neither ACP nor CLI is available) emit nothing to stdout unless `--json` is passed, in which case the standard schema-1 error envelope is written.

## Design Decisions

### Typed error carries the exit code
**Decision**: `envelope.Error{Code, Message}` marks a usage error; `envelope.Classify` maps it to code `usage` and exit 2, and every other error to `operational` and exit 1.
**Why**: Cobra flag and argument errors, invalid role names and operational failures all reach one place in `main`, which must pick the exit code and envelope code without string matching.
**Rejected**: Choosing the exit code at each failure site — cobra raises flag errors before any command code runs, so the mapping has to be central.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### Typed errors carry preset field metadata

**Decision**: Preset validation assigns `envelope.Error.Field` at the refusal site. The command reporter extracts it and the envelope omits an empty field.
**Why**: A caller can address a specific setting independently of the diagnostic prose and exit class.
**Rejected**: Parsing field names out of message prefixes couples callers to diagnostic wording.
*Introduced by*: 261204-c2a6-preset-write-contract

### A failed doctor check exits 1 after a success envelope
**Decision**: Doctor writes the full report and returns the existing silent `exitCodeError` with code 1 when a check fails.
**Why**: Consumers need the check details and preset selection even when the exit status indicates a problem.
**Rejected**: Returning an ordinary command error would emit a `gig:` line and a second envelope under `--json`.
*Introduced by*: 261203-nmel-doctor-clis-installed-plain-descriptions

### Every layer is always present
**Decision**: `sources` always includes `flag`, `hook`, `config`, `repo`, `preset` and `cli`, each with a possibly empty `set`; a source added later slots into its precedence position.
**Why**: Consumers see a fixed shape under schema 1 and new sources add layers without reshaping what exists.
**Rejected**: Emitting only the layers that contributed — a UI could not show which sources were consulted, and layers would appear and vanish between calls.
*Introduced by*: 261201-s9gn-presets-extends-preset-commands

### Command-layer `presetListEntry` wrapper for `gig preset ls --json`
**Decision**: Define `presetListEntry` in `src/cmd/gig/preset_doc.go` embedding `presets.Listing` and adding `Session *appliedPick` (`json:"session"`), resolved via `resolve.Resolve` without hooks.
**Why**: `internal/resolve` imports `internal/presets`, so enriching inside `internal/presets` would introduce a package cycle. Mirroring `presetDocument` in `preset_doc.go` keeps packages acyclic and guarantees `gig preset ls --json`'s `session` stays identical to `gig preset show --json`'s `applies.session`.
**Rejected**: Moving `Listing` or duplicating resolution rules inside `internal/presets` — would cause drift between `preset ls` and `preset show`.
*Introduced by*: 261216-vby2-gig-switch-preset-session

### Unexpanded `env` reference map in `SwitchResult`
**Decision**: Emit `decision.Env` (map of `NAME -> "$OTHER"` references, `{}` when none) in `SwitchResult.env`, while validating referenced env vars with `launch.Env` during Step A and expanding them only in the exec'd child environment.
**Why**: Constitution VII (No Secrets) prohibits printing secret values to stdout/logs, and `gig who --json` uses the exact same unexpanded `env` contract.
**Rejected**: Emitting expanded `KEY: secret-value` pairs in JSON stdout — violates Constitution VII.
*Introduced by*: 261216-vby2-gig-switch-preset-session
