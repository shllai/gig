# Project Context

## Overview

`gig` is the agent CLI facts for the HexoKit toolkit: the one place that answers "which agent CLI, model and effort plays this role, here?", knows how to start that agent, and holds every other fact the toolkit needs about each CLI. It exists so that `fab` (fab-kit) and `hexokit` stop each holding part of that answer.

The first cut is built and released (`v0.2.0`, in the Homebrew tap and the `shll` roster). It ships:

- **Lookup**: `gig who [role]` resolves a role to a CLI, model, effort and the start and run commands, with where each value came from.
- **Launching**: `gig start [role]` replaces gig with the agent's interactive command; `gig run [role]` runs it headless on a prompt from stdin, and `--stream` emits uniform schema-1 NDJSON events (via `internal/acp` when `acp.argv[0]` is on `PATH`, or headless CLI fallback otherwise).
- **Agent CLI definitions**: `gig clis`, `gig clis show`. Seven ship in the binary (`agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi`); user files add or replace them. Definitions also hold display `meta`, canonical `home`, `instructions`, `commands`, non-secret `auth` readiness/login facts, and optional local non-secret `quota` facts.
- **Auth readiness & local quota**: `gig auth status [cli] [--json]` checks non-secret `env`, `os.Stat` file, and exit-code-only `argv` probes via `internal/auth` (never called on `who`/`start`/`run`), and `gig doctor` emits non-fatal `auth:<cli>` rows for installed active-roster CLIs. `gig quota [cli] [--json]` reads strictly local non-secret quota snapshots (`codex` rollout `rate_limits` or user `quota.argv`) via `internal/quota` (never called on `who`/`start`/`run`).
- **Presets**: every `gig preset` subcommand (`ls`, `show`, `use`, `cp`, `mv`, `rm`, `set`, `unset`, `put`). Six ship (`antigravity`, `claude`, `codex`, `claude-codex-kimi`, `opencode-muse`, `pi-gemini`).
- **Roles**: five shipped (`session`, `orchestrator`, `worker`, `review`, `fast`), plus `gig role ls|add|rm` for the roles tools register.
- **Context hooks**: `gig hook ls|add|rm`. A hook names the preset for where you are.
- **Model discovery**: `gig models [cli]`, cached for 24 hours (including `discover: { reader: acp }` for `copilot` and `opencode`).
- **Chats**: `gig chat path <cli>:<id>` and `gig chat ls` locate an agent CLI's conversations without reading them, and `gig chat stats <cli>:<id>` reports the latest turn's token use plus cumulative session totals (turns, tokens, duration, native/offline estimated USD cost) from numeric metadata only; `--resume`/`--fork` on `who` and `start` reopen or branch one.
- **MCP**: `gig mcp ls|status|install|rm` inspects MCP server configurations (redacting secret values) and safely manages `_gig_owner`-marked server entries across CLIs (`mcp.d/<tool>.yaml` records, `mcp:<cli>` doctor checks).
- **Toolkit plumbing**: `gig skill`, `gig update`, `gig --version`, the hidden `help-dump`.

Plans are in `fab/plans/sahil/`. `26-12-01-gig-first-cut.md` is the specification of what is built ("Reference: the contracts"); `26-12-03-gig-quality-of-life.md` is the work in progress and wins where the two disagree. Changes are developed tests first (Constitution IX).

## Tech Stack

- **Language**: Go (module root `src/`, module path `github.com/sahil87/gig`)
- **CLI framework**: `github.com/spf13/cobra`
- **Config format**: YAML (`gopkg.in/yaml.v3`)
- **Testing**: Go stdlib `testing`; command tests build the binary and run it against a temporary `$HOME` and fake agent CLIs on a temporary `PATH`
- **Build**: `just` recipes that delegate to `scripts/`

## Repository Layout

