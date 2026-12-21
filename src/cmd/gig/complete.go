package main

import (
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/chats"
	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/hooks"
	"github.com/sahil87/gig/internal/models"
	"github.com/sahil87/gig/internal/presets"
	"github.com/sahil87/gig/internal/roles"
)

type completionFunc = func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective)

// completionSafeMarks are the non-alphanumeric characters a completion
// candidate may contain.
const completionSafeMarks = "._-/:@+=,[]"

// completeNames offers the names that start with prefix. A name is offered
// only when it is made of ASCII letters, digits and completionSafeMarks: Cobra
// ends a candidate at a tab or newline and trims it, and the generated Bash
// script passes candidates through compgen -W, which splits them at
// whitespace and expands parameters, command substitutions, braces, tildes
// and quotes. Any other name must be typed.
func completeNames(names []string, prefix string) ([]string, cobra.ShellCompDirective) {
	var matches []string
	for _, name := range names {
		if strings.HasPrefix(name, prefix) && completionSafe(name) {
			matches = append(matches, name)
		}
	}
	return matches, cobra.ShellCompDirectiveNoFileComp
}

func completionSafe(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		letterOrDigit := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !letterOrDigit && !strings.ContainsRune(completionSafeMarks, r) {
			return false
		}
	}
	return true
}

func firstArgCompletion(complete completionFunc) completionFunc {
	return func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
		if len(args) != 0 {
			return cobra.NoFileCompletions(cmd, args, prefix)
		}
		return complete(cmd, args, prefix)
	}
}

// completionRoleNames returns the registry order, including shipped roles.
func completionRoleNames() []string {
	root, err := config.Root()
	if err != nil {
		return nil
	}
	entries := roles.Load(root).List()
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	return names
}

// completeShorthandRoles offers the root shorthand's words: roles, then the
// effective aliases. Role completion for who, start and run never offers
// aliases.
func completeShorthandRoles(cmd *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
	root, err := config.Root()
	if err != nil {
		return completeNames(nil, prefix)
	}
	registry := roles.Load(root)
	reserved := reservedCommandNames(cmd.Root())
	names := make([]string, 0, len(roles.Shipped))
	for _, entry := range registry.List() {
		if _, isReserved := reserved[entry.Name]; !isReserved {
			names = append(names, entry.Name)
		}
	}
	names = append(names, aliasSet(root, registry, reserved).EffectiveNames()...)
	return completeNames(names, prefix)
}

func completeRoles(_ *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
	return completeNames(completionRoleNames(), prefix)
}

func completeAgentArgs(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return nil, cobra.ShellCompDirectiveDefault
}

// literalPositionals restores the words after a real "--". Cobra checks for
// flag values before parsing the delimiter and can strip the last positional
// or split the prefix during that check.
func literalPositionals(complete completionFunc, words []string) completionFunc {
	positionals, prefix := words[:len(words)-1], words[len(words)-1]
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		beforeDash := slices.Clone(args[:cmd.ArgsLenAtDash()])
		return complete(cmd, append(beforeDash, positionals...), prefix)
	}
}

