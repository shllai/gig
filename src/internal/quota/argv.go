package quota

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/sahil87/gig/internal/proc"
)

const (
	maxArgvStdout = 1 << 20
	pipeWaitDelay = 100 * time.Millisecond
)

type argvQuotaPayload struct {
	Windows []Window `json:"windows"`
	ResetAt string   `json:"reset_at"`
	Note    string   `json:"note"`
}

type limitedWriter struct {
	buf   bytes.Buffer
	limit int
	over  bool
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.buf.Len() >= w.limit {
		w.over = true
		return len(p), nil
	}
	rem := w.limit - w.buf.Len()
	if len(p) > rem {
		w.buf.Write(p[:rem])
		w.over = true
		return len(p), nil
	}
	return w.buf.Write(p)
}

func checkArgv(ctx context.Context, cliName string, argv []string) Result {
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, argv[0], argv[1:]...)
	cmd.WaitDelay = pipeWaitDelay
	proc.Isolate(cmd)
	out := &limitedWriter{limit: maxArgvStdout}
	cmd.Stdout = out
	cmd.Stderr = io.Discard

	err := cmd.Run()
	if err != nil && !(errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 0) {
		return Result{
			CLI:       cliName,
			Available: false,
			Windows:   []Window{},
			Note:      argvErrorNote(probeCtx, err),
		}
	}
	if out.over {
		return Result{
			CLI:       cliName,
			Available: false,
			Windows:   []Window{},
			Note:      "quota output exceeded 1 MiB",
		}
	}
	var payload argvQuotaPayload
	if json.Unmarshal(out.buf.Bytes(), &payload) != nil {
		return Result{
			CLI:       cliName,
			Available: false,
			Windows:   []Window{},
			Note:      "invalid quota JSON",
		}
	}
	windows := make([]Window, 0, len(payload.Windows))
	for _, w := range payload.Windows {
		if strings.TrimSpace(w.Name) == "" {
			continue
		}
		windows = append(windows, w)
	}
	resetAt := payload.ResetAt
	if resetAt == "" {
		resetAt = earliestResetAt(windows)
	}
	return Result{
		CLI:       cliName,
		Available: true,
		Windows:   windows,
		ResetAt:   resetAt,
		Note:      payload.Note,
	}
}

func argvErrorNote(ctx context.Context, err error) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "quota command timed out"
	case errors.Is(err, exec.ErrNotFound), os.IsNotExist(err):
		return "not installed"
	default:
		return "quota command failed"
	}
}
