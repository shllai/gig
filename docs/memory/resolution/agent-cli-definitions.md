---
type: memory
description: "Agent CLI definitions: YAML format, 7 shipped CLIs, approval modes, placeholders, empty-argument dropping and binary lookup, headless prompt delivery, env refs, meta, home, instructions, commands, auth readiness, install/upgrade, MCP, ACP facts and can.acp, local quota, model discovery, process, skills, screen, chat, lifecycle events, verified versions, extends flattening and fail-open validation."
---
# Agent CLI Definitions

**Domain**: resolution

## Overview

What gig knows about an agent CLI — how to start it, how it takes a model and an effort level, its display metadata, canonical config home, instruction and custom command paths, non-secret auth readiness and login command, declarative install and upgrade methods (including separate ACP adapters), ACP stdio server facts (`acp`), optional local non-secret quota (`quota`), the process it runs as, where it loads skills from, what its screen shows, where its chats live and how to resume or fork one, how it reports lifecycle events, where it stores MCP server configs, and the version those facts were checked against — is data (Constitution V). One YAML file describes one CLI. Seven definitions ship embedded in the binary (`src/internal/clis/shipped/*.yaml`, `go:embed`); users add or replace definitions in `~/.config/gig/clis/<name>.yaml`. Loading, validation and flattening live in `src/internal/clis`. The resolver that consumes definitions is in [roles-and-resolver](/resolution/roles-and-resolver.md); the chat readers selected by `chat` are in [chats](/resolution/chats.md); the commands that show them, including `gig skills dirs`, `gig auth status`, `gig quota`, `gig clis install|upgrade`, `gig mcp` and `gig run --stream`, are in [commands](/cli/commands.md). How a definition's `discover` key is used to list models is in [model-discovery](/resolution/model-discovery.md); how `acp` drives stateless stdio sessions is in [acp](/resolution/acp.md); how `quota` reads local non-secret rate-limit snapshots is in [quota](/resolution/quota.md); how `events` is installed and inspected is in [lifecycle-events](/resolution/lifecycle-events.md); how `mcp` is inspected and managed is in [mcp](/resolution/mcp.md).

## Requirements

### Requirement: File format
A definition SHALL be a YAML file whose keys are `description`, `meta`, `home`, `instructions`, `commands`, `start`, `run`, `approval`, `prompt`, `roles`, `can`, `skill_prefix`, `extends`, `env`, `discover`, `process`, `skills`, `screen`, `chat`, `start_prompt`, `events`, `mcp`, `acp`, `auth`, `install`, `quota` and `verified`. Unknown top-level keys are a validation error (strict decode).

| Key | Meaning |
|-----|---------|
| `description` | One plain line for display in `gig clis` |
| `meta` | Display metadata: `{display_name?, homepage?, icon?}`. Optional |
| `home` | Canonical config directory: `{env?, default}`. Optional |
| `instructions` | Instruction file paths: `{user?, project?}`. Optional |
| `commands` | Custom slash-command or workflow directories: `{dirs?, project?}`. Optional |
| `start` | Argument list that starts an interactive session. Required, non-empty after flattening |
| `run` | Argument list for a headless run. Optional |
| `approval` | Approval-mode flag mapping: `{default?, modes}`. Optional |
| `prompt` | How a prompt is delivered: `stdin` (default), `argument`, or `flag:<name>` such as `flag:-p` |
| `roles` | Map of role name to `{model, effort}`, with both fields optional |
| `can` | `{run, effort, approval?, resume, fork, export, import, acp, native}`: booleans plus `effort` and derived `approval` lists |
| `skill_prefix` | Character the CLI uses to invoke a skill, `$` for codex and `/` for the rest |
| `extends` | Name of one parent definition |
| `env` | Map of environment variable name to a `$OTHER` reference or boolean toggle literal (`"0"`, `"1"`, `"true"`, `"false"`) |
| `discover` | How the CLI's models are discovered: `{reader: acp\|agy\|claude\|codex\|kimi\|pi}` or `{argv: [...]}`; `{}` means none. Optional |
| `process` | The process the CLI runs as: `{binary, comm?, host?, version?}`. Optional |
| `skills` | Where the CLI loads skills from: `{dirs?, project?}`. Optional |
| `screen` | Screen patterns: `{composer?, layouts?, dialogs?, walls?, paste_chips?, image_chips?, popups?}`. Optional |
| `chat` | Chat facts: `{id, locate, live?, export?, import?, resume?, fork?}`. Optional |
| `start_prompt` | How a start command takes an opening prompt: `argument` or `flag:<name>`. Optional |
| `events` | Lifecycle-event facts: `{installer, path, disable_env?, config_flag?, moments, payload?, reply?, note?}`. Optional |
| `mcp` | MCP config facts: `{installer: {reader}, path, project?, key}`. Optional |
| `acp` | ACP stdio server facts: `{argv, adapter?, env?}`. Optional |
| `auth` | Non-secret authentication readiness facts: `{check?: {files?, env?, argv?}, login?}`. Optional |
| `install` | Declarative package-manager install/upgrade methods for the CLI and optional separate ACP adapter: `{methods?, acp_adapter?}`. Optional |
| `quota` | Strictly local non-secret quota source: `{reader: codex}` or `{argv: [...]}`. Optional |
| `verified` | The CLI version these facts were last checked against. Optional |

The CLI name is the file stem and SHALL match `^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`; role names under `roles` and the `extends` target follow the same rule.

After flattening, a definition with no `orchestrator` entry supplies its `session` defaults. An explicit `orchestrator` entry supplies only the fields it sets. Empty fields that the resolver cannot fill from flags or the preset use the CLI's own defaults. See [roles-and-resolver](/resolution/roles-and-resolver.md).

#### Scenario: Bad prompt mode
- **GIVEN** a user file `clis/x.yaml` with `prompt: carrier-pigeon`
- **WHEN** definitions are loaded
- **THEN** `x` is skipped with a warning naming the file and the `prompt` problem

### Requirement: Placeholders
`start` and `run` MAY contain only `{model}`, `{effort}`, `{dir}`, `{role}` and `{approval}`. Any other `{…}` token is a validation error naming the token. `{approval}` MUST appear only as a standalone argument element (embedding it inside a string such as `--mode={approval}` is a validation error stating `{approval} must be its own argument element`). `{dir}` is the basename of the directory gig was called from; `{role}` is the resolved role name; `{model}` and `{effort}` are the resolved values; `{approval}` splices the resolved approval mode's argument slice. `{id}` is a known placeholder only inside `chat.locate.export`, `chat.resume` and `chat.fork`, where it is required and the only one allowed; it is unknown in `start` and `run`, and `{model}`, `{effort}`, `{dir}`, `{role}` and `{approval}` are unknown inside a chat argv.

### Requirement: Empty-placeholder drop and `{approval}` splicing
After substitution, an argument containing `{model}`, `{effort}`, `{dir}` or `{role}` whose value is empty SHALL be dropped. When the argument immediately before it starts with `-` and contains no placeholder of its own, that flag is dropped too.

`{approval}` splices `Vars.Approval` (`[]string`) in place: when `Vars.Approval` is empty (`nil` or `[]`), ONLY the `{approval}` element is dropped, and any preceding `-`-prefixed flag (such as `-p` in `claude -p {approval}`) is preserved; when non-empty, all elements are spliced in order. `Definition.StartForInstallCheck` populates `Vars.Approval` with the definition's default approval arguments when `approval` is configured.

#### Scenario: Codex without effort
- **GIVEN** codex resolved with an empty effort
- **WHEN** `start` and `run` are substituted
- **THEN** both `-c` and `model_reasoning_effort={effort}` are absent

#### Scenario: Kimi without a model
- **GIVEN** kimi, which ships no model
- **WHEN** `gig who --cli kimi` runs
- **THEN** `start` is `["kimi","--auto"]` and `run` is `["kimi"]`

#### Scenario: Claude headless ask mode preserves `-p`
- **GIVEN** claude `run` template `["claude", "-p", "{approval}", "--model", "{model}", "--effort", "{effort}"]` and `ask: []`
- **WHEN** `clis.Substitute` runs with `Approval: nil`
- **THEN** `-p` is preserved and `--permission-mode` / `bypassPermissions` are omitted

### Requirement: `approval` and `can.approval`
`approval` is an optional map `{default?, modes}` decoded strictly (`KnownFields(true)`):

- Closed mode vocabulary (`clis.ApprovalModes`): `bypass`, `ask`, `plan`.
- `modes` is a required non-empty map from known mode name to `[]string` arguments; an empty slice `[]` is valid (emits zero arguments), and every element in a non-empty slice SHALL be non-empty and contain no `{…}` placeholders.
- `default` is optional when `bypass` is present in `modes` (normalizing to `bypass` after flattening on a cloned copy) and required otherwise. When set, `default` SHALL be in `ApprovalModes` AND present in `modes`.
- `approval` is replaced whole through `extends` (absent inherits; present replaces whole), and is surfaced in `gig clis show` (YAML and JSON) and `gig clis --json --full` when present (omitted from compact `gig clis --json`).
- `can.approval` (`[]string`, `json:"approval,omitempty"`) is derived after flattening from `approval.modes` in canonical order (`bypass`, `ask`, `plan`). An explicit `can.approval` whose set of modes disagrees with the derived list fails flattening with `can.approval disagrees with approval (approval.modes decides it)`.

