# gig Constitution

## Core Principles

### I. Single Binary, No Daemon
`gig` SHALL ship as one self-contained Go binary. It MUST NOT run a daemon or keep state in memory between invocations; every answer is computed from files, flags and the environment at call time. Rationale: its callers are other tools and shells that cannot assume a service is up.

### II. The CLI Is the Contract
Other tools consume `gig` only through its commands and their machine-readable output. Any output a tool parses MUST be versioned JSON on stdout, with diagnostics on stderr and exit codes from the toolkit convention (`0` success, `1` operational failure, `2` usage error). No consumer may read `gig`'s config files directly, and `gig` MUST offer a validated write command for anything a UI needs to change. Rationale: one contract, so the implementation language and file layout can change without breaking callers.

### III. Fast and Fail-Open on the Resolve Path
Answering "who plays this role here" MUST NOT touch the network or block on a slow lookup. A missing or failing optional source (a context provider, a cache, a discovery result) SHALL be skipped with a warning, never turned into a hard failure. Rationale: a broken lookup must never stop an agent from starting.

### IV. Neutral About Its Callers
`gig` MUST NOT know about tmux, HexoKit, fab stages or any single calling tool. Callers supply their context through documented, generic inputs: flags and the context hook. `gig` ships five roles (`session`, `orchestrator`, `worker`, `review`, `fast`) and lets callers register more. It assigns no meaning to a role beyond resolution. Rationale: the reason this tool exists is that the question was trapped inside two tools.

### V. Agent CLIs Are Data
Every fact `gig` holds about an agent CLI SHALL be described in data that ships with the binary and that users can extend or override, not in per-CLI code paths. That covers how to start it and how it takes a model, an effort level, and an approval mode (`approval`). It also covers display metadata (`meta`), canonical configuration home (`home`), authentication readiness (`auth`), instruction and command paths (`instructions`, `commands`), install/upgrade methods (`install`), MCP server config (`mcp`), ACP streaming (`acp`), local non-secret quota (`quota`), the process it runs as, where it loads skills from, what its screen shows, where its chats live, how it reports lifecycle events, and the version these facts were checked against. Where reading a CLI's own files needs code, the definition names a built-in reader (`{reader: <name>}`) or a command (`argv`), and data selects it. Rationale: new CLIs and changed flags should not need a code change, and a fact held twice drifts.

