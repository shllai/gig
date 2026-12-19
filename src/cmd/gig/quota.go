package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/launch"
	"github.com/sahil87/gig/internal/quota"
	"github.com/sahil87/gig/internal/render"
	"github.com/sahil87/gig/internal/suggest"
)

func quotaCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "quota [cli]",
		Short: "Show local non-secret quota and rate-limit snapshots",
		Long: `Show strictly local, non-secret quota and rate-limit snapshots for agent
CLIs. gig never reads credentials, never calls provider HTTP APIs, and never
echoes raw subprocess output (Constitution VII).

Without an argument, checks every known CLI in gig clis order. With a CLI
name, checks that CLI.

Exit codes: 0 success, 1 unknown CLI or missing $HOME, 2 usage error.`,
		Example: `  gig quota
  gig quota codex --json`,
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

			rows := quota.CheckAll(cmd.Context(), chosen, launch.Installed)
			if asJSON {
				return writeEnvelope(cmd, rows, nil, defs.Warnings)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), render.Quota(rows))
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print quota snapshots as a schema-1 JSON envelope")
	return cmd
}