### Requirement: Installed executable
A definition is installed when the launch lookup finds the first surviving argument of its substituted, flattened `start`. `gig clis` and the unused-CLI check in doctor use the definition's `session` model and effort, the role `session` and the working directory basename where needed. For a CLI used by the roster, doctor checks the executable in each role's resolved `start`. See [commands](/cli/commands.md#requirement-gig-clis).

### Requirement: `discover`
`discover` is an optional map with exactly one of:

- `reader`: one of the built-in readers `acp`, `agy`, `claude`, `codex`, `kimi`, `pi`;
- `argv`: a command, a non-empty list whose first element is not empty, run directly with no shell and printing a JSON array of models ([model-discovery](/resolution/model-discovery.md)).

`discover: {}` is valid and means no discovery. At flatten time, `discover.reader: "acp"` requires a non-empty flattened `acp.argv` (`discover.reader "acp" requires acp.argv`). Validation refuses, naming the problem:

| Case | Message |
|------|---------|
| both `reader` and `argv` | `discover must set reader or argv, not both` |
| unknown reader | `discover.reader "x" is not a known reader (known: acp, agy, claude, codex, kimi, pi)` |
| `reader: acp` without `acp.argv` | `discover.reader "acp" requires acp.argv` |
| empty `argv` or empty first element | `discover.argv must be a command: a non-empty list whose first element is not empty` |
| a `{…}` token in `argv` | `discover.argv: {x} is not allowed (discover.argv takes no placeholders)` |

An unknown key under `discover` is a validation error (strict decode). An invalid user file is skipped with a warning like any other.

`gig clis show` prints `discover` in human YAML and JSON when the flattened definition has one and omits it otherwise.

#### Scenario: Both keys
- **GIVEN** a user file `clis/x.yaml` with `discover: { reader: codex, argv: [a] }`
- **WHEN** `gig clis` runs
- **THEN** `x` is not listed and a warning names the file and `discover must set reader or argv, not both`

### Requirement: `process`
`process` is an optional map `{binary, comm, host, version}`. Validation refuses, naming the field:

| Field | Rule |
|-------|------|
| `binary` | Required and non-empty when `process` is set; no `/` |
| `comm[]` | Optional list of non-empty strings, each with no `/` and no whitespace; default `[binary]` |
| `host` | Optional non-empty string with no `/` and no whitespace: an interpreter the CLI runs under as a script, so a process whose `comm` equals `host` is this CLI only when the basename of its first argument equals `binary` |
| `version` | Optional command: a non-empty list whose first element is non-empty, with no `{…}` placeholders (the `discover.argv` rule) |

`version` defaults to `[binary, --version]`. An unknown key under `process` is a validation error (strict decode). `process` is replaced whole through `extends`. `gig clis show` prints it in human YAML and JSON when set.

### Requirement: `skills` and path expansion
`skills` is an optional map `{dirs, project}`.

- `dirs[]` entries SHALL match `~/…`, `/…`, or `${NAME:-<default>}` where `NAME` matches `[A-Za-z_][A-Za-z0-9_]*` and `<default>` starts with `~/` or `/` or is exactly `~`. No other `$` form is accepted, including a `$` after `~/` or inside the default.
- `project[]` entries SHALL be relative: no leading `/` or `~`, no `..` segment and no `$`.

Expansion happens at call time, never at load: `~` and `~/…` use `$HOME`, and `${NAME:-default}` uses `$NAME` when it is set, non-empty and absolute, otherwise `default`, which is itself `~`-expanded. A relative override counts as unset. `$HOME` that is unset, empty or relative is an error rather than a relative path (see [commands](/cli/commands.md#requirement-gig-skills-dirs-cli)). Expansion reads the *agent CLI's* own home variables (CLAUDE_CONFIG_DIR, CODEX_HOME, COPILOT_HOME, KIMI_CODE_HOME, XDG_CONFIG_HOME); that is a fact about the CLI, not a gig preference, so Constitution VI does not apply. `skills` is replaced whole through `extends`, and an unknown key under it is a validation error.

#### Scenario: Codex home override
- **GIVEN** `CODEX_HOME=/x` and codex's `dirs[0]` is `${CODEX_HOME:-~/.codex}/skills`
- **WHEN** the directory is expanded
- **THEN** the result is `/x/skills`; with `CODEX_HOME` empty or unset it is `$HOME/.codex/skills`

### Requirement: `screen`
`screen` is an optional map `{composer, layouts, dialogs, walls, paste_chips, image_chips, popups}`. Validation refuses, naming the field and, for indexed entries, the index:

- `composer[]`, `dialogs[]`, and `popups[]` entries are non-empty strings.
- Each `layouts[]` entry is `{frame, glyph?, indent?, wrap_margin?, top_marker?, bottom_marker?, status_top?, scroll_borders?, dim_border_keeps_text?, placeholder_rgb?}`:
  - `frame` is one of `divider`, `box`, `opencode`, `codex`, `side-border`, `glyph`.
  - `glyph`, when set, is a single rune (`utf8.RuneCountInString == 1`), and is required when `frame` is `codex`, `side-border`, or `glyph`.
  - `indent` and `wrap_margin` are `>= 0`.
  - `placeholder_rgb`, when set, has length 3 with each channel in `0..255`.
- Each `walls[]` entry is `{kind, text}`, both non-empty; `kind` matches the CLI-name grammar `^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`.
- Each `paste_chips[]` and `image_chips[]` entry compiles as a Go RE2 regexp.

The chip patterns are matched against the capture with all whitespace removed. `screen` is replaced whole through `extends`, and an unknown key under it is a validation error.

#### Scenario: Bad chip pattern or layout
- **GIVEN** a user file `clis/x.yaml` with `screen: { paste_chips: ["["] }` or `screen: { layouts: [{ frame: nope }] }`
- **WHEN** `gig clis` runs
- **THEN** `x` is skipped with a warning naming `screen.paste_chips[0]` or `screen.layouts[0].frame`

### Requirement: `chat` and `start_prompt`
`chat` is an optional map naming a CLI's chat facts:

| Key | Meaning |
|-----|---------|
| `id` | The CLI's chat-id grammar as an RE2 pattern. Required when any other `chat` key is set |
| `locate` | `{reader: <name>}` or `{export: <argv>}` — exactly one. Readers: `agy`, `claude`, `codex`, `copilot`, `gemini`, `kimi`, `pi` |
| `live` | `{reader: <name>}`; only `claude` |
| `export` | `{reader: <name>}`; known: `agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi` |
| `import` | `{reader: <name>}`; known: `claude`, `codex`, `copilot`, `pi` |
| `resume` | argv appended to the start command to resume a chat; must contain `{id}` |
| `fork` | argv appended to the start command to fork a chat; must contain `{id}` |

`chat.id` is compiled as a full-string match: gig wraps the pattern in `^(?:…)$`, so an alternation anchored at one end cannot admit a partial id. `chat.locate` sets exactly one of a known reader or a non-empty `export` argv. `chat.resume`, `chat.fork` and `chat.locate.export` are commands (a non-empty list with a non-empty first element) that contain `{id}` and no other placeholder. An unknown reader name is a validation error naming the valid readers. An unknown key under `chat` is a validation error (strict decode). An empty `chat` (no keys at all) is dropped.

`start_prompt` is `argument` or `flag:<name>` (the `prompt` grammar without `stdin`); unset means the start command takes no opening prompt.

`can.resume`, `can.fork`, `can.export` and `can.import` are derived: true exactly when the flattened `chat.resume`, `chat.fork`, `chat.export` / `chat.import` is set. A file MAY still write those `can.*` booleans, but a value that disagrees with the derived one makes the definition invalid, skipped with a warning naming the key.

#### Scenario: Resume without an id grammar
- **GIVEN** a user file `clis/x.yaml` with `chat: { resume: ["--resume", "{id}"] }` and no `chat.id`
- **WHEN** definitions are loaded
- **THEN** `x` is skipped with a warning naming `chat.id`

#### Scenario: Stale capability flag
- **GIVEN** a definition with `chat.resume` set and `can: { resume: false }`
- **WHEN** it is loaded
- **THEN** it is skipped with a warning that `can.resume` disagrees with `chat`

### Requirement: `events`
`events` is an optional block of lifecycle-event facts. `installer` (`{reader: <name>}`) and `path` are required once any `events` key is set, and `moments` must name at least one moment:

| Key | Meaning |
|-----|---------|
| `installer` | `{reader: <name>}`, one of the built-in installers `nested-json`, `named-json`, `hook-file`, `toml-block`, `opencode-plugin`, `pi-extension` |
| `path` | The config file, or (for `hook-file`, `opencode-plugin` and `pi-extension`) the directory gig writes its own file into. Uses the call-time `~`, `~/…`, `/…`, `${NAME:-default}…` grammar |
| `disable_env` | Optional bare environment variable name (`^[A-Za-z_][A-Za-z0-9_]*$`, or `""` to clear in `extends`) checked by installed wrappers to suppress hooks at runtime |
| `config_flag` | Optional `{path, section, key}` describing a boolean TOML key enabled during `gig hooks install` and reverted on `rm` when gig flipped it (`path` follows `validSkillDir`; `section` and `key` match `^[A-Za-z0-9_-]+$`) |
| `moments` | Map from a moment to a non-empty list of `{event, matcher?}`; `matcher` is the native matcher written verbatim, or for the plugin a filter on `event.status.type` |
| `payload` | Optional hook-stdin facts: `chat_field`, `mid_turn_sources`, `idle_field` |
| `reply` | Optional literal the installed entry prints instead of exiting silently (no shipped definition sets one: a `PreToolUse` handler that prints `{}` denies the tool call in agy) |
| `note` | Optional one-line activation step the person owns (Codex `/hooks` trust, restart notes) |

The moment names are the closed vocabulary in [lifecycle-events](/resolution/lifecycle-events.md#requirement-moment-vocabulary). Validation refuses, naming the problem: an unknown installer reader, an unknown moment, an empty moment list, a missing `event`, an unknown payload key, a malformed `path`, a control character in `payload`, or an `events` block with no keys. An invalid `events` block skips only that definition with a warning (fail-open), like every other definition error. A user definition can override or add `events` and thereby change what `gig hooks` writes.

`gig clis show <name>` (human YAML and JSON) and `gig clis --json --full` print `events` when the flattened definition has it, with `moments` and `payload`; `gig clis --json` without `--full` does not carry it.

#### Scenario: Unknown moment
- **GIVEN** a user file `clis/x.yaml` whose `events.moments` names `thinking`
- **WHEN** definitions are loaded
- **THEN** `x` is skipped with a warning naming `thinking` and the known moments

#### Scenario: Inherited events path
- **GIVEN** a user file `clis/x.yaml` with `extends: claude` and no `events`
- **WHEN** `gig clis show x --json` runs
- **THEN** `result.events` is claude's block, and `gig hooks status` reports x and claude as sharing one config path

### Requirement: `mcp`
`mcp` is an optional map `{installer, path, project?, key}` (`*clis.MCP`) decoded strictly (`KnownFields(true)`), replaced whole via `cloneMCP` through `extends`, surfaced in `gig clis show` (human YAML and JSON) and `gig clis --json --full`, and omitted from compact `gig clis --json`:

- `installer` (`*MCPInstaller`): required with `reader` in the closed vocabulary `clis.MCPInstallers` (`"json-map"`, `"toml-table"`, `"opencode-json"`).
- `path`: required string satisfying `validUserPath` (`~`, `~/…`, `/…`, or `${NAME:-default}…` with no `..` segment and no extra `$`).
- `project`: optional string satisfying `validSkillProject` (relative path, no leading `/` or `~`, no `..`, no `$`).
- `key`: required non-empty dot-separated key path where every segment matches `^[A-Za-z0-9_-]+$` (no empty segments, no leading/trailing `.`).
- Helper `(d *Definition) HasMCP() bool` reports `d.MCP != nil`. Invalid `mcp:` blocks in user definitions fail open with a warning during `clis.Load`.

### Requirement: `acp` and `can.acp`
`acp` is an optional map `{argv, adapter?, env?}` (`*clis.ACP` in `src/internal/clis/acp.go`) decoded strictly (`KnownFields(true)`), replaced whole via deep-clone `cloneACP` through `extends`, surfaced in `Definition.Full()` (`gig clis show --json` and `gig clis --json --full`) and `Definition.YAMLView()` (`gig clis show`), and omitted from `Definition.Summary()` (`gig clis --json`):

- `argv`: required when `acp` is set; non-empty command list with non-empty elements and no `{…}` placeholders (`checkArgvCommand` + `checkNonEmpty`).
- `adapter`: optional boolean (`true` when `argv[0]` is a separate adapter binary rather than the CLI itself).
- `env`: optional map where every value SHALL satisfy `IsEnvRef(val) || IsEnvToggle(val)`; on failure, errors name only the key (`acp.env "<key>"`) and never echo the value (Constitution VII).
- `can.acp` (`bool`) is derived at flatten time as `d.ACP != nil && len(d.ACP.Argv) > 0`. Writing an explicit `can.acp` that disagrees with the derived value fails flattening with `can.acp disagrees with acp (acp.argv decides it)`.

#### Scenario: Derived `can.acp` conflict and `discover.reader: acp` guard
- **GIVEN** a definition with `acp: { argv: ["opencode", "acp"] }` and `can: { acp: false }`, or `discover: { reader: acp }` without `acp`
- **WHEN** `clis.Load` flattens definitions
- **THEN** validation fails open with a warning containing `can.acp disagrees with acp (acp.argv decides it)` or `discover.reader "acp" requires acp.argv`

### Requirement: `meta`, `home`, `instructions` and `commands`
Four optional keys hold static UI and filesystem facts per CLI. All four are decoded strictly (`KnownFields(true)`), replaced whole through `extends`, surfaced in `gig clis show <name>` (human YAML and JSON) and `gig clis --json --full`, and omitted from compact `gig clis --json`:

- `meta` (`{display_name?, homepage?, icon?}`): `icon` (when non-empty) SHALL match `^[a-z0-9][a-z0-9-]{0,31}$`; `homepage` (when non-empty) SHALL match `^https?://\S+$`.
- `home` (`{env?, default}`): `env` (when non-empty) SHALL match `^[A-Za-z_][A-Za-z0-9_]*$` (bare variable name, no `$`); `default` is required when `home` is set and SHALL be `~`, `~/…`, or `/…` with no `$` and no `..` path segment. `clis.ExpandHome(h *Home) (string, error)` returns `os.Getenv(h.Env)` when `h.Env != ""` and the value is an absolute path, otherwise `~`-expands `h.Default` at call time.
- `instructions` (`{user?, project?}`): each `user` entry SHALL satisfy `validUserPath` (`~`, `~/…`, `/…`, or `${NAME:-default}…` with a `~`/`~/`/`/` default, no extra `$`, and no `..` path segment in either the `${NAME:-default}` default or any trailing path suffix); each `project` entry SHALL satisfy `validSkillProject` (non-empty relative path, no leading `/` or `~`, no `..` segment, no `$`).
- `commands` (`{dirs?, project?}`): each `dirs` entry SHALL satisfy `validUserPath`; each `project` entry SHALL satisfy `validSkillProject`.

#### Scenario: Path traversal rejected in `${NAME:-default}`
- **GIVEN** a user file `clis/x.yaml` with `instructions: { user: ["${X:-~/..}/CLAUDE.md"] }` or `auth: { check: { files: ["${X:-/a/..}"] } }`
- **WHEN** definitions load
- **THEN** `x` is skipped with a warning naming the file and offending field

### Requirement: `auth`
`auth` is an optional map `{check?: {files?, env?, argv?}, login?}` decoded strictly and replaced whole through `extends`, surfaced in `gig clis show` and `gig clis --json --full`, and omitted from compact `gig clis --json`:

- `auth.check.files[]`: each entry SHALL satisfy `validUserPath` (same grammar as `instructions.user`, forbidding `..` in both `${NAME:-default}` defaults and suffixes).
- `auth.check.env[]`: each entry SHALL match `^[A-Za-z_][A-Za-z0-9_]*$` (bare variable name, no `$`).
- `auth.check.argv`: when non-nil, SHALL be a non-empty command list whose first element is non-empty with no `{…}` placeholders.
- `auth.login`: when non-nil, SHALL be a non-empty command list whose first element is non-empty with no `{…}` placeholders.

Package `src/internal/auth/` evaluates readiness without ever opening or reading credential files, printing/logging/returning env values, or capturing subprocess output (Constitution VII):

1. `!installed(def)` → `not_installed` (`installed: false`).
2. Missing or empty `auth.check` → `unknown` (`installed: true`).
3. `env`: any `os.Getenv(name) != ""` → `ready` (`method: "env"`).
4. `files`: any `clis.ExpandSkillDir(entry)` satisfying `os.Stat` regular file with `size > 0` → `ready` (`method: "file"`).
5. `argv`: direct `exec.CommandContext` with no shell, `3 * time.Second` timeout, `proc.Isolate`, `cmd.WaitDelay = 100 * time.Millisecond`, `Stdout = io.Discard`, `Stderr = io.Discard`; exit 0 (or `exec.ErrWaitDelay` after exit 0) → `ready` (`method: "argv"`), otherwise `unauthenticated`, or `unknown` when `auth.check.inconclusive` is true.

Multi-CLI checks execute concurrently while preserving input slice order. `internal/auth` is never invoked on the resolve path (`who`, `start`, `run`) per Constitution III.

### Requirement: `install`
`install` is an optional map `{methods?, acp_adapter?}` decoded strictly (`KnownFields(true)`), replaced whole via a deep clone (`cloneInstall`) through `extends`, surfaced in `gig clis show` (human YAML and JSON) and `gig clis --json --full`, and omitted from compact `gig clis --json`:

- Closed package-manager vocabulary (`clis.InstallManagers`): `brew`, `npm`, `uv`, `bun`, `pip`, `cargo`, `script`, `binary`.
- An empty `install: {}` (neither `methods` nor `acp_adapter`) is a validation error (`install must define methods or acp_adapter`).
- Each `methods[]` entry `{manager, check?, install?, upgrade?}` SHALL name a manager in `InstallManagers`, appear at most once per `methods` list (duplicates fail naming the field, index, and manager), set at least one of `install` or `upgrade`, and use non-empty command lists with no empty elements and no `{…}` placeholders (`checkArgvCommand` + `checkNonEmpty`) for `check`, `install`, and `upgrade`.
- When `acp_adapter` (`{binary, methods}`) is set, `binary` SHALL satisfy `validProcessName` (non-empty bare executable name with no `/` or whitespace) and `methods` SHALL be non-empty and satisfy the `methods` rules above.

Package `src/internal/install/` resolves and executes declared methods (`Resolve`, `Execute`) without shell invocation and with zero `net/http` or `crypto/tls` imports:

1. Target selection: `!opts.ACP` selects `install.methods` (`target: "cli"`, `binary` from `process.binary` or `start[0]`); `opts.ACP` selects `install.acp_adapter.methods` (`target: "acp"`, `binary` from `acp_adapter.binary`) or returns an error when `acp_adapter` is unset.
2. Availability probe: when `check` is set, `exec.LookPath(check[0])` must succeed and `check` runs directly (no shell, `3 * time.Second` timeout, `proc.Isolate`, `cmd.WaitDelay = 100 * time.Millisecond`, `Stdout = io.Discard`, `Stderr = io.Discard`, exit 0 = available). When `check` is omitted, `exec.LookPath(manager)` is probed for `brew`/`npm`/`uv`/`bun`/`pip`/`cargo` and `exec.LookPath(actionArgv[0])` is probed for `script`/`binary`.
3. Method selection: `--method <mgr>` selects that declared method or errors if undeclared (listing available managers), missing the requested action, or unavailable. Without `--method`, auto-selection picks the first declared method for that action that passes availability, or errors listing the declared managers.
4. Execution: `Execute` runs `argv` directly via `exec.CommandContext` with no shell and `proc.Isolate`, capturing any `*exec.ExitError` status via `proc.ExitStatus` into `res.ExitCode` with a `nil` Go error so the command layer can emit JSON and propagate the exit code.

#### Scenario: User install override replaces parent and deep-clones
- **GIVEN** a user definition extending `claude` with its own `install.methods` (`uv` only)
- **WHEN** `clis.Load` flattens the child
- **THEN** the child inherits no `acp_adapter` from `claude` and mutating the child's `Install` slices leaves `claude` intact

### Requirement: `verified`
`verified` is an optional string matching `^[0-9]+(\.[0-9]+)*$`; an invalid value is a validation error naming `verified`. It records the CLI version the definition's facts were last checked against. Through `extends` the child's non-empty value wins. `gig doctor` compares the installed version against it (see [commands](/cli/commands.md#requirement-gig-doctor)).

### Requirement: `quota`
`quota` is an optional map `{reader?, argv?}` (`*clis.Quota`) decoded strictly (`KnownFields(true)`), replaced whole via `cloneQuota` through `extends`, surfaced in `gig clis show` (human YAML and JSON) and `gig clis --json --full`, and omitted from compact `gig clis --json`:

- Validation (`checkQuota`) requires **exactly one** of `reader` or `argv` when `quota` is present (setting both or neither is a validation error).
- `reader` MUST belong to the closed vocabulary `clis.QuotaReaders` (`"codex"`).
- `argv` MUST satisfy `checkArgvCommand("quota.argv", argv)` and `checkNonEmpty("quota.argv", argv)` (non-empty list, no empty elements, no `{…}` placeholders).
- Invalid `quota:` blocks in user definitions fail open with a warning naming the offending field during `clis.Load`.

See [quota](/resolution/quota.md) for the local non-secret reader behavior.

### Requirement: Headless form
When `run` is absent or empty after flattening, `can.run` SHALL be `false` whatever the file says, and `command.run` is omitted from JSON output. When `run` is present, `can.run` defaults to `true` and the file may set it `false`.

### Requirement: `env` entries
Each `env` value SHALL match either a `$NAME` reference (`^\$[A-Za-z_][A-Za-z0-9_]*$`, checked by `clis.IsEnvRef`) or one of the four lowercase boolean toggle literals `"0"`, `"1"`, `"true"`, `"false"` (checked by `clis.IsEnvToggle`). Any other literal value is a validation error that names only the key and never echoes the value (Constitution VII). `gig who --json` and `gig clis show` report all `env` entries verbatim. `gig doctor` checks only `$NAME` references and prints variable names only; definitions whose `env` carries only toggle literals emit no `env:<cli>` row. `gig start` and `gig run` expand `$NAME` references and apply toggle literals into the agent's environment at launch.

### Requirement: Launch applies `prompt` and `env`
`gig start` and `gig run` SHALL apply a flattened definition as follows (command behavior is in [commands](/cli/commands.md)):

- **`env`**: the agent's environment is the caller's plus, for each `NAME: "$OTHER"`, `NAME=<value of OTHER in the caller's environment>`, and for each `NAME: <toggle>` (`"0"`, `"1"`, `"true"`, `"false"`), `NAME=<toggle>`, in both cases overriding an existing `NAME`. gig adds no other variable. An `OTHER` that is unset or empty fails the launch (exit 1) with `CLI "<cli>" needs $<OTHER> (for <NAME>), which is not set`, reporting the first in sorted `NAME` order; a value is never printed (Constitution VII).
- **`prompt`** (`gig run` only). When a second positional is present, gig uses it as given, including an empty string or trailing newlines, and skips its own stdin. In `stdin` mode the agent receives the prompt bytes on stdin followed by EOF. Without a second positional, `stdin` mode connects gig's stdin directly to the agent. In `argument` and `flag:<name>` modes, the agent gets `/dev/null` on stdin in either case. With no second positional, those modes read all of gig's stdin and strip trailing newlines (`\n` and `\r\n`). `argument` appends the prompt after any extra arguments given after `--`. `flag:<name>` appends `<name>` followed by the prompt in the same position.
- **`run` absent**: `gig run` fails (exit 1) naming the CLI before stdin is read; `gig start` is unaffected.
- **Binary**: `argv[0]` is looked up on the caller's `PATH`; a miss names the CLI and the binary and points at `~/.config/gig/clis/<cli>.yaml`.

#### Scenario: Unset reference
- **GIVEN** `env: { AGENT_KEY: "$SOURCE_KEY" }` and `SOURCE_KEY` empty in the caller's environment
- **WHEN** `gig start --cli <that>` runs
- **THEN** exit 1 naming `SOURCE_KEY` and `AGENT_KEY`, and the agent never starts

### Requirement: `extends`
A definition MAY extend one parent, resolved by name against the merged shipped and user set. Flattening is child over parent per field:

- `roles` merge per role and per field; `env` merges by key; `can` merges per field.
- `description`, `prompt` and `skill_prefix` take the child's value when non-empty.
- Lists (`start`, `run`, `can.effort`) share one rule: absent inherits the parent's list, present replaces it, and an explicitly empty list replaces it with nothing. `run: []` therefore removes the headless form.
- `discover` is replaced whole: absent inherits the parent's, present replaces it entirely, and `discover: {}` replaces it with no discovery.
- `process`, `skills`, `screen`, `approval`, `meta`, `home`, `instructions`, `commands`, `mcp`, `acp`, `auth`, `install` and `quota` follow the same replace-whole rule as `discover`.
- `chat` merges per sub-key: `id`, `locate`, `live`, `export`, `import`, `resume` and `fork` each replace the parent's when set. `start_prompt` is a scalar: the child's non-empty value wins.
- `events` merges per sub-key: `installer`, `path`, `disable_env`, `config_flag`, `reply` and `note` are child-wins when present (including an explicitly empty `disable_env`, `reply` or `note`); `moments` merge per moment (a child's list replaces the parent's for that moment); `payload` merges per field.
- `verified` takes the child's value when non-empty.
- `start` MUST be non-empty after flattening.

A chain longer than 5 definitions, a cycle, or an unknown parent is a validation error for the definitions involved.

#### Scenario: Inherit discovery
- **GIVEN** user `clis/codex2.yaml` with `extends: codex` and no `discover`
- **WHEN** `gig clis show codex2 --json` runs
- **THEN** `result.discover` is `{"reader": "codex"}`, and the same file with `discover: {}` shows no `discover`

#### Scenario: Inherit and add env
- **GIVEN** user `clis/claude-moonshot.yaml` with `extends: claude`, `env: { ANTHROPIC_API_KEY: "$MOONSHOT_API_KEY" }` and `roles: { worker: { model: kimi-k3 } }`
- **WHEN** `gig who worker --cli claude-moonshot --json` runs
- **THEN** `command.start` is claude's argument list with `kimi-k3`, `env` is `{"ANTHROPIC_API_KEY": "$MOONSHOT_API_KEY"}`, and `gig who session --cli claude-moonshot` still resolves claude's `opus`

### Requirement: Shipped definitions
gig SHALL ship `agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode` and `pi`. Each carries `meta`, `home`, `instructions`, `auth`, `process`, `skills`, `events`, `mcp`, `acp`, `install` and `verified`, `commands` where custom command directories apply (all except `copilot`), `chat` where chats can be located, resumed or forked, `start_prompt` where an opening prompt is accepted, and `screen` where values are known. Their `description` values are `agy (Gemini)`, `Claude Code`, `OpenAI Codex CLI`, `GitHub Copilot CLI; uses its default model unless a preset names one`, `Kimi CLI; uses your default_model unless a preset names a model`, `OpenCode; uses its default model unless a preset names one` and `pi coding agent; uses its default model unless a preset names one`, respectively. The YAML comments in each shipped file carry provenance. Any other CLI (including user-supplied `~/.config/gig/clis/gemini.yaml`) is supported via user definitions, with built-in chat reader `gemini` (`ChatReaderGemini` / `geminiReader` / `parseGoogleStats`) remaining available.

| CLI | session | orchestrator | worker | review | fast | prompt | `can.effort` | `skill_prefix` |
|-----|---------|--------------|--------|--------|-------|--------|--------------|----------------|
| claude | opus / high | sonnet / medium | sonnet / high | opus / high | sonnet / medium | stdin | low…max | `/` |
| codex | gpt-6.3-astra / high | gpt-6.3-astra / medium | gpt-6.3-astra / high | gpt-5.6-sol / xhigh | gpt-5.6-luna / low | stdin | low…xhigh | `$` |
| agy | gemini-4-carbon / high | gemini-4-carbon / medium | gemini-4-carbon / high | gemini-4-carbon / high | gemini-3.8-flash / low | `flag:-p` | low…xhigh | `/` |
| kimi | none | no entry | none | none | none | `flag:-p` | none | `/` |
| copilot | none | no entry | none | none | none | `flag:-p` | none…max | `/` |
| opencode | none | no entry | none | none | none | `argument` | none | `/` |
| pi | none | no entry | none | none | none | `stdin` | off…max | `/skill:` |

The shipped `pi` definition also sets `env: { PI_CLIPBOARD_OSC52: "1" }` so `pi` emits OSC 52 on clipboard copies even when a local display or OS clipboard exists (reaching remote viewers over multiplexers without `SSH_*` markers while still writing to the native clipboard first).

- claude `start` is `claude {approval} -n {dir} --model {model} --effort {effort}`; `run` swaps `-n {dir}` for `-p`. `approval` defines `default: bypass`, `bypass: ["--permission-mode", "bypassPermissions"]`, `ask: []`, `plan: ["--permission-mode", "plan"]`. Native is `true`.
- codex `start` is `codex {approval} -m {model} -c model_reasoning_effort={effort}`; `run` inserts `exec` after `codex`. `approval` defines `default: bypass`, `bypass: ["--dangerously-bypass-approvals-and-sandbox"]`, `ask: []`.
- agy `start` is `agy {approval} --model {model} --effort {effort}`; `run` adds `--print-timeout 120m`. `approval` defines `default: bypass`, `bypass: ["--dangerously-skip-permissions"]`, `ask: []`, `plan: ["--mode", "plan"]`. Model and effort are separate arguments: the model is a family id (`gemini-4-carbon`) and agy accepts exactly the levels the family lists as `<family>-<level>` ids. An empty effort drops `--effort` with its placeholder. `can.effort` is the union of the levels the listed models accept (see [model-discovery](/resolution/model-discovery.md#per-model-efforts-are-not-narrower-than-the-cli-union)).
- kimi `start` is `kimi {approval} -m {model}` and `run` is `kimi -m {model}`. `approval` defines `default: bypass`, `bypass: ["--auto"]`, `ask: []`, `plan: ["--plan"]` (in `start` only; `run` omits `{approval}` because `-p` rejects approval flags). It ships no model for any role, so `-m` drops and kimi uses the user's own default model.
- copilot `start` is `copilot {approval} --model {model} --reasoning-effort {effort}`; `run` adds `-s` after `{approval}`. `approval` defines `default: bypass`, `bypass: ["--yolo"]`, `ask: []`, `plan: ["--plan"]`.
- opencode `start` is `opencode {approval} -m {model}` and `run` is `opencode run {approval} -m {model}`. `approval` defines `default: bypass`, `bypass: ["--auto"]`, `ask: []`. Both take `-m` for the model, effort is the model's `#variant`, and the prompt for `run` is a positional argument. It ships no model for any role, so `-m` drops when no model is set and opencode uses its own default.
- pi `start` is `pi {approval} --model {model} --thinking {effort}` and `run` is `pi -p {approval} --model {model} --thinking {effort}`, with the prompt on stdin for `run` and a positional argument for `start`. `approval` defines `default: bypass`, `bypass: []` (pi executes tools directly without built-in tool approval prompts or a built-in `--plan` flag). `can.effort` is pi's seven thinking levels `off, minimal, low, medium, high, xhigh, max`. It ships no model and no effort for any role, so both placeholders drop with their flag and pi uses its own defaults (`settings.json` `defaultProvider`/`defaultModel`/`defaultThinkingLevel`) unless a preset names them. `skill_prefix` is `/skill:`, a multi-character string the field accepts as written.
- `can.resume`, `can.fork`, `can.export` and `can.import` follow each CLI's `chat.*` keys: all seven shipped CLIs can resume (`chat.resume`) and export (`chat.export`); `claude`, `codex` and `pi` can fork; `claude`, `codex`, `pi` and `copilot` set `chat.import` (`can.import: true`). Except for claude, `native` is `false` for all seven.
- Discovery: agy, claude, codex, kimi and pi carry `discover: { reader: agy }`, `{ reader: claude }`, `{ reader: codex }`, `{ reader: kimi }` and `{ reader: pi }`; copilot and opencode carry `discover: { reader: acp }`.
- Local quota: `codex` ships `quota: { reader: codex }`; the other six shipped definitions omit `quota` ([quota](/resolution/quota.md)).

**Chat facts**

| CLI | `chat.id` | `chat.locate` | `chat.live` | `chat.export` | `chat.import` | `chat.resume` | `chat.fork` | `start_prompt` |
|-----|-----------|---------------|-------------|---------------|---------------|---------------|-------------|----------------|
| claude | lowercase UUID | `claude` | `claude` | `claude` | `claude` | `--resume <id>` | `--resume <id> --fork-session` | `argument` |
| codex | UUID, any case | `codex` | — | `codex` | `codex` | `resume <id>` | `fork <id>` | `argument` |
| agy | UUID, any case | `agy` | — | `agy` | — | `--conversation <id>` | — | `flag:--prompt-interactive` |
| kimi | `session_<lowercase UUID>` | `kimi` | — | `kimi` | — | `--session <id>` | — | — |
| opencode | `ses_<12 hex><14 alnum>` | `session export --sanitize` | — | `opencode` | — | `--session <id>` | — | `flag:--prompt` |
| copilot | UUID, any case | `copilot` | — | `copilot` | `copilot` | `--resume=<id>` | — | `flag:--interactive` |
| pi | UUID, any case | `pi` | — | `pi` | `pi` | `--session <id>` | `--fork <id>` | `argument` |

The reader names in the table select a built-in reader ([chats](/resolution/chats.md)). opencode's locate is the export argv `opencode session export --sanitize -- {id}`. pi's `chat.id` is a case-insensitive UUID, so a custom `--session-id` token that is not a UUID is not a chat gig locates. The chat facts were checked against the verified versions below.

**Events facts**

Every shipped definition carries `events` with `disable_env: GIG_HOOKS_DISABLED`. Each maps its native events onto the moments it reports.

| CLI | Installer | Path | Moments (native events) | Payload |
|-----|-----------|------|-------------------------|---------|
| claude | `nested-json` | `${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json` | `session_start` SessionStart; `turn_start` UserPromptSubmit; `tool_start` PreToolUse; `tool_end` PostToolUse; `waiting` Notification(permission_prompt\|elicitation_dialog\|agent_needs_input); `idle` Notification(idle_prompt), Stop, StopFailure; `session_end` SessionEnd; `compact` PreCompact, PostCompact; `subagent_start` SubagentStart; `subagent_end` SubagentStop | `chat_field: session_id`, `mid_turn_sources: [compact]` |
| codex | `nested-json` | `${CODEX_HOME:-~/.codex}/hooks.json` (+ `config_flag` `${CODEX_HOME:-~/.codex}/config.toml` `features.codex_hooks`) | `session_start` SessionStart; `turn_start` UserPromptSubmit; `tool_start` PreToolUse; `tool_end` PostToolUse; `waiting` PermissionRequest; `idle` Interrupt, Stop; `session_end` SessionEnd; `compact` PreCompact, PostCompact; `subagent_start` SubagentStart; `subagent_end` SubagentStop | `chat_field: session_id`, `mid_turn_sources: [compact]` |
| agy | `named-json` | `~/.gemini/config/hooks.json` | `session_start` SessionStart; `turn_start` PreInvocation; `tool_start` PreToolUse (matcher `*`); `tool_end` PostToolUse (matcher `*`); `idle` Stop | `chat_field: conversationId`, `idle_field: fullyIdle`; no `reply` |
| copilot | `hook-file` | `${COPILOT_HOME:-~/.copilot}/hooks` | `session_start` sessionStart; `turn_start` userPromptSubmitted; `tool_start` preToolUse; `tool_end` postToolUse; `waiting` permissionRequest, notification(permission_prompt\|elicitation_dialog); `idle` notification(agent_idle), agentStop; `session_end` sessionEnd; `compact` PreCompact; `subagent_start` SubagentStart; `subagent_end` SubagentStop | `chat_field: sessionId` |
| kimi | `toml-block` | `${KIMI_CODE_HOME:-~/.kimi-code}/config.toml` | `session_start` SessionStart; `turn_start` TurnStarted; `tool_start` PreToolUse; `tool_end` PostToolUse; `waiting` PermissionRequest; `idle` Interrupt, Stop, StopFailure; `session_end` SessionEnd; `compact` PreCompact, PostCompact; `subagent_start` SubagentStart; `subagent_end` SubagentStop | `chat_field: session_id` |
| opencode | `opencode-plugin` | `${XDG_CONFIG_HOME:-~/.config}/opencode/plugins` | `session_start` session.created; `turn_start` session.status(busy); `waiting` permission.asked; `idle` session.idle; `compact` session.compaction.started, session.compaction.ended | `chat_field: session_id` |
| pi | `pi-extension` | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/extensions` | `session_start` session_start; `turn_start` agent_start; `tool_start` tool_execution_start; `tool_end` tool_execution_end; `waiting` ui_prompt_start; `idle` agent_settled; `session_end` session_shutdown; `compact` session_before_compact, session_compact | `chat_field: session_id` |

Each definition carries a one-line `note` naming the activation step the person still owns (restart the session, or trust Codex's hooks with `/hooks`). The installers, marks and write rules are in [lifecycle-events](/resolution/lifecycle-events.md).

**Process facts**

| CLI | `binary` | `comm` | `host` |
|-----|----------|--------|--------|
| claude | claude | `[claude, claude-code]` | — |
| codex | codex | `[codex]` | — |
| agy | agy | `[agy, antigravity]` | — |
| kimi | kimi | `[kimi, kimi-code]` | — |
| copilot | copilot | `[copilot]` | — |
| opencode | opencode | `[opencode]` | — |
| pi | pi | `[pi]` | — |

Every definition leaves `process.version` at its default `[binary, --version]`.

**Skills facts**

| CLI | `dirs` (user) | `project` |
|-----|---------------|-----------|
| claude | `${CLAUDE_CONFIG_DIR:-~/.claude}/skills` | `.claude/skills` |
| codex | `${CODEX_HOME:-~/.codex}/skills`, `~/.agents/skills` | `.agents/skills` |
| agy | `~/.gemini/config/skills`, `~/.agents/skills` | `.agents/skills` |
| kimi | `${KIMI_CODE_HOME:-~/.kimi-code}/skills`, `~/.agents/skills` | `.kimi-code/skills`, `.agents/skills` |
| copilot | `${COPILOT_HOME:-~/.copilot}/skills`, `~/.agents/skills` | `.github/skills`, `.agents/skills`, `.claude/skills` |
| opencode | `${XDG_CONFIG_HOME:-~/.config}/opencode/skills`, `~/.claude/skills`, `~/.agents/skills` | `.opencode/skills`, `.claude/skills`, `.agents/skills` |
| pi | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/skills`, `~/.agents/skills` | `.pi/skills`, `.agents/skills` |

Claude Code reads only its own directory, not `.agents/skills`. The opencode names were confirmed against its watcher logs; pi's come from its `skills.md` and `configuration.md`.

**Static CLI facts (`meta`, `home`, `instructions`, `commands`) and `auth`**

| CLI | `meta` (`display_name` / `icon`) | `home` (`env` / `default`) | `instructions` (`user` / `project`) | `commands` (`dirs` / `project`) | `auth` (`check` / `login`) |
|---|---|---|---|---|---|
| claude | Claude Code / `claude` | `CLAUDE_CONFIG_DIR` / `~/.claude` | `${CLAUDE_CONFIG_DIR:-~/.claude}/CLAUDE.md` / `CLAUDE.md`, `CLAUDE.local.md` | `${CLAUDE_CONFIG_DIR:-~/.claude}/commands` / `.claude/commands` | env `ANTHROPIC_API_KEY`, file `.credentials.json`, argv `claude auth status` / `claude auth login` |
| codex | OpenAI Codex CLI / `codex` | `CODEX_HOME` / `~/.codex` | `${CODEX_HOME:-~/.codex}/AGENTS.md`, `AGENTS.override.md` / `AGENTS.md`, `AGENTS.override.md` | `${CODEX_HOME:-~/.codex}/prompts` / — | env `OPENAI_API_KEY`, file `auth.json`, argv `codex login status` / `codex login` |
| pi | pi / `pi` | `PI_CODING_AGENT_DIR` / `~/.pi/agent` | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/AGENTS.md`, `CLAUDE.md` / `AGENTS.override.md`, `AGENTS.md`, `CLAUDE.md` | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/prompts` / `.pi/prompts` | env `ANTHROPIC_API_KEY` (+4), file `auth.json` / `pi auth login` |
| agy | Antigravity CLI / `agy` | — / `~/.gemini/config` | `~/.gemini/GEMINI.md` / `GEMINI.md`, `AGENTS.md`, `CLAUDE.md` | `~/.gemini/config/workflows`, `global_workflows` / `.agents/workflows` | env `GOOGLE_APPLICATION_CREDENTIALS`, `GEMINI_API_KEY`, argv `agy login --status` / `agy login` |
| copilot | GitHub Copilot CLI / `copilot` | `COPILOT_HOME` / `~/.copilot` | `${COPILOT_HOME:-~/.copilot}/copilot-instructions.md` / `.github/copilot-instructions.md`, `AGENTS.md`, `CLAUDE.md`, `.claude/CLAUDE.md`, `GEMINI.md` | — (omitted) | env `COPILOT_GITHUB_TOKEN`, `GH_TOKEN`, `GITHUB_TOKEN`, file `config.json` / `copilot login` |
| opencode | OpenCode / `opencode` | `OPENCODE_CONFIG_DIR` / `~/.config/opencode` | `${XDG_CONFIG_HOME:-~/.config}/opencode/AGENTS.md` / `AGENTS.md`, `CLAUDE.md` | `${XDG_CONFIG_HOME:-~/.config}/opencode/commands` / `.opencode/commands` | env `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENROUTER_API_KEY`, files `auth.json`, `openrouter.key`, argv `opencode auth list` / `opencode auth login` |
| kimi | Kimi Code CLI / `kimi` | `KIMI_CODE_HOME` / `~/.kimi-code` | `${KIMI_CODE_HOME:-~/.kimi-code}/AGENTS.md` / `AGENTS.md`, `CLAUDE.md` | — / `.claude/commands` | env `KIMI_API_KEY`, `MOONSHOT_API_KEY`, files `credentials.json`, `config.toml` / `kimi login` |

**MCP facts**

| CLI | `mcp.installer.reader` | `mcp.path` | `mcp.project` | `mcp.key` |
|---|---|---|---|---|
| `claude` | `json-map` | `${CLAUDE_CONFIG_DIR:-~}/.claude.json` | `.mcp.json` | `mcpServers` |
| `codex` | `toml-table` | `${CODEX_HOME:-~/.codex}/config.toml` | `.codex/config.toml` | `mcp_servers` |
| `pi` | `json-map` | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/mcp.json` | `.pi/mcp.json` | `mcpServers` |
| `agy` | `json-map` | `~/.gemini/config/mcp_config.json` | — (omitted) | `mcpServers` |
| `copilot` | `json-map` | `${COPILOT_HOME:-~/.copilot}/mcp-config.json` | `.mcp.json` | `mcpServers` |
| `opencode` | `opencode-json` | `${XDG_CONFIG_HOME:-~/.config}/opencode/opencode.json` | `opencode.json` | `mcp.servers` |
| `kimi` | `json-map` | `${KIMI_CODE_HOME:-~/.kimi-code}/mcp.json` | `.mcp.json` | `mcpServers` |

**Install and ACP adapter facts**

| CLI | CLI `install.methods` (priority order) | `install.acp_adapter` |
|---|---|---|
| `claude` | `brew` (`--cask claude-code`), `npm` (`@anthropic-ai/claude-code`) | `claude-agent-acp` via `npm` (`@agentclientprotocol/claude-agent-acp`) |
| `codex` | `brew` (`--cask codex`), `npm` (`@openai/codex`) | `codex-acp` via `brew` (`codex-acp`), `npm` (`@agentclientprotocol/codex-acp`) |
| `pi` | `brew` (`pi-coding-agent`), `npm` (`@earendil-works/pi-coding-agent`) | `pi-acp` via `npm` (`pi-acp`) |
| `agy` | `brew` (`--cask antigravity-cli`) | *(native ACP)* |
| `copilot` | `brew` (`--cask copilot-cli`), `npm` (`@github/copilot`) | *(native ACP)* |
| `opencode` | `brew` (`opencode`), `npm` (`opencode-ai`) | *(native ACP)* |
| `kimi` | `brew` (`kimi-code`), `npm` (`@moonshot-ai/kimi-code`) | *(native ACP)* |

**ACP facts**

| CLI | `acp.argv` | `acp.adapter` | `can.acp` |
|---|---|---|---|
| `agy` | `["agy", "acp"]` | `false` (omitted) | `true` |
| `claude` | `["claude-agent-acp"]` | `true` | `true` |
| `codex` | `["codex-acp"]` | `true` | `true` |
| `copilot` | `["copilot", "--acp"]` | `false` (omitted) | `true` |
| `kimi` | `["kimi", "acp"]` | `false` (omitted) | `true` |
| `opencode` | `["opencode", "acp"]` | `false` (omitted) | `true` |
| `pi` | `["pi-acp"]` | `true` | `true` |

**Screen facts**

The composer glyph and layout are observed per CLI: agy `>`, claude `❯`, copilot `❯`, codex `›`, kimi `>`. agy's is a bare `>` between two horizontal rules, observed in tmux on 1.5.28 signed in. opencode and pi draw bare bordered inputs with no prompt glyph, so they leave `composer` unset and describe their input geometry in `layouts`. agy's first-run trust and terms screens are onboarding screens, not walls over a drawn composer, so agy sets no wall. claude carries a `{kind: login, text: "Not logged in · Run /login"}` wall.

| CLI | `layouts` | `dialogs` | `paste_chips` | Other |
|-----|-----------|-----------|---------------|-------|
| claude | `divider` (`❯`, indent 2, margin 2), `glyph` (`❯`) | `Trust this project?` | `\[Pastedtext#\d+(?:\+\d+lines?\|\d+chars?)?\]` | image chip `\[Image#\d+\]` |
| codex | `divider` (`›`, indent 2, margin 3), `codex` (`›`, indent 2, margin 2) | `Confirm folder trust` | `\[PastedContent\d+chars?\](?:#\d+)?` | popup `Press enter to insert` |
| kimi | `box` (`>`, indent 3, margin 5, `dim_border_keeps_text`) | — | `\[paste#\d+chars?\]` | — |
| opencode | `opencode` (indent 2, margin 5, `placeholder_rgb: [128,128,128]`) | — | `\[Pasted~\d+lines?\]` | — |
| pi | `divider` (margin 1, `status_top`, `scroll_borders`) | — | `\[paste#\d+(?:\+\d+lines?\|chars?)\]` | — |
| agy | `divider` (`>`, indent 2, margin 2), `side-border` (`>`) | `Trust this project?` | `\[Pastedtext#\d+(?:\+\d+lines?\|\d+chars?)?\]` | — |
| copilot | `divider` (`❯`, indent 2, margin 6, `Run on: ` / ` · @ files/ses`), `glyph` (`❯`) | `Copilot needs information.`, `Confirm folder trust` | none | — |

**Verified versions**

| CLI | `verified` |
|-----|-----------|
| claude | `2.1.352` |
| codex | `0.179.0` |
| copilot | `1.0.129` |
| kimi | `2.10.1` |
| opencode | `2.5.1` |
| pi | `1.10.0` |
| agy | `1.6.1` |

The launch flags cite the `clis.<name>` keys in fab 2.31.1 `defaults.yaml` and were re-checked against the installed CLIs at the versions above. Where a flag had changed, the shipped launch behavior was kept and the check reported rather than silently altered.

A shipped definition that fails to parse or validate is a build defect and fails the load.

### Requirement: User overrides and additions
A valid user file `~/.config/gig/clis/<name>.yaml` SHALL replace the shipped definition of the same name wholesale (no implicit merge), or add a CLI when the name is new. A definition's source is `user` (with its file path) or `shipped`. Only `*.yaml` files directly under `clis/` are read; a missing directory is empty.

#### Scenario: Override codex
- **GIVEN** a user `clis/codex.yaml` with a different `start`
- **WHEN** `gig who --cli codex --json` runs
- **THEN** `command.start` uses the user argument list and `gig clis --json` lists codex with `source: "user"` and its `path`

### Requirement: Fail-open on invalid user files
An invalid user file SHALL be skipped with the warning `skipping <path>: <reason>` on stderr and in `warnings`, and loading continues (Constitution III). A shipped definition of the same name stays in effect. A user file that parses and validates alone but fails at flatten time (cycle, chain too long, unknown parent, empty `start` after inheritance) is skipped as a whole in the same way: the shipped definition of that name replaces it, or the name is removed when there is none. Definitions are then flattened again until no entry changes, so a dependent resolves against the definitions actually in effect and is not blamed for its parent's failure; only the entry at fault, or one on a cycle, is skipped.

A CLI whose only definition is invalid is unknown: resolving it exits 1 with `unknown CLI "<name>" (known: …); its definition <path> is invalid and was skipped`.

#### Scenario: Self-extending shadow
- **GIVEN** user `clis/claude.yaml` containing only `extends: claude` and a valid `clis/claude-moonshot.yaml` extending `claude`
- **WHEN** `gig clis` runs
- **THEN** only `claude.yaml` is warned about, shipped `claude` keeps `source: shipped`, and `claude-moonshot` resolves against shipped `claude`

## Design Decisions

### Installation status uses the launch lookup
**Decision**: `gig clis` and doctor use `launch.Find` on the first surviving argument after launch substitution. The CLI list stores the boolean on `clis.Summary` and uses definition-only session inputs. Doctor checks resolved starts for used CLIs and uses the same definition inputs for unused CLIs.
**Why**: A single executable lookup gives listing, diagnostics and launch the same search and error rules. Keeping the lookup in `launch` preserves the dependency from `launch` to `clis`.
**Rejected**: A separate `exec.LookPath` in the list or doctor could diverge from launch. Checking the first written argument would miss the executable exposed by placeholder drops.
*Introduced by*: 261203-nmel-doctor-clis-installed-plain-descriptions

### Invalid user definitions fail open
**Decision**: A malformed `clis/*.yaml` is skipped with a warning and resolution continues with the remaining definitions.
**Why**: Constitution III — a broken optional source must never stop an agent from starting.
**Rejected**: Failing every command on any bad file — one stray file would break `gig who` for every role and CLI.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### Flatten-time failures fall back to shipped and dependents re-flatten
**Decision**: When a user entry fails at flatten time, the shipped definition of that name (or nothing) takes its place and the whole set is flattened again until stable; a failing entry whose parent also fails waits for the parent to settle.
**Why**: Without the fallback an invalid shadow of `claude` would poison every definition extending `claude`, although shipped `claude` is still in effect and valid.
**Rejected**: Skipping each failing entry independently in one pass — dependents would be reported as invalid for a fault that is not theirs.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### No shell in definitions
**Decision**: Definitions are argument lists with placeholders; agy and kimi use `prompt: flag:-p` with plain argv instead of fab's `sh -c '… -p "$(cat)"'` wrapper.
**Why**: Avoids quoting hazards and keeps the format data-only; delivering the prompt belongs to the launcher, not the definition.
**Rejected**: Porting fab's shell strings verbatim — it reintroduces quoting hazards and contradicts the data format.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### One list rule for `extends`
**Decision**: `start`, `run` and `can.effort` all use "absent inherits, present replaces".
**Why**: One rule is predictable, and replacing with an empty list is the only way a child can drop a parent's headless form.
**Rejected**: Treating an empty list as absent for some fields — `run: []` could not remove `run`, and `can.run` would keep claiming a headless form that has no command.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### A same-named user file replaces, not merges
**Decision**: A user file named like a shipped definition replaces it entirely; partial changes use `extends` under a new name.
**Why**: Merging a same-named file would be a second override mechanism next to `extends`.
**Rejected**: Implicit per-field merge over the shipped file — two ways to say the same thing, and a user file would silently inherit changes from later gig releases.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### Kimi ships no model
**Decision**: The shipped kimi definition sets no model for any role.
**Why**: `kimi -m` takes an alias from the user's own `~/.kimi-code/config.toml`, so no shipped id works everywhere; the empty `{model}` drops `-m` and kimi uses its configured default.
**Rejected**: Shipping one machine's alias (an openrouter id or a managed `kimi-code/…` alias) — it fails on every other install.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### pi ships no model and no effort
**Decision**: The shipped pi definition sets no model and no effort for any role, and writes `--model {model} --thinking {effort}` so each empty placeholder drops its own flag pair.
**Why**: pi is provider-agnostic: `--model` takes `provider/id` and the models it lists depend on the providers the person has signed in to, so no shipped id works everywhere. pi keeps its own `defaultProvider`, `defaultModel` and `defaultThinkingLevel` settings, and the existing empty-placeholder rule already produces a valid `pi` argv with neither flag.
**Rejected**: Shipping one machine's provider and model, which fails on every other install; a pi-specific argv builder, which Constitution V rules out.
*Introduced by*: 261211-d39m-ship-pi-agent-cli

### `discover` is replaced whole through `extends`
**Decision**: A child's `discover`, when present (even `{}`), replaces the parent's entirely; when absent the child inherits it.
**Why**: It is the same "absent inherits, present replaces" rule the lists use, and `{}` is the only way a child can switch off an inherited discovery; a field-level merge of `reader` and `argv` would make "both set" reachable by inheritance.
**Rejected**: Merging `reader` and `argv` across the chain.
*Introduced by*: 261202-51oe-gig-models-discovery-cache

### New definition facts are replaced whole through `extends`
**Decision**: `process`, `skills` and `screen` follow the `discover` rule: absent inherits, present replaces whole. `verified` is child-wins.
**Why**: One "absent inherits, present replaces" rule across every structured key is predictable, and a per-field merge of patterns or directory lists has no obvious meaning.
**Rejected**: Per-field merge like `can`, which makes it impossible to drop an inherited glyph or directory.
*Introduced by*: 261205-dl36-agent-cli-definition-facts

### Skills directories carry the CLI's own home variable inline
**Decision**: Each `skills.dirs` entry is one string in the grammar `~/…`, `/…` or `${NAME:-default}/…`, expanded at call time.
**Why**: It covers CLAUDE_CONFIG_DIR, CODEX_HOME, COPILOT_HOME, KIMI_CODE_HOME and XDG_CONFIG_HOME without extra keys, and the form is familiar from the shell. Reading an agent's home variable is a fact about that agent, not a gig preference (Constitution VI).
**Rejected**: A separate `home: {env, default}` key plus a `{home}` placeholder, which adds a key and a placeholder before GB and GC need them.
*Introduced by*: 261205-dl36-agent-cli-definition-facts

### Screen chip patterns match the whitespace-stripped capture
**Decision**: `paste_chips` and `image_chips` are RE2 patterns over the capture with all whitespace removed, ported verbatim from hexokit.
**Why**: hexokit's echo probe consumes exactly this form, so moving the data into definitions does not change its behavior.
**Rejected**: Patterns over the rendered line with spaces, which every consumer that strips whitespace would have to rewrite.
*Introduced by*: 261205-dl36-agent-cli-definition-facts

### Declarative `screen.layouts` and `screen.dialogs` alongside `screen.composer`
**Decision**: Add `layouts` and `dialogs` to `clis.Screen` while keeping `composer` intact.
**Why**: Constitution Principle V (*Agent CLIs Are Data*) requires per-CLI screen characteristics to live in YAML data rather than caller code; keeping `composer` preserves backward compatibility for existing consumers.
**Rejected**: Replacing `screen.composer` outright (breaks older callers reading `screen.composer`) or adding a `gig screen` subprocess command (adds per-frame subprocess overhead to callers' tight probe loops).
*Introduced by*: 261211-x4gw-screen-layouts-and-pi-facts

### Unset env reference fails the launch
**Decision**: An `env` reference to an unset or empty variable is exit 1 before the agent starts, naming both variables and never a value.
**Why**: An agent pointed at a second provider without its key boots unauthenticated or against the wrong endpoint; failing early with the variable's name is actionable, and Constitution VII forbids printing values.
**Rejected**: Warning and skipping `NAME` — the cause hides in a warning while the agent misbehaves.
*Introduced by*: 261201-az12-gig-start-run

### Closed 4-value boolean toggle allowlist in `env`
**Decision**: Accept `"0"`, `"1"`, `"true"`, and `"false"` alongside `$NAME` references in `env` (`clis.IsEnvToggle` / `clis.IsEnvRef`), and ship `env: { PI_CLIPBOARD_OSC52: "1" }` in `pi.yaml`.
**Why**: Preserves Constitution VII (a 1-bit toggle cannot carry a secret), keeps `env` as one uniform `map[string]string` across JSON envelopes and downstream consumers, and keeps `gig` neutral about callers (Constitution IV — no `$TMUX` or HexoKit check).
**Rejected**: Arbitrary literal strings in `env` (violates Constitution VII); a separate YAML key for non-secret flags (adds schema surface across `who`, `clis show`, and `switch --prepare`); gating on `$TMUX` inside `gig` (violates Constitution IV).
*Introduced by*: 261218-c91v-pi-osc52-clipboard-env

### Chat facts are data, with named readers for code
**Decision**: Each CLI's chat id grammar, locate strategy, live check, resume and fork argv are definition keys. Where reading a CLI's own files needs code, the definition names a built-in reader (`claude`, `codex`, `copilot`, `gemini`, `kimi`, `agy`, `pi`) and data selects it.
**Why**: Constitution V — how a CLI keeps and reopens its chats varies per CLI and drifts with its releases, so it belongs in data a user can override. A named reader keeps the unavoidable file logic in one place.
**Rejected**: Per-CLI reader code selected by name, and a generic glob in the definition, which cannot express an index file, a cwd header or a filename convention.
*Introduced by*: 261205-xj3j-agent-cli-chats-resume-fork

### Chat capabilities are derived, not declared
**Decision**: `can.resume` and `can.fork` are true exactly when `chat.resume` / `chat.fork` is set; an explicit value that disagrees invalidates the definition.
**Why**: One fact held once cannot drift between the capability flag a caller reads and the argv the launcher appends.
**Rejected**: Trusting the written flag, so a stale `resume: false` would hide a working resume, and dropping the key entirely, which would break user files that still write it.
*Introduced by*: 261205-xj3j-agent-cli-chats-resume-fork

### Auth check evaluation order (`env` → `files` → `argv`)
**Decision**: Evaluate `auth.check` in fast-first order: non-empty env var (`env`), then regular file with size > 0 via `os.Stat` (`file`), then exit-code-only subprocess with 3 s timeout and `io.Discard` (`argv`).
**Why**: Env and `os.Stat` checks are sub-millisecond, zero-subprocess, and non-secret; `argv` serves as fallback for OS-keychain or non-file credential stores without penalizing common file/env setups.
**Rejected**: Running `argv` unconditionally first (adds 100–600 ms per CLI even when env or credential file is already present) or reading JSON inside credential files (violates Constitution VII).
*Introduced by*: 261219-v0ix-retire-gemini-cli-facts-auth

### Standalone `{approval}` splice preserves preceding flags when empty
**Decision**: `{approval}` MUST be its own element in `start`/`run` and splices 0..N arguments in place; when empty, it drops ONLY the `{approval}` element and never drops a preceding `-`-prefixed flag.
**Why**: Commands like `claude -p {approval}` have a bare flag immediately before `{approval}`; dropping `-p` when `ask: []` would break headless execution, unlike value-taking flags such as `--model {model}`.
**Rejected**: Reusing empty-placeholder adjacent-flag dropping for `{approval}`, which would delete `-p` on `claude run --approval ask`.
*Introduced by*: 261219-tx6s-approval-modes-extended-events

### Direct package-manager argv execution in `internal/install`
**Decision**: Place target/method resolution and direct no-shell `os/exec` subprocess execution in `src/internal/install/` called by thin Cobra constructors in `src/cmd/gig/clis.go`.
**Why**: Keeps `src/cmd/gig/` thin per Constitution VIII, mirrors `internal/auth` and `internal/update`, keeps `gig` free of `net/http` and `crypto/tls`, and allows deterministic unit and binary testing with fake package managers on `PATH`.
**Rejected**: Embedding HTTP downloaders or shell pipelines inside `gig` (violates the no-`net/http` rule and adds shell-injection/quoting risk).
*Introduced by*: 261219-r1w6-declarative-install-upgrade-facts

### Default manager availability probe fallback for `script` and `binary`
**Decision**: When `install.methods[].check` is omitted, probe `exec.LookPath(manager)` for standard package managers (`brew`, `npm`, `uv`, `bun`, `pip`, `cargo`) and `exec.LookPath(actionArgv[0])` for `script` and `binary`.
**Why**: `brew`, `npm`, `uv`, `bun`, `pip`, and `cargo` are executable names on `PATH`, while `script` and `binary` are method categories rather than binary names; falling back to `actionArgv[0]` lets user-defined `script`/`binary` methods work without a redundant `check` field.
**Rejected**: Looking up literal `"script"` or `"binary"` on `PATH` (always fails unless a redundant `check:` is written).
*Introduced by*: 261219-r1w6-declarative-install-upgrade-facts
