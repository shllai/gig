package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/envelope"
	"github.com/sahil87/gig/internal/launch"
	"github.com/sahil87/gig/internal/mcp"
	"github.com/sahil87/gig/internal/render"
	"github.com/sahil87/gig/internal/toolkit"
)

func mcpCmd() *cobra.Command {
	var unused bool
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Install, remove and inspect MCP servers in agent CLIs' configs",
		Long: `Install, remove and inspect tool-owned MCP (Model Context Protocol) server
entries across agent CLIs' own configuration files.

Every entry gig mcp install writes carries an ownership mark (_gig_owner)
inside its own JSON object or TOML table, leaves user-authored and other tools'
servers untouched, refuses to clobber unmarked user-owned entries of the same
name, and is removed only for that tool by gig mcp rm. Environment variables
must be $NAME references or boolean toggles (never literal secrets), and gig
mcp ls reports env and header key names only.

Exit codes: 0 success, 1 operational failure, 2 usage error.`,
		Example: `  gig mcp ls
  gig mcp status
  gig mcp install --by hexokit linear --env LINEAR_API_KEY=$LINEAR_API_KEY -- npx -y linear-mcp
  gig mcp install --by hexokit remote --url https://mcp.example.com/sse
  gig mcp rm --by hexokit linear`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	cmd.Flags().BoolVar(&unused, "json", false, "")
	_ = cmd.Flags().MarkHidden("json")
	cmd.AddCommand(mcpLsCmd(), mcpStatusCmd(), mcpInstallCmd(), mcpRmCmd())
	return cmd
}

func mcpLsCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "ls [cli]",
		Short: "List MCP server configs and configured servers per CLI",
		Long: `List the installed agent CLIs that declare MCP configuration, in gig clis
order, with their installer format, config path and configured server summaries
(name, transport, owner, env keys and header keys). Secret env and header
values are never printed. With a CLI name, list that CLI whether or not it is
installed. An unknown CLI name is exit 1.

Exit codes: 0 success, 1 unknown CLI or no $HOME, 2 usage error.`,
		Example: `  gig mcp ls
  gig mcp ls claude --json`,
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
				def, err := defs.Lookup(args[0])
				if err != nil {
					return withSuggestion(err, args[0], defs.Names())
				}
				list = append(list, def)
			} else {
				for _, def := range defs.List() {
					if def.HasMCP() && launch.Installed(def) {
						list = append(list, def)
					}
				}
			}
			rows, err := mcp.ListRows(list, launch.Installed)
			if err != nil {
				return err
			}
			if asJSON {
				return writeEnvelope(cmd, rows, nil, defs.Warnings)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), render.MCPList(rows))
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the rows as a schema-1 JSON envelope")
	return cmd
}

func mcpStatusCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Report which tool-owned MCP servers are current, stale, dangling or missing",
		Long: `Report, per CLI, tool and server, whether marked MCP entries are present,
current (matching mcp.d/<tool>.yaml) and runnable (for stdio servers, whether
argv[0] resolves on PATH). Exits 1 when an installed CLI has a stale or
dangling row or an unreadable config.

Exit codes: 0 all current, 1 stale or dangling on an installed CLI, 2 usage error.`,
		Example: `  gig mcp status
  gig mcp status --json`,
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
			records, recordWarnings := mcp.ReadRecords(root)
			printWarnings(cmd, recordWarnings)
			var all []*clis.Definition
			for _, def := range defs.List() {
				if def.HasMCP() {
					all = append(all, def)
				}
			}
			rows, err := mcp.Status(mcp.StatusOptions{
				Root:      root,
				All:       all,
				Installed: launch.Installed,
				Records:   records,
			})
			if err != nil {
				return err
			}
			if asJSON {
				err = writeEnvelope(cmd, rows, nil, append(defs.Warnings, recordWarnings...))
			} else {
				_, err = fmt.Fprint(cmd.OutOrStdout(), render.MCPStatus(rows))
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
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the rows as a schema-1 JSON envelope")
	return cmd
}

