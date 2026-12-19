//go:build unix

package launch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"sync/atomic"
	"syscall"
	"unicode/utf8"

	"github.com/sahil87/gig/internal/acp"
	"github.com/sahil87/gig/internal/proc"
	"github.com/sahil87/gig/internal/resolve"
)

const streamChunkSize = 4096

// StreamLaunch is a prepared streaming run over either ACP or CLI fallback.
type StreamLaunch struct {
	transport string
	path      string
	argv      []string
	env       []string
	decision  resolve.Decision
	cwd       string
	cliLaunch *Launch
}

// Transport reports the selected streaming backend ("acp" or "cli").
func (s *StreamLaunch) Transport() string { return s.transport }

// Argv returns the resolved child command argv.
func (s *StreamLaunch) Argv() []string { return s.argv }

// Env returns the resolved child environment.
func (s *StreamLaunch) Env() []string { return s.env }

// PrepareStream selects ACP transport when acp.argv[0] is available on PATH
// and falls back transparently to headless CLI execution otherwise.
func PrepareStream(d resolve.Decision, extra, environ []string, cwd string) (*StreamLaunch, error) {
	if d.Can.ACP && len(d.Command.ACP) > 0 {
		acpPath, err := exec.LookPath(d.Command.ACP[0])
		if err == nil {
			merged := make(map[string]string, len(d.Env)+len(d.ACPEnv))
			maps.Copy(merged, d.Env)
			maps.Copy(merged, d.ACPEnv)
			env, envErr := Env(d.CLI, environ, merged)
			if envErr != nil {
				return nil, envErr
			}
			return &StreamLaunch{
				transport: acp.TransportACP,
				path:      acpPath,
				argv:      appendCopy(d.Command.ACP, extra...),
				env:       env,
				decision:  d,
				cwd:       cwd,
			}, nil
		}
		if errors.Is(err, exec.ErrDot) {
			return nil, fmt.Errorf("CLI %q runs %q, which resolves to the working directory; use an absolute path", d.CLI, d.Command.ACP[0])
		}
	}

	l, err := Prepare(d, Run, extra, environ)
	if err != nil {
		return nil, err
	}
	return &StreamLaunch{
		transport: acp.TransportCLI,
		path:      l.Path,
		argv:      l.Argv,
		env:       l.Env,
		decision:  d,
		cwd:       cwd,
		cliLaunch: l,
	}, nil
}

// Run executes the prepared streaming launch, emitting schema-1 NDJSON events
// to stdout and forwarding child stderr (in CLI mode) to stderr.
func (s *StreamLaunch) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, clientVersion string, promptArg *string) (int, error) {
	if s.transport == acp.TransportACP {
		return s.runACP(ctx, stdin, stdout, stderr, clientVersion, promptArg)
	}
	return s.runCLI(stdin, stdout, stderr, promptArg)
}

func (s *StreamLaunch) runACP(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, clientVersion string, promptArg *string) (int, error) {
	promptText, err := readPromptText(stdin, stderr, promptArg)
	if err != nil {
		return 0, err
	}
	sw := acp.NewStreamWriter(stdout)

	signals := make(chan os.Signal, 8)
	signal.Notify(signals, forwarded...)
	defer signal.Stop(signals)

	procCtx, procCancel := context.WithCancel(context.Background())
	defer procCancel()
	turnCtx, turnCancel := context.WithCancel(ctx)
	defer turnCancel()

	var gotSig atomic.Int32
	sigDone := make(chan struct{})
	go func() {
		for {
			select {
			case sig := <-signals:
				if syssig, ok := sig.(syscall.Signal); ok {
					gotSig.CompareAndSwap(0, int32(syssig))
				}
				turnCancel()
			case <-sigDone:
				return
			}
		}
	}()
	defer close(sigDone)

	client, err := acp.Start(procCtx, s.path, s.argv, s.env, s.cwd)
	if err != nil {
		return emitACPErrorDone(sw, 1, err)
	}
	defer func() { _ = client.Close() }()

	if _, err := client.Initialize(turnCtx, clientVersion); err != nil {
		return finishACPFailure(sw, client, &gotSig, err)
	}
	sess, err := client.NewSession(turnCtx, s.cwd)
	if err != nil {
		return finishACPFailure(sw, client, &gotSig, err)
	}
	if err := client.ConfigureSession(turnCtx, sess, acp.ConfigureOptions{
		Model:    s.decision.Model,
		Effort:   s.decision.Effort,
		Approval: s.decision.Approval,
	}); err != nil {
		return finishACPFailure(sw, client, &gotSig, err)
	}

	_ = sw.Emit(acp.StreamEvent{
		Type:      acp.EventStart,
		CLI:       s.decision.CLI,
		Role:      s.decision.Role,
		Model:     s.decision.Model,
		Effort:    s.decision.Effort,
		Transport: acp.TransportACP,
		SessionID: sess.SessionID,
	})

	res, err := client.Prompt(turnCtx, sess.SessionID, promptText, s.decision.Approval, func(ev acp.StreamEvent) {
		_ = sw.Emit(ev)
	})
	if err != nil {
		return finishACPFailure(sw, client, &gotSig, err)
	}
	_ = client.Close()

	stopReason := res.StopReason
	if stopReason == "" {
		stopReason = acp.StopReasonEndTurn
	}
	zero := 0
	_ = sw.Emit(acp.StreamEvent{Type: acp.EventDone, ExitCode: &zero, StopReason: stopReason})
	return 0, nil
}

