---
type: memory
description: "Context provider registration and execution (context.d/ with legacy hooks.d/ fallback, gig context / gig hook alias), including per-role lookups, named and built-in preset answers, precedence, timeouts, warnings, outcome records, source reporting and the gig doctor Here section."
---
# Context Hooks

**Domain**: resolution

## Overview

A context hook is a command a tool registers so that gig can ask which preset applies to a role when the preset override is empty or omitted. It is how a caller such as hexokit says "this tab, group or workspace uses preset X" through a generic input (Constitution IV) without an environment override (Constitution VI). A hook is one source in resolver step 2, between `--preset` and `config.yaml` ([roles-and-resolver](/resolution/roles-and-resolver.md)). Loading, running and file helpers live in `src/internal/hooks`. The resolver calls the `HookRunner` interface in `src/internal/resolve`, and the command layer supplies the runner. Hook management and the `hook` source layer are documented in [commands](/cli/commands.md) and [json-envelope](/cli/json-envelope.md).

## Requirements

### Requirement: Context provider files
A context provider SHALL be a file `~/.config/gig/context.d/<name>.yaml` (with transparent read-time fallback to legacy `~/.config/gig/hooks.d/<name>.yaml` for any `<name>` not present in `context.d/`), one provider per file, the file stem being the provider name (`roles.ValidName` rule). The only key is `argv`, a non-empty list of strings whose first element is non-empty:

```yaml
argv: [xk, gig-context]
```

Any other key is ignored with `<path>: key "x" ignored`. A file that does not parse, has no usable `argv`, or whose stem is not a valid name is skipped whole with `skipping <path>: …`. Reading is fail-open (Constitution III), a missing directory is treated as empty, and `context.d/` takes precedence over `hooks.d/` on name collision. `hooks.Set` tracks `ContextWarnings` and `DirError` separately from `LegacyNames`, `LegacyWarnings`, and `LegacyDirError` while exposing the combined `Warnings` list to lookup and `ls` callers. Bare `gig`, `gig who` in either mode, `gig start`, `gig run`, `gig doctor` and `gig context ls` (alias `gig hook ls`) load registrations. `gig context add` (`gig hook add`) atomically writes `context.d/<name>.yaml` and best-effort removes any legacy `hooks.d/<name>.yaml` duplicate; `gig context rm` (`gig hook rm`) removes from both `context.d/` and `hooks.d/`, exiting 1 only when absent from both.

#### Scenario: Malformed provider file
- **GIVEN** `context.d/x.yaml` containing `argv: []`
- **WHEN** `gig who` runs
- **THEN** exit 0, a warning names the file, and resolution continues without that provider

#### Scenario: Legacy `hooks.d/` fallback and migration
- **GIVEN** `~/.config/gig/hooks.d/hexokit.yaml` with no `context.d/` directory
- **WHEN** `gig context ls` or `gig who` runs
- **THEN** `hexokit` loads and executes from `hooks.d/hexokit.yaml`
- **AND WHEN** `gig context add hexokit -- xk gig-context` runs
- **THEN** `context.d/hexokit.yaml` is written and `hooks.d/hexokit.yaml` is removed

### Requirement: When hooks run
Hook execution SHALL be limited to single-role `gig who`, `gig start` and `gig run` lookups and the roster lookups from `gig who --all`, bare `gig` and `gig doctor`. A roster runs the hook stage once per role in order (`session`, `orchestrator`, `worker`, `review`, `fast`, then registered roles by name), with that role in the request. A non-empty `--preset` skips hook execution for every role. An omitted preset or `--preset=` enables it. Doctor runs the roster's hooks when the working directory is available.

Bare `gig` resolves the roster before checking the terminal. The [role menu](/cli/menu.md) uses those decisions for `here`. Each named preset tab resolves with an explicit preset on first visit. Navigation, previews and the model picker start no hooks. Enter starts a fresh `gig start` lookup for the selected role. On `here`, that lookup runs the hook stage again. On a named tab it passes the explicit preset and skips hooks.

For each role, hooks run sequentially in byte-wise name order, each at most once with its own time limit. The first answer naming a usable preset ends the hook stage for that role. Preset precedence is `--preset`, hooks, `config.yaml`, the nearest `gig.yaml`, then the shipped `claude`. Every eligible lookup asks the hooks afresh.

#### Scenario: First usable answer wins
- **GIVEN** hooks `a` and `b` that both answer, and `config.yaml` naming `codex`
- **WHEN** `gig who worker --json` runs
- **THEN** `a`'s preset is selected and `b` never starts; with `--preset claude` neither starts

