package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/envelope"
	"github.com/sahil87/gig/internal/hooks"
	"github.com/sahil87/gig/internal/render"
	"github.com/sahil87/gig/internal/roles"
)

func contextCmd() *cobra.Command {
	var unused bool
	cmd := &cobra.Command{
		Use:     "context",
		Aliases: []string{"hook"},
		Short:   "List, add and remove the context providers that name a preset",
		Long: `List, add and remove context providers (also reachable via the legacy alias
"gig hook"). A context provider is a command a tool registers that gig runs on
every lookup without --preset (gig who, start and run) to ask which preset
applies here. It is how a caller such as hexokit says "this tab uses preset X"
without gig knowing anything about the caller.

A provider lives in ~/.config/gig/context.d/<name>.yaml as
argv: [command, args...] (legacy ~/.config/gig/hooks.d/<name>.yaml files are
also read as a fallback). gig runs it directly (no shell, found on PATH) in the
current directory with your environment, and writes
{"role": "<role>", "cwd": "<directory>"} and a newline on its stdin. The
provider prints one JSON object on stdout:
{"preset": "<name>", "source": "<one line for gig who>"}; printing nothing, or
no preset, means it has nothing to say. A provider that fails, prints something
else, names a preset that is not defined or takes longer than 300 ms is skipped
with a warning. Providers run in name order and the first usable answer wins.

Exit codes: 0 success, 1 not found, 2 usage error.`,
		Example: `  gig context ls
  gig context add hexokit -- xk gig-context
  gig context rm hexokit`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	// Hidden: lets `gig context bogus --json` report the unknown command instead
	// of an unknown flag.
	cmd.Flags().BoolVar(&unused, "json", false, "")
	_ = cmd.Flags().MarkHidden("json")
	cmd.AddCommand(contextLsCmd(), contextAddCmd(), contextRmCmd())
	return cmd
}

func contextLsCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List the registered context providers in the order they run",
		Long: `List the registered context providers in name order, which is the order they
run, with the command each one starts. A file that cannot be read is skipped
with a warning.

Exit codes: 0 success, 1 no $HOME, 2 usage error.`,
		Example: `  gig context ls
  gig context ls --json`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := config.Root()
			if err != nil {
				return err
			}
			set := hooks.Load(root)
			list := set.Hooks
			if list == nil {
				list = []hooks.Hook{} // an empty list prints as [], not null
			}
			return emit(cmd, asJSON, list, set.Warnings, render.HookList(list))
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the list as a schema-1 JSON envelope")
	return cmd
}

// hookAddArgs splits `add <name> -- <argv...>`: exactly one name before the
// terminator and at least one argument after it.
func hookAddArgs(cmd *cobra.Command, args []string) (string, []string, error) {
	dash := cmd.ArgsLenAtDash()
	if dash < 0 {
		return "", nil, envelope.Usage("give the hook's command after --, e.g. gig context add <name> -- <command> [args...]")
	}
	if dash != 1 {
		return "", nil, envelope.Usage("accepts 1 arg(s) before --, received %d", dash)
	}
	name, argv := args[0], args[1:]
	if !roles.ValidName(name) {
		return "", nil, envelope.Usage("invalid hook name %q (%s)", name, nameRule)
	}
	if len(argv) == 0 || argv[0] == "" {
		return "", nil, envelope.Usage("a hook needs a command after --")
	}
	return name, argv, nil
}

func contextAddCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "add <name> -- <command> [args...]",
		Short: "Register a context provider, replacing one of the same name",
		Long: `Register a context provider: write ~/.config/gig/context.d/<name>.yaml,
replacing a provider of the same name (and removing any legacy
~/.config/gig/hooks.d/<name>.yaml duplicate). Everything after -- is the
command and its arguments, stored as given (flags after -- are the provider's,
not gig's). gig does not check that the command exists: a missing one is a
warning when a lookup tries to run it.

A provider may print {"builtin": true, "source": "…"} to name the built-in
preset.

Exit codes: 0 success, 1 no $HOME, 2 usage error (no name, no command after
--, an invalid name).`,
		Example: `  gig context add hexokit -- xk gig-context
  gig context add mine -- /path/to/script --verbose --json`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			name, argv, err := hookAddArgs(cmd, args)
			if err != nil {
				return err
			}
			root, err := config.Root()
			if err != nil {
				return err
			}
			h, err := hooks.Add(root, name, argv)
			if err != nil {
				return err
			}
			return emit(cmd, asJSON, h, nil, fmt.Sprintf("saved hook %q (%s)\n", h.Name, h.Path))
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, jsonFlagUsage)
	return cmd
}

// hookRemoved is the `result` of `gig context rm`.
type hookRemoved struct {
	Name    string `json:"name"`
	Removed bool   `json:"removed"`
}

func contextRmCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "rm <name>",
		Short: "Remove a context provider",
		Long: `Remove a context provider: delete ~/.config/gig/context.d/<name>.yaml (and
any legacy ~/.config/gig/hooks.d/<name>.yaml).

Exit codes: 0 success, 1 no such hook or no $HOME, 2 usage error.`,
		Example: `  gig context rm hexokit
  gig context rm hexokit --json`,
		Args:              usageArgs(cobra.ExactArgs(1)),
		ValidArgsFunction: firstArgCompletion(completeHooks),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if !roles.ValidName(name) {
				return envelope.Usage("invalid hook name %q (%s)", name, nameRule)
			}
			root, err := config.Root()
			if err != nil {
				return err
			}
			if err := hooks.Remove(root, name); err != nil {
				return err
			}
			return emit(cmd, asJSON, hookRemoved{name, true}, nil, fmt.Sprintf("removed hook %q\n", name))
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, jsonFlagUsage)
	return cmd
}
