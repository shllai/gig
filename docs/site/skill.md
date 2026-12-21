# gig skill bundle

`gig` resolves and starts the agent CLI for each role in the current directory.
People and tools such as `fab` and `hexokit` use the same commands. Generate shell completions with `gig completion <shell>`.

## Commands

- `gig who [role] [-p P] [-c C] [-m M] [-e E] [--approval bypass|ask|plan] [--json]` —
  the decision for a role (default `session`). Flags are one-launch, never saved; `--approval` defaults to the CLI's `approval.default` (`bypass` for all 7 shipped CLIs) and exits 1 if the CLI does not declare the requested mode.
- `gig who --all [--preset P] [--json]` lists the roster (shipped roles first, then registered). Bare `gig` opens an interactive menu on a terminal.
- `gig start [role]` starts the agent (`--resume`/`--fork <cli>:<id>` reopen/branch a chat); `gig run [role] [prompt] [--stream]` takes a prompt arg or stdin (`--stream` emits schema-1 NDJSON via ACP when `acp.argv[0]` is on `PATH` or headless CLI fallback). Both take lookup flags (including `--approval`) and `[-- args…]`; `gig <role>` is `gig start <role>`, and `gig <alias>` starts the alias's role. Commands win. `gig switch <source>` moves a live `<cli>:<id>`, export ID, dir or `.tar.gz` across CLIs/presets/`--cwd` (`--mode auto|native|canonical|prompt`, `--summary F|-`, `--redact`, `--prepare [--json]` without exec/telemetry).
- `gig clis` lists CLI definitions (`INSTALLED` checks the session executable; `--json --full` returns every fact); `gig clis show <name>` prints the flattened definition. `gig clis install|upgrade <cli> [--method M] [--acp] [--dry-run] [--json]` runs the CLI's (or ACP adapter's) declared package-manager command directly. `gig auth status [cli] [--json]` reports non-secret readiness (`ready`, `unauthenticated`, `not_installed`, `unknown`) and login commands. `gig quota [cli] [--json]` reads strictly local, non-secret quota/rate-limit snapshots (`codex` rollout `rate_limits` or user `quota.argv`; never reads credentials or calls HTTP APIs, never run on `who`/`start`/`run`). `gig skills dirs [cli] [--json]` says where skills load.
- `gig doctor [--json]` checks the local setup, runs each installed CLI's version command (never an agent session)
  against its `verified` (appending `gig clis install`/`upgrade` hints when methods exist), reports `hooks:<cli>`, `hook-sub:<tool>`, `mcp:<cli>`, non-fatal `auth:<cli>` rows for installed active-roster CLIs, `files:context.d` (and a non-fatal `files:hooks.d` warning if legacy entries exist), and shows how gig picked the session preset. Exit 1 if any check fails, 0 otherwise.
- `gig preset ls|show|use|put|set|unset|mv|rm|cp` manages presets. `use <name>` and `use --clear` set the
  default; `put <name> [--check]` replaces one from JSON on stdin; `set`/`unset` edit a field; all take `--json`.
- `gig role ls|add <name> --by <tool> [--about T]|rm <name> --by <tool>` — list or edit tool roles. `gig alias ls|add <alias> <role>|rm <alias>` — shorthand aliases (quick→fast; research, think→session). `gig context ls|add <name> -- <argv…>|rm <name>` (legacy alias `gig hook`) — context providers. All take `--json`.
- `gig models [cli] [--cached | --refresh] [--json]` gives one summary row per CLI. `gig models <cli>` or `--json` lists models and efforts.
- `gig chat path <cli>:<id>` names a chat's file (or an exported copy); `chat ls [--cli C] [--cwd DIR] [--limit N]` lists recent chats
  newest first; `chat stats <cli>:<id>` gives `{model, effort, used_tokens, capacity_tokens, capacity_source, output_tokens, tps, observed_at, session?}`
  where `session` holds cumulative `{turns, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, duration_ms, estimated_cost_usd, cost_source}` (`transcript` | `family_table` | `null`) for transcripts up to `128 MiB`
  (exit 1 with no measurement yet); `--resume`/`--fork <cli>:<id>` on `who`/`start` reopen or branch one. Passive commands never print chat content; `chat export <cli>:<id> [--summary F|-] [--no-native] [--redact] [--out F.tar.gz]` saves a private `YYMMDD-xxxxxx` snapshot under `<state>/gig/exports/` (`ls|show|rm|render`), and `chat import <id-or-path> --cli C [--cwd D] [--mode auto|native|canonical|prompt]` restores native (`claude|codex|pi|copilot`) or prompt fallback. All take `--json` (Principle X/XI).
