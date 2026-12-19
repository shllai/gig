# Intake: Declarative Install & Upgrade Facts (G3)

**Change**: 261219-r1w6-declarative-install-upgrade-facts
**Created**: 2026-12-19

## Origin

> Execute step G3 (Declarative install: / upgrade: facts (CLIs & ACP adapters) + gig clis install|upgrade + doctor install hints) of the plan at /home/ubuntu/code/shllai/gig/fab/plans/sahil/26-12-19-gig-cli-facts-v2.md. Read the whole plan first (Decisions and Rules bind you), then implement only the G3 Brief.

Initiated as a one-shot unattended plan step (Step G3 of `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md`, immediately after G1 `261219-v0ix-retire-gemini-cli-facts-auth` and G2 `261219-tx6s-approval-modes-extended-events`). All decisions in the plan's **Decisions**, **Rules**, **Reference: the contracts § G3**, and **Briefs § G3** bind this change. Every CLI install/upgrade method and ACP adapter package below was verified read-only against the 7 real installed CLIs, Homebrew (`brew info`, `brew search`), and npm (`npm view`) on this machine (`claude 2.1.352`, `codex 0.179.0`, `pi 1.10.0`, `agy 1.6.1`, `copilot 1.0.129`, `opencode 2.5.1`, `kimi 2.10.1`).

## Why

1. **No declarative install or upgrade path for agent CLIs or ACP adapters.** `gig` knows every CLI's launch flags, models, skills, chats, lifecycle events, auth checks, and approval modes, and `gig doctor` already detects missing executables and older/drifted versions — yet neither `gig` nor its callers (`fab`, `hexokit`, `shll`, or users setting up a new machine) can ask how to install or upgrade a CLI or its separate ACP adapter (`claude-agent-acp`, `codex-acp`, `pi-acp`), nor run the right package manager without hardcoding per-CLI Homebrew/npm package names outside `gig`.
2. **Doctor reports problems without actionable remediation.** When `gig doctor` finds a missing CLI (`cli:<name>` `warn`/`fail`) or an installed version older than the definition's `verified` version (`version:<name>`), it currently prints no command to fix it.
3. **Why declarative data + direct package-manager execution.** Storing `install: { methods, acp_adapter? }` inside each CLI's YAML definition honors Constitution V (Agent CLIs Are Data) so user-defined or updated CLIs need no Go code changes. Executing the declared package-manager argv directly via `os/exec` (with no shell and zero `net/http` or `crypto/tls` imports) honors Constitution I, II, VIII, and the binary-link rule while keeping `--dry-run` and `--json` completely deterministic for UIs and automation.

## What Changes

Implement the three parts of the G3 Brief in strict TDD order (Constitution IX: failing tests written and committed before the implementation commit for every part; binary link-check test forbidding `net/http` and `crypto/tls` continues to pass; no edits outside `gig`).

### Part 1: `install:` Schema, Validation, Flattening & Shipped Data (`src/internal/clis/`)

#### 1.1 Types & JSON/YAML Views (`src/internal/clis/definition.go`)

Add the closed manager vocabulary and structs:

