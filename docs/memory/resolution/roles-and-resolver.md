---
type: memory
description: "Shipped and registered roles, shorthand-alias and near-miss refusal plus worker fallback for explicit role lookups, preset selection and flattening, session and worker defaults, lookup overrides, approval modes and effort warnings, resume and fork from a chat reference, command construction, and the fixed config root at $HOME/.config/gig."
---
# Roles and Resolver

**Domain**: resolution

## Overview

A role is a name for a job an agent does. The resolver turns a role plus optional one-lookup flags into a CLI, model, effort and ready-to-run argument lists, using the CLI definitions in [agent-cli-definitions](/resolution/agent-cli-definitions.md). It lives in `src/internal/resolve`; roles in `src/internal/roles`; the config root in `src/internal/config`. Nothing is kept between invocations: every answer is computed from files, flags and the working directory at call time (Constitution I). The resolver runs six steps: (1) classify the role, (2) select a preset, (3) flatten it through `extends`, (4) choose the CLI, (5) choose model and effort, (6) build the commands. Presets are described in [presets](/resolution/presets.md); the selection step is `src/internal/resolve/select.go`. Registered roles are in [role-registration](/resolution/role-registration.md), aliases that expand in the root shorthand are in [role-aliases](/resolution/role-aliases.md), and the hook stage of selection is in [context-hooks](/resolution/context-hooks.md).

## Requirements

### Requirement: Shipped roles
gig SHALL ship five roles in this order: `session` (who you talk to), `orchestrator` (who coordinates the work), `worker` (who does the work), `review` (who checks the work), `fast` (who does the small stuff). `orchestrator` is a kind of session. `review` and `fast` are kinds of worker. gig assigns the roles meaning only for resolution. Roles have no configurable parent field or strength scale. Tools may register further roles ([role-registration](/resolution/role-registration.md)). A role is *known* when it is shipped or registered by at least one tool. Role, CLI, preset, tool and hook names share one rule, `^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$` (`roles.ValidName`).