### Requirement: Invocation contract
Each hook SHALL be executed directly from its `argv` (`argv[0]` found on the caller's `PATH`, no shell) with the caller's full environment and working directory. Its stdin is exactly one JSON object and a newline, `{"role": "<R>", "cwd": "<absolute working directory>"}`, where `<R>` is the role as given (`session` by default). Its stderr is discarded; gig prints no environment value. At most 64 KiB (`hooks.MaxOutput`) of stdout is read; more is invalid output.

#### Scenario: Context received
- **GIVEN** a hook that records `$GIG_TEST_MARK`, `pwd` and stdin
- **WHEN** `gig who review` runs from directory `D` with `GIG_TEST_MARK=m`
- **THEN** the hook saw `m`, `pwd` equal to `D`, and stdin `{"role":"review","cwd":"D"}`

### Requirement: Time limit
Each hook SHALL be limited to 300 ms (`hooks.Timeout`), measured from start. The hook runs in its own process group (`Setpgid`); on expiry the whole group is killed, and waiting for its pipes is bounded by a further 100 ms (`WaitDelay`), so neither the hook nor a grandchild holding its stdout open can hold up the lookup. A hook that timed out is skipped with `hook "x" took longer than 300ms; skipped`.

#### Scenario: Slow hook
- **GIVEN** a hook that runs `sleep 5` and `config.yaml` naming `codex`
- **WHEN** `gig who` runs
- **THEN** exit 0 well under 2 s, the timeout warning on stderr, and preset `codex`

### Requirement: Outcome classification
A hook's result SHALL be classified as follows, first match wins. "Skipped" means the next hook is tried:

| Outcome | Result | Warning |
|---|---|---|
| Could not start (not on `PATH`, not executable) | skipped | `hook "x" could not start: <err>; skipped` |
| Timed out | skipped | `hook "x" took longer than 300ms; skipped` |
| Non-zero exit (`128 + N` when signal `N` killed it) | skipped | `hook "x" exited with status N; skipped` |
| Exit 0, stdout empty or whitespace | nothing to say | none |
| stdout not exactly one JSON object (invalid JSON, a non-object, trailing data, over 64 KiB) | skipped | `hook "x" printed invalid output; skipped` |
| `builtin` present with a non-boolean value (including `null`) | skipped | `hook "x" printed invalid output; skipped` |
| `preset` present with a non-string value (including `null`) | skipped | `hook "x" answered an invalid preset name; skipped` |
| `builtin: true` with a non-empty `preset` string | skipped | `hook "x" answered both preset and builtin; skipped` |
| `builtin: true` and `preset` absent or `""` | names the built-in preset under the same usability rule as an explicit name | none if usable |
| `preset` absent or `""` | nothing to say | none |
| `preset` fails the name rule | skipped | `hook "x" answered an invalid preset name; skipped` |
| `preset` names a preset that is not defined or not usable | skipped, next hook tried | `hook "x" names preset "p", which is not defined; skipped` |
| `preset` names a usable preset | wins | none |

`builtin: false` is equivalent to omitting `builtin`. Unknown keys are ignored. The optional `source` is free text shown by `gig who` and carried in `sources`. A non-string is ignored, newlines become spaces, and the text is limited to 200 characters. Hook warnings precede the `config.yaml` and `gig.yaml` skip warnings.

When a hook selects the built-in preset, `parseAnswer` supplies the name from `presets.Default` before usability checks and recording. The answer has hook precedence over `config.yaml` and `gig.yaml`. `gig who --json` is byte-identical to the result for an explicit answer with the same preset name and source text. Doctor's `Here` displays the same named preset. See [shipped presets](/resolution/presets.md#requirement-shipped-presets).

#### Scenario: Undefined preset falls to the next hook
- **GIVEN** hook `a` naming undefined `nope` and hook `b` answering `codex`
- **WHEN** `gig who` runs
- **THEN** the preset is `codex` with one warning naming `a` and `nope`; a hook exiting 0 with no output adds no warning

#### Scenario: No hook answers
- **GIVEN** one hook naming undefined `nope` and `config.yaml` naming `codex`
- **WHEN** `gig who --json` runs
- **THEN** the preset is `codex` and the `hook` layer still shows `name` and `set: {preset: nope}`

### Requirement: Hook layer in the decision
Each role's `sources` SHALL include a `hook` layer for the winning hook, the first hook that named an undefined preset when no hook wins, or an empty result when neither applies. The single-role preset line, the roster's `SOURCE` cell and the menu's `here` preset detail label a hook-selected preset `hook <name>` or `hook <name> (<source>)`. See [json-envelope](/cli/json-envelope.md).

### Requirement: Per-hook records
`hooks.Outcome.Records` SHALL carry one record per hook asked, in run order. A record identifies the hook and its outcome (`silent`, `named`, `undefined`, `failed` or `timed-out`). Usable and undefined answers carry the named preset and the optional normalized source text. A `failed` record carries the reason. `Set.Run` keeps `Winner`, the first `Undefined` answer and `Warnings` alongside the records and stops at the first usable answer.

`selectPreset` owns preset selection and the resolver exposes the records on `resolve.Outcome.Hooks`. Doctor uses the `session` outcome to render `Here`. A hook past the winner has no record because it was never started, so its row reads `not asked`. The records leave the lookup's process count, ordering, time limits, warnings and JSON source layers unchanged. See [commands](/cli/commands.md#here).

## Design Decisions

### Empty hook output is silent
**Decision**: A hook that exits 0 with no output or supplies a valid answer with no preset selection is skipped silently. Failure, invalid output, an invalid or undefined preset and a timeout produce warnings.
**Why**: "Nothing to say" is a normal answer — hexokit's hook prints nothing outside tmux by design, and a warning on every lookup there would be constant noise.
**Rejected**: Warning on empty output — noise on every lookup outside a hooked context.
*Introduced by*: 261201-0sb9-context-hooks-role-registration

### Hooks can select the built-in preset directly
**Decision**: `preset ls --json` identifies the built-in fallback with `builtin: true`, and a hook can select it with `{"builtin": true, "source": "…"}`. Gig maps the flag to `presets.Default` before recording the answer.
**Why**: A CLI caller can read the mark, while a hook has a 300 ms budget and calling a lookup from inside it can recurse. A direct answer lets the hook select the built-in preset ahead of machine and repo defaults and preserves the JSON consumed by fab-kit.
**Rejected**: Exposing the mark only to the daemon leaves the hook hardcoding the name. Omitting the mark leaves both consumers hardcoding it.
*Introduced by*: 261204-mcja-models-cached-builtin-preset-mark

### Invalid or ambiguous built-in answers fall through
**Decision**: A non-boolean `builtin` or `builtin: true` with a non-empty `preset` string produces a failed hook record and a warning. Lookup continues to the next eligible source.
**Why**: A hook answer needs an unambiguous preset selection. Continuing preserves fail-open resolution.
**Rejected**: Ignoring a non-boolean value conceals invalid output. Preferring either key in a conflicting answer silently chooses one of two requested presets.
*Introduced by*: 261204-mcja-models-cached-builtin-preset-mark

### Each hook is its own source
**Decision**: A hook naming an undefined preset is skipped with a warning and the next hook, then `config.yaml`, `gig.yaml` and `claude`, are tried.
**Why**: It matches how `config.yaml` and `gig.yaml` treat a stale name and is the most fail-open reading (Constitution III).
**Rejected**: Ending the hook stage at the first answer even when its preset is unusable — one stale hook would silence the others.
*Introduced by*: 261201-0sb9-context-hooks-role-registration

### A timeout kills the process group
**Decision**: Hooks start in their own process group; the deadline kills the group and `WaitDelay` bounds pipe draining. The split lives in `src/internal/hooks/proc_unix.go`, beside the Unix-only exec path in `launch`.
**Why**: Killing only the direct child leaves a grandchild holding stdout open, which would block the read past the limit and break Constitution III.
**Rejected**: `exec.CommandContext` alone — it kills only the direct child.
*Introduced by*: 261201-0sb9-context-hooks-role-registration

### No shell, no cache, no parallelism
**Decision**: Hooks are exec'd from `argv`, run one after another in name order, and are asked again on every lookup.
**Why**: No shell keeps `argv` free of interpolation and quoting; name order makes the winner predictable; a cache would be state between invocations (Constitution I) and would go stale when the caller's context changes.
**Rejected**: Running hooks in parallel — the order would stop deciding the winner; caching answers — stale presets.
*Introduced by*: 261201-0sb9-context-hooks-role-registration

### The resolver gets hook results through an interface
**Decision**: `internal/resolve` takes a `HookRunner` in its `Deps`; the command layer wires the runner built from `context.d/` (with fallback to `hooks.d/`). `resolve` imports `hooks` only for its answer types.
**Why**: Resolver unit tests need no processes, and process spawning stays out of the resolve package (Constitution VIII).
**Rejected**: `resolve` calling `hooks` directly.
*Introduced by*: 261201-0sb9-context-hooks-role-registration

### Hook records come from the lookup's existing run
**Decision**: `Set.Run` records each hook as it classifies the answer, and the resolver passes the records through for doctor to consume.
**Why**: Doctor can explain the actual preset selection while preserving the lookup's behavior and cost in processes and waits.
**Rejected**: A second diagnostic run would start extra processes and could give different answers or ask hooks that the lookup skips.
*Introduced by*: 261203-nmel-doctor-clis-installed-plain-descriptions

### Hook and agent runners share one exit-status helper
**Decision**: `src/internal/proc` holds `ExitStatus`, the exit code or `128 + N` for a signal, used by `launch` and `hooks`.
**Why**: `launch` imports `resolve`, which imports `hooks`, so neither can import the other; a leaf package keeps one convention.
**Rejected**: Duplicating the signal arithmetic in both runners.
*Introduced by*: 261201-0sb9-context-hooks-role-registration
