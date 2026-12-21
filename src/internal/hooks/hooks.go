// Package hooks runs context providers (context hooks): commands a tool
// registers in ~/.config/gig/context.d/ (with fallback to legacy hooks.d/)
// that gig asks, on every lookup without --preset, "which preset applies
// here?". The hook prints a preset name; gig is neutral about who the caller
// is and what its context means (Constitution IV).
//
// A hook is a source like any other, so it is fail-open and fast
// (Constitution III): one that cannot start, fails, prints nonsense or takes
// longer than Timeout is skipped with a warning and never fails a lookup.
package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sahil87/gig/internal/presets"
	"github.com/sahil87/gig/internal/proc"
	"github.com/sahil87/gig/internal/roles"
)

// Limits on one hook run.
const (
	Timeout      = 300 * time.Millisecond // per hook, from start
	MaxOutput    = 64 << 10               // bytes of stdout read; more is invalid output
	MaxSourceLen = 200                    // characters of a hook's `source` text kept
	waitDelay    = 100 * time.Millisecond // bound on draining pipes once a hook is gone
)

// Answer is a hook's answer: the preset it named and its optional one-line
// `source` text, which shows in `gig who`.
type Answer struct {
	Hook   string
	Preset string
	Source string
}

// RecordKind describes the result of asking one hook.
type RecordKind string

const (
	RecordSilent    RecordKind = "silent"
	RecordNamed     RecordKind = "named"
	RecordUndefined RecordKind = "undefined"
	RecordFailed    RecordKind = "failed"
	RecordTimedOut  RecordKind = "timed-out"
)

// Record names the hook and keeps its answer or failure reason when present.
type Record struct {
	Answer
	Kind   RecordKind
	Reason string
}

// Outcome is what the hook stage decided. Winner is the first answer naming a
// usable preset; Undefined is the first answer naming a preset that is not
// defined, kept so `sources` can still show it. Warnings and Records are in
// run order.
type Outcome struct {
	Winner    *Answer
	Undefined *Answer
	Warnings  []string
	Records   []Record
}

// request is the one JSON object a hook reads on stdin.
type request struct {
	Role string `json:"role"`
	Cwd  string `json:"cwd"`
}

// Run asks each hook, in order, which preset applies for role from cwd, and
// stops at the first answer naming a preset for which usable returns true.
// Hooks run one after another with no cache.
func (s *Set) Run(role, cwd string, usable func(preset string) bool) Outcome {
	var out Outcome
	if len(s.Hooks) == 0 {
		return out
	}
	stdin, err := json.Marshal(request{role, cwd})
	if err != nil { // two strings cannot fail to encode
		return out
	}
	stdin = append(stdin, '\n')
	for _, h := range s.Hooks {
		record := h.ask(stdin)
		if record.Kind == RecordNamed && !usable(record.Preset) {
			record.Kind = RecordUndefined
		}
		out.Records = append(out.Records, record)
		switch record.Kind {
		case RecordNamed:
			out.Winner = &record.Answer
			return out
		case RecordUndefined:
			if out.Undefined == nil {
				out.Undefined = &record.Answer
			}
			out.Warnings = append(out.Warnings, fmt.Sprintf("hook %q names preset %q, which is not defined; skipped", h.Name, record.Preset))
		case RecordFailed:
			out.Warnings = append(out.Warnings, fmt.Sprintf("hook %q %s; skipped", h.Name, record.Reason))
		case RecordTimedOut:
			out.Warnings = append(out.Warnings, fmt.Sprintf("hook %q took longer than %v; skipped", h.Name, Timeout))
		}
	}
	return out
}

// ask runs the hook once and classifies the result before checking preset usability.
func (h Hook) ask(stdin []byte) Record {
	res := h.exec(stdin)
	record := Record{Answer: Answer{Hook: h.Name}, Kind: RecordFailed}
	switch {
	case res.startErr != nil:
		record.Reason = fmt.Sprintf("could not start: %v", res.startErr)
	case res.timedOut:
		record.Kind = RecordTimedOut
	case res.status != 0:
		record.Reason = fmt.Sprintf("exited with status %d", res.status)
	default:
		answer, verdict := parseAnswer(h.Name, res.stdout, res.overflow)
		switch {
		case answer != nil:
			record.Kind, record.Answer = RecordNamed, *answer
		case verdict == "":
			record.Kind = RecordSilent
		default:
			record.Reason = verdict
		}
	}
	return record
}

