package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/chats"
	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/envelope"
	"github.com/sahil87/gig/internal/hooks"
	"github.com/sahil87/gig/internal/resolve"
	"github.com/sahil87/gig/internal/roles"
	"github.com/sahil87/gig/internal/suggest"
)

const lookupRoleHelp = `A near miss of a known role is a usage error (exit 2) with a "did you mean"
suggestion. One edit qualifies, or two if the typed name has at least six
characters. An adjacent swap counts as one edit. A shorthand alias such as
quick is also refused, naming the role it expands to; an alias works only as
gig <alias> at the root. Other unknown roles resolve as a worker with a
warning.

--effort passes through on a CLI that takes effort. Gig warns on unlisted
values only if the CLI lists effort levels. A CLI that takes no effort
ignores the flag with a warning.`

const (
	cliFlag      = "cli"
	modelFlag    = "model"
	effortFlag   = "effort"
	approvalFlag = "approval"
	presetFlag   = "preset"
	resumeFlag   = "resume"
	forkFlag     = "fork"
	cliShort     = "c"
	modelShort   = "m"
	effortShort  = "e"
	presetShort  = "p"
)

// lookupRequest is what `who`, `start` and `run` share: the one-launch
// overrides, --json, and the optional role they all resolve the same way.
type lookupRequest struct {
	flags        resolve.Flags
	asJSON       bool
	resume, fork string
}

// addFlags registers the four override flags with shorthands and completion,
// and adds --json.
// scope names what the overrides apply to ("lookup" or "launch"). jsonUsage
// is the command's own description of --json.
func (r *lookupRequest) addFlags(cmd *cobra.Command, scope, jsonUsage string) {
	cmd.Flags().StringVarP(&r.flags.CLI, cliFlag, cliShort, "", "use this agent CLI for this "+scope+" (not saved)")
	cmd.Flags().StringVarP(&r.flags.Model, modelFlag, modelShort, "", "use this model for this "+scope+" (not saved)")
	cmd.Flags().StringVarP(&r.flags.Effort, effortFlag, effortShort, "",
		"override the effort for this "+scope+" (not saved). Warns on unlisted values only if the CLI lists effort levels")
	cmd.Flags().StringVar(&r.flags.Approval, approvalFlag, "", "approval mode for this "+scope+" (bypass, ask, plan; not saved)")
	cmd.Flags().StringVarP(&r.flags.Preset, presetFlag, presetShort, "", "use this preset for this "+scope+" (not saved)")
	cmd.Flags().BoolVar(&r.asJSON, "json", false, jsonUsage)
	for name, complete := range map[string]completionFunc{
		cliFlag: completeCLIs, modelFlag: completeModels, effortFlag: completeEfforts, approvalFlag: completeApprovals, presetFlag: completePresets,
	} {
		if err := cmd.RegisterFlagCompletionFunc(name, complete); err != nil {
			panic(err) // these flags are defined and registered together
		}
	}
}

// addChatFlags registers --resume and --fork on who and start (never on run).
func (r *lookupRequest) addChatFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&r.resume, resumeFlag, "", "resume this chat (<cli>:<id>) instead of starting a new one")
	cmd.Flags().StringVar(&r.fork, forkFlag, "", "fork this chat (<cli>:<id>) instead of starting a new one")
}

// chatFlag parses --resume/--fork before any definition is loaded: flag
// presence, mutual exclusion, reference syntax, CLI-name syntax, the hard id
// token and the --cli conflict all need no files. An explicitly empty
// reference is a usage error, not "no chat".
func (r *lookupRequest) chatFlag(cmd *cobra.Command) (ref, cli, id string, fork, set bool, err error) {
	flags := cmd.Flags()
	resumeSet, forkSet := flags.Changed(resumeFlag), flags.Changed(forkFlag)
	if !resumeSet && !forkSet {
		return "", "", "", false, false, nil
	}
	if resumeSet && forkSet {
		return "", "", "", false, true, envelope.Usage("--resume and --fork are mutually exclusive")
	}
	ref = r.resume
	if forkSet {
		ref = r.fork
	}
	cli, id, err = chats.ParseReference(ref)
	if err != nil {
		return "", "", "", forkSet, true, err
	}
	if err := chats.CheckToken(id); err != nil {
		return "", "", "", forkSet, true, err
	}
	if !roles.ValidName(cli) {
		return "", "", "", forkSet, true, envelope.Usage("invalid CLI name %q", cli)
	}
	if r.flags.CLI != "" && r.flags.CLI != cli {
		return "", "", "", forkSet, true, envelope.Usage("--cli %s conflicts with the chat's CLI %s", r.flags.CLI, cli)
	}
	return ref, cli, id, forkSet, true, nil
}

