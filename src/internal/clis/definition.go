// Package clis loads and validates agent CLI definitions: one YAML file per
// CLI, shipped inside the binary or supplied by the user.
package clis

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/sahil87/gig/internal/roles"
)

// Source says where a definition came from.
const (
	SourceShipped = "shipped"
	SourceUser    = "user"
)

// Prompt delivery modes (the `prompt` key).
const (
	PromptStdin    = "stdin"
	PromptArgument = "argument"
	PromptFlagPref = "flag:"
)

// RoleEntry is a CLI's default model and effort for one role. Empty means the
// CLI's own default applies.
type RoleEntry struct {
	Model  string `yaml:"model,omitempty" json:"model,omitempty"`
	Effort string `yaml:"effort,omitempty" json:"effort,omitempty"`
}

// Closed approval-mode vocabulary.
const (
	ApprovalBypass = "bypass"
	ApprovalAsk    = "ask"
	ApprovalPlan   = "plan"
)

// ApprovalModes lists the closed vocabulary in canonical display order.
var ApprovalModes = []string{ApprovalBypass, ApprovalAsk, ApprovalPlan}

// Approval describes how an agent CLI configures permission/approval modes.
type Approval struct {
	Default string              `yaml:"default,omitempty" json:"default,omitempty"`
	Modes   map[string][]string `yaml:"modes" json:"modes"`
}

// Can describes what a CLI supports. Resume, Fork, Export, Import, Approval
// and ACP are derived from chat.*, approval.* and acp.* rather than written
// by a definition.
type Can struct {
	Run      bool     `yaml:"run" json:"run"`
	Effort   []string `yaml:"effort,omitempty" json:"effort,omitempty"`
	Approval []string `yaml:"approval,omitempty" json:"approval,omitempty"`
	Resume   bool     `yaml:"resume" json:"resume"`
	Fork     bool     `yaml:"fork" json:"fork"`
	Export   bool     `yaml:"export" json:"export"`
	Import   bool     `yaml:"import" json:"import"`
	ACP      bool     `yaml:"acp" json:"acp"`
	Native   bool     `yaml:"native" json:"native"`
}

// ChatLocate says how a CLI's chats are located: a built-in reader, or the
// CLI's own export command with {id} substituted.
type ChatLocate struct {
	Reader string   `yaml:"reader,omitempty" json:"reader,omitempty"`
	Export []string `yaml:"export,omitempty" json:"export,omitempty"`
}

// ChatReader names one built-in reader (used by chat.live).
type ChatReader struct {
	Reader string `yaml:"reader" json:"reader"`
}

// Chat is a CLI's chat facts: the id grammar and how to locate, list, export,
// import, resume and fork a chat.
type Chat struct {
	ID     string      `yaml:"id,omitempty" json:"id,omitempty"`
	Locate *ChatLocate `yaml:"locate,omitempty" json:"locate,omitempty"`
	Live   *ChatReader `yaml:"live,omitempty" json:"live,omitempty"`
	Export *ChatReader `yaml:"export,omitempty" json:"export,omitempty"`
	Import *ChatReader `yaml:"import,omitempty" json:"import,omitempty"`
	Resume []string    `yaml:"resume,omitempty" json:"resume,omitempty"`
	Fork   []string    `yaml:"fork,omitempty" json:"fork,omitempty"`
}

// Built-in local non-secret quota readers.
const QuotaReaderCodex = "codex"

// QuotaReaders lists the closed built-in quota reader vocabulary.
var QuotaReaders = []string{QuotaReaderCodex}

// Quota says how a CLI's local non-secret quota is read: by a built-in reader
// (Reader) or by running a local command (Argv). Exactly one is set.
type Quota struct {
	Reader string   `yaml:"reader,omitempty" json:"reader,omitempty"`
	Argv   []string `yaml:"argv,omitempty" json:"argv,omitempty"`
}

// Discover says how a CLI's models are discovered: by one of the built-in
// readers (Reader) or by running a command (Argv). Exactly one is set.
type Discover struct {
	Reader string   `yaml:"reader,omitempty" json:"reader,omitempty"`
	Argv   []string `yaml:"argv,omitempty" json:"argv,omitempty"`
}

// Configured reports whether d specifies a discovery reader or command.
func (d *Discover) Configured() bool {
	return d != nil && (d.Reader != "" || d.Argv != nil)
}

