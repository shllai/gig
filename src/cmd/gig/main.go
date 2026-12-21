package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/sahil87/gig/internal/envelope"
	"github.com/sahil87/gig/internal/roles"
	"github.com/sahil87/gig/internal/suggest"
	"github.com/spf13/cobra"
)

// version is the binary version, overridden via -ldflags "-X main.version=..." at build time.
var version = "dev"

func main() {
	root := newRootCmd(os.Args[1:])
	if cmd, err := root.ExecuteC(); err != nil {
		var exit *exitCodeError
		if errors.As(err, &exit) {
			os.Exit(exit.code)
		}
		os.Exit(report(cmd, err, os.Args[1:], os.Stdout, os.Stderr))
	}
}

// exitCodeError gives main a status to return silently after output has
// already been handled.
type exitCodeError struct{ code int }

func (e *exitCodeError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

func newRootCmd(rawArgs []string) *cobra.Command {
	root := &cobra.Command{
		Use:   "gig",
		Short: "Agent CLI roster — which agent plays which role, and how to start it",
		Long: `Agent CLI roster — which agent plays which role, and how to start it.

With no arguments on a terminal at least 60 columns wide, gig opens a menu for
picking the role to start. Otherwise, bare gig prints the roster, the same as
gig who --all; on a terminal too small for the menu it first says what size
the menu needs.

For a known role, gig <role> starts its agent, the same as gig start <role>.
A shorthand alias such as quick starts the role it names, the same as
gig start fast; gig alias lists and edits them. Command names take precedence.
An unknown first word is a usage error. who, start and run take role names
only and refuse an alias with the role it means.

gig completion <shell> prints a script that completes commands, roles, presets,
CLIs, models and efforts.

gig doctor checks the local setup and explains which preset applies here.

gig is the one place that answers "which agent CLI, model and effort for this
role, here?" so that tools (fab, hexokit) and people ask the same
question the same way. This build can answer the question (who), start the
agent for a role (start) or run it headless on a prompt (run), list the agent
CLIs it knows (clis), authentication readiness (auth), local quota (quota),
the models each offers (models) and where each loads
skills from (skills), manage lifecycle hooks (hooks) and MCP configs (mcp),
keep the presets
that assign them to roles (preset), let a tool register the roles it uses
(role), keep the words that expand in the root shorthand (alias) and the
context providers that name a preset for where you are (context).`,
		Example: `  gig
  gig review
  gig review --cli codex -- --resume
  gig who --all`,
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: firstArgCompletion(completeShorthandRoles),
		Version:           version,
		SilenceUsage:      true,
		SilenceErrors:     true,
	}
	root.SetUsageTemplate(examplesAfterFlags(root.UsageTemplate()))
	launchCompletion := firstArgCompletion(completeRoles)
	start := startCmd(launchCompletion)
	run := runCmd(launchCompletion)
	sw := switchCmd()
	root.AddCommand(
		whoCmd(),
		start,
		run,
		sw,
		clisCmd(),
		authCmd(),
		quotaCmd(),
		chatCmd(),
		doctorCmd(),
		skillsCmd(),
		hooksCmd(),
		mcpCmd(),
		modelsCmd(),
		presetCmd(),
		roleCmd(),
		aliasCmd(),
		contextCmd(),
		updateCmd(),
		skillCmd(),
		helpDumpCmd(),
		serveCmd(),
	)
	args, registry := rewriteRoleArgs(root, rawArgs, start.Name())
	if len(args) > 0 && isCompletionRequest(args[0]) {
		args = normalizeCompletionArgs(root, start, run, sw, args)
	} else {
		args = normalizeEmptyShortValues(root, args)
	}
	root.SetArgs(args)
	root.RunE = func(cmd *cobra.Command, args []string) error {
		return runRoot(cmd, args, registry, len(rawArgs) == 0)
	}
	// Flag-parse errors are usage errors (exit 2), like argument-count errors.
	// On the root, a misspelt command is reported as such even when flags
	// follow it (`gig bogus --json`), since the root defines none of them.
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		if c == root {
			if name := unknownCommand(root, rawArgs); name != "" {
				return unknownCommandError(root, name, registry)
			}
		}
		return envelope.Usage("%v", err)
	})
	return root
}

// examplesAfterFlags moves the Examples block below Flags: the toolkit help
// standard puts a short summary first and usage examples after the flags.
func examplesAfterFlags(tmpl string) string {
	const examples = "{{if .HasExample}}\n\nExamples:\n{{.Example}}{{end}}"
	const flags = "{{if .HasAvailableLocalFlags}}\n\nFlags:\n{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}"
	if !strings.Contains(tmpl, examples) || !strings.Contains(tmpl, flags) {
		return tmpl
	}
	tmpl = strings.Replace(tmpl, examples, "", 1)
	return strings.Replace(tmpl, flags, flags+examples, 1)
}