```go
// Closed package-manager vocabulary for declarative install/upgrade methods.
const (
	InstallManagerBrew   = "brew"
	InstallManagerNPM    = "npm"
	InstallManagerUV     = "uv"
	InstallManagerBun    = "bun"
	InstallManagerPip    = "pip"
	InstallManagerCargo  = "cargo"
	InstallManagerScript = "script"
	InstallManagerBinary = "binary"
)

// InstallManagers lists the closed vocabulary in canonical order.
var InstallManagers = []string{
	InstallManagerBrew, InstallManagerNPM, InstallManagerUV, InstallManagerBun,
	InstallManagerPip, InstallManagerCargo, InstallManagerScript, InstallManagerBinary,
}

// InstallMethod describes one package-manager way to install and/or upgrade a
// CLI or ACP adapter.
type InstallMethod struct {
	Manager string   `yaml:"manager" json:"manager"`
	Check   []string `yaml:"check,omitempty" json:"check,omitempty"`
	Install []string `yaml:"install,omitempty" json:"install,omitempty"`
	Upgrade []string `yaml:"upgrade,omitempty" json:"upgrade,omitempty"`
}

// ACPAdapterInstall describes how to install/upgrade a CLI's separate ACP
// adapter package (omitted for CLIs with native ACP support).
type ACPAdapterInstall struct {
	Binary  string          `yaml:"binary" json:"binary"`
	Methods []InstallMethod `yaml:"methods" json:"methods"`
}

// Install holds declarative install/upgrade methods for a CLI and, optionally,
// its separate ACP adapter.
type Install struct {
	Methods    []InstallMethod    `yaml:"methods,omitempty" json:"methods,omitempty"`
	ACPAdapter *ACPAdapterInstall `yaml:"acp_adapter,omitempty" json:"acp_adapter,omitempty"`
}
```

Add `Install *Install` to:
- `Definition` (`Install *Install // nil when the definition declares no install/upgrade methods`)
- `raw` (`Install *Install `yaml:"install"``)
- `Full` (`Install *Install `json:"install,omitempty"``) — surfaced in `gig clis show <name> --json` and `gig clis --json --full`
- `YAMLView` (`Install *Install `yaml:"install,omitempty"``) — surfaced in `gig clis show <name>`
- **NOT** added to `Summary` — omitted from compact `gig clis --json` (strictly additive compatibility).

#### 1.2 Strict Decode & Validation (`src/internal/clis/raw.go`)

`decode` already enforces `dec.KnownFields(true)` so unknown keys inside `install`, `install.methods[]`, or `install.acp_adapter` are rejected automatically.

Add `checkInstall(inst *Install) error` called from `(r raw) validate()`:
- When `inst == nil`: valid.
- When `len(inst.Methods) == 0 && inst.ACPAdapter == nil`: error `"install must define methods or acp_adapter"`.
- When `len(inst.Methods) > 0`: validate via `checkInstallMethods("install.methods", inst.Methods)`.
- When `inst.ACPAdapter != nil`:
  - `Binary`: must satisfy `validProcessName(inst.ACPAdapter.Binary)` (non-empty, no `/`, no whitespace); otherwise error `"install.acp_adapter.binary is required and must be a bare executable name with no slash or whitespace"`.
  - `Methods`: must be non-empty (`len == 0` → error `"install.acp_adapter.methods must define at least one method"`), validated via `checkInstallMethods("install.acp_adapter.methods", inst.ACPAdapter.Methods)`.
- `checkInstallMethods(field string, methods []InstallMethod) error`:
  - Track seen managers in a `map[string]bool` so each manager appears at most once per `methods` list (duplicate → `fmt.Errorf("%s[%d]: duplicate manager %q", field, i, m.Manager)`).
  - `m.Manager` must be in `InstallManagers` (else `fmt.Errorf("%s[%d].manager: %q is not a known manager (known: %s)", field, i, m.Manager, strings.Join(InstallManagers, ", "))`).
  - `m.Check`: if `m.Check != nil`, validate via `checkArgvCommand(fmt.Sprintf("%s[%d].check", field, i), m.Check)` (non-empty list, non-empty `argv[0]`, no `{…}` placeholders).
  - `m.Install`: if `m.Install != nil`, validate via `checkArgvCommand(fmt.Sprintf("%s[%d].install", field, i), m.Install)`.
  - `m.Upgrade`: if `m.Upgrade != nil`, validate via `checkArgvCommand(fmt.Sprintf("%s[%d].upgrade", field, i), m.Upgrade)`.
  - Also reject any empty string element inside `Check`, `Install`, or `Upgrade` (`""` element → `fmt.Errorf("%s[%d] must not be empty", argvField, j)`).
  - Require at least one of `len(m.Install) > 0 || len(m.Upgrade) > 0` (else `fmt.Errorf("%s[%d]: at least one of install or upgrade is required", field, i)`).
