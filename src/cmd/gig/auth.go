package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/auth"
	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/launch"
	"github.com/sahil87/gig/internal/render"
	"github.com/sahil87/gig/internal/suggest"
)

func authCmd() *cobra.Command {
	var unused bool
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Show authentication readiness for agent CLIs",
		Long: `Show non-secret authentication readiness for agent CLIs. gig never reads
credential file contents, prints env var values, or prints command output.

Exit codes: 0 success, 2 usage error.`,
		Example: `  gig auth status
  gig auth status claude --json`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	// Hidden: lets `gig auth bogus --json` report the unknown command instead
	// of an unknown flag.
	cmd.Flags().BoolVar(&unused, "json", false, "")
	_ = cmd.Flags().MarkHidden("json")
	cmd.AddCommand(authStatusCmd())
	return cmd
}

func authStatusCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status [cli]",
		Short: "Check whether agent CLIs are signed in or ready",
		Long: `Check whether agent CLIs are signed in or ready, without reading or
printing credentials.

Without an argument, checks every known CLI in gig clis order. With a CLI
name, checks that CLI. Status is one of: ready, unauthenticated,
not_installed, or unknown.

Exit codes: 0 success, 1 unknown CLI or missing $HOME, 2 usage error.`,
		Example: `  gig auth status
  gig auth status claude --json`,
		Args:              usageArgs(cobra.MaximumNArgs(1)),
		ValidArgsFunction: firstArgCompletion(completeCLIs),
		RunE: func(cmd *cobra.Command, args []string) error {
			defs, err := loadDefinitions()
			if err != nil {
				return err
			}
			printWarnings(cmd, defs.Warnings)

			var chosen []*clis.Definition
			if len(args) == 1 {
				def, err := defs.Lookup(args[0])
				if err != nil {
					if nearest, ok := suggest.Nearest(args[0], defs.Names()); ok {
						return fmt.Errorf("%v%s", err, suggest.Clause(nearest))
					}
					return err
				}
				chosen = []*clis.Definition{def}
			} else {
				chosen = defs.List()
			}

			rows := auth.CheckAll(cmd.Context(), chosen, launch.Installed)
			if asJSON {
				return writeEnvelope(cmd, rows, nil, defs.Warnings)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), render.AuthStatus(rows))
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print auth status as a schema-1 JSON envelope")
	return cmd
}
