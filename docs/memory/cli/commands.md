---
type: memory
description: "gig commands for role lookup, the terminal roster and menu, agent launches (start, run, run --stream NDJSON, switch) and telemetry, CLI definitions and install/upgrade, auth readiness, local quota and skill directories, chat location/stats/export/import, lifecycle hooks (gig hooks / gig events), MCP server config, doctor checks, model discovery, presets, context providers (gig context / gig hook), roles and aliases. Covers completion, suggestions, output and exit codes."
---
# CLI Commands

**Domain**: cli

## Overview

gig answers "which agent CLI, model and effort plays this role, here?" and keeps the presets that answer it. Each command is a thin `cobra.Command` constructor in `src/cmd/gig/` that parses flags and calls into `src/internal/`.

A bare `gig` opens the [role menu](/cli/menu.md) on an eligible terminal and prints the current directory's roster otherwise. `gig who --all` explicitly requests the roster. `who`, `clis`, `clis show`, `auth status`, `quota`, `skills dirs`, `models`, `preset ls`/`show`, `context ls` and `role ls` read configuration or check local state/readiness without modifying config. `clis install` and `clis upgrade` execute a CLI's (or its ACP adapter's) declared local package-manager command directly. `models` summarises the models each CLI offers, lists one CLI's models by name and maintains a droppable cache. See [model-discovery](/resolution/model-discovery.md).

`gig doctor` checks the local setup and explains which preset applies to `session` in the current directory.

`gig chat` locates, inspects, exports and imports an agent CLI's conversations: `chat path` names one chat's file, `chat ls` lists recent chats, `chat stats` reports how full one chat's context is, `chat export` (`ls`, `show`, `rm`, `render`) manages portable snapshot bundles, and `chat import` restores or converts snapshots for a target CLI. `gig who` and `gig start` take `--resume`/`--fork <cli>:<id>` to reopen or branch a chat; the readers, snapshot format, and import writers behind them are in [chats](/resolution/chats.md).

`gig hooks` (hidden alias `gig events`) installs, removes and inspects the lifecycle hooks a tool registers in an agent CLI's own configuration, and `gig mcp` installs, removes and inspects tool-owned MCP server entries. `gig hooks install` and `gig mcp install` are the only commands that write another tool's config; lifecycle hook details are in [lifecycle-events](/resolution/lifecycle-events.md) and MCP details are in [mcp](/resolution/mcp.md).

Preset writes manage user presets or the machine default. `preset put --check` previews a validated user preset without saving. `context add`/`rm` (hidden alias `gig hook`) write `context.d/` (with fallback and cleanup on legacy `hooks.d/`), `role add`/`rm` write `roles.d/` and `alias add`/`rm` write `aliases.yaml` ([role-aliases](/resolution/role-aliases.md)). `start`, `run` and `switch` launch the agent a lookup names. The binary also carries the toolkit plumbing commands (`update`, `skill`, `help-dump`, and the hidden `serve --stdio` worker). Configuration details are in [presets](/resolution/presets.md), [context-hooks](/resolution/context-hooks.md) and [role-registration](/resolution/role-registration.md).

## Requirements

### Requirement: `gig who [role]`
In single-role mode, `gig who` SHALL print the decision for one role without launching an agent. The optional positional `role` defaults to `session`. `who`, `start` and `run` share these unsaved overrides and the long-only `--json` flag.

| Long flag | Short spellings |
|---|---|
| `--preset P` | `-p P`, `-pP`, `-p=P`, `-p=` |
| `--cli C` | `-c C`, `-cC`, `-c=C`, `-c=` |
| `--model M` | `-m M`, `-mM`, `-m=M`, `-m=` |
| `--effort E` | `-e E`, `-eE`, `-e=E`, `-e=` |
| `--approval A` | *(long-only: `bypass`, `ask`, `plan`)* |

Each short spelling has the same effect as the long flag with the same value. An empty attached value such as `-p=` means an empty override, just like `--preset=`. After any role shorthand rewrite and before Cobra parses the flags, `normalizeEmptyShortValues` uses the selected command's value-taking shorthands to expand `-X=` to `--<name>=`. The scan skips separate flag values and stops at the `--` delimiter. Commands without a matching shorthand keep their normal flag parsing.

A non-empty `--preset` value picks the preset ahead of hooks, `config.yaml` and `gig.yaml` and skips hook execution. An undefined or unusable preset is exit 1 and an invalid name is exit 2. An omitted or empty preset override lets the lookup run registered context hooks. See [context-hooks](/resolution/context-hooks.md).

Hook, registry and hook-file warnings go to stderr and the success envelope's `warnings`. A role name failing `^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$` is a usage error. More than one positional argument is a usage error (exit 2) with `gig: accepts at most 1 arg(s), received N`. Once the registry has loaded, the shared lookup in `src/cmd/gig/lookup.go` refuses an unknown role that is an effective alias of a role, before the near-miss check: it prints any loading warnings, then `gig: unknown role "<alias>"; did you mean "<role>"? ("<alias>" is a gig shorthand)` and exits 2. It next refuses an unknown role that is a near miss of a known role, printing `gig: unknown role "<typed>"; did you mean "<known>"?` and exiting 2. Stdout is empty unless `--json` requests the schema-1 error envelope with code `usage`. Both refusals occur before preset selection or hook execution, and `run` returns before reading stdin. Other unknown roles reach the resolver and take the worker fallback with a warning. A known role of the same name as an alias resolves as the role.

`--model` passes through verbatim. `--effort` passes through verbatim on a CLI that takes effort. When that CLI lists effort levels, an unlisted override produces a `warning:` line on stderr and appears in `gig who --json`'s `warnings` array. When the CLI takes effort and lists no levels, any override passes through silently. A CLI that takes no effort ignores `--effort` with a warning. `--approval <bypass|ask|plan>` sets a one-launch approval mode (defaulting to the CLI's `approval.default`, `bypass` on all shipped CLIs); an unknown value outside `{bypass, ask, plan}` exits 2 before reading config, and a mode not declared by the resolved CLI exits 1 naming the CLI and its supported modes. `who`, `start` and `run` share role and flag parsing, the near-miss check and the resolver.

`who` and `start` also accept `--resume <cli>:<id>` and `--fork <cli>:<id>` (no shorthand; `run` does not). The chat's CLI selects the CLI as `--cli` would, and its resume or fork arguments are appended to the start command. The check order and exit codes are in [roles-and-resolver](/resolution/roles-and-resolver.md#requirement-resume-and-fork); the chat id guards are in [chats](/resolution/chats.md#requirement-chat-reference-and-id-guards).

Resolution rules are in [roles-and-resolver](/resolution/roles-and-resolver.md); the definitions it reads are in [agent-cli-definitions](/resolution/agent-cli-definitions.md).

#### Scenario: Default role
- **GIVEN** an empty config root
- **WHEN** `gig who` runs
- **THEN** the output equals `gig who session`

#### Scenario: Unknown CLI
- **GIVEN** `--cli nope`
- **WHEN** `gig who --cli nope` runs
- **THEN** exit 1 with `gig: unknown CLI "nope" (known: agy, claude, codex, copilot, kimi, opencode, pi)` on stderr and empty stdout

### Requirement: `gig who --all [--preset P] [--json]`
`gig who --all` SHALL resolve every known role in registry order. The shipped roles appear first (`session`, `orchestrator`, `worker`, `review`, `fast`), followed by registered roles sorted by name. Each decision follows the same lookup as `gig who <role>` for the same inputs. The command loads the lookup context and hook set once and resolves roles in sequence. Each role gets its own hook lookup. A non-empty preset override skips hook execution. Both `--preset=` and `-p=` use normal preset selection, as in a single-role lookup. See [context-hooks](/resolution/context-hooks.md).

`--all` has no shorthand and accepts `--preset` (`-p`) and `--json` as its only lookup options. A positional role or the presence of `--cli` (`-c`), `--model` (`-m`), `--effort` (`-e`), `--approval`, `--resume` or `--fork` with `--all` is a usage error (exit 2), including when one of those flags has an empty value. The message is `gig: --all cannot be combined with a role, --cli, --model, --effort, --approval, --resume or --fork`. With `--json`, this error also produces a schema-1 error envelope with code `usage` on stdout.

The roster resolves all roles before writing a table or a success envelope. The first resolution error fails the whole command with the single-role lookup's error and exit code. Warnings gathered before the error go to stderr. Stdout is empty on failure unless `--json` requests the error envelope. For a successful roster, each distinct warning goes to stderr once, in order of first appearance. See [json-envelope](/cli/json-envelope.md).

#### Human roster table

The table has a header with `ROLE`, `CLI`, `MODEL`, `EFFORT`, `PRESET` and `SOURCE`. The ROLE cell shows the role followed by its effective aliases in parentheses, comma-separated and sorted, such as `fast (quick)` and `session (research, think)`; a role with no aliases is unchanged. Empty model and effort cells show `-`. The roster, single-role `preset` line, menu's `here` detail and doctor's hook line use `render.PresetLabel(resolve.Origin)` for source labels. These are `--preset`, `hook <name>` (with `(<source>)` when present), `config`, `repo <path-to-gig.yaml>` and `built-in`.

Every role occupies one line. Cells escape control characters as `\n`, `\r`, `\t` or `\xNN` and escape Unicode line and paragraph separators as `\u2028` and `\u2029`. The shared `columns` helper in `src/internal/render/render.go` pads each column except the last to its widest cell (including the header) plus three spaces and strips trailing spaces. `render.DisplayWidth` sums the displayed runes' widths. The first matching rule applies.

1. Zero cells for Unicode `Mn`, `Me` and `Cf`, and Hangul medial and final jamo in U+1160–U+11FF and U+D7B0–U+D7FF.
2. Two cells when `go-runewidth` reports width 2 with East Asian ambiguous widths narrow (`EastAsianWidth: false`, `StrictEmojiNeutral: true`). This includes East Asian Wide and Fullwidth characters such as `☕` (U+2615).
3. One cell for all other runes.

The zero-cell rule applies to a nonspacing mark such as U+3099 even within a wide range. A spacing combining mark such as U+302E follows the two-cell or one-cell rule. The sum can differ from a terminal's width for ambiguous runes and multi-rune emoji sequences.

### Requirement: Bare `gig`
With no arguments, `gig` SHALL resolve the same roster as `gig who --all` before checking the terminal. Roster warnings go to stderr before any menu or roster output. A roster error returns the lookup's diagnostic and exit code with empty stdout and no hint.

With terminal stdin, stdout and stderr, a nonempty `TERM` other than `dumb`, and a measured window that fits, `gig` opens the role menu on stderr. It prints the human roster to stdout and the following hint to stderr when the terminal checks fail or the menu closes with `q`, Esc, Ctrl-C, `SIGINT` or a window-size fallback. Ctrl-C and `SIGINT` exit 130. Quitting and size fallback exit 0. `gig --` also uses the roster and hint with exit 0. `gig who --all` requests the roster directly. See [role menu](/cli/menu.md).

```text
gig <role> or an alias starts one; gig preset use <name> changes the default; gig -h lists commands
```

On a terminal that meets the stream and `TERM` checks, a measured window that is too small adds `the menu needs a window of at least <W>x<H>; this one is <w>x<h>` to stderr before the hint. The same diagnostic applies when a resize leaves an open menu too small.

The root's supported flags are `-h`/`--help` and `-v`/`--version`. Other root flags such as `--preset` and `--json` are usage errors (exit 2). `gig -h`, `gig --help` and `gig help` display command help.

### Requirement: Role shorthand `gig <role>` and aliases
For a known role, shipped or registered, `gig <role>` SHALL run `gig start <role>` when the role is eligible for shorthand. For a word that is not a command and not a known role but is an effective [alias](/resolution/role-aliases.md), gig SHALL replace the word with the alias's role and then prepend `start`, so `gig quick` runs `gig start fast`. Before Cobra dispatches, gig prepends the registered start command's `Name()` to the entire argument list. The shorthand uses `start`'s flags, positional limit, passthrough, output and exit codes. The long and short override flags can appear before or after the role or alias. Both `gig review -c codex -- --resume` and `gig -c codex review -- --resume` start Codex for `review` with `--resume`, and `gig think -m opus -- --foo` runs `gig start session -m opus -- --foo`. Piped input goes directly to the interactive agent. Error reporting detects `--json` in the raw arguments. (tsr2)

`unknownCommand` first lets Cobra search for a subcommand with `root.Find`. The early search includes Cobra's default `help` and `completion` commands and resolves `__complete` and its alias `__completeNoDesc` using a temporary hidden command. When the search finds no subcommand, `unknownCommand` scans for the first positional token and stops at `--`. It skips flags and separate values of the exact tokens `--preset`, `--cli`, `--model`, `--effort`, `--approval`, `-p`, `-c`, `-m` and `-e`, even when the value looks like a role or flag. Attached spellings such as `-ccodex`, `-c=codex` and `--cli=codex` consume one token each. `rewriteRoleArgs` uses this scan to find the word. Command dispatch takes precedence over shorthand, a token in the [reserved command-name set](/resolution/role-registration.md#requirement-adding-and-removing) is ineligible for rewriting, and a known role wins over an alias of the same name.

The pre-dispatch check consults `config.Root()` and loads the registry with `roles.Load` only when `unknownCommand` returns a token outside the reserved set. It consults the alias file only when the token is not a known role. If `$HOME` is unset or empty, or `roles.d/` is absent or unreadable, the check recognizes the five shipped roles and the shipped aliases. With `$HOME` unset, `gig quick` still expands to `fast` and `gig review` reaches `start`, which reports its own exit 1 config error. On an ordinary launch, the early loads are silent and `start` reports registry loading warnings once during its own lookup; alias warnings never appear outside `gig alias`.

For `__complete` and `__completeNoDesc`, the scan sees only the words between the request command and the final word being completed. When it finds an eligible known role or effective alias, it inserts `start` immediately after the request command and replaces an alias with its role. `gig __complete review -c ""` and `gig __complete quick -c ""` complete `start`'s CLI override. `gig __complete rev` and `gig __complete review` complete the first word at the root. An unknown first word such as `sesion` followed by `-c` yields no candidates or gig diagnostics.

Completion follows the same command precedence. Cobra searches for a subcommand before gig scans the arguments. For example, with a preset named `models`, `gig --json -p models review` dispatches `models` and fails on `-p`. Completion on that line also dispatches `models` and offers no role. The rewrite installs Cobra's default `help` and `completion` commands before its search, so presets of those names are handled the same way.

### Requirement: `gig start [role] [-- args...]` and `gig run [role] [prompt] [-- args...]`
`gig start` and `gig run` SHALL launch the agent that a single-role `gig who` lookup would name. They accept the same optional `role` (default `session`), the overrides `--preset` (`-p`), `--cli` (`-c`), `--model` (`-m`), `--effort` (`-e`) in all the same spellings and `--approval`, and `--json`. `gig run` also accepts `--stream` (boolean) to emit structured schema-1 NDJSON events on stdout. They share preset and CLI selection, hook stage, model, effort and approval precedence, and warnings. `start` also accepts `--resume` and `--fork`; `run` does not.

`start` accepts at most one positional before `--`. `run` accepts at most two. One positional always names the role, so a prompt argument requires naming the role first. Excess positionals produce a usage error (exit 2) with `gig: accepts at most 1 arg(s) before --, received N` for `start` and the role shorthand, or `gig: accepts at most 2 arg(s) before --, received N` for `run`. A single positional that fails role validation, such as `gig run "do it"`, produces the invalid role name usage error.

