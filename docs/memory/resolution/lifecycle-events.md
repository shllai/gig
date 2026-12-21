---
type: memory
description: "Agent CLI lifecycle hooks: the ten-moment vocabulary, the events: definition key (including disable_env and config_flag), the six built-in installers and their native shapes and marks, the installed command and observer contract, placeholders, safe writes, Codex config.toml auto-enable and revert, the events.d record, path and ownership rules, and gig hooks (alias gig events) ls/install/rm/status plus doctor hooks:<cli> rows."
---
# Lifecycle Events

**Domain**: resolution

## Overview

A **moment** is a point in an agent's turn a CLI can run a command at. Each CLI definition maps its own native events onto gig's fixed moment vocabulary under `events:` ([agent-cli-definitions](/resolution/agent-cli-definitions.md)). `gig hooks install` (hidden alias `gig events install`) writes the caller's command for every moment into that CLI's own configuration, marked with the installing tool's name; `gig hooks ls`, `gig hooks status` and the doctor `hooks:<cli>` rows inspect what is installed ([commands](/cli/commands.md), [json-envelope](/cli/json-envelope.md)). gig is never in the hot path: the per-CLI payload facts are substituted into the caller's command once, at install time, and the installed command always exits 0 while discarding its own output.

The installers, command builder, record and status comparison live in `src/internal/events/`; the `events:` definition type and its validation live in `src/internal/clis/`; the command layer is `src/cmd/gig/events.go`.

## Requirements

### Requirement: Moment vocabulary
The moment vocabulary SHALL be the closed, ordered list `session_start`, `turn_start`, `tool_start`, `tool_end`, `waiting`, `idle`, `session_end`, `compact`, `subagent_start`, `subagent_end`. A moment knows nothing beyond resolution: a definition says where its CLI reports that moment, and the caller decides what the moment means to it.

| Moment | Meaning |
|---|---|
| `session_start` | a chat started, resumed or was cleared (before any prompt) |
| `turn_start` | the person submitted a prompt / the agent began working on a turn |
| `tool_start` | the agent is about to run a tool |
| `tool_end` | a tool call finished; the agent is working again |
| `waiting` | the agent needs a person (permission prompt, question) |
| `idle` | the turn ended; the agent is at rest |
| `session_end` | the chat ended |
| `compact` | context compaction started or completed |
| `subagent_start` | a subagent started |
| `subagent_end` | a subagent stopped |

`tool_end` exists because a pane must leave `waiting` when a person approves a tool, and the agent is then working again. A definition maps `tool_end` wherever its CLI reports a post-tool event; the mapping describes the CLI, not a caller's policy. An unknown moment key is a validation error for that definition.

### Requirement: The installed command, `disable_env` suppression, and observer contract
For each `(moment, {event, matcher})` gig SHALL build the tool's command (`BuildCommandWithEnv`) from the caller's argv:

```
/bin/sh -c '( <quoted argv> ) >/dev/null 2>&1; exit 0' gig-events:<tool>
```

and, when `events.disable_env` is non-empty (`GIG_HOOKS_DISABLED` across all 7 shipped CLIs):

```
/bin/sh -c '[ -n "${<VAR>:-}" ] || ( <quoted argv> ) >/dev/null 2>&1; exit 0' gig-events:<tool>
```

and, when the definition has a `reply`, `printf "%s\n" <quoted reply>` replaces `; exit 0`. Each argv element is POSIX single-quoted; the whole body is single-quoted again as one `sh -c` argument, so any argv survives. The argv runs in a subshell so no argument — not even the shell's `exit` builtin — can bypass the success tail. `/bin/sh` is absolute because hooks fire with the agent's environment, whose `PATH` may lack `/bin`. When `<VAR>` is non-empty at runtime, the hook command is skipped while still exiting 0 (and printing `reply` if configured).

The `$0` argument `gig-events:<tool>` is the mark. Ownership is decided by the whole command matching `/bin/sh -c '…' gig-events:<tool>` exactly; a handler whose command merely contains the mark elsewhere is not gig's.

