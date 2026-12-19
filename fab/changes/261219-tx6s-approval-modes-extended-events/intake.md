# Intake: Approval Modes & Extended Lifecycle Events (G2)

**Change**: 261219-tx6s-approval-modes-extended-events
**Created**: 2026-12-19

## Origin

> Execute step G2 (Approval modes (approval: + --approval) + extended events moments (compact, subagent_start, subagent_end, disable_env) + Codex config.toml auto-enable) of the plan at /home/ubuntu/code/shllai/gig/fab/plans/sahil/26-12-19-gig-cli-facts-v2.md. Read the whole plan first (Decisions and Rules bind you), then implement only the G2 Brief.

Initiated as a one-shot unattended plan step (Step G2 of `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md`, immediately after G1 `261219-v0ix-retire-gemini-cli-facts-auth`). All decisions in the plan's **Decisions**, **Rules**, **Reference: the contracts § G2**, **Briefs § G2**, and **Open decisions (standing defaults)** bind this change. Every CLI fact below was verified read-only against the 7 real installed CLIs on this machine (`claude 2.1.352`, `codex 0.179.0`, `pi 1.10.0`, `agy 1.6.1`, `copilot 1.0.129`, `opencode 2.5.1`, `kimi 2.10.1`).

## Why

Two concrete gaps remain across `gig`'s CLI launch and lifecycle-events contracts:

1. **Hardcoded permission-bypass flags prevent interactive/plan launches.** Every shipped agent CLI currently hardcodes its full-bypass flag (`--permission-mode bypassPermissions`, `--dangerously-bypass-approvals-and-sandbox`, `--dangerously-skip-permissions`, `--yolo`, `--auto`) directly into `start` (and `run` where applicable). Callers (`fab`, `hexokit`, and interactive users) cannot ask for `ask` (interactive approvals) or `plan` mode on a single launch without writing a shadowing `~/.config/gig/clis/<name>.yaml` file or manually duplicating per-CLI flag knowledge.
2. **Incomplete lifecycle event coverage, no hook suppression switch, and Codex setup friction.**
   - `events` currently covers 7 moments (`session_start`, `turn_start`, `tool_start`, `tool_end`, `waiting`, `idle`, `session_end`) and omits `compact`, `subagent_start`, and `subagent_end`, even though most of the 7 shipped CLIs now fire native compaction and/or subagent lifecycle events.
   - Automated probes and callers have no standard environment variable to temporarily suppress gig-installed lifecycle hooks without uninstalling them.
   - Codex requires `features.codex_hooks = true` in `${CODEX_HOME:-~/.codex}/config.toml` for its `hooks.json` entries to run (or be re-enabled if explicitly set `false`), forcing manual editing outside `gig events install`.

Moving approval flags into declarative `approval:` data with a one-launch `--approval` override keeps presets strictly `{cli, model, effort}` (Constitution VI) and keeps default argv 100% byte-identical for all 7 CLIs. Extending `events` with the 3 new moments, `events.disable_env`, and declarative TOML config-flag auto-enable (`features.codex_hooks = true` with ownership tracking in `events.d/<tool>.yaml`) keeps all per-CLI facts in data (Constitution V) and preserves safe, reversible config writes (Constitution XI).

## What Changes

Implement the three parts of the G2 Brief in TDD order (Constitution IX: failing tests committed before implementation for every part; binary link test forbidding `net/http` and `crypto/tls` continues to pass; no changes outside `gig`).

### Part 1: Approval Modes (`approval:` key, `{approval}` placeholder, `--approval` flag)

#### 1.1 Schema, Validation & Flattening (`src/internal/clis/`)

Add closed approval-mode constants and structs in `src/internal/clis/definition.go`:

```go
const (
    ApprovalBypass = "bypass"
    ApprovalAsk    = "ask"
    ApprovalPlan   = "plan"
)

// ApprovalModes lists the closed vocabulary in canonical display order.
var ApprovalModes = []string{ApprovalBypass, ApprovalAsk, ApprovalPlan}

type Approval struct {
    Default string              `yaml:"default,omitempty" json:"default,omitempty"`
    Modes   map[string][]string `yaml:"modes" json:"modes"`
}
```

Add `Approval *Approval` to `Definition`, `raw`, `Full` (`json:"approval,omitempty"`), and `YAMLView` (`yaml:"approval,omitempty"`).