func mcpInstallCmd() *cobra.Command {
	var (
		by       string
		clisIn   []string
		envFlags []string
		urlFlag  string
		dryRun   bool
		asJSON   bool
	)
	cmd := &cobra.Command{
		Use:   "install --by <tool> <name> [--cli C]... [--dry-run] [--env KEY=$REF]... [--json] (-- <argv...> | --url <url>)",
		Short: "Install a tool-owned MCP server into agent CLIs' configs",
		Long: `Install a stdio (-- <argv...>) or HTTP/SSE (--url <url>) MCP server into every
installed CLI that declares MCP config, or the CLIs named with --cli.

Each written entry embeds _gig_owner: <tool> inside its own object/table and
never overwrites an unmarked user-owned server or another tool's server of the
same name. Environment values (--env KEY=$REF) must be $NAME references or
boolean toggles (0, 1, true, false), never literal secrets.

Exit codes: 0 success, 1 target refused or unknown/non-MCP --cli, 2 usage error.`,
		Example: `  gig mcp install --by hexokit linear --env LINEAR_API_KEY=$LINEAR_API_KEY -- npx -y linear-mcp
  gig mcp install --by hexokit remote --cli claude --url https://mcp.example.com/sse`,
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			name, spec, err := parseMCPInstallArgs(cmd, args, by, urlFlag, envFlags)
			if err != nil {
				return err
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
			targets, skipped := resolveMCPTargets(defs, clisIn, name, true)
			outcome := mcp.Install(mcp.InstallOptions{
				Root:   root,
				By:     by,
				Name:   name,
				Spec:   spec,
				CLIs:   targets,
				DryRun: dryRun,
			})
			actions := append(outcome.CLIs, skipped...)
			if asJSON {
				result := mcpInstallEnvelope{
					By:        by,
					Name:      name,
					Spec:      spec,
					DryRun:    dryRun,
					Record:    outcome.Record,
					RecordErr: outcome.RecordErr,
					CLIs:      actions,
				}
				if err := writeEnvelope(cmd, result, nil, defs.Warnings); err != nil {
					return err
				}
			} else {
				printMCPInstallText(cmd, actions)
				if outcome.RecordErr != "" {
					fmt.Fprintf(cmd.ErrOrStderr(), "mcp: cannot record the registration in %s: %s\n", outcome.Record, outcome.RecordErr)
				}
			}
			if outcome.Failed || anyFailedMCPAction(actions) {
				return &exitCodeError{toolkit.ExitGeneralError}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&by, "by", "", "the installing tool's name (required)")
	cmd.Flags().StringArrayVar(&clisIn, "cli", nil, "install only into this CLI (repeatable)")
	cmd.Flags().StringArrayVar(&envFlags, "env", nil, "env var reference KEY=$NAME or toggle (stdio only, repeatable)")
	cmd.Flags().StringVar(&urlFlag, "url", "", "HTTP/SSE MCP server URL")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be written without writing anything")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as a schema-1 JSON envelope")
	_ = cmd.RegisterFlagCompletionFunc("cli", completeCLIs)
	return cmd
}

func mcpRmCmd() *cobra.Command {
	var (
		by     string
		clisIn []string
		dryRun bool
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "rm --by <tool> [<name>] [--cli C]... [--dry-run] [--json]",
		Short: "Remove tool-owned MCP servers from agent CLIs' configs",
		Long: `Remove only entries carrying _gig_owner == <tool>, leaving user-authored and
other tools' servers untouched. Without <name>, removes all servers owned by
<tool>. Removal is not gated on the CLI binary being installed on PATH.
Without --cli, updates or removes mcp.d/<tool>.yaml; with --cli the record stays.

Exit codes: 0 success, 1 target failed, 2 usage error.`,
		Example: `  gig mcp rm --by hexokit linear
  gig mcp rm --by hexokit`,
		Args:              usageArgs(cobra.MaximumNArgs(1)),
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateMCPBy(by); err != nil {
				return err
			}
			var name string
			if len(args) == 1 {
				name = args[0]
				if !mcp.ValidServerName(name) {
					return envelope.Usage("invalid server name %q (1-64 letters, digits, _, ., or -, starting with a letter, digit, or _)", name)
				}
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
			targets, skipped := resolveMCPTargets(defs, clisIn, name, false)
			outcome := mcp.Remove(mcp.RemoveOptions{
				Root:     root,
				By:       by,
				Name:     name,
				CLIs:     targets,
				DryRun:   dryRun,
				Explicit: len(clisIn) > 0,
			})
			actions := append(outcome.CLIs, skipped...)
			if asJSON {
				result := mcpRemoveEnvelope{
					By:            by,
					Name:          name,
					DryRun:        dryRun,
					Record:        outcome.Record,
					RecordRemoved: outcome.RecordRemoved,
					RecordError:   outcome.RecordErr,
					CLIs:          actions,
				}
				if err := writeEnvelope(cmd, result, nil, defs.Warnings); err != nil {
					return err
				}
			} else {
				printMCPRemoveText(cmd, actions)
				if outcome.RecordErr != "" {
					fmt.Fprintf(cmd.ErrOrStderr(), "mcp: cannot update the registration %s: %s\n", outcome.Record, outcome.RecordErr)
				}
			}
			if outcome.Failed || anyFailedMCPAction(actions) {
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

type mcpInstallEnvelope struct {
	By        string          `json:"by"`
	Name      string          `json:"name"`
	Spec      mcp.ServerSpec  `json:"spec"`
	DryRun    bool            `json:"dry_run"`
	Record    string          `json:"record"`
	RecordErr string          `json:"record_error,omitempty"`
	CLIs      []mcp.CLIAction `json:"clis"`
}

type mcpRemoveEnvelope struct {
	By            string          `json:"by"`
	Name          string          `json:"name,omitempty"`
	DryRun        bool            `json:"dry_run"`
	Record        string          `json:"record"`
	RecordRemoved bool            `json:"record_removed"`
	RecordError   string          `json:"record_error,omitempty"`
	CLIs          []mcp.CLIAction `json:"clis"`
}

func validateMCPBy(by string) error {
	if by == "" {
		return envelope.Usage("--by is required")
	}
	if !mcp.ValidTool(by) {
		return envelope.Usage("--by %q is not a valid tool name (1-64 letters, digits, _ or -, starting with a letter, digit or _)", by)
	}
	return nil
}

func parseMCPInstallArgs(cmd *cobra.Command, args []string, by, urlFlag string, envFlags []string) (string, mcp.ServerSpec, error) {
	if err := validateMCPBy(by); err != nil {
		return "", mcp.ServerSpec{}, err
	}
	dash := cmd.ArgsLenAtDash()
	beforeDash := args
	if dash >= 0 {
		beforeDash = args[:dash]
	}
	if len(beforeDash) == 0 {
		return "", mcp.ServerSpec{}, envelope.Usage("server name is required")
	}
	if len(beforeDash) > 1 {
		return "", mcp.ServerSpec{}, envelope.Usage("unexpected argument %q; expected a single server name before --", beforeDash[1])
	}
	name := beforeDash[0]
	if !mcp.ValidServerName(name) {
		return "", mcp.ServerSpec{}, envelope.Usage("invalid server name %q (1-64 letters, digits, _, ., or -, starting with a letter, digit, or _)", name)
	}

	hasDash := dash >= 0
	hasURL := cmd.Flags().Changed("url") || urlFlag != ""
	if hasDash && hasURL {
		return "", mcp.ServerSpec{}, envelope.Usage("specify either -- <argv...> or --url, not both")
	}
	if !hasDash && !hasURL {
		return "", mcp.ServerSpec{}, envelope.Usage("specify either -- <argv...> or --url <url>")
	}
	if hasURL {
		if len(envFlags) > 0 {
			return "", mcp.ServerSpec{}, envelope.Usage("--env cannot be used with --url")
		}
		validURL, err := mcp.ValidateURL(urlFlag)
		if err != nil {
			return "", mcp.ServerSpec{}, envelope.Usage("%v", err)
		}
		return name, mcp.ServerSpec{Transport: mcp.TransportHTTP, URL: validURL}, nil
	}

	argv := args[dash:]
	if err := mcp.ValidateArgv(argv); err != nil {
		return "", mcp.ServerSpec{}, envelope.Usage("%v", err)
	}
	envMap, err := mcp.ParseEnvFlags(envFlags)
	if err != nil {
		return "", mcp.ServerSpec{}, envelope.Usage("%v", err)
	}
	return name, mcp.ServerSpec{Transport: mcp.TransportStdio, Argv: argv, Env: envMap}, nil
}

func resolveMCPTargets(defs *clis.Set, clisIn []string, server string, install bool) (targets []*clis.Definition, skipped []mcp.CLIAction) {
	if len(clisIn) > 0 {
		seen := map[string]bool{}
		for _, cliName := range clisIn {
			if seen[cliName] {
				continue
			}
			seen[cliName] = true
			def, err := defs.Lookup(cliName)
			if err != nil {
				skipped = append(skipped, mcp.CLIAction{CLI: cliName, Server: server, Action: mcp.ActionFailed, Error: withSuggestion(err, cliName, defs.Names()).Error()})
				continue
			}
			if !def.HasMCP() {
				skipped = append(skipped, mcp.CLIAction{CLI: cliName, Server: server, Action: mcp.ActionFailed, Error: fmt.Sprintf("CLI %q has no MCP configuration", cliName)})
				continue
			}
			targets = append(targets, def)
		}
		return targets, skipped
	}
	for _, def := range defs.List() {
		if !def.HasMCP() {
			if install {
				skipped = append(skipped, mcp.CLIAction{CLI: def.Name, Server: server, Action: mcp.ActionSkipped, Reason: "no MCP configuration"})
			}
			continue
		}
		if install && !launch.Installed(def) {
			skipped = append(skipped, mcp.CLIAction{CLI: def.Name, Server: server, Action: mcp.ActionSkipped, Reason: "not installed"})
			continue
		}
		targets = append(targets, def)
	}
	return targets, skipped
}

func anyFailedMCPAction(actions []mcp.CLIAction) bool {
	for _, a := range actions {
		if a.Action == mcp.ActionFailed {
			return true
		}
	}
	return false
}

func printMCPInstallText(cmd *cobra.Command, actions []mcp.CLIAction) {
	out := cmd.OutOrStdout()
	wrote := 0
	for _, a := range actions {
		switch a.Action {
		case mcp.ActionWritten:
			wrote++
			fmt.Fprintf(out, "%s: wrote %s (%s)\n", a.CLI, a.Path, a.Server)
		case mcp.ActionUnchanged:
			wrote++
			fmt.Fprintf(out, "%s: unchanged (%s)\n", a.CLI, a.Path)
		case mcp.ActionWouldWrite:
			wrote++
			fmt.Fprintf(out, "%s: would write %s (%s)\n", a.CLI, a.Path, a.Server)
		case mcp.ActionFailed:
			fmt.Fprintf(cmd.ErrOrStderr(), "%s: failed: %s\n", a.CLI, a.Error)
		}
	}
	if wrote == 0 {
		for _, a := range actions {
			if a.Action == mcp.ActionSkipped {
				fmt.Fprintf(cmd.ErrOrStderr(), "skipped %s: %s\n", a.CLI, a.Reason)
			}
		}
	}
}

func printMCPRemoveText(cmd *cobra.Command, actions []mcp.CLIAction) {
	out := cmd.OutOrStdout()
	for _, a := range actions {
		switch a.Action {
		case mcp.ActionRemoved:
			fmt.Fprintf(out, "%s: removed %d entries from %s\n", a.CLI, a.Removed, a.Path)
		case mcp.ActionWouldRm:
			fmt.Fprintf(out, "%s: would remove %d entries from %s\n", a.CLI, a.Removed, a.Path)
		case mcp.ActionAbsent:
			// quiet: nothing owned by this tool was present
		case mcp.ActionFailed:
			fmt.Fprintf(cmd.ErrOrStderr(), "%s: failed: %s\n", a.CLI, a.Error)
		}
	}
}
