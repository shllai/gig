// Package resolve answers "which CLI, model and effort plays this role here?".
//
// A lookup picks one preset (select.go), flattens it, and reads the role's CLI,
// model and effort from it, then from the CLI's own definition.
package resolve

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/envelope"
	"github.com/sahil87/gig/internal/hooks"
	"github.com/sahil87/gig/internal/presets"
	"github.com/sahil87/gig/internal/roles"
)

// Layer names, in the order they take precedence.
const (
	LayerFlag   = "flag"
	LayerHook   = "hook"
	LayerConfig = "config"
	LayerRepo   = "repo"
	LayerPreset = "preset"
	LayerCLI    = "cli"
	layerNone   = ""
)

// Field keys used in a source layer's `set`.
const (
	FieldCLI      = "cli"
	FieldModel    = "model"
	FieldEffort   = "effort"
	FieldApproval = "approval"
	FieldPreset   = "preset"
)

const (
	noEffortWarningFormat       = "CLI %q takes no effort; --effort ignored"
	unlistedEffortWarningFormat = "CLI %q does not list effort %q (lists: %s); passing it through"
)

// Flags are the one-launch overrides. Empty means not given.
type Flags struct{ CLI, Model, Effort, Approval, Preset string }

// Command is the substituted argv for starting and running the agent.
type Command struct {
	Start  []string `json:"start"`
	Run    []string `json:"run,omitempty"` // absent when the CLI has no headless form
	ACP    []string `json:"acp,omitempty"` // absent when can.acp is false
	Prompt string   `json:"prompt"`
}

// Origin records which layer supplied each field, for the human display. Preset
// is where the selected preset was named (an Origin* constant); PresetPath is
// the gig.yaml that named it when that is the repo, and PresetHook and
// PresetDetail are the hook and its source text when that is a hook.
type Origin struct{ CLI, Model, Effort, Approval, Preset, PresetPath, PresetHook, PresetDetail string }

// Decision is the `result` of `gig who`.
type Decision struct {
	Role        string            `json:"role"`
	Registered  bool              `json:"registered"`
	Preset      string            `json:"preset"`
	CLI         string            `json:"cli"`
	Model       string            `json:"model"`
	Effort      string            `json:"effort"`
	Approval    string            `json:"approval,omitempty"`
	Command     Command           `json:"command"`
	Env         map[string]string `json:"env"`
	Can         clis.Can          `json:"can"`
	SkillPrefix string            `json:"skill_prefix"`
	Chat        string            `json:"chat,omitempty"`
	StartPrompt string            `json:"start_prompt,omitempty"`

	ACPEnv  map[string]string `json:"-"`
	ACPAuth map[string]string `json:"-"`
	Login   []string          `json:"-"`
	Origin  Origin            `json:"-"`
}

// Source is one layer that took part in the decision. Layers are listed in
// precedence order and a shadowed value stays visible.
type Source struct {
	Layer  string            `json:"layer"`
	Name   string            `json:"name,omitempty"`
	Path   string            `json:"path,omitempty"`
	Detail string            `json:"detail,omitempty"`
	Set    map[string]string `json:"set"`
}

// RosterEntry is a role's decision and its own sources in the roster result.
type RosterEntry struct {
	Decision
	Sources []Source `json:"sources"`
}

// Outcome is a Decision with the evidence behind it. If Resolve finds a
// preset but fails the CLI lookup, it returns the preset decision and hook
// evidence alongside the error.
type Outcome struct {
	Decision Decision
	Sources  []Source
	Warnings []string // without the "warning:" prefix
	Hooks    []hooks.Record
}

// RoleOutcome is one attempt to resolve a role in the roster.
type RoleOutcome struct {
	Name    string
	Outcome *Outcome
	Err     error
}

// HookRunner asks the registered context hooks which preset applies. usable
// says whether a preset name is defined and usable. The real runner starts
// processes; resolve itself starts none.
type HookRunner interface {
	Run(role, cwd string, usable func(preset string) bool) hooks.Outcome
}

