package clis

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// MaxChain is the longest `extends` chain allowed, counting the definition
// itself and every ancestor.
const MaxChain = 5

// entry is a raw definition plus where it came from.
type entry struct {
	raw    raw
	source string
	path   string
}

// flatten resolves name through `extends` against the merged set: child over
// parent per field; roles merge per role and per field; env merges by key; can
// merges per field; lists (start, run, can.effort) are replaced whole.
func flatten(name string, entries map[string]*entry) (*Definition, error) {
	chain, err := chainOf(name, entries)
	if err != nil {
		return nil, err
	}
	d := &Definition{
		Name:   name,
		Source: entries[name].source,
		Path:   entries[name].path,
		Roles:  map[string]RoleEntry{},
		Env:    map[string]string{},
	}
	var can rawCan
	for i := len(chain) - 1; i >= 0; i-- { // root ancestor first, the child last
		overlay(d, &can, chain[i].raw)
	}
	d.Extends = entries[name].raw.Extends
	if d.Prompt == "" {
		d.Prompt = PromptStdin
	}
	if len(d.Start) == 0 {
		return nil, errors.New("start is required and must not be empty")
	}
	if err := finalizeChat(d); err != nil {
		return nil, err
	}
	if err := checkEvents(d.Events); err != nil {
		return nil, err
	}
	if d.Approval != nil && d.Approval.Default == "" {
		d.Approval.Default = ApprovalBypass
	}
	approvalCap := approvalCapabilities(d.Approval)
	if can.Approval != nil && !approvalSetsEqual(can.Approval, approvalCap) {
		return nil, errors.New("can.approval disagrees with approval (approval.modes decides it)")
	}
	resume, fork, export, imp := chatCapabilities(d.Chat)
	if can.Resume != nil && *can.Resume != resume {
		return nil, errors.New("can.resume disagrees with chat (chat.resume decides it)")
	}
	if can.Fork != nil && *can.Fork != fork {
		return nil, errors.New("can.fork disagrees with chat (chat.fork decides it)")
	}
	if can.Export != nil && *can.Export != export {
		return nil, errors.New("can.export disagrees with chat (chat.export decides it)")
	}
	if can.Import != nil && *can.Import != imp {
		return nil, errors.New("can.import disagrees with chat (chat.import decides it)")
	}
	acpCap := d.ACP != nil && len(d.ACP.Argv) > 0
	if can.ACP != nil && *can.ACP != acpCap {
		return nil, errors.New("can.acp disagrees with acp (acp.argv decides it)")
	}
	if d.Discover != nil && d.Discover.Reader == ReaderACP && !acpCap {
		return nil, errors.New(`discover.reader "acp" requires acp.argv`)
	}
	d.Can = Can{Effort: can.Effort, Approval: approvalCap, Resume: resume, Fork: fork, Export: export, Import: imp, ACP: acpCap, Native: deref(can.Native, false)}
	// Without a headless form there is nothing to run, whatever the file says.
	d.Can.Run = len(d.Run) > 0 && deref(can.Run, true)
	d.Process = processDefaults(d.Process)
	return d, nil
}

// processDefaults fills the comm and version defaults on a private copy, so
// the raw definition shared by `extends` children is never changed.
func processDefaults(p *Process) *Process {
	if p == nil {
		return nil
	}
	out := *p
	out.Comm = slices.Clone(p.Comm)
	out.Version = slices.Clone(p.Version)
	if len(out.Comm) == 0 {
		out.Comm = []string{out.Binary}
	}
	if len(out.Version) == 0 {
		out.Version = []string{out.Binary, "--version"}
	}
	return &out
}

// finalizeChat validates the merged chat and compiles its id grammar. An
// empty chat (no keys at all) is dropped.
func finalizeChat(d *Definition) error {
	if d.Chat == nil {
		return nil
	}
	other := d.Chat.Locate != nil || d.Chat.Live != nil || d.Chat.Export != nil || d.Chat.Import != nil || d.Chat.Resume != nil || d.Chat.Fork != nil
	if d.Chat.ID == "" {
		if other {
			return errors.New("chat.id is required when any other chat key is set")
		}
		d.Chat = nil
		return nil
	}
	re, err := compileChatID(d.Chat.ID)
	if err != nil {
		return fmt.Errorf("chat.id: %v", err)
	}
	d.chatIDRe = re
	return checkChatShape(d.Chat)
}