For JS-file installers (`opencode-plugin`, `pi-extension`), when `events.disable_env` is non-empty, the generated file emits `const DISABLE_ENV = "<VAR>";` and checks `if (DISABLE_ENV && process.env[DISABLE_ENV]) return;` at the top of `report(moment, id)`.

The installed entry keeps the **observer contract**: the CLI's hook payload reaches the command on stdin unchanged; the command's stdout and stderr are discarded; the entry always exits 0, except that a definition's `reply`, when it sets one, is the only thing printed. No shipped definition sets a `reply`. An installed entry can therefore never inject context, answer a permission or block a tool.

#### Scenario: Round-trip quoting
- **GIVEN** an argv containing spaces, quotes, `$`, backticks and backslashes
- **WHEN** the built command runs under `/bin/sh`
- **THEN** the command receives each argument verbatim and exits 0

### Requirement: Placeholders
The argv placeholders `{cli}`, `{moment}`, `{chat_field}`, `{mid_turn_sources}` (comma-joined) and `{idle_field}` SHALL be substituted textually inside each argv element, per CLI and moment, at install time. A placeholder with no value becomes the empty string; an element that was exactly the placeholder becomes `""`, not dropped. Any other `{…}` token, a non-empty first-element rule, or a control character (< 0x20, `0x7f`) in any element is refused (exit 2) before anything is read or written — control characters break the TOML basic string and the JS literal.

### Requirement: The `events.d` record
`gig hooks install` SHALL record the caller's registration in `~/.config/gig/events.d/<tool>.yaml` via `WriteFullRecord` (`{argv: [...], codex_config_enabled?, codex_config_prev?}`, atomic write), so `status` can tell current from stale and `rm` tracks `config_flag` ownership. The record is written only when at least one target ended `written` or `unchanged`; refusals and skips never count. `gig hooks rm` without `--cli` deletes it; with `--cli` it stays (clearing `codex_config_enabled`/`codex_config_prev` if reverted or handed off). Reading (`ReadFullRecords` / `ReadRecords`) is fail-open: a missing directory is empty, and an unreadable or malformed record is skipped with a warning.

