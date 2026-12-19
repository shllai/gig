# Intake: Retire Gemini, Add Static CLI Facts & Auth Readiness

**Change**: 261219-v0ix-retire-gemini-cli-facts-auth
**Created**: 2026-12-19

## Origin

> Execute step G1 (Retire gemini + static CLI facts (meta, home, instructions, commands, auth) + gig auth status + doctor auth rows) of the plan at /home/ubuntu/code/shllai/gig/fab/plans/sahil/26-12-19-gig-cli-facts-v2.md. Read the whole plan first (Decisions and Rules bind you), then implement only the G1 Brief.

Initiated as Step **G1** of the multi-step plan `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md` (unattended serial execution `G1 → G6`). All plan-level Decisions and Rules bind this change. During intake, all 7 actively installed CLIs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`) were probed read-only (`--version`, `--help`, subcommand help, directory layout names, and exit-code-only auth checks with output discarded) to verify exact paths, env vars, login commands, and versions.

## Why

1. **Unverified roster drag.** `gig` currently ships 8 CLI definitions, but `gemini` was never installed or verified on the authoring machine — it lacks model discovery, effort levels, resume, fork, export, import, `start_prompt`, and a shipped preset, while the other 7 CLIs (`agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi`) are installed and live-verifiable. Shipping unverified facts weakens the contract that shipped definitions are verified ground truth, while user-supplied `~/.config/gig/clis/gemini.yaml` remains supported under Constitution V.
2. **Missing static CLI facts.** Downstream callers (`fab`, `hexokit`, `shll`) and setup UIs still lack each CLI's display metadata (`display_name`, `homepage`, `icon`), canonical config home (`home`), user/project instruction files (`CLAUDE.md`, `AGENTS.md`, `GEMINI.md`, `copilot-instructions.md`), custom slash-command directories, and non-secret authentication readiness / login command. Without these in `gig`'s YAML definitions, callers have to hardcode per-CLI paths and UI labels.
3. **No uniform auth readiness check.** `gig doctor` checks executables, versions, env references, and lifecycle hooks, but cannot report whether a roster CLI is signed in or show its login command without leaking secrets (Constitution VII). Adding `auth:` facts, `gig auth status`, and non-fatal `auth:<cli>` rows in `gig doctor` gives both humans and UIs one safe, fast readiness check without touching the resolve path (Constitution III) or linking `net/http`.

## What Changes

Four parts, executed in order with tests committed before implementation (Constitution IX).

### Part 1: Retire Shipped `gemini`

- Delete `src/internal/clis/shipped/gemini.yaml`.
- Keep `parseGoogleStats` in `src/internal/chats/stats_gemini.go` intact (`agy` uses it) and keep `clis.ChatReaderGemini` (`src/internal/clis/raw.go`) and `geminiReader` (`src/internal/chats/chats.go`) intact so a user-supplied `~/.config/gig/clis/gemini.yaml` continues to load, resolve, locate chats, and report stats cleanly under Constitution V.
- Shipped CLI roster drops from 8 to 7 (sorted): `agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi`.
- Update existing tests that assert the 8-CLI shipped roster, `unknown CLI` known lists, completions, and fixtures (`src/internal/clis/load_test.go`, `src/internal/clis/chat_test.go`, `src/internal/clis/events_test.go`, `src/internal/events/ownership_content_test.go`, `src/internal/chats/export_chat_test.go`, `src/internal/chats/import_chat_test.go`, `src/cmd/gig/clis_test.go`, `src/cmd/gig/who_test.go`, `src/cmd/gig/skills_test.go`, `src/cmd/gig/models_test.go`, `src/cmd/gig/events_test.go`, `src/cmd/gig/events_gemini_test.go`, `src/cmd/gig/chat_test.go`, `src/cmd/gig/chat_rework_test.go`, `src/cmd/gig/chat_stats_test.go`, `src/cmd/gig/chat_export_import_test.go`, `src/cmd/gig/resume_test.go`, `src/cmd/gig/switch_test.go`, `src/cmd/gig/complete_test.go`, `src/cmd/gig/preset_field_test.go`, `src/cmd/gig/testdata/clis-before.json`, `src/cmd/gig/testdata/models-all.json`). Where a test exercises `gemini`-specific behavior (e.g., `events_gemini_test.go`, `chat_test.go`, `chat_stats_test.go`, `resume_test.go`, `switch_test.go`), install a synthetic user `~/.config/gig/clis/gemini.yaml` fixture in the test's temporary `$HOME` (or use a synthetic user CLI where testing missing capabilities).
- Add explicit test coverage verifying `gemini` is absent from the shipped set while a user `~/.config/gig/clis/gemini.yaml` loads with `source: user` and resolves via `gig who --cli gemini`.
- Update `docs/site/clis.md`, `docs/specs/cli-support.md`, `docs/site/skill.md` (+ `just sync-skill`), `README.md`, and `fab/project/context.md` to reflect the 7 shipped CLIs.

### Part 2: Static CLI Facts (`meta`, `home`, `instructions`, `commands`)

Add four optional keys to `clis.Definition`, `clis.raw`, `clis.Full`, and `clis.YAMLView` (strictly decoded via `KnownFields(true)`, replace-whole through `extends`, surfaced in `gig clis show <name>`, `gig clis show <name> --json`, and `gig clis --json --full`, and **omitted** from compact `gig clis --json` (`clis.Summary`)):

```go
type Meta struct {
	DisplayName string `yaml:"display_name,omitempty" json:"display_name,omitempty"`
	Homepage    string `yaml:"homepage,omitempty" json:"homepage,omitempty"`
	Icon        string `yaml:"icon,omitempty" json:"icon,omitempty"`
}