// approvalCapabilities lists the declared approval modes in canonical order.
func approvalCapabilities(a *Approval) []string {
	if a == nil {
		return nil
	}
	var out []string
	for _, m := range ApprovalModes {
		if _, ok := a.Modes[m]; ok {
			out = append(out, m)
		}
	}
	return out
}

func approvalSetsEqual(explicit, derived []string) bool {
	if len(explicit) != len(derived) {
		return false
	}
	seen := make(map[string]bool, len(explicit))
	for _, m := range explicit {
		if !slices.Contains(derived, m) || seen[m] {
			return false
		}
		seen[m] = true
	}
	return true
}

func cloneApproval(a *Approval) *Approval {
	if a == nil {
		return nil
	}
	modes := make(map[string][]string, len(a.Modes))
	for k, v := range a.Modes {
		modes[k] = slices.Clone(v)
	}
	return &Approval{Default: a.Default, Modes: modes}
}

func cloneQuota(q *Quota) *Quota {
	if q == nil {
		return nil
	}
	return &Quota{
		Reader: q.Reader,
		Argv:   slices.Clone(q.Argv),
	}
}

func cloneInstall(inst *Install) *Install {
	if inst == nil {
		return nil
	}
	out := &Install{
		Methods: cloneInstallMethods(inst.Methods),
	}
	if inst.ACPAdapter != nil {
		out.ACPAdapter = &ACPAdapterInstall{
			Binary:  inst.ACPAdapter.Binary,
			Methods: cloneInstallMethods(inst.ACPAdapter.Methods),
		}
	}
	return out
}

func cloneInstallMethods(methods []InstallMethod) []InstallMethod {
	if methods == nil {
		return nil
	}
	out := make([]InstallMethod, len(methods))
	for i, m := range methods {
		out[i] = InstallMethod{
			Manager: m.Manager,
			Check:   slices.Clone(m.Check),
			Install: slices.Clone(m.Install),
			Upgrade: slices.Clone(m.Upgrade),
		}
	}
	return out
}

// chatCapabilities reports whether resume, fork, export and import are set
// after flattening.
func chatCapabilities(c *Chat) (resume, fork, export, imp bool) {
	if c == nil {
		return false, false, false, false
	}
	return len(c.Resume) > 0, len(c.Fork) > 0, c.Export != nil && c.Export.Reader != "", c.Import != nil && c.Import.Reader != ""
}