### Requirement: Unknown roles
`who`, `start` and `run` validate the role name before loading the lookup context. After loading, they SHALL refuse a well-formed unknown role that is an effective [shorthand alias](/resolution/role-aliases.md) with exit 2 and `unknown role "<alias>"; did you mean "<role>"? ("<alias>" is a gig shorthand)`. They next refuse an unknown role that is a [near miss](/cli/commands.md#requirement-near-miss-suggestions) of a known role with exit 2 and `unknown role "<typed>"; did you mean "<known>"?`. Candidates are `fast`, `orchestrator`, `review`, `session` and `worker` in that order, followed by registered names alphabetically. The checks run before the resolver selects a preset or starts a context hook; `run` returns before reading stdin. Both refusals print the registry loading warnings first, as for the near miss.

Every other well-formed unknown role passed to `gig who`, `gig start` or `gig run` reaches the resolver and uses worker fallbacks, as registered names do. The resolver warns `role "<R>" is not registered; resolving it as a worker` (stderr as `warning: …`, and in `warnings`) and reports `registered: false`. Known roles resolve directly and report `registered: true` without an unknown-role warning.

The unknown-role worker fallback requires a role argument to one of those commands. Shorthand `gig <word>` expands for a known role or an effective alias, refused as above by the explicit commands. An unknown first word that is neither exits 2 on the root's command-error path as an unknown command. See [root command dispatch and errors](/cli/commands.md#requirement-unknown-subcommand). (tsr2)

#### Scenario: Near miss of a known role
- **GIVEN** only the shipped roles
- **WHEN** `gig who sessni --json` runs
- **THEN** exit 2, stderr reports `gig: unknown role "sessni"; did you mean "session"?`, and stdout carries the `usage` error envelope

#### Scenario: Unknown role with no nearby name
- **GIVEN** only the shipped configuration and roles
- **WHEN** `gig who foo --json` runs
- **THEN** exit 0, stderr carries the warning, `result.registered` is `false`, and cli, model and effort are `claude`, `sonnet`, `high` (the worker's entry)

#### Scenario: Registered role
- **GIVEN** `foo` registered by a tool
- **WHEN** `gig who foo --json` runs
- **THEN** exit 0, no warning, `result.registered` is `true`, and cli, model and effort are the same worker values

#### Scenario: Alias is refused
- **GIVEN** no configuration
- **WHEN** `gig who quick` runs
- **THEN** exit 2, stderr `gig: unknown role "quick"; did you mean "fast"? ("quick" is a gig shorthand)`, empty stdout, and `gig quick` starts `fast`

### Requirement: Preset selection
Step 2 SHALL pick the first of: `--preset P`; the preset a context hook names ([context-hooks](/resolution/context-hooks.md)); the `preset` named in `~/.config/gig/config.yaml`; the `preset` named in the nearest repo `gig.yaml`; the shipped `claude`. The result is reported as `preset` in the decision. With `--preset`, no hook is started.

- An invalid `--preset` name is a usage error (exit 2) at preset selection. An undefined or unusable name is an operational error (exit 1) with `unknown preset "P" (known: <sorted usable names>)`. When a usable preset name is a near miss, the message inserts `; did you mean "<name>"?` before the list. The candidate list and command coverage are in [presets](/resolution/presets.md#requirement-unknown-preset-names). When a preset is unusable, the loader's warning gives the reason on stderr.
- A name in `config.yaml` or `gig.yaml` that is not a usable preset is skipped with `config.yaml names preset "x", which is not defined; skipped` (for the repo file the path replaces `config.yaml`), and the next source is tried. A hook that names such a preset is skipped the same way (`hook "h" names preset "x", which is not defined; skipped`) and the next hook is tried. Warnings are emitted only for sources actually tried: a `--preset` that wins hides the others, and a hook that wins hides `config.yaml` and `gig.yaml`.

#### Scenario: Lookup order
- **GIVEN** `--preset codex`, a hook answering `claude`, `config.yaml` naming `claude-codex-kimi` and `gig.yaml` naming `pi-gemini`
- **WHEN** `gig who worker --json` runs
- **THEN** the preset is `codex`; without `--preset` it is the hook's `claude`; without the hook it is `claude-codex-kimi`; without config it is `pi-gemini`; without the repo's preset it is `claude`

#### Scenario: Undefined name falls through
- **GIVEN** `config.yaml` naming `nope`
- **WHEN** `gig who` runs
- **THEN** exit 0, a skip warning on stderr, and the next source applies; `gig who --preset nope` exits 1

### Requirement: Flattening
Step 3 SHALL flatten the selected preset through `extends` (child over parent, per field) and read only the flattened result. The decision's preset is the selected preset's name.

### Requirement: CLI selection
For role `R`, the CLI is the first available value in this order: `--cli`, the flattened preset's `roles.R.cli`, the flattened preset's CLI for the fallback role, `claude`. The fallback is `session` for `orchestrator` and `worker` for `review`, `fast`, registered names and unknown names. For `session` and `worker`, only the role's own assignment is checked. The same rule supplies the fallback role for definition defaults.

A CLI with no valid definition is an operational error (exit 1). The message is `unknown CLI "C" (known: <sorted names>)`, with `; its definition <path> is invalid and was skipped` appended when an invalid user file is why it is missing.

#### Scenario: A preset splits session and worker CLIs
- **GIVEN** a preset `split` with `roles.session.cli: codex` and `roles.worker.cli: kimi`
- **WHEN** `gig who orchestrator --preset split` runs
- **THEN** it resolves to Codex. Adding `roles.orchestrator.cli: agy` to `split` makes it resolve to agy.

### Requirement: Model and effort
Model and effort are chosen independently. Each uses the first non-empty value from its flag, the flattened preset's `roles.R` field, and the selected CLI definition's entry. Only preset fields for `R` participate. The preset values apply when `--cli` is omitted or names the CLI that would resolve without the flag, including the implicit `claude` default. A flag that changes the CLI bypasses the preset's model and effort. `--model` passes through verbatim, as does `--effort` on a CLI that takes effort.

The definition supplies both defaults from `roles.R` when that entry exists. When the entire entry is absent, it uses the fallback role's entry, if present. The resolver and [preset write validation](/resolution/presets.md#requirement-write-validation) share `clis.Definition.RoleEntry` for this rule. Any field still empty uses the CLI's own default at launch. A partial `orchestrator` entry supplies only its own fields, and the `session` entry supplies defaults when the `orchestrator` entry is absent.

#### Scenario: Pinned worker model
- **GIVEN** a user preset `pin` with `extends: claude` and `roles.worker: { model: haiku }`
- **WHEN** `gig who worker --preset pin` and `gig who review --preset pin` run
- **THEN** the worker's model is `haiku` (from the `preset` layer) and the reviewer's is `opus` (claude's own review entry)

#### Scenario: `--cli` repeats the implicit CLI
- **GIVEN** a preset `implicit-claude` with `roles.orchestrator: { model: haiku, effort: low }` and no session or orchestrator CLI assignment
- **WHEN** `gig who orchestrator --preset implicit-claude --cli claude` runs
- **THEN** it uses `haiku` and `low` from the preset. Using `--cli codex` selects `gpt-6.3-astra` and `medium` from the Codex definition.

On the default preset (`claude`):

| Invocation | cli | model | effort |
|---|---|---|---|
| `gig who` / `gig who session` | claude | opus | high |
| `gig who orchestrator` | claude | sonnet | medium |
| `gig who worker` | claude | sonnet | high |
| `gig who review` | claude | opus | high |
| `gig who fast` | claude | sonnet | medium |
| `gig who session --cli codex` | codex | gpt-6.3-astra | high |
| `gig who orchestrator --cli codex` | codex | gpt-6.3-astra | medium |
| `gig who worker --cli codex` | codex | gpt-6.3-astra | high |
| `gig who review --cli codex` | codex | gpt-5.6-sol | xhigh |
| `gig who fast --cli codex` | codex | gpt-5.6-luna | low |

#### Scenario: Definition with only a session entry
- **GIVEN** a user definition `custom` with only `roles.session: { model: s, effort: low }` and a preset `pin` that extends `claude` and sets the session model to `haiku`
- **WHEN** `gig who orchestrator --preset pin --cli custom` runs
- **THEN** it uses `s` and `low` from the definition. If `custom` also defines `roles.orchestrator: { model: o }`, it uses `o` with empty effort.

#### Scenario: Definition with only a worker entry
- **GIVEN** a user definition with only `roles.worker: { model: w, effort: low }`
- **WHEN** the five shipped roles are resolved against it without preset model or effort pins
- **THEN** `worker`, `review` and `fast` resolve `w` and `low`, while `session` and `orchestrator` resolve an empty model and effort

### Requirement: Effort override warnings
For a non-empty `--effort`, the resolver SHALL check the resolved CLI's definition alone.

- When either `start` or `run` contains `{effort}`, the resolver substitutes the value verbatim wherever the placeholder appears. If `can.effort` is non-empty and omits the value, the resolver adds `CLI "<cli>" does not list effort "<value>" (lists: <a, b, c>); passing it through`, with levels joined by comma and space in definition order. A listed value or an empty list leaves the override silent.
- When neither command contains `{effort}`, the resolver clears the effort and adds only `CLI "<cli>" takes no effort; --effort ignored`, regardless of the list.

An effort supplied by a preset or the definition's role entry produces no effort warning. The resolver never reads the model cache or runs discovery. `who`, `start` and `run` print the warning as `warning: <text>` on stderr, with `start` printing it before launch. `gig who --json` also includes the warning text in `warnings` and exits 0 when the lookup succeeds.

#### Scenario: An unlisted effort on Claude
- **GIVEN** the shipped definitions and default preset
- **WHEN** `gig who review --effort ultra --json` runs
- **THEN** exit 0, `result.effort` is `ultra`, both command lists contain `--effort ultra`, and stderr and `warnings` carry `CLI "claude" does not list effort "ultra" (lists: low, medium, high, xhigh, max); passing it through`

### Requirement: Approval mode resolution
`resolve.Flags.Approval` (`--approval <bypass|ask|plan>`) is a one-launch override that is never saved in presets (Constitution VI).

- If `flags.Approval != ""` and is outside `clis.ApprovalModes` (`bypass`, `ask`, `plan`), `Resolve` (and `lookupRequest.resolve` before loading config) SHALL return a usage error (exit 2) naming the allowed modes.
- When `flags.Approval != ""`, if `def.Approval == nil`, `Resolve` SHALL return an operational error (exit 1): `CLI "<name>" does not declare approval modes`; if the mode is absent from `def.Approval.Modes`, it SHALL return an operational error (exit 1) naming the CLI and its supported `def.Can.Approval` modes. Otherwise `Decision.Approval = flags.Approval`, `Origin.Approval = LayerFlag`, and `Vars.Approval` holds that mode's arguments.
- When `flags.Approval == ""`, if `def.Approval != nil`, `Decision.Approval = def.DefaultApproval()`, `Origin.Approval = LayerCLI`, and `Vars.Approval` holds the default mode's arguments; if `def.Approval == nil`, `Decision.Approval = ""`, `Origin.Approval = ""`, and `Vars.Approval = nil`.
- `sources` records `FieldApproval` (`"approval"`) in `LayerFlag` when `flags.Approval != ""` and in `LayerCLI` with `def.DefaultApproval()` when `def.Approval != nil`.

### Requirement: Commands
`start` and, when the definition has `run`, `run` are substituted with `{model}`, `{effort}`, `{dir}` (basename of the working directory), `{role}` (the role as given, registered or not) and `{approval}`, applying the empty-placeholder drop and `{approval}` splice rules from [agent-cli-definitions](/resolution/agent-cli-definitions.md). When `def.Can.ACP` is true (`def.ACP != nil && len(def.ACP.Argv) > 0`), `Decision.Command.ACP` carries a cloned `def.ACP.Argv` (omitted from JSON when `can.acp` is false) and `Decision.ACPEnv` (`json:"-"`) carries `def.ACP.Env` for streaming launches. The decision also carries `prompt`, `env`, `can`, `skill_prefix`, `start_prompt` and, when a chat was named, `chat` from the definition. `gig who` shows the decision; `gig start` and `gig run` launch it ([commands](/cli/commands.md)).

### Requirement: Resume and fork
`gig who` and `gig start` SHALL accept `--resume <cli>:<id>` and `--fork <cli>:<id>`. The two are mutually exclusive, and `gig who --all` refuses either.

The chat's CLI SHALL act exactly as `resolve.Flags.CLI`, so the [replaced-CLI rule](#requirement-model-and-effort) keeps a preset's model and effort only when the role already resolves to that CLI; otherwise the chat CLI's own role defaults apply, and explicit `--model`/`--effort` still win. `--cli X` together with `--resume`/`--fork` is accepted when `X` is the chat's CLI and is a usage error when it names another.

Checks run in this order:

1. flag presence, mutual exclusion, the reference shape (colon, non-empty sides, CLI-name syntax), the hard id floor, and the `--cli` conflict — usage errors (exit 2) before any filesystem access;
2. gig's configuration — exit 1 when `$HOME` is unusable;
3. after the definitions load, an unknown CLI, or an id failing the definition's `chat.id` or the reader's guard — exit 2, before any chat store is touched;
4. a CLI without `chat.resume`/`chat.fork` — exit 1 naming the CLI and the capability.

gig SHALL NOT check that the chat exists: resolution never touches chat stores (Constitution III). The substituted resume or fork arguments are appended to the substituted `start` argv, before any `-- extra` arguments. `result.chat` echoes the reference; `command.run` is unchanged.

#### Scenario: A preset resolves elsewhere
- **GIVEN** a preset whose worker is codex
- **WHEN** `gig who worker --resume claude:<id> --json` runs
- **THEN** the start command is claude's, ends in `--resume <id>`, and uses claude's worker model

### Requirement: Config root
The config root SHALL be `$HOME/.config/gig`. `$XDG_CONFIG_HOME` is never read and `os.UserConfigDir` is never called (toolkit config-home standard). An unset or empty `$HOME` makes every command that needs the root exit 1 with `gig: $HOME is not set; cannot locate config (~/.config/gig)`. Under the root `clis/`, `presets/`, `roles.d/`, `context.d/` (with fallback to legacy `hooks.d/`), `events.d/`, `mcp.d/` and `config.yaml` are read (`context.d/` and `hooks.d/` only by lookups, `gig doctor` and the `gig context` / `gig hook` commands); a repo's `gig.yaml` is read from the working directory upward.

#### Scenario: XDG ignored
- **GIVEN** `$HOME=/tmp/h`, `$XDG_CONFIG_HOME=/tmp/x` and a valid `/tmp/x/gig/clis/zzz.yaml`
- **WHEN** `gig clis --json` runs
- **THEN** `zzz` is not listed, and a file at `/tmp/h/.config/gig/clis/yyy.yaml` is

## Design Decisions

### Unlisted one-launch efforts pass through with a warning
**Decision**: The resolver warns about an unlisted `--effort` on a CLI that takes effort and lists levels. The value passes through verbatim. Preset writes apply the [stored effort rules](/resolution/presets.md#requirement-write-validation).
**Why**: A CLI's effort list can be out of date, so a launch should still reach the CLI (Constitution III). A saved typo would affect every later launch, so writes refuse it when the CLI lists efforts and neither source offers the value.
**Rejected**: Refusing on lookup would let an outdated list block a launch. Consulting the model cache during lookup would make warnings depend on droppable state.
*Introduced by*: 261203-4z3w-effort-checks-warning-preset-writes

### `orchestrator` is a shipped role that follows `session`
**Decision**: A coordinating chat has its own shipped role. It follows the session's CLI by default and can use separate model and effort defaults from that CLI's definition.
**Why**: Coordination needs a lower-cost default than the general-purpose session. Following the session's CLI keeps the chat on the same tool when a preset moves implementation to a different CLI.
**Rejected**: `worker` uses implementation settings, and a registered role follows the worker's CLI by default. Sharing `fast` would couple the chat's settings to unattended runs.
*Introduced by*: 261203-tuht-ship-orchestrator-role

### The contract vocabulary keeps one role name; aliases are shorthand-only
**Decision**: The fifth shipped role is `fast`, and every contract surface — `who`, `start`, `run`, presets, JSON and `gig role ls` — accepts that one name. Words such as `quick`, `research` and `think` are [shorthand aliases](/resolution/role-aliases.md) that expand only in the root `gig <word>` form; the explicit commands refuse an alias and name the role it means. Aliases appear in no preset, and gig carries no migration of stored names.
**Why**: `fast` is fab's name for the role, so tools keep one vocabulary while a person at a terminal can use a synonym. Confining aliases to the typing layer keeps the JSON and preset contract single-vocabulary.
**Rejected**: Resolver-level aliases would bring two vocabularies into presets and JSON. Removing aliases entirely leaves the terminal user to remember the role name.
*Introduced by*: 261204-x6iy-rename-quick-role-fast
*Introduced by*: 261206-7e84-role-shorthand-aliases

### The shipped `claude` preset is the only built-in
**Decision**: No assignment is hard-coded in the resolver; when no source names a preset, the shipped `claude` preset is read like any other.
**Why**: One code path for every lookup, and a `preset` layer that always has a real preset behind it.
**Rejected**: A separate built-in map — it would duplicate the shipped preset and drift from it.
*Introduced by*: 261201-s9gn-presets-extends-preset-commands

### An undefined source skips, an undefined `--preset` fails
**Decision**: A stale name in `config.yaml` or `gig.yaml` warns and falls through to the next source; a `--preset` the caller typed exits 1.
**Why**: A stored name can go stale without the caller noticing and must not stop an agent from starting (Constitution III); a flag is an explicit request and a typo should be told.
**Rejected**: Failing on a stale stored name — a deleted preset would break every lookup in that scope.
*Introduced by*: 261201-s9gn-presets-extends-preset-commands

### Explicit role lookups can resolve unknown roles as workers
**Decision**: `who`, `start` and `run` refuse an unknown role that is a near miss of a known role with a suggestion and exit 2. Every other well-formed unknown role passed to those commands resolves with worker rules and a warning. (k9eh) (tsr2)
**Why**: Refusing typos avoids starting the wrong agent. The worker fallback lets tools use role names before registering them (Constitution III).
**Rejected**: Refusing every unknown role blocks tools that use unregistered names. Warning on a near miss while keeping the fallback lets the wrong agent start.
*Introduced by*: 261203-lc1o-near-miss-names-suggestions

### Fixed config root
**Decision**: The config root is computed from `$HOME` alone.
**Why**: Constitution VI and the toolkit config-home standard — one location every UI and process agrees on, with no environment-variable overrides.
**Rejected**: Honoring `$XDG_CONFIG_HOME` — the same user would see different config in different processes.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who