// Deps are the lookups Resolve needs beyond the definitions and presets. The
// zero value knows only the shipped roles and runs no hooks.
type Deps struct {
	Known func(role string) bool // whether a role is shipped or registered
	Hooks HookRunner
}

func (d Deps) known(role string) bool {
	if d.Known != nil {
		return d.Known(role)
	}
	return roles.IsShipped(role)
}

// runHooks runs the hook stage; --preset skips it, so no hook is started.
func (d Deps) runHooks(flags Flags, role, cwd string, ps *presets.Set) hooks.Outcome {
	if flags.Preset != "" || d.Hooks == nil {
		return hooks.Outcome{}
	}
	return d.Hooks.Run(role, cwd, func(name string) bool { _, ok := ps.Lookup(name); return ok })
}

// Resolve implements resolution steps 1 to 6. cwd supplies {dir}.
func Resolve(role string, flags Flags, defs *clis.Set, ps *presets.Set, cwd string, deps Deps) (*Outcome, error) {
	if flags.Approval != "" && !slices.Contains(clis.ApprovalModes, flags.Approval) {
		return nil, envelope.Usage("unknown approval mode %q (allowed: %s)", flags.Approval, strings.Join(clis.ApprovalModes, ", "))
	}
	var warnings []string
	registered := deps.known(role)
	if !registered {
		warnings = append(warnings, fmt.Sprintf("role %q is not registered; resolving it as a worker", role))
	}
	hook := deps.runHooks(flags, role, cwd, ps)
	sel, selWarnings, err := selectPreset(flags.Preset, ps, hook)
	if err != nil {
		return nil, err
	}
	warnings = append(warnings, selWarnings...)

	presetCLI := sel.flat.CLIFor(role)
	unflaggedCLI, cliLayer := presetCLI, LayerPreset
	if unflaggedCLI == "" {
		unflaggedCLI, cliLayer = presets.DefaultCLI, layerNone
	}
	cliName := unflaggedCLI
	if flags.CLI != "" {
		cliName, cliLayer = flags.CLI, LayerFlag
	}
	origin := Origin{Preset: sel.origin, PresetPath: sel.path, PresetHook: sel.hook, PresetDetail: sel.detail}
	out := &Outcome{
		Decision: Decision{Role: role, Registered: registered, Preset: sel.name, Origin: origin},
		Warnings: warnings,
		Hooks:    hook.Records,
	}
	def, err := defs.Lookup(cliName)
	if err != nil {
		return out, err
	}

	entry := def.RoleEntry(role)
	// The role's preset model and effort apply when the CLI matches the
	// unflagged choice, including when that choice came from the default.
	replaced := cliName != unflaggedCLI
	own := sel.flat.Roles[role]
	model, modelLayer := choose(flags.Model, unlessReplaced(replaced, own.Model), entry.Model)
	effort, effortLayer := choose(flags.Effort, unlessReplaced(replaced, own.Effort), entry.Effort)

	warning, ignoreEffort := effortFlagWarning(def, flags.Effort)
	if warning != "" {
		warnings = append(warnings, warning)
	}
	if ignoreEffort {
		effort, effortLayer = "", layerNone
	}

	var approval, approvalLayer string
	var approvalArgs []string
	if flags.Approval != "" {
		args, err := def.ApprovalArgs(flags.Approval)
		if err != nil {
			return out, err
		}
		approval, approvalLayer, approvalArgs = flags.Approval, LayerFlag, args
	} else if def.Approval != nil {
		approval = def.DefaultApproval()
		approvalLayer = LayerCLI
		approvalArgs = def.Approval.Modes[approval]
	}

	vars := clis.Vars{Model: model, Effort: effort, Dir: filepath.Base(cwd), Role: role, Approval: approvalArgs}
	d := &out.Decision
	d.CLI, d.Model, d.Effort, d.Approval = cliName, model, effort, approval
	d.Origin.CLI, d.Origin.Model, d.Origin.Effort, d.Origin.Approval = cliLayer, modelLayer, effortLayer, approvalLayer
	d.Command = Command{Start: clis.Substitute(def.Start, vars), Prompt: def.Prompt}
	d.Env, d.Can, d.SkillPrefix = copyEnv(def.Env), def.Can, def.SkillPrefix
	d.StartPrompt = def.StartPrompt
	if len(def.Run) > 0 {
		d.Command.Run = clis.Substitute(def.Run, vars)
	}
	if def.Can.ACP && def.ACP != nil {
		d.Command.ACP = slices.Clone(def.ACP.Argv)
		if len(def.ACP.Env) > 0 {
			d.ACPEnv = copyEnv(def.ACP.Env)
		}
		d.ACPAuth = def.ACP.Auth
		if def.Auth != nil {
			d.Login = def.Auth.Login
		}
	}
	out.Sources = sources(flags, ps, sel, hook, presetPick{presetCLI, own}, cliName, entry, def.DefaultApproval())
	out.Warnings = warnings
	return out, nil
}