### Requirement: Declarative TOML `config_flag` auto-enable and revert
When a CLI declares `events.config_flag: {path, section, key}` (such as Codex's `${CODEX_HOME:-~/.codex}/config.toml`, `features`, `codex_hooks`), `gig hooks install` and `gig hooks rm` manage that boolean flag atomically via `src/internal/events/config_flag.go` using `withConfig`, `tomlContexts`, `parseTOMLTableHeaderParts`, and `parseTOMLKeyParts`:

- **Path safety**: `ConfigFlagPath` shares `expandEventPath` with `EventPath` and refuses any `..` component in the expanded path or symlink targets before reading or writing. Malformed TOML refuses the target without modifying the file; surrounding file contents are never printed (Constitution VII).
- **Install**: after hooks install succeeds, `ensureConfigFlag` ensures `<section>.<key> = true` (creating missing file, appending `[<section>]\n<key> = true\n` preserving LF/CRLF without doubling `\r`, inserting `<key> = true` into existing `[<section>]`, or flipping `<key> = false` to `true` in place preserving indentation and inline comments; ignoring `[[<section>]]` array-of-tables headers). If the file already holds `true`, it is left untouched (`flipped = false`). `events.d/<tool>.yaml` sets `codex_config_enabled: true` (and `codex_config_prev: "false"` when flipped from explicit `false`) only when gig flipped it or the tool's prior record already had `codex_config_enabled: true`. Under `--dry-run`, if hooks were `unchanged` but `config.toml` would change, the action reports `would-write`.
- **Remove**: after removing `<tool>`'s hooks, `inst.Present(def)` checks whether other marked tools still have hooks in that CLI's hooks file. If none remain and `<tool>`'s record has `codex_config_enabled: true`, `revertConfigFlag` restores `<key> = false` if `codex_config_prev == "false"` or deletes `<key> = true` (also removing `[<section>]` and its internal blank lines when no keys or comments remain between `[<section>]` and the next table header or EOF). Pre-existing user `true` (`codex_config_enabled` false) is never touched. If other marked tools remain, `config.toml` stays `true` and `<tool>`'s `codex_config_enabled` ownership (and `codex_config_prev`) transfers to one remaining tool's `events.d/<other>.yaml` record.

### Requirement: Installers
Six built-in installers SHALL be selected by `events.installer.reader`:

| Installer | CLIs | Native shape | gig owns |
|---|---|---|---|
| `nested-json` | claude, codex, gemini | `{"hooks": {<Event>: [{"matcher"?, "hooks": [{"type": "command", "command"}]}]}}` | one group per `{event, matcher}`; the handler command ends in the mark |
| `named-json` | agy | top-level map of named hooks, each `{<Event>: [element]}` where an element is a flat handler `{type, command, timeout}` or, for an entry with a matcher, a nested group `{"matcher": m, "hooks": [handler]}` | the top-level key `gig-<tool>`; handlers carry `timeout: 30` and never a `matcher` field of their own |
| `hook-file` | copilot | one file per source in `<path>/`: `{"version": 1, "hooks": {<event>: [{type, command, matcher?}]}}` (flat) | the whole file `<path>/gig-<tool>.json`, mode 0600; owned only if it parses and every command carries this tool's mark |
| `toml-block` | kimi | `[[hooks]]` tables with only `event`, `matcher`, `command` | every `[[hooks]]` table whose decoded `command` carries this tool's mark (`gig-events:<tool>`, `MarkedTool`), anywhere in the file; comment markers are labels only and never decide ownership |
| `opencode-plugin` | opencode | an OpenCode 2.4.4 JS plugin | the whole file `<path>/gig-<tool>.js`, mode 0644, first line `// managed-by: gig events --by <tool> — do not edit` |
| `pi-extension` | pi | a pi 1.9.0 JS extension: a default-exported factory that subscribes with `pi.on` | the whole file `<path>/gig-<tool>.js`, mode 0644, with the same first-line mark |

`opencode-plugin` and `pi-extension` are one installer type that differs only in the body it generates (`jsFileInstaller` in `install_jsfile.go`): ownership by the first-line mark, writing, removal, directory scan and the current-or-stale comparison are shared. A file at `<path>/gig-<tool>.js` without that tool's mark is never overwritten or removed; a gig-named file without the mark is a broken file reported as a problem for that tool.

For `nested-json` a matcher group that mixes gig's handler with the person's keeps the person's handler on install and rm. For `named-json` a top-level key is gig's only when it is `gig-` plus a valid tool name. An entry whose moment has a matcher is written as a nested group and one without stays a flat handler; `Present` reads both shapes back with the group's matcher, so a fresh install is `current`, a hand-edit inside a group (timeout, matcher, an extra field) is `stale`, and a flat handler carrying a `matcher` field (a shape agy never fires for tool events) is `stale`. `rm` counts each handler inside a group.

For `toml-block` ownership is read from each table's decoded `command` — a bare or quoted key, a basic or literal single-line string with every TOML 1.0 escape, or a multiline `event`/`matcher` — so a kimi rewrite that drops comments and reorders tables changes nothing. A file is refused (exit 1, untouched, message names the file and line, never quotes content) when it holds an unterminated single-line string, a multiline string with no end or a 6+-quote close, an invalid escape or a raw control character in a value (a CR before a CRLF terminator included), a multiline `command`, any `[hooks.<…>]` or `[[hooks.<…>]]` child table (any quoting), or an unfinished array, inline table or string at EOF. Comment markers are written as labels but are never validated and never decide anything: malformed, nested, unpaired, duplicated or misnamed markers are ordinary text.

`rm` deletes each owned table from its header through the last line of its complete value (extra keys such as `timeout`, dotted keys and multiline values included), keeping another tool's gig marker lines inside the span and leaving comment and blank lines after the last key untouched; this tool's marker lines that enclose only blanks are removed, and `Removed` counts owned tables. `install` removes every owned table and this tool's empty markers, then writes one fresh block — at the first former begin-marker position when the next content is a top-level table header, otherwise at EOF — and a second identical install is `unchanged`. `Present` lists tools from the decoded body marks, never from marker lines; `current` is a multiset compare of `(event, matcher presence and value, command)` against `BuildEntries`, and an owned table carrying an extra key — dotted, quoted or multiline — is `stale`.

The **opencode plugin** is generated from the definition's moments and the caller's argv (embedded as a JSON array per moment). It subscribes with `ctx.event.subscribe({types})` — an async iterable iterated with `for await` — applies the root-session rule (a `session.created` event records `parentID`; a session first seen on another event is resolved once via `ctx.session.get({sessionID})` when that exists, else ignored), and spawns `argv[0]` with `argv[1:]` via `node:child_process`, stdin `{"<chat_field>": "<event.data.sessionID>"}`, output ignored, every error swallowed.

The **pi extension** is generated from the definition's moments and the caller's argv (embedded as a JSON array per moment, shared with the opencode plugin). Its default export is `function (pi)`, which subscribes each native event of the moment map with `pi.on(event, handler)`. A handler reads the session id from `ctx.sessionManager.getSessionId()`, does nothing when there is none (not a string, or empty), and otherwise spawns `argv[0]` with `argv[1:]` via `node:child_process`, stdin `{"<chat_field>": "<session id>"}`, output ignored, every error swallowed. It has no root-session rule and no matcher: pi has no child-session events in this map and the shipped `pi` moments carry none. The shipped map is `session_start` session_start, `turn_start` agent_start, `tool_start` tool_execution_start, `tool_end` tool_execution_end, `waiting` ui_prompt_start, `idle` agent_settled and `session_end` session_shutdown. `agent_end` is not a final-idle signal because pi may retry or continue, so `idle` uses `agent_settled`. `ui_prompt_start` fires only when an extension's blocking UI prompt opens (pi has no permission prompts of its own), so `waiting` is rare in a stock pi. pi loads extensions at startup: a running session needs `/reload` or a restart to pick the file up, which the definition's `note` says. The file is `.js`, which pi's loader reads without a TypeScript build.

### Requirement: Writing another tool's config safely
Every installer SHALL write safely:

- Read with a 4 MiB cap; refuse a non-regular file (FIFO, directory, device) without blocking (open `O_NONBLOCK`, check `Lstat`/`Stat`).
- A missing file is empty (a dangling symlink is missing too); an empty or all-whitespace JSON file is `{}`; a missing parent directory is created 0755.
- A malformed JSON document, a non-object top level, or (for `toml-block`) a file that cannot be read safely as described under Installers refuses that CLI (exit 1, file untouched, message names the file and a byte offset or line number). Never clobber what gig failed to understand.
- Symlinks are written through: resolve the final target and replace it atomically in the target's directory (temp file + rename), preserving the existing file's mode; new files are 0600 for JSON/TOML and 0644 for the plugin or extension. A dotfiles symlink survives install and rm; a missing target is written as the resolved target.
- JSON is edited order-preservingly, not through `map[string]any`: key order is kept, scalars keep their exact source text (`json.Number` semantics), HTML is not escaped (`&&` stays `&&`), the indent unit is detected from the file (default two spaces) and the trailing-newline state is kept. A file formatted as `json.Indent` would format it round-trips byte-for-byte, so `rm` restores it exactly; any other file stays semantically identical.
- An object emptied by rm (`hooks` with no events, an event with no groups) is deleted; a file left as `{}` stays. A whole owned file is deleted and its now-empty real parent pruned best-effort; the regular file at the resolved target is removed, never a symlink at gig's name and never a symlinked directory.
- **Never print a config file.** `--dry-run` and every message show only gig's own entries (event, matcher, command) or block, never the surrounding file — settings files and kimi's `config.toml` routinely hold credentials.

### Requirement: Events paths, `..` and shared paths
An events path SHALL use the definition `path` grammar (`~`, `~/…`, `/…`, `${NAME:-default}…`), expanded at call time.

A path whose expanded form — after `~` and `${NAME:-default}` expansion, so an environment value cannot smuggle one in — contains a `..` component, **or** whose resolution meets a symlink target containing a `..` component, SHALL be refused before any file is read, resolved or written. `install` and `rm` refuse that target (exit 1, the message names the expanded path and says `..` is not allowed, including in a symlink target); `ls`, `status` and `gig doctor` report it as a detail/error row for that CLI, counted as stale on an installed CLI. The rule exists because after a symlinked component the kernel's reading of `..` and a lexical collapse can name different files, so gig does not guess which was meant. Existence (`found`) follows the configured path through real symlinks only (a loop or over-limit chain is `found: false` with the resolution error in `detail`); pruning removes only the actual parent directory of the removed file when it is a real, empty directory equal to the configured directory.

When two definitions with `events` resolve to the same config file — by filesystem identity, so a real and a symlinked route are the same — the path is **conflicted** on every surface: `gig hooks install` and `gig hooks rm` refuse each side (exit 1, naming the other CLI and telling the person to give the user definition a distinct `events.path`), and `ls` and `status` report a conflict detail row counted as stale on an installed CLI. The conflict is computed over ALL definitions, so it does not depend on which targets a run selected.

### Requirement: Commands
`gig hooks` (with hidden Cobra alias `events`) SHALL be a group with four subcommands, each taking `--json`; a bare `gig hooks` prints help. Logic lives in `src/internal/events/`; the command layer parses flags only.

| Command | Does | Exit codes |
|---|---|---|
| `gig hooks ls [cli]` | Without a name: installed CLIs with `events`, in `gig clis` order. With a name: that CLI whether installed or not (a CLI without `events` is a row with `installer: null`; an unknown name is exit 1 with a near-miss suggestion). Each row carries `cli`, `installed`, `installer`, `path`, `found`, `moments` (vocabulary order), `tools` (sorted) and `note`, plus `detail` for a conflict or read problem. Read-only. | 0; 1 unknown CLI or no `$HOME`; 2 |
| `gig hooks install --by <tool> [--cli C]… [--dry-run] [--json] -- <argv…>` | Validate `--by`, argv and placeholders before reading any file (exit 2). Install into every installed CLI with `events`, or the named CLIs (installed or not; an unknown name or one without `events` is exit 1 naming it). Remove that tool's entries, add the desired ones, record `events.d/<tool>.yaml`. `--dry-run` writes neither configs nor the record. Each CLI is independent; exit 1 when any target was refused. | 0; 1; 2 |
| `gig hooks rm --by <tool> [--cli C]… [--dry-run] [--json]` | Remove only that tool's entries, not gated on `PATH`. Without `--cli` visits every CLI with `events` and deletes the record; with `--cli` the record stays. A whole owned file is deleted and pruned; a file at gig's name that is not owned is left untouched. | 0; 1; 2 |
| `gig hooks status [--json]` | Rows per `(cli, tool)` for every CLI with `events` whose config holds marked entries, plus every recorded tool × installed CLI with `events`. Read-only. | 0 all current; 1 a stale or dangling row on an installed CLI; 2 |

`install` and `rm` report one action per visited CLI: `written`, `unchanged`, `would-write`, `skipped` or `failed` for install; `removed`, `absent`, `would-remove` or `failed` for rm. Text output names only gig's own entries and the path, with notes on stderr. The record is written only when at least one target ended `written` or `unchanged`.

### Requirement: Status semantics
For each `(cli, tool)` status SHALL report `present`, `current`, `runnable` and `detail`:

- `present` — the tool has entries in that CLI's config.
- `current` — the entries are exactly what `install` would write now from the record's argv and the current definition. The comparison is field-by-field over `(event, matcher presence and value, command, type, timeout with its JSON type, and the whole handler and owned group)`, so a changed definition, a changed argv, a missing or extra moment, a hand-edited entry, or `30` versus `"30"` all read as stale. Entries with no record are `current: false` with the detail `no events.d record — re-run install or rm`.
- `runnable` — the record's `argv[0]` resolves (an absolute path must be an existing executable regular file; a bare name is looked up on gig's `PATH`); `null` when there is no record.
- **Stale** = present and not current; **dangling** = present and not runnable. Exit 1 when any installed CLI has a stale or dangling row; a recorded tool missing from an installed CLI (`present: false`) is reported but not a failure.

