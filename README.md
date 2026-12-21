# gig

> Part of [HexoKit](https://hexokit.com) — see all projects there.

[![CI](https://github.com/shllai/gig/actions/workflows/ci.yml/badge.svg)](https://github.com/shllai/gig/actions/workflows/ci.yml)

The agent CLI facts. `gig` is the one place that answers "which agent CLI,
model and effort plays this role, here?", knows how to start that agent, and
holds every other fact the toolkit needs about each CLI — the process it runs
as, where it loads skills, what its screen looks like, where its chats live,
how to resume or fork one, and the version those facts were checked against —
so that tools and people ask the same question the same way.

**Status: lookup, presets, launching, hooks, roles, models, chats and lifecycle events.** `gig who`
answers the question, `gig clis` lists the agent CLIs it knows, `gig models`
summarises the models each one offers (`gig models <cli>` lists them),
`gig preset` manages the presets that assign them to roles, `gig start` and `gig run` launch the agent, `gig context` (alias `gig hook`) registers
the context providers that name a preset for where you are, `gig hooks` (alias `gig events`) installs
the lifecycle hooks a tool registers in each CLI's own config, and `gig role`
lets a tool register the roles it uses. The design is in
[`fab/plans/`](https://github.com/shllai/gig/tree/main/fab/plans).

## Why

Running agents keeps raising one question about which agent to use for a role
and how to start it. Today the answer is split. [fab-kit](https://github.com/shllai/fab-kit)
holds the launch table, roles and presets; [HexoKit](https://github.com/shllai/hexokit)
holds the per-group and per-workspace choices and has to reach into fab's
config to use them. `gig` takes that question out of both.

## What it owns

Built so far:

- **A table of agent CLIs:** how to start each one, interactively or headless,
  how it takes a model and an effort level, its display metadata (`meta`),
  canonical config home (`home`), instruction and custom command paths
  (`instructions`, `commands`), non-secret auth readiness and login command
  (`auth`), the process it runs as, where it loads skills from, what its screen
  shows and the version those facts were checked against, and where its chats
  live and how to resume or fork one.
  Seven ship in the binary (`agy`, `claude`, `codex`,
  `copilot`, `kimi`, `opencode`, `pi`); files in `~/.config/gig/clis/` add
  more or replace a shipped one.
- **Auth readiness:** `gig auth status [cli] [--json]` checks whether known CLIs
  are signed in or ready (`ready`, `unauthenticated`, `not_installed`,
  `unknown`) using non-secret `env`, `os.Stat` file, and exit-code-only `argv`
  probes without ever reading credentials or echoing output (Constitution VII),
  and never runs on the resolve path (`who`, `start`, `run`). `gig doctor` also
  emits non-fatal `auth:<cli>` rows for installed active-roster CLIs.
- **Chats:** `gig chat path <cli>:<id>` prints where one conversation lives and
  `gig chat ls` lists recent ones newest first, with the directory each started
  in and whether a live process still holds it. `gig chat stats <cli>:<id>`
  reports how full a chat's context is (tokens used, capacity, output tokens,
  model, generation speed where the CLI records it). gig locates chats and never
  prints their content (Constitution X); stats reads only token, model and
  timing numbers from the end of a chat; an OpenCode chat, which has no
  per-chat file, is written by OpenCode's own sanitizing export to a private
  file under gig's state home; a later export removes such files once they
  are past an hour. `--resume <cli>:<id>` and
  `--fork <cli>:<id>` on `gig who` and `gig start` reopen or branch a chat with
  the CLI that wrote it.
- **Lifecycle hooks:** each definition maps its CLI's native hook events onto
  gig's moments (`session_start`, `turn_start`, `tool_start`, `tool_end`,
  `waiting`, `idle`, `session_end`, `compact`, `subagent_start`, `subagent_end`).
  Bare `gig hooks install [--adopt <tool>]` (legacy alias `gig events`)
  alongside `gig mcp install` are the only commands that write into another tool's
  configuration: `gig` installs a single `gig-events:gig` relay entry per moment
  invoking `gig hooks emit`, leaving other tools' and the person's entries
  untouched, while consumers register via `gig hooks subscribe --by <tool> -- <argv…>`
  in `~/.config/gig/subscribers.d/<tool>.yaml` with zero agent CLI config edits.
  When an agent fires a hook, stateless `gig hooks emit` normalizes per-CLI
  payloads and ancestor process PIDs into a schema-1 JSON event and fans it out
  concurrently (5 s timeout, always exit 0) to matching subscribers. Legacy
  `gig hooks install --by <tool> -- <argv…>` remains supported. `gig hooks status`
  reports CLI hook states and registered subscribers, and bare `gig hooks rm`
  (or `rm --by <tool>`) removes only that tool's entries.
- **Shipped roles** are `session`, `orchestrator`, `worker`, `review` and `fast`,
  each with model and effort defaults per CLI. By default, `orchestrator` follows
  the session's CLI, while `review` and `fast` follow the worker's CLI. A tool
  can register more roles with `gig role add <name> --by <tool>` (stored in
  `~/.config/gig/roles.d/<tool>.yaml`). Shipped role names and gig command names
  cannot be registered. Presets can assign registered roles and lookups resolve
  them without a warning. In `who`, `start` and `run`, a near miss of a known
  role is a usage error with a suggestion, and so is a shorthand alias such as
  `quick`, naming the role it means. `gig quick` is that shorthand (it starts
  `fast`); `gig alias` lists and edits the aliases. Other unknown roles warn
  and resolve as a `worker`.
- **Presets, the only saved choice:** a preset assigns a CLI, model and effort
  to roles and may `extends` another. Six ship (`antigravity`, `claude`, `codex`,
  `claude-codex-kimi`, `opencode-muse`, `pi-gemini`); yours live in
  `~/.config/gig/presets/`. A scope stores just a preset name:
  `~/.config/gig/config.yaml` for the machine, and a repo's `gig.yaml` (which
  may also define presets). The order is `--preset`, then a context hook, then
  `config.yaml`, then `gig.yaml`, then the built-in `claude`.
- **Context providers:** `gig context add <name> -- <command> [args...]` (legacy
  alias `gig hook`) registers a command (`~/.config/gig/context.d/<name>.yaml`,
  with transparent fallback to legacy `~/.config/gig/hooks.d/<name>.yaml`) that
  `gig who`, `start` and `run` run when no `--preset` is given. It reads
  `{"role", "cwd"}` as JSON on stdin and prints
  `{"preset": "<name>", "source": "<one line>"}` or selects the built-in preset
  with `{"builtin": true, "source": "<one line>"}`. Providers run in name order,
  the first usable answer wins, and each gets 300 ms. A provider that fails,
  times out or prints nothing usable is skipped (with a warning, except when it
  has nothing to say), so it can never stop an agent from starting.
- **One lookup that other tools call:** `gig who <role> --json` prints a
  versioned JSON envelope with the CLI, model, effort, the start and run
  commands, and where each value came from. Use `gig who --all` for the roster
  in the current directory. Bare `gig` prints that roster when any stream is
  redirected or the terminal cannot show the menu.
- **Role menu:** On a terminal at least 60 columns wide (and tall enough for
  the roles), bare `gig` opens the role picker; a smaller window gets the roster
  and a line saying what size the menu needs. Use ↑/↓ for
  roles and ←/→ for presets. Press `m` to pick a model, `e` to cycle effort,
  and `x` to clear the selected role’s changes. Enter starts the shown command.
  Press `q` or Esc to leave the roster in scrollback.
- **Launching:** `gig <role>` is shorthand for `gig start <role>` when the role
  is known. `gig start [role]` replaces the gig process with the agent's
  interactive command in the current directory. `gig run [role] [prompt]` takes
  a prompt as a second argument after the role or from stdin and passes through
  the headless command's output and exit code. Both resolve as `gig who` does,
  take the same flags, and append everything after `--` to the agent's arguments.
  gig runs the CLI directly from your `PATH`. To load shell rc exports from a
  non-interactive caller, run gig under `$SHELL -i -c`. A definition's `env` references
  (`NAME: "$OTHER"`) are read from your environment, and an unset one fails the
  launch, naming the variable.
- **Model discovery:** `gig models` prints one summary row per CLI: how many
  models it offers, the one it defaults to and where the answer came from.
  `gig models <cli>` lists that CLI's models and the efforts each accepts, and
  `--json` carries every model, for a settings page to offer as choices. A
  definition's `discover` key says how a CLI is asked (one of the built-in
  readers for `claude`, `codex` and `kimi`, or a command of your own that prints
  JSON); the answer is cached for 24 hours in `$XDG_STATE_HOME/gig/` (default
  `~/.local/state/gig/`) and `--refresh` asks again. `--cached` reads models from
  the cache and CLI definitions without running discovery or writing the cache.
  Definition models are always listed. Failed discovery warns and can use an
  older matching cache entry. `gig who`, `start` and `run` never discover and
  never read the cache.
- **Validated preset writes.** `gig preset put` replaces a preset from JSON on
  stdin, and `gig preset put <name> --check` validates and previews it without
  saving. `gig preset set` edits one field. `gig preset cp <from> <to> --description <text>`
  copies a preset with the given description. Writes save atomically.
  `gig preset show <name> --json` and successful preset edits return the raw
  preset, `editable`, resolved role picks (`applies`) and the effort choices
  (`options`). For CLIs that declare `can.effort`, the choices include those
  levels and any additional levels for the role's model in the cached model list
  (`gig models`). Field-specific refusals include `error.field`.

`gig` reads no preference from environment variables (the model cache's state
directory and the toolkit's [telemetry](#telemetry) switch aside). One-launch overrides are `--preset` (`-p`), `--cli` (`-c`),
`--model` (`-m`) and `--effort` (`-e`). `--effort` passes through on a CLI that
takes effort. Gig warns on unlisted values only if the CLI lists effort
levels.

## Install

```sh
curl -fsSL https://shll.ai/install | sh -s -- gig
```

Installs gig (and the `shll` toolkit manager) directly from GitHub Releases into
`~/.local/share/shll/bin` — no Homebrew or `sudo` required. If you already have
`shll`, `shll install gig` does the same, and `gig update` upgrades it later.
See [the install guide](docs/site/install.md) for building from source, and
[hexokit.com](https://hexokit.com) for the whole toolkit.

The [shell completion guide](docs/site/install.md#shell-completion) covers zsh,
bash and fish. The [agent CLI matrix](docs/site/clis.md) lists, per shipped CLI,
its binary and process names, headless form, prompt delivery, efforts, skill
directories, chat facts and the version its facts were verified against.

## Commands

```bash
gig                          # role menu on a terminal, plain roster otherwise
gig who --all                # every known role with its preset and source
gig who                      # the session role: CLI, model, effort and where each came from
gig who review -c codex      # one-launch override
gig who worker --preset claude-codex-kimi   # resolve against a preset for this lookup
gig who worker --json        # schema-1 JSON envelope for tools
gig start                    # replace gig with the session agent, interactive
gig review                   # shorthand for gig start review
gig quick                    # shorthand alias: the same as gig start fast
gig start worker --preset claude-codex-kimi -- --resume   # extra args after -- go to the agent
gig run fast "fix the typo"           # headless with a prompt argument
echo "fix the typo" | gig run fast    # headless: prompt on stdin, the agent's output and exit code out
gig clis                     # every agent CLI definition with an INSTALLED column
gig clis --json --full       # every fact about every CLI in one read
gig clis show codex          # one definition, flattened through extends
gig auth status              # non-secret auth readiness and login commands
gig skills dirs              # where each installed CLI loads skills from
gig chat path claude:6f1c…   # where that conversation is stored
gig chat ls --cwd .          # conversations started here, newest first
gig chat stats claude:6f1c…  # how full that conversation's context is
gig who worker --resume claude:6f1c… --json   # reopen one, with the CLI that wrote it
gig start --fork codex:01J…  # branch one
gig hooks ls                 # which CLIs report lifecycle moments, and to whom (alias: events)
gig hooks install            # install gig's relay hook into installed agent CLI configs (--adopt <tool> migrates)
gig hooks subscribe --by hexokit -- xk agent hook --gig-event   # subscribe to normalized events (subscribers.d/)
gig hooks unsubscribe --by hexokit                               # unsubscribe without touching agent CLI configs
gig hooks status             # CLI hook install state and subscriber runnability
gig hooks rm                 # remove gig's relay hooks (or --by <tool> for legacy installs)
gig doctor                   # check the local setup and see which preset applies here
gig preset ls                # every preset, its source, and the machine default
gig preset use codex         # make a preset the machine default (use --clear to unset)
gig preset cp claude-codex-kimi mine && gig preset set mine review.cli claude
gig preset show mine         # one preset as written
gig preset mv mine team      # also: put, unset, rm
gig role ls                  # shipped roles, then the ones tools registered
gig role add triage --by fab # register a role for a tool (rm removes it)
gig alias ls                 # shipped and user aliases, with their source
gig alias add plan orchestrator  # add a word (rm disables a shipped one)
gig context add hexokit -- xk gig-context   # a context provider: argv after -- (alias: hook)
gig context ls               # context providers in the order they run (also: rm)
gig completion zsh           # print the zsh completion script
```

Also `gig --version`, `gig skill` and `gig update`. Exit codes: `0` success, `1`
operational failure, `2` usage error; `start` and `run` exit with the agent's
own code once it runs. `gig -h` and `gig <command> -h` list every command and
flag, as does the generated
[command reference](https://hexokit.com/gig/commands/).

## Telemetry

`gig` makes no network request for telemetry. On a day it launches an agent, a
released `gig` records once, in a local file, that it was used, and starts
`shll telemetry flush` in the background. That command sends one ping: gig's
name and version, the machine's OS and CPU type, how gig was installed, and a
random ID shared by the HexoKit tools on that machine. No names, paths,
commands, prompts or content are recorded or sent. On a machine with no `shll`
(or one too old to know the command) and no running HexoKit daemon, the use is
recorded and never sent. A build that is not a release records nothing, and
nothing is recorded when `CI` is set.

`gig` records a use only where it launches an agent: `gig start`, `gig run`,
the `gig <role>` shorthand and a choice in the role menu, and only after the
role has resolved and the launch has passed its checks. `gig who` and every
other command that answers a question record nothing and start nothing for
telemetry, so a tool that asks gig who plays a role is never slowed by it.
Recording is a small write to `~/.local/state/shll/telemetry/gig.json` (under
`$XDG_STATE_HOME` when that is set). It cannot fail a launch or hold one longer
than 300 ms, and the agent starts the same with or without `shll`. The uploader
is started on the first launch of a UTC day, and again after 15 minutes while
that day's use is still unsent. A use that is not sent on its own UTC day is
dropped.

The first launch from a terminal on a machine prints a notice on stderr instead
of recording, and nothing is recorded or sent until 24 hours after that notice.
`shll telemetry disable` turns telemetry off for every HexoKit tool on the
machine, and so does `DO_NOT_TRACK=1`. The public numbers are at
[telemetry.hexokit.com](https://telemetry.hexokit.com), and the
[telemetry contract](https://github.com/shllai/shll-cli/blob/main/src/telemetry/contract-v1.md)
lists every field of the ping.

## Development

```bash
just build   # bin/gig
just test    # go test ./...
```

## License

MIT