// resumeArgs returns the substituted resume or fork arguments. The CLI's own
// id grammar (and the reader's, when it has one) must already pass; a CLI
// without the capability is an operational error naming it.
func resumeArgs(def *clis.Definition, id string, fork bool) ([]string, error) {
	verb := "resume"
	var argv []string
	if def.Chat != nil {
		argv = def.Chat.Resume
		if fork {
			argv = def.Chat.Fork
		}
	}
	if fork {
		verb = "fork"
	}
	if len(argv) == 0 {
		return nil, fmt.Errorf("%s cannot %s a chat (no chat.%s in its definition)", def.Name, verb, verb)
	}
	return clis.ChatArgv(argv, id), nil
}

// normalizeEmptyShortValues expands -x= to --name= for a value-taking flag.
// pflag otherwise parses the short form's value as a literal equals sign.
func normalizeEmptyShortValues(root *cobra.Command, args []string) []string {
	if !slices.ContainsFunc(args, func(arg string) bool {
		return len(arg) == 3 && arg[0] == '-' && arg[1] != '-' && arg[2] == '='
	}) {
		return args
	}
	cmd, commandArgs, err := root.Find(args)
	if err != nil || cmd == root || cmd.DisableFlagParsing {
		return args
	}
	cmd.InitDefaultHelpFlag()
	normalized, _ := normalizeFlagValues(cmd, commandArgs, false)
	if slices.Equal(normalized, commandArgs) {
		return args
	}
	return append(strings.Fields(cmd.CommandPath())[1:], normalized...)
}

// normalizeCompletionArgs prepares the typed words before Cobra picks a
// completion callback from the last two tokens.
func normalizeCompletionArgs(root, start, run, sw *cobra.Command, args []string) []string {
	if len(args) < 3 {
		return args
	}
	typed := args[1 : len(args)-1]
	cmd, commandArgs, err := root.Find(typed)
	if err != nil || cmd.DisableFlagParsing {
		return args
	}
	fromRoot := cmd == root
	implicitStart := fromRoot && hasLeadingLaunchFlag(start, typed)
	if implicitStart {
		cmd = start
	}
	if cmd != root {
		cmd.InitDefaultHelpFlag()
	}

	// Find may share its input slice when there was no command name to remove.
	words := append(slices.Clone(commandArgs), args[len(args)-1])
	normalized, dashAt := normalizeFlagValues(cmd, words, true)
	switch {
	case dashAt >= 0 && fromRoot:
		// Keep the delimiter visible to Cobra so it doesn't suggest root
		// commands or roles as if the command line were empty.
		root.DisableFlagParsing = true
		return args
	case dashAt >= 0 && (cmd == start || cmd == run || cmd == sw):
		cmd.ValidArgsFunction = completeAgentArgs
	case dashAt >= 0 && cmd.ValidArgsFunction != nil:
		cmd.ValidArgsFunction = literalPositionals(cmd.ValidArgsFunction, words[dashAt+1:])
	case implicitStart:
		cmd.ValidArgsFunction = firstArgCompletion(completeShorthandRoles)
	}
	if !implicitStart && slices.Equal(normalized, words) {
		return args
	}
	request := append([]string{args[0]}, strings.Fields(cmd.CommandPath())[1:]...)
	return append(request, normalized...)
}

// hasLeadingLaunchFlag checks a root request whose typed words did not name a
// command or role. At this point start has only its explicitly defined flags.
func hasLeadingLaunchFlag(start *cobra.Command, words []string) bool {
	flags := start.Flags()
	for _, word := range words {
		if word == "--" {
			break
		}
		if long, ok := strings.CutPrefix(word, "--"); ok {
			name, _, _ := strings.Cut(long, "=")
			if flags.Lookup(name) != nil {
				return true
			}
		} else if len(word) > 1 && word[0] == '-' && flags.ShorthandLookup(word[1:2]) != nil {
			return true
		}
	}
	return false
}

