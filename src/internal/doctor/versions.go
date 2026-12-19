package doctor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/proc"
)

// CheckVersionPrefix names one installed CLI's version row, e.g. version:claude.
const CheckVersionPrefix = "version:"

// versionBudget bounds each version probe, as the toolkit's version standard
// bounds shll's own probe. The probes run concurrently, so doctor's total wait
// stays about this long. versionWaitDelay bounds draining the output pipes once
// the command itself has exited, so a helper it left behind cannot hold doctor.
const (
	versionBudget    = 2 * time.Second
	versionWaitDelay = 100 * time.Millisecond
	versionMaxOutput = 64 << 10 // bytes kept from each stream; more is discarded
)

var versionTokenRE = regexp.MustCompile(`[0-9]+(\.[0-9]+)+`)

// captureVersionChecks probes each installed definition that carries
// `verified`, concurrently, and returns the rows in definition order. It runs
// with the other path checks, before any roster hook.
func captureVersionChecks(defs []*clis.Definition, defaults map[string]definitionStart, execs map[executable]executableCheck) []Check {
	checks := make([]Check, len(defs))
	var wg sync.WaitGroup
	for i, def := range defs {
		start, ok := defaults[def.Name]
		if def.Verified == "" || !ok || start.err != nil {
			continue
		}
		if installed := execs[executable{def.Name, start.binary}]; installed.err != nil {
			continue
		}
		wg.Add(1)
		go func(i int, def *clis.Definition, binary string) {
			defer wg.Done()
			checks[i] = versionCheck(def, binary)
		}(i, def, start.binary)
	}
	wg.Wait()
	rows := make([]Check, 0, len(defs))
	for _, c := range checks {
		if c.Name != "" {
			rows = append(rows, c)
		}
	}
	return rows
}

func versionCheck(def *clis.Definition, startBinary string) Check {
	name := CheckVersionPrefix + def.Name
	argv := []string{startBinary, "--version"}
	if def.Process != nil {
		argv = def.Process.Version
	}
	installed, reason := probeVersion(argv)
	if reason != "" {
		return Check{name, Warn, fmt.Sprintf("could not read a version from %q: %s", strings.Join(argv, " "), reason)}
	}
	cmp := compareVersions(installed, def.Verified)
	if cmp > 0 {
		return Check{name, Warn, fmt.Sprintf("%s, newer than the verified %s", installed, def.Verified)}
	}
	detail := fmt.Sprintf("%s (verified %s)", installed, def.Verified)
	if cmp < 0 && hasUpgradeMethods(def) {
		detail += "; run gig clis upgrade " + def.Name
	}
	return Check{name, OK, detail}
}

func hasUpgradeMethods(def *clis.Definition) bool {
	if def.Install == nil {
		return false
	}
	return slices.ContainsFunc(def.Install.Methods, func(m clis.InstallMethod) bool {
		return len(m.Upgrade) > 0
	})
}

// probeVersion runs argv directly, with no shell and stdin /dev/null, in its
// own process group under the version budget. It reads the first version token
// from the first non-empty stdout line (per R11 § Reading at the output cap),
// falling back to stderr only when stdout is empty and untruncated, or returns
// a reason the version could not be read.
func probeVersion(argv []string) (version, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), versionBudget)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	proc.Isolate(cmd)
	cmd.WaitDelay = versionWaitDelay
	var stdout, stderr capped
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", fmt.Sprintf("timed out after %s", versionBudget)
	}
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		// The command itself exited; ErrWaitDelay means a helper kept a pipe
		// open and the bounded wait gave up on it.
	default:
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Sprintf("exited with status %d", proc.ExitStatus(exit.ProcessState))
		}
		return "", err.Error()
	}
	token, read := readVersion(stdout.String(), stdout.truncated)
	switch read {
	case readToken:
		return token, ""
	case readUnreliable:
		return "", versionCapReason()
	case readNoToken:
		return "", "no version in the output"
	}
	// stdout had no non-empty line and was not truncated: try stderr.
	token, read = readVersion(stderr.String(), stderr.truncated)
	switch read {
	case readToken:
		return token, ""
	case readUnreliable:
		return "", versionCapReason()
	default:
		return "", "no version in the output"
	}
}

// versionCapReason explains that the output cap stopped a reliable read.
func versionCapReason() string {
	return fmt.Sprintf("output exceeded %d KiB before a complete version line", versionMaxOutput>>10)
}

// capped keeps at most versionMaxOutput bytes while accepting every write, so
// a chatty version command cannot grow gig's memory. It records whether any
// bytes were dropped.
type capped struct {
	buf       bytes.Buffer
	truncated bool
}

func (c *capped) Write(p []byte) (int, error) {
	room := versionMaxOutput - c.buf.Len()
	if len(p) > room {
		c.buf.Write(p[:max(room, 0)])
		c.truncated = true
	} else {
		c.buf.Write(p)
	}
	return len(p), nil
}

func (c *capped) String() string { return c.buf.String() }

// versionRead classifies the first non-empty line of one captured stream, per
// R11 § Reading at the output cap.
type versionRead int

const (
	readMissing    versionRead = iota // no non-empty line; only possible untruncated
	readNoToken                       // first non-empty line is complete but has no token
	readUnreliable                    // truncated; the first non-empty line cannot be trusted
	readToken                         // an accepted token
)

// readVersion reads the first non-empty line of text, following R11's cap
// rules: a line is complete when it ends in a newline within the kept bytes,
// or when the stream was not truncated. A token on an incomplete line counts
// only when the kept bytes show where it ends. When truncation leaves the line
// unknown (only whitespace kept) or its end unproved, the read is unreliable.
func readVersion(text string, truncated bool) (token string, read versionRead) {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		loc := versionTokenRE.FindStringIndex(line)
		if !truncated || i < len(lines)-1 {
			if loc == nil {
				return "", readNoToken
			}
			return line[loc[0]:loc[1]], readToken
		}
		// The final line of a truncated stream may be a prefix of the real one.
		if loc == nil || !tokenEndsIn(line, loc[1]) {
			return "", readUnreliable
		}
		return line[loc[0]:loc[1]], readToken
	}
	if truncated {
		return "", readUnreliable // only whitespace was kept: the line is unknown
	}
	return "", readMissing
}

// tokenEndsIn reports whether the kept bytes prove a token ending at end is
// whole. The following byte must be present and must be neither a digit nor a
// '.' (a '.' could begin a numeric segment that was cut off, and a trailing
// '.' is not an end).
func tokenEndsIn(line string, end int) bool {
	if end >= len(line) {
		return false
	}
	next := line[end]
	if next == '.' {
		return end+1 < len(line) && !isASCIIDigit(line[end+1])
	}
	return !isASCIIDigit(next)
}

func isASCIIDigit(b byte) bool { return b >= '0' && b <= '9' }

// compareVersions compares dotted versions numerically per segment, missing
// segments counting as 0. Segments are compared as decimal strings, so a part
// wider than a machine integer cannot saturate to a false equality.
func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(as), len(bs)); i++ {
		if c := compareDecimal(segment(as, i), segment(bs, i)); c != 0 {
			return c
		}
	}
	return 0
}

// segment returns a canonical decimal: leading zeros removed, "" as "0".
func segment(parts []string, i int) string {
	if i >= len(parts) {
		return "0"
	}
	s := strings.TrimLeft(parts[i], "0")
	if s == "" {
		return "0"
	}
	return s
}

func compareDecimal(a, b string) int {
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return strings.Compare(a, b)
}