### VI. Presets Are the Only Saved Choice
A scope stores a preset name and nothing else: the user's config, a repo's `gig.yaml`, and whatever the context hook answers. `gig` MUST NOT save per-role settings outside a preset, and MUST NOT read preference overrides from environment variables (the toolkit's config-home standard). One-launch overrides are flags. Rationale: one way to configure, visible to every UI, the same in every process.

### VII. No Secrets
`gig` MUST NOT store, print or log credentials. Where a CLI needs a key, config names the environment variable that holds it. Rationale: config files get committed and pasted.

### VIII. Thin Commands, Tested Through the Binary
Subcommands are `cobra.Command` constructors under `src/cmd/gig/` that parse flags and call into `src/internal/`; logic lives in `internal/`. Every command SHALL have tests that run the built binary and assert on stdout, stderr and the exit code. Rationale: the binary's observable behavior is the contract in Principle II.

### IX. Tests First
Behavior changes SHALL be developed test-first: the failing tests that state the new behavior are written and committed before the code that makes them pass, so the history shows the order. A change that adds behavior without a test that would have failed before it is incomplete. Rationale: `gig`'s value is a stable contract, and a test written after the code tends to describe the code instead of the contract.

### X. Chats Are Located, Never Read Out Passively
`gig` MAY locate an agent CLI's conversations (chats) and MUST NOT print, copy or cache their content on passive inspection commands (`gig chat path`, `gig chat ls`, `gig chat stats`). A passive reader may read as much of a chat file as it needs to confirm an id, the directory the chat belongs to, and the latest turn's token, model and timing statistics (`gig chat stats`). One passive exception: where a CLI keeps chats in a store with no per-chat file, `gig` MAY have that CLI's own sanitizing export write the chat into a private file under gig's state home and return its path; a later export removes such files once they are past an hour.

Explicit portability commands (`gig chat export`, `gig chat export render`, `gig chat import`) MAY read a chat file, normalize it into a canonical transcript, copy native session files, render Markdown output, and store private (`0700`/`0600`) snapshot bundles under gig's state home (`<state>/gig/exports/`), or write a caller-requested archive or rendered output file. Conversation text MUST still never appear in logs, error messages, diagnostics, or telemetry (Principle VII). Rationale: transcripts hold secrets (Principle VII), passive inspection only needs paths and numeric stats, and explicit user-invoked export/import handles transcripts privately and deterministically.

### XI. Other Tools' Config Is Written Only Through Ownership-Marked Installers (`gig hooks` and `gig mcp`)
`gig` writes into an agent CLI's own configuration only through `gig hooks install` (and its backward-compatible `gig events` alias) and `gig mcp install`. Every entry each writes is marked with the installing tool's name (`gig hooks install` marks its own relay entries with `gig`, i.e. `gig-events:gig`), leaves other tools' and the person's entries untouched, refuses to clobber unmarked user-owned entries of the same name, and is removed only for that tool by `gig hooks rm` or `gig mcp rm`. `gig` recognizes its entries only by the mark inside each entry's own content — never by a comment, a position or a surrounding block — because an agent CLI may rewrite its config and drop comments. One explicit exception for agent CLI session stores: `gig chat import` MAY create a **new** session file (with a freshly minted session ID, written atomically, never overwriting an existing session or modifying CLI configuration) in a target CLI's native session store. No other command writes outside gig's own config and state homes, except the toolkit's telemetry files (§ Usage Telemetry). Rationale: an agent's config belongs to the person and to several tools at once.

## Additional Constraints

### Test Integrity
Tests MUST conform to the implementation spec — never the other way around. When tests fail, the fix SHALL either (a) update the tests to match the spec, or (b) update the implementation to match the spec. Modifying implementation code solely to accommodate test fixtures or test infrastructure is prohibited. Specs are the source of truth; tests verify conformance to specs.

### Module Path Stability
The Go module path is `github.com/sahil87/gig`. Renames or relocations require a MAJOR constitution bump.

### Toolkit Standards

This tool is part of the shll toolkit and MUST conform to the toolkit's published standards. The standards are enumerated by running `shll standards` — each entry names what it governs; read one with `shll standards <name>`. Before changing the CLI surface, help output, README.md, or docs/site/, the change MUST be checked against the standards governing that surface. If shll is unavailable, the canonical sources are the shllai/shll-cli repository's docs/site/standards/ tree (rendered on https://shll.ai). Standards added or revised there bind this repo without further amendment to this constitution.

### PR Evidence

The toolkit's `pr-evidence` standard (`shll standards pr-evidence`) governs the shared PR-evidence contract. This section adds only what is specific to gig, and it may tighten that standard but never loosen it.

Text evidence MUST be a transcript generated by `just demo` from a committed `docs/demos/<name>.demo`. Changes to the interactive role menu opened by bare `gig` on a terminal, shell completion with Tab, or the handover from `gig start` to an agent's interactive screen MUST carry a VHS recording generated by `just demo` from a committed `docs/demos/<name>.tape`.

Recordings require `vhs`, `ttyd` and `ffmpeg`; `brew install vhs` installs all three.

The rig MUST use a temporary `HOME` and fake agent CLIs on a temporary `PATH`, and MUST keep the user's `~/.config/gig/` and `~/.local/state/gig/` out of the run.

### Usage Telemetry

`gig` reports its use through the toolkit's shared telemetry library (`github.com/sahil87/shll/src/telemetry`). `gig` MUST NOT make a network request for telemetry, and its binary MUST NOT link a network client for it. Where it launches an agent, the library records the use in a local file and starts the toolkit's uploader, `shll telemetry flush`, as a detached background process, which sends the ping. On a machine with no shll (or one too old to know the command) and no running HexoKit daemon, the use is recorded and never sent. The library owns every rule: what is recorded and sent, how often, the notice, and the switches (`shll telemetry disable`, `DO_NOT_TRACK`, `CI`). `gig` MUST NOT add a field, a switch or a rule of its own, and MUST NOT print or log a payload.

`gig` MUST record a use only where it launches an agent (`start`, `run`, the `gig <role>` shorthand, a choice in the role menu), and only after the role has resolved and the launch has passed its checks. A command that answers a question MUST NOT record a use or start the uploader (Principle III). Recording a use MUST NOT be able to fail a launch or change its output or exit code (Principle II), and MUST NOT hold one longer than 300 ms. A missing, old or failing uploader MUST cost a launch nothing and fail nothing (Principle III).

The uploader belongs to the toolkit. It is not part of `gig` and not one of its callers (Principle IV): `gig` starts it by name if it is on `PATH`, passes it nothing about the launch, and does not wait for it or read its output. It is one short-lived process that exits once it has sent what was recorded. `gig` does not keep it running and holds no state in it, so it is not a daemon of `gig`'s (Principle I).

The telemetry files (`~/.config/shll/telemetry.json` and `$XDG_STATE_HOME/shll/telemetry/`) belong to the toolkit. They are files on disk, not state in memory (Principle I). `gig` writes its recorded use there: the UTC day, its version and how it was installed. The uploader adds the random install ID, which is not a credential (Principle VII). They hold nothing about a caller (Principle IV). They are the one exception to the last sentence of Principle XI. The switches are the toolkit's, not `gig` preferences (Principle VI).

## Governance

**Version**: 1.10.1 | **Ratified**: 2026-12-01 | **Last Amended**: 2026-12-21

<!-- 2026-12-05 (261205-ekv0): Trimmed Additional Constraints § PR Evidence to the rules
     specific to gig. The toolkit's `pr-evidence` standard (shll PR #126) now owns the
     shared contract: Before/After from the merge base and the PR build, the isolated rig,
     attachments, `No evidence:` and incomplete-evidence disclosure, and the `just demo`
     interface. It binds this repo through § Toolkit Standards, so the restated MUST rules
     were removed, not relaxed. Patch version bump from 1.4.0 to 1.4.1. -->

<!-- 2026-12-05 (261205-xj3j): Principle X gains one exception: a CLI that keeps chats in a
     store with no per-chat file may have its own sanitizing export write a private file under
     gig's state home. Minor version bump from 1.4.1 to 1.5.0. -->

<!-- 2026-12-06 (261206-pp0g): Added Additional Constraints § Usage Telemetry: gig sends the
     toolkit's usage ping through the shared sender, only where it launches an agent and only
     after the role has resolved, and never on a command that answers a question. Principle XI
     gains the matching exception for the toolkit's telemetry files, which sit outside gig's
     own config and state homes. Minor version bump from 1.5.0 to 1.6.0. -->

<!-- 2026-12-07 (telemetry library v0.2.0): Rewrote Additional Constraints § Usage Telemetry for
     a library that no longer talks to the network. gig MUST NOT make a network request for
     telemetry or link a network client for it; where it launches an agent it records the use
     in a local file and starts the toolkit's uploader, `shll telemetry flush`, as a detached
     background process. New rules: a command that answers a question starts no uploader, a
     missing or old uploader costs a launch nothing, and the uploader is the toolkit's, neither
     a caller (Principle IV) nor a daemon of gig's (Principle I). The 300 ms limit stays as an
     upper bound. No principle's text changed. Minor version bump from 1.6.0 to 1.7.0. -->

<!-- 2026-12-11 (261211-9j2t): Principle XI gains the ownership rule every installer already
     follows for content, made explicit: gig recognizes its entries only by the mark inside the
     entry's own content, never by a comment, a position or a surrounding block. The toml-block
     installer (kimi) was the last one relying on comment markers, and kimi-code rewrites its
     config.toml and drops every comment. Patch version bump from 1.7.0 to 1.7.1. -->

<!-- 2026-12-12 (261212-1o3y): Principle X gains a second permitted read: a chat file may be
     read for the latest turn's token, model and timing statistics (`gig chat stats`), and
     conversation text still MUST NOT be printed, copied or cached. Minor version bump from
     1.7.1 to 1.8.0. -->

<!-- 2026-12-15 (261215-5wye): Amended Principles X and XI for explicit portable chat
     export and import. Principle X keeps passive commands (chat path, ls, stats) strictly
     non-reading while permitting explicit `gig chat export`, `gig chat export render`, and
     `gig chat import` to read, normalize, render, and store private (0700/0600) snapshot
     bundles under <state>/gig/exports/ without leaking conversation text to logs, errors,
     diagnostics, or telemetry. Principle XI keeps CLI configuration writes exclusive to
     `gig events` while permitting `gig chat import` to atomically create a new session
     file (fresh ID, never overwriting or changing CLI config) in a target CLI's session
     store. Minor version bump from 1.8.0 to 1.9.0. -->

<!-- 2026-12-18 (261218-fiwn): Updated Toolkit Standards fallback repository pointer from
     sahil87/shll to shllai/shll-cli following the GitHub org migration. Module Path
     Stability (github.com/sahil87/gig) and telemetry import remain unchanged. Patch
     version bump from 1.9.0 to 1.9.1. -->

<!-- 2026-12-19 (261219-6t5u): Amended Principle XI to authorize ownership-marked MCP config
     writes via gig mcp install / gig mcp rm under identical content-based ownership rules,
     non-clobber guarantees, and user/other-tool preservation as gig events; updated
     Principle V to enumerate the expanded definition facts (meta, home, auth, instructions,
     commands, approval, install, mcp, acp, quota). Minor version bump from 1.9.1 to 1.10.0. -->

<!-- 2026-12-21 (261221-mp9g): Amended Principle XI to name gig hooks (with its backward-compatible
     gig events alias) alongside gig mcp and note that gig hooks install marks its own relay
     entries with gig (gig-events:gig). Patch version bump from 1.10.0 to 1.10.1. -->
