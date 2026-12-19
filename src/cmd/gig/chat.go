package main

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/chats"
	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/envelope"
	"github.com/sahil87/gig/internal/models"
	"github.com/sahil87/gig/internal/render"
	"github.com/sahil87/gig/internal/roles"
	"github.com/sahil87/gig/internal/suggest"
)

func chatCmd() *cobra.Command {
	var unused bool
	cmd := &cobra.Command{
		Use:   "chat",
		Short: "Locate, inspect, export and import the conversations an agent CLI keeps",
		Long: `Locate, inspect, export and import an agent CLI's conversations (chats).
Passive commands (path, ls, stats) never print conversation content; explicit
portability commands (export, export render, import) normalize, render and
transfer private snapshot bundles under gig's state home (Principle X).

A chat reference is <cli>:<id>, for example
claude:6f1c2a9e-0000-4000-8000-000000000001.

Exit codes: 0 success, 1 a chat, snapshot or CLI cannot be located, 2 usage error.`,
		Example: `  gig chat path claude:6f1c2a9e-0000-4000-8000-000000000001
  gig chat ls
  gig chat stats claude:6f1c2a9e-0000-4000-8000-000000000001
  gig chat export claude:6f1c2a9e-0000-4000-8000-000000000001
  gig chat import 261215-k8m2p4 --cli codex`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	// Hidden: lets `gig chat bogus --json` report the unknown command instead
	// of an unknown flag.
	cmd.Flags().BoolVar(&unused, "json", false, "")
	_ = cmd.Flags().MarkHidden("json")
	cmd.AddCommand(chatPathCmd(), chatLSCmd(), chatStatsCmd(), chatExportCmd(), chatImportCmd())
	return cmd
}

// lookupCLI resolves a CLI name, turning a failed lookup into an exit-2 usage
// error with a near-miss suggestion.
func lookupCLI(defs *clis.Set, name string) (*clis.Definition, error) {
	def, err := defs.Lookup(name)
	if err == nil {
		return def, nil
	}
	if nearest, ok := suggest.Nearest(name, defs.Names()); ok {
		return nil, envelope.Usage("%v%s", err, suggest.Clause(nearest))
	}
	return nil, envelope.Usage("%v", err)
}

// resolveChatReference runs the checks `chat path` and `chat stats` share, in
// order: the reference's shape and the hard id floor (usage errors, before any
// file is read), then the definitions, then the CLI lookup and the id's grammar.
// It returns the definition, the id and the definitions' warnings.
func resolveChatReference(cmd *cobra.Command, ref string) (*clis.Definition, string, []string, error) {
	cli, id, err := chats.ParseReference(ref)
	if err != nil {
		return nil, "", nil, err
	}
	// The structural checks need no definitions; they run before any
	// definition file is read.
	if err := chats.CheckToken(id); err != nil {
		return nil, "", nil, err
	}
	if !roles.ValidName(cli) {
		return nil, "", nil, envelope.Usage("invalid CLI name %q", cli)
	}
	defs, err := loadDefinitions()
	if err != nil {
		return nil, "", nil, err
	}
	printWarnings(cmd, defs.Warnings)
	def, err := lookupCLI(defs, cli)
	if err != nil {
		return nil, "", nil, err
	}
	return def, id, defs.Warnings, nil
}

func chatPathCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "path <cli>:<id>",
		Short: "Print where an agent CLI keeps one chat",
		Long: `Print the path of one chat. The reference is <cli>:<id>.

Checks run in this order: the reference's shape (colon, non-empty sides,
CLI-name syntax, the hard id floor) is a usage error (2) before any
filesystem access; then gig's
own configuration is read, and an unusable $HOME is exit 1; then the CLI
definitions are loaded, and an unknown CLI or an id failing the CLI's chat.id
grammar is a usage error (2) before any chat store is touched; then a CLI
without a chat locator is exit 1. An OpenCode chat has no per-chat file, so
gig runs OpenCode's own sanitizing export into a private file under its state
home and prints that path (kind export; valid for an hour).

Exit codes: 0 success, 1 the chat was not found, the CLI cannot locate chats or
gig's configuration cannot be read, 2 a malformed reference, unknown CLI or
invalid id.`,
		Example: `  gig chat path claude:6f1c2a9e-0000-4000-8000-000000000001
  gig chat path opencode:ses_000000000000AAAAAAAAAAAAAA --json`,
		Args:              usageArgs(cobra.ExactArgs(1)),
		ValidArgsFunction: firstArgCompletion(completeChatReferences),
		RunE: func(cmd *cobra.Command, args []string) error {
			def, id, warnings, err := resolveChatReference(cmd, args[0])
			if err != nil {
				return err
			}
			p, err := chats.Locate(def, id)
			if err != nil {
				return err
			}
			if asJSON {
				return writeEnvelope(cmd, p, nil, warnings)
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), p.Path)
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the path as a schema-1 JSON envelope")
	return cmd
}

const defaultChatLimit = 20

