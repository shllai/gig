package events

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/proc"
)

const (
	// MaxEmitStdin bounds raw hook payload reads from stdin (1 MiB).
	MaxEmitStdin = 1 << 20
	// HookDisabledEnv suppresses hook relay execution when non-empty.
	HookDisabledEnv = "GIG_HOOKS_DISABLED"

	emitTimeout      = 5 * time.Second
	emitWaitDelay    = 100 * time.Millisecond
	maxAncestorDepth = 6
	observedAtFormat = "2006-01-02T15:04:05.000Z"
	cancelReasonUser = "USER_CANCELED"
)

// NormalizedEvent is the schema-1 JSON payload delivered on subscriber stdin.
type NormalizedEvent struct {
	Schema     int            `json:"schema"`
	CLI        string         `json:"cli"`
	Moment     string         `json:"moment"`
	SessionID  string         `json:"session_id"`
	Chat       string         `json:"chat"`
	Source     string         `json:"source"`
	MidTurn    bool           `json:"mid_turn"`
	Idle       bool           `json:"idle"`
	Cancelled  bool           `json:"cancelled"`
	PID        *int           `json:"pid"`
	ObservedAt string         `json:"observed_at"`
	Raw        map[string]any `json:"raw,omitempty"`
}

// EmitOptions configures one stateless `gig hooks emit` execution.
type EmitOptions struct {
	CLI       string
	Moment    string
	Stdin     io.Reader
	Root      string
	LookupDef func(string) (*clis.Definition, error)
	Now       func() time.Time
	EnvLookup func(string) string
}

type procInfo struct {
	ppid    int
	comm    string
	cmdline []string
}

// Emit normalizes one hook payload and fans it out concurrently to all
// matching subscribers. It is fail-open and never returns an error.
func Emit(o EmitOptions) {
	envGet := o.EnvLookup
	if envGet == nil {
		envGet = os.Getenv
	}
	if envGet(HookDisabledEnv) != "" {
		return
	}
	root := o.Root
	if root == "" {
		var err error
		root, err = config.Root()
		if err != nil || root == "" {
			return
		}
	}
	subs, _ := ReadSubscribers(root)
	matched := matchingSubscribers(subs, o.CLI, o.Moment)
	if len(matched) == 0 {
		return
	}
	var def *clis.Definition
	if o.LookupDef != nil {
		def, _ = o.LookupDef(o.CLI)
	}
	if def != nil && def.Events != nil && def.Events.DisableEnv != "" && envGet(def.Events.DisableEnv) != "" {
		return
	}

	var rawBytes []byte
	if o.Stdin != nil {
		rawBytes, _ = io.ReadAll(io.LimitReader(o.Stdin, MaxEmitStdin))
	}
	var pid *int
	if def != nil {
		pid = ResolveAncestorPID(def.Process)
	}
	nowFn := o.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	ev := NormalizeEvent(o.CLI, o.Moment, rawBytes, def, pid, nowFn())
	payload, err := json.Marshal(ev)
	if err != nil {
		return
	}
	payload = append(payload, '\n')
	fanOutSubscribers(matched, payload)
}

func matchingSubscribers(subs []Subscriber, cli, moment string) []Subscriber {
	var matched []Subscriber
	for _, sub := range subs {
		if len(sub.CLIs) > 0 && !slices.Contains(sub.CLIs, cli) {
			continue
		}
		if len(sub.Moments) > 0 && !slices.Contains(sub.Moments, moment) {
			continue
		}
		matched = append(matched, sub)
	}
	return matched
}

func fanOutSubscribers(subs []Subscriber, payload []byte) {
	var wg sync.WaitGroup
	wg.Add(len(subs))
	for _, sub := range subs {
		go func(argv []string) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), emitTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
			cmd.WaitDelay = emitWaitDelay
			proc.Isolate(cmd)
			cmd.Stdin = bytes.NewReader(payload)
			cmd.Stdout = io.Discard
			cmd.Stderr = io.Discard
			_ = cmd.Run()
		}(sub.Argv)
	}
	wg.Wait()
}

// NormalizeEvent builds a schema-1 NormalizedEvent from raw stdin JSON bytes
// and the CLI definition. Invalid/empty/non-object stdin omits raw.
func NormalizeEvent(cli, moment string, stdin []byte, def *clis.Definition, pid *int, now time.Time) NormalizedEvent {
	var raw map[string]any
	if len(bytes.TrimSpace(stdin)) > 0 {
		var parsed map[string]any
		if err := json.Unmarshal(stdin, &parsed); err == nil && parsed != nil {
			raw = parsed
		}
	}

	var payloadSpec *clis.EventPayload
	if def != nil && def.Events != nil {
		payloadSpec = def.Events.Payload
	}

	sessionID := ""
	if payloadSpec != nil && payloadSpec.ChatField != "" && raw != nil {
		if s, ok := raw[payloadSpec.ChatField].(string); ok {
			sessionID = s
		}
	}
	chat := ""
	if sessionID != "" && def != nil && def.ChatIDMatches(sessionID) {
		chat = cli + ":" + sessionID
	}
	source := ""
	if raw != nil {
		if s, ok := raw["source"].(string); ok {
			source = s
		}
	}
	midTurn := moment == clis.MomentSessionStart && source != "" && payloadSpec != nil && slices.Contains(payloadSpec.MidTurnSources, source)

	idle := false
	if moment == clis.MomentIdle {
		if payloadSpec != nil && payloadSpec.IdleField != "" {
			if raw != nil {
				idle, _ = raw[payloadSpec.IdleField].(bool)
			}
		} else {
			idle = true
		}
	}

	cancelled := false
	if raw != nil {
		if reason, ok := raw["terminationReason"].(string); ok && reason == cancelReasonUser {
			cancelled = true
		}
	}

	return NormalizedEvent{
		Schema:     1,
		CLI:        cli,
		Moment:     moment,
		SessionID:  sessionID,
		Chat:       chat,
		Source:     source,
		MidTurn:    midTurn,
		Idle:       idle,
		Cancelled:  cancelled,
		PID:        pid,
		ObservedAt: now.UTC().Format(observedAtFormat),
		Raw:        raw,
	}
}

// ResolveAncestorPID walks up to maxAncestorDepth ancestors starting from
// os.Getppid() and returns the first PID matching p, or nil when undetermined.
func ResolveAncestorPID(p *clis.Process) *int {
	return resolveAncestorPID(os.Getppid(), p, readProcInfo)
}

func resolveAncestorPID(startPID int, p *clis.Process, read func(int) (procInfo, bool)) *int {
	if p == nil || p.Binary == "" {
		return nil
	}
	pid := startPID
	visited := map[int]bool{}
	for depth := 0; depth < maxAncestorDepth; depth++ {
		if pid <= 1 || visited[pid] {
			break
		}
		visited[pid] = true
		info, ok := read(pid)
		if !ok {
			break
		}
		if matchProcess(info, p) {
			matched := pid
			return &matched
		}
		pid = info.ppid
	}
	return nil
}

func matchProcess(info procInfo, p *clis.Process) bool {
	if info.comm != "" {
		if len(p.Comm) > 0 && slices.Contains(p.Comm, info.comm) {
			return true
		}
		if info.comm == p.Binary {
			return true
		}
	}
	if len(info.cmdline) > 0 && filepath.Base(info.cmdline[0]) == p.Binary {
		return true
	}
	if p.Host != "" && info.comm == p.Host {
		if len(info.cmdline) > 1 && filepath.Base(info.cmdline[1]) == p.Binary {
			return true
		}
	}
	return false
}