func deref(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// chainOf lists name and its ancestors, child first.
func chainOf(name string, entries map[string]*entry) ([]*entry, error) {
	var chain []*entry
	var trail []string
	seen := map[string]bool{}
	for cur := name; ; {
		if seen[cur] {
			return nil, fmt.Errorf("extends cycle: %s", strings.Join(append(trail, cur), " -> "))
		}
		e, ok := entries[cur]
		if !ok {
			return nil, fmt.Errorf("extends unknown CLI %q", cur)
		}
		seen[cur] = true
		trail = append(trail, cur)
		chain = append(chain, e)
		if len(chain) > MaxChain {
			return nil, fmt.Errorf("extends chain is longer than %d definitions: %s", MaxChain, strings.Join(trail, " -> "))
		}
		if e.raw.Extends == "" {
			return chain, nil
		}
		cur = e.raw.Extends
	}
}

// overlay applies one definition's fields over what its parents set.
func overlay(d *Definition, can *rawCan, r raw) {
	if r.Description != "" {
		d.Description = r.Description
	}
	if r.Meta != nil { // absent inherits; present replaces whole
		d.Meta = r.Meta
	}
	if r.Home != nil { // absent inherits; present replaces whole
		d.Home = r.Home
	}
	if r.Instructions != nil { // absent inherits; present replaces whole
		d.Instructions = r.Instructions
	}
	if r.Commands != nil { // absent inherits; present replaces whole
		d.Commands = r.Commands
	}
	if r.Auth != nil { // absent inherits; present replaces whole
		d.Auth = r.Auth
	}
	if r.Install != nil { // absent inherits; present replaces whole
		d.Install = cloneInstall(r.Install)
	}
	if r.Quota != nil { // absent inherits; present replaces whole
		d.Quota = cloneQuota(r.Quota)
	}
	if r.MCP != nil { // absent inherits; present replaces whole
		d.MCP = cloneMCP(r.MCP)
	}
	if r.ACP != nil { // absent inherits; present replaces whole
		d.ACP = cloneACP(r.ACP)
	}
	// Lists share one rule: absent (nil) inherits, present, even empty, replaces.
	if r.Start != nil {
		d.Start = r.Start
	}
	if r.Run != nil {
		d.Run = r.Run
	}
	if r.Approval != nil { // absent inherits; present replaces whole
		d.Approval = cloneApproval(r.Approval)
	}
	if r.Prompt != "" {
		d.Prompt = r.Prompt
	}
	if r.SkillPrefix != "" {
		d.SkillPrefix = r.SkillPrefix
	}
	if r.Discover != nil { // absent inherits; present, even `{}`, replaces whole
		d.Discover = nil
		if r.Discover.Configured() {
			d.Discover = r.Discover
		}
	}
	if r.Process != nil { // absent inherits; present replaces whole
		d.Process = &Process{Binary: r.Process.Binary, Comm: r.Process.Comm, Version: r.Process.Version}
		if r.Process.Host != nil {
			d.Process.Host = *r.Process.Host
		}
	}
	if r.Skills != nil { // absent inherits; present replaces whole
		d.Skills = r.Skills
	}
	if r.Screen != nil { // absent inherits; present replaces whole
		d.Screen = r.Screen
	}
	if r.Verified != "" { // absent inherits; non-empty replaces
		d.Verified = r.Verified
	}
	if r.StartPrompt != "" { // absent inherits; scalar, child wins
		d.StartPrompt = r.StartPrompt
	}
	if r.Chat != nil { // merges per sub-key
		if d.Chat == nil {
			d.Chat = &Chat{}
		}
		if r.Chat.ID != "" {
			d.Chat.ID = r.Chat.ID
		}
		if r.Chat.Locate != nil {
			d.Chat.Locate = r.Chat.Locate
		}
		if r.Chat.Live != nil {
			d.Chat.Live = r.Chat.Live
		}
		if r.Chat.Export != nil {
			d.Chat.Export = r.Chat.Export
		}
		if r.Chat.Import != nil {
			d.Chat.Import = r.Chat.Import
		}
		if r.Chat.Resume != nil {
			d.Chat.Resume = r.Chat.Resume
		}
		if r.Chat.Fork != nil {
			d.Chat.Fork = r.Chat.Fork
		}
	}
	overlayEvents(d, r.Events)
	for role, e := range r.Roles {
		cur := d.Roles[role]
		if e.Model != "" {
			cur.Model = e.Model
		}
		if e.Effort != "" {
			cur.Effort = e.Effort
		}
		d.Roles[role] = cur
	}
	for k, v := range r.Env {
		d.Env[k] = v
	}
	if r.Can.Run != nil {
		can.Run = r.Can.Run
	}
	if r.Can.Effort != nil {
		can.Effort = r.Can.Effort
	}
	if r.Can.Approval != nil {
		can.Approval = r.Can.Approval
	}
	if r.Can.Resume != nil {
		can.Resume = r.Can.Resume
	}
	if r.Can.Fork != nil {
		can.Fork = r.Can.Fork
	}
	if r.Can.Export != nil {
		can.Export = r.Can.Export
	}
	if r.Can.Import != nil {
		can.Import = r.Can.Import
	}
	if r.Can.ACP != nil {
		can.ACP = r.Can.ACP
	}
	if r.Can.Native != nil {
		can.Native = r.Can.Native
	}
}
