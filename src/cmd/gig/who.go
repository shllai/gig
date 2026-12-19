package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/envelope"
	"github.com/sahil87/gig/internal/presets"
	"github.com/sahil87/gig/internal/render"
	"github.com/sahil87/gig/internal/roles"
)

func whoCmd() *cobra.Command {
	var req lookupRequest
	var all bool
	cmd := &cobra.Command{
		Use:   "who [role]",
		Short: "Print which agent CLI, model and effort plays a role here",
		Long: `Print which agent CLI, model and effort plays a role here, with where each
value came from. The role defaults to session. Nothing is started.

` + lookupRoleHelp + `

Use --all to list every known role. The only lookup options it accepts are
--preset and --json.

The preset is the first of: --preset; the preset a context hook names (gig
hook; none runs with --preset); the preset named in ~/.config/gig/config.yaml;
the preset named in the nearest gig.yaml (up to the git top level); the
built-in claude. A name that is not defined (in a hook's answer, config.yaml or
gig.yaml) is skipped with a warning.

--resume <cli>:<id> and --fork <cli>:<id> select the CLI that wrote the chat,
as --cli would, and append its resume or fork arguments to the start command.
Checks run in this order: the reference's shape (exit 2) before anything is
read; gig's configuration (exit 1 when $HOME is unusable); the CLI and id
guards once the definitions load (exit 2), before any chat store is touched;
whether the CLI can resume or fork (exit 1). gig never checks that the chat
exists.

Exit codes: 0 success, 1 unknown preset or CLI, or no $HOME, 2 usage error.`,
		Example: `  gig who
  gig who --all
  gig who review
  gig who worker -c codex
  gig who worker --preset claude-codex-kimi
  gig who fast --model sonnet --effort low --json
  gig who worker --resume claude:6f1c2a9e-0000-4000-8000-000000000001`,
		Args: usageArgs(cobra.MaximumNArgs(1)),
		ValidArgsFunction: firstArgCompletion(func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
			if all {
				return cobra.NoFileCompletions(cmd, args, prefix)
			}
			return completeRoles(cmd, args, prefix)
		}),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all {
				flags := cmd.Flags()
				if len(args) > 0 || flags.Changed(cliFlag) || flags.Changed(modelFlag) || flags.Changed(effortFlag) ||
					flags.Changed(approvalFlag) || flags.Changed("resume") || flags.Changed("fork") {
					return envelope.Usage("--all cannot be combined with a role, --cli, --model, --effort, --approval, --resume or --fork")
				}
				return runRoster(cmd, req)
			}
			role, err := roleOf(args)
			if err != nil {
				return err
			}
			out, warnings, err := req.resolve(cmd, role)
			if err != nil {
				return err
			}
			if req.asJSON {
				return writeEnvelope(cmd, out.Decision, out.Sources, warnings)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), render.Who(out.Decision))
			return err
		},
	}
	req.addFlags(cmd, "lookup", "print the decision or roster as a schema-1 JSON envelope")
	req.addChatFlags(cmd)
	cmd.Flags().BoolVar(&all, "all", false, "list every known role")
	return cmd
}

// loadDefinitions reads the shipped and user CLI definitions from the config root.
func loadDefinitions() (*clis.Set, error) {
	root, err := config.Root()
	if err != nil {
		return nil, err
	}
	return clis.Load(root)
}

// lookupContext is everything a lookup reads: the config root, the working
// directory, the CLI definitions, the presets and the registered roles.
type lookupContext struct {
	root    string
	cwd     string
	defs    *clis.Set
	presets *presets.Set
	roles   *roles.Registry
}

func lookupLocation() (root, cwd string, err error) {
	root, err = config.Root()
	if err != nil {
		return "", "", err
	}
	cwd, err = os.Getwd()
	if err != nil {
		return root, "", fmt.Errorf("cannot read the working directory: %w", err)
	}
	return root, cwd, nil
}

// loadContext reads the CLI definitions, the presets visible from the working
// directory and the registered roles.
func loadContext() (*lookupContext, error) {
	root, cwd, err := lookupLocation()
	if err != nil {
		return nil, err
	}
	return loadContextAt(root, cwd)
}

func loadContextAt(root, cwd string) (*lookupContext, error) {
	defs, err := clis.Load(root)
	if err != nil {
		return nil, err
	}
	ps, err := presets.Load(root, cwd)
	if err != nil {
		return nil, err
	}
	return &lookupContext{root, cwd, defs, ps, roles.Load(root)}, nil
}

// warnings lists what loading skipped: definitions, then presets, then roles.
func (c *lookupContext) warnings() []string {
	all := append([]string{}, c.defs.Warnings...)
	all = append(all, c.presets.Warnings...)
	return append(all, c.roles.Warnings...)
}

// printWarnings writes each warning to stderr; stdout stays data.
func printWarnings(cmd *cobra.Command, warnings []string) {
	for _, w := range warnings {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", w)
	}
}

// writeEnvelope prints one success envelope to stdout.
func writeEnvelope(cmd *cobra.Command, result, sources any, warnings []string) error {
	out, err := envelope.Success(result, sources, warnings)
	if err != nil {
		return err
	}
	_, err = cmd.OutOrStdout().Write(out)
	return err
}

// usageArgs makes an argument-count failure a usage error (exit 2).
func usageArgs(v cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := v(cmd, args); err != nil {
			return envelope.Usage("%v", err)
		}
		return nil
	}
}