// normalizeFlagValues walks the command flags and returns the position of the
// actual "--" in words, or -1. In a completion request the last word is a
// prefix, and attached short overrides become long forms Cobra can recognize.
func normalizeFlagValues(cmd *cobra.Command, words []string, completing bool) ([]string, int) {
	normalized := make([]string, 0, len(words))
	for i := 0; i < len(words); i++ {
		word := words[i]
		if completing && i == len(words)-1 {
			return append(normalized, word), -1
		}
		if word == "--" {
			return append(normalized, words[i:]...), i
		}
		name, shortAt := valueFlag(cmd, word)
		switch {
		case name == "":
			normalized = append(normalized, word)
		case shortAt > 0 && shortAt+1 < len(word):
			value := word[shortAt+1:]
			if (completing && valueFlags["--"+name]) || (!completing && shortAt == 1 && value == "=") {
				if shortAt > 1 {
					normalized = append(normalized, word[:shortAt])
				}
				// A standalone -x= means empty. pflag gives a grouped
				// shorthand such as -hx= the literal value "=".
				if shortAt == 1 || value != "=" {
					value = strings.TrimPrefix(value, "=")
				}
				word = "--" + name + "=" + value
			}
			normalized = append(normalized, word)
		case i+1 < len(words):
			i++
			value := words[i]
			if completing && valueFlags[word] && strings.HasPrefix(value, "-") {
				normalized = append(normalized, "--"+name+"="+value)
			} else {
				normalized = append(normalized, word, value)
			}
		default:
			normalized = append(normalized, word)
		}
	}
	return normalized, -1
}

// valueFlag returns the value-taking option and the offset of its shorthand,
// if any. An already attached long value needs no handling by the caller.
func valueFlag(cmd *cobra.Command, word string) (name string, shortAt int) {
	flags := cmd.Flags()
	if long, ok := strings.CutPrefix(word, "--"); ok {
		if flag := flags.Lookup(long); flag != nil && flag.NoOptDefVal == "" {
			return flag.Name, 0
		}
		return "", 0
	}
	if strings.HasPrefix(word, "-") {
		for i := 1; i < len(word); i++ {
			flag := flags.ShorthandLookup(word[i : i+1])
			if flag == nil {
				break
			}
			if flag.NoOptDefVal == "" {
				return flag.Name, i
			}
			if strings.HasPrefix(word[i+1:], "=") {
				break
			}
		}
	}
	return "", 0
}

// roleOf is the role named by the optional positional argument: session when
// there is none; an invalid name is a usage error.
func roleOf(positional []string) (string, error) {
	role := roles.Session
	if len(positional) == 1 {
		role = positional[0]
	}
	if !roles.ValidName(role) {
		return "", envelope.Usage("invalid role name %q (%s)", role, nameRule)
	}
	return role, nil
}

// loadedLookup holds the context and hook registrations shared by every
// role resolved in one invocation.
type loadedLookup struct {
	*lookupContext
	hooks           *hooks.Set
	deps            resolve.Deps
	loadingWarnings []string
}

func loadLookup() (*loadedLookup, error) {
	ctx, err := loadContext()
	if err != nil {
		return nil, err
	}
	return lookupWithHooks(ctx), nil
}

func lookupWithHooks(ctx *lookupContext) *loadedLookup {
	hookSet := hooks.Load(ctx.root)
	return &loadedLookup{
		lookupContext:   ctx,
		hooks:           hookSet,
		deps:            resolve.Deps{Known: ctx.roles.Known, Hooks: hookSet},
		loadingWarnings: append(ctx.warnings(), hookSet.Warnings...),
	}
}

func (l *loadedLookup) resolve(role string, flags resolve.Flags) (*resolve.Outcome, error) {
	return resolve.Resolve(role, flags, l.defs, l.presets, l.cwd, l.deps)
}

