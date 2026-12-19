package main

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/launch"
)

func runCmd(complete completionFunc) *cobra.Command {
	var req lookupRequest
	var stream bool
	cmd := &cobra.Command{
		Use:   "run [role] [prompt] [-- args...]",
		Short: "Run the agent that plays a role here on a prompt",
		Long: `Run the agent that plays a role here in headless mode. The role defaults
to session. To give a prompt argument, name the role first. gig passes the
prompt argument as given and skips stdin. To read the prompt from stdin,
omit the prompt argument. Send a prompt that begins with - on stdin.

gig looks the role up exactly as "gig who" does, context hooks included
(unless --preset is given), then runs the CLI's headless command in the
current directory and passes through its stdout, stderr and exit code.
Everything after -- is appended to the agent's arguments before the prompt.

` + lookupRoleHelp + `

The CLI definition's prompt mode controls delivery. stdin sends the prompt on
the agent's stdin. argument passes it as the last argument. flag:<name> appends
<name> followed by the prompt. In argument and flag:<name> modes, the agent's
stdin is empty, and gig strips trailing newlines from prompts read from stdin.
A CLI with no headless form exits 1 before reading stdin.

When the prompt comes from a terminal, gig first prints
  reading the prompt from stdin; end with Ctrl-D
on stderr.

gig runs the CLI directly, not through a shell, and from your PATH. From a
non-interactive caller that needs your shell's rc exports, run gig under
"$SHELL -i -c". A CLI definition's env references (NAME: "$OTHER") are read
from your environment; one that is unset is an error that names it. gig prints
nothing to stdout itself, warnings go to stderr, and --json only shapes gig's
own failures, which happen before the agent starts: an agent that fails
produces no gig error line and no envelope. gig forwards SIGINT, SIGTERM,
SIGHUP and SIGQUIT to the agent and exits when it does.

With --stream, gig emits flushed schema-1 NDJSON events on stdout (start,
thought, text, tool_start, tool_end, usage, done, error). When the CLI declares
acp.argv and its binary is on PATH, gig drives the turn over ACP (transport:
"acp"); otherwise gig falls back transparently to the headless run command
(transport: "cli").

Exit codes: the agent's own (128 plus the signal number if a signal killed it);
1 unknown preset or CLI, no headless form, a binary not on PATH, an unset env
reference or no $HOME; 2 usage error.`,
		Example: `  gig run fast "summarise the diff"
  echo "summarise the diff" | gig run fast
  gig run worker --stream "summarise the diff"
  gig run review -p claude-codex-kimi < prompt.md
  gig run worker -c codex -- --skip-git-repo-check < prompt.md`,
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: complete,
		RunE: func(cmd *cobra.Command, args []string) error {
			role, prompt, extra, err := launchArgs(cmd, args, 2)
			if err != nil {
				return err
			}
			out, _, err := req.resolve(cmd, role)
			if err != nil {
				return err
			}
			if stream {
				cwd, cwdErr := os.Getwd()
				if cwdErr != nil {
					cwd = os.TempDir()
				}
				sl, err := launch.PrepareStream(out.Decision, extra, os.Environ(), cwd)
				if err != nil {
					return err
				}
				ping := startPing()
				code, err := sl.Run(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr(), version, prompt)
				ping.wait()
				if err != nil {
					return err
				}
				if code != 0 {
					return &exitCodeError{code}
				}
				return nil
			}
			l, err := launch.Prepare(out.Decision, launch.Run, extra, os.Environ())
			if err != nil {
				return err
			}
			l.Prompt = prompt
			// The use is recorded beside the agent, which starts without
			// waiting for it. The wait after the run is at most 300 ms.
			ping := startPing()
			code, err := l.Run(cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
			ping.wait()
			if err != nil {
				return err
			}
			if code != 0 {
				return &exitCodeError{code}
			}
			return nil
		},
	}
	req.addFlags(cmd, "launch", launchJSONUsage)
	cmd.Flags().BoolVar(&stream, "stream", false, "emit structured schema-1 NDJSON events on stdout (ACP when available, CLI fallback otherwise)")
	return cmd
}