func loadCompletionPresets() (*presets.Set, error) {
	root, err := config.Root()
	if err != nil {
		return nil, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return presets.Load(root, cwd)
}

func completePresets(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	set, err := loadCompletionPresets()
	if err != nil {
		return cobra.NoFileCompletions(cmd, args, prefix)
	}
	return completeNames(set.Names(), prefix)
}

func completeUserPresets(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	set, err := loadCompletionPresets()
	if err != nil {
		return cobra.NoFileCompletions(cmd, args, prefix)
	}
	var names []string
	for _, entry := range set.List() {
		if entry.Source == presets.SourceUser {
			names = append(names, entry.Name)
		}
	}
	return completeNames(names, prefix)
}

func completePresetField(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	switch len(args) {
	case 0:
		return completeUserPresets(cmd, args, prefix)
	case 1:
		if names := completionRoleNames(); names != nil {
			return completeNames(presets.FieldPaths(names), prefix)
		}
	}
	return cobra.NoFileCompletions(cmd, args, prefix)
}

func completeCLIs(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	defs, err := loadDefinitions()
	if err != nil {
		return cobra.NoFileCompletions(cmd, args, prefix)
	}
	return completeNames(defs.Names(), prefix)
}

func completeMoments(_ *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
	return completeNames(clis.Moments, prefix)
}

func completeInstallMethod(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	if len(args) == 0 {
		return completeNames(clis.InstallManagers, prefix)
	}
	defs, err := loadDefinitions()
	if err != nil {
		return cobra.NoFileCompletions(cmd, args, prefix)
	}
	def, err := defs.Lookup(args[0])
	if err != nil || def.Install == nil {
		return cobra.NoFileCompletions(cmd, args, prefix)
	}
	acp, _ := cmd.Flags().GetBool("acp")
	var methods []clis.InstallMethod
	if acp {
		if def.Install.ACPAdapter == nil {
			return cobra.NoFileCompletions(cmd, args, prefix)
		}
		methods = def.Install.ACPAdapter.Methods
	} else {
		methods = def.Install.Methods
	}
	managers := make([]string, 0, len(methods))
	for _, m := range methods {
		managers = append(managers, m.Manager)
	}
	return completeNames(managers, prefix)
}

func completeModels(cmd *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
	return completeCLIOptions(cmd, prefix, func(def *clis.Definition) []string {
		var ids []string
		for _, row := range models.Known(def) {
			ids = append(ids, row.ID)
		}
		return ids
	})
}

func completeEfforts(cmd *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
	return completeCLIOptions(cmd, prefix, func(def *clis.Definition) []string {
		return def.Can.Effort
	})
}

func completeApprovals(cmd *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
	return completeCLIOptions(cmd, prefix, func(def *clis.Definition) []string {
		return def.Can.Approval
	})
}

// completeCLIOptions uses the parsed CLI override when present. With no
// override it visits CLIs in name order, keeping the first of each option.
func completeCLIOptions(cmd *cobra.Command, prefix string, options func(*clis.Definition) []string) ([]string, cobra.ShellCompDirective) {
	defs, err := loadDefinitions()
	if err != nil {
		return cobra.NoFileCompletions(cmd, nil, prefix)
	}
	cli, _ := cmd.Flags().GetString(cliFlag)
	if cli != "" {
		def, err := defs.Lookup(cli)
		if err != nil {
			return cobra.NoFileCompletions(cmd, nil, prefix)
		}
		return completeNames(options(def), prefix)
	}
	var names []string
	seen := map[string]bool{}
	for _, def := range defs.List() {
		for _, option := range options(def) {
			if !seen[option] {
				names = append(names, option)
				seen[option] = true
			}
		}
	}
	return completeNames(names, prefix)
}

func completeHooks(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	root, err := config.Root()
	if err != nil {
		return cobra.NoFileCompletions(cmd, args, prefix)
	}
	var names []string
	for _, hook := range hooks.Load(root).Hooks {
		names = append(names, hook.Name)
	}
	return completeNames(names, prefix)
}

func completeRegisteredRoles(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	root, err := config.Root()
	if err != nil {
		return cobra.NoFileCompletions(cmd, args, prefix)
	}
	return completeNames(roles.Load(root).RegisteredNames(), prefix)
}

// completeChatReferences offers `<cli>:` for every CLI whose chats can be
// located, so completing `gig chat path` lists the CLIs that have a locator.
// The no-space directive lets the id follow the colon immediately.
func completeChatReferences(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	defs, err := loadDefinitions()
	if err != nil {
		return cobra.NoFileCompletions(cmd, args, prefix)
	}
	var names []string
	for _, def := range defs.List() {
		if def.Chat != nil && def.Chat.Locate != nil {
			names = append(names, def.Name+":")
		}
	}
	matches, _ := completeNames(names, prefix)
	return matches, cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveNoSpace
}

func completeExportIDs(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	rows, err := chats.ListBundles(0)
	if err != nil {
		return cobra.NoFileCompletions(cmd, args, prefix)
	}
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		names = append(names, r.ID)
	}
	return completeNames(names, prefix)
}

func completeImportSources(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	if len(args) != 0 {
		return cobra.NoFileCompletions(cmd, args, prefix)
	}
	rows, err := chats.ListBundles(0)
	if err != nil {
		return nil, cobra.ShellCompDirectiveDefault
	}
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		names = append(names, r.ID)
	}
	matches, _ := completeNames(names, prefix)
	return matches, cobra.ShellCompDirectiveDefault
}

func completeImportModes(_ *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
	return completeNames([]string{
		chats.ImportModeAuto,
		chats.ImportModeCanonical,
		chats.ImportModeNative,
		chats.ImportModePrompt,
	}, prefix)
}

// completeSwitchSources offers exportable `<cli>:` prefixes (no-space) and
// stored export IDs, while leaving default file completion enabled for
// directories and .tar.gz archives.
func completeSwitchSources(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	if len(args) != 0 {
		return cobra.NoFileCompletions(cmd, args, prefix)
	}
	var names []string
	hasColonPrefix := false
	if defs, err := loadDefinitions(); err == nil {
		for _, def := range defs.List() {
			if def.Chat != nil && def.Chat.Export != nil && def.Chat.Export.Reader != "" {
				candidate := def.Name + ":"
				if strings.HasPrefix(candidate, prefix) && completionSafe(candidate) {
					hasColonPrefix = true
				}
				names = append(names, candidate)
			}
		}
	}
	if rows, err := chats.ListBundles(0); err == nil {
		for _, r := range rows {
			names = append(names, r.ID)
		}
	}
	matches, _ := completeNames(names, prefix)
	directive := cobra.ShellCompDirectiveDefault
	if hasColonPrefix {
		directive = cobra.ShellCompDirectiveNoSpace
	}
	return matches, directive
}