// Process describes the executable a CLI runs as. Comm and Version carry
// their defaults ([binary] and [binary, --version]) once flattened.
type Process struct {
	Binary  string   `yaml:"binary" json:"binary"`
	Comm    []string `yaml:"comm,omitempty" json:"comm,omitempty"`
	Host    string   `yaml:"host,omitempty" json:"host,omitempty"`
	Version []string `yaml:"version,omitempty" json:"version,omitempty"`
}

// Skills says where a CLI loads skills from. Dirs are user-scope entries in
// the grammar ~, ~/…, /… or ${NAME:-<default>}…; Project entries are relative
// to a repository root. Both are expanded at call time (see SkillDirsFor).
type Skills struct {
	Dirs    []string `yaml:"dirs,omitempty" json:"dirs,omitempty"`
	Project []string `yaml:"project,omitempty" json:"project,omitempty"`
}

// Meta holds display metadata for UIs and setup tools.
type Meta struct {
	DisplayName string `yaml:"display_name,omitempty" json:"display_name,omitempty"`
	Homepage    string `yaml:"homepage,omitempty" json:"homepage,omitempty"`
	Icon        string `yaml:"icon,omitempty" json:"icon,omitempty"`
}

// Home describes a CLI's canonical configuration directory: an optional env
// var override (bare variable name) and a required default (~, ~/… or /…).
type Home struct {
	Env     string `yaml:"env,omitempty" json:"env,omitempty"`
	Default string `yaml:"default" json:"default"`
}

// Instructions describes where a CLI loads user and project instruction files
// (such as CLAUDE.md, AGENTS.md, or GEMINI.md).
type Instructions struct {
	User    []string `yaml:"user,omitempty" json:"user,omitempty"`
	Project []string `yaml:"project,omitempty" json:"project,omitempty"`
}

// Commands describes where a CLI loads custom slash-command or workflow files.
type Commands struct {
	Dirs    []string `yaml:"dirs,omitempty" json:"dirs,omitempty"`
	Project []string `yaml:"project,omitempty" json:"project,omitempty"`
}

// AuthCheck says how to verify whether a CLI has credentials configured
// without reading secrets: non-empty env vars, regular non-empty files (os.Stat
// only), or an exit-code-only command probe.
type AuthCheck struct {
	Files []string `yaml:"files,omitempty" json:"files,omitempty"`
	Env   []string `yaml:"env,omitempty" json:"env,omitempty"`
	Argv  []string `yaml:"argv,omitempty" json:"argv,omitempty"`
	// Inconclusive marks probes that cannot see every login (one kept in the
	// system credential store), so a miss is unknown, not unauthenticated.
	Inconclusive bool `yaml:"inconclusive,omitempty" json:"inconclusive,omitempty"`
}

// Auth describes non-secret authentication readiness checks and login command.
type Auth struct {
	Check *AuthCheck `yaml:"check,omitempty" json:"check,omitempty"`
	Login []string   `yaml:"login,omitempty" json:"login,omitempty"`
}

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

// The moment vocabulary: the points in an agent's turn a CLI can run a command
// at. This is the closed list; an unknown moment key is a validation error.
const (
	MomentSessionStart  = "session_start"
	MomentTurnStart     = "turn_start"
	MomentToolStart     = "tool_start"
	MomentToolEnd       = "tool_end"
	MomentWaiting       = "waiting"
	MomentIdle          = "idle"
	MomentSessionEnd    = "session_end"
	MomentCompact       = "compact"
	MomentSubagentStart = "subagent_start"
	MomentSubagentEnd   = "subagent_end"
)

// Moments lists the vocabulary in display order (the order `gig events` prints).
var Moments = []string{
	MomentSessionStart, MomentTurnStart, MomentToolStart, MomentToolEnd,
	MomentWaiting, MomentIdle, MomentSessionEnd,
	MomentCompact, MomentSubagentStart, MomentSubagentEnd,
}

// EventHook maps one native CLI event (with an optional matcher) to a moment.
type EventHook struct {
	Event   string `yaml:"event" json:"event"`
	Matcher string `yaml:"matcher,omitempty" json:"matcher,omitempty"`
}