```
src/
  cmd/gig/          # main.go + one file per command; lookup.go is the path who, start and run share;
                    # skill.md is an embedded copy
  internal/
    acp/            # stateless ACP v1 stdio JSON-RPC 2.0 client and schema-1 NDJSON StreamWriter
    auth/           # non-secret auth readiness checker (env -> os.Stat -> 3s isolated io.Discard argv)
    chats/          # locate and list an agent CLI's chats: per-CLI readers, live detection, the OpenCode export
    clis/           # agent CLI definitions: load, validate, flatten `extends`, substitute placeholders; shipped/*.yaml
    config/         # the config root (~/.config/gig), config.yaml, atomic file writes
    envelope/       # the schema-1 JSON envelope and the typed error that carries an exit code
    hooks/          # context hooks: hooks.d files, running them with the 300 ms limit
    launch/         # builds the agent's argv and env, finds the binary, execs it (start) or runs it (run)
    mcp/            # MCP config inspection & _gig_owner-marked install/rm/status across json-map, toml-table, opencode-json
    models/         # model discovery for `gig models`: per-CLI readers, merge with the definition, 24 h cache
    presets/        # presets: load, flatten, validate, write; the repo's gig.yaml; shipped/*.yaml
    proc/           # what the child-process runners share (exit status, process-group isolation)
    quota/          # strictly local non-secret quota readers (codex rollout rate_limits, bounded argv)
    render/         # human (non-JSON) output
    resolve/        # the resolver: picks the preset, then the role's CLI, model and effort
    roles/          # the five shipped roles, the name rule, the roles.d registry
    toolkit/        # help-dump builder, exit codes
    update/         # `gig update` (Homebrew self-update)
docs/
  demos/            # committed transcript commands (.demo) and VHS tapes (.tape)
  site/             # published pages: install.md, skill.md (canonical skill bundle)
  specs/            # design intent, human-written
  memory/           # what was built, maintained by fab hydrate (domains: cli, resolution)
  wiki/             # design studies (HTML)
fab/plans/sahil/    # plans for the operator
scripts/            # build.sh, demo.sh, install.sh, release.sh, sync-skill.sh
.github/            # ci.yml, release.yml
```

## Conventions

- Each command is an `xxxCmd() *cobra.Command` constructor registered in `main.go`; commands return errors from `RunE`. Commands parse flags and call into `internal/`; logic lives there (Constitution VIII).
- Exit codes are the constants in `internal/toolkit/exit.go`.
- `docs/site/skill.md` is the canonical skill bundle. `just sync-skill` copies it to `src/cmd/gig/skill.md` for embedding, and a test fails if the two differ.
- Stdout is data, stderr is diagnostics. Anything a tool parses is the schema-1 JSON envelope (`--json`).
- Resolving a role (`who`, `start`, `run`) never discovers models, never reads the model cache and never touches the network (Constitution III).
- gig makes no network request for telemetry, and a test fails if its binary links `net/http` or `crypto/tls`. Where it launches an agent (`start`, `run`, the `gig <role>` shorthand, a menu choice), after the role has resolved, `startPing` in `src/cmd/gig/telemetry.go` has the toolkit's telemetry library record the use in a local file and start `shll telemetry flush` in the background, which sends it. Without shll (or a running HexoKit daemon) the use is recorded and never sent. A command that answers a question records nothing and starts no uploader (Constitution § Usage Telemetry).
- Tests never send a real ping and never start a real `shll`. Cases that upload run gig in a child copy of the test binary, where the upload runs in-process against a local collector, with a temporary `HOME` for the child's whole life. Tests that run a release-stamped binary use a temporary `HOME` and either `DO_NOT_TRACK=1` or a `PATH` with a fake `shll` or none.
- `just demo` cannot show what gig records for telemetry: its rig has a fresh `HOME`, where the notice has not been shown, so no build records a use there. A change to that takes `No evidence:` and names the telemetry tests that were run.
- Tests never read or write the real `~/.config/gig/` or `~/.local/state/gig/`.

## Commands

- `just build`, `just test`, `just local-install`, `just sync-skill`
- `just demo <name> [--before [<ref>]]` generates PR evidence.
- `just release [patch|minor|major]` tags and pushes; CI builds the release and creates the GitHub Release. Releasing is the user's action.

**PR evidence** follows the toolkit's `pr-evidence` standard (`shll standards pr-evidence`), and `just demo` implements its recipe interface. gig's demos are committed `docs/demos/<name>.demo` command lists for transcripts and `docs/demos/<name>.tape` for VHS recordings. Each pass runs with a temporary `HOME` and fake agent CLIs. With `--before`, the same demo also runs against the merge-base build in a detached worktree; the base branch comes from `fab resolve --base-branch`, falling back to `origin/main` and then `main`. Pass a ref after `--before` to select a different base. Recording prerequisites are in the constitution's § PR Evidence.

| The diff… | Evidence |
|---|---|
| Changes what a command prints, including stdout, stderr, exit codes or help | Run `just demo <name> --before` with a `docs/demos/<name>.demo` transcript. |
| Changes the role menu opened by bare `gig` | Run `just demo menu --before` with `docs/demos/menu.tape`. |
| Changes shell completion | Record Tab behavior in `docs/demos/<name>.tape` and run `just demo <name> --before`. |
| Changes how `gig start` hands over to an agent | Record the handover to the fake agent in `docs/demos/<name>.tape` and run `just demo <name> --before`. |

A change with no observable effect, an incomplete run, and attachments follow the standard.

## Related repos

- `shllai/fab-kit`: a consumer. `fab` resolves and starts agents through gig.
- `shllai/hexokit`: a consumer. Its spawn path and Settings > Agents page read and write through gig, and it registers a context hook.
- `shllai/shll-cli`: the toolkit manager (gig is in its roster) and the source of the standards this repo follows.