- Invalid user definitions fail open with a warning (existing loader behavior).

#### 1.3 `extends` Flattening (`src/internal/clis/flatten.go`)

- Replace-whole semantics: absent (`r.Install == nil`) inherits from parent; present (`r.Install != nil`) replaces whole via a deep copy `cloneInstall(r.Install)` so parent slices are never mutated.

#### 1.4 Verified Shipped `install:` Data (All 7 Shipped CLIs & 3 ACP Adapters)

Verified live against Homebrew (`brew info`) and npm (`npm view`) on 2026-12-19 (`verified:` versions already match all 7 installed binaries):

1. **`claude`** (`src/internal/clis/shipped/claude.yaml`, verified `2.1.352`):
   - `brew` cask `claude-code` (`2.1.352`), `npm` `@anthropic-ai/claude-code` (`2.1.353`)
   - ACP adapter `claude-agent-acp`: `npm` `@agentclientprotocol/claude-agent-acp` (`0.118.1`, bin `claude-agent-acp`)
   ```yaml
   install:
     methods:
       - manager: brew
         install: ["brew", "install", "--cask", "claude-code"]
         upgrade: ["brew", "upgrade", "--cask", "claude-code"]
       - manager: npm
         install: ["npm", "install", "-g", "@anthropic-ai/claude-code"]
         upgrade: ["npm", "install", "-g", "@anthropic-ai/claude-code@latest"]
     acp_adapter:
       binary: claude-agent-acp
       methods:
         - manager: npm
           install: ["npm", "install", "-g", "@agentclientprotocol/claude-agent-acp"]
           upgrade: ["npm", "install", "-g", "@agentclientprotocol/claude-agent-acp@latest"]
   ```

2. **`codex`** (`src/internal/clis/shipped/codex.yaml`, verified `0.179.0`):
   - `brew` cask `codex` (`0.179.0`), `npm` `@openai/codex` (`0.179.0`)
   - ACP adapter `codex-acp`: `brew` formula `codex-acp` (`2.16.1`), `npm` `@agentclientprotocol/codex-acp` (`2.16.1`, bin `codex-acp`)
   ```yaml
   install:
     methods:
       - manager: brew
         install: ["brew", "install", "--cask", "codex"]
         upgrade: ["brew", "upgrade", "--cask", "codex"]
       - manager: npm
         install: ["npm", "install", "-g", "@openai/codex"]
         upgrade: ["npm", "install", "-g", "@openai/codex@latest"]
     acp_adapter:
       binary: codex-acp
       methods:
         - manager: brew
           install: ["brew", "install", "codex-acp"]
           upgrade: ["brew", "upgrade", "codex-acp"]
         - manager: npm
           install: ["npm", "install", "-g", "@agentclientprotocol/codex-acp"]
           upgrade: ["npm", "install", "-g", "@agentclientprotocol/codex-acp@latest"]
   ```

3. **`pi`** (`src/internal/clis/shipped/pi.yaml`, verified `1.10.0`):
   - `brew` formula `pi-coding-agent` (`1.10.0`), `npm` `@earendil-works/pi-coding-agent` (`1.10.0`, bin `pi`)
   - ACP adapter `pi-acp`: `npm` `pi-acp` (`0.0.36`, bin `pi-acp`)
   ```yaml
   install:
     methods:
       - manager: brew
         install: ["brew", "install", "pi-coding-agent"]
         upgrade: ["brew", "upgrade", "pi-coding-agent"]
       - manager: npm
         install: ["npm", "install", "-g", "@earendil-works/pi-coding-agent"]
         upgrade: ["npm", "install", "-g", "@earendil-works/pi-coding-agent@latest"]
     acp_adapter:
       binary: pi-acp
       methods:
         - manager: npm
           install: ["npm", "install", "-g", "pi-acp"]
           upgrade: ["npm", "install", "-g", "pi-acp@latest"]
   ```