Reading is fail-open: every unreadable or malformed config yields an error row counted as stale, attributed to the affected tool or file and never to a healthy sibling, and reported even when no tool is recorded. When a config-wide parse error makes ownership unknowable, status emits one file-level error row for that CLI (tool empty or `*`), not a row per registered tool. Status reads one snapshot per CLI, so a report is internally consistent and each config is read once.

### Requirement: Doctor rows
`gig doctor` SHALL add one `hooks:<cli>` row (constant `CheckHooksPrefix`) per installed CLI that holds marked entries, computed from the same code as `gig hooks status` (file reads only, no exec). It is `OK` when all of that CLI's entries are current (detail lists `<tool> current`) and `Warn` when stale or dangling (detail names the tool and appends `; run gig hooks status`), and it never `Fail`s: the entries belong to another tool, and `gig hooks status` is the command that exits 1. An installed CLI with no entries produces no row, and doctor still exits 0 on stale entries.

## Design Decisions

### No `--adopt` flag; hexokit removes its own old entries
**Decision**: `gig events install` recognizes only its own marks. It has no flag to adopt entries another scheme wrote; a tool that wants gig's entries simply calls `gig events install --by <tool> -- …`.
**Why**: Recognizing run-kit-specific marks would put one caller's patterns into gig, which Constitution IV forbids — gig must stay neutral about its callers. The companion tool removes its old entries with its own code, then installs.
**Rejected**: An `--adopt run-kit` flag that teaches gig another tool's private mark format; that is a per-caller code path in a tool that exists to be caller-neutral.
*Introduced by*: 261206-t8nb-agent-cli-lifecycle-events