- `gig hooks ls [cli]` (legacy alias `gig events`) lists installed CLIs, their moments (`session_start`, `turn_start`, `tool_start`, `tool_end`, `waiting`, `idle`, `session_end`, `compact`, `subagent_start`, `subagent_end`), and `disable_env` (`GIG_HOOKS_DISABLED`); bare `gig hooks install [--cli C] [--adopt <tool>] [--dry-run]` installs `gig`'s own relay (`gig-events:gig`, invoking `<gig> hooks emit --cli {cli} --moment {moment}`, recorded in `events.d/gig.yaml`, atomically migrating legacy `gig-events:<tool>` entries and Codex `config_flag` ownership with `--adopt`); legacy `install --by <tool> -- <argv…>` continues substituting `{cli}`, `{moment}`, `{chat_field}`, `{mid_turn_sources}`, `{idle_field}`; `gig hooks subscribe --by <tool> [--moments m1,m2] [--cli C]... -- <argv…>` registers subscribers strictly under `~/.config/gig/subscribers.d/<tool>.yaml` (zero agent config edits) and `unsubscribe --by <tool>` removes them; stateless `gig hooks emit --cli <cli> --moment <moment>` (hidden internal entrypoint, always exit 0) reads up to 1 MiB stdin, normalizes `{schema: 1, cli, moment, session_id, chat, source, mid_turn, idle, cancelled, pid, observed_at, raw?}` (with 6-ancestor `process:` PID walk), and fans out concurrently (5 s timeout, process-group isolated, caller env preserved); bare `rm` defaults to `--by gig` (or `--by <tool>`), removing only that tool's entries and reverting `config_flag` when no marked tool remains; `status` reports `{clis, subscribers}` (exit 1 on stale/dangling CLI rows or non-runnable subscribers). All public subcommands take `--json`. Entries keep the observer contract (Principle XI).
- `gig mcp ls [cli]` lists configured MCP servers per CLI (env/header keys only, never secret values); `install --by <tool> <name> [--cli C] [--env KEY=$REF]... [--dry-run] (-- <argv…> | --url <url>)` writes `_gig_owner`-marked entries (refusing user/other-tool collisions and non-`$NAME`/toggle env literals) and records in `mcp.d/<tool>.yaml`; `rm --by <tool> [<name>]` removes only `<tool>`'s entries; `status` reports current/stale/dangling/missing (Principle VII/XI).

## Presets

A preset assigns a CLI, model and effort to roles; it is the only saved
configuration, and a scope stores just its name. The active preset is the first
of: `--preset P` (undefined: exit 1); a context hook's answer (none runs with
`--preset`); `preset:` in `~/.config/gig/config.yaml` (the machine default, set
by `use`); `preset:` in the nearest `gig.yaml` (working directory up to the git
top level; outside a repo, only the working directory); the built-in `claude`. An
undefined name from a hook, config.yaml or gig.yaml is skipped with a warning.

The read-only presets are `antigravity`, `claude`, `codex`, `claude-codex-kimi`, `opencode-muse` and `pi-gemini`.
`claude-codex-kimi` uses Claude for `session` and `orchestrator`, Codex for `worker` and `review`, and Kimi for `fast`. gig looks for
your `~/.config/gig/presets/<name>.yaml`, then the repo's `gig.yaml` presets,
then the shipped one. Shipped preset names are reserved.

A preset holds `description`, `extends` (one parent, ≤5 presets, no cycles, child wins per field) and
`roles: {<role>: {cli, model, effort}}`; broken ones warn and are skipped. Editable fields are `description`, `extends` and `<role>.cli|model|effort` (atomic writes check names and one-line models ≤128 chars; `extends`/`use` need user or shipped presets; writes accept the CLI's listed efforts and the cached model list (gig models) for the role's model).

## Roles and how they resolve

gig ships `session` (you talk to it), `orchestrator` (coordinates the work), `worker` (does
the work), `review` (checks it) and `fast` (small stuff). A near miss of a known role is a
usage error with a suggestion; others warn and resolve as a `worker` (`registered: false`). `who`, `start` and
`run` refuse a shorthand alias with the role it means; it expands only as `gig <alias>`.

1. Use `--cli`, then the preset's `roles.<role>.cli`, then its parent role's
   CLI, then `claude`. `orchestrator` follows `session`, which has no parent.
   `review`, `fast` and other role names use the `worker` fallback.