4. **`agy`** (`src/internal/clis/shipped/agy.yaml`, verified `1.6.1`):
   - `brew` cask `antigravity-cli` (`1.6.1`, Homebrew caveats confirm `brew upgrade --cask antigravity-cli`); no separate ACP adapter (`agy acp` is native).
   ```yaml
   install:
     methods:
       - manager: brew
         install: ["brew", "install", "--cask", "antigravity-cli"]
         upgrade: ["brew", "upgrade", "--cask", "antigravity-cli"]
   ```

5. **`copilot`** (`src/internal/clis/shipped/copilot.yaml`, verified `1.0.129`):
   - `brew` cask `copilot-cli` (`1.0.129`), `npm` `@github/copilot` (`1.0.129`, bin `copilot`); no separate ACP adapter (`copilot --acp` is native).
   ```yaml
   install:
     methods:
       - manager: brew
         install: ["brew", "install", "--cask", "copilot-cli"]
         upgrade: ["brew", "upgrade", "--cask", "copilot-cli"]
       - manager: npm
         install: ["npm", "install", "-g", "@github/copilot"]
         upgrade: ["npm", "install", "-g", "@github/copilot@latest"]
   ```

6. **`opencode`** (`src/internal/clis/shipped/opencode.yaml`, verified `2.5.1`):
   - `brew` formula `opencode` (`2.5.1`), `npm` `opencode-ai` (bin `opencode`); no separate ACP adapter (`opencode acp` is native).
   ```yaml
   install:
     methods:
       - manager: brew
         install: ["brew", "install", "opencode"]
         upgrade: ["brew", "upgrade", "opencode"]
       - manager: npm
         install: ["npm", "install", "-g", "opencode-ai"]
         upgrade: ["npm", "install", "-g", "opencode-ai@latest"]
   ```

7. **`kimi`** (`src/internal/clis/shipped/kimi.yaml`, verified `2.10.1`):
   - `brew` formula `kimi-code` (`2.10.1`), `npm` `@moonshot-ai/kimi-code` (`2.10.1`, bin `kimi`); no separate ACP adapter (`kimi acp` is native).
   ```yaml
   install:
     methods:
       - manager: brew
         install: ["brew", "install", "kimi-code"]
         upgrade: ["brew", "upgrade", "kimi-code"]
       - manager: npm
         install: ["npm", "install", "-g", "@moonshot-ai/kimi-code"]
         upgrade: ["npm", "install", "-g", "@moonshot-ai/kimi-code@latest"]
   ```

### Part 2: `src/internal/install/` & `gig clis install` / `gig clis upgrade` (`src/cmd/gig/clis.go`)

#### 2.1 Core Logic (`src/internal/install/`)

Create package `internal/install` (Constitution VIII: thin Cobra commands, logic in `internal/`):

```go
const (
	ActionInstall = "install"
	ActionUpgrade = "upgrade"

	TargetCLI = "cli"
	TargetACP = "acp"
)

type Options struct {
	Action string // "install" or "upgrade"
	Method string // optional explicit manager override (--method)
	ACP    bool   // target acp_adapter instead of CLI (--acp)
	DryRun bool   // resolve without executing (--dry-run)
}

type Result struct {
	CLI      string   `json:"cli"`
	Target   string   `json:"target"`
	Binary   string   `json:"binary,omitempty"`
	Action   string   `json:"action"`
	Manager  string   `json:"manager"`
	Argv     []string `json:"argv"`
	DryRun   bool     `json:"dry_run"`
	ExitCode *int     `json:"exit_code,omitempty"`
}
```