Every argument after `--` goes to the agent verbatim after the resolved argument list, including `--json`. `--` with nothing after it is allowed. Cobra parses leading-`-` tokens as flags or the `--` delimiter, with a lone `-` accepted as a positional. Send other prompts beginning with `-` on stdin.

An unknown role that is an effective alias, or a near miss of a known role, produces the same exit 2 and message as `gig who`, with loading warnings printed first. Both commands return before preset selection, hook execution or agent preparation, and `run` returns before reading stdin.

gig runs the resolved argument list directly, never through a shell, finding `argv[0]` on the caller's `PATH` (a name containing `/` is checked as a path) and keeping the caller's working directory. A caller that launches from a non-interactive context and needs the user's rc exports runs gig under `$SHELL -i -c` itself. On every path that launches the agent gig writes nothing to stdout: warnings go to stderr as `warning: <text>` before launch.

The child's environment is the caller's environment plus each entry of the flattened definition's `env`: `NAME: "$OTHER"` sets `NAME=<value of OTHER>`, and a boolean toggle (`"0"`, `"1"`, `"true"`, `"false"`) sets `NAME=<toggle>`, overriding an existing `NAME`; gig adds nothing else. An `OTHER` that is unset or empty fails the launch with `CLI "<cli>" needs $<OTHER> (for <NAME>), which is not set` (the first in sorted `NAME` order), and no value is ever printed.

**`start`** builds `command.start` plus the extra arguments and replaces the gig process with the agent via `syscall.Exec`: the agent keeps gig's PID, stdin, stdout, stderr and working directory, and its exit code is the process's exit code. A failing `Exec` is exit 1 naming the OS error.

**`run`** starts `command.run` as a child in the caller's working directory and streams its stdout and stderr unmodified. The prompt comes from the second positional when present, or from stdin when omitted. The resolved definition's `prompt` mode controls delivery. Prompt arguments and flags appended for delivery follow the extra arguments from `--`.

| `prompt` | Agent argument list | Agent stdin with a prompt argument | Agent stdin with no prompt argument |
|---|---|---|---|
| `stdin` | `run… extra…` | The prompt bytes followed by EOF | gig's stdin, connected directly |
| `argument` | `run… extra… <prompt>` | `/dev/null` | `/dev/null` |
| `flag:<name>` | `run… extra… <name> <prompt>` | `/dev/null` | `/dev/null` |

A prompt argument is delivered as given, including trailing newlines, with no newline added. gig skips reading its own stdin in all three modes. A second positional of `""` is an empty prompt, which gives immediate EOF in `stdin` mode and one empty argument in `argument` and `flag:` modes. Without a prompt argument in `argument` or `flag:` mode, gig reads all of stdin, strips trailing `\n` and `\r\n` sequences and passes the rest as one argument, including an empty result.

In `stdin` mode gig writes a prompt argument through an in-memory pipe. The writer closes after delivery or when the agent exits, whichever comes first. gig returns the agent's exit status promptly even if another process still holds the read end open and the prompt is only partly read.

While the child runs, gig forwards `SIGINT`, `SIGTERM`, `SIGHUP` and `SIGQUIT` to it. After the bounded telemetry wait, gig exits with the child's exit code, or `128 + N` when signal `N` killed it (the convention is `proc.ExitStatus` in `src/internal/proc`, shared with the hook runner). The agent's own non-zero exit produces no `gig:` line or error envelope, even with `--json`.

Without a prompt argument, `run` prints `reading the prompt from stdin; end with Ctrl-D` followed by a newline on stderr when stdin passes the terminal check. It prints this bare line in all three prompt modes after the pre-launch checks pass and before reading stdin or starting the agent. The hint is independent of `--json`. The standard-library check in `src/internal/launch` accepts an `*os.File` with `os.ModeCharDevice` and excludes the null device with `os.SameFile` against `os.DevNull`. Pipes, regular files, other readers, and stat failures produce no hint.

Pre-launch checks in `launch.Prepare` run before the hint, stdin reads or prompt delivery. In order, they report a missing `run` command for `run` (`CLI "<cli>" cannot run headless (its definition has no run command)`), an unset `env` reference, or `argv[0]` missing from `PATH` (`CLI "<cli>" runs "<bin>", which is not on PATH; install it, or point ~/.config/gig/clis/<cli>.yaml at it`). These failures are exit 1 with a message on stderr.

Both commands call the toolkit's telemetry library after role resolution and successful launch preparation. It records the use in a local file and starts `shll telemetry flush` in the background; gig makes no network request. `start` waits at most 300 ms for the record before replacing gig. `run` records beside the child and waits at most 300 ms after the run returns. The library controls whether a use is due. See [Usage Telemetry](/cli/telemetry.md).

With `--json` before `--`, a gig failure before the agent starts (usage error, unknown preset or CLI, no headless form, binary not on `PATH`, unset env reference, no `$HOME`) prints the schema-1 error envelope on stdout as well as `gig: <message>` on stderr. A successful non-stream launch prints nothing from gig on stdout, `--json` or not. The definition side (`prompt`, `env`) is in [agent-cli-definitions](/resolution/agent-cli-definitions.md).

**`gig run --stream`** (`PrepareStream` / `StreamLaunch` in `src/internal/launch/stream.go`):
- Without `--stream`, `gig run` is byte-identical.
- With `--stream`, `PrepareStream` runs all pre-launch checks before emitting any NDJSON line (honoring `--json` error envelopes on failure):
  - When `def.Can.ACP` (`command.acp` non-empty) AND `exec.LookPath(command.acp[0])` succeeds (`exec.ErrDot` still fails cleanly), gig selects `transport: "acp"`, merges `def.Env` with `def.ACP.Env` (`ACP` env wins on key collision) via `launch.Env`, and appends `--` extra args to `command.acp`. After `startPing()`, `runACP` spawns `internal/acp`, initializes, opens a session in `cwd`, applies `ConfigureSession(model, effort, approval)`, emits `start` (`transport: "acp"`, `session_id`), streams `Prompt` events (`thought`, `text`, `tool_start`, `tool_end`, `usage`, `error`), sends `session/cancel` on forwarded signals (`128 + sig`, `stop_reason: "cancelled"`), and emits `done`.
  - Otherwise (no `acp.argv` or `acp.argv[0]` missing from `PATH`), gig falls back transparently to `Prepare(d, Run, extra, environ)` (`transport: "cli"`). After `startPing()`, `runCLI` shares `prepareChildPrompt` and `runAgent` from `exec_unix.go`, emitting `start` via `onStart` only after `cmd.Start()` succeeds (preventing orphan `start` lines on spawn errors), streaming stdout through `utf8StreamWriter` (which never splits multi-byte UTF-8 runes across `text` events and flushes any remainder on EOF), passing child stderr through to gig's stderr, and emitting `done` (`stop_reason: "end_turn"` on exit `0`, `"error"` otherwise) while exiting with the child's exit code.

#### Scenario: Extra arguments reach the agent
- **GIVEN** a `codex` on `PATH`
- **WHEN** `gig start worker --preset claude-codex-kimi -- --foo` runs
- **THEN** codex is started as `codex --dangerously-bypass-approvals-and-sandbox -m gpt-6.3-astra -c model_reasoning_effort=high --foo` with gig's PID and working directory

#### Scenario: Prompt in flag mode
- **GIVEN** a user definition whose `prompt` is `flag:-p`, whose agent prints `out` and exits 7
- **WHEN** `printf 'do it\n' | gig run fast --cli <that> -- --x` runs
- **THEN** the agent's arguments end `--x -p "do it"`, gig's stdout is `out`, and gig exits 7 with no `gig:` line

#### Scenario: Unset env reference
- **GIVEN** a definition with `env: { AGENT_KEY: "$SOURCE_KEY" }` and `SOURCE_KEY` unset
- **WHEN** `gig start --cli <that>` runs
- **THEN** exit 1, stderr names `SOURCE_KEY` and `AGENT_KEY`, and the agent never starts

### Requirement: `gig switch <source> [flags] [-- args...]`
`gig switch` SHALL move a live chat or exported snapshot to a target agent CLI, preset, model, effort or working directory (`src/cmd/gig/switch.go`). Registering `switch` on the root command automatically reserves `"switch"` in `reservedCommandNames(root)` against role registration and root shorthand expansion.

`gig switch` requires exactly one positional `<source>` before `--` (empty, missing or extra positionals are usage errors, exit 2); everything after `--` passes to the target agent verbatim. It classifies `<source>` as:

1. a stored export ID (`YYMMDD-xxxxxx`, `chats.ValidExportID`);
2. an external bundle directory or `.tar.gz` archive (when `os.Lstat(source)` succeeds, or when `source` contains no `:`);
3. a live chat reference `<cli>:<id>` (validated with `chats.ParseReference`, `chats.CheckToken`, `roles.ValidName`, `lookupCLI`, and `chats.CheckLocatorID`).

`switch` accepts target flags `-p`/`--preset`, `--role` (default `session`, validated via `roles.ValidName` and `checkKnownOrAliasRole`), `-c`/`--cli`, `-m`/`--model`, `-e`/`--effort`; transfer flags `--cwd <dir>` (default `os.Getwd()`, resolved absolute; explicit empty `--cwd=` is exit 2), `--mode auto|native|canonical|prompt` (default `auto`; validated via `chats.CheckImportMode`), `--summary <file|->` (explicit empty `--summary=` is exit 2) and `--redact`; and `--prepare` and `--json`. Passing `--summary` or `--redact` with a non-live source (export ID, bundle directory or `.tar.gz`) exits 2.

When neither `--preset` nor `--cli` is passed, the target CLI defaults to `<cli>` for a live reference, or to `manifest.Origin.CLI` (read via `chats.PeekSourceManifest`) when known in the loaded CLI definitions for an export, bundle directory or archive (falling back to normal role resolution otherwise). Context hooks, `gig.yaml` and `{dir}` resolve against `--cwd`.

Before calling `ExportChat` or `ImportChat` (Step A), `gig switch` validates flags, source classification/guards/exportability (`gemini` exits 1 naming the CLI), explicit `--cwd` directory existence (exit 1 when missing or non-directory), role validity, target preset/CLI resolution, `--mode` compatibility via `chats.PrevalidateImport` (including verifying `chat.resume` exists for `native`/`canonical` modes), target `env` references and target executable on `PATH` via `launch.Prepare`. Any Step A failure exits 1 or 2 with zero export or session writes.

After validation, `gig switch` exports live chats (`chats.ExportChat` with `--summary`/`--redact`), imports for the target CLI at `--cwd` (`chats.ImportChat`), and constructs the launch `argv` from `decision.Command.Start`:
- in `native` or `canonical` mode, appending `clis.ChatArgv(targetDef.Chat.Resume, newID)` followed by extra `--` arguments;
- in `prompt` mode, building `launch.RunArgv(decision.Command.Start, extra, targetDef.StartPrompt, prompt)` when `targetDef.StartPrompt != ""`, or appending `extra` only when `targetDef.StartPrompt == ""` (such as `kimi`).

With `--prepare`, `gig switch` prints warnings once to stderr, emits `render.SwitchPrepare` (text) or the schema-1 `SwitchResult` envelope (`--json`), and exits 0 without calling `exec` or recording usage telemetry. Without `--prepare`, it changes directory (`os.Chdir`) when `--cwd` differs from `os.Getwd()`, prints a stderr notice naming `transcript.md` and the prompt text when `mode == "prompt" && start_prompt == ""`, records launch telemetry via `startPing().wait()`, and replaces the process via `launch.Exec` with expanded child `env` (never emitting stdout before `exec`; `--json` shapes pre-exec failures only).

#### Scenario: Live Claude chat switched to Codex
- **GIVEN** a live Claude chat `claude:<id>` and `codex` on `PATH`
- **WHEN** `gig switch claude:<id> --preset codex --cwd /tmp/wt --prepare --json` runs
- **THEN** exit 0, `result.mode` is `"canonical"`, a fresh Codex session is created for `/tmp/wt` without mutating the source chat, `result.argv` preserves Codex's `-m` and `-c model_reasoning_effort=...` flags followed by `resume <new-uuid>`, and no process is exec'd or telemetry recorded

### Requirement: `gig who` single-role human output
In single-role mode without `--json`, `gig who` SHALL print aligned columns of field, value and source for `role`, `preset`, `cli`, `model`, `effort` and `prompt`, an `approval` line when `Decision.Approval` is non-empty, then a `chat` line when `--resume`/`--fork` named one, then a `start` line and a `run` line carrying the shell-quoted argument list. Columns are separated by three spaces.

Source labels: `role` is `shipped`, `registered` (a role a tool registered) or `unregistered`; `preset` is `--preset`, `hook <name>` or `hook <name> (<source>)` when a hook's answer won, `config`, `repo <path-to-gig.yaml>`, or `built-in` (the `claude` fallback when no source named a preset); `cli` is `--cli`, `preset <name>` (the selected preset's real name), or `cli default` when the fallback CLI applies; `model`, `effort` and `approval` are `--model`/`--effort`/`--approval`, `preset <name>` when the preset set them, `cli <name>`, or `cli default` when empty; `prompt` is `cli <name>`. An empty model or effort prints `-`. A CLI with no headless form prints the `run` line as `run      -        (CLI has no headless form)`. Warnings go to stderr as `warning: <text>` and never to stdout.

```
role       review        shipped
preset     claude        built-in
cli        codex         --cli
model      gpt-5.6-sol   cli codex
effort     xhigh         cli codex
prompt     stdin         cli codex
approval   bypass        cli codex
start      codex --dangerously-bypass-approvals-and-sandbox -m gpt-5.6-sol -c model_reasoning_effort=xhigh
run        codex exec --dangerously-bypass-approvals-and-sandbox -m gpt-5.6-sol -c model_reasoning_effort=xhigh
```

### Requirement: `gig clis`
`gig clis [--json] [--full]` SHALL list every definition, shipped and user after overrides, sorted by name. It takes no arguments. The human table has `NAME`, `SOURCE`, `INSTALLED` and `DESCRIPTION` columns, with `yes` or `no` under `INSTALLED`. The JSON list carries the boolean `installed` on every entry. Skipped-file warnings appear on stderr and in the JSON envelope. See [json-envelope](/cli/json-envelope.md).

`--full` is valid only with `--json`; without it the command exits 2 with a message containing `--full requires --json`. With both, `result` is an array in `gig clis` order whose entries are exactly the `gig clis show <name> --json` object (including `installed`), so one call carries every fact about every CLI. `gig clis --json` without `--full` keeps its existing row shape.

To determine `INSTALLED`, gig applies the launch's placeholder substitution and empty-argument drop rule to the flattened `start` and checks the first surviving argument. The values come from the definition's `session` model and effort, the literal role `session`, and the working directory's basename for `{dir}`. Gig loads only CLI definitions for this check. It reads the working directory only when `{dir}` affects the surviving executable. If that read fails, the affected definition reports `no` and the list still succeeds. `launch.Find` checks an explicit path when the argument contains `/` and otherwise searches the caller's `PATH`, rejecting a working-directory match reported as `exec.ErrDot`. An empty command also reports `no`. See [agent-cli-definitions](/resolution/agent-cli-definitions.md#requirement-empty-placeholder-drop).

### Requirement: `gig clis show <name>`
`gig clis show <name> [--json]` SHALL show one definition flattened through `extends`, with placeholders left unsubstituted. Human form is a first line `# <name> (shipped)` or `# <name> (user: <path>)` followed by the definition as YAML. JSON `result` is `{name, source, path?, description, extends?, meta?, home?, instructions?, commands?, start, run?, approval?, prompt, roles, can, env, skill_prefix, discover?, process?, skills?, screen?, chat?, events?, mcp?, acp?, auth?, install?, quota?, start_prompt?, verified?, installed}`; each optional key is omitted when the flattened definition has none, `discover` is `{reader}` or `{argv}`, `chat` is the chat facts, and `installed` uses the same lookup as `gig clis`. Human form prints the new keys as their YAML blocks. Exactly one argument is required. See [agent-cli-definitions](/resolution/agent-cli-definitions.md).

### Requirement: `gig clis install <cli>` and `gig clis upgrade <cli>`
`gig clis install <cli>` and `gig clis upgrade <cli>` SHALL resolve and run a CLI's (or, with `--acp`, its separate ACP adapter's) declared package-manager command via `src/internal/install` (`clisManageCmd` in `src/cmd/gig/clis.go`). Both accept `--method <mgr>`, `--acp`, `--dry-run`, and `--json`, require exactly one positional `<cli>` (`usageArgs(cobra.ExactArgs(1))`), and never record usage telemetry (Constitution § Usage Telemetry).

