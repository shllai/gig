package main

import (
	"fmt"
	"sort"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/envelope"
	"github.com/sahil87/gig/internal/events"
	"github.com/sahil87/gig/internal/launch"
	"github.com/sahil87/gig/internal/render"
	"github.com/sahil87/gig/internal/suggest"
	"github.com/sahil87/gig/internal/toolkit"
)

func hooksCmd() *cobra.Command {
	var unused bool
	cmd := &cobra.Command{
		Use:     "hooks",
		Aliases: []string{"events"},
		Short:   "Install and inspect agent CLI lifecycle hooks",
		Long: `Install, remove and inspect the lifecycle hooks a tool registers in an agent
CLI's own configuration (also reachable via the legacy alias "gig events").

A moment is a point in an agent's turn a CLI can run a command at: session_start,
turn_start, tool_start, tool_end, waiting, idle, session_end, compact,
subagent_start or subagent_end. Each definition maps its own native events onto
these moments, and gig writes a command that reports the moment and then always
exits 0: the CLI's hook payload reaches the command on stdin unchanged, its
output is discarded, and it can never inject context, answer a permission or
block a tool.

gig hooks install and gig mcp install are the only gig commands that write into
another tool's configuration. Every entry they write is marked with the
installing tool's name, leaves other tools' and the person's entries untouched,
and is removed by gig hooks rm or gig mcp rm. An events path may not contain a
".." component.

Exit codes: 0 success, 1 operational failure, 2 usage error.`,
		Example: `  gig hooks ls
  gig hooks status
  gig hooks install --by hexokit -- xk agent hook --agent {cli} {moment}
  gig hooks rm --by hexokit`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	cmd.Flags().BoolVar(&unused, "json", false, "")
	_ = cmd.Flags().MarkHidden("json")
	cmd.AddCommand(eventsLsCmd(), eventsInstallCmd(), eventsRmCmd(), eventsStatusCmd(), eventsSubscribeCmd(), eventsUnsubscribeCmd(), eventsEmitCmd())
	return cmd
}

func eventsLsCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "ls [cli]",
		Short: "List the installed CLIs and the lifecycle moments they report",
		Long: `List the installed agent CLIs that report lifecycle events, in gig clis order,
with the installer, config path, moments and the tools whose entries are present.
With a CLI name, list that CLI whether or not it is installed; a CLI with no
events is a row whose installer is null. An unknown name is exit 1.

Exit codes: 0 success, 1 unknown CLI or no $HOME, 2 usage error.`,
		Example: `  gig hooks ls
  gig hooks ls claude --json`,
		Args:              usageArgs(cobra.MaximumNArgs(1)),
		ValidArgsFunction: firstArgCompletion(completeCLIs),
		RunE: func(cmd *cobra.Command, args []string) error {
			defs, err := loadDefinitions()
			if err != nil {
				return err
			}
			printWarnings(cmd, defs.Warnings)
			var list []*clis.Definition
			if len(args) == 1 {
				if _, err := defs.Lookup(args[0]); err != nil {
					return withSuggestion(err, args[0], defs.Names())
				}
				def, _ := defs.Lookup(args[0])
				list = append(list, def)
			} else {
				for _, def := range defs.List() {
					if def.HasEvents() && launch.Installed(def) {
						list = append(list, def)
					}
				}
			}
			rows, err := events.ListRows(defs.List(), list, launch.Installed)
			if err != nil {
				return err
			}
			if asJSON {
				return writeEnvelope(cmd, rows, nil, defs.Warnings)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), render.EventsList(rows))
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the rows as a schema-1 JSON envelope")
	return cmd
}

func eventsStatusCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Report which lifecycle hooks are installed, current and runnable",
		Long: `Report, per CLI and tool, whether the tool's entries are present, current (they
match what install would write now from the recorded argv and the definition)
and runnable (the recorded command resolves on gig's PATH). A row whose entries
are present but not current is stale; one whose command no longer resolves is
dangling. The command exits 1 when an installed CLI has a stale or dangling row.
Reading is fail-open: an unreadable config is a row naming the problem.

Exit codes: 0 all current, 1 stale or dangling on an installed CLI, 2 usage error.`,
		Example: `  gig hooks status
  gig hooks status --json`,
		Args:              usageArgs(cobra.NoArgs),
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := config.Root()
			if err != nil {
				return err
			}
			defs, err := loadDefinitions()
			if err != nil {
				return err
			}
			printWarnings(cmd, defs.Warnings)
			records, recordWarnings := events.ReadRecords(root)
			printWarnings(cmd, recordWarnings)
			var all []*clis.Definition
			for _, def := range defs.List() {
				if def.HasEvents() {
					all = append(all, def)
				}
			}
			rows, err := events.Status(events.StatusOptions{Root: root, All: all, Installed: launch.Installed, Records: records})
			if err != nil {
				return err
			}
			subs, subWarnings := events.SubscribersStatus(root)
			printWarnings(cmd, subWarnings)
			if rows == nil {
				rows = []events.StatusRow{}
			}
			if subs == nil {
				subs = []events.SubscriberStatus{}
			}
			if asJSON {
				allWarnings := append(append(defs.Warnings, recordWarnings...), subWarnings...)
				err = writeEnvelope(cmd, statusEnvelope{CLIs: rows, Subscribers: subs}, nil, allWarnings)
			} else {
				_, err = fmt.Fprint(cmd.OutOrStdout(), render.EventsStatus(rows, subs))
			}
			if err != nil {
				return err
			}
			for _, row := range rows {
				if !row.Failed() {
					continue
				}
				if def, err := defs.Lookup(row.CLI); err == nil && launch.Installed(def) {
					return &exitCodeError{toolkit.ExitGeneralError}
				}
			}
			for _, sub := range subs {
				if !sub.Runnable {
					return &exitCodeError{toolkit.ExitGeneralError}
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the rows as a schema-1 JSON envelope")
	return cmd
}

func eventsInstallCmd() *cobra.Command {
	var (
		by      string
		clisIn  []string
		adoptIn []string
		dryRun  bool
		asJSON  bool
	)
	cmd := &cobra.Command{
		Use:   "install [--cli C]... [--adopt <tool>]... [--dry-run] [--json]",
		Short: "Install gig's lifecycle relay hooks (or a tool's hooks) into agent CLI configs",
		Long: `Install gig's own lifecycle relay hooks into every installed CLI that reports
lifecycle events (or the CLIs named with --cli), so subscribers registered via
'gig hooks subscribe' receive normalized events without editing agent configs.

With --adopt <tool> (repeatable), legacy entries marked with gig-events:<tool>
are removed atomically alongside installing gig-events:gig, transferring Codex
config_flag ownership when held and removing events.d/<tool>.yaml once all CLIs
are adopted.

Legacy direct mode (--by <tool> -- <argv...>) continues installing <tool>'s
command directly into agent configs with placeholder substitution.

Exit codes: 0 success, 1 a target was refused or a named CLI is unknown or has
no events, 2 usage error.`,
		Example: `  gig hooks install
  gig hooks install --adopt hexokit
  gig hooks install --by hexokit -- xk agent hook --agent {cli} {moment}`,
		Args: func(cmd *cobra.Command, args []string) error {
			if cmd.ArgsLenAtDash() > 0 {
				return envelope.Usage("unexpected argument %q before --; name CLIs with --cli", args[0])
			}
			if cmd.ArgsLenAtDash() < 0 && len(args) > 0 {
				return envelope.Usage("unexpected argument %q; name CLIs with --cli or pass -- <argv...>", args[0])
			}
			return nil
		},
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEventsInstall(cmd, args, by, clisIn, adoptIn, dryRun, asJSON)
		},
	}
	cmd.Flags().StringVar(&by, "by", "", "legacy direct install: the installing tool's name")
	cmd.Flags().StringArrayVar(&clisIn, "cli", nil, "install only into this CLI (repeatable)")
	cmd.Flags().StringArrayVar(&adoptIn, "adopt", nil, "adopt and remove legacy gig-events:<tool> entries (repeatable)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be written without writing anything")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as a schema-1 JSON envelope")
	_ = cmd.RegisterFlagCompletionFunc("cli", completeCLIs)
	return cmd
}