Add derived `Approval []string `yaml:"approval,omitempty" json:"approval,omitempty"`` to `Can` (and `rawCan`), mirroring `can.resume`/`can.fork`/`can.export`/`can.import`:
- `Can.Approval` is derived after flattening from `d.Approval.Modes`, ordered in canonical `ApprovalModes` order (`bypass`, `ask`, `plan`), empty/omitted when `d.Approval == nil`.
- If a definition explicitly writes `can.approval` and it disagrees with the derived list (as a set/canonical list), flattening fails with `can.approval disagrees with approval (approval.modes decides it)`.

Add `PlaceholderApproval = "{approval}"` in `src/internal/clis/raw.go`:
- Update `knownPlaceholder` to accept `PlaceholderApproval` (error message: `(allowed: {model}, {effort}, {dir}, {role}, {approval})`).
- Validate that `{approval}` appears ONLY as a standalone element in `start` or `run` (never embedded inside a larger string like `--mode={approval}`): if `strings.Contains(a, PlaceholderApproval) && a != PlaceholderApproval`, return `fmt.Errorf("%s: {approval} must be its own argument element", field)`.

Validate `approval` in `checkApproval(a *Approval) error`:
- When `a == nil`: valid.
- `len(a.Modes) == 0`: error `approval.modes must define at least one mode`.
- Every key in `a.Modes` must be in `ApprovalModes`; unknown key returns `fmt.Errorf("approval.modes: %q is not a known mode (known: %s)", mode, strings.Join(ApprovalModes, ", "))`.
- For each mode's `[]string`: an empty slice `[]` is valid (emits 0 args). For any non-empty slice, every element must be non-empty (`""` is an error) and must contain no `{…}` placeholders (`checkArgvCommand` minus the non-empty-list rule, or explicit check).
- `a.Default`:
  - If non-empty: must be in `ApprovalModes` AND present as a key in `a.Modes` (else error naming the invalid/missing default).
  - If empty: valid only when `ApprovalBypass` is a key in `a.Modes` (defaults to `ApprovalBypass`); otherwise error `approval.default is required when bypass is not in approval.modes`.

`extends` semantics in `src/internal/clis/flatten.go`:
- `approval` is replace-whole: absent (`nil`) inherits from parent; present replaces whole (same as `meta`, `home`, `instructions`, `commands`, `auth`, `skills`, `screen`).
- After flattening, normalize `d.Approval.Default` to `ApprovalBypass` if `d.Approval != nil && d.Approval.Default == ""` (on a cloned copy so parent raw data is never mutated).
- Helper on `Definition`:
  - `(d *Definition) DefaultApproval() string` — returns `""` when `d.Approval == nil`, else `d.Approval.Default` (normalized to `bypass`).
  - `(d *Definition) ApprovalArgs(mode string) ([]string, error)` — validates mode against `d.Approval`.

#### 1.2 Placeholder Substitution (`src/internal/clis/substitute.go`)

Add `Approval []string` to `clis.Vars`.