- With `--dry-run`, no subprocess executes; human mode prints `render.CLIInstallDryRun(res)` (shell-quoted `argv`) and `--json` prints the schema-1 envelope with `dry_run: true` and `exit_code` omitted.
- Without `--dry-run`, `install.Execute` runs `argv` directly with no shell and `proc.Isolate`: human mode streams stdout and stderr directly; `--json` routes subprocess stdout and stderr to `cmd.ErrOrStderr()`, writes the schema-1 envelope (`dry_run: false`, `exit_code: <n>`) to stdout, and propagates any non-zero subprocess exit code via `*exitCodeError`.
- Definition load warnings are printed to stderr in human mode and carried in the JSON envelope's `warnings` array in `--json` mode.

#### Scenario: Live upgrade with `--json` and non-zero exit code
- **GIVEN** fake `brew` on `PATH` that prints to stdout and stderr and exits `7`
- **WHEN** `gig clis upgrade codex --json` runs
- **THEN** stdout contains only the schema-1 JSON envelope with `dry_run: false` and `exit_code: 7`, subprocess output appears on stderr, and `gig` exits `7`

### Requirement: `gig auth status [cli]`
`gig auth status [cli] [--json]` SHALL report non-secret authentication readiness for agent CLIs (`src/cmd/gig/auth.go`), calling `src/internal/auth` and never running on `who`, `start`, or `run` (Constitution III). The parent `gig auth` group carries a hidden `--json` flag so unknown subcommands emit the error envelope when `--json` is passed.

- Without an argument, checks every known CLI in `defs.List()` order (including uninstalled CLIs as `not_installed`).
- With `<cli>`, looks up via `defs.Lookup(cli)` (exit 1 on unknown CLI including `""`, with `suggest.Nearest` hint) and returns a 1-element result.
- Human output (`render.AuthStatus`) prints an aligned table with columns `CLI`, `INSTALLED`, `STATUS`, `METHOD`, `LOGIN` (`yes`/`no`, `-` for empty `METHOD` or `LOGIN`, shell-quoted `LOGIN`).
- `--json` emits `{schema: 1, result: [{cli, installed, status, method?, login?}], warnings: [...]}` omitting top-level `sources`.
- Exit codes: `0` on success (even when CLIs are `unauthenticated` or `not_installed`), `1` on unknown CLI or missing `$HOME`, `2` on usage error. The positional argument completes CLI names (`completeCLIs`).

### Requirement: `gig quota [cli]`
`gig quota [cli] [--json]` SHALL report strictly local, non-secret quota and rate-limit snapshots for agent CLIs (`src/cmd/gig/quota.go`), calling `src/internal/quota` and never running on `who`, `start`, or `run` (Constitution III) and never recording usage telemetry.

- Without an argument, checks every known CLI in `defs.List()` order.
- With `<cli>`, looks up via `defs.Lookup(cli)` (exit 1 on unknown CLI with `suggest.Nearest` hint) and returns a 1-element result.
- Human output (`render.Quota`) prints an aligned table with columns `CLI`, `AVAILABLE` (`yes`/`no`), `WINDOWS` (comma-joined `<name> <pct>% (<window>)`, e.g. `primary 12.5% (7d), secondary 4.0% (5h)`, or `-` when empty), `RESET` (`reset_at` or `-`), and `NOTE` (escaped `note` or `-`).
- `--json` emits `{schema: 1, result: [{cli, available, windows, reset_at?, note?}], warnings: [...]}` omitting top-level `sources`.
- Exit codes: `0` on success (even when `available` is `false`), `1` on unknown CLI or missing `$HOME`, `2` on usage error. The positional argument completes CLI names (`completeCLIs`), and `quota` is a reserved root command name.

### Requirement: `gig chat`
`gig chat` is a group with five command surfaces (`path`, `ls`, `stats`, `export`, `import`). Bare `gig chat` prints help (exit 0) distinguishing passive commands from explicit portability commands (Principle X). Every command takes `--json` and layered help (summary, Long, exit codes, Examples).

**`gig chat path <cli>:<id>`** prints one chat's path. Checks run in this order: (1) the reference's shape — colon, non-empty sides, CLI-name syntax, the hard id floor — a usage error (exit 2) before any filesystem access; (2) gig's configuration — exit 1 when `$HOME` is unusable; (3) after the definitions load, an unknown CLI or an id failing the definition's `chat.id` or the reader's guard — exit 2, before any chat store is touched; (4) a CLI without `chat.locate` — exit 1. Not found is exit 1. Without `--json` it prints the path; with `--json`, `result` is `{chat, cli, id, path, kind}` and `kind` is `file` or `export`. The argument completes `<cli>:` prefixes from CLIs with a chat locator.

**`gig chat ls [--cli C] [--cwd DIR] [--limit N] [--json]`** lists chats newest first by file modification time across every listable CLI.

- `--limit` defaults to 20; a value below 1 is a usage error. When rows were cut, the human output ends with a line saying so and the JSON carries a warning.
- An explicitly supplied empty `--cwd=` or `--cli=` is a usage error, never a silent "no filter".
- `--cwd DIR` is made absolute; only rows whose recorded `cwd` equals it are returned, and rows with `cwd: null` are excluded.
- An export-only CLI (OpenCode) is skipped with a warning only when it is installed on `PATH` or named with `--cli`. A CLI with no chat locator is skipped silently unless named, and naming it is exit 1.
- A missing root is zero rows, not an error; an unreadable file is skipped; the command exits 0 with zero rows.
- Human output is a `CHAT MODIFIED LIVE CWD PATH` table, `-` for an unknown cwd or live state; `--cli` completes CLI names.

Dedupe by chat reference and the per-CLI readers are in [chats](/resolution/chats.md).

**`gig chat stats <cli>:<id> [--json]`** reports the context window the chat's latest turn occupied plus cumulative session totals across all turns. It shares `chat path`'s reference checks and order (one function, `resolveChatReference`), then locates the chat and streams up to `128 MiB` line-by-line (falling back to a `2 MiB` tail without `session` for larger files), decoding only token, model, effort, cost and timing fields.

