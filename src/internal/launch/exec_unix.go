//go:build unix

package launch

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/sahil87/gig/internal/proc"
)

// forwarded are the signals gig passes on to a child it waits for.
var forwarded = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

const stdinHint = "reading the prompt from stdin; end with Ctrl-D"

// Exec replaces the gig process with the agent. It returns only when the
// replacement failed; the agent keeps gig's PID, stdio and working directory.
func (l *Launch) Exec() error {
	if err := syscall.Exec(l.Path, l.Argv, l.Env); err != nil {
		return fmt.Errorf("cannot start %q: %w", l.Argv[0], err)
	}
	return nil
}

// Run starts the agent as a child, delivers the prompt per the definition's
// prompt mode, and returns the agent's exit code once it exits (128 plus the
// signal number when a signal killed it). The error is for gig's own
// failures: reading the prompt, starting the child. The child's stdout and
// stderr are the given writers, streamed; it runs in gig's working directory.
//
// A given Prompt is delivered verbatim. With a prompt from stdin, stdin mode
// connects it directly to the child. The argument and flag: modes read all of
// stdin first and trim trailing newlines before passing it in the arguments.
func (l *Launch) Run(stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	argv, childIn, promptFeed, err := l.prepareChildPrompt(stdin, stderr, l.Prompt)
	if err != nil {
		return 0, err
	}
	cmd := &exec.Cmd{Path: l.Path, Args: argv, Env: l.Env, Stdin: childIn, Stdout: stdout, Stderr: stderr}
	return runAgent(cmd, promptFeed, nil)
}

func (l *Launch) prepareChildPrompt(stdin io.Reader, stderr io.Writer, promptArg *string) (argv []string, childIn io.Reader, promptFeed *string, err error) {
	if promptArg == nil && stderr != nil && isTerminal(stdin) {
		fmt.Fprintln(stderr, stdinHint)
	}
	argv = l.Argv
	childIn = stdin
	promptFeed = promptArg
	if l.readsPrompt {
		var prompt string
		if promptArg != nil {
			prompt = *promptArg
		} else {
			data, readErr := io.ReadAll(stdin)
			if readErr != nil {
				return nil, nil, nil, fmt.Errorf("cannot read the prompt from stdin: %w", readErr)
			}
			prompt = TrimPromptNewlines(string(data))
		}
		argv = RunArgv(l.Argv, nil, l.promptMode, prompt)
		childIn = nil
		promptFeed = nil
	}
	return argv, childIn, promptFeed, nil
}

func runAgent(cmd *exec.Cmd, prompt *string, onStart func()) (int, error) {
	var reader, writer *os.File
	if prompt != nil {
		var err error
		reader, writer, err = os.Pipe()
		if err != nil {
			return 0, fmt.Errorf("cannot open a pipe for the prompt: %w", err)
		}
		defer reader.Close()
		defer writer.Close()
		cmd.Stdin = reader
	}

	// Subscribe before starting so no signal falls in the gap. A terminal's
	// Ctrl-C also reaches the child directly; it then sees the signal twice.
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, forwarded...)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("cannot start %q: %w", cmd.Args[0], err)
	}
	if onStart != nil {
		onStart()
	}
	done := make(chan struct{})
	go forward(signals, cmd.Process, done)
	if writer != nil {
		reader.Close()
		fed := make(chan struct{})
		go func(text string) {
			defer close(fed)
			defer writer.Close()
			_, _ = writer.WriteString(text)
		}(*prompt)
		// Wait can reap the agent without waiting for this feed. Closing the
		// writer interrupts a blocked write even if the read end is still open.
		defer func() {
			writer.Close()
			<-fed
		}()
	}
	err := cmd.Wait()
	close(done)
	return exitCode(cmd, err)
}

// isTerminal uses character-device mode and excludes the null device, which
// callers often use for a child with no input.
func isTerminal(input io.Reader) bool {
	file, ok := input.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err == nil && !os.SameFile(info, null)
}

// forward passes each received signal to the child until done is closed.
func forward(signals <-chan os.Signal, child *os.Process, done <-chan struct{}) {
	for {
		select {
		case sig := <-signals:
			_ = child.Signal(sig) // the child may have just exited
		case <-done:
			return
		}
	}
}

// exitCode turns Wait's outcome into the code gig exits with.
func exitCode(cmd *exec.Cmd, waitErr error) (int, error) {
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) {
		return 0, fmt.Errorf("waiting for %q: %w", cmd.Args[0], waitErr)
	}
	return proc.ExitStatus(cmd.ProcessState), nil
}