// EventPayload describes the CLI's hook stdin. Every field is optional.
type EventPayload struct {
	ChatField      string   `yaml:"chat_field,omitempty" json:"chat_field,omitempty"`
	MidTurnSources []string `yaml:"mid_turn_sources,omitempty" json:"mid_turn_sources,omitempty"`
	IdleField      string   `yaml:"idle_field,omitempty" json:"idle_field,omitempty"`
}

// EventInstaller names the built-in installer that writes a CLI's config.
type EventInstaller struct {
	Reader string `yaml:"reader" json:"reader"`
}

// EventConfigFlag describes a boolean key in a TOML config file that must be
// enabled for the CLI's hooks to fire (e.g., Codex's features.codex_hooks = true).
type EventConfigFlag struct {
	Path    string `yaml:"path" json:"path"`
	Section string `yaml:"section" json:"section"`
	Key     string `yaml:"key" json:"key"`
}

// Events is a CLI's lifecycle-event facts: how to write its hook config, where,
// which native events mean which moments, and what its hook payload carries.
type Events struct {
	Installer  *EventInstaller        `yaml:"installer" json:"installer"`
	Path       string                 `yaml:"path" json:"path"`
	DisableEnv string                 `yaml:"disable_env,omitempty" json:"disable_env,omitempty"`
	ConfigFlag *EventConfigFlag       `yaml:"config_flag,omitempty" json:"config_flag,omitempty"`
	Moments    map[string][]EventHook `yaml:"moments" json:"moments"`
	Payload    *EventPayload          `yaml:"payload,omitempty" json:"payload,omitempty"`
	Reply      string                 `yaml:"reply,omitempty" json:"reply,omitempty"`
	Note       string                 `yaml:"note,omitempty" json:"note,omitempty"`
}

// Wall is a notice that blocks input although the composer still draws.
type Wall struct {
	Kind string `yaml:"kind" json:"kind"`
	Text string `yaml:"text" json:"text"`
}

// ScreenLayout describes one composer input geometry a CLI draws.
type ScreenLayout struct {
	Frame              string `yaml:"frame" json:"frame"`
	Glyph              string `yaml:"glyph,omitempty" json:"glyph,omitempty"`
	Indent             int    `yaml:"indent,omitempty" json:"indent,omitempty"`
	WrapMargin         int    `yaml:"wrap_margin,omitempty" json:"wrap_margin,omitempty"`
	TopMarker          string `yaml:"top_marker,omitempty" json:"top_marker,omitempty"`
	BottomMarker       string `yaml:"bottom_marker,omitempty" json:"bottom_marker,omitempty"`
	StatusTop          bool   `yaml:"status_top,omitempty" json:"status_top,omitempty"`
	ScrollBorders      bool   `yaml:"scroll_borders,omitempty" json:"scroll_borders,omitempty"`
	DimBorderKeepsText bool   `yaml:"dim_border_keeps_text,omitempty" json:"dim_border_keeps_text,omitempty"`
	PlaceholderRGB     []int  `yaml:"placeholder_rgb,omitempty" json:"placeholder_rgb,omitempty"`
}

// Screen describes what a CLI's screen looks like. PasteChips and ImageChips
// are RE2 patterns matched against a capture with all whitespace removed.
type Screen struct {
	Composer   []string       `yaml:"composer,omitempty" json:"composer,omitempty"`
	Layouts    []ScreenLayout `yaml:"layouts,omitempty" json:"layouts,omitempty"`
	Dialogs    []string       `yaml:"dialogs,omitempty" json:"dialogs,omitempty"`
	Walls      []Wall         `yaml:"walls,omitempty" json:"walls,omitempty"`
	PasteChips []string       `yaml:"paste_chips,omitempty" json:"paste_chips,omitempty"`
	ImageChips []string       `yaml:"image_chips,omitempty" json:"image_chips,omitempty"`
	Popups     []string       `yaml:"popups,omitempty" json:"popups,omitempty"`
}