// report prints a failed command's error and returns the exit status. The
// message always goes to stderr; with --json anywhere in the arguments it is
// also printed as an error envelope on stdout, so even failures raised by
// cobra before a command runs (bad flags, wrong argument counts) stay
// machine-readable.
func report(cmd *cobra.Command, err error, args []string, stdout, stderr *os.File) int {
	code, exit := envelope.Classify(err)
	fmt.Fprintf(stderr, "gig: %s\n", err)
	if jsonRequested(cmd, args) {
		var tagged *envelope.Error
		field := ""
		if errors.As(err, &tagged) {
			field = tagged.Field
		}
		stdout.Write(envelope.Failure(code, err.Error(), field))
	}
	return exit
}

const rosterHint = "gig <role> or an alias starts one; gig preset use <name> changes the default; gig -h lists commands"

// runRoot handles a bare gig and reports stray arguments as usage errors.
func runRoot(cmd *cobra.Command, args []string, registry *roles.Registry, bare bool) error {
	if len(args) > 0 {
		return unknownCommandError(cmd, args[0], registry)
	}
	return runBare(cmd, bare)
}

func unknownCommandError(root *cobra.Command, name string, registry *roles.Registry) error {
	printWarnings(root, registry.Warnings)
	clause := ""
	if nearest, ok := suggest.Nearest(name, commandSuggestionCandidates(root, registry)); ok {
		clause = suggest.Clause(nearest)
	}
	return envelope.Usage("unknown command %q for %q%s", name, root.CommandPath(), clause)
}

// commandSuggestionCandidates gives priority to visible commands, then shipped
// roles, then registered roles. Each group is alphabetical.
func commandSuggestionCandidates(root *cobra.Command, registry *roles.Registry) []string {
	reserved := reservedCommandNames(root)
	var names []string
	for _, cmd := range root.Commands() {
		if !cmd.Hidden {
			names = append(names, cmd.Name())
		}
	}
	for _, role := range roleSuggestionCandidates(registry) {
		if _, isReserved := reserved[role]; !isReserved {
			names = append(names, role)
		}
	}
	return names
}

// unknownCommand returns the first positional token when Cobra finds no
// subcommand, skipping flags and their separate values. An empty result
// means there is no unknown command to report.
func unknownCommand(root *cobra.Command, args []string) string {
	if found, _, _ := root.Find(args); found != root {
		return ""
	}
	_, name := firstPositional(args)
	return name
}

// firstPositional returns the index and value of the first positional token,
// skipping flags and the separate values of the value-taking ones. An index
// of -1 means there is none, including after a "--" delimiter.
func firstPositional(args []string) (int, string) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--":
			return -1, ""
		case valueFlags[a]:
			i++
		case strings.HasPrefix(a, "-"):
		default:
			return i, a
		}
	}
	return -1, ""
}

// Exact tokens in valueFlags consume the next argument, even if it looks like
// a flag. Tokens with attached values (such as -ccodex or --cli=codex) carry
// their values themselves.
var valueFlags = map[string]bool{
	"--" + cliFlag: true, "-" + cliShort: true,
	"--" + modelFlag: true, "-" + modelShort: true,
	"--" + effortFlag: true, "-" + effortShort: true,
	"--" + approvalFlag: true,
	"--" + presetFlag:   true, "-" + presetShort: true,
	"--" + resumeFlag: true,
	"--" + forkFlag:   true,
}

// chatValueFlags consume a value only on the commands that define them (who,
// start). A command that rejects them must not have the following token — an
// explicit --json included — treated as their value.
var chatValueFlags = map[string]bool{
	"--" + resumeFlag: true,
	"--" + forkFlag:   true,
}

// jsonRequested reports whether --json is on in the raw arguments: bare
// `--json`, or `--json=<bool>` with a true value, before any "--" terminator.
// The scan skips separate values of the selected command's value-taking flags
// (so `chat ls --cwd --json` does not turn --json on), plus lookup overrides
// and cp's description.
func jsonRequested(cmd *cobra.Command, args []string) bool {
	hasDescription := cmd != nil && cmd.Flags().Lookup(presetDescriptionFlag) != nil
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return false
		case takesValue(cmd, a), valueFlags[a] && !chatValueFlags[a], hasDescription && a == "--"+presetDescriptionFlag:
			i++ // the next token is this flag's value
		case a == "--json":
			return true
		case strings.HasPrefix(a, "--json="):
			if on, err := strconv.ParseBool(strings.TrimPrefix(a, "--json=")); err == nil {
				return on
			}
		}
	}
	return false
}

// takesValue reports whether cmd defines arg as a value-taking flag spelled
// separately from its value, so the token after it is that flag's value. A
// boolean flag (NoOptDefVal set) or an attached value (`--cwd=dir`, `-cdir`)
// consumes nothing.
func takesValue(cmd *cobra.Command, arg string) bool {
	if cmd == nil || len(arg) < 2 || arg[0] != '-' || arg == "--" {
		return false
	}
	if strings.HasPrefix(arg, "--") {
		name := arg[2:]
		if strings.Contains(name, "=") {
			return false
		}
		if flag := cmd.Flags().Lookup(name); flag != nil {
			return flag.NoOptDefVal == ""
		}
		return false
	}
	if len(arg) == 2 {
		if flag := cmd.Flags().ShorthandLookup(arg[1:]); flag != nil {
			return flag.NoOptDefVal == ""
		}
	}
	return false
}