- **Target & method resolution (`Resolve(ctx context.Context, def *clis.Definition, opts Options) (Result, error)`)**:
  1. Select candidate `methods` and target `binary`:
     - If `!opts.ACP`: `target = "cli"`, `methods = def.Install.Methods`, `binary` from `def.Process.Binary` (fallback `def.Start[0]`). If `def.Install == nil || len(def.Install.Methods) == 0`, return operational error: `fmt.Errorf("CLI %q declares no install methods", def.Name)`.
     - If `opts.ACP`: `target = "acp"`. If `def.Install == nil || def.Install.ACPAdapter == nil`, return operational error: `fmt.Errorf("CLI %q has no separate ACP adapter (ACP is native or not declared)", def.Name)`. Otherwise `methods = def.Install.ACPAdapter.Methods`, `binary = def.Install.ACPAdapter.Binary`.
  2. Extract the action's argv for a method (`m.Install` for `"install"`, `m.Upgrade` for `"upgrade"`).
  3. **Availability check (`methodAvailable(ctx, m, actionArgv) bool`)**:
     - If `len(m.Check) > 0`: require `exec.LookPath(m.Check[0]) == nil`, then run `m.Check` directly (no shell, `proc.Isolate(cmd)`, `io.Discard` stdout/stderr, stdin `/dev/null`, 3 s timeout, 100 ms `WaitDelay`); available iff exit code is `0`.
     - If `len(m.Check) == 0`:
       - For `brew`, `npm`, `uv`, `bun`, `pip`, `cargo`: `_, err := exec.LookPath(m.Manager); return err == nil`.
       - For `script`, `binary`: `_, err := exec.LookPath(actionArgv[0]); return err == nil`.
  4. **Explicit `--method <mgr>`**:
     - Find method with `m.Manager == opts.Method` in `methods`. If not declared, return operational error naming `<cli>` and its declared methods (e.g. `CLI "agy" has no "npm" method for cli install (available: brew)`).
     - Check that the method defines the requested `action` (`len(actionArgv) > 0`); if empty, return operational error `fmt.Errorf("method %q for CLI %q defines no %s command", m.Manager, def.Name, opts.Action)`.
     - Check `methodAvailable(ctx, m, actionArgv)`. If unavailable, return operational error `fmt.Errorf("install method %q is not available on PATH", m.Manager)`.
     - Return resolved `Result`.
  5. **Auto-selection (no `--method`)**:
     - Collect all methods that define the requested `action`. If none define it, return operational error `fmt.Errorf("CLI %q declares no %s methods", def.Name, opts.Action)`.
     - Pick the first such method where `methodAvailable(ctx, m, actionArgv)` is true.
     - If none are available, return operational error listing the declared managers (e.g. `fmt.Errorf("no supported package manager found on PATH for %s %s (declared: %s)", def.Name, opts.Action, strings.Join(declared, ", "))`).
- **Execution (`Execute(ctx context.Context, res Result, stdout, stderr io.Writer) (Result, error)`)**:
  - Runs `exec.CommandContext(ctx, res.Argv[0], res.Argv[1:]...)` directly with **no shell** (unless a `script` method itself declares `["sh", ...]`), process-group isolated via `proc.Isolate(cmd)`, `cmd.Stdin = nil` (`/dev/null`), `cmd.Stdout = stdout`, `cmd.Stderr = stderr`.
  - Sets `exitCode := 0`; if `cmd.Run()` returns `*exec.ExitError`, sets `exitCode = proc.ExitStatus(exitErr.ProcessState)` and returns `(resWithExitCode, nil)` so the command layer can emit JSON (if `--json`) and propagate the subprocess's exit code.
  - If `cmd.Run()` returns a non-ExitError (e.g., exec failure or context cancellation), returns the error directly.
  - **Zero `net/http` or `crypto/tls`** anywhere in `internal/install`.

#### 2.2 Cobra Subcommands (`src/cmd/gig/clis.go` & `src/cmd/gig/complete.go`)

Register `clisInstallCmd()` and `clisUpgradeCmd()` under `clisCmd()` in `src/cmd/gig/clis.go`:
- `gig clis install <cli> [--method <mgr>] [--acp] [--dry-run] [--json]`
- `gig clis upgrade <cli> [--method <mgr>] [--acp] [--dry-run] [--json]`