// checkKnownOrAliasRole refuses shorthand aliases and near-miss role names
// before preset/hook resolution.
func checkKnownOrAliasRole(cmd *cobra.Command, lookup *loadedLookup, role string) error {
	if lookup.roles.Known(role) {
		return nil
	}
	// A root shorthand alias is refused with the role it expands to,
	// before the near-miss list and before any preset or hook runs.
	if target, ok := aliasSet(lookup.root, lookup.roles, reservedCommandNames(cmd.Root())).Lookup(role); ok {
		printWarnings(cmd, lookup.loadingWarnings)
		return envelope.Usage("unknown role %q; did you mean %q? (%q is a gig shorthand)", role, target, role)
	}
	if name, ok := suggest.Nearest(role, roleSuggestionCandidates(lookup.roles)); ok {
		printWarnings(cmd, lookup.loadingWarnings)
		return envelope.Usage("unknown role %q%s", role, suggest.Clause(name))
	}
	return nil
}

// resolve runs the lookup for role. Warnings (skipped files, unknown role,
// ignored flags) go to stderr, also when the lookup fails, since they may say
// why; they are returned too, for output that carries them.
func (r *lookupRequest) resolve(cmd *cobra.Command, role string) (*resolve.Outcome, []string, error) {
	// Malformed approval/chat flags are decided before any configuration is
	// read, so a missing $HOME cannot mask a usage error.
	if r.flags.Approval != "" && !slices.Contains(clis.ApprovalModes, r.flags.Approval) {
		return nil, nil, envelope.Usage("unknown approval mode %q (allowed: %s)", r.flags.Approval, strings.Join(clis.ApprovalModes, ", "))
	}
	chatRef, chatCLI, chatID, chatFork, chatSet, err := r.chatFlag(cmd)
	if err != nil {
		return nil, nil, err
	}
	lookup, err := loadLookup()
	if err != nil {
		return nil, nil, err
	}
	if err := checkKnownOrAliasRole(cmd, lookup, role); err != nil {
		return nil, nil, err
	}
	var chatArgs []string
	if chatSet {
		def, err := lookupCLI(lookup.defs, chatCLI)
		if err != nil {
			printWarnings(cmd, lookup.loadingWarnings)
			return nil, nil, err
		}
		if err := chats.CheckLocatorID(def, chatID); err != nil {
			printWarnings(cmd, lookup.loadingWarnings)
			return nil, nil, err
		}
		args, err := resumeArgs(def, chatID, chatFork)
		if err != nil {
			printWarnings(cmd, lookup.loadingWarnings)
			return nil, nil, err
		}
		r.flags.CLI = chatCLI
		chatArgs = args
	}
	out, err := lookup.resolve(role, r.flags)
	if err != nil {
		printWarnings(cmd, lookup.loadingWarnings)
		return nil, nil, err
	}
	if chatRef != "" {
		// Resume or fork arguments never supply the executable: a start
		// command emptied by placeholder substitution fails here, before
		// anything is appended.
		if len(out.Decision.Command.Start) == 0 {
			printWarnings(cmd, append(append([]string{}, lookup.loadingWarnings...), out.Warnings...))
			return nil, nil, fmt.Errorf("CLI %q has an empty command", out.Decision.CLI)
		}
		out.Decision.Chat = chatRef
		out.Decision.Command.Start = append(append([]string{}, out.Decision.Command.Start...), chatArgs...)
	}
	warnings := append(lookup.loadingWarnings, out.Warnings...)
	printWarnings(cmd, warnings)
	return out, warnings, nil
}

// roleSuggestionCandidates gives shipped roles priority on a tie and sorts
// each group alphabetically without changing the roster's display order.
func roleSuggestionCandidates(registry *roles.Registry) []string {
	shipped := slices.Clone(roles.Shipped)
	slices.Sort(shipped)
	return append(shipped, registry.RegisteredNames()...)
}

// launchArgs splits a command line at --. Before it, start accepts a role
// and run also accepts a prompt. Everything after -- goes to the agent.
func launchArgs(cmd *cobra.Command, args []string, maxPositional int) (role string, prompt *string, extra []string, err error) {
	positional := args
	if dash := cmd.ArgsLenAtDash(); dash >= 0 {
		positional, extra = args[:dash], args[dash:]
	}
	if len(positional) > maxPositional {
		return "", nil, nil, envelope.Usage("accepts at most %d arg(s) before --, received %d", maxPositional, len(positional))
	}
	if len(positional) == 2 {
		prompt = &positional[1]
		positional = positional[:1]
	}
	role, err = roleOf(positional)
	return role, prompt, extra, err
}