func finishACPFailure(sw *acp.StreamWriter, client *acp.Client, gotSig *atomic.Int32, err error) (int, error) {
	_ = client.Close()
	if sig := syscall.Signal(gotSig.Load()); sig != 0 {
		code := proc.SignalExitStatus(sig)
		_ = sw.Emit(acp.StreamEvent{Type: acp.EventDone, ExitCode: &code, StopReason: acp.StopReasonCancelled})
		return code, nil
	}
	code := client.ExitCode()
	if code == 0 {
		code = 1
	}
	return emitACPErrorDone(sw, code, err)
}

func emitACPErrorDone(sw *acp.StreamWriter, code int, err error) (int, error) {
	_ = sw.Emit(acp.StreamEvent{Type: acp.EventError, Message: err.Error()})
	_ = sw.Emit(acp.StreamEvent{Type: acp.EventDone, ExitCode: &code, StopReason: acp.StopReasonError})
	return code, nil
}

func readPromptText(stdin io.Reader, stderr io.Writer, promptArg *string) (string, error) {
	if promptArg != nil {
		return *promptArg, nil
	}
	if stderr != nil && isTerminal(stdin) {
		fmt.Fprintln(stderr, stdinHint)
	}
	data, err := io.ReadAll(stdin)
	if err != nil {
		return "", fmt.Errorf("cannot read the prompt from stdin: %w", err)
	}
	return TrimPromptNewlines(string(data)), nil
}

func (s *StreamLaunch) runCLI(stdin io.Reader, stdout, stderr io.Writer, promptArg *string) (int, error) {
	l := s.cliLaunch
	if promptArg == nil && stderr != nil && isTerminal(stdin) {
		fmt.Fprintln(stderr, stdinHint)
	}
	argv := l.Argv
	childIn := stdin
	promptFeed := promptArg
	if l.readsPrompt {
		var prompt string
		if promptArg != nil {
			prompt = *promptArg
		} else {
			data, err := io.ReadAll(stdin)
			if err != nil {
				return 0, fmt.Errorf("cannot read the prompt from stdin: %w", err)
			}
			prompt = TrimPromptNewlines(string(data))
		}
		argv = RunArgv(l.Argv, nil, l.promptMode, prompt)
		childIn = nil
		promptFeed = nil
	}

	sw := acp.NewStreamWriter(stdout)
	_ = sw.Emit(acp.StreamEvent{
		Type:      acp.EventStart,
		CLI:       s.decision.CLI,
		Role:      s.decision.Role,
		Model:     s.decision.Model,
		Effort:    s.decision.Effort,
		Transport: acp.TransportCLI,
	})

	cmd := &exec.Cmd{Path: l.Path, Args: argv, Env: l.Env, Stdin: childIn, Stderr: stderr}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return 0, fmt.Errorf("cannot open stdout pipe: %w", err)
	}

	code, err := runStreamedCLI(cmd, stdoutPipe, promptFeed, sw)
	if err != nil {
		return 0, err
	}
	stopReason := acp.StopReasonEndTurn
	if code != 0 {
		stopReason = acp.StopReasonError
	}
	_ = sw.Emit(acp.StreamEvent{Type: acp.EventDone, ExitCode: &code, StopReason: stopReason})
	return code, nil
}

func runStreamedCLI(cmd *exec.Cmd, stdoutPipe io.ReadCloser, prompt *string, sw *acp.StreamWriter) (int, error) {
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

	signals := make(chan os.Signal, 8)
	signal.Notify(signals, forwarded...)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("cannot start %q: %w", cmd.Args[0], err)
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
		defer func() {
			writer.Close()
			<-fed
		}()
	}

	streamDone := make(chan struct{})
	go func() {
		defer close(streamDone)
		streamUTF8Chunks(stdoutPipe, sw)
	}()
	<-streamDone

	waitErr := cmd.Wait()
	close(done)
	return exitCode(cmd, waitErr)
}

func streamUTF8Chunks(r io.Reader, sw *acp.StreamWriter) {
	buf := make([]byte, streamChunkSize)
	var pending []byte
	for {
		n, err := r.Read(buf)
		if n > 0 {
			pending = append(pending, buf[:n]...)
			ready, rem := splitCompleteUTF8(pending)
			if len(ready) > 0 {
				_ = sw.Emit(acp.StreamEvent{Type: acp.EventText, Text: string(ready)})
			}
			pending = append(pending[:0], rem...)
		}
		if err != nil {
			if len(pending) > 0 {
				_ = sw.Emit(acp.StreamEvent{Type: acp.EventText, Text: string(pending)})
			}
			return
		}
	}
}

func splitCompleteUTF8(b []byte) (ready, rem []byte) {
	n := len(b)
	for i := 1; i < utf8.UTFMax && i <= n; i++ {
		start := n - i
		if utf8.RuneStart(b[start]) {
			if !utf8.FullRune(b[start:]) {
				return b[:start], b[start:]
			}
			break
		}
	}
	return b, nil
}