Shared constructor `clisManageCmd(action string) *cobra.Command` (avoiding duplicated command logic):
- `Args: usageArgs(cobra.ExactArgs(1))`
- `ValidArgsFunction: firstArgCompletion(completeCLIs)`
- Flags:
  - `--method <mgr>` (string, default `""`) with flag completion offering declared managers for the named CLI (or all `clis.InstallManagers` if `<cli>` is not yet supplied).
  - `--acp` (bool, default `false`): target the CLI's separate ACP adapter instead of the CLI itself.
  - `--dry-run` (bool, default `false`): resolve and print the command without executing it.
  - `--json` (bool, default `false`): print the schema-1 JSON envelope.
- Execution flow:
  1. `defs, err := loadDefinitions()` → `def, err := defs.Lookup(args[0])`
  2. `res, err := install.Resolve(cmd.Context(), def, install.Options{Action: action, Method: method, ACP: acp, DryRun: dryRun})`
     - On error: return operational error (exit `1`, or JSON error envelope when `--json`).
  3. Print definition warnings (`printWarnings(cmd, defs.Warnings)` — omitted from stderr in `--json` mode because `writeEnvelope` carries `warnings`).
  4. If `dryRun`:
     - If `asJSON`: `return writeEnvelope(cmd, res, nil, defs.Warnings)` (JSON result has `{cli, target, binary, action, manager, argv, dry_run: true}`, `exit_code` omitted).
     - Human mode: print `render.CLIInstallDryRun(res)` (e.g. `render.QuoteArgv(res.Argv) + "\n"`).
     - Return `nil` (exit `0`).
  5. Live execution (`!dryRun`):
     - If `asJSON`: run `install.Execute(cmd.Context(), res, cmd.ErrOrStderr(), cmd.ErrOrStderr())` so subprocess output never corrupts stdout JSON; write `writeEnvelope(cmd, res, nil, defs.Warnings)` with `dry_run: false` and `exit_code: <n>`; if `*res.ExitCode != 0`, return `&exitCodeError{code: *res.ExitCode}`.
     - Human mode: run `install.Execute(cmd.Context(), res, cmd.OutOrStdout(), cmd.ErrOrStderr())`; if `*res.ExitCode != 0`, return `&exitCodeError{code: *res.ExitCode}`.
  - Note: `gig clis install|upgrade` is NOT an agent launch and MUST NOT record usage telemetry (Constitution § Usage Telemetry).

### Part 3: `gig doctor` Hints, Docs & Demo

#### 3.1 `gig doctor` Actionable Install & Upgrade Hints (`src/internal/doctor/`)

- **Missing CLI hint (`src/internal/doctor/report.go`)**:
  - Add helper `hasInstallMethods(def *clis.Definition) bool` (`def.Install != nil && len(def.Install.Methods) > 0` with at least one non-empty `m.Install`).
  - In `cliCheck` (pass `def *clis.Definition` instead of bare `def.Name`): when `len(missing) > 0`, format the base detail identically to today, and if `hasInstallMethods(def)`, append `"; run gig clis install " + def.Name`.
  - Applies to both `Warn` (no role here uses it) and `Fail` (role(s) resolve to it here). User definitions with no `install:` block remain unchanged.
- **Outdated CLI hint (`src/internal/doctor/versions.go`)**:
  - Add helper `hasUpgradeMethods(def *clis.Definition) bool` (`def.Install != nil && len(def.Install.Methods) > 0` with at least one non-empty `m.Upgrade`).
  - In `versionCheck`: when `compareVersions(installed, def.Verified) < 0` (installed version is older than `def.Verified`):
    - Status stays `OK` (preserving existing `doctor` compatibility and `TestDoctor_VersionCheckStatuses` / `fakeScript` `0.0.1` contract).
    - If `hasUpgradeMethods(def)`, detail is `fmt.Sprintf("%s (verified %s); run gig clis upgrade %s", installed, def.Verified, def.Name)`; otherwise unchanged `fmt.Sprintf("%s (verified %s)", installed, def.Verified)`.
  - When `compareVersions(installed, def.Verified) == 0`: unchanged `OK`, no upgrade hint.
  - When `compareVersions(installed, def.Verified) > 0`: unchanged `Warn` (`newer than the verified ...`), no upgrade hint.