func runEventsInstall(cmd *cobra.Command, args []string, by string, clisIn, adoptIn []string, dryRun, asJSON bool) error {
	adopt, err := validateAdoptList(adoptIn)
	if err != nil {
		return err
	}
	hasDash := cmd.ArgsLenAtDash() >= 0
	bySet := cmd.Flags().Changed("by")
	if (by != "" || bySet) && !hasDash {
		return envelope.Usage("--by requires -- <argv...>")
	}
	if hasDash && by == "" {
		return envelope.Usage("-- <argv...> requires --by <tool>")
	}

	var argv []string
	if hasDash {
		if err := validateBy(by); err != nil {
			return err
		}
		if by == events.RelayTool {
			return envelope.Usage("--by %q is reserved for gig's own relay", events.RelayTool)
		}
		if len(adopt) > 0 {
			return envelope.Usage("--adopt cannot be combined with legacy --by <tool> -- <argv...>")
		}
		argv = args[cmd.ArgsLenAtDash():]
		if err := events.ValidateArgv(argv); err != nil {
			return envelope.Usage("%v", err)
		}
	} else {
		by = events.RelayTool
		gigBin, err := events.ResolveGigBinary()
		if err != nil {
			return err
		}
		argv = events.RelayArgv(gigBin)
	}

	root, err := config.Root()
	if err != nil {
		return err
	}
	defs, err := loadDefinitions()
	if err != nil {
		return err
	}
	printWarnings(cmd, defs.Warnings)
	targets, skipped := resolveTargets(defs, clisIn, true)
	outcome := events.Install(events.InstallOptions{
		Root: root, By: by, Argv: argv, All: defs.List(), CLIs: targets,
		Adopt: adopt, Explicit: len(clisIn) > 0, DryRun: dryRun,
	})
	actions := append(outcome.CLIs, skipped...)
	if asJSON {
		result := installEnvelope{
			By: by, Argv: argv, DryRun: dryRun, Record: outcome.Record, RecordErr: outcome.RecordErr,
			Adopted: adopt, AdoptedRecordsRemoved: outcome.AdoptedRemoved, CLIs: actions,
		}
		if err := writeEnvelope(cmd, result, nil, defs.Warnings); err != nil {
			return err
		}
	} else {
		printInstallText(cmd, actions)
		if outcome.RecordErr != "" {
			fmt.Fprintf(cmd.ErrOrStderr(), "events: cannot record the registration in %s: %s\n", outcome.Record, outcome.RecordErr)
		}
	}
	if outcome.Failed || anyFailedAction(actions) {
		return &exitCodeError{toolkit.ExitGeneralError}
	}
	return nil
}

func validateAdoptList(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, tool := range in {
		if tool == "" || !events.ValidTool(tool) {
			return nil, envelope.Usage("--adopt %q is not a valid tool name (1-64 letters, digits, _ or -, starting with a letter, digit or _)", tool)
		}
		if tool == events.RelayTool {
			return nil, envelope.Usage("--adopt %q is invalid: gig is the relay target", tool)
		}
		if !seen[tool] {
			seen[tool] = true
			out = append(out, tool)
		}
	}
	return out, nil
}