// Verdicts that make a hook's output unusable.
const (
	verdictInvalidOutput   = "printed invalid output"
	verdictInvalidPreset   = "answered an invalid preset name"
	verdictAmbiguousPreset = "answered both preset and builtin"
)

// parseAnswer reads a hook's stdout. A nil answer with an empty verdict means
// the hook had nothing to say; a verdict names why the output is unusable.
func parseAnswer(hook string, stdout []byte, overflow bool) (*Answer, string) {
	if overflow {
		return nil, verdictInvalidOutput
	}
	if len(bytes.TrimSpace(stdout)) == 0 {
		return nil, ""
	}
	dec := json.NewDecoder(bytes.NewReader(stdout))
	var obj map[string]json.RawMessage
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, verdictInvalidOutput
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) { // trailing data
		return nil, verdictInvalidOutput
	}
	var builtin *bool
	if raw, ok := obj["builtin"]; ok {
		if err := json.Unmarshal(raw, &builtin); err != nil || builtin == nil {
			return nil, verdictInvalidOutput
		}
	}
	var preset string
	if raw, ok := obj["preset"]; ok {
		var value *string
		if err := json.Unmarshal(raw, &value); err != nil || value == nil {
			return nil, verdictInvalidPreset
		}
		preset = *value
	}
	if builtin != nil && *builtin {
		if preset != "" {
			return nil, verdictAmbiguousPreset
		}
		preset = presets.Default
	}
	if preset == "" {
		return nil, ""
	}
	if !roles.ValidName(preset) {
		return nil, verdictInvalidPreset
	}
	return &Answer{Hook: hook, Preset: preset, Source: sourceText(obj["source"])}, ""
}

// sourceText is a hook's optional `source`: one line, at most MaxSourceLen
// characters; anything but a string is ignored.
func sourceText(raw json.RawMessage) string {
	var text string
	if len(raw) == 0 || json.Unmarshal(raw, &text) != nil {
		return ""
	}
	text = strings.NewReplacer("\r", " ", "\n", " ").Replace(text)
	if utf8.RuneCountInString(text) > MaxSourceLen {
		text = string([]rune(text)[:MaxSourceLen])
	}
	return text
}

// result is how one hook run ended.
type result struct {
	stdout   []byte
	overflow bool  // stdout was longer than MaxOutput
	status   int   // non-zero exit status
	startErr error // the hook could not be started
	timedOut bool
}

// exec runs the hook once, directly from its argv (PATH lookup, no shell),
// with gig's environment and working directory, stdin as given and stderr
// discarded. The run is bounded by Timeout, and by waitDelay beyond it for the
// pipes, so nothing the hook leaves behind can hold up a lookup.
func (h Hook) exec(stdin []byte) result {
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, h.Argv[0], h.Argv[1:]...)
	var out capped
	cmd.Stdin, cmd.Stdout = bytes.NewReader(stdin), &out
	cmd.Env = os.Environ()
	cmd.WaitDelay = waitDelay
	proc.Isolate(cmd)
	if err := cmd.Start(); err != nil {
		return result{startErr: err}
	}
	err := cmd.Wait()
	res := result{stdout: out.buf.Bytes(), overflow: out.over}
	var exitErr *exec.ExitError
	switch {
	case ctx.Err() != nil && err != nil:
		res.timedOut = true
	case errors.As(err, &exitErr):
		res.status = proc.ExitStatus(exitErr.ProcessState)
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		res.startErr = err
	}
	return res
}

// capped collects at most MaxOutput bytes and discards the rest while still
// accepting every write, so a chatty hook is not cut off by a broken pipe.
type capped struct {
	buf  bytes.Buffer
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := MaxOutput - c.buf.Len(); len(p) > room {
		c.over = true
		c.buf.Write(p[:room])
	} else {
		c.buf.Write(p)
	}
	return len(p), nil
}