Update `Substitute(argv []string, v Vars) []string`:
- When an element equals `PlaceholderApproval`:
  - If `len(v.Approval) == 0`: drop ONLY that element (do **not** drop any preceding `-`-prefixed flag, because `{approval}` is a standalone splice, not a flag's value — e.g. `claude -p {approval}` with `ask: []` MUST keep `-p`!).
  - If `len(v.Approval) > 0`: splice all elements of `v.Approval` in place.
- Update `Definition.StartForInstallCheck(cwd string)` to populate `vars.Approval` with `d.Approval.Modes[d.DefaultApproval()]` when `d.Approval != nil`.

#### 1.3 Verified Shipped `approval:` Definitions (All 7 Shipped CLIs)

Every shipped CLI migrates to `approval:` with `default: bypass` and `{approval}` in `start` (and `run` where the bypass flag currently lives), producing **byte-identical** default `start` and `run` argv to today:

1. **`claude`** (`src/internal/clis/shipped/claude.yaml`, verified `2.1.352`):
   - `start: [claude, "{approval}", -n, "{dir}", --model, "{model}", --effort, "{effort}"]`
   - `run: [claude, -p, "{approval}", --model, "{model}", --effort, "{effort}"]`
   - `approval`:
     ```yaml
     approval:
       default: bypass
       modes:
         bypass: ["--permission-mode", "bypassPermissions"]
         ask: []
         plan: ["--permission-mode", "plan"]
     ```
2. **`codex`** (`src/internal/clis/shipped/codex.yaml`, verified `0.179.0`):
   - `start: [codex, "{approval}", -m, "{model}", -c, "model_reasoning_effort={effort}"]`
   - `run: [codex, exec, "{approval}", -m, "{model}", -c, "model_reasoning_effort={effort}"]`
   - `approval` (verified via `codex --help` and `codex exec --help`: no `--plan` flag exists; omit `plan` per standing default):
     ```yaml
     approval:
       default: bypass
       modes:
         bypass: ["--dangerously-bypass-approvals-and-sandbox"]
         ask: []
     ```
3. **`pi`** (`src/internal/clis/shipped/pi.yaml`, verified `1.10.0`):
   - `start: [pi, "{approval}", --model, "{model}", --thinking, "{effort}"]`
   - `run: [pi, -p, "{approval}", --model, "{model}", --thinking, "{effort}"]`
   - `approval` (verified via `pi --help`: pi runs tools directly with no built-in tool approval prompts and no built-in `--plan` flag — `--plan` is extension-only; only `bypass` is natively supported):
     ```yaml
     approval:
       default: bypass
       modes:
         bypass: []
     ```
4. **`agy`** (`src/internal/clis/shipped/agy.yaml`, verified `1.6.1`):
   - `start: [agy, "{approval}", --model, "{model}", --effort, "{effort}"]`
   - `run: [agy, "{approval}", --print-timeout, 120m, --model, "{model}", --effort, "{effort}"]`
   - `approval` (verified via `agy --help`: `--dangerously-skip-permissions` and `--mode plan`):
     ```yaml
     approval:
       default: bypass
       modes:
         bypass: ["--dangerously-skip-permissions"]
         ask: []
         plan: ["--mode", "plan"]
     ```
5. **`copilot`** (`src/internal/clis/shipped/copilot.yaml`, verified `1.0.129`):
   - `start: [copilot, "{approval}", --model, "{model}", --reasoning-effort, "{effort}"]`
   - `run: [copilot, "{approval}", -s, --model, "{model}", --reasoning-effort, "{effort}"]`
   - `approval` (verified via `copilot --help`: `--yolo` and `--plan`):
     ```yaml
     approval:
       default: bypass
       modes:
         bypass: ["--yolo"]
         ask: []
         plan: ["--plan"]
     ```
6. **`opencode`** (`src/internal/clis/shipped/opencode.yaml`, verified `2.5.1`):
   - `start: [opencode, "{approval}", -m, "{model}"]`
   - `run: [opencode, run, "{approval}", -m, "{model}"]`
   - `approval` (verified via `opencode --help` & `opencode run --help`: `--auto`; no `--plan` flag exists; omit `plan`):
     ```yaml
     approval:
       default: bypass
       modes:
         bypass: ["--auto"]
         ask: []
     ```
7. **`kimi`** (`src/internal/clis/shipped/kimi.yaml`, verified `2.10.1`):
   - `start: [kimi, "{approval}", -m, "{model}"]`
   - `run: [kimi, -m, "{model}"]` *(unchanged — `kimi` `run` did not carry `--auto`, so keeping `{approval}` out of `run` preserves byte-identical default `run` argv)*
   - `approval` (verified via `kimi --help`: `--auto` for Never Ask bypass mode, omitting it for interactive approvals, `--plan` for plan mode):
     ```yaml
     approval:
       default: bypass
       modes:
         bypass: ["--auto"]
         ask: []
         plan: ["--plan"]
     ```

#### 1.4 Resolver, CLI Flag, Output & Completion (`src/internal/resolve/`, `src/cmd/gig/`, `src/internal/render/`)

- **`resolve.Flags`**: add `Approval string`.
- **`resolve.FieldApproval = "approval"`**.
- **`resolve.Origin`**: add `Approval string`.
- **`resolve.Decision`**: add `Approval string `json:"approval,omitempty"`` (additive in schema-1 `who --json`).
- **Resolution behavior in `resolve.Resolve`**:
  - When `flags.Approval != ""`:
    - If `flags.Approval` is not in `clis.ApprovalModes` (`bypass`, `ask`, `plan`): return a usage error (exit 2) — also validate early in `lookupRequest.resolve` before loading config so bad flag values are always exit 2 even without `$HOME`.
    - If `def.Approval == nil`: return operational error (exit 1): `fmt.Errorf("CLI %q does not declare approval modes", def.Name)`.
    - If `args, ok := def.Approval.Modes[flags.Approval]; !ok`: return operational error (exit 1): `fmt.Errorf("CLI %q does not support approval mode %q (supported: %s)", def.Name, flags.Approval, strings.Join(def.Can.Approval, ", "))`.
    - Otherwise set resolved `approval = flags.Approval`, `approvalLayer = LayerFlag`, `approvalArgs = args`.
  - When `flags.Approval == ""`:
    - If `def.Approval != nil`: `approval = def.DefaultApproval()`, `approvalLayer = LayerCLI`, `approvalArgs = def.Approval.Modes[approval]`.
    - If `def.Approval == nil`: `approval = ""`, `approvalLayer = layerNone`, `approvalArgs = nil`.
  - Pass `Approval: approvalArgs` in `clis.Vars` to `clis.Substitute` for both `def.Start` and `def.Run`.
  - Include `FieldApproval` in `LayerFlag` (when `flags.Approval != ""`) and `LayerCLI` (when `def.Approval != nil`, recording `def.DefaultApproval()`) in `sources(...)`.
- **CLI flag `--approval`**:
  - Constant `approvalFlag = "approval"` in `src/cmd/gig/lookup.go`.
  - Register `--approval` on `who`, `start`, and `run` inside `lookupRequest.addFlags` (no short flag):
    `cmd.Flags().StringVar(&r.flags.Approval, approvalFlag, "", "approval mode for this "+scope+" (bypass, ask, plan; not saved)")`
  - Add `"--" + approvalFlag: true` to `valueFlags` in `src/cmd/gig/main.go` so shorthand rewriting (`gig --approval ask worker`), completion normalization, and `jsonRequested` treat `--approval` as a value-taking flag.
  - Reject `--approval` with `gig who --all` (exit 2, updating the mutual-exclusion message to include `--approval`).
  - Register completion `completeApprovals` in `src/cmd/gig/complete.go` via `completeCLIOptions(cmd, prefix, func(def *clis.Definition) []string { return def.Can.Approval })`.
- **Human rendering (`src/internal/render/render.go`)**:
  - In `render.Who(d)`: when `d.Approval != ""`, render an `approval` row after `prompt` (before `chat`) with source `originLabel(d.Origin.Approval, d.Preset, cliName, "--approval")`.
  - Update existing line-indexed assertions in `src/cmd/gig/who_test.go` (`TestWho_HumanLayout`) and `src/cmd/gig/clis_test.go` (`kimi` YAML view now shows `"{approval}"` and `approval:`).

---

### Part 2: Extended `events` Moments & `events.disable_env`

#### 2.1 Extended Moment Vocabulary (`src/internal/clis/`)

Add three additive moments to `src/internal/clis/definition.go`:

```go
const (
    MomentCompact       = "compact"
    MomentSubagentStart = "subagent_start"
    MomentSubagentEnd   = "subagent_end"
)

var Moments = []string{
    MomentSessionStart, MomentTurnStart, MomentToolStart, MomentToolEnd,
    MomentWaiting, MomentIdle, MomentSessionEnd,
    MomentCompact, MomentSubagentStart, MomentSubagentEnd,
}
```

#### 2.2 Optional `events.disable_env` (`src/internal/clis/`, `src/internal/events/`)

- Add `DisableEnv string `yaml:"disable_env,omitempty" json:"disable_env,omitempty"`` to `clis.Events` and `DisableEnv *string `yaml:"disable_env"`` to `rawEvents`.
- Validation (`checkRawEvents` and `checkEvents`):
  - If `DisableEnv` is non-empty, it MUST match `envNameRE` (`^[A-Za-z_][A-Za-z0-9_]*$`), else error: `events.disable_env %q must be a bare environment variable name`.
  - Empty string is allowed (and clears a parent's value in `overlayEvents`, just like `reply` and `note`).
  - Include `e.DisableEnv == nil` in the empty-events check in `checkRawEvents`.
- Surfacing in `gig events ls`:
  - Add `DisableEnv string `json:"disable_env,omitempty"`` to `events.ListRow` (additive in JSON; populated from `def.Events.DisableEnv`).
  - Also shown in `gig clis show` YAML and JSON automatically via `clis.Events`.
- **Runtime suppression in installed hook wrappers**:
  - Shell-command installers (`nested-json`, `named-json`, `hook-file`, `toml-block`) via `BuildCommand` in `src/internal/events/command.go`:
    - When `disableEnv == ""`: unchanged (`/bin/sh -c '( <quoted argv> ) >/dev/null 2>&1; exit 0' gig-events:<tool>` or with `printf "%s\n" <reply>`).
    - When `disableEnv != ""`:
      ```sh
      /bin/sh -c '[ -n "${<VAR>:-}" ] || ( <quoted argv> ) >/dev/null 2>&1; exit 0' gig-events:<tool>
      ```
      (and when `reply != ""`, `printf "%s\n" <quoted reply>` replaces `exit 0` so the reply still fires and the hook still exits 0).
    - `MarkedTool` continues to recognize this command cleanly because the outer `/bin/sh -c '<body…>' gig-events:<tool>` grammar is unchanged!
  - JS-file installers (`opencode-plugin`, `pi-extension`) in `src/internal/events/install_jsfile.go`:
    - When `def.Events.DisableEnv != ""`: emit `const DISABLE_ENV = "<VAR>";` in `jsTables` and check `if (DISABLE_ENV && process.env[DISABLE_ENV]) return;` at the top of `report(moment, id)`.
    - When `def.Events.DisableEnv == ""`: keep existing generated JS byte-identical (no `DISABLE_ENV` emitted, or only check when set).
- Set `disable_env: GIG_HOOKS_DISABLED` in `events:` across all 7 shipped CLI YAMLs so callers can uniformly suppress gig-installed hooks during automated probes by exporting `GIG_HOOKS_DISABLED=1`.

#### 2.3 Verified Per-CLI Extended Moment Mappings (All 7 Shipped CLIs)

Verified directly against each installed CLI binary/docs on this machine:

| CLI | Version | `compact` | `subagent_start` | `subagent_end` | Notes |
|---|---|---|---|---|---|
| `claude` | 2.1.352 | `[{ event: PreCompact }, { event: PostCompact }]` | `[{ event: SubagentStart }]` | `[{ event: SubagentStop }]` | All 4 native events verified in binary |
| `codex` | 0.179.0 | `[{ event: PreCompact }, { event: PostCompact }]` | `[{ event: SubagentStart }]` | `[{ event: SubagentStop }]` | All 4 native events verified in binary hooks wire schema |
| `kimi` | 2.10.1 | `[{ event: PreCompact }, { event: PostCompact }]` | `[{ event: SubagentStart }]` | `[{ event: SubagentStop }]` | All 4 native events verified in binary hook runner |
| `copilot` | 1.0.129 | `[{ event: PreCompact }]` | `[{ event: SubagentStart }]` | `[{ event: SubagentStop }]` | Verified via `copilot help hooks` (no `PostCompact`) |
| `pi` | 1.10.0 | `[{ event: session_before_compact }, { event: session_compact }]` | *(omitted)* | *(omitted)* | Verified in `docs/extensions.md`; no native subagent extension events |
| `opencode` | 2.5.1 | `[{ event: session.compaction.started }, { event: session.compaction.ended }]` | *(omitted)* | *(omitted)* | Verified in binary event schemas; child subagent sessions are filtered by root-session rule |
| `agy` | 1.6.1 | *(omitted)* | *(omitted)* | *(omitted)* | Verified in binary `hooks_go_proto`: only 6 hook types exist (no compact or subagent events) |

Update existing moment-count / moment-list assertions in `src/cmd/gig/events_test.go` (`claude` now has 13 entries instead of 9) and `src/cmd/gig/events_pi_test.go` (`pi` now includes `compact`).

---

### Part 3: Codex `config.toml` Auto-Enable + Docs + Demo

#### 3.1 Declarative `events.config_flag` Data Schema (`src/internal/clis/`)

Per Constitution V ("Agent CLIs Are Data", no `if def.Name == "codex"` code paths), add an optional declarative `config_flag` sub-key on `clis.Events`:

```go
// EventConfigFlag describes a boolean key in a TOML config file that must be
// enabled for the CLI's hooks to fire (e.g., Codex's features.codex_hooks = true).
type EventConfigFlag struct {
    Path    string `yaml:"path" json:"path"`
    Section string `yaml:"section" json:"section"`
    Key     string `yaml:"key" json:"key"`
}
```

Add `ConfigFlag *EventConfigFlag `yaml:"config_flag,omitempty" json:"config_flag,omitempty"`` to `clis.Events` and `rawEvents`:
- Validation (`checkRawEvents` and `checkEvents`):
  - `Path`: required, validated with `validSkillDir` (and expanded at call time with `..` refusal, identical to `events.path`).
  - `Section`: required, bare TOML key matching `^[A-Za-z0-9_-]+$`.
  - `Key`: required, bare TOML key matching `^[A-Za-z0-9_-]+$`.
- `overlayEvents`: child-wins when `e.ConfigFlag != nil`.

In `src/internal/clis/shipped/codex.yaml`:

```yaml
events:
  installer: { reader: nested-json }
  path: "${CODEX_HOME:-~/.codex}/hooks.json"
  disable_env: GIG_HOOKS_DISABLED
  config_flag:
    path: "${CODEX_HOME:-~/.codex}/config.toml"
    section: features
    key: codex_hooks
  moments:
    session_start:  [{ event: SessionStart }]
    turn_start:     [{ event: UserPromptSubmit }]
    tool_start:     [{ event: PreToolUse }]
    tool_end:       [{ event: PostToolUse }]
    waiting:        [{ event: PermissionRequest }]
    idle:           [{ event: Interrupt }, { event: Stop }]
    session_end:    [{ event: SessionEnd }]
    compact:        [{ event: PreCompact }, { event: PostCompact }]
    subagent_start: [{ event: SubagentStart }]
    subagent_end:   [{ event: SubagentStop }]
  payload: { chat_field: session_id, mid_turn_sources: [compact] }
  note: "gig enables features.codex_hooks in config.toml automatically. Codex still skips new hooks until they are trusted: run codex, open /hooks and trust them."
```

#### 3.2 Atomic TOML Flag Editor & Ownership Tracking (`src/internal/events/`)

Implement a line-preserving TOML boolean-flag editor (e.g. `src/internal/events/config_flag.go`) reusing `withConfig`, `resolveConfig`, `DotDotPathError`, `tomlContexts`, `parseTOMLTableHeaderParts`, and `parseTOMLKeyParts`:

- **Safety rules** (identical to all other installers):
  - Expand `config_flag.path` at call time via `clis.ExpandSkillDir`; refuse `..` in expanded path or any symlink target.
  - 4 MiB cap; refuse non-regular files (FIFO/dir/device) without blocking.
  - Follow symlinks and atomic-write in the target's directory preserving existing file mode (new file: `0600`, missing parent dir: `0755`).
  - Preserve all existing TOML sections, keys, comments, line endings (LF/CRLF), and formatting — NEVER re-serialize or print the file contents (Constitution VII).
  - Refuse malformed TOML (unfinished string/array/table) without modifying the file.

- **Enable behavior during `gig events install`** (when `def.Events.ConfigFlag != nil` and hook install succeeded):
  - Inspect `<config.toml>` for `[<section>]` `<key>` (and top-level dotted `<section>.<key>`):
    1. **Already `true`**: leave `config.toml` untouched; return `flipped = false`.
    2. **Currently `false`** (under `[<section>]` or dotted `<section>.<key>`): rewrite that boolean value to `true` in place (preserving indentation and trailing inline comment); return `flipped = true, prev = "false"`.
    3. **Key absent, `[<section>]` table exists**: insert `<key> = true` inside `[<section>]` (after the last key/body line of `[<section>]`, before the next table header or EOF); return `flipped = true, prev = "absent"`.
    4. **File missing or `[<section>]` table absent**: create file (if missing) or append `[<section>]\n<key> = true\n` (ensuring a leading newline separator if file is non-empty); return `flipped = true, prev = "absent"`.
  - Under `--dry-run`: compute whether `config.toml` would change without writing `config.toml` or `events.d/<tool>.yaml`; if hooks were `unchanged` but `config.toml` would change, report `ActionWouldWrite` (or `ActionWritten` when not dry-run).
  - **Recording in `events.d/<tool>.yaml`** (`src/internal/events/record.go`):
    - Extend the record YAML struct additively (remaining 100% backward-compatible with existing `{argv: [...]}` records):
      ```yaml
      argv:
        - my-hook
        - "{moment}"
      codex_config_enabled: true
      codex_config_prev: false   # omitted when previously absent; "false" only when flipped from explicit false
      ```
    - Set `codex_config_enabled: true` **only** if `gig` flipped the flag from absent/false **or** the tool's existing `events.d/<tool>.yaml` record already had `codex_config_enabled: true` (preserving ownership across idempotent re-installs!). If the user already had `codex_hooks = true` before install, do NOT set `codex_config_enabled: true`.

- **Revert behavior during `gig events rm`** (when `def.Events.ConfigFlag != nil` and hook removal succeeded):
  - Read existing `events.d` records before deleting `<tool>`'s record.
  - Inspect `def`'s hooks file (`inst.Present(def)`) to check whether any **other** marked tool still has hooks present in that CLI's `hooks.json`.
  - **If NO other marked tool remains in `hooks.json`**:
    - Check if `<tool>`'s record has `codex_config_enabled: true` (or if `--by <tool>` is removing the last tool and `<tool>` owns `codex_config_enabled: true`).
    - If YES (and not `--dry-run`):
      - If `codex_config_prev == "false"`: restore `<key> = false` in place.
      - Otherwise (was absent): delete the `<key> = true` line; if `[<section>]` now contains no remaining keys or comments, delete the `[<section>]` header too (collapsing extra blank lines cleanly, leaving all other sections and keys intact).
      - If `--cli` was given (so `<tool>`'s record stays), clear `codex_config_enabled` / `codex_config_prev` on `<tool>`'s record since it has been reverted.
    - If the user had `codex_hooks = true` prior to install (`codex_config_enabled` is false): leave `config.toml` untouched!
  - **If another marked tool (e.g. tool B) STILL has hooks in `hooks.json`**:
    - Leave `config.toml` untouched (`codex_hooks = true` stays enabled for tool B).
    - If `<tool>`'s record had `codex_config_enabled: true` and `<tool>`'s record is being deleted (non-`--cli` rm) or `--cli`-scoped rm removed `<tool>` from Codex: hand off `codex_config_enabled: true` (and `codex_config_prev`) to one remaining present tool's `events.d/<other>.yaml` record (if it exists) so removing the last remaining tool later still reverts `config.toml` cleanly!

#### 3.3 Docs, Skill Sync & PR Evidence Demo

- Update `docs/specs/cli-support.md`:
  - Axis 5 status: `Shipped` (remove `*(expanding in G2)*`).
  - Axis 12 status: `Shipped` (replace `Planned *(G2)*`).
  - Update **Planned Expansion** table G2 columns (`Approval Modes (G2)` and `Extended Events (G2)`) for all 7 CLIs replacing `planned` with `✓` / `—` and exact caveats:
    - Approval Modes: `claude` ✓ (`bypass`, `ask`, `plan`), `codex` ✓ (`bypass`, `ask`), `pi` ✓ (`bypass`), `agy` ✓ (`bypass`, `ask`, `plan`), `copilot` ✓ (`bypass`, `ask`, `plan`), `opencode` ✓ (`bypass`, `ask`), `kimi` ✓ (`bypass`, `ask`, `plan`).
    - Extended Events: `claude` ✓ (10/10 + `disable_env`), `codex` ✓ (10/10 + `disable_env` + auto `config.toml`), `kimi` ✓ (10/10 + `disable_env`), `copilot` ✓ (10/10 + `disable_env`), `pi` ✓ (8/10: `compact` + `disable_env`), `opencode` ✓ (5/10: `compact` + `disable_env`), `agy` `—` (`disable_env` only; no compact/subagent hooks).
- Update `docs/site/clis.md` with approval modes, extended moments (`compact`, `subagent_start`, `subagent_end`), `disable_env`, and Codex `config.toml` auto-enable.
- Update `docs/site/skill.md` and run `just sync-skill` (keeping `src/cmd/gig/skill.md` in sync, enforced by test).
- Add a committed demo `docs/demos/approval-and-events.demo` demonstrating `gig who --approval ask|plan`, unsupported mode exit 1, `gig events ls`, `gig events install --by demo --cli codex` showing `config.toml` flip and revert on `rm`, and generate Before/After evidence via `just demo approval-and-events --before`.

## Affected Memory

- `resolution/agent-cli-definitions`: (modify) Add `approval:` key, `{approval}` placeholder, `can.approval` derivation, extended `events.moments` (`compact`, `subagent_start`, `subagent_end`), `events.disable_env`, and `events.config_flag`, plus updated shipped CLI definitions.
- `resolution/roles-and-resolver`: (modify) Add `--approval` flag resolution, `Decision.Approval`, `Origin.Approval`, source layer entries, and unsupported-mode refusal.
- `resolution/lifecycle-events`: (modify) Add the 3 extended moments, `events.disable_env` runtime wrapper suppression, `events.config_flag` atomic TOML toggle for Codex `config.toml`, and `events.d` ownership/handoff/revert rules.
- `cli/commands`: (modify) Document `--approval` on `who`/`start`/`run` (including completion and `--all` mutual exclusion), updated `gig events` moments, and Codex `config.toml` auto-enable/revert.
- `cli/json-envelope`: (modify) Document additive `can.approval`, `who` `result.approval`, `clis show` `approval`/`events.disable_env`/`events.config_flag`, and `events ls` `disable_env`.

## Impact

- `src/internal/clis/`: `definition.go`, `raw.go`, `flatten.go`, `substitute.go`, `events.go`, `shipped/{claude,codex,pi,agy,copilot,opencode,kimi}.yaml`, plus unit tests (`substitute_test.go`, `load_test.go`, `events_test.go`, `facts_test.go`).
- `src/internal/resolve/`: `resolve.go`, `resolve_test.go`.
- `src/internal/events/`: `command.go`, `events.go`, `record.go`, `install_jsfile.go`, new `config_flag.go`, plus unit tests.
- `src/internal/render/`: `render.go`, `render_test.go`.
- `src/cmd/gig/`: `lookup.go`, `who.go`, `start.go`, `run.go`, `main.go`, `complete.go`, `events.go`, `skill.md`, plus binary integration tests (`who_test.go`, `launch_test.go`, `clis_test.go`, `complete_test.go`, `events_test.go`, `events_codex_test.go`, `events_pi_test.go`, etc.).
- `docs/`: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, new `docs/demos/approval-and-events.demo`.
- Zero new Go module dependencies; binary link test (`net/http`, `crypto/tls` forbidden) remains enforced.

## Open Questions

None — all design choices are bound by `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md` (Decisions, Rules, Open decisions standing defaults) and verified directly against the 7 installed CLIs.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Default `--approval` resolves to `approval.default` (`bypass`) and produces byte-identical `start` and `run` argv for all 7 shipped CLIs | Explicitly mandated by plan Decisions and Reference § G2; verified against all 7 shipped YAML files (including keeping `kimi` `run` without `{approval}` because `kimi` `run` currently omits `--auto`) | S:95 R:90 A:95 D:95 |
| 2 | Certain | Closed approval mode vocabulary is `bypass`, `ask`, `plan`; omitting `plan` on CLIs without a native plan flag (`codex`, `opencode`, `pi`) and omitting `ask` on `pi` (which has no built-in tool approval prompts) causes `--approval <unsupported>` to exit 1 naming supported modes | Plan Reference § G2 + Open decisions standing default + live `--help` verification on all 7 CLIs (`codex 0.179.0`, `opencode 2.5.1`, `pi 1.10.0`) | S:90 R:85 A:95 D:90 |
| 3 | Certain | Unknown `--approval` mode value (outside `bypass`, `ask`, `plan`) is a usage error (exit 2); valid mode unsupported by the resolved CLI is an operational error (exit 1) | Matches gig's exit code convention (Constitution II: exit 2 usage, exit 1 operational) and Plan Reference § G2 | S:90 R:90 A:95 D:90 |
| 4 | Certain | `can.approval` is derived from `approval.modes` in canonical order (`bypass`, `ask`, `plan`) and refuses conflicting hand-written `can.approval` | Follows exact existing `can.resume`/`can.fork`/`can.export`/`can.import` derivation rule in `src/internal/clis/flatten.go` | S:85 R:90 A:95 D:90 |
| 5 | Certain | `{approval}` must be a standalone argv element in `start`/`run`, splicing 0..N args cleanly without dropping a preceding `-`-flag when empty | Necessary so `claude -p {approval}` with `ask: []` preserves `-p` instead of dropping it like `{model}`/`{effort}` empty-placeholder drop | S:90 R:90 A:95 D:95 |
| 6 | Certain | Extended moment vocabulary adds `compact`, `subagent_start`, `subagent_end` to `clis.Moments` after the core 7, mapping only genuinely supported native events verified on each of the 7 installed CLIs | Explicitly required by Plan Reference § G2 and Rule 5; verified live against all 7 installed binaries/docs | S:95 R:90 A:95 D:95 |
| 7 | Confident | `events.disable_env` is set to `GIG_HOOKS_DISABLED` across all 7 shipped CLIs, surfaced in `events ls` JSON and `clis show`, and checked at runtime by both shell-command wrappers (`[ -n "${VAR:-}" ]` guard) and JS-file installers (`process.env[DISABLE_ENV]`) | Plan Reference § G2 suggests `GIG_HOOKS_DISABLED` checked by installed wrappers or surfaced in metadata; doing both gives callers a uniform suppression mechanism across all 7 CLIs while keeping the observer contract (`exit 0`, optional `reply`) and `MarkedTool` ownership intact | S:75 R:75 A:80 D:75 |
| 8 | Confident | Codex `config.toml` auto-enable is expressed declaratively via `events.config_flag: { path, section, key }` rather than hardcoding `def.Name == "codex"`, while persisting `codex_config_enabled: true` (and optional `codex_config_prev: false`) in `events.d/<tool>.yaml` with handoff when multiple tools are installed | Satisfies both Constitution V (no per-CLI code paths) and Plan Reference § G2 (`codex_config_enabled: true` in `events.d/<tool>.yaml`, atomic TOML edit preserving all sections, clean revert when last tool is removed without reverting pre-existing user `true`) | S:80 R:75 A:80 D:75 |
| 9 | Confident | `render.Who` adds an aligned `approval` row when `d.Approval != ""` showing the resolved mode and source (`--approval` or `cli <name>`) | Matches `model`, `effort`, and `chat` rows in `render.Who`; human output stays aligned and transparent about active approval mode | S:70 R:85 A:80 D:75 |

9 assumptions (6 certain, 3 confident, 0 tentative, 0 unresolved).