func eventsRmCmd() *cobra.Command {
	var (
		by     string
		clisIn []string
		dryRun bool
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "rm [--by <tool>] [--cli C]... [--dry-run] [--json]",
		Short: "Remove gig's (or a tool's) lifecycle hooks from the agent CLIs' configs",
		Long: `Remove only the entries carrying the tool's mark (defaulting to gig's own
relay hooks when --by is omitted), leaving other tools' and the person's entries
untouched. Removal is not gated on the CLI being installed, so it works after
the CLI is gone. Without --cli it visits every CLI with events and deletes the
events.d/<tool>.yaml record; with --cli the record stays. A whole file gig owns
is deleted and its now-empty parent pruned; a file at gig's name that is not
owned is left untouched.

Exit codes: 0 success, 1 a target was refused, 2 usage error.`,
		Example: `  gig hooks rm
  gig hooks rm --by hexokit
  gig hooks rm --by hexokit --cli claude --dry-run`,
		Args:              usageArgs(cobra.NoArgs),
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("by") {
				if err := validateBy(by); err != nil {
					return err
				}
			} else {
				by = events.RelayTool
			}
			root, err := config.Root()
			if err != nil {
				return err
			}
			defs, err := loadDefinitions()
			if err != nil {
				return err
			}
			printWarnings(cmd, defs.Warnings)
			targets, skipped := resolveTargets(defs, clisIn, false)
			outcome := events.Remove(events.RemoveOptions{Root: root, By: by, All: defs.List(), CLIs: targets, DryRun: dryRun, Explicit: len(clisIn) > 0})
			actions := append(outcome.CLIs, skipped...)
			if asJSON {
				result := removeEnvelope{By: by, DryRun: dryRun, Record: outcome.Record, RecordRemoved: outcome.RecordRemoved, RecordError: outcome.RecordErr, CLIs: actions}
				if err := writeEnvelope(cmd, result, nil, defs.Warnings); err != nil {
					return err
				}
			} else {
				printRemoveText(cmd, actions)
				if outcome.RecordErr != "" {
					fmt.Fprintf(cmd.ErrOrStderr(), "events: cannot remove the registration %s: %s\n", outcome.Record, outcome.RecordErr)
				}
			}
			if outcome.Failed || anyFailedAction(actions) {
				return &exitCodeError{toolkit.ExitGeneralError}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&by, "by", "", "the installing tool's name (required)")
	cmd.Flags().StringArrayVar(&clisIn, "cli", nil, "remove only from this CLI (repeatable)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be removed without writing anything")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as a schema-1 JSON envelope")
	_ = cmd.RegisterFlagCompletionFunc("cli", completeCLIs)
	return cmd
}

type statusEnvelope struct {
	CLIs        []events.StatusRow        `json:"clis"`
	Subscribers []events.SubscriberStatus `json:"subscribers"`
}

type subscribeEnvelope struct {
	By             string   `json:"by"`
	Path           string   `json:"path"`
	Argv           []string `json:"argv"`
	Moments        []string `json:"moments"`
	CLIs           []string `json:"clis"`
	HooksInstalled bool     `json:"hooks_installed"`
}

type unsubscribeEnvelope struct {
	By      string `json:"by"`
	Path    string `json:"path"`
	Removed bool   `json:"removed"`
}

func validateSubscriberBy(by string) error {
	if err := validateBy(by); err != nil {
		return err
	}
	if by == events.RelayTool {
		return envelope.Usage("--by %q is reserved for gig's own relay", events.RelayTool)
	}
	return nil
}

func eventsSubscribeCmd() *cobra.Command {
	var (
		by        string
		momentsIn []string
		clisIn    []string
		asJSON    bool
	)
	cmd := &cobra.Command{
		Use:   "subscribe --by <tool> [--moments m1,m2] [--cli C]... [--json] -- <argv...>",
		Short: "Subscribe a tool to gig's normalized lifecycle event stream",
		Long: `Register a subscriber under ~/.config/gig/subscribers.d/<tool>.yaml to receive
normalized schema-1 JSON lifecycle events on stdin whenever gig's relay hook
fires. Managing subscribers never modifies any agent CLI configuration.

Exit codes: 0 success, 1 operational failure, 2 usage error.`,
		Example: `  gig hooks subscribe --by hexokit -- xk agent hook --gig-event
  gig hooks subscribe --by tu --moments turn_start,idle --cli claude -- tu hook`,
		Args:              requireDashArgv,
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSubscribe(cmd, args[cmd.ArgsLenAtDash():], by, momentsIn, clisIn, asJSON)
		},
	}
	cmd.Flags().StringVar(&by, "by", "", "the subscribing tool's name (required)")
	cmd.Flags().StringArrayVar(&momentsIn, "moments", nil, "moments to receive (comma-separated or repeatable)")
	cmd.Flags().StringArrayVar(&clisIn, "cli", nil, "CLIs to receive events from (repeatable)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as a schema-1 JSON envelope")
	_ = cmd.RegisterFlagCompletionFunc("cli", completeCLIs)
	_ = cmd.RegisterFlagCompletionFunc("moments", completeMoments)
	return cmd
}

func requireDashArgv(cmd *cobra.Command, args []string) error {
	if cmd.ArgsLenAtDash() < 0 {
		return envelope.Usage("a command is required after --")
	}
	if cmd.ArgsLenAtDash() > 0 {
		return envelope.Usage("unexpected argument %q before --; name CLIs with --cli", args[0])
	}
	return nil
}