### `tool_end` is part of the vocabulary
**Decision**: The moment list includes `tool_end`, and a definition maps it wherever its CLI reports a post-tool event (Claude/Codex/Gemini `PostToolUse`/`AfterTool`, Copilot `postToolUse`, Kimi `PostToolUse`).
**Why**: A caller distinguishing "waiting for a person" from "working" needs the transition out of `waiting` after a tool is approved; without `tool_end` that state change has nowhere to land.
**Rejected**: Leaving the six-moment list unchanged and inferring a return to work from `turn_start` or `idle`; neither fires at the right point.
*Introduced by*: 261206-t8nb-agent-cli-lifecycle-events

### A `..` in an events path is refused, never resolved
**Decision**: A `..` component in the expanded path, or in any symlink target met while resolving it, is a refusal (exit 1 on install/rm; a detail row on ls/status/doctor counted as stale).
**Why**: After a symlinked component the kernel resolves `..` against the physical directory, while a lexical collapse resolves it against the written path; the two can name different files. Writing to a path whose meaning is ambiguous risks editing the wrong file, so gig refuses rather than guesses.
**Rejected**: Resolving `..` lexically or with the kernel and writing wherever it lands — either choice silently picks a file the person may not have meant.
*Introduced by*: 261206-t8nb-agent-cli-lifecycle-events