// effortFlagWarning checks the override against the definition alone.
func effortFlagWarning(def *clis.Definition, effort string) (warning string, ignored bool) {
	if effort == "" {
		return "", false
	}
	takesEffort := clis.HasPlaceholder(def.Start, clis.PlaceholderEffort) || clis.HasPlaceholder(def.Run, clis.PlaceholderEffort)
	if !takesEffort {
		return fmt.Sprintf(noEffortWarningFormat, def.Name), true
	}
	if len(def.Can.Effort) > 0 && !slices.Contains(def.Can.Effort, effort) {
		return fmt.Sprintf(unlistedEffortWarningFormat,
			def.Name, effort, strings.Join(def.Can.Effort, ", ")), false
	}
	return "", false
}

// unlessReplaced hides a preset value when --cli replaced the preset's CLI.
func unlessReplaced(replaced bool, value string) string {
	if replaced {
		return ""
	}
	return value
}

// choose returns the first non-empty value and the layer that supplied it.
func choose(flag, preset, cli string) (string, string) {
	switch {
	case flag != "":
		return flag, LayerFlag
	case preset != "":
		return preset, LayerPreset
	case cli != "":
		return cli, LayerCLI
	}
	return "", layerNone
}

// presetPick is what the selected preset supplies for the role being resolved.
type presetPick struct {
	cli string
	own presets.RolePick // roles.<role> of the flattened preset
}

func sources(flags Flags, ps *presets.Set, sel selection, hook hooks.Outcome, pick presetPick, cliName string, entry clis.RoleEntry, defaultApproval string) []Source {
	return []Source{
		{Layer: LayerFlag, Set: nonEmpty(map[string]string{
			FieldPreset: flags.Preset, FieldCLI: flags.CLI, FieldModel: flags.Model, FieldEffort: flags.Effort, FieldApproval: flags.Approval})},
		hookSource(hook),
		{Layer: LayerConfig, Set: nonEmpty(map[string]string{FieldPreset: ps.Machine.Preset})},
		{Layer: LayerRepo, Path: ps.Repo.Path, Set: nonEmpty(map[string]string{FieldPreset: ps.Repo.Preset})},
		{Layer: LayerPreset, Name: sel.name, Set: nonEmpty(map[string]string{
			FieldCLI: pick.cli, FieldModel: pick.own.Model, FieldEffort: pick.own.Effort})},
		{Layer: LayerCLI, Name: cliName, Set: nonEmpty(map[string]string{FieldModel: entry.Model, FieldEffort: entry.Effort, FieldApproval: defaultApproval})},
	}
}

// hookSource is the hook layer: the hook whose answer won or, when none did,
// the first hook that named an undefined preset. It is empty when no hook
// answered, and always present.
func hookSource(hook hooks.Outcome) Source {
	answer := hook.Winner
	if answer == nil {
		answer = hook.Undefined
	}
	if answer == nil {
		return Source{Layer: LayerHook, Set: map[string]string{}}
	}
	return Source{Layer: LayerHook, Name: answer.Hook, Detail: answer.Source,
		Set: map[string]string{FieldPreset: answer.Preset}}
}

func nonEmpty(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

func copyEnv(env map[string]string) map[string]string {
	out := make(map[string]string, len(env))
	for k, v := range env {
		out[k] = v
	}
	return out
}