type Home struct {
	Env     string `yaml:"env,omitempty" json:"env,omitempty"`
	Default string `yaml:"default" json:"default"`
}

type Instructions struct {
	User    []string `yaml:"user,omitempty" json:"user,omitempty"`
	Project []string `yaml:"project,omitempty" json:"project,omitempty"`
}

type Commands struct {
	Dirs    []string `yaml:"dirs,omitempty" json:"dirs,omitempty"`
	Project []string `yaml:"project,omitempty" json:"project,omitempty"`
}
```

#### Validation rules (fail-open with warning on invalid user files)
- `meta`:
  - `meta.icon` (when non-empty): MUST match `^[a-z0-9][a-z0-9-]{0,31}$`.
  - `meta.homepage` (when non-empty): MUST match `^https?://\S+$`.
- `home`:
  - `home.env` (when non-empty): MUST match `^[A-Za-z_][A-Za-z0-9_]*$` (bare env var name, no `$`).
  - `home.default` (required when `home:` is set): MUST be `~`, `~/…`, or `/…` with no `$` and no `..` path segment.
  - Export a call-time expansion helper `ExpandHome(h *Home) (string, error)` that checks `os.Getenv(h.Env)` (using it when `h.Env != ""` and the value is an absolute path) and otherwise expands `h.Default` via `expandHome`.
- `instructions`:
  - Every `instructions.user` entry MUST satisfy the user-path grammar (`~`, `~/…`, `/…`, or `${NAME:-default}…` with a `~`, `~/`, or `/` default, no extra `$`, and no `..` path segment).
  - Every `instructions.project` entry MUST satisfy `validSkillProject` (non-empty relative path, no leading `/` or `~`, no `..` segment, no `$`).
- `commands`:
  - Every `commands.dirs` entry MUST satisfy the same user-path grammar as `instructions.user` (no `..` segment).
  - Every `commands.project` entry MUST satisfy `validSkillProject`.
- `extends` semantics: each of `meta`, `home`, `instructions`, `commands` replaces whole when present in a child definition (`if r.Meta != nil { d.Meta = r.Meta }`, etc.), and inherits when absent (`nil`), matching `process`, `skills`, and `screen`.

#### Verified shipped values for all 7 CLIs (plus refreshed `verified:` versions)

