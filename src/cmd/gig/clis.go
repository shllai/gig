package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/envelope"
	"github.com/sahil87/gig/internal/install"
	"github.com/sahil87/gig/internal/launch"
	"github.com/sahil87/gig/internal/render"
)

func clisCmd() *cobra.Command {
	var asJSON, full bool
	cmd := &cobra.Command{
		Use:   "clis",
		Short: "List the agent CLI definitions and where each comes from",
		Long: `List every agent CLI definition, shipped and user, sorted by name. User files
in ~/.config/gig/clis/ override a shipped definition of the same name or add a
new CLI. An invalid user file is skipped with a warning.

INSTALLED is yes when the launch lookup finds the definition's start executable
on PATH or at its explicit path. Placeholders use the working directory name,
the session role and the definition's session model and effort.

With --json --full, each row carries every fact the definition holds: the same
object "gig clis show <name> --json" returns, plus INSTALLED. --full needs
--json; without it the command is a usage error.

Exit codes: 0 success, 1 no $HOME, 2 usage error.`,
		Example: `  gig clis
  gig clis --json
  gig clis --json --full
  gig clis show codex`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			if full && !asJSON {
				return envelope.Usage("--full requires --json")
			}
			defs, err := loadDefinitions()
			if err != nil {
				return err
			}
			printWarnings(cmd, defs.Warnings)
			list := defs.List()
			if full {
				rows := make([]clis.Full, len(list))
				for i, def := range list {
					rows[i] = def.Full()
					rows[i].Installed = launch.Installed(def)
				}
				return writeEnvelope(cmd, rows, nil, defs.Warnings)
			}
			summaries := make([]clis.Summary, len(list))
			for i, def := range list {
				summaries[i] = def.Summary()
				summaries[i].Installed = launch.Installed(def)
			}
			if asJSON {
				return writeEnvelope(cmd, summaries, nil, defs.Warnings)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), render.CLIList(summaries))
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the list as a schema-1 JSON envelope")
	cmd.Flags().BoolVar(&full, "full", false, "with --json, print every fact about every definition")
	cmd.AddCommand(clisShowCmd(), clisInstallCmd(), clisUpgradeCmd())
	return cmd
}

func clisShowCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show <name>",
		Short: "Show one agent CLI definition, flattened through extends",
		Long: `Show one agent CLI definition with extends resolved and its placeholders left
unsubstituted, preceded by where it came from.

JSON carries every fact the definition holds: process, skills, screen and
verified appear when the flattened definition has them, and installed says
whether the start executable is on PATH.

Exit codes: 0 success, 1 unknown name or no $HOME, 2 usage error.`,
		Example: `  gig clis show claude
  gig clis show codex --json`,
		Args:              usageArgs(cobra.ExactArgs(1)),
		ValidArgsFunction: firstArgCompletion(completeCLIs),
		RunE: func(cmd *cobra.Command, args []string) error {
			defs, err := loadDefinitions()
			if err != nil {
				return err
			}
			def, err := defs.Lookup(args[0])
			if err != nil {
				return err
			}
			printWarnings(cmd, defs.Warnings)
			if asJSON {
				view := def.Full()
				view.Installed = launch.Installed(def)
				return writeEnvelope(cmd, view, nil, defs.Warnings)
			}
			text, err := render.CLIShow(def)
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), text)
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the definition as a schema-1 JSON envelope")
	return cmd
}

func clisInstallCmd() *cobra.Command {
	return clisManageCmd(install.ActionInstall)
}

func clisUpgradeCmd() *cobra.Command {
	return clisManageCmd(install.ActionUpgrade)
}

func clisManageCmd(action string) *cobra.Command {
	var method string
	var acp, dryRun, asJSON bool

	verb := "Install"
	if action == install.ActionUpgrade {
		verb = "Upgrade"
	}
	cmd := &cobra.Command{
		Use:   action + " <cli>",
		Short: verb + " an agent CLI (or its ACP adapter) via its declared package manager",
		Long: fmt.Sprintf(`%s an agent CLI or, with --acp, its separate ACP adapter package using
the declarative methods in the CLI's definition.

Without --method, gig picks the first declared method whose package manager is
available on PATH (or passes its check probe). With --dry-run, gig prints the
resolved command without running it.

Exit codes: 0 success, 1 operational error (or subprocess exit code on live
failure), 2 usage error.`, verb),
		Example: fmt.Sprintf(`  gig clis %s claude --dry-run
  gig clis %s claude --method npm
  gig clis %s claude --acp --json`, action, action, action),
		Args:              usageArgs(cobra.ExactArgs(1)),
		ValidArgsFunction: firstArgCompletion(completeCLIs),
		RunE: func(cmd *cobra.Command, args []string) error {
			defs, err := loadDefinitions()
			if err != nil {
				return err
			}
			def, err := defs.Lookup(args[0])
			if err != nil {
				return err
			}
			res, err := install.Resolve(cmd.Context(), def, install.Options{
				Action: action,
				Method: method,
				ACP:    acp,
				DryRun: dryRun,
			})
			if err != nil {
				return err
			}
			if !asJSON {
				printWarnings(cmd, defs.Warnings)
			}
			if dryRun {
				if asJSON {
					return writeEnvelope(cmd, res, nil, defs.Warnings)
				}
				_, err = fmt.Fprint(cmd.OutOrStdout(), render.CLIInstallDryRun(res))
				return err
			}
			if asJSON {
				res, err = install.Execute(cmd.Context(), res, cmd.ErrOrStderr(), cmd.ErrOrStderr())
				if err != nil {
					return err
				}
				if err := writeEnvelope(cmd, res, nil, defs.Warnings); err != nil {
					return err
				}
				if res.ExitCode != nil && *res.ExitCode != 0 {
					return &exitCodeError{code: *res.ExitCode}
				}
				return nil
			}
			res, err = install.Execute(cmd.Context(), res, cmd.OutOrStdout(), cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			if res.ExitCode != nil && *res.ExitCode != 0 {
				return &exitCodeError{code: *res.ExitCode}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&method, "method", "", "package manager to use (e.g. brew, npm)")
	cmd.Flags().BoolVar(&acp, "acp", false, "target the CLI's separate ACP adapter instead of the CLI")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "resolve and print the command without executing it")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as a schema-1 JSON envelope")
	_ = cmd.RegisterFlagCompletionFunc("method", completeInstallMethod)
	return cmd
}
