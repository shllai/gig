// Package auth evaluates non-secret authentication readiness for agent CLIs.
// It never opens credential files, returns env values, or captures subprocess
// output (Constitution VII), and is never called on the resolve path
// (Constitution III).
package auth

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/proc"
)

// Auth readiness statuses.
const (
	StatusReady           = "ready"
	StatusUnauthenticated = "unauthenticated"
	StatusNotInstalled    = "not_installed"
	StatusUnknown         = "unknown"
)

// Auth check methods that produced a ready result.
const (
	MethodEnv  = "env"
	MethodFile = "file"
	MethodArgv = "argv"
)

// CheckTimeout bounds one auth.check.argv subprocess probe.
const CheckTimeout = 3 * time.Second

const pipeWaitDelay = 100 * time.Millisecond

// Result is one CLI's authentication readiness row.
type Result struct {
	CLI       string   `json:"cli"`
	Installed bool     `json:"installed"`
	Status    string   `json:"status"`
	Method    string   `json:"method,omitempty"`
	Login     []string `json:"login,omitempty"`
}

// CheckAll evaluates auth readiness for each definition concurrently and
// returns results in the same order as defs.
func CheckAll(ctx context.Context, defs []*clis.Definition, installed func(*clis.Definition) bool) []Result {
	results := make([]Result, len(defs))
	if len(defs) == 0 {
		return results
	}
	var wg sync.WaitGroup
	wg.Add(len(defs))
	for i, def := range defs {
		go func(idx int, d *clis.Definition) {
			defer wg.Done()
			results[idx] = CheckOne(ctx, d, installed)
		}(i, def)
	}
	wg.Wait()
	return results
}

// CheckOne evaluates auth readiness for a single CLI definition in fast-first
// order: installed check -> env -> file (os.Stat regular size > 0) -> argv
// (exit code only, 3s timeout, io.Discard).
func CheckOne(ctx context.Context, def *clis.Definition, installed func(*clis.Definition) bool) Result {
	res := Result{CLI: def.Name, Installed: true}
	if def.Auth != nil && len(def.Auth.Login) > 0 {
		res.Login = slices.Clone(def.Auth.Login)
	}
	if installed == nil || !installed(def) {
		res.Installed = false
		res.Status = StatusNotInstalled
		return res
	}
	if def.Auth == nil || def.Auth.Check == nil || (len(def.Auth.Check.Files) == 0 && len(def.Auth.Check.Env) == 0 && len(def.Auth.Check.Argv) == 0) {
		res.Status = StatusUnknown
		return res
	}
	chk := def.Auth.Check
	for _, name := range chk.Env {
		if os.Getenv(name) != "" {
			res.Status, res.Method = StatusReady, MethodEnv
			return res
		}
	}
	if hasReadyFile(chk.Files) {
		res.Status, res.Method = StatusReady, MethodFile
		return res
	}
	if len(chk.Argv) > 0 && runAuthArgv(ctx, chk.Argv) {
		res.Status, res.Method = StatusReady, MethodArgv
		return res
	}
	res.Status = StatusUnauthenticated
	if chk.Inconclusive {
		res.Status = StatusUnknown
	}
	return res
}

func hasReadyFile(files []string) bool {
	for _, entry := range files {
		expanded, err := clis.ExpandSkillDir(entry)
		if err != nil {
			continue
		}
		info, err := os.Stat(expanded)
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			return true
		}
	}
	return false
}

func runAuthArgv(ctx context.Context, argv []string) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, argv[0], argv[1:]...)
	cmd.WaitDelay = pipeWaitDelay
	proc.Isolate(cmd)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	err := cmd.Run()
	if err == nil {
		return true
	}
	return errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 0
}