- Update `doctorCmd().Long` in `src/cmd/gig/doctor.go` to mention install/upgrade hints.

#### 3.2 Living Spec, Site Docs, Skill Bundle & PR Evidence Demo

- **`docs/specs/cli-support.md`**:
  - Update Support Axes row 13 (`Install & Upgrade`) status from `Planned *(G3)*` to `Shipped`.
  - Update the `Install / Upgrade (G3)` column in `Planned Expansion (Axes 9–16)` replacing `planned` with `✓` and exact per-CLI notes (e.g. `✓ (brew, npm; ACP: npm)`, `✓ (brew, npm; ACP: brew, npm)`, `✓ (brew; native ACP)`, etc.).
- **`docs/site/clis.md`**:
  - Add an `## Install and upgrade` section documenting `install:` (`methods`, `acp_adapter`), `gig clis install|upgrade` flags, and a per-CLI table of verified package managers and ACP adapters.
- **`docs/site/skill.md`** + `just sync-skill`:
  - Document `gig clis install` and `gig clis upgrade` (`--method`, `--acp`, `--dry-run`, `--json`) and `gig doctor` install/upgrade hints, then run `just sync-skill` so `src/cmd/gig/skill.md` stays byte-identical (enforced by test).
- **Demo (`docs/demos/clis-install.demo`)**:
  - Committed transcript demo using an isolated temporary `HOME` and fake `brew`/`npm` binaries on a temporary `PATH` showing:
    - `gig clis show claude` (showing `install:` block)
    - `gig clis install claude --dry-run` and `--json`
    - `gig clis install claude --method npm --dry-run`
    - `gig clis install claude --acp --dry-run --json`
    - `gig clis install agy --acp` (exits 1: native ACP)
    - `gig clis install codex` & `gig clis upgrade codex --json` (invoking fake `brew`)
    - `gig doctor` showing missing CLI install hint and outdated CLI upgrade hint
  - Run `just demo clis-install --before` for PR evidence.

## Affected Memory

- `resolution/agent-cli-definitions`: (modify) Document the `install:` definition key (`methods`, `acp_adapter`), closed 8-manager vocabulary, validation rules, replace-whole `extends` semantics, and verified shipped install/upgrade methods for all 7 CLIs and 3 ACP adapters.
- `cli/commands`: (modify) Document `gig clis install` and `gig clis upgrade` (`--method`, `--acp`, `--dry-run`, `--json`), manager auto-selection, direct subprocess execution, exit codes, completion, and `gig doctor` install/upgrade hints.
- `cli/json-envelope`: (modify) Document `install` on `gig clis show --json` and `gig clis --json --full` (absent from compact `gig clis --json`), and the schema-1 JSON result envelope for `gig clis install|upgrade --json`.

## Impact

- `src/internal/clis/definition.go`, `src/internal/clis/raw.go`, `src/internal/clis/flatten.go`: `Install`, `InstallMethod`, `ACPAdapterInstall` types, closed `InstallManagers` vocabulary, strict validation, deep-clone replace-whole `extends`, `Full` & `YAMLView` fields.
- `src/internal/clis/shipped/{agy,claude,codex,copilot,kimi,opencode,pi}.yaml`: Verified `install:` blocks for all 7 CLIs and 3 ACP adapters (`claude-agent-acp`, `codex-acp`, `pi-acp`).
- `src/internal/install/` (new package): `Resolve` and `Execute` with PATH/check probes, no-shell execution, process-group isolation via `internal/proc`, and zero `net/http` / `crypto/tls`.
- `src/cmd/gig/clis.go`, `src/cmd/gig/complete.go`, `src/internal/render/render.go`: `gig clis install` and `gig clis upgrade` subcommands, `--method` completion, and dry-run rendering.
- `src/internal/doctor/report.go`, `src/internal/doctor/versions.go`, `src/cmd/gig/doctor.go`: Actionable `gig clis install <cli>` and `gig clis upgrade <cli>` hints on missing/outdated rows.
- Tests (TDD-first per part): `src/internal/clis/install_test.go`, `src/internal/install/install_test.go`, `src/cmd/gig/clis_install_test.go`, updates to `src/cmd/gig/clis_test.go` and `src/cmd/gig/doctor_test.go`; existing binary-link test (`src/cmd/gig/telemetry_test.go`), help-dump test, and skill-sync test continue passing.
- Docs & Demo: `docs/specs/cli-support.md`, `docs/site/clis.md`, `docs/site/skill.md`, `src/cmd/gig/skill.md`, `docs/demos/clis-install.demo`, `docs/memory/`.