func runSubscribe(cmd *cobra.Command, argv []string, by string, momentsIn, clisIn []string, asJSON bool) error {
	if err := validateSubscriberBy(by); err != nil {
		return err
	}
	if err := events.ValidateSubscriberArgv(argv); err != nil {
		return envelope.Usage("%v", err)
	}
	moments, err := events.ValidateMoments(momentsIn)
	if err != nil {
		return envelope.Usage("%v", err)
	}
	defs, err := loadDefinitions()
	if err != nil {
		return err
	}
	printWarnings(cmd, defs.Warnings)
	clisList, err := validateSubscribeCLIs(defs, clisIn)
	if err != nil {
		return err
	}
	root, err := config.Root()
	if err != nil {
		return err
	}
	sub := events.Subscriber{Tool: by, Argv: argv, Moments: moments, CLIs: clisList}
	if err := events.WriteSubscriber(root, by, sub); err != nil {
		return err
	}
	subPath := events.SubscriberPath(root, by)
	installed := events.RelayInstalled(root)
	if asJSON {
		return writeEnvelope(cmd, subscribeEnvelope{
			By: by, Path: subPath, Argv: argv, Moments: moments, CLIs: clisList, HooksInstalled: installed,
		}, nil, defs.Warnings)
	}
	if !installed {
		fmt.Fprintln(cmd.ErrOrStderr(), "note: gig relay hooks are not installed yet — run 'gig hooks install'")
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s: subscribed (%s)\n", by, subPath)
	return err
}

func validateSubscribeCLIs(defs *clis.Set, clisIn []string) ([]string, error) {
	if len(clisIn) == 0 {
		return []string{}, nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(clisIn))
	for _, name := range clisIn {
		if _, err := defs.Lookup(name); err != nil {
			return nil, withSuggestion(err, name, defs.Names())
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

func eventsUnsubscribeCmd() *cobra.Command {
	var (
		by     string
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "unsubscribe --by <tool> [--json]",
		Short: "Remove a tool's lifecycle event subscription",
		Long: `Delete ~/.config/gig/subscribers.d/<tool>.yaml without modifying any agent
CLI configuration. Exits 1 if <tool> is not subscribed.

Exit codes: 0 success, 1 not subscribed or operational failure, 2 usage error.`,
		Example:           `  gig hooks unsubscribe --by hexokit`,
		Args:              usageArgs(cobra.NoArgs),
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateSubscriberBy(by); err != nil {
				return err
			}
			root, err := config.Root()
			if err != nil {
				return err
			}
			removed, err := events.RemoveSubscriber(root, by)
			if err != nil {
				return err
			}
			if !removed {
				return fmt.Errorf("subscriber %q is not subscribed", by)
			}
			subPath := events.SubscriberPath(root, by)
			if asJSON {
				return writeEnvelope(cmd, unsubscribeEnvelope{By: by, Path: subPath, Removed: true}, nil, nil)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s: unsubscribed (%s)\n", by, subPath)
			return err
		},
	}
	cmd.Flags().StringVar(&by, "by", "", "the subscribing tool's name (required)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as a schema-1 JSON envelope")
	return cmd
}

func eventsEmitCmd() *cobra.Command {
	var (
		cli    string
		moment string
	)
	cmd := &cobra.Command{
		Use:                "emit --cli <cli> --moment <moment>",
		Short:              "Normalize and fan out a lifecycle hook event to subscribers",
		Hidden:             true,
		Args:               cobra.ArbitraryArgs,
		SilenceUsage:       true,
		SilenceErrors:      true,
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		RunE: func(cmd *cobra.Command, args []string) error {
			root, _ := config.Root()
			var lookupDef func(string) (*clis.Definition, error)
			if root != "" {
				if defs, err := clis.Load(root); err == nil {
					lookupDef = defs.Lookup
				}
			}
			events.Emit(events.EmitOptions{
				CLI:       cli,
				Moment:    moment,
				Stdin:     cmd.InOrStdin(),
				Root:      root,
				LookupDef: lookupDef,
			})
			return nil
		},
	}
	cmd.SetFlagErrorFunc(func(*cobra.Command, error) error { return nil })
	cmd.Flags().StringVar(&cli, "cli", "", "CLI name")
	cmd.Flags().StringVar(&moment, "moment", "", "lifecycle moment")
	return cmd
}

type installEnvelope struct {
	By                    string             `json:"by"`
	Argv                  []string           `json:"argv"`
	DryRun                bool               `json:"dry_run"`
	Record                string             `json:"record"`
	RecordErr             string             `json:"record_error,omitempty"`
	Adopted               []string           `json:"adopted,omitempty"`
	AdoptedRecordsRemoved []string           `json:"adopted_records_removed,omitempty"`
	CLIs                  []events.CLIAction `json:"clis"`
}

type removeEnvelope struct {
	By            string             `json:"by"`
	DryRun        bool               `json:"dry_run"`
	Record        string             `json:"record"`
	RecordRemoved bool               `json:"record_removed"`
	RecordError   string             `json:"record_error,omitempty"`
	CLIs          []events.CLIAction `json:"clis"`
}

func validateBy(by string) error {
	if by == "" {
		return envelope.Usage("--by is required")
	}
	if !events.ValidTool(by) {
		return envelope.Usage("--by %q is not a valid tool name (1-64 letters, digits, _ or -, starting with a letter, digit or _)", by)
	}
	return nil
}

// resolveTargets selects the CLIs install or rm visits. With --cli they are the
// named CLIs (installed or not); an unknown name or a CLI without events is a
// failed row for that CLI only — the other targets still run, and the command
// exits 1. Without --cli, install takes the installed CLIs with events and
// reports the rest as skipped; rm visits every CLI with events (removal is not
// gated on PATH) and yields one action per visited CLI.
func resolveTargets(defs *clis.Set, clisIn []string, install bool) (targets []*clis.Definition, skipped []events.CLIAction) {
	if len(clisIn) > 0 {
		seen := map[string]bool{}
		for _, name := range clisIn {
			if seen[name] {
				continue
			}
			seen[name] = true
			def, err := defs.Lookup(name)
			if err != nil {
				skipped = append(skipped, events.CLIAction{CLI: name, Action: events.ActionFailed, Error: withSuggestion(err, name, defs.Names()).Error()})
				continue
			}
			if !def.HasEvents() {
				skipped = append(skipped, events.CLIAction{CLI: name, Action: events.ActionFailed, Error: fmt.Sprintf("CLI %q has no lifecycle events", name)})
				continue
			}
			targets = append(targets, def)
		}
		return targets, skipped
	}
	for _, def := range defs.List() {
		if !def.HasEvents() {
			if install {
				skipped = append(skipped, events.CLIAction{CLI: def.Name, Action: events.ActionSkipped, Reason: "no lifecycle events"})
			}
			continue
		}
		if install && !launch.Installed(def) {
			skipped = append(skipped, events.CLIAction{CLI: def.Name, Action: events.ActionSkipped, Reason: "not installed"})
			continue
		}
		targets = append(targets, def)
	}
	return targets, skipped
}

func withSuggestion(err error, name string, names []string) error {
	if nearest, ok := suggest.Nearest(name, names); ok {
		return fmt.Errorf("%v%s", err, suggest.Clause(nearest))
	}
	return err
}

// anyFailedAction reports whether any row failed (an unknown --cli target is a
// failed row the batch still survives).
func anyFailedAction(actions []events.CLIAction) bool {
	for _, a := range actions {
		if a.Action == events.ActionFailed {
			return true
		}
	}
	return false
}

func printInstallText(cmd *cobra.Command, actions []events.CLIAction) {
	out := cmd.OutOrStdout()
	wrote := 0
	for _, a := range actions {
		switch a.Action {
		case events.ActionWritten:
			wrote++
			fmt.Fprintf(out, "%s: wrote %s (%d entries)\n", a.CLI, a.Path, len(a.Entries))
		case events.ActionUnchanged:
			wrote++
			fmt.Fprintf(out, "%s: unchanged (%s)\n", a.CLI, a.Path)
		case events.ActionWouldWrite:
			wrote++
			fmt.Fprintf(out, "%s: would write %s (%d entries)\n", a.CLI, a.Path, len(a.Entries))
			for _, e := range a.Entries {
				matcher := ""
				if e.Matcher != "" {
					matcher = " (" + e.Matcher + ")"
				}
				fmt.Fprintf(out, "  + %s%s → %s\n", e.Event, matcher, e.Moment)
			}
		case events.ActionFailed:
			fmt.Fprintf(cmd.ErrOrStderr(), "%s: failed: %s\n", a.CLI, a.Error)
		}
		if a.Note != "" && a.Action != events.ActionSkipped && a.Action != events.ActionFailed {
			fmt.Fprintf(cmd.ErrOrStderr(), "note: %s: %s\n", a.CLI, a.Note)
		}
	}
	if wrote == 0 {
		for _, a := range actions {
			if a.Action == events.ActionSkipped {
				fmt.Fprintf(cmd.ErrOrStderr(), "skipped %s: %s\n", a.CLI, a.Reason)
			}
		}
	}
}

func printRemoveText(cmd *cobra.Command, actions []events.CLIAction) {
	out := cmd.OutOrStdout()
	for _, a := range actions {
		switch a.Action {
		case events.ActionRemoved:
			fmt.Fprintf(out, "%s: removed %d entries from %s\n", a.CLI, a.Removed, a.Path)
		case events.ActionWouldRm:
			fmt.Fprintf(out, "%s: would remove %d entries from %s\n", a.CLI, a.Removed, a.Path)
		case events.ActionAbsent:
			// quiet: nothing of this tool's was there
		case events.ActionFailed:
			fmt.Fprintf(cmd.ErrOrStderr(), "%s: failed: %s\n", a.CLI, a.Error)
		}
	}
}