### Known limitation: status compares numbers by spelling
**Decision**: `current` compares a JSON scalar by its exact source text, so `30` and `30.0` (agy's timeout) or `1` and `1.0` (Copilot's version) read as different and stale. This is a known limitation, deferred by the user.
**Why**: The order-preserving editor keeps exact source text to make `rm` byte-exact; numeric-value comparison was deferred to bound the review, and the shipped definitions write these values canonically, so a fresh install is current.
**Rejected**: Comparing decoded values — the right long-term fix, but it requires preserving precision and keeping numbers distinct from strings, so it is out of scope for this change.
*Introduced by*: 261206-t8nb-agent-cli-lifecycle-events

### Known limitation: whitespace-only reinstall reports written
**Decision**: After a whitespace-only reformat of the agy hooks file or a gig-owned Copilot file, a reinstall with the same argv reports `written` instead of `unchanged` (it re-encodes before checking equivalence). This is a known limitation, deferred by the user.
**Why**: The equivalence check runs after re-encoding for these installers; the content is correct and no entries are duplicated, only the reported action differs. The fix was deferred to bound review.
**Rejected**: Making the check compare before re-encoding — correct, but out of scope for this change.
*Introduced by*: 261206-t8nb-agent-cli-lifecycle-events

### One installer type serves both JS-file CLIs
**Decision**: `opencode-plugin` and `pi-extension` register the same `jsFileInstaller`, parametrized by the body generator; the shared argv, payload-field and event tables and the spawn function are built once.
**Why**: Both CLIs take a gig-owned `gig-<tool>.js` from a directory, so the ownership, safe-write and directory-scan rules must not drift between two copies (Constitution V). The OpenCode file's bytes are unchanged, so existing installs stay current.
**Rejected**: A second installer copied from the OpenCode one, which duplicates about 150 lines of safe-write handling.
*Introduced by*: 261211-d39m-ship-pi-agent-cli