| CLI | `verified` | `meta` (`display_name` / `homepage` / `icon`) | `home` (`env` / `default`) | `instructions` (`user` / `project`) | `commands` (`dirs` / `project`) |
|---|---|---|---|---|---|
| `claude` | `2.1.352` | `Claude Code` / `https://docs.anthropic.com/en/docs/claude-code` / `claude` | `CLAUDE_CONFIG_DIR` / `~/.claude` | `["${CLAUDE_CONFIG_DIR:-~/.claude}/CLAUDE.md"]` / `["CLAUDE.md", "CLAUDE.local.md"]` | `["${CLAUDE_CONFIG_DIR:-~/.claude}/commands"]` / `[".claude/commands"]` |
| `codex` | `0.179.0` | `OpenAI Codex CLI` / `https://github.com/openai/codex` / `codex` | `CODEX_HOME` / `~/.codex` | `["${CODEX_HOME:-~/.codex}/AGENTS.md", "${CODEX_HOME:-~/.codex}/AGENTS.override.md"]` / `["AGENTS.md", "AGENTS.override.md"]` | `["${CODEX_HOME:-~/.codex}/prompts"]` / *(none)* |
| `pi` | `1.10.0` | `pi` / `https://github.com/earendil-works/pi` / `pi` | `PI_CODING_AGENT_DIR` / `~/.pi/agent` | `["${PI_CODING_AGENT_DIR:-~/.pi/agent}/AGENTS.md", "${PI_CODING_AGENT_DIR:-~/.pi/agent}/CLAUDE.md"]` / `["AGENTS.override.md", "AGENTS.md", "CLAUDE.md"]` | `["${PI_CODING_AGENT_DIR:-~/.pi/agent}/prompts"]` / `[".pi/prompts"]` |
| `agy` | `1.6.1` | `Antigravity CLI` / `https://antigravity.google` / `agy` | *(none)* / `~/.gemini/config` | `["~/.gemini/GEMINI.md"]` / `["GEMINI.md", "AGENTS.md", "CLAUDE.md"]` | `["~/.gemini/config/workflows", "~/.gemini/config/global_workflows"]` / `[".agents/workflows"]` |
| `copilot` | `1.0.129` | `GitHub Copilot CLI` / `https://docs.github.com/en/copilot/how-tos/use-copilot-agents/use-copilot-cli` / `copilot` | `COPILOT_HOME` / `~/.copilot` | `["${COPILOT_HOME:-~/.copilot}/copilot-instructions.md"]` / `[".github/copilot-instructions.md", "AGENTS.md", "CLAUDE.md", ".claude/CLAUDE.md", "GEMINI.md"]` | *(omitted)* |
| `opencode` | `2.5.1` | `OpenCode` / `https://opencode.ai` / `opencode` | `OPENCODE_CONFIG_DIR` / `~/.config/opencode` | `["${XDG_CONFIG_HOME:-~/.config}/opencode/AGENTS.md"]` / `["AGENTS.md", "CLAUDE.md"]` | `["${XDG_CONFIG_HOME:-~/.config}/opencode/commands"]` / `[".opencode/commands"]` |
| `kimi` | `2.10.1` | `Kimi Code CLI` / `https://moonshotai.github.io/kimi-code/` / `kimi` | `KIMI_CODE_HOME` / `~/.kimi-code` | `["${KIMI_CODE_HOME:-~/.kimi-code}/AGENTS.md"]` / `["AGENTS.md", "CLAUDE.md"]` | *(none)* / `[".claude/commands"]` |

### Part 3: `auth` Facts & `gig auth status`

#### Schema & validation

```go
type AuthCheck struct {
	Files []string `yaml:"files,omitempty" json:"files,omitempty"`
	Env   []string `yaml:"env,omitempty" json:"env,omitempty"`
	Argv  []string `yaml:"argv,omitempty" json:"argv,omitempty"`
}

type Auth struct {
	Check *AuthCheck `yaml:"check,omitempty" json:"check,omitempty"`
	Login []string   `yaml:"login,omitempty" json:"login,omitempty"`
}
```

- `auth.check.files`: each entry MUST satisfy the user-path grammar (`~`, `~/…`, `/…`, or `${NAME:-default}…`, no extra `$`, no `..` segment).
- `auth.check.env`: each entry MUST match `^[A-Za-z_][A-Za-z0-9_]*$` (bare env var name, never a `$` prefix or secret literal).
- `auth.check.argv`: when non-nil, MUST satisfy `checkArgvCommand("auth.check.argv", ...)` (non-empty list, non-empty first element, no `{…}` placeholders).
- `auth.login`: when non-nil, MUST satisfy `checkArgvCommand("auth.login", ...)` (non-empty list, non-empty first element, no `{…}` placeholders).
- Replace-whole through `extends`; surfaced in `Full` / `YAMLView` and omitted from compact `Summary`.

