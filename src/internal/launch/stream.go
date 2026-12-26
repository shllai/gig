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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode/utf8"

	"github.com/sahil87/gig/internal/acp"
	"github.com/sahil87/gig/internal/proc"
	"github.com/sahil87/gig/internal/resolve"
)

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

	procCtx, procCancel := context.WithCancel(context.Background())
	defer procCancel()
	turnCtx, gotSig, stopSignals := forwardSignalsToCancel(ctx)
	defer stopSignals()

	client, err := acp.Start(procCtx, s.path, s.argv, s.env, s.cwd)
	if err != nil {
		return emitACPErrorDone(sw, 1, err)
	}
	defer func() { _ = client.Close() }()

	return s.runACPSession(turnCtx, client, sw, gotSig, clientVersion, promptText)
}

func (s *StreamLaunch) runACPSession(turnCtx context.Context, client *acp.Client, sw *acp.StreamWriter, gotSig *atomic.Int32, clientVersion, promptText string) (int, error) {
	init, err := client.Initialize(turnCtx, clientVersion)
	if err != nil {
		return finishACPFailure(sw, client, gotSig, s.explainAuth(err))
	}
	sess, err := client.NewAuthenticatedSession(turnCtx, s.cwd, init.AuthMethods, s.decision.ACPAuth, s.env)
	if err != nil {
		return finishACPFailure(sw, client, gotSig, s.explainAuth(err))
	}
	if err := client.ConfigureSession(turnCtx, sess, acp.ConfigureOptions{
		Model:    s.decision.Model,
		Effort:   s.decision.Effort,
		Approval: s.decision.Approval,
	}); err != nil {
		return finishACPFailure(sw, client, gotSig, s.explainAuth(err))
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
		return finishACPFailure(sw, client, gotSig, s.explainAuth(err))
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

// explainAuth names what signs the CLI in when the agent refused err for
// missing authentication.
func (s *StreamLaunch) explainAuth(err error) error {
	if !acp.IsAuthRequired(err) {
		return err
	}
	var fixes []string
	if len(s.decision.Login) > 0 {
		fixes = append(fixes, "run `"+strings.Join(s.decision.Login, " ")+"`")
	}
	if keys := slices.Sorted(maps.Keys(s.decision.ACPAuth)); len(keys) > 0 {
		fixes = append(fixes, "set "+strings.Join(keys, " or ")+" in gig's environment")
	}
	if len(fixes) == 0 {
		return err
	}
	return fmt.Errorf("%w; %s is not signed in: %s", err, s.decision.CLI, strings.Join(fixes, " or "))
}

func forwardSignalsToCancel(ctx context.Context) (context.Context, *atomic.Int32, func()) {
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, forwarded...)
	turnCtx, turnCancel := context.WithCancel(ctx)
	gotSig := &atomic.Int32{}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case sig := <-signals:
				if syssig, ok := sig.(syscall.Signal); ok {
					gotSig.CompareAndSwap(0, int32(syssig))
				}
				turnCancel()
			case <-done:
				return
			}
		}
	}()
	return turnCtx, gotSig, func() {
		signal.Stop(signals)
		close(done)
		turnCancel()
	}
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
	argv, childIn, promptFeed, err := l.prepareChildPrompt(stdin, stderr, promptArg)
	if err != nil {
		return 0, err
	}

	sw := acp.NewStreamWriter(stdout)
	chunkWriter := &utf8StreamWriter{
		sw:    sw,
		ready: make(chan struct{}),
	}
	onStart := func() {
		_ = sw.Emit(acp.StreamEvent{
			Type:      acp.EventStart,
			CLI:       s.decision.CLI,
			Role:      s.decision.Role,
			Model:     s.decision.Model,
			Effort:    s.decision.Effort,
			Transport: acp.TransportCLI,
		})
		close(chunkWriter.ready)
	}

	cmd := &exec.Cmd{Path: l.Path, Args: argv, Env: l.Env, Stdin: childIn, Stdout: chunkWriter, Stderr: stderr}
	code, err := runAgent(cmd, promptFeed, onStart)
	if err != nil {
		return 0, err
	}
	chunkWriter.Flush()

	stopReason := acp.StopReasonEndTurn
	if code != 0 {
		stopReason = acp.StopReasonError
	}
	_ = sw.Emit(acp.StreamEvent{Type: acp.EventDone, ExitCode: &code, StopReason: stopReason})
	return code, nil
}

// utf8StreamWriter adapts acp.StreamWriter as an io.Writer that holds back
// incomplete trailing UTF-8 sequences until subsequent writes or Flush.
type utf8StreamWriter struct {
	mu      sync.Mutex
	sw      *acp.StreamWriter
	ready   chan struct{}
	pending []byte
}

func (w *utf8StreamWriter) Write(p []byte) (int, error) {
	<-w.ready
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending = append(w.pending, p...)
	ready, rem := splitCompleteUTF8(w.pending)
	if len(ready) > 0 {
		if err := w.sw.Emit(acp.StreamEvent{Type: acp.EventText, Text: string(ready)}); err != nil {
			return 0, err
		}
	}
	w.pending = append(w.pending[:0], rem...)
	return len(p), nil
}

func (w *utf8StreamWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.pending) > 0 {
		_ = w.sw.Emit(acp.StreamEvent{Type: acp.EventText, Text: string(w.pending)})
		w.pending = nil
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