2. For model and effort separately, use the flag, then the preset's own value
   for the role if `--cli` did not change the CLI, then the CLI definition's role
   entry (its parent's entry if absent). Empty fields use CLI defaults.

`--model` passes through. `--effort` passes through on a CLI that takes effort; gig warns on unlisted values only if the CLI lists effort levels, and a CLI that takes no effort ignores the flag and warns.

## Context hooks and roles

`gig context add <name> -- <argv…>` (legacy alias `gig hook add`) writes `~/.config/gig/context.d/<name>.yaml` and removes any legacy `~/.config/gig/hooks.d/<name>.yaml` duplicate; `context.d/` is read first with transparent fallback to `hooks.d/`.
Without `--preset`, lookups and launches ask hooks in name order once per role.
Hooks run directly in your directory and environment with
`{"role":"<role>","cwd":"<dir>"}` plus a newline on stdin. A hook prints
`{"preset":"<name>","source":"<one line>"}` or selects the built-in preset with `{"builtin":true,"source":"<one line>"}`.
The first usable answer wins. Each hook gets 300 ms before gig kills its process group.
A hook with nothing to say is silent. Failed, timed-out, missing or invalid hooks warn and are skipped.

`gig role add <name> --by <tool>` writes `~/.config/gig/roles.d/<tool>.yaml`
(`roles: {<name>: {about?}}`). A role stays known until every tool removes it. A shipped
role name or gig command name is refused (exit 1). Unreadable files warn and are skipped.

## Model discovery

A definition's `discover:` key says how a CLI's models are found: `{reader:
acp|agy|claude|codex|kimi|pi}` (`acp` runs a stateless `initialize` + `session/new` probe against `acp.argv` with a 10 s timeout, used by `copilot` and `opencode`; `claude` reads settings; `codex` runs `codex debug models`) or `{argv: [cmd,
args…]}` (no shell or placeholders, 3 s limit, prints a JSON array of `{id,
label?, efforts?, default?}`); `extends` inherits it, `{}` switches it off.
`gig models` caches each answer 24 h in `$XDG_STATE_HOME/gig/models/` (absolute
only, else `~/.local/state/gig/`). `--refresh` or a changed `discover` asks again.
With `--cached`, gig reads a fresh matching entry as `cache`, an older one as `stale-cache`, or the definition as `definition`.
Definition models are always listed. Failed discovery warns and serves an older matching entry if available.
Exit 0 if any CLI answered (always with `--cached` for known CLIs), else 1. `who`, `start`, `run` never discover.

## Output contract

`gig who --json` prints `{"schema": 1, "result", "sources", "warnings"}`.
`result`: `role`, `registered`, `preset`, `cli`, `model`, `effort`, `approval` (when declared), `command`
(`start`, `run`, and `acp` argv arrays — `run` absent without a headless form, `acp` absent when `can.acp` is false; `prompt`),
`env` (`$NAME` references or boolean toggles `"0"`/`"1"`/`"true"`/`"false"`, never arbitrary values), `can` (`run`, `effort`, `approval`, `resume`, `fork`, `export`, `import`, `acp`, `native`), `skill_prefix`, and `chat`/`start_prompt` when set.

- `gig run [role] --stream` emits schema-1 NDJSON: `start` (`cli`, `role`, `model?`, `effort?`, `transport: acp|cli`, `session_id?`), `thought`/`text` (`text`), `tool_start` (`id`, `name`, `title?`), `tool_end` (`id`, `name`, `status: ok|error`), `usage` (`input_tokens?`, `output_tokens?`, `capacity_tokens?`), `error` (`message`), `done` (`exit_code`, `stop_reason?`).

- `gig who --all --json` puts the `who` results in a `result` array with `sources`
  inside each entry. It omits top-level `sources` and lists each warning once.
- `sources` runs strongest to weakest: `flag`, `hook`, `config`, `repo`, `preset`,
  `cli`; the first layer that sets a field wins, shadowed values stay. `hook`,
  `config` and `repo` always appear (`set: {}` if nothing is named); `hook` has
  `name`, `detail` (its `source` text), `set.preset`; `repo.path` needs a gig.yaml.
- `gig preset ls --json` lists `{name, source: shipped|user|repo, path?, description, extends?, default, builtin, session}`.
  `builtin` marks the fallback preset; `default` marks the machine default; `session` is `{cli, model, effort}` (or `null` if unresolvable). `use` gives `{preset}`, `rm` gives `{name, removed}`.
  `show`, `put` (including `--check`), `set`, `unset`, `cp` and `mv` return the raw preset, `editable` for user presets,
  resolved `applies` and `options.<role>.efforts` from `can.effort` and the model cache (`[]` when `can.effort` is empty).
- `role ls` gives `[{name, source: shipped|registered, by, about}]` (`add` the entry, `rm` `{name, by, removed}`);
  `alias ls` gives `[{name, role, source: shipped|user|disabled|shadowed}]` (`add`/`rm` the list); `hook ls`/`add` give `{name, argv, path}` (`rm` `{name, removed}`).
- `gig models --json` puts an array of `{cli, discovery, from: discovered|cache|
  stale-cache|definition, fetched_at?, models: [{id, label, efforts, default,
  source: tool|alias|definition, context_window?}]}` in `result`. Preset, role, hook and models envelopes omit `sources`.
- `warnings` is an array and typically also goes to stderr as `warning: …`. Doctor reports warnings in its checks (including non-fatal `auth:<cli>`, `hook-sub:<tool>`, and `mcp:<cli>` rows). `auth status` returns `[{cli, installed, status, method?, login?}]`. `quota` returns `[{cli, available, windows: [{name, used_percent?, window_minutes?, reset_at?}], reset_at?, note?}]`. `clis install|upgrade --json` returns `{cli, target: cli|acp, binary?, action: install|upgrade, manager, argv, dry_run, exit_code?}`. `hooks ls` rows are `{cli, installed, installer, path, disable_env?, found, moments, tools, note, detail?}`; `hooks status` returns `{clis: [{cli, tool, path, present, current, runnable, detail}], subscribers: [{tool, argv, moments, clis, runnable, detail}]}`; `hooks install`/`rm` give `{by, argv?, dry_run, record, record_error?, adopted?, adopted_records_removed?, clis: [{cli, action, entries?, removed?, error?}]}`; `hooks subscribe` gives `{by, path, argv, moments, clis, hooks_installed}` and `unsubscribe` `{by, path, removed}`. `mcp ls|status|install|rm --json` follow the same envelope pattern (`mcp ls` omits secret values; `mcp status` adds `server` and `state`).
- Without `--json`, commands print aligned text. A write prints one line.

## Errors and exit codes

`0` success. `1` operational failure (unknown CLI or preset, refused write, reserved
role name, no CLI answering `gig models`, `$HOME` unset). `2` usage error (bad flag,
argument count, field path, stdin JSON, invalid name or near-miss role).
An unknown top-level command or preset can get a near-miss suggestion. Command
suggestions include known roles. An unknown first word is a usage error with no worker fallback.
Names use 1–64 letters, digits, `_` or `-` and start with a letter, digit or `_`.
`start` and `run` return the agent's code. Gig errors go to stderr. A `--json` flag before `--` also
prints `{"schema":1,"error":{"code":"usage"|"operational","message":"…"}}` on stdout. Field-specific preset refusals add `error.field`.
Failed checks in `gig doctor --json` cause exit 1 with the normal result envelope and empty stderr.
`here` is `null` on a `config-root` failure for missing `$HOME` or a `working-directory` failure.

## Starting an agent

Both resolve the role as `gig who` does, hooks included. Everything after `--` goes to the agent.
`start` also takes `--resume`/`--fork <cli>:<id>`, selecting the chat's CLI and appending its resume or fork args. `start` replaces gig with the CLI's `start` command (same PID,
stdio, directory). `run` takes the prompt as a second argument after the role or
from stdin. It passes through stdout, stderr and the exit code (128+N if signal N
killed it) and forwards SIGINT, SIGTERM, SIGHUP and SIGQUIT. `stdin` sends the
prompt on the agent's stdin. `argument` and `flag:<name>` append it to the agent's
arguments, after `<name>` in flag mode. They trim trailing newlines only from a
prompt read from stdin. The CLI runs directly from `PATH`. For rc exports, use
`$SHELL -i -c 'gig start …'`. A missing binary, an unset or empty `env` reference
(`NAME: "$OTHER"`), or a missing headless command gives exit 1 before launch.
An `env` reference error names the variable.

## Gotchas

- `~/.config/gig/clis/<name>.yaml` adds a CLI or replaces a shipped one (`agy`,
  `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi`); `start`/`run` take `{model}`, `{effort}`, `{dir}`,
  `{role}`, and standalone `{approval}` (an empty `{model}`/`{effort}` drops its argument and the bare flag before it; empty `{approval}` drops only itself); definitions also carry `approval`, `meta`, `home`, `instructions`, `commands`, `auth`, `install`, `mcp`, `acp`, `quota`, `chat` and `start_prompt`.
- The config root is always `$HOME/.config/gig/` (`$XDG_CONFIG_HOME` ignored; no
  preference read from env; only the model cache and chat exports honor `$XDG_STATE_HOME`). Don't
  read its files: use `gig preset`, `gig who`.