### Silent agy hook handlers
**Decision**: agy's installed hook command prints nothing (no `reply`), and its tool moments use `named-json` nested groups with matcher `*`. agy's moments are `session_start` (SessionStart), `turn_start` (PreInvocation), `tool_start` (PreToolUse), `tool_end` (PostToolUse) and `idle` (Stop). It has no permission or session-end event, so it never reports `waiting` or `session_end`; the definition's `note` says so.
**Why**: Probed on agy 1.5.28: a `PreToolUse` handler that prints `{}` denies the tool call, while printing nothing and exiting 0 is a no-decision for all six events (SessionStart, PreInvocation, PostInvocation, PreToolUse, PostToolUse, Stop). `PreToolUse` and `PostToolUse` fire only for nested `{matcher, hooks}` groups; a flat handler never fires for them, even one with a `matcher` field.
**Rejected**: Keeping `reply: "{}"` (fatal once tool moments are hooked, and unnecessary for the other events).
*Introduced by*: 261211-onot-reverify-agy-definition

### Ownership from content only; comments are never authoritative
**Decision**: Every installer decides which entries are a tool's from the entry's own content — the `gig-events:<tool>` command mark, the `gig-<tool>` key, or a whole file at gig's name carrying the mark. Comment markers in a shared config are labels only.
**Why**: Agent CLIs rewrite their own config files: kimi-code drops every comment and moves `[[hooks]]` tables when it saves `config.toml`, so a comment cannot be relied on to survive. The generic test `src/internal/events/ownership_content_test.go` enforces the rule across the shipped definitions (claude, codex, gemini, agy, copilot, kimi): it installs two tools and a person hook, rewrites the config the way a CLI would, then checks Present, CurrentFrom, re-install and rm per hook and compares the foreign entries in full. The whole-file JS installers (`opencode-plugin`, `pi-extension`) are exempt from comment stripping because no CLI rewrites a file gig owns; their first-line mark lives in that file.
**Rejected**: Keeping comment markers and re-detecting "lost" blocks heuristically (fragile, still breaks on rewrite); a full TOML parse and re-serialize (destroys the person's formatting and comments elsewhere in a credentials-bearing file).
*Introduced by*: 261211-9j2t-kimi-toml-hooks-content-ownership

### Known limitation: toml-block whitespace byte-exactness
**Decision**: The `toml-block` line-span edit keeps every hook, key and value correct but does not always reproduce the file's whitespace exactly. Deferred by the user: (1) the end-of-file terminator suffix is not always preserved (a file with no final newline gains one after install→rm; several final CRLFs may collapse; removing a CRLF table at EOF after an LF line ends the file in LF); (2) blank or whitespace-only lines between an owned table's last key and its own end marker are removed with the block; (3) blank runs on both sides of several consecutive cuts may merge into one run longer than any original run.
**Why**: The edit works on line spans with no TOML re-serialization, to preserve the person's formatting and the credentials-bearing file, and marker cleanup and blank-run collapse cannot distinguish every case without rewriting the file. None of these changes a hook, a key or a value, and none produces invalid TOML; kimi writes LF-terminated files.
**Rejected**: A full TOML parse and re-serialize, which would rewrite the whole file.
*Introduced by*: 261211-9j2t-kimi-toml-hooks-content-ownership

### Known limitation: quadratic nested same-tool marker cleanup
**Decision**: Marker cleanup removes each empty same-tool marker pair by marking its whole range, so deeply nested same-tool pairs cost quadratic work. Deferred at review as a should-fix.
**Why**: Such nesting is pathological — gig writes one pair per tool, and a content flag keeps the common case linear — and the cleanup only runs on files that already hold abnormal marker nesting.
**Rejected**: A more elaborate range-merging pass, which would complicate the cleanup for a case that does not occur in practice.
*Introduced by*: 261211-9j2t-kimi-toml-hooks-content-ownership

### Declarative `events.config_flag` instead of hardcoded Codex branch
**Decision**: Express Codex's `features.codex_hooks = true` toggle declaratively on `clis.Events` via `config_flag: { path, section, key }`, while storing `codex_config_enabled: true` (and optional `codex_config_prev: "false"`) in `events.d/<tool>.yaml`.
**Why**: Keeps every per-CLI fact in YAML data with zero `if def.Name == "codex"` code paths (Constitution V), reuses `events.path` expansion and `..` safety checks via `expandEventPath`, and keeps the `codex_config_enabled: true` ownership record.
**Rejected**: Hardcoding a `def.Name == "codex"` branch inside `src/internal/events/`, which violates Constitution V and makes user-defined or extended Codex definitions unable to inherit or override the path.
*Introduced by*: 261219-tx6s-approval-modes-extended-events

### Uniform `GIG_HOOKS_DISABLED` wrapper guard across shell and JS installers
**Decision**: Set `events.disable_env: GIG_HOOKS_DISABLED` across all 7 shipped CLIs, surface it in `gig clis show` and `gig hooks ls --json`, and emit a runtime check in both shell-command wrappers (`[ -n "${VAR:-}" ] || (...)`) and JS-file installers (`if (DISABLE_ENV && process.env[DISABLE_ENV]) return;`).
**Why**: None of the 7 CLIs exposes a portable native hook-disable env var; checking the configured env var inside gig's own generated wrappers lets callers deterministically suppress hooks during automated probes while preserving the observer contract (`exit 0`, optional `reply`) and `MarkedTool` ownership recognition.
**Rejected**: Metadata-only `disable_env` without wrapper enforcement, which would leave callers with no working way to silence hooks during probes.
*Introduced by*: 261219-tx6s-approval-modes-extended-events

### On-disk lifecycle marks stay `gig-events:<tool>` and `events.d/`
**Decision**: Lifecycle hook entries keep the `gig-events:<tool>` command mark, `// managed-by: gig events --by <tool> — do not edit` JS header, `# >>> gig events: <tool> >>>` TOML label, and `~/.config/gig/events.d/<tool>.yaml` record path under `gig hooks`.
**Why**: Keeping on-disk marks byte-identical prevents existing installed hooks across all 7 CLIs from becoming stale and preserves compatibility for callers invoking the `gig events` alias.
**Rejected**: Rewriting on-disk marks to `gig-hooks:<tool>`, which forces reinstalls across every installed CLI and breaks transition compatibility.
*Introduced by*: 261221-mp9g-gig-context-hooks-rename