func chatLSCmd() *cobra.Command {
	var asJSON bool
	var cli, cwd string
	limit := defaultChatLimit
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List the recent chats across the agent CLIs",
		Long: `List chats newest first by file modification time. Rows carry the chat
reference, its path, the directory it was started in when the CLI records one,
the modification time and whether a live process still holds it (null when the
CLI gives no way to tell).

The default limit is 20. When rows were cut, the human output says so and the
JSON carries a warning. --cwd keeps only chats whose recorded directory equals
that directory (made absolute; null directories are excluded). An explicitly
empty --cwd= or --cli= is a usage error, not "no filter". A CLI that
exports rather than lists its chats (OpenCode) is skipped with a warning only
when it is installed or named; a CLI with no chat locator is not listed.

Exit codes: 0 success, 1 a named CLI cannot locate chats, 2 usage error.`,
		Example: `  gig chat ls
  gig chat ls --cwd .
  gig chat ls --cli claude --limit 5 --json`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 1 {
				return envelope.Usage("--limit must be at least 1")
			}
			// Filtering is decided by whether the flag was supplied, not by
			// whether its value is empty: an explicit --cwd= or --cli= is a
			// usage error, never a silent "no filter".
			flags := cmd.Flags()
			cliSet, cwdSet := flags.Changed("cli"), flags.Changed("cwd")
			if cwdSet && cwd == "" {
				return envelope.Usage("--cwd requires a directory")
			}
			if cliSet && cli == "" {
				return envelope.Usage("--cli requires an agent CLI name")
			}
			defs, err := loadDefinitions()
			if err != nil {
				return err
			}
			warnings := append([]string{}, defs.Warnings...)

			var cwdAbs string
			if cwdSet {
				cwdAbs, err = filepath.Abs(cwd)
				if err != nil {
					return fmt.Errorf("cannot resolve --cwd: %w", err)
				}
			}

			var chosen []*clis.Definition
			if cliSet {
				def, err := lookupCLI(defs, cli)
				if err != nil {
					return err
				}
				switch {
				case chats.Listable(def):
					chosen = append(chosen, def)
				case chats.Exporter(def):
					warnings = append(warnings, fmt.Sprintf("skipping %s: its chats are exported, not listed", cli))
				default:
					return fmt.Errorf("gig cannot locate %s chats", cli)
				}
			} else {
				for _, def := range defs.List() {
					switch {
					case chats.Listable(def):
						chosen = append(chosen, def)
					case chats.Exporter(def) && chats.ExportInstalled(def):
						warnings = append(warnings, fmt.Sprintf("skipping %s: its chats are exported, not listed", def.Name))
					}
				}
			}

			rows, truncated := chats.List(chosen, cwdAbs, limit)
			printWarnings(cmd, warnings)
			if truncated {
				warnings = append(warnings, fmt.Sprintf("showing the %d most recent chats; raise --limit to see more", limit))
			}
			if asJSON {
				return writeEnvelope(cmd, rows, nil, warnings)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), render.ChatList(rows, truncated, limit))
			return err
		},
	}
	cmd.Flags().StringVar(&cli, "cli", "", "list only this agent CLI")
	cmd.Flags().StringVar(&cwd, "cwd", "", "list only chats started in this directory")
	cmd.Flags().IntVar(&limit, "limit", defaultChatLimit, "maximum rows to return (at least 1)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the rows as a schema-1 JSON envelope")
	if err := cmd.RegisterFlagCompletionFunc("cli", completeCLIs); err != nil {
		panic(err)
	}
	return cmd
}

func chatStatsCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "stats <cli>:<id>",
		Short: "Print context occupancy and cumulative session stats for one chat",
		Long: `Print the context window the latest turn of one chat occupied (tokens used,
the window's capacity when known, output tokens, model, effort, generation speed
tps, and timestamp) plus cumulative session totals across all turns (turns,
input/output/cache tokens, duration, and estimated USD cost when determinable).
The reference is <cli>:<id>, checked in the order chat path checks it.

Regular transcripts up to 128 MiB are streamed line-by-line (larger files fall
back to a 2 MiB tail without session totals), decoding only token, model,
effort, cost and timing fields: gig never prints, copies or caches what the
conversation says (Principle X). used_tokens is the latest request's window, not
a session total; session holds cumulative totals. The JSON capacity_source is
reported for the session's own window, catalog for an exact model capacity, or
inferred for a predecessor or line default. cost_source is transcript for native
transcript cost, family_table for offline model-family estimates, or null when
unknown. A chat with no assistant turn yet, or whose last event was a
compaction, rollback or model change, has no current measurement.

Exit codes: 0 a measurement was found, 1 the chat was not found, the CLI cannot
locate chats or the chat has no current measurement, 2 a malformed reference,
unknown CLI or invalid id.`,
		Example: `  gig chat stats claude:6f1c2a9e-0000-4000-8000-000000000001
  gig chat stats pi:01a268a0-bbfd-77ea-ad8a-ce211267067f --json`,
		Args:              usageArgs(cobra.ExactArgs(1)),
		ValidArgsFunction: firstArgCompletion(completeChatReferences),
		RunE: func(cmd *cobra.Command, args []string) error {
			def, id, warnings, err := resolveChatReference(cmd, args[0])
			if err != nil {
				return err
			}
			stats, err := chats.ReadStats(def, id, models.ContextWindowFor)
			if err != nil {
				return err
			}
			if asJSON {
				return writeEnvelope(cmd, stats, nil, warnings)
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), render.ChatStats(stats))
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the statistics as a schema-1 JSON envelope")
	return cmd
}
