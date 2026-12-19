package doctor

import (
	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/hooks"
	"github.com/sahil87/gig/internal/launch"
	"github.com/sahil87/gig/internal/presets"
	"github.com/sahil87/gig/internal/resolve"
	"github.com/sahil87/gig/internal/roles"
)

type executable struct {
	cli, binary string
}

type executableCheck struct {
	path string
	err  error
}

type definitionStart struct {
	binary string
	err    error
}

// PathChecks holds filesystem observations taken before any roster hook runs.
type PathChecks struct {
	location    []Check
	files       []Check
	definitions []*clis.Definition
	defaults    map[string]definitionStart
	executables map[executable]executableCheck
	versions    []Check
	events      []Check
	mcp         []Check
}

// CapturePathChecks probes the configuration and every executable the report
// may need. Hooks may change paths while choosing a preset.
func CapturePathChecks(root, cwd string, cwdErr error, defs *clis.Set, ps *presets.Set, registry *roles.Registry, hookSet *hooks.Set) PathChecks {
	checks := PathChecks{
		location:    []Check{ConfigRoot(root, nil)},
		files:       configurationChecks(cwd, defs, ps, registry, hookSet),
		definitions: defs.List(),
		defaults:    make(map[string]definitionStart),
		executables: make(map[executable]executableCheck),
	}
	for _, hook := range hookSet.Hooks {
		checks.files = append(checks.files, hookCheck(hook))
	}
	checks.files = append(checks.files, modelCache())
	for _, def := range checks.definitions {
		start, err := def.StartForInstallCheck(cwd)
		if err != nil {
			checks.defaults[def.Name] = definitionStart{err: err}
			continue
		}
		checks.defaults[def.Name] = definitionStart{binary: checks.probeExecutable(def.Name, start)}
	}
	checks.versions = captureVersionChecks(checks.definitions, checks.defaults, checks.executables)
	checks.events = captureEventsChecks(root, checks.definitions)
	checks.mcp = captureMCPChecks(root, checks.definitions)
	if cwdErr == nil {
		checks.captureRosterExecutables(cwd, defs, ps, registry, len(hookSet.Hooks) > 0)
	} else {
		checks.location = append(checks.location, Check{CheckWorkingDirectory, Fail, cwdErr.Error()})
	}
	return checks
}

func (c *PathChecks) captureRosterExecutables(cwd string, defs *clis.Set, ps *presets.Set, registry *roles.Registry, hasHooks bool) {
	// Any usable preset can be selected by a hook. Resolve each candidate
	// with the existing resolver and probe each distinct executable per CLI.
	names := []string{""}
	if hasHooks {
		names = ps.Names()
	}
	registered := registry.List()
	deps := resolve.Deps{Known: registry.Known}
	for _, preset := range names {
		for _, role := range registered {
			out, err := resolve.Resolve(role.Name, resolve.Flags{Preset: preset}, defs, ps, cwd, deps)
			if err == nil {
				d := out.Decision
				c.probeExecutable(d.CLI, d.Command.Start)
			}
		}
	}
}

func (c *PathChecks) probeExecutable(cli string, start []string) string {
	binary := firstArg(start)
	key := executable{cli, binary}
	if _, probed := c.executables[key]; !probed {
		path, err := launch.Find(cli, start)
		c.executables[key] = executableCheck{path, err}
	}
	return binary
}
