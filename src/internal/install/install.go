// Package install resolves and executes declarative package-manager install
// and upgrade commands for agent CLIs and their ACP adapters. It executes
// declared local argv directly with no shell and never makes network requests.
package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/proc"
)

// Actions supported by Resolve and Execute.
const (
	ActionInstall = "install"
	ActionUpgrade = "upgrade"
)

// Targets supported by Resolve.
const (
	TargetCLI = "cli"
	TargetACP = "acp"
)

// CheckTimeout bounds one install.methods[].check subprocess probe.
const CheckTimeout = 3 * time.Second

const pipeWaitDelay = 100 * time.Millisecond

// Options configures target and method resolution.
type Options struct {
	Action string // "install" or "upgrade"
	Method string // optional explicit manager override (--method)
	ACP    bool   // target acp_adapter instead of CLI (--acp)
	DryRun bool   // resolve without executing (--dry-run)
}

// Result describes a resolved (and optionally executed) install/upgrade command.
type Result struct {
	CLI      string   `json:"cli"`
	Target   string   `json:"target"`
	Binary   string   `json:"binary,omitempty"`
	Action   string   `json:"action"`
	Manager  string   `json:"manager"`
	Argv     []string `json:"argv"`
	DryRun   bool     `json:"dry_run"`
	ExitCode *int     `json:"exit_code,omitempty"`
}

// Resolve selects the target (CLI or ACP adapter) and an available package
// manager method for the requested action.
func Resolve(ctx context.Context, def *clis.Definition, opts Options) (Result, error) {
	if def == nil {
		return Result{}, errors.New("CLI definition is required")
	}
	target, binary, methods, err := selectTarget(def, opts.ACP)
	if err != nil {
		return Result{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Method != "" {
		return resolveExplicitMethod(ctx, def.Name, target, binary, methods, opts)
	}
	return resolveAutoMethod(ctx, def.Name, target, binary, methods, opts)
}

func selectTarget(def *clis.Definition, acp bool) (target, binary string, methods []clis.InstallMethod, err error) {
	if acp {
		if def.Install == nil || def.Install.ACPAdapter == nil {
			return "", "", nil, fmt.Errorf("CLI %q has no separate ACP adapter (ACP is native or not declared)", def.Name)
		}
		return TargetACP, def.Install.ACPAdapter.Binary, def.Install.ACPAdapter.Methods, nil
	}
	if def.Install == nil || len(def.Install.Methods) == 0 {
		return "", "", nil, fmt.Errorf("CLI %q declares no install methods", def.Name)
	}
	if def.Process != nil && def.Process.Binary != "" {
		binary = def.Process.Binary
	} else if len(def.Start) > 0 {
		binary = def.Start[0]
	}
	return TargetCLI, binary, def.Install.Methods, nil
}

func resolveExplicitMethod(ctx context.Context, cliName, target, binary string, methods []clis.InstallMethod, opts Options) (Result, error) {
	declared := make([]string, 0, len(methods))
	var matched *clis.InstallMethod
	for i := range methods {
		declared = append(declared, methods[i].Manager)
		if methods[i].Manager == opts.Method {
			matched = &methods[i]
		}
	}
	if matched == nil {
		return Result{}, fmt.Errorf("CLI %q has no %q method for %s %s (available: %s)", cliName, opts.Method, target, opts.Action, strings.Join(declared, ", "))
	}
	argv, err := actionArgvFor(*matched, opts.Action)
	if err != nil {
		return Result{}, err
	}
	if len(argv) == 0 {
		return Result{}, fmt.Errorf("method %q for CLI %q defines no %s command", matched.Manager, cliName, opts.Action)
	}
	if !methodAvailable(ctx, *matched, argv) {
		return Result{}, fmt.Errorf("install method %q is not available on PATH", matched.Manager)
	}
	return buildResult(cliName, target, binary, opts, matched.Manager, argv), nil
}

func resolveAutoMethod(ctx context.Context, cliName, target, binary string, methods []clis.InstallMethod, opts Options) (Result, error) {
	var candidates []clis.InstallMethod
	var declared []string
	for _, m := range methods {
		argv, err := actionArgvFor(m, opts.Action)
		if err != nil {
			return Result{}, err
		}
		if len(argv) > 0 {
			candidates = append(candidates, m)
			declared = append(declared, m.Manager)
		}
	}
	if len(candidates) == 0 {
		return Result{}, fmt.Errorf("CLI %q declares no %s methods", cliName, opts.Action)
	}
	for _, m := range candidates {
		argv, _ := actionArgvFor(m, opts.Action)
		if methodAvailable(ctx, m, argv) {
			return buildResult(cliName, target, binary, opts, m.Manager, argv), nil
		}
	}
	return Result{}, fmt.Errorf("no supported package manager found on PATH for %s %s (declared: %s)", cliName, opts.Action, strings.Join(declared, ", "))
}

func buildResult(cliName, target, binary string, opts Options, manager string, argv []string) Result {
	return Result{
		CLI:     cliName,
		Target:  target,
		Binary:  binary,
		Action:  opts.Action,
		Manager: manager,
		Argv:    slices.Clone(argv),
		DryRun:  opts.DryRun,
	}
}

func actionArgvFor(m clis.InstallMethod, action string) ([]string, error) {
	switch action {
	case ActionInstall:
		return m.Install, nil
	case ActionUpgrade:
		return m.Upgrade, nil
	default:
		return nil, fmt.Errorf("unknown install action %q", action)
	}
}

func methodAvailable(ctx context.Context, m clis.InstallMethod, actionArgv []string) bool {
	if len(m.Check) > 0 {
		if _, err := exec.LookPath(m.Check[0]); err != nil {
			return false
		}
		return runCheckArgv(ctx, m.Check)
	}
	probe := m.Manager
	if m.Manager == clis.InstallManagerScript || m.Manager == clis.InstallManagerBinary {
		if len(actionArgv) == 0 {
			return false
		}
		probe = actionArgv[0]
	}
	_, err := exec.LookPath(probe)
	return err == nil
}

func runCheckArgv(ctx context.Context, argv []string) bool {
	probeCtx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, argv[0], argv[1:]...)
	cmd.WaitDelay = pipeWaitDelay
	proc.Isolate(cmd)
	cmd.Stdin = nil
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	err := cmd.Run()
	if err == nil {
		return true
	}
	return errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 0
}

// Execute runs res.Argv directly without a shell, streaming stdout and stderr to
// the provided writers. Non-zero process exits are captured in res.ExitCode and
// returned with a nil error so callers can propagate the exit status.
func Execute(ctx context.Context, res Result, stdout, stderr io.Writer) (Result, error) {
	if len(res.Argv) == 0 || res.Argv[0] == "" {
		return res, errors.New("install command argv is empty")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, res.Argv[0], res.Argv[1:]...)
	proc.Isolate(cmd)
	cmd.Stdin = nil
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err := cmd.Run()
	if err == nil {
		code := 0
		res.ExitCode = &code
		return res, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code := proc.ExitStatus(exitErr.ProcessState)
		res.ExitCode = &code
		return res, nil
	}
	return res, err
}
