package models

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/sahil87/gig/internal/acp"
	"github.com/sahil87/gig/internal/clis"
)

const acpClientVersion = "gig"

func discoverACP(env environment) ([]Row, string, error) {
	if env.acp == nil || len(env.acp.Argv) == 0 {
		return nil, "", errors.New("acp discovery requires acp.argv")
	}
	if env.reaper != nil {
		if !env.reaper.Begin() {
			return nil, "", errStopped
		}
		defer env.reaper.End()
	}

	binPath, err := exec.LookPath(env.acp.Argv[0])
	if err != nil {
		return nil, "", fmt.Errorf("cannot find %q on PATH: %w", env.acp.Argv[0], err)
	}
	resolvedEnv, err := resolveACPEnv(env, os.Environ())
	if err != nil {
		return nil, "", err
	}

	timeout := env.timeout
	if timeout == 0 {
		timeout = DiscoveryTimeout
	}
	parent := env.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	cwd, err := os.Getwd()
	if err != nil {
		cwd = os.TempDir()
	}

	discovered, defaultID, err := probeACPModels(ctx, binPath, env.acp.Argv, resolvedEnv, env.acp.Auth, cwd, timeout)
	if err != nil {
		return nil, "", err
	}
	return toModelRows(discovered), defaultID, nil
}

func probeACPModels(ctx context.Context, binPath string, argv, resolvedEnv []string, auth map[string]string, cwd string, timeout time.Duration) ([]acp.DiscoveredModel, string, error) {
	client, err := acp.Start(ctx, binPath, argv, resolvedEnv, cwd)
	if err != nil {
		return nil, "", wrapACPTimeout(ctx, timeout, err)
	}
	defer func() { _ = client.Close() }()

	init, err := client.Initialize(ctx, acpClientVersion)
	if err != nil {
		return nil, "", wrapACPTimeout(ctx, timeout, err)
	}
	sess, err := client.NewAuthenticatedSession(ctx, cwd, init.AuthMethods, auth, resolvedEnv)
	if err != nil {
		return nil, "", wrapACPTimeout(ctx, timeout, err)
	}

	discovered, defaultID := acp.ExtractModels(sess)
	if len(discovered) == 0 {
		return nil, "", errors.New("acp discovery returned no models")
	}
	return discovered, defaultID, nil
}

func toModelRows(discovered []acp.DiscoveredModel) []Row {
	rows := make([]Row, 0, len(discovered))
	for _, m := range discovered {
		row := Row{
			ID:      m.ID,
			Label:   m.Label,
			Efforts: m.Efforts,
			Source:  SourceTool,
		}
		if m.ContextWindow > 0 {
			cw := m.ContextWindow
			row.ContextWindow = &cw
		}
		rows = append(rows, row)
	}
	return rows
}

func wrapACPTimeout(ctx context.Context, timeout time.Duration, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("timed out after %s", timeout)
	}
	return err
}

func resolveACPEnv(env environment, base []string) ([]string, error) {
	merged := make(map[string]string, len(env.cliEnv)+len(env.acp.Env))
	maps.Copy(merged, env.cliEnv)
	maps.Copy(merged, env.acp.Env)
	if len(merged) == 0 {
		return base, nil
	}

	names := make([]string, 0, len(merged))
	for name := range merged {
		names = append(names, name)
	}
	sort.Strings(names)

	lookup := env.lookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	values := make(map[string]string, len(names))
	for _, name := range names {
		rawVal := merged[name]
		if !clis.IsEnvRef(rawVal) {
			values[name] = rawVal
			continue
		}
		other := strings.TrimPrefix(rawVal, "$")
		val, ok := lookup(other)
		if !ok || val == "" {
			return nil, fmt.Errorf("CLI %q needs $%s (for %s), which is not set", env.cliName, other, name)
		}
		values[name] = val
	}

	out := make([]string, 0, len(base)+len(names))
	for _, entry := range base {
		k, _, _ := strings.Cut(entry, "=")
		if _, replaced := values[k]; !replaced {
			out = append(out, entry)
		}
	}
	for _, name := range names {
		out = append(out, name+"="+values[name])
	}
	return out, nil
}