## Open Questions

None — all design decisions are bound by `fab/plans/sahil/26-12-19-gig-cli-facts-v2.md` and verified against the 7 installed CLIs, Homebrew, and npm.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Verified install/upgrade methods for all 7 shipped CLIs and 3 ACP adapters (`claude-agent-acp`, `codex-acp`, `pi-acp`), preferring `brew` before `npm` where both exist | Verified live via `brew info`, `brew search`, and `npm view` on 2026-12-19 against all 7 installed CLIs; matches plan § Decisions and § G3 | S:95 R:90 A:95 D:95 |
| 2 | Certain | Direct `os/exec` argv execution with no shell and zero `net/http` or `crypto/tls` imports | Bound by plan § Decisions, Rule 4, and the existing binary link-check test in `src/cmd/gig/telemetry_test.go` | S:100 R:90 A:100 D:100 |
| 3 | Certain | Closed 8-manager vocabulary (`brew`, `npm`, `uv`, `bun`, `pip`, `cargo`, `script`, `binary`), strict YAML decode, no `{…}` placeholders, replace-whole `extends`, surfaced on `clis show` and `clis --json --full` only | Explicitly specified in plan § Reference G3; matches existing `meta`/`home`/`auth`/`approval` conventions | S:95 R:90 A:95 D:95 |
| 4 | Certain | Place resolution and execution logic in `src/internal/install/` with thin Cobra constructors in `src/cmd/gig/clis.go` | Mandated by Constitution VIII (Thin Commands, Tested Through the Binary) and matches `internal/auth`, `internal/events`, `internal/update` | S:90 R:90 A:95 D:95 |
| 5 | Confident | Default availability probe when `check` is omitted uses `exec.LookPath(manager)` for standard package managers (`brew`, `npm`, `uv`, `bun`, `pip`, `cargo`) and `exec.LookPath(argv[0])` for `script`/`binary` | Plan specifies default `[manager]` on PATH; `script`/`binary` are category names rather than binaries, so probing `argv[0]` makes them usable without forcing a redundant `check` field | S:70 R:80 A:80 D:75 |
| 6 | Confident | Live `gig clis install` / `upgrade --json` sends subprocess stdout and stderr to `cmd.ErrOrStderr()`, writes the schema-1 JSON result with `exit_code`, and exits with the subprocess exit code | Satisfies Constitution II (pure JSON on stdout, diagnostics on stderr) and G3 Brief ("runs fake brew/npm binary and returns its exit code"), mirroring `doctor --json` and `update` | S:75 R:80 A:85 D:75 |
| 7 | Confident | `gig doctor` appends `; run gig clis install <cli>` on missing `cli:<name>` rows (warn or fail) and `; run gig clis upgrade <cli>` on older `version:<name>` rows (`installed < verified`, status remains `ok`) when matching methods exist | Matches `auth:<cli>` hint style (`; run <cmd>`) and preserves `TestDoctor_VersionCheckStatuses` and `fakeScript`'s `0.0.1` contract | S:75 R:80 A:85 D:75 |
| 8 | Confident | Reject duplicate `manager` entries within the same `methods` list, and require at least one of `install` or `upgrade` per method | Keeps `--method <mgr>` unambiguous while allowing user-supplied install-only or upgrade-only methods | S:65 R:85 A:80 D:75 |

8 assumptions (4 certain, 4 confident, 0 tentative, 0 unresolved).