#### Verified shipped `auth` values for all 7 CLIs

- **`claude`**:
  ```yaml
  auth:
    check:
      files: ["${CLAUDE_CONFIG_DIR:-~/.claude}/.credentials.json"]
      env: ["ANTHROPIC_API_KEY"]
      argv: ["claude", "auth", "status"]
    login: ["claude", "auth", "login"]
  ```
- **`codex`**:
  ```yaml
  auth:
    check:
      files: ["${CODEX_HOME:-~/.codex}/auth.json"]
      env: ["OPENAI_API_KEY"]
      argv: ["codex", "login", "status"]
    login: ["codex", "login"]
  ```
- **`pi`**:
  ```yaml
  auth:
    check:
      files: ["${PI_CODING_AGENT_DIR:-~/.pi/agent}/auth.json"]
      env: ["ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_APPLICATION_CREDENTIALS", "OPENROUTER_API_KEY"]
    login: ["pi", "auth", "login"]
  ```
- **`agy`**:
  ```yaml
  auth:
    check:
      env: ["GOOGLE_APPLICATION_CREDENTIALS", "GEMINI_API_KEY"]
      argv: ["agy", "login", "--status"]
    login: ["agy", "login"]
  ```
- **`copilot`**:
  ```yaml
  auth:
    check:
      files: ["${COPILOT_HOME:-~/.copilot}/config.json"]
      env: ["COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"]
    login: ["copilot", "login"]
  ```
- **`opencode`**:
  ```yaml
  auth:
    check:
      files: ["${XDG_DATA_HOME:-~/.local/share}/opencode/auth.json", "${XDG_CONFIG_HOME:-~/.config}/opencode/openrouter.key"]
      env: ["OPENAI_API_KEY", "ANTHROPIC_API_KEY", "OPENROUTER_API_KEY"]
      argv: ["opencode", "auth", "list"]
    login: ["opencode", "auth", "login"]
  ```
- **`kimi`**:
  ```yaml
  auth:
    check:
      files: ["${KIMI_CODE_HOME:-~/.kimi-code}/credentials.json", "${KIMI_CODE_HOME:-~/.kimi-code}/config.toml"]
      env: ["KIMI_API_KEY", "MOONSHOT_API_KEY"]
    login: ["kimi", "login"]
  ```

#### Non-secret auth checker (`src/internal/auth/`)

- **Hard Principle VII guarantee**: NEVER open or read file contents, NEVER print/log/return env var values, and NEVER capture/print/log subprocess stdout or stderr (`cmd.Stdout = io.Discard`, `cmd.Stderr = io.Discard`).
- Status values: `ready`, `unauthenticated`, `not_installed`, `unknown`.
- Method values: `env`, `file`, `argv` (empty/omitted when not `ready`).
- Evaluation order per `*clis.Definition`:
  1. If `!installed(def)` → `{CLI: def.Name, Installed: false, Status: "not_installed", Login: login}`.
  2. If `def.Auth == nil || def.Auth.Check == nil` or `len(Files)==0 && len(Env)==0 && len(Argv)==0` → `{CLI: def.Name, Installed: true, Status: "unknown", Login: login}`.
  3. **Env check**: for each var in `Check.Env`, if `os.Getenv(name) != ""` → `Status: "ready"`, `Method: "env"`.
  4. **File check**: for each path in `Check.Files`, expand via `clis.ExpandSkillDir`; call `os.Stat` only; if `err == nil && info.Mode().IsRegular() && info.Size() > 0` → `Status: "ready"`, `Method: "file"`.
  5. **Argv check** (if `len(Check.Argv) > 0`): run `exec.CommandContext(ctx, argv[0], argv[1:]...)` with a **3 s** timeout, `proc.Isolate(cmd)`, `cmd.WaitDelay = 100 * time.Millisecond`, `cmd.Stdout = io.Discard`, `cmd.Stderr = io.Discard`. Exit 0 (including `exec.ErrWaitDelay` after exit 0) → `Status: "ready"`, `Method: "argv"`. Non-zero exit, timeout, or exec failure → `Status: "unauthenticated"`.
  6. Otherwise → `Status: "unauthenticated"`.