// Definition is one agent CLI definition after `extends` has been flattened.
type Definition struct {
	Name         string
	Source       string
	Path         string // user definitions only
	Description  string
	Extends      string
	Meta         *Meta         // nil when the definition carries no display metadata
	Home         *Home         // nil when the definition declares no canonical config home
	Instructions *Instructions // nil when the definition declares no instruction paths
	Commands     *Commands     // nil when the definition declares no custom command dirs
	Start        []string
	Run          []string // empty when the CLI has no headless form
	Approval     *Approval
	Prompt       string
	Roles        map[string]RoleEntry
	Can          Can
	Env          map[string]string // $NAME references or boolean toggles ("0", "1", "true", "false")
	SkillPrefix  string
	Discover     *Discover // nil when the CLI has no model discovery
	Process      *Process  // nil when the definition carries no process facts
	Skills       *Skills   // nil when the definition says nothing about skills
	Screen       *Screen   // nil when the definition has no screen patterns
	Chat         *Chat     // nil when the definition carries no chat facts
	Events       *Events   // nil when the definition carries no lifecycle events
	MCP          *MCP      // nil when the definition carries no MCP config facts
	ACP          *ACP      // nil when the definition carries no ACP stdio facts
	Auth         *Auth     // nil when the definition carries no auth facts
	Install      *Install  // nil when the definition declares no install/upgrade methods
	Quota        *Quota    // nil when the definition declares no local non-secret quota source
	StartPrompt  string    // "", "argument" or "flag:<name>"
	Verified     string    // the CLI version these facts were last checked against

	chatIDRe *regexp.Regexp // compiled chat.id, anchored; nil without a chat
}

// ChatIDMatches reports whether id satisfies the definition's chat.id grammar.
// The hard code floor is applied separately, in front of every path or argv.
func (d *Definition) ChatIDMatches(id string) bool {
	return d.chatIDRe != nil && d.chatIDRe.MatchString(id)
}

// DefaultApproval returns the definition's normalized default approval mode,
// or "" when the CLI declares no approval modes.
func (d *Definition) DefaultApproval() string {
	if d.Approval == nil {
		return ""
	}
	if d.Approval.Default != "" {
		return d.Approval.Default
	}
	return ApprovalBypass
}

// ApprovalArgs returns the CLI flags for mode, or an error if the CLI declares
// no approval modes or does not support mode.
func (d *Definition) ApprovalArgs(mode string) ([]string, error) {
	if d.Approval == nil {
		return nil, fmt.Errorf("CLI %q does not declare approval modes", d.Name)
	}
	args, ok := d.Approval.Modes[mode]
	if !ok {
		return nil, fmt.Errorf("CLI %q does not support approval mode %q (supported: %s)", d.Name, mode, strings.Join(d.Can.Approval, ", "))
	}
	return args, nil
}

// RoleEntry returns the role's entry, or its parent's when the role has no entry.
func (d *Definition) RoleEntry(role string) RoleEntry {
	if entry, ok := d.Roles[role]; ok {
		return entry
	}
	if parent := roles.Parent(role); parent != "" {
		return d.Roles[parent]
	}
	return RoleEntry{}
}

// Summary is the one-line view `gig clis` lists: enough to pick a CLI.
type Summary struct {
	Name        string `json:"name"`
	Source      string `json:"source"`
	Path        string `json:"path,omitempty"`
	Description string `json:"description"`
	Extends     string `json:"extends,omitempty"`
	Can         Can    `json:"can"`
	Installed   bool   `json:"installed"`
}

// Summary returns the list view of d.
func (d *Definition) Summary() Summary {
	return Summary{Name: d.Name, Source: d.Source, Path: d.Path, Description: d.Description, Extends: d.Extends, Can: d.Can}
}

// Full is the `gig clis show` view: the flattened definition with its
// placeholders left unsubstituted.
type Full struct {
	Name         string               `json:"name"`
	Source       string               `json:"source"`
	Path         string               `json:"path,omitempty"`
	Description  string               `json:"description"`
	Extends      string               `json:"extends,omitempty"`
	Meta         *Meta                `json:"meta,omitempty"`
	Home         *Home                `json:"home,omitempty"`
	Instructions *Instructions        `json:"instructions,omitempty"`
	Commands     *Commands            `json:"commands,omitempty"`
	Start        []string             `json:"start"`
	Run          []string             `json:"run,omitempty"`
	Approval     *Approval            `json:"approval,omitempty"`
	Prompt       string               `json:"prompt"`
	Roles        map[string]RoleEntry `json:"roles"`
	Can          Can                  `json:"can"`
	Env          map[string]string    `json:"env"`
	SkillPrefix  string               `json:"skill_prefix"`
	Discover     *Discover            `json:"discover,omitempty"`
	Process      *Process             `json:"process,omitempty"`
	Skills       *Skills              `json:"skills,omitempty"`
	Screen       *Screen              `json:"screen,omitempty"`
	Chat         *Chat                `json:"chat,omitempty"`
	Events       *Events              `json:"events,omitempty"`
	MCP          *MCP                 `json:"mcp,omitempty"`
	ACP          *ACP                 `json:"acp,omitempty"`
	Auth         *Auth                `json:"auth,omitempty"`
	Install      *Install             `json:"install,omitempty"`
	Quota        *Quota               `json:"quota,omitempty"`
	StartPrompt  string               `json:"start_prompt,omitempty"`
	Verified     string               `json:"verified,omitempty"`
	Installed    bool                 `json:"installed"`
}

