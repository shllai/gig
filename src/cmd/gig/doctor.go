package main

import (
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/doctor"
	"github.com/sahil87/gig/internal/render"
	"github.com/sahil87/gig/internal/resolve"
	"github.com/sahil87/gig/internal/toolkit"
)

func doctorCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the local gig setup and explain which preset applies",
		Long: `Run read-only checks on agent executables, environment references and gig
configuration. Missing CLIs that declare install methods include a
"gig clis install <cli>" hint. Each installed CLI's version command is run,
with a 2 s budget and never an agent session, and compared with the version its
definition was verified against. An older version stays OK and includes a
"gig clis upgrade <cli>" hint when upgrade methods are declared; a newer or
unreadable version warns and never fails a check.
Each installed CLI that holds marked lifecycle-event entries adds an
events:<cli> row (OK when current, Warn when stale or dangling; never Fail —
gig events status is the command that exits 1).
Each installed CLI used by the active roster that declares auth.check adds a
non-fatal auth:<cli> row (OK when ready, Warn with its login command when
unauthenticated).
The Here section shows how gig selected the session preset.
If the working directory is unavailable, doctor reports the failure alongside
the checks that can run without it.

Exit codes: 0 when no check fails, 1 when any check fails, 2 for a usage error.
Both text and JSON include the full report when a check fails.`,
		Example: `  gig doctor
  gig doctor --json`,
		Args:              usageArgs(cobra.NoArgs),
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			report, err := doctorReport()
			if err != nil {
				return err
			}
			if asJSON {
				err = writeEnvelope(cmd, report, nil, nil)
			} else {
				_, err = fmt.Fprint(cmd.OutOrStdout(), render.Doctor(report))
			}
			if err != nil {
				return err
			}
			if report.Failed() {
				return &exitCodeError{toolkit.ExitGeneralError}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the report as a schema-1 JSON envelope")
	return cmd
}

func doctorReport() (doctor.Report, error) {
	root, cwd, locationErr := lookupLocation()
	if errors.Is(locationErr, config.ErrHomeNotSet) {
		return doctor.Report{Checks: []doctor.Check{doctor.ConfigRoot("", locationErr)}}, nil
	}
	ctx, err := loadContextAt(root, cwd)
	if err != nil {
		return doctor.Report{}, err
	}
	lookup := lookupWithHooks(ctx)
	paths := doctor.CapturePathChecks(root, cwd, locationErr, lookup.defs, lookup.presets, lookup.roles, lookup.hooks)
	var roster []resolve.RoleOutcome
	if locationErr == nil {
		roster = slices.Collect(lookup.roster(resolve.Flags{}))
	}
	return paths.Report(lookup.presets, lookup.hooks, roster), nil
}