- Multi-CLI checks run concurrently (preserving `defs.List()` order) so worst-case latency stays bounded by the 3 s per-command budget.
- **Constitution III guarantee**: `internal/auth` is NEVER called from `resolve`, `who`, `start`, or `run`.

#### Command `gig auth status [cli] [--json]`

- Thin Cobra command constructor `authCmd()` in `src/cmd/gig/auth.go` registered in `main.go`, with subcommand `status [cli]`.
- `Args: usageArgs(cobra.MaximumNArgs(1))`, `ValidArgsFunction: firstArgCompletion(completeCLIs)`.
- No argument: returns one row per known CLI in `defs.List()` order.
- With `<cli>`: looks up via `defs.Lookup(cli)` (exit 1 on unknown CLI, including empty `""`) and returns a 1-element list.
- `--json`: schema-1 success envelope (`schema: 1`, `result: [...]`, `warnings: [...]`, no `sources`) where each element is:
  ```json
  {
    "cli": "claude",
    "installed": true,
    "status": "ready",
    "method": "file",
    "login": ["claude", "auth", "login"]
  }
  ```
  (`method` omitted when empty; `login` omitted when empty).
- Human output (`render.AuthStatus`): aligned table with columns `CLI`, `INSTALLED`, `STATUS`, `METHOD`, `LOGIN` (`yes`/`no`, `-` for empty `METHOD` or `LOGIN`, `QuoteArgv(row.Login)` for `LOGIN`).
- Exit codes: `0` success, `1` unknown CLI or no `$HOME`, `2` usage error.

### Part 4: `gig doctor` `auth:<cli>` Rows + Docs + Demo

- Add `CheckAuthPrefix = "auth:"` in `src/internal/doctor/auth.go`.
- In `PathChecks.Report(...)`, for each distinct CLI used by the resolved active roster (`len(used[def.Name]) > 0`) that is installed AND declares `auth.check`, probe auth concurrently via `internal/auth` and emit an `auth:<cli>` check row (in `c.definitions` order, placed after `events:<cli>` and before `files:` checks):
  - `ready` → `OK`, detail `ready (<method>)` (e.g., `ready (file)`, `ready (env)`, `ready (argv)`).
  - `unauthenticated` → `Warn` (**non-fatal** — never `Fail`), detail `not signed in; run <login command>` when `login` is set, else `not signed in`.
  - CLIs not used by the active roster, not installed, or without `auth.check` do not emit an `auth:<cli>` row.
- Update `doctorCmd().Long` help text in `src/cmd/gig/doctor.go` to describe `auth:<cli>`.
- Update living docs & matrix:
  - `docs/specs/cli-support.md`: mark Axes 9, 10, 11 as `Shipped`, update `Verified` versions, and replace `planned` with `✓` (noting `copilot` omits `commands`) in the G1 columns of the expansion matrix.
  - `docs/site/clis.md`: remove `gemini`, update `Verified` versions, add table/section for `meta`, `home`, `instructions`, `commands`, and `auth`.
  - `docs/site/skill.md` + `just sync-skill`: update shipped CLI list (7 CLIs), document `gig auth status`, new definition keys, and doctor `auth:<cli>` rows.
  - `README.md` and `fab/project/context.md`: update shipped CLI count (8 → 7), document `gig auth status` and static CLI facts.
- Add `docs/demos/auth-and-facts.demo` and run `just demo auth-and-facts --before` for Before/After PR evidence.
- Verify binary-link test (`net/http` / `crypto/tls` absent) and `just test` pass.

## Affected Memory

- `resolution/agent-cli-definitions`: (modify) Retire shipped `gemini` (8 → 7 shipped CLIs), document `meta`, `home`, `instructions`, `commands`, and `auth` keys, validation rules, replace-whole `extends` semantics, and refreshed `verified` versions.
- `cli/commands`: (modify) Add `gig auth status [cli] [--json]` command, update `gig clis` / `gig clis show` / `gig doctor` (`auth:<cli>` rows), and update shipped CLI references (remove `gemini`).
- `cli/json-envelope`: (modify) Add `gig auth status --json` result schema, add optional `meta`, `home`, `instructions`, `commands`, `auth` fields to `gig clis show` / `gig clis --json --full` result, and document `auth:<cli>` check rows in `gig doctor --json`.