- Exit 0 when a valid current-window measurement was found; exit 1 when the chat is not found, the CLI has no chat locator, or the chat has no current measurement (no assistant turn yet, or a compaction, rollback or model change after the last one), with a stderr message and nothing on stdout; exit 2 for a malformed reference, unknown CLI or an id failing the floor or the CLI's grammar.
- Without `--json` it prints line 1 unchanged: `<chat>  <used>[/<capacity> (<pct>%)]  [out=<n>]  [model=<m>]  [effort=<e>]  [tps=<tps>]  <observed_at>`. The `/capacity (%)` part, `out=`, `model=`, `effort=` and `tps=` appear only when known; the percentage is one decimal; `tps` prints without trailing zeros. When cumulative `Session != nil`, it appends a second summary line `session  turns=<N>  in=<N>  out=<N>[  cache_read=<N>][  cache_write=<N>][  duration=<fmt>][  cost=$<fmt>]`, omitting zero cache counts and nil duration/cost (`duration` `<1s` formats as `<N>ms`, else whole-second `time.Duration`; `cost` formats as `$%.4f` for `0 < cost < 0.01`, else `$%.2f`). Cells from a transcript are escaped like other table cells.
- The command passes the models package's `ContextWindowFor` to `chats.ReadStats` as the capacity resolver. The argument completes `<cli>:` prefixes like `chat path`.
- Extraction and offline pricing rules per CLI are in [chats](/resolution/chats.md#requirement-chat-statistics).

**`gig chat export <cli>:<id> [--summary <file|->] [--no-native] [--redact] [--out <file.tar.gz>] [--json]`** exports one chat into a private immutable snapshot bundle under `<state>/gig/exports/<YYMMDD-xxxxxx>/` and optionally writes a `.tar.gz` archive. It shares `resolveChatReference` (printing loading warnings to stderr once while preserving them in `--json`), rejects empty `--summary=` or `--out=` flags (exit 2) and non-exportable CLIs like `gemini` (exit 1), and prints `<id>  <path>` (plus `(<archive>)` when `--out` is set) in human mode.

`gig chat export` groups four subcommands:

| Subcommand | Does | Exit codes |
|---|---|---|
| `export ls [--limit N] [--json]` | List stored snapshots newest first (`ID ORIGIN TURNS NATIVE SUMMARY REDACTED EXPORTED PATH`); leaves `<state>/gig/exports/` uncreated when absent | 0; 1 state error; 2 `--limit < 1` |
| `export show <id> [--json]` | Show manifest metadata and bundle file paths without printing conversation text | 0; 1 missing; 2 bad id |
| `export rm <id> [--json]` | Validate `<id>` and delete `<state>/gig/exports/<id>/` | 0; 1 missing; 2 bad id |
| `export render <id> [--format md] [--out <file>] [--json]` | Render Markdown to stdout or atomically (`0600`) to `--out` | 0; 1 missing; 2 bad id/format/empty `--out` |

**`gig chat import <id-or-path> --cli <target> [--cwd <dir>] [--mode auto|native|canonical|prompt] [--json]`** restores or converts a snapshot (by export ID, bundle directory, or `.tar.gz` archive) for `--cli`. `--cli` is required (usage error exit 2 with near-miss suggestion on unknown CLI), `--cwd` defaults to `os.Getwd()` resolved absolute (explicit empty `--cwd=` is exit 2), and `--mode` defaults to `auto`. Same-CLI `native` and cross-CLI `canonical` modes (`claude`, `codex`, `pi`, `copilot`) mint a fresh UUIDv4, write atomically without overwriting, record `.lineage.jsonl`, and print `<cli>:<new-id>  (<mode>)  <path>`; `prompt` mode (or CLIs without `chat.import`) materializes `transcript.md` and prints the prompt string. Missing/corrupt archives, digest collisions, and unsupported `--mode native`/`canonical` requests exit 1.

#### Scenario: A pi chat with effort and family capacity
- **GIVEN** a pi chat whose latest turn used 87379 tokens and 758 output tokens in `google-vertex/gemini-4-argon` at `thinkingLevel` `high`
- **WHEN** `gig chat stats pi:<id>` runs
- **THEN** it prints `pi:<id>  87379/1000000 (8.7%)  out=758  model=google-vertex/gemini-4-argon  effort=high  <timestamp>` and exits 0

#### Scenario: Listing one directory
- **GIVEN** synthetic Claude chats started in two directories
- **WHEN** `gig chat ls --cwd . --json` runs
- **THEN** only the chats recorded in the current directory are returned

### Requirement: `gig hooks` (alias `gig events`)
`gig hooks` (with hidden Cobra alias `events`) is a group with six visible subcommands (`ls`, `install`, `rm`, `status`, `subscribe`, `unsubscribe`) and the hidden internal `emit` entrypoint. Bare `gig hooks` prints help. Every visible subcommand accepts `--json`; the installers, relay, subscriber store, normalization/PID walk, observer contract and status semantics are in [lifecycle-events](/resolution/lifecycle-events.md), and the result shapes in [json-envelope](/cli/json-envelope.md). `install` and `rm` take `--cli` (repeatable, completing CLI names) and `--dry-run`, and never print a config file — only gig's own entries or block.

| Command | Does | Exit codes |
|---|---|---|
| `gig hooks ls [cli]` | Without a name, list installed CLIs with `events` in `gig clis` order; with a name, that CLI whether or not installed (a CLI without `events` is an `installer: null` row; an unknown name is exit 1 with a near-miss suggestion). Human columns are `CLI INSTALLER PATH MOMENTS TOOLS DETAIL`. | 0; 1 unknown CLI or no `$HOME`; 2 |
| `gig hooks install [--cli C]… [--adopt <tool>]… [--dry-run] [--json]` | Bare form installs `gig`'s own relay (`gig-events:gig`, invoking `[ResolveGigBinary(), "hooks", "emit", "--cli", "{cli}", "--moment", "{moment}"]`) recorded in `events.d/gig.yaml`. Repeatable `--adopt <tool>` (rejecting `gig`) removes legacy `gig-events:<tool>` marks, transfers Codex `config_flag` ownership to `events.d/gig.yaml` without toggling `config.toml`, cleans up non-targeted CLIs when `--cli` is absent, and deletes `events.d/<tool>.yaml` unless `--cli` or `--dry-run` is set. Legacy `--by <tool> -- <argv…>` continues working (rejecting `--by gig` and `--adopt`). Targets are installed CLIs with `events`, or named CLIs (`--cli`). Each CLI is independent. | 0; 1; 2 |
| `gig hooks subscribe --by <tool> [--moments m1,m2] [--cli C]… [--json] -- <argv…>` | Register a subscriber in `~/.config/gig/subscribers.d/<tool>.yaml` without creating or modifying any agent CLI config. Rejects `--by gig`, invalid tool names, invalid/empty moments, missing `--`/empty `argv`, and control characters (exit 2), and unknown `--cli` (exit 1 with suggestion). Prints a stderr hint and sets `"hooks_installed": false` when `events.d/gig.yaml` is absent. | 0; 1; 2 |
| `gig hooks unsubscribe --by <tool> [--json]` | Delete `subscribers.d/<tool>.yaml` without modifying agent CLI configs; exit 1 if not subscribed, exit 2 for missing/invalid `--by` or `--by gig`. | 0; 1; 2 |
| `gig hooks rm [--by <tool>] [--cli C]… [--dry-run] [--json]` | Remove only `--by`'s marked entries (defaulting to `"gig"` when `--by` is omitted); not gated on the CLI being installed. Without `--cli` visits every CLI with `events` and deletes the record; with `--cli` the record stays. A whole owned file is deleted and its empty parent pruned; an unowned file at gig's name is left untouched. | 0; 1; 2 |
| `gig hooks status [--json]` | Report CLI hook rows (`clis`, per `(cli, tool)` `present`, `current`, `runnable`, `detail`) AND subscriber rows (`subscribers`, `{tool, argv, moments, clis, runnable, detail}`). Human mode renders `CLI TOOL STATE PATH DETAIL` plus a `Subscribers` table (`TOOL STATE MOMENTS CLIS ARGV DETAIL`) when subscribers exist. Reading is fail-open. | 0 all current & runnable; 1 stale/dangling on an installed CLI or non-runnable subscriber; 2 |
| `gig hooks emit --cli <cli> --moment <moment>` | Hidden internal relay entrypoint: never fails (ignores unknown flags and flag errors, silent stdout/stderr, zero telemetry), honors `GIG_HOOKS_DISABLED` and CLI `disable_env`, short-circuits with zero stdin/`/proc` work when no subscriber matches, caps stdin at 1 MiB, normalizes schema-1 JSON with 6-ancestor `def.Process` PID walk, and fans out concurrently with 5 s isolated subprocesses. | 0 always |

Install text mode prints per CLI `<cli>: wrote <path> (<n> entries)`, `unchanged` or `would write` with the planned entries under `--dry-run`; notes go to stderr. Removal text mode prints `removed <n> entries from <path>` and stays quiet for `absent`. `--cli` completion offers CLI names and `--moments` offers `clis.Moments`; an events path containing `..` (or a symlink target that does) is refused by `install`/`rm` and reported by `ls`/`status` as a detail row.

### Requirement: `gig mcp`
`gig mcp` is a group with four subcommands (`ls`, `status`, `install`, `rm`). Bare `gig mcp` prints help. Every subcommand accepts `--json`, omitting top-level `sources`; the installers, `_gig_owner` marks, secret redaction and status semantics are in [mcp](/resolution/mcp.md), and the result shapes in [json-envelope](/cli/json-envelope.md).

| Command | Does | Exit codes |
|---|---|---|
| `gig mcp ls [cli]` | Without a name, list installed CLIs with `mcp` in `gig clis` order; with a name, that CLI whether or not installed (a CLI without `mcp` gets `installer: null`; an unknown name is exit 1 with a near-miss suggestion). Emits `env_keys` and `header_keys` only and strips URL userinfo (Constitution VII). Human columns: `CLI INSTALLER PATH SERVERS DETAIL`. | 0; 1 unknown CLI or no `$HOME`; 2 |
| `gig mcp install --by <tool> <name> [--cli C]… [--dry-run] [--env KEY=$REF]… [--json] (-- <argv…> \| --url <url>)` | Validate `--by`, `<name>`, stdio-vs-`--url`, and `--env` (`$NAME` ref or boolean toggle `0`/`1`/`true`/`false`, stdio only) before touching files (exit 2, never echoing rejected secrets). Writes `_gig_owner`-marked entries; refuses user-owned or other-tool collisions without modifying files (exit 1); records in `mcp.d/<tool>.yaml` unless `--dry-run`. | 0; 1; 2 |
| `gig mcp rm --by <tool> [<name>] [--cli C]… [--dry-run] [--json]` | Remove only entries carrying `_gig_owner == <tool>` (not gated on `PATH`), leaving user and other-tool servers untouched (`absent` when `<name>` is not owned by `<tool>`). Without `--cli`, removes `<name>` from `mcp.d/<tool>.yaml` (deleting when empty, or deleting the whole file when `<name>` is omitted); with `--cli`, leaves the record intact. | 0; 1; 2 |
| `gig mcp status [--json]` | Report per `(cli, tool, server)` state (`current`, `stale`, `dangling`, `missing`) from `mcp.d/` and on-disk configs. Human columns: `CLI TOOL SERVER STATE PATH DETAIL`. Reading is fail-open. | 0 all current; 1 stale/dangling/unreadable on an installed CLI; 2 |

### Requirement: `gig skills dirs [cli]`
`gig skills dirs [cli] [--json]` SHALL list where agent CLIs load skills from, without probing or creating any directory. It is read-only; copying skills is the caller's job.

- With no argument it lists every definition that is **installed** (the same lookup as `gig clis`) and carries `skills`, in `gig clis` order.
- With a CLI name it lists that CLI whether or not it is installed. An unknown name is exit 1 with the existing `unknown CLI "<name>" (known: …)` message, and a near miss appends `; did you mean "<name>"?`. An explicitly supplied empty name is the lookup of an unknown CLI, not the no-argument form.
- More than one positional is a usage error (exit 2).
- Human output is a `CLI   SCOPE   DIR` table with user rows (expanded, absolute) before project rows (verbatim, relative to a repository root). DIR cells escape control characters like the other tables.
- `--json` `result` is an array of `{cli, dirs, project}`, with both arrays always present; `dirs` is expanded to absolute paths and `project` is verbatim.
- Path expansion happens at call time: `~` uses `$HOME`, and `${NAME:-default}` uses `$NAME` when it is set, non-empty and absolute, otherwise the default. A relative override falls back to the default. A `$HOME` that is unset, empty or relative is exit 1, so every successful user path is absolute.
- Exit codes are 0 success, 1 unknown CLI or unusable `$HOME`, 2 usage. The positional completes CLI names, and `skills` is a reserved root command name.

#### Scenario: Installed CLIs only
- **GIVEN** a temp HOME with fake `claude` and `codex` on PATH, nothing else
- **WHEN** `gig skills dirs --json` runs
- **THEN** `result` has exactly two rows, claude then codex, with `$HOME`-expanded `dirs`

#### Scenario: Unknown CLI
- **GIVEN** `gig skills dirs nosuch`
- **WHEN** it runs
- **THEN** exit 1 with the unknown-CLI message and any near-miss suggestion

### Requirement: `gig doctor [--json]`

`gig doctor` SHALL report local setup checks and how the `session` preset was selected. It takes no positional arguments. Gig performs read-only checks of the configuration and state directories, runs each installed CLI's version command but never starts an agent session, and leaves the model cache contents untouched. It runs the normal context hooks for the roster. Gig itself writes no configuration or state files, performs no model discovery and makes no network calls.

#### Checks

The report lists checks in the following order. The roster comprises every known role resolved in registry order from the current directory through the same lookup as `gig who --all` with no flags. Only successfully resolved roles count toward CLI usage.

| Human name | JSON `name` | Status rule |
|---|---|---|
| `config root` | `config-root` | `ok` for a readable, searchable `$HOME/.config/gig` directory or an absent path. `fail` if `$HOME` is unset or empty, or the path is inaccessible, is a dangling link or is something other than a directory. |
| `working directory` | `working-directory` | Emitted only when the working directory cannot be read. `fail` with the read error. |
| `cli <name>` | `cli:<name>` | One per definition in `gig clis` order. `ok` with the executable paths when lookup succeeds. An unused CLI uses the listing's definition-based check and reports `warn` on failure. For a used CLI, every distinct executable from its roles' resolved `start` commands must be found. Any miss gives `fail` with the lookup error and the roles that use that executable. When `hasInstallMethods(def)` is true, missing rows (`warn` or `fail`) append `; run gig clis install <cli>`. |
| `env <cli>` | `env:<cli>` | One per definition with `$NAME` `env` references, in CLI order (boolean toggle literals are ignored and produce no row on their own). `ok` when every referenced variable is nonempty. Unset or empty variables give `fail` for a used CLI and `warn` for an unused one. Details show sorted, distinct `$NAME` references and never their values. |
| `version <cli>` | `version:<cli>` | One per definition that is installed and carries `verified`, in CLI order, after the `env:` rows and before the `files:` rows. `ok` when the installed version is no newer than `verified`, detail `<inst> (verified <ver>)` (appending `; run gig clis upgrade <cli>` when `installed < verified` and `hasUpgradeMethods(def)` is true); `warn` when newer, detail `<inst>, newer than the verified <ver>`; `warn` when the version cannot be read, naming the command and the reason. Never `fail`. |
| `hooks <cli>` | `hooks:<cli>` | One per installed CLI that holds marked lifecycle entries, in CLI order, after the `version:` rows and before `hook-sub:` / `mcp:` rows. Computed from the same code as `gig hooks status`, file reads only (no exec). `ok` when every entry is current, detail `hexokit current` (the tools listed); `warn` when stale or dangling, detail naming the tool and appending `; run gig hooks status`. Never `fail`; an installed CLI with no entries produces no row. |
| `hook-sub <tool>` | `hook-sub:<tool>` | One per subscriber in `subscribers.d/`, in tool order, immediately after `hooks:<cli>`. `ok` (`runnable (<argv[0]>)`) when `sub.Runnable` is true and `gig` relay hooks are installed (`events.d/gig.yaml` present); `warn` (never `fail`) when `argv[0]` is not runnable (`; run gig hooks status`) and/or `gig` relay hooks are not installed (`gig relay hooks not installed; run gig hooks install`), joined with `; ` when both apply. |
| `mcp <cli>` | `mcp:<cli>` | One per installed CLI that holds marked MCP server entries, in CLI order, after `hooks:<cli>` and before `auth:<cli>`. Computed from `mcp.Status` (read-only + `LookPath`, no agent exec). `ok` when all marked entries are current (`<tool>/<server> current`); `warn` (never `fail`) when any entry is stale, dangling, or unreadable, appending `; run gig mcp status`. Omitted when no marked entries exist. |
| `auth <cli>` | `auth:<cli>` | One per distinct CLI used by the resolved active roster (`len(used[def.Name]) > 0`) that is installed and declares `auth.check`, in CLI order, after `mcp:<cli>` and before `files:`. `ok` with detail `ready (<method>)` when ready; `warn` (never `fail`) with detail `not signed in; run <login>` (or `not signed in` when `login` is unset) when `unauthenticated`. Omitted for unused, uninstalled, or unconfigured CLIs and when the working directory cannot be read. |
| `clis/`, `presets/`, `roles.d/`, `context.d/` | `files:clis`, `files:presets`, `files:roles.d`, `files:context.d` | `ok` with `all read` for an absent directory or a load without warnings. `warn` for each loader warning, using its text. An unreadable directory or dangling link gives `warn` with the directory read error. These rows cover user files. |
| `hooks.d/` *(conditional)* | `files:hooks.d` | Emitted only when legacy `~/.config/gig/hooks.d/` holds loaded entries, loader warnings, or a non-absent directory error. Non-fatal `warn` listing legacy names with a `gig context add` migration hint, each `hooks.d/` warning, or the directory error. Omitted when `hooks.d/` is absent or empty with no errors. |
| `config.yaml` | `config.yaml` | `ok` when it names a usable preset or names none, including an absent file. `warn` for loader warnings, a dangling link or a named but undefined or unusable preset. |
| `gig.yaml` | `gig.yaml` | `ok` when the nearest file names a usable preset or names none, or when no file is found and there are no path warnings. `warn` for a named but undefined or unusable preset, repository loader warnings, or skipped candidate paths that cannot be accessed, are dangling links or are non-regular files. |
| `hook <name>` | `hook:<name>` | One per registered hook, in name order. `ok` with the path when `exec.LookPath` finds its `argv[0]`, `warn` with the lookup failure otherwise. This check only tests the executable. |
| `model cache` | `model-cache` | `ok` for a writable, searchable model cache directory or an absent path. A dangling link, non-directory or access error gives `warn`. The probe checks directory metadata and permissions and creates no files. The path is `$XDG_STATE_HOME/gig/models` for an absolute `$XDG_STATE_HOME`, otherwise `~/.local/state/gig/models`. |
| `role <name>` | `role:<name>` | One `fail` per role that fails to resolve, with its resolution error, in registry order. The rest of the report still prints. |

Doctor captures path diagnostics immediately after loading and before any context hook runs. This covers the config root, loader paths, hook executables, agent executables and the model cache directory. Doctor checks skipped `gig.yaml` candidates in lookup order before the selected file, using the same search boundary as the loader. It preserves the nearest regular file's preset selection when reporting skipped candidates. The extra path probes live in doctor and ordinary lookups keep their existing filesystem calls. (nmel)

Version probes are captured with those path checks, before roster hooks. Each runs `process.version` (default `[binary, --version]`, or the install-check start's first argument when the definition has no `process`) directly, with no shell and stdin `/dev/null`, in its own process group under a 2 s budget; all probes run concurrently, so doctor's added wait stays about 2 s. Each stream keeps at most 64 KiB, and a chatty command cannot grow gig's memory.

The parser reads the first version token (`[0-9]+(\.[0-9]+)+`) from the first non-empty stdout line, falling back to stderr only when stdout has no non-empty line and was not truncated. A line is *complete* when it ends in a newline within the kept bytes, or when the stream was not truncated. A token on an incomplete first line counts only when the kept bytes show where it ends: the next byte must be present and must be neither a digit nor a `.` unless that `.` is followed by a non-digit, and a trailing `.` does not count. When truncation leaves the first non-empty line unknown (only whitespace kept) or its token unreliable, the check warns naming the 64 KiB cap and does not consult stderr. A complete first line with no token warns that no version was read, also without a stderr fallback. The comparison is numeric per dot-separated segment with missing segments counting as 0.

An unset or empty `$HOME` produces only the `config root` failure and summary. If `$HOME` is available and the working directory cannot be read, doctor adds `working directory` after `config root` and still reports the definition-based CLI checks, user directories, `config.yaml`, hook executable checks and model cache check. A definition whose executable needs `{dir}` gives a `warn` with the directory read error. The command skips roster resolution, hook execution, `env` checks, `gig.yaml` and `role <name>` checks in this case. Both degraded reports omit `Here` and exit 1.

#### Human output and exit status

The report goes to stdout. It has one line per check with no header, in three aligned columns for `OK`/`WARN`/`FAIL`, the display name and the detail. The shared column renderer separates columns by three spaces and escapes control characters in details. The summary is `N checks: X ok, Y warn, Z fail`, followed, when available, by a blank line and `Here`. Check warnings appear in the report and stderr is empty for a completed report.

Doctor exits 0 when no check fails, 1 when any check fails and 2 for a usage error. Both human and JSON forms carry the full report at exit 1 when a check fails. The JSON form and usage errors follow [json-envelope](/cli/json-envelope.md#requirement-gig-doctor-result).

#### Here

`Here` shows the preset selection from the roster's `session` lookup, even if its CLI then fails to resolve. It lists registered hooks in run order, then `config.yaml`, `gig.yaml` and `built-in`. A `*` in the first column marks the winning source. Lower-priority config and repository sources still show their outcomes. A hook is labelled `hook <name>` or `hook <name> (<source text>)` when its answer supplies source text. The section uses the records from the normal roster lookup and starts no extra hooks. See [context-hooks](/resolution/context-hooks.md#requirement-per-hook-records).

| Source | Outcome text |
|---|---|
| Hook | `named "x"`, `named "x" (not defined)`, `nothing to say`, `failed: <reason>`, `timed out` or `not asked` when an earlier hook won |
| `config.yaml` | `named "x"`, `named "x" (not defined)` or `names no preset` |
| `gig.yaml` | `named "x"`, `named "x" (not defined)`, `names no preset` or `none found` |
| `built-in` | `named "claude"` |

Hook failure reasons include `could not start: <error>`, `exited with status N`, `printed invalid output`, `answered an invalid preset name` and `answered both preset and builtin`.

### Requirement: `gig models [cli]`
`gig models [cli] [--json] [--cached | --refresh]` SHALL report the models each agent CLI offers and the efforts each accepts. With no argument it covers every definition, shipped and user, sorted by name (the `gig clis` order). With `<cli>` it covers only that CLI. The human form is a per-CLI summary with no argument and a per-model table with `<cli>`. `--json` carries every model in both forms.

`--refresh` skips the freshness check and runs discovery for the requested CLIs that configure it. `--cached` reads only the model cache and definitions, and counts every requested CLI as answered. Enabling both flags is an exit 2 usage error before CLI lookup. Stderr reports `gig: --cached cannot be combined with --refresh`. See [model-discovery](/resolution/model-discovery.md) for cache selection and merge rules.

The command exits 0 when any requested CLI answers, including every valid request under `--cached`. Failure to load definitions, an unknown CLI, or no CLI answering gives exit 1. An unknown CLI uses the diagnostic from `gig who --cli`. If none answers, the error names each CLI and its failure as `no CLI answered: <cli>: <err>[; …]`. An extra positional argument or bad flag gives exit 2. With `--json` a failure also prints the error envelope on stdout. The shipped `agy` has no discovery and answers from its definition, so it satisfies the answer rule for a bare `gig models` with shipped definitions.

Definition-load and per-CLI warnings go to stderr as `warning: <text>` and into a success envelope's `warnings`. A cache read failure warns in either mode. A stale entry served under `--cached` carries no age warning. When none answered, all warnings are printed on stderr before the error.

**Human output with no argument** is a summary: aligned columns under the header row `CLI`, `MODELS`, `DEFAULT`, `SOURCE`, exactly one row per requested CLI in order. `MODELS` is the number of entries in that CLI's `models` array in the `--json` answer, the rows `gig models <cli>` prints. `DEFAULT` is the `id` of the entry whose `default` is true, `-` when none is. `SOURCE` is the answer's `from` value. Every requested CLI has a row: one with no models shows `0` and `-`, and one whose discovery failed counts what is shown for it under `definition` or `stale-cache`. Line breaks and control characters in `DEFAULT` are escaped as the roster escapes its cells, so a CLI never spans two lines.

After the summary the command prints one line on stderr, `gig models <cli> lists a CLI's models`, after any `warning:` lines. The hint prints only with the summary and exit 0. It does not print with `--json`, with `<cli>` or on a failure, and it does not depend on whether a stream is a terminal. When no CLI answered there is no summary and no hint.

**Human output with `<cli>`** has aligned columns under the header row `CLI`, `MODEL`, `LABEL`, `EFFORTS`, `SOURCE`, `DEFAULT`. It has one row per model, with comma-joined `EFFORTS` (`-` when none) and `*` under `DEFAULT` on the model the CLI itself defaults to. This form adds no hint to stderr.

**JSON** `result` is an array, one entry per CLI, with no `sources` ([json-envelope](/cli/json-envelope.md)).

#### Scenario: The summary
- **GIVEN** the shipped set, a `codex` that lists one model, an `agy` whose `models` output folds into three rows, no `~/.kimi-code/config.toml`, and a user CLI `x` whose discovery returns `m1` (default) and `m2` and whose definition names one more model
- **WHEN** `gig models` runs twice
- **THEN** stdout is the header and the rows `agy`, `claude`, `codex`, `kimi`, `x`; `x` reads `3`, `m1`, `discovered` the first time and `cache` the second; `agy` reads `3`, `-`, `discovered` the first time and `cache` the second; `kimi` reads `0`, `-`
- **AND** stderr is exactly the hint line

#### Scenario: A failed CLI in the summary
- **GIVEN** user CLI `a` whose discovery exits 1, no cache entry, and other CLIs that answer
- **WHEN** `gig models` runs
- **THEN** exit 0, the `a` row reads `1`, `-`, `definition`, and stderr carries `a`'s warning and then the hint as its last line

#### Scenario: A CLI without discovery
- **GIVEN** a user definition `plain` with no `discover` key and `roles.worker.model: zz-model`
- **WHEN** `gig models plain --json` runs
- **THEN** exit 0, one entry with `discovery: "none"` and `from: "definition"`, `plain`'s definition models, and no warnings

#### Scenario: Nothing answered
- **GIVEN** user CLI `a` whose discovery exits 1 and no cache entry
- **WHEN** `gig models a --json` runs
- **THEN** exit 1, stderr names `a` and the error, and stdout is the error envelope; `gig models --json` with other CLIs answering exits 0 with `a` at `from: "definition"` and a warning

### Requirement: `gig preset`

`gig preset` groups nine subcommands. Bare `gig preset` prints help. Every subcommand accepts `--json`, which emits a schema-1 success or error envelope on stdout. Human write confirmations occupy one line on stdout. Warnings go to stderr as `warning: <text>` and also appear in a JSON success envelope's `warnings`. The files that store user presets and their validation rules are documented in [presets](/resolution/presets.md).

| Command | Does | Exit codes |
|---|---|---|
| `gig preset ls` | List every effective preset, sorted by name | 0; 1 no `$HOME`; 2 |
| `gig preset show <name>` | Show the raw definition and include effective roles and effort options in JSON | 0, 1 unknown or no `$HOME`, 2 |
| `gig preset use <name>` / `use --clear` | Set or clear the machine default | 0; 1; 2 |
| `gig preset put <name> [--check]` | Create, replace or preview a user preset from JSON on stdin | 0, 1, 2 |
| `gig preset set <name> <field> <value>` | Set one field, creating the preset when missing | 0; 1; 2 |
| `gig preset unset <name> <field>` | Remove one field, creating the preset when missing | 0; 1; 2 |
| `gig preset cp <from> <to> [--description <text>]` | Copy a preset into a new user preset and set its description | 0, 1, 2 |
| `gig preset mv <from> <to>` | Rename a user preset | 0; 1; 2 |
| `gig preset rm <name>` | Delete a user preset | 0; 1; 2 |

`ls` lists the effective user, repo (from the working directory) and shipped presets. Human form is aligned `NAME`, `SOURCE`, `DEFAULT`, `DESCRIPTION` columns under a header row, with `*` under `DEFAULT` for the machine default. JSON `result` is an array of `{name, source: "shipped"|"user"|"repo", path?, description, extends?, default, builtin, session}`. User and repo rows include `path`. The `builtin` boolean marks the preset selected when no source names one, and `session` holds the resolved `{cli, model, effort}` for the `session` role (resolved without context hooks, or `null` when unresolvable). Skipped-file warnings go to stderr and `warnings`.

`show` takes exactly one name. Human output starts with `# <name> (<source>)` or `# <name> (<source>: <path>)` and renders the raw definition as YAML. With `--json`, `result` is a preset document with the raw definition, `editable`, effective role assignments in `applies` and effort choices in `options`. A role resolution failure omits the role and produces a warning. `show --json` reads effort options from the local model cache and runs without hooks or discovery. See [preset results](/cli/json-envelope.md#requirement-gig-preset-results).

**`use`**: `use <name>` writes `config.yaml` after checking the name is a usable user or shipped preset and prints `machine default set to "<name>" (<path>)`; `use --clear` removes `config.yaml`, prints `machine default cleared`, and succeeds when there is none. A name with `--clear`, or neither, is a usage error. JSON `result` is `{preset: "<name>"}`, `""` when cleared.

`put` reads one UTF-8 JSON object from stdin and replaces the whole preset. The input has optional `description`, `extends` and `roles` keys. Both modes follow the same [JSON input rules](/resolution/presets.md#requirement-json-input-for-preset-replacement).

`put --check` runs the same parsing and validation as `put`. It exits 0 for a valid draft, whose human confirmation is `preset "<name>" is valid; nothing saved` followed by a newline. With `--json` it returns the preset document as it would be stored, including its destination path. A refusal carries the same exit code, message and optional `error.field` as the corresponding write. The config root and state directory remain byte-for-byte intact.

**`set` and `unset`**: `<field>` is `description`, `extends` or `<role>.<cli|model|effort>`; any other path is a usage error. `set` requires a non-empty value (`unset` removes a field). Both create the preset when missing; a role left with no fields is removed. A shipped name is refused (exit 1) with a hint to run `gig preset cp <shipped> <new>`. Only the user file is edited; a repo preset of the same name is untouched and is then shadowed.

`cp` copies the source's raw `extends` and `roles` into a new user preset. The description is `Copy of <from>` by default or the text supplied with `--description`. An explicit empty value is an exit 2 error on `description` before source or target checks. An invalid target name exits 2. An unknown source, existing user target or shipped target name exits 1.

`mv --json` uses the full post-move state for the renamed preset's document and warnings. `rm --json` returns `{name, removed: true}` and warns when it clears the machine default. See [rename and remove rules](/resolution/presets.md#requirement-mv-rm-and-references).

`put`, `set`, `unset`, `cp` and `mv` share [preset validation](/resolution/presets.md#requirement-write-validation). Successful writes return the stored preset in the same document shape as `show --json`. In human mode the confirmation is `saved preset "<name>" (<path>)`. The rename confirmation is `renamed preset "<from>" to "<to>" (<path>)` and the removal confirmation is `removed preset "<name>"`. JSON refusals for a specific field carry `error.field`. See [error envelope](/cli/json-envelope.md#requirement-error-envelope).

### Requirement: `gig context` (alias `gig hook`)
`gig context` is a group with three subcommands and hidden Cobra alias `hook`; bare `gig context` (or `gig hook`) prints its help. Every subcommand accepts `--json`; success prints a schema-1 envelope with `result` and no `sources`, a failure the error envelope. Context provider files live in `~/.config/gig/context.d/<name>.yaml` with read-time fallback to legacy `~/.config/gig/hooks.d/<name>.yaml` ([context-hooks](/resolution/context-hooks.md)); skipped-file warnings go to stderr and `warnings`.

| Command | Does | Exit codes |
|---|---|---|
| `gig context ls` | List context providers in name (run) order | 0; 1 no `$HOME`; 2 |
| `gig context add <name> -- <argv…>` | Write `context.d/<name>.yaml`, replacing a provider of that name and removing any legacy `hooks.d/<name>.yaml` duplicate | 0; 1; 2 |
| `gig context rm <name>` | Delete `context.d/<name>.yaml` and/or legacy `hooks.d/<name>.yaml` | 0; 1 missing from both; 2 |

**`ls`**: human form is aligned `NAME`, `COMMAND` columns under a header row, `COMMAND` the shell-quoted argv (the quoting `who` uses for its `start` and `run` lines). JSON `result` is an array of `{name, argv, path}`, `[]` when none.

**`add`**: exactly one positional before `--` (the name) and at least one argument after it, else a usage error; an invalid name is a usage error. Everything after `--` is stored verbatim, flag-like tokens included. gig does not check that `argv[0]` exists; a missing binary shows as a warning at lookup time. The write is atomic. Prints `saved hook "<name>" (<path>)`; JSON `result` is `{name, argv, path}`.

**`rm`**: deletes the file from `context.d/` and/or legacy `hooks.d/`. Absent from both is exit 1, `hook "<name>" does not exist`. Prints `removed hook "<name>"`; JSON `result` is `{name, removed: true}`.

### Requirement: `gig role`
`gig role` is a group with three subcommands. Bare `gig role` prints help listing the five shipped roles in order (`session`, `orchestrator`, `worker`, `review`, `fast`) and explains how tools register more. Every subcommand accepts `--json`, with the same envelope rules as `gig context`. Registrations are in `~/.config/gig/roles.d/<tool>.yaml` ([role-registration](/resolution/role-registration.md)).

| Command | Does | Exit codes |
|---|---|---|
| `gig role ls` | List shipped and registered roles | 0; 1 no `$HOME`; 2 |
| `gig role add <name> --by <tool> [--about <text>]` | Register a role for a tool | 0; 1; 2 |
| `gig role rm <name> --by <tool>` | Remove a role from a tool | 0; 1; 2 |

**`ls`**: human form is aligned `NAME`, `SOURCE`, `BY`, `ABOUT` columns under a header row, shipped roles first, then registered roles alphabetically; `BY` is `gig` for a shipped role and the comma-joined sorted tools otherwise. JSON `result` is an array of `{name, source: "shipped"|"registered", by: [<tool>…], about}`, one entry per role.

**`add`** requires `--by`. A missing `--by`, an invalid role or tool name, or an `--about` that spans lines or exceeds 256 characters is a usage error. A shipped role name, a reserved command name (including primary commands and hidden Cobra aliases such as `context`, `hook`, `hooks`, and `events`) or a tool file the reader skipped parts of causes exit 1 and no write. The command-name error is `gig: "<name>" is a gig command and cannot be registered as a role` on stderr, including when the tool already has a registration for that name. With `--json`, the error envelope has code `operational` and the same message without the `gig:` prefix. Re-adding an allowed name is idempotent for the same `--about`. Success prints `registered role "<name>" for "<tool>" (<path>)`. The JSON `result` is the role's `ls` entry after the write. The help includes `gig role add hydrate --by fab --about "writes the docs after a change" --json`.

The root command `doctor` is reserved by this rule. An existing `doctor` role remains accessible through `gig start doctor`, while `gig doctor` dispatches the diagnostic command.

**`rm`**: `--by` is required (usage error when missing, as for an invalid name). A role the tool did not register is exit 1, `role "<name>" is not registered by "<tool>"`; a shipped role is exit 1. Removal succeeds while user presets still assign the role; when no tool registers it any more, it warns `role "<name>" is no longer known; user presets still assign it: <a, b>` (stderr and `warnings`) and edits no preset. Prints `removed role "<name>" for "<tool>"`; JSON `result` is `{name, by: "<tool>", removed: true}`.

### Requirement: `gig alias`
`gig alias` is a group with three subcommands. Bare `gig alias` prints help. Every subcommand accepts `--json` with the same envelope rules as `gig context`. Aliases and their reading rules are in [role-aliases](/resolution/role-aliases.md); `alias`, `context`, `hook`, `hooks` and `events` are reserved command names.

| Command | Does | Exit codes |
|---|---|---|
| `gig alias ls` | List every shipped and user alias, sorted by name | 0; 1 no `$HOME`; 2 |
| `gig alias add <alias> <role>` | Make a word expand to a role | 0; 1; 2 |
| `gig alias rm <alias>` | Make a word stop expanding | 0; 1; 2 |

**`ls`**: human form is aligned `ALIAS`, `ROLE`, `SOURCE` columns under a header row. `SOURCE` is `shipped`, `user`, `disabled` (a shipped alias turned off with `null`; `ROLE` is its shipped target) or `shadowed` (an ineffective shipped alias). JSON `result` is an array of `{name, role, source}` with the same values. Read warnings go to stderr and `warnings`; an ignored user entry appears only as a warning and is not listed.

**`add`**: takes exactly two positionals; an invalid alias or role name is a usage error. It refuses a gig command name (`"<alias>" is a gig command and cannot be an alias`), a known role (`"<alias>" is a role and cannot be an alias`) and an unknown role (`"<role>" is not a known role (known: session, orchestrator, worker, review, fast[, registered…])`) with exit 1 and no write. Adding a shipped alias with its shipped role removes the user entry, re-enabling a disabled default. Re-adding the same mapping writes nothing, the file is deleted when the mapping becomes empty, and a file the reader skipped parts of is refused with `cannot update <path>: <first warning>; fix or remove the file first`. Success prints `saved alias "<alias>" for "<role>" (<path>)`.

**`rm`**: takes exactly one positional. A user alias loses its entry; a shipped alias, repointed or not, is disabled with `<alias>: null`; an already-disabled shipped alias is a no-op with exit 0; a name that is neither is exit 1 with `"<alias>" is not an alias`. Prints `removed alias "<alias>"`. Empty files are deleted.

Both writes are atomic, serialize across processes on a sibling lock file, and never rewrite a file the reader skipped. The JSON `result` for `add` and `rm` is the resulting alias list, as `ls` prints it.

### Requirement: Exit codes
Exit codes follow the toolkit convention from `src/internal/toolkit/exit.go`:

| Code | Meaning | Cases |
|------|---------|-------|
| 0 | success | `gig doctor` with no failed checks, including reports with warnings |
| `1` | operational failure | any failed `gig doctor` check, unknown CLI (including `gig auth status <cli>`, `gig quota <cli>`, `gig clis install|upgrade <cli>`, `gig models <cli>`, `gig skills dirs [cli]`, and `gig hooks subscribe --cli`), missing `install:` or `acp_adapter` (`--acp`), undeclared or unavailable `--method`, unsupported `--approval` mode for the resolved CLI, unknown preset, unknown `clis show` name, a refused preset write (shipped name, unknown CLI, role or parent, effort not offered, cycle, chain too long, existing target, still extended), `context rm` (or `hook rm`) of a missing provider, `gig models` when no requested CLI answered, `role add` of a shipped role or gig command name, `role rm` of a role the tool did not register, a role file that cannot be safely rewritten, an alias write refusal (a command or role name, an unknown role, or a name that is not an alias), an aliases file that cannot be safely rewritten, `$HOME` unset, empty or relative (for `gig skills dirs`), a chat that cannot be located, resumed, forked or found, a chat with no current usage measurement in `chat stats`, a CLI without `chat.locate` named by `chat ls --cli`, an OpenCode export not on `PATH`, over its output bound or at its recent-export cap, a CLI without `chat.export` in `chat export` or `switch`, a missing export ID in `export show`/`rm`/`render`, `import` or `switch`, a corrupt/malicious/colliding `.tar.gz` or disallowed `--mode native`/`canonical` in `chat import` or `switch`, missing/non-directory `--cwd` or target missing `chat.resume` in `switch`, an unknown `gig hooks` CLI or a named CLI without `events`, a refused `events` path (including `..`), a shared `events` config, a malformed config or marker block, a stale or dangling `gig hooks status` row on an installed CLI or a non-runnable subscriber, `gig hooks unsubscribe` when not subscribed, an unknown `gig mcp` CLI, a collision or refusal on `gig mcp install`/`rm`, a stale or dangling `gig mcp status` row on an installed CLI, and before launch: no headless form (`run`), binary not on `PATH`, unset env reference, a failed `Exec`, `Chdir` or child start |
| `2` | usage error | bad or unknown flag, wrong argument count, invalid role or preset name, unknown `--approval` mode outside `{bypass, ask, plan}`, an unknown role that is a near miss of a known role in `who`, `start`, `run` or `switch`, `who --all` with a role or any of `--cli`, `--model`, `--effort`, `--approval`, `--resume` or `--fork`, `gig models --cached --refresh`, `gig clis --full` without `--json`, `gig skills dirs` with more than one positional, a malformed chat reference, an unknown CLI or invalid chat id in `chat path`, `chat stats`, `chat export`, `who`, `start` or `switch`, `--resume` with `--fork`, `--cli` naming a different CLI in `who`/`start`, `chat ls --limit` or `chat export ls --limit` below 1, an empty `chat ls --cwd=` or `--cli=`, an empty or invalid `--summary`, empty `--out=`, invalid export ID (`YYMMDD-xxxxxx`), unsupported `--format` in `export render`, missing/empty/unknown `--cli`, empty `--cwd=`, or invalid `--mode` in `chat import` or `switch`, `--summary`/`--redact` on a non-live source in `switch`, bad preset field path, malformed `put` input, `use` with a name and `--clear` or neither, `context add` (or `hook add`) without exactly one name and an argv after `--`, an invalid hook, role, alias or tool name, `role add`/`rm` without `--by`, `alias add` without exactly two positionals, `alias rm` without exactly one, an over-long or multi-line `--about`, unknown command at the root or in a command group, mixed/invalid `gig hooks install` flags (`--by` without `--`, `--` without `--by`, `--by gig`, `--adopt` with `--by`, `--adopt gig`, invalid `--adopt`), explicit empty `--by=""` on `hooks rm`, invalid/missing `--by` or `--by gig` on `hooks subscribe`/`unsubscribe`, unknown moment or control chars in `hooks subscribe`, an argument before `--` on `hooks install`/`subscribe`, `gig mcp install` missing/invalid `--by` or `<name>`, both or neither `--` and `--url`, `--env` with `--url`, non-`$NAME`/toggle `--env` literal, embedded URL credentials, or invalid `gig mcp rm` arguments |
| `128 + N` | menu stopped by signal `N` | Ctrl-C and `SIGINT` exit 130. The menu also handles `SIGHUP`, `SIGQUIT`, `SIGTERM` and `SIGTSTP`. |
| agent's | after launch through `start`, `run`, `switch`, role shorthand, the menu, or live `clis install|upgrade` | `start`, `switch` (without `--prepare`), shorthand and the menu replace gig with the agent process. `run` and live `clis install|upgrade` return the child's exit code, or `128 + N` when signal `N` killed it. |

A usage error is any `*envelope.Error` with code `usage`. Other errors handled by the command error reporter are operational. For those errors, stdout is empty in human mode and carries the error envelope with `--json`. A failed doctor check carries the full report on stdout in either form. The silent exit-code error carries doctor check failures and non-zero agent exits from `gig run` to `main`.

### Requirement: Unknown subcommand
When Cobra finds no subcommand and the first positional token names neither a command nor a known role, gig SHALL report `unknown command "<name>" for "gig"` as a usage error (exit 2). Both the root argument handler and the root flag-error handler use `unknownCommandError`. An unknown command found in the raw arguments takes precedence over a root flag error. The handler writes any registry loading warnings to stderr as `warning: <text>` before the error and suggests a near miss when one qualifies. For example, `gig sesion` reports `gig: unknown command "sesion" for "gig"; did you mean "session"?`. With `--json`, stdout carries the `usage` error envelope. This path ends before preset selection, hooks or worker fallback. (tsr2)

After parsing the root flags, Cobra answers `-h`/`--help` and `-v`/`--version` before running the root argument handler. `gig sesion --help` prints root help and `gig sesion --version` prints the version, both with exit 0. When Cobra resolves a subcommand, that command handles the arguments. For example, Cobra reads `gig --json typo start` as `gig start --json typo`, so `typo` follows `start`'s explicit role lookup rules.

Suggestion candidates are the visible root commands (including `help` and `completion`), then shipped roles, then registered roles. Each group is alphabetical, and the earliest candidate wins a tie. Registered names reserved for commands are excluded. The `preset`, `context` (and alias `hook`), `hooks` (and alias `events`) and `role` groups report their own unknown subcommands with the plain `unknown command "<name>" for "gig <group>"` message (using the canonical command name) and exit 2.

### Requirement: Near-miss suggestions
The shared helper in `src/internal/suggest` uses unrestricted Damerau-Levenshtein distance. It compares runes case-sensitively and counts an insertion, deletion, substitution or adjacent swap as one edit. Edits can overlap, so `sessni` is two edits from `session`.

A near miss has distance 1, or distance 2 when the typed name contains six or more runes. The smallest positive distance wins, with ties going to the earliest candidate. The helper supplies `; did you mean "<name>"?` for unknown role, root command and preset errors, and for an unknown CLI in `gig skills dirs` (only when the name lookup failed, never for a path-expansion error).

### Requirement: `--json` detection
On failure the root decides from the raw arguments whether `--json` is on, so the envelope is available for Cobra's flag-parse and argument-count errors. The scan recognizes a bare `--json` or `--json=<bool>` with a true value (`strconv.ParseBool`) and stops at the `--` terminator. Like the unknown-command scan, it uses the global `valueFlags` set to skip the separate value after each exact override token (`--preset`, `--cli`, `--model`, `--effort`, `--approval`, `-p`, `-c`, `-m`, `-e`), even on commands that lack those flags. For `preset cp` the error reporter also skips the separate value after `--description`, including a literal `--json` or `--`. Attached spellings carry their value in one token, so `-ccodex --json` reaches the `--json` token. These scans give shorthand clusters such as `-hc` no special handling. `gig start worker -- --json` hands `--json` to the agent. The error envelope itself is in [json-envelope](/cli/json-envelope.md).

#### Scenario: `--json` consumed as a flag value
- **GIVEN** `gig who -c --json`, `gig who -c=--json` or `gig who -c--json`
- **WHEN** the command fails to resolve a CLI named `--json`
- **THEN** stdout stays empty and no envelope is printed

### Requirement: Shell completion

The scripts from `gig completion <shell>` ask Cobra's hidden `gig __complete <words…> <word being completed>` or `__completeNoDesc` for candidates. The response has one candidate per line followed by `:<directive>`. Shell setup is documented in [Distribution](/cli/distribution.md#requirement-enabling-shell-completion).

| Position | Candidates in order |
|---|---|
| First word at the root | Cobra's visible commands, including `doctor`, `help` and `completion`, then eligible roles in registry order, then the effective aliases sorted by name. |
| First positional after leading launch flags at the root | Eligible roles in registry order, then the effective aliases sorted by name. |
| First positional of `who`, `start` and `run` | All known roles in registry order, including roles with reserved command names; never an alias. `who --all` offers no role. |
| `--preset`, `-p`, or the first argument of `preset show`, `use` or `cp` | Effective user, repo and shipped presets for the working directory, sorted by name as in `gig preset ls`. `preset use --clear` offers no name. |
| `--cli`, `-c`, `clis show <name>`, `clis install <cli>`, `clis upgrade <cli>`, `auth status [cli]`, `quota [cli]`, `models [cli]`, `hooks ls [cli]`, `hooks install\|rm\|subscribe --cli`, `mcp ls [cli]`, or `mcp install\|rm --cli` | Shipped and user CLI names, sorted. |
| `--moments` on `hooks subscribe` | Closed 10-moment vocabulary (`clis.Moments`). |
| `--method` on `clis install` or `clis upgrade` | Declared managers for `<cli>` (honoring `--acp`), or all `clis.InstallManagers` when `<cli>` is not yet supplied. |
| First argument of `skills dirs` | Shipped and user CLI names, sorted. |
| First argument of `chat path`, `chat stats` and `chat export` | `<cli>:` prefixes for CLIs with a chat locator, offered without a space after the colon. |
| First argument of `chat export show`, `rm` and `render` | Stored export IDs (`YYMMDD-xxxxxx`) when `<state>/gig/exports/` exists. |
| First argument of `chat import`; `--cli`; `--mode` | Stored export IDs plus default file completion (`:0`); CLI names; `auto`, `canonical`, `native`, `prompt`. |
| First argument of `switch`; `--role`; `--mode` | Exportable `<cli>:` prefixes (no-space `:2`) plus stored export IDs and default file completion (`:0`); known roles; `auto`, `canonical`, `native`, `prompt`. |
| `--model`, `-m` | Model IDs in [cache and definition merge order](/resolution/model-discovery.md#requirement-completion-reads-the-cache). |
| `--effort`, `-e` | The CLI definition's `can.effort` values in listed order. A CLI without efforts contributes none. |
| `--approval` | The CLI definition's `can.approval` values (`bypass`, `ask`, `plan`) via `completeApprovals` (`completeCLIOptions`). |
| First argument of `preset set`, `unset`, `mv` or `rm` | Usable presets from the user's presets directory, sorted by name. |
| Second argument of `preset set` or `unset` | `description`, `extends`, then `<role>.cli`, `<role>.model`, `<role>.effort` for each role in registry order. `presets.FieldPaths` shares the field constants with `ParseField`. |
| `hook rm <name>` | Registered hook names in name order. |
| `role rm <name>` | Registered role names, sorted, with shipped roles excluded. |
| Positional after `doctor` | No candidates, with file completion suppressed (`:4`). |

Registry order is `session`, `orchestrator`, `worker`, `review`, `fast`, then registered roles by name. The two root positions that offer shorthand words exclude every role name reserved by a command, and list only aliases that are effective (not a command, not a known role, with a known target). Both `--model` and `--effort` use the parsed `--cli` or `-c` override wherever it appears among the words already typed. An unknown CLI yields no candidates. An absent or empty override visits every CLI in name order and keeps each model ID or effort at its first appearance.

Gig SHALL offer bare names that start with the typed prefix. Cobra supplies its own command descriptions at the root and handles the attached `--flag=` spelling. Both request commands use the same filter for gig's candidates. A name must be non-empty and consist only of ASCII letters, digits and `. _ - / : @ + = , [ ]`. Names outside that set are entered manually with shell quoting.

Each gig completion callback returns `ShellCompDirectiveNoFileComp` (`:4`) with or without matches. A required loader failure returns only `:4` on stdout and exits 0. Gig emits no errors or warnings during completion. Cobra can still print its own directive diagnostic to stderr. A skipped broken user file leaves the usable entries available. With `$HOME` unset, positions requiring configuration offer no names and the root still offers Cobra's commands. Completion reads configuration and, for model IDs, the model cache. It SHALL NOT resolve a role, run a context hook, run discovery or write any files.

Completion reads flag values in `--flag <TAB>`, `--flag=<TAB>` and `-f <TAB>` forms. Before Cobra chooses a callback, gig interprets an already-typed attached short override such as `-ccodex` or `-c=codex` as a flag with its own value. `-p=`, `-c=`, `-m=` and `-e=` carry empty values. A word starting with `-` is a value prefix if it follows a separate value-taking override token. For example, `--model -p<TAB>` can offer `-preview`. Otherwise, before a delimiter, Cobra handles flag-name completion. When the typed words contain leading launch flags but no command or role, `gig -c codex re<TAB>` completes the first positional of `start` with shorthand-eligible roles and aliases. A request with only root flags such as `-h` or `-v` does not take that route.

A literal `--` ends flag parsing and role shorthand. At the root, `gig __complete -- re` offers nothing with `:4`. On `who`, words after `--` count as positionals even when they look like flags. `gig __complete who -- re` offers `review`, while `gig __complete who -- --cli=re` treats `--cli=re` as a literal role prefix. On `start`, `run` and `switch`, the words after `--` belong to the agent and the response has no candidates with Cobra's default directive (`:0`), which lets the shell offer files.

Unlisted positionals on the commands in the table offer nothing with `:4`. These include a second positional at the root or on `who` or `start`, the `run` prompt, the destinations of `preset cp` and `mv`, and the value of `preset set`. `role rm --by` has no value callback. Cobra 1.8.1 stops completion when the help flag is explicitly set, including `--help=false` or `-h=false`. An explicitly false help flag yields no candidates and `:4`, including after `--` on `start` and `run`.

### Requirement: Help text
Command help puts a short summary first and usage examples after the flags (the toolkit help standard). The root `Long` text describes the role menu for a bare `gig` on a terminal at least 60 columns wide, the size diagnostic for a terminal that is too small, and `gig who --all` as the plain roster form. It describes `gig <role>` as shorthand for `gig start <role>` for a known role, says `gig <alias>` starts the role an alias names while `who`, `start` and `run` take role names only and refuse an alias, gives commands precedence and calls an unknown first word a usage error. It says `gig completion <shell>` prints a script that completes commands, roles, presets, CLIs, models and efforts. Its Examples include `gig`, `gig who --all`, `gig review` and `gig review --cli codex -- --resume`. It names `who`, `start`, `run`, `clis`, `doctor`, `models`, `skills`, `hooks`, `mcp`, `preset`, `context`, `role` and `alias`, and refers to fab and hexokit as tools.

`gig who` help lists `--all` under Flags, describes in `Long` that it lists every known role and accepts only `--preset` and `--json` as lookup options, and shows `gig who --all` in Examples. The command's `Use` string is `who [role]`. Help and `help-dump` display its usage as `gig who [role] [flags]`, with `help-dump` carrying the same root and `who` help text as `-h`.

`gig who`, `start` and `run` help list `-p, --preset`, `-c, --cli`, `-m, --model` and `-e, --effort`, show at least one short-flag example each, and describe the lookup order, hook included. Their shared role paragraph describes the exit 2 refusal of a shorthand alias that names the role it means, the near-miss threshold, the exit 2 suggestion and the worker fallback with a warning for other unknown roles. The shared help explains effort passthrough and the warning when a CLI takes no effort. Both that help and the `--effort` flag description say that unlisted values warn only if the CLI lists effort levels. The flag description marks the override `(not saved)`. `gig who` and `gig start` help describe `--resume`/`--fork`, list their check order and exit codes, and state that gig never checks the chat exists. `gig start` and `gig run` help state the default role, that the lookup is `gig who`'s, the `--` passthrough, the exit codes, and that gig launches the CLI directly with no shell (a non-interactive caller runs gig under `$SHELL -i -c`).

`gig chat` help distinguishes passive inspection commands (`path`, `ls`, `stats`) from explicit portability commands (`export`, `export render`, `import`) per Principle X. `gig chat path`, `chat ls`, `chat stats`, `chat export` (`ls`, `show`, `rm`, `render`) and `chat import` help carry summary, Long, exit codes and Examples.

`gig run` help summarizes a headless launch on a prompt. It gives both prompt sources, explains that an argument requires a role and is delivered as given while gig skips stdin, and describes delivery by mode, leading-`-` prompts on stdin, and the terminal hint. The first example is `gig run fast "summarise the diff"`, followed by a piped example. The `Use` string is `run [role] [prompt] [-- args...]`. Both `-h` and the `help-dump` run node give usage as `gig run [role] [prompt] [-- args...] [flags]`.

`gig clis` help defines `INSTALLED` in terms of the launch executable lookup, names the directory and definition session values used for placeholders, and states that `--full` lists every fact and requires `--json`. `gig clis show` help lists the definition keys. `gig clis install` and `gig clis upgrade` help describe manager auto-selection, `--method`, `--acp`, `--dry-run`, `--json`, and exit codes. `gig auth` and `gig auth status` help document the non-secret check order, status values (`ready`, `unauthenticated`, `not_installed`, `unknown`), and exit codes. `gig quota` help documents strictly local non-secret quota snapshots, no-credentials/no-HTTP guarantees, and exit codes. `gig skills` help says it lists only installed CLIs without an argument, that a named CLI is listed whether or not it is installed, that `dirs` are expanded to absolute paths while `project` paths are relative to a repository root, that a relative `${NAME:-default}` override falls back to the default, and the exit codes. `gig doctor` help summarises the read-only checks including install/upgrade hints on missing/outdated CLIs, that it runs each installed CLI's version command but never starts an agent session, describes the `hooks:<cli>` and `auth:<cli>` rows, the `Here` explanation and the report when the working directory is unavailable. It lists exit codes 0, 1 and 2, and gives `gig doctor` and `gig doctor --json` as examples. The `doctor` node in `help-dump` carries the same help text.

`gig hooks` (alias `gig events`) help defines a moment, names the ten moments (`session_start`, `turn_start`, `tool_start`, `tool_end`, `waiting`, `idle`, `session_end`, `compact`, `subagent_start`, `subagent_end`), explains that `gig hooks install` and `gig mcp install` are the only commands that write another tool's config and that installed entries always exit 0 and can never inject context or block a tool, notes that an events path may not contain `..`, and lists exit codes 0/1/2 with examples. `gig hooks ls`, `install`, `rm`, `status`, `subscribe` and `unsubscribe` each carry summary, `Long` with exit codes, and Examples; `gig hooks emit` is `Hidden: true`; `help-dump` carries `hooks` with `aliases: ["events"]` and its visible subcommands. `gig mcp` and its `ls`, `status`, `install`, and `rm` subcommands similarly document `_gig_owner` marks, collision refusal, `$NAME`/toggle-only `--env`, secret redaction, and exit codes 0/1/2.

`gig models` help describes the per-CLI summary, the named CLI's model and effort list, and the full `--json` result. It gives the cache location (`$XDG_STATE_HOME/gig/`, default `~/.local/state/gig/`), the 24 h lifetime, and the exit codes. It says definition models are always listed and that `who`, `start` and `run` never discover or read the cache. It documents `--cached` as a lookup without discovery with `cache`, `stale-cache` or `definition` results and states that `--cached` and `--refresh` cannot be combined. Examples include `gig models codex` and `gig models --json --cached`.

`gig preset`, `gig context` (alias `gig hook`), `gig role`, `gig alias` and each subcommand carry a short summary first, examples after the flags, and exit codes in `Long`. `gig alias` help names the three shipped aliases, says an alias names a role only, and explains the `null` disable. `gig preset ls` help describes which row has `builtin: true` and `session` (`{cli, model, effort}` or `null`) in JSON. `gig switch` help summarizes source types, native/canonical/prompt modes, `--prepare`, and exit codes. `gig context` help states the context provider contract (`context.d/` with legacy `hooks.d/` fallback, stdin, stdout, 300 ms, silent on empty) and `help-dump` carries `context` with `aliases: ["hook"]`. `gig context add` help describes `{"builtin": true, "source": "…"}` as an answer selecting the built-in preset.

Preset write help describes the CLI's listed levels and the cached model list (`gig models`) for the role's model. `preset show` documents `editable`, `applies` and `options`. `preset put` documents validation and JSON previews with `--check`. `preset cp` documents `--description` and the `Copy of <from>` default.

`gig start` help names the shorthand. `gig role` and `gig role add` help explain the refusal to register shipped role names and gig command names, and `role add` lists the command-name refusal under exit 1. `help-dump` includes this help text in its command tree and excludes `help`, `completion` and hidden commands as nodes. (tsr2)

### Requirement: Hidden `gig serve --stdio`
`gig serve --stdio` SHALL run a stateless, sequential NDJSON v1 worker over stdin and stdout so callers can execute repeated `gig` commands without paying cold `fork+exec` overhead (`src/cmd/gig/serve_stdio.go`). The `serve` subcommand is `Hidden: true` (omitted from `gig --help` and `gig help-dump`, included in `reservedCommandNames`), takes no positional arguments (`usageArgs(cobra.NoArgs)`), requires `--stdio` (exiting `2` when omitted), triggers no usage telemetry, and links no network packages.

On entry, `serve --stdio` saves the original `os.Stdin`, `os.Stdout`, and `os.Stderr` as protocol streams, redirects `os.Stdout` to `protoErr` so stray writes outside a request cannot corrupt framing, and immediately flushes the startup banner `{"protocol":1,"tool":"gig","version":"<version>"}` on `protoOut`. Request lines are read through `bufio.NewReaderSize(..., 64*1024)` bounded at 16 MiB per line; malformed JSON or oversized lines return `{"id":0,"exit_code":2,"stderr_b64":...}` and leave framing intact. EOF on stdin exits `0`.

Each request (`{id, args, dir?, stdin_b64?, env_unset?, timeout_ms?}`) runs sequentially with zero state retained across requests:
- Recursive `serve` (`args[0] == "serve"`) returns `exit_code: 2` with stderr `"serve cannot be invoked recursively"`.
- `dir` changes the working directory for the request (returning `exit_code: 1` on error) and restores the original directory on return.
- `env_unset` saves each named variable via `os.LookupEnv`, unsets it for the request, and restores it on return.
- Stdio capture uses `os.Pipe()` pairs for stdin, stdout, and stderr with concurrent drain goroutines capped at 16 MiB (draining overflow to `io.Discard`) and restores `os.Stdin`/`os.Stdout`/`os.Stderr` on return.
- Each request builds a fresh `newRootCmd(req.Args)` (preserving its internal `SetArgs` rewrite), binds `SetIn`/`SetOut`/`SetErr`/`SetContext` (with `context.WithTimeout` when `timeout_ms > 0`), runs `ExecuteC()`, and maps errors through `*exitCodeError` and `report(...)` identically to `main()`.
- Subcommands reachable from `serve --stdio` return `*exitCodeError` rather than calling `os.Exit` directly (`update` returns `&exitCodeError` for `*update.ExitError`, `update.ErrShllNotFound`, and `update.ErrBrewNotFound`, keeping standalone exit behavior identical while preserving the worker).
- A panic during request execution is recovered, flushed as `exit_code: 1` on `protoOut`, and exits the worker process with status `1`. (33w4)

#### Scenario: Steady-state NDJSON v1 round-trip and clean EOF
- **GIVEN** a running `gig serve --stdio` worker with `TMUX` and `TMUX_PANE` set in its environment
- **WHEN** a client reads the `protocol: 1` banner, sends requests with `dir` and `env_unset: ["TMUX", "TMUX_PANE"]`, and then closes stdin
- **THEN** each response carries matching `id`, exact CLI `exit_code`, and base64-encoded `stdout_b64`/`stderr_b64`, cwd and environment variables are restored after each request, and the worker exits `0` on EOF

## Design Decisions

### Command errors print on stderr and produce an envelope under `--json`
**Decision**: `report` in `src/cmd/gig/main.go` writes `gig: <message>` to stderr for usage and operational errors routed to it. When `--json` is detected in the raw arguments, it also prints the error envelope on stdout.
**Why**: Callers parse stdout and read exit codes; cobra errors raised before `RunE` must be as machine-readable as operational ones (Constitution II).
**Rejected**: Printing the envelope from each `RunE` only — flag-parse and argument-count errors never reach `RunE`, so `gig who --bogus --json` would emit nothing parsable.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### Doctor checks live in `internal/doctor`
**Decision**: `internal/doctor` owns the report types and builds checks from loaded inputs and roster results. The command uses the shared loaders and roster iterator and writes the report.
**Why**: The roster and doctor apply the same role resolution, and check logic stays in `internal/` (Constitution VIII).
**Rejected**: Giving the command the check logic or giving doctor its own configuration loader, either of which would duplicate responsibility.
*Introduced by*: 261203-nmel-doctor-clis-installed-plain-descriptions

### Doctor captures path results before roster hooks
**Decision**: Immediately after loading, doctor probes configuration paths, the model cache directory and executable paths. When hooks are registered, the shared resolver supplies candidate start commands for every usable preset and doctor probes each distinct CLI and executable pair once. The report uses the captured results for the preset each role selects. The extra path probes belong to doctor.
**Why**: A hook can select any usable preset and can change a path during execution. Capturing paths first makes the report reflect the setup at load time and keeps filesystem work off the ordinary lookup path.
**Rejected**: Probing after hook execution would let a hook hide or create a path finding. Adding doctor-only missing-path probes to the loaders would add filesystem calls to ordinary lookups.
*Introduced by*: 261203-nmel-doctor-clis-installed-plain-descriptions

### Doctor reads versions concurrently under one 2 s budget and never fails on them
**Decision**: The version probes run concurrently with a 2 s budget each, a newer or unreadable version is `warn`, and the check never fails.
**Why**: The budget matches the toolkit version standard. Concurrency bounds doctor's added wait to about 2 s, and a CLI update must not turn doctor red.
**Rejected**: Sequential probes (up to 14 s), and failing on a newer CLI, which turns every vendor release into a doctor failure.
*Introduced by*: 261205-dl36-agent-cli-definition-facts

### Unknown subcommand is a usage error
**Decision**: The root runs `RunE` with `cobra.ArbitraryArgs` and turns a stray positional into a usage error. The root flag-error handler first checks the raw arguments for an unknown command name. Both paths use `unknownCommandError` to suggest the nearest candidate from visible commands and known roles eligible for shorthand. (lc1o) (tsr2)
**Why**: Cobra reports an unknown command as a plain error, which would exit 1; a misspelt command is a usage mistake (exit 2) and the message must name the command even when flags follow it.
**Rejected**: Letting cobra's default handling stand — exit 1 would claim an operational failure and `gig bogus --json` would report the unrelated unknown flag.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### Role shorthand expands the argument list
**Decision**: Insert `start` before the user arguments when the first positional token is a known role eligible for shorthand, or replace an effective alias with its role and then insert `start`. A completion request keeps its request command first and runs the same scan on the words already typed. The scan installs Cobra's default `help` and `completion` commands first and checks the alias file only for a token that is neither reserved nor a known role. (o64m)
**Why**: `start` supplies the flags, output and exit codes. The help-dump tree stays independent of local registrations, and one rewrite site keeps a human typing word out of the contract vocabulary.
**Rejected**: A Cobra command per role makes the published tree depend on `roles.d`. Inserting `start` immediately before the role breaks `gig --json review` because Cobra treats the token after `--json` as a flag value during command search. Reading the alias file for every token adds a file read to contract commands and lets a personal file affect their output.
*Introduced by*: 261203-tsr2-role-shorthand-reserved-role-names
*Introduced by*: 261206-7e84-role-shorthand-aliases

### Reserved names come from the command tree
**Decision**: One function derives the reserved set for shorthand, `role add` and command suggestions from the root command names and aliases, including hidden commands and Cobra's help, completion and completion-request names.
**Why**: The set automatically covers each new command and protects help and shell completion from role name collisions.
**Rejected**: A hand-maintained command list drifts. Skipping registrations on read would discard a role that still resolves through `gig start <name>`.
*Introduced by*: 261203-tsr2-role-shorthand-reserved-role-names

### One near-miss helper serves roles, commands and presets
**Decision**: `internal/suggest` owns the distance, threshold and suggestion wording. Each caller supplies its ordered candidate list.
**Why**: The same typo rule and wording apply to all three kinds of name.
**Rejected**: Cobra's built-in suggestions use plain Levenshtein distance and prefix matching, apply a fixed distance limit and only cover commands.
*Introduced by*: 261203-lc1o-near-miss-names-suggestions

### Every preset subcommand takes `--json`
**Decision**: Each `gig preset` subcommand, writes included, accepts `--json`; the bare `gig preset` group carries a hidden `--json` so `gig preset bogus --json` reports the unknown command rather than an unknown flag.
**Why**: A UI that calls every write must parse a refusal as well as a success (Constitution II).
**Rejected**: `--json` on reads only — a failed `put` or `rm` would be unparsable.
*Introduced by*: 261201-s9gn-presets-extends-preset-commands

### Preset documents use the command layer's roster

**Decision**: `src/cmd/gig/preset_doc.go` assembles the document from `presets.View`, the role outcomes from `loadedLookup.roster` and the preset validator's effort list.
**Why**: The command layer has access to both preset storage and role resolution. `internal/resolve` already depends on `internal/presets`.
**Rejected**: A separate package for document assembly adds a layer around the existing roster.
*Introduced by*: 261204-c2a6-preset-write-contract

### Exec the agent directly, no shell
**Decision**: `gig start` replaces itself with the resolved argument list via `syscall.Exec`, and `gig run` starts it with `exec.Cmd`; neither wraps the agent in `$SHELL -i -c`. A caller that launches from a non-interactive context wraps gig itself.
**Why**: CLI definitions are argument lists (Constitution V), and gig stays neutral about how its caller was launched (Constitution IV). Terminal users inherit their shell's exports, and tools can load them by wrapping gig in an interactive shell.
**Rejected**: Always wrapping — adds rc latency and noise, assumes a POSIX `$SHELL`, and puts a shell back into a contract that says none; an opt-in flag — surface no current caller needs.
*Introduced by*: 261201-az12-gig-start-run

### Agent exit codes pass through silently
**Decision**: `gig run` exits with the agent's code (`128 + N` for a signal) through a dedicated `exitCodeError` that `main` turns into `os.Exit` without printing anything; `--json` shapes only gig's own pre-launch failures.
**Why**: stdout and the exit code belong to the agent; a `gig:` line or an envelope would corrupt both, and `RunE` still returns errors as the commands convention requires.
**Rejected**: Reporting a non-zero agent exit as a gig operational error.
*Introduced by*: 261201-az12-gig-start-run

### Role and flag parsing is shared by `who`, `start` and `run`
**Decision**: `lookupRequest.addFlags` registers the four overrides and their shorthands with `StringVarP` and registers `--json` for all three commands. The commands share `roleOf` for role validation and `lookupRequest.resolve` for resolution. `normalizeEmptyShortValues` consults the selected command's flag definitions to give empty attached shorthands the same semantics as empty long flags. (hgnh)
**Why**: A launch must pick the agent `gig who` shows for the same arguments, and a second copy of the parsing could drift.
**Rejected**: Copying `who`'s flag handling into each launch command. Leaving empty attached values to pflag would make `-p=` pass the literal value `=`.
*Introduced by*: 261201-az12-gig-start-run

### Positional limits are per command
**Decision**: `launchArgs` takes the command's positional limit and returns the role, optional prompt and passthrough arguments. `start` passes 1 and `run` passes 2.
**Why**: Both commands use one implementation of the `--` split and one usage error format.
**Rejected**: A second helper for `run` would duplicate the `--` split.
*Introduced by*: 261203-hgnh-short-flags-run-prompt-argument

### The prepared launch owns prompt delivery
**Decision**: `run.go` sets the optional prompt on the prepared `Launch`. `Launch.Run` chooses between the given prompt, reading all of stdin for `argument` and `flag:`, and connecting stdin for `stdin` mode. It also writes the terminal hint. For a given prompt in `stdin` mode, gig owns both ends of the pipe until it passes the read end to the agent, then closes the writer at agent exit to cancel any blocked feed.
**Why**: Centralizing delivery in `Launch.Run` keeps the command thin (Constitution VIII) and lets launch tests exercise the hint and prompt modes. An explicit pipe lets gig reap the agent without waiting for a descendant that holds stdin open.
**Rejected**: Assembling prompt arguments in `run.go` would split delivery across packages and duplicate the use of `RunArgv`. A `--prompt` flag would add a second spelling. An `exec.Cmd` stdin copy can keep `Wait` blocked after agent exit.
*Introduced by*: 261203-hgnh-short-flags-run-prompt-argument

### The `run` hint checks stdin's file mode and excludes the null device
**Decision**: The `gig run` stdin hint uses `os.ModeCharDevice` and compares with `os.DevNull` via `os.SameFile` in `src/internal/launch`. The [menu's terminal check](/cli/menu.md#requirement-terminal-lifecycle) uses `golang.org/x/term` on all three streams and measures the window on stderr.
**Why**: The prompt hint depends on the kind of stdin supplied. The menu needs interactive input, terminal output and a measurable window.
**Rejected**: File mode alone prints the hint for `< /dev/null`. Using the menu's three-stream and window checks for the hint would suppress it when the user can still type a prompt.
*Introduced by*: 261203-hgnh-short-flags-run-prompt-argument

### Role near misses are checked before resolution
**Decision**: The command-layer `lookupRequest.resolve` checks unknown roles after loading the registry and before calling `resolve.Resolve`.
**Why**: The check needs the registry and can refuse the typo before a hook starts. The shared lookup gives `who`, `start` and `run` the same outcome.
**Rejected**: The argument parser runs before the registry loads. Checking inside the internal resolver would couple core resolution to a CLI input rule.
*Introduced by*: 261203-lc1o-near-miss-names-suggestions

### `gig context` and `gig role` are thin groups over their packages
**Decision**: `hook.go` (`contextCmd`) and `role.go` parse arguments and flags and call `internal/hooks` and `internal/roles`; every subcommand takes `--json`, and each bare group carries a hidden `--json` like `gig preset`.
**Why**: Logic stays in `internal/` (Constitution VIII) and a UI that registers context providers or roles must parse a refusal as well as a success (Constitution II).
**Rejected**: Putting file edits in the command files.
*Introduced by*: 261201-0sb9-context-hooks-role-registration

### Cobra `Aliases` for `gig hook` and `gig events`
**Decision**: `contextCmd()` registers `Aliases: []string{"hook"}` and `hooksCmd()` registers `Aliases: []string{"events"}` instead of separate hidden command trees.
**Why**: Cobra natively dispatches aliases to the same command tree, omits them from root help and completion, reserves all four names (`context`, `hook`, `hooks`, `events`) via `reservedCommandNames`, and emits `aliases` on `HelpNode` in `gig help-dump` without duplicating nodes or subcommand wiring.
**Rejected**: Separate hidden commands duplicating subcommand wiring, which risks drift and hides alias metadata from `help-dump`.
*Introduced by*: 261221-mp9g-gig-context-hooks-rename

### Conditional `files:hooks.d` warning in `gig doctor`
**Decision**: `gig doctor` emits `files:context.d` unconditionally and emits `files:hooks.d` (`warn`, non-fatal) only when legacy `hooks.d/` entries, warnings, or non-absent directory errors exist.
**Why**: Clean installs show only `context.d/`, while installs with files remaining in `hooks.d/` get a non-fatal migration hint pointing to `gig context add`.
**Rejected**: Emitting `files:hooks.d` unconditionally even when absent, which clutters clean installs with a legacy directory row.
*Introduced by*: 261221-mp9g-gig-context-hooks-rename

### `hook add` takes argv after `--`
**Decision**: The command is stored verbatim from everything after `--`, so tokens such as `-x` are argv and not gig flags; the executable is not checked at `add` time.
**Why**: A caller can register before its binary is on `PATH`, and a check would make `add` depend on the caller's environment; a missing binary is a lookup-time warning, keeping the resolve path fail-open.
**Rejected**: Verifying `argv[0]` on `add`.
*Introduced by*: 261201-0sb9-context-hooks-role-registration

### The roster shares the single-role lookup
**Decision**: `gig who --all` and bare `gig` share `loadRoster` for the lookup context, entries and diagnostics. `rosterEntries` consumes the `roster` iterator in `roles.Registry.List()` order and deduplicates warnings. Menu preset tabs reuse `rosterEntries` with an explicit preset on the loaded context.
**Why**: The same resolver keeps each row consistent with `gig who <role>` and lets hook answers vary by role.
**Rejected**: A separate `gig roster` command duplicates the lookup entry point. Picking a preset once for the whole roster loses per-role hook answers.
*Introduced by*: 261203-x93w-roster-who-all-bare-gig

### Roster entries carry their own sources
**Decision**: Each schema-1 roster entry places its `sources` alongside the flattened `resolve.Decision` fields.
**Why**: Each role can have different hook, preset and CLI sources. The decision fields retain the names and types that single-role consumers parse.
**Rejected**: A top-level `sources` map keyed by role changes the type of an existing key. Omitting sources hides how the preset and other values were selected.
*Introduced by*: 261203-x93w-roster-who-all-bare-gig

### Roster roles resolve in sequence
**Decision**: The roster finishes the lookup for each role before starting the next role.
**Why**: Sequential resolution preserves hook and warning order. A measured HexoKit hook call takes about 25 ms per role.
**Rejected**: Parallel lookups can interleave hook side effects and add coordination overhead for a small roster.
*Introduced by*: 261203-x93w-roster-who-all-bare-gig

### An empty `--preset=` uses normal preset selection
**Decision**: An empty preset flag is treated as omitted in both roster and single-role lookups, so hooks run.
**Why**: Empty lookup overrides represent an absent value, and a roster entry must match a single-role decision for the same input.
**Rejected**: A roster-only usage error breaks lookup parity. Rejecting an empty value on every lookup would break callers that pass one to use normal preset selection.
*Introduced by*: 261203-x93w-roster-who-all-bare-gig

### The shared table renderer measures display width
**Decision**: The roster and menu share cell escaping and the per-rune `render.DisplayWidth` rule. `go-runewidth` identifies two-cell runes and the render package handles zero-cell marks and jamo explicitly.
**Why**: Shared measurement keeps column padding, clipping and wrapping consistent. Escaping keeps data from inserting line breaks or terminal controls.
**Rejected**: Counting runes shifts columns for wide text. Independent width tables can disagree on the space a value occupies.
*Introduced by*: 261203-4z12-bare-gig-interactive-role-menu

### A bare `gig models` is a summary; the catalogue is by name
**Decision**: Without `--json`, `gig models` prints one row per CLI (`CLI`, `MODELS`, `DEFAULT`, `SOURCE`) and `gig models <cli>` prints that CLI's per-model table. `--json` is the same in both forms.
**Why**: A table of every model of every CLI grows with whatever is configured on the machine, is padded to the longest model id and has no row for a CLI without models. One row per CLI is bounded by the number of definitions and answers what a person asks first: which CLIs have models and where the answer came from. A settings page reads `--json`.
**Rejected**: Capping the per-model table with a truncation notice (still padded to the longest id and still mostly one CLI). A flag for the full human table (the named form and `--json` already give it).
*Introduced by*: 261203-gm5i-bounded-gig-models

### The models hint belongs to the summary
**Decision**: The stderr line `gig models <cli> lists a CLI's models` prints only after the summary, as the last stderr line, and never with `--json`, a CLI argument or a failure.
**Why**: It tells the reader of the summary how to drill down. The other forms are the drill-down or are read by a tool, and they print nothing extra.
**Rejected**: Printing it on every human form (adds stderr output to `gig models <cli>`). Gating it on a terminal (output must not change with the terminal).
*Introduced by*: 261203-gm5i-bounded-gig-models

### A bare `gig` offers the role menu on an eligible terminal
**Decision**: A bare `gig` resolves the current roster and opens the role menu when the terminal can display it. The plain roster is the fallback and `gig who --all` explicitly requests it.
**Why**: A terminal user can inspect the current assignments and start a role in one invocation. The plain form supports scripts and redirected streams without an interactive prompt.
**Rejected**: Defaulting to help hides the assignments. Prompting with redirected streams can leave a caller waiting for input it cannot send.
*Introduced by*: 261203-4z12-bare-gig-interactive-role-menu

### Override flags and completion share one registration
**Decision**: `lookupRequest.addFlags` registers the four override flags and their completion functions using shared flag names.
**Why**: `who`, `start`, `run` and the role shorthand use the same candidates. Callers of `addFlags` get the matching callbacks with the flags.
**Rejected**: Per-command registration duplicates the mapping and allows the callbacks to drift.
*Introduced by*: 261203-o64m-completion-roles-presets-clis-models-efforts

### Completion reads through the existing loaders
**Decision**: Completion uses the role, CLI, preset and hook loaders and the read-only `models.Known` helper. Models and efforts cover every CLI without a non-empty `--cli` override.
**Why**: `resolve.Resolve` can run context hooks and `models.Lookup` can run discovery and write the cache. A Tab press requires only file reads.
**Rejected**: Resolving the role to narrow model or effort choices can run hooks on each request.
*Introduced by*: 261203-o64m-completion-roles-presets-clis-models-efforts

### Completion failures are silent and suppress file suggestions
**Decision**: A loader failure gives an empty response with `ShellCompDirectiveNoFileComp` and no gig diagnostic.
**Why**: Diagnostics can disrupt the prompt, and file names are invalid in these name positions.
**Rejected**: Shells handle `ShellCompDirectiveError` differently. The default directive allows file names.
*Introduced by*: 261203-o64m-completion-roles-presets-clis-models-efforts

### Completion uses matching cache entries at any age
**Decision**: The [read-only cache lookup](/resolution/model-discovery.md#requirement-completion-reads-the-cache) accepts entries of any age that match the CLI's discovery spec.
**Why**: Cached IDs supplement the definition without discovery. The spec match prevents suggestions from a different reader or command.
**Rejected**: Applying the 24-hour TTL drops cached suggestions whenever the entry is due for refresh.
*Introduced by*: 261203-o64m-completion-roles-presets-clis-models-efforts

### Shell completion setup uses Cobra scripts
**Decision**: The [installation instructions](/cli/distribution.md#requirement-enabling-shell-completion) use `gig completion <shell>` directly.
**Why**: The toolkit's `shell-init` standard governs tools that expose that command. The compiled-in shll roster has no `shell-init` entry for gig, and adding one requires a shll release.
**Rejected**: A `gig shell-init` command has no consumer in the current shll roster.
*Introduced by*: 261203-o64m-completion-roles-presets-clis-models-efforts

### All candidate names pass one character allowlist
**Decision**: `completeNames` applies one prefix check and one character allowlist to names from every source under both request commands.
**Why**: Cobra trims candidates and uses tabs and newlines as delimiters. Cobra's generated Bash script passes candidates through `compgen -W`, which splits whitespace and expands constructs such as parameter and command substitutions. The allowlist keeps offered names intact and excludes input that can trigger those expansions.
**Rejected**: Checking whitespace alone leaves shell expansion characters. Patching the Bash script or relying on shell-specific escaping does not provide the same filter for every shell.
*Introduced by*: 261203-o64m-completion-roles-presets-clis-models-efforts

### Completion normalizes flag values before Cobra selects a callback
**Decision**: `normalizeCompletionArgs` uses the command's flag definitions and the flag walk shared with `normalizeEmptyShortValues` to normalize only completion requests before Cobra dispatches them.
**Why**: The already-typed words need the same value semantics as an invocation. Cobra identifies the flag-value target from the request's final tokens before parsing the typed flags.
**Rejected**: Separate flag lists or per-callback repairs allow the completion parser to drift from command parsing.
*Introduced by*: 261203-o64m-completion-roles-presets-clis-models-efforts

### Chat commands are thin over `internal/chats`
**Decision**: `chat.go` parses the reference and flags and calls `internal/chats` for the readers, live detection, the export and the stats readers; `render.ChatList`, `render.ChatStats` and the envelope carry the output. The reference checks `chat path` and `chat stats` share live in one function.
**Why**: Constitution VIII — the file and process logic lives in `internal/`, and every command behavior is tested through the binary.
**Rejected**: Reader or export logic in the command file, which would duplicate the guards and bypass the package-level tests.
*Introduced by*: 261205-xj3j-agent-cli-chats-resume-fork

### Standalone stdlib NDJSON v1 worker (`gig serve --stdio`)
**Decision**: Implement the hidden `gig serve --stdio` NDJSON v1 worker directly in `src/cmd/gig/serve_stdio.go` using Go stdlib only, constructing a fresh `newRootCmd(req.Args)` per request with `os.Pipe()` stdio capture and returning `*exitCodeError` from `update` on `ErrBrewNotFound`.
**Why**: Drops steady-state caller RPC latency from 3–50 ms cold `fork+exec` to ~0.2 ms while preserving Constitution I (stateless, no daemon), Constitution II (CLI as the contract, independent binary upgrades), and zero network or external module dependencies.
**Rejected**: Importing `gig` as a Go module in callers (couples release lifecycles) or sharing a protocol Go module across toolkit repos (introduces `GOPROXY` release gates).
*Introduced by*: 261216-33w4-gig-serve-stdio-worker

### Roster-scoped non-fatal `auth:<cli>` rows in `gig doctor`
**Decision**: Emit `auth:<cli>` in `gig doctor` only for installed CLIs used by the active roster that declare `auth.check`, with `Warn` (never `Fail`) when unauthenticated.
**Why**: Avoids spawning slow `argv` probes for unused CLIs and avoids turning an optional or currently logged-out CLI into a hard `doctor` exit-1 failure, while surfacing actionable `login` commands for CLIs the current repo actually resolves to.
**Rejected**: Checking all 7 CLIs unconditionally in `doctor` (noisy warnings for unused CLIs) or making unauthenticated `Fail` (breaks setups where credentials are injected at launch or via another machine).
*Introduced by*: 261219-v0ix-retire-gemini-cli-facts-auth

### Doctor upgrade hint preserves `ok` status on older installed versions
**Decision**: When an installed CLI's version is strictly older than `verified` (`compareVersions(installed, def.Verified) < 0`) and `hasUpgradeMethods(def)` is true, `gig doctor` keeps `version:<cli>` status `ok` and appends `; run gig clis upgrade <cli>`; missing `cli:<name>` rows append `; run gig clis install <cli>` when `hasInstallMethods(def)` is true (keeping existing `warn`/`fail` status).
**Why**: Matches `auth:<cli>`'s `; run <cmd>` hint pattern and preserves `gig doctor`'s contract that only newer or unreadable versions warn.
**Rejected**: Turning older versions into `warn` (breaks existing `doctor` semantics and tests).
*Introduced by*: 261219-r1w6-declarative-install-upgrade-facts