// Full returns the show view of d.
func (d *Definition) Full() Full {
	return Full{
		Name: d.Name, Source: d.Source, Path: d.Path, Description: d.Description,
		Extends: d.Extends, Meta: d.Meta, Home: d.Home,
		Instructions: d.Instructions, Commands: d.Commands,
		Start: d.Start, Run: d.Run, Approval: d.Approval, Prompt: d.Prompt,
		Roles: d.Roles, Can: d.Can, Env: d.Env, SkillPrefix: d.SkillPrefix,
		Discover: d.Discover, Process: d.Process, Skills: d.Skills, Screen: d.Screen,
		Chat: d.Chat, Events: d.Events, MCP: d.MCP, ACP: d.ACP, Auth: d.Auth, Install: d.Install, Quota: d.Quota, StartPrompt: d.StartPrompt, Verified: d.Verified,
	}
}

// YAMLView is the flattened definition as the human `clis show` prints it
// (the name and source go in a comment line above it).
type YAMLView struct {
	Description  string               `yaml:"description"`
	Extends      string               `yaml:"extends,omitempty"`
	Meta         *Meta                `yaml:"meta,omitempty"`
	Home         *Home                `yaml:"home,omitempty"`
	Instructions *Instructions        `yaml:"instructions,omitempty"`
	Commands     *Commands            `yaml:"commands,omitempty"`
	Start        []string             `yaml:"start"`
	Run          []string             `yaml:"run,omitempty"`
	Approval     *Approval            `yaml:"approval,omitempty"`
	Prompt       string               `yaml:"prompt"`
	Roles        map[string]RoleEntry `yaml:"roles,omitempty"`
	Can          Can                  `yaml:"can"`
	Env          map[string]string    `yaml:"env,omitempty"`
	SkillPrefix  string               `yaml:"skill_prefix"`
	Discover     *Discover            `yaml:"discover,omitempty"`
	Process      *Process             `yaml:"process,omitempty"`
	Skills       *Skills              `yaml:"skills,omitempty"`
	Screen       *Screen              `yaml:"screen,omitempty"`
	Chat         *Chat                `yaml:"chat,omitempty"`
	Events       *Events              `yaml:"events,omitempty"`
	MCP          *MCP                 `yaml:"mcp,omitempty"`
	ACP          *ACP                 `yaml:"acp,omitempty"`
	Auth         *Auth                `yaml:"auth,omitempty"`
	Install      *Install             `yaml:"install,omitempty"`
	Quota        *Quota               `yaml:"quota,omitempty"`
	StartPrompt  string               `yaml:"start_prompt,omitempty"`
	Verified     string               `yaml:"verified,omitempty"`
}

// YAMLView returns the printable form of d.
func (d *Definition) YAMLView() YAMLView {
	return YAMLView{
		Description: d.Description, Extends: d.Extends,
		Meta: d.Meta, Home: d.Home, Instructions: d.Instructions, Commands: d.Commands,
		Start: d.Start, Run: d.Run, Approval: d.Approval,
		Prompt: d.Prompt, Roles: d.Roles, Can: d.Can, Env: d.Env,
		SkillPrefix: d.SkillPrefix, Discover: d.Discover, Process: d.Process,
		Skills: d.Skills, Screen: d.Screen, Chat: d.Chat, Events: d.Events, MCP: d.MCP, ACP: d.ACP, Auth: d.Auth,
		Install: d.Install, Quota: d.Quota, StartPrompt: d.StartPrompt, Verified: d.Verified,
	}
}