## Impact

- **Packages modified**: `src/internal/clis/` (`definition.go`, `raw.go`, `flatten.go`, `skills.go`, `shipped/*.yaml`, tests), `src/internal/doctor/` (`report.go`, new `auth.go`, tests), `src/internal/render/` (`render.go`, tests), `src/cmd/gig/` (`main.go`, `doctor.go`, new `auth.go`, `skill.md`, command tests and testdata).
- **New package**: `src/internal/auth/` (non-secret checker + unit tests).
- **Docs & specs**: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, `README.md`, `fab/project/context.md`, `docs/demos/auth-and-facts.demo`.
- **Compatibility**: Schema remains `1`; `gig clis --json` (compact) and `gig who --json` are unchanged; `gig clis show --json`, `gig clis --json --full`, and `gig doctor --json` changes are strictly additive. No `net/http` or `crypto/tls` linkage introduced.

## Open Questions

None. All design choices are governed by `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md` § Decisions and § Open Decisions and were verified against all 7 installed CLIs.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Retire shipped `gemini.yaml` while keeping `ChatReaderGemini` and `parseGoogleStats` intact | Plan G1 Brief explicitly requires deleting `shipped/gemini.yaml`, preserving `parseGoogleStats` for `agy`, and keeping user `~/.config/gig/clis/gemini.yaml` working under Constitution V | S:95 R:90 A:95 D:95 |
| 2 | Certain | New keys (`meta`, `home`, `instructions`, `commands`, `auth`) are strictly decoded, replace-whole through `extends`, shown in `clis show` / `clis --json --full`, and omitted from compact `clis --json` | Plan G1 contract specifies exact decode, inheritance, and surfacing rules matching existing `process`/`skills`/`screen` patterns in `src/internal/clis/` | S:95 R:90 A:95 D:95 |
| 3 | Certain | `auth.check` evaluates `env` → `files` (`os.Stat` size > 0 regular file) → `argv` (exit code only, `io.Discard`, 3 s timeout, process-group isolated) and never leaks secrets | Plan G1 contract, Open Decisions standing default, and Constitution VII strictly mandate fast non-secret checks first with exit-code-only argv fallback and zero output/content leakage | S:90 R:85 A:95 D:90 |
| 4 | Certain | `gig auth status [cli]` prints all known CLIs when unnamed (including `not_installed`), returns a 1-element list when named, and always exits 0 on valid lookups | Mirrors `gig skills dirs [cli]` and `gig events ls [cli]` list/named conventions while reporting `not_installed` / `unauthenticated` as data rather than operational errors | S:85 R:85 A:90 D:80 |
| 5 | Certain | `gig doctor` emits non-fatal `auth:<cli>` rows only for installed CLIs used by the active roster that configure `auth.check` (`OK` on ready, `Warn` with login command on unauthenticated) | Plan G1 contract specifies "non-fatal `auth:<cli>` check for installed CLIs used by the active roster (warns when `unauthenticated` and prints the `login` command)", mirroring `env:<cli>` roster scoping | S:90 R:85 A:90 D:85 |
| 6 | Certain | Refresh `verified:` on all 7 shipped YAMLs to the versions probed live on this machine (`claude 2.1.352`, `codex 0.179.0`, `pi 1.10.0`, `agy 1.6.1`, `copilot 1.0.129`, `opencode 2.5.1`, `kimi 2.10.1`) | Plan Rule 5 directs each step's intake to verify facts against the 7 real installed CLIs and refresh `verified:` where facts were re-checked | S:90 R:95 A:95 D:90 |
| 7 | Certain | Per-CLI `instructions`, `commands`, `home`, and `auth` values derived from live `--help`, docs, and binary string probes across all 7 CLIs (omitting `commands` for `copilot` and `auth.check.files` for `agy`) | Directly verified against installed binaries on this machine; `agy` uses `agy login --status` because `~/.gemini/config/config.json` is non-auth config, and `copilot` has no dedicated custom slash-command directory | S:85 R:90 A:90 D:80 |

7 assumptions (7 certain, 0 confident, 0 tentative, 0 unresolved).
