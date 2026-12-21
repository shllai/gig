// Package doctor builds a report from the loaded gig configuration and the
// results of resolving each role in the current directory.
package doctor

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/hooks"
	"github.com/sahil87/gig/internal/presets"
	"github.com/sahil87/gig/internal/resolve"
	"github.com/sahil87/gig/internal/roles"
)

type Status string

const (
	OK   Status = "ok"
	Warn Status = "warn"
	Fail Status = "fail"
)

// Check identifiers used in the report and its human rendering.
const (
	CheckConfigRoot       = "config-root"
	CheckWorkingDirectory = "working-directory"
	CheckModelCache       = "model-cache"
	FilesCheckPrefix      = "files:"

	checkCLIFiles        = FilesCheckPrefix + "clis"
	checkPresetFiles     = FilesCheckPrefix + "presets"
	checkRoleFiles       = FilesCheckPrefix + "roles.d"
	checkContextFiles    = FilesCheckPrefix + "context.d"
	checkLegacyHookFiles = FilesCheckPrefix + "hooks.d"
	checkCLIPrefix       = "cli:"
	checkEnvPrefix       = "env:"
	checkHookPrefix      = "hook:"
	checkRolePrefix      = "role:"
)

const (
	detailFilesRead     = "all read"
	detailNamedPreset   = "names preset %q"
	detailMissingPreset = detailNamedPreset + ", which is not defined"
)

type Check struct {
	Name   string `json:"name"`
	Status Status `json:"status"`
	Detail string `json:"detail"`
}

type Report struct {
	Checks []Check `json:"checks"`
	Here   *Here   `json:"here"`
}

func (r Report) Failed() bool {
	return slices.ContainsFunc(r.Checks, func(c Check) bool { return c.Status == Fail })
}

// Report reports checks in display order, using only successfully resolved roles
// for CLI usage. A role error is reported after the shared configuration checks.
func (c PathChecks) Report(ps *presets.Set, hookSet *hooks.Set, roster []resolve.RoleOutcome) Report {
	report := Report{Checks: slices.Clone(c.location)}
	used := make(map[string][]resolve.Decision)
	var failedRoles []Check
	for _, role := range roster {
		if role.Name == roles.Session {
			report.Here = buildHere(role.Outcome, ps, hookSet.Hooks)
		}
		if role.Err != nil {
			failedRoles = append(failedRoles, Check{checkRolePrefix + role.Name, Fail, role.Err.Error()})
			continue
		}
		decision := role.Outcome.Decision
		used[decision.CLI] = append(used[decision.CLI], decision)
	}

	for _, def := range c.definitions {
		fallback := c.defaults[def.Name]
		if len(used[def.Name]) == 0 && fallback.err != nil {
			report.Checks = append(report.Checks, Check{checkCLIPrefix + def.Name, Warn, fallback.err.Error()})
			continue
		}
		report.Checks = append(report.Checks, c.cliCheck(def, used[def.Name], fallback.binary))
	}
	for _, def := range c.definitions {
		if len(roster) != 0 && hasEnvRefs(def.Env) {
			var roleNames []string
			for _, decision := range used[def.Name] {
				roleNames = append(roleNames, decision.Role)
			}
			report.Checks = append(report.Checks, envCheck(def, roleNames))
		}
	}
	report.Checks = append(report.Checks, c.versions...)
	report.Checks = append(report.Checks, c.events...)
	report.Checks = append(report.Checks, c.mcp...)
	report.Checks = append(report.Checks, authChecks(c.definitions, used)...)
	report.Checks = append(report.Checks, c.files...)
	report.Checks = append(report.Checks, failedRoles...)
	return report
}

// configurationChecks captures loader diagnostics immediately after loading,
// before hooks can modify the paths the loaders read.
func configurationChecks(cwd string, defs *clis.Set, ps *presets.Set, registry *roles.Registry, hookSet *hooks.Set) []Check {
	checks := appendFileChecks(nil, checkCLIFiles, defs.Warnings, defs.DirError)
	checks = appendFileChecks(checks, checkPresetFiles, ps.UserWarnings, ps.DirError)
	checks = appendFileChecks(checks, checkRoleFiles, registry.Warnings, registry.DirError)
	checks = appendFileChecks(checks, checkContextFiles, hookSet.ContextWarnings, hookSet.DirError)
	checks = appendLegacyHookChecks(checks, hookSet)
	machineWarnings := ps.Machine.Warnings
	if err := ps.Machine.ReadError; errors.Is(err, os.ErrNotExist) && !pathAbsent(err) {
		machineWarnings = append(slices.Clone(machineWarnings), err.Error())
	}
	checks = appendPresetCheck(checks, config.MachineFile, ps.Machine.Preset, outcomeNoPreset, ps, machineWarnings)
	if cwd == "" {
		return checks
	}
	repoEmpty := outcomeNoPreset
	if ps.Repo.Path == "" {
		repoEmpty = outcomeNotFound
	}
	repoWarnings := append(repoPathWarnings(cwd, ps.Repo.Path), ps.RepoWarnings...)
	return appendPresetCheck(checks, presets.RepoFileName, ps.Repo.Preset, repoEmpty, ps, repoWarnings)
}

func (c PathChecks) cliCheck(def *clis.Definition, used []resolve.Decision, fallback string) Check {
	cli := def.Name
	name := checkCLIPrefix + cli
	executableRoles := make(map[string][]string)
	var executableOrder []string
	for _, d := range used {
		binary := firstArg(d.Command.Start)
		if _, seen := executableRoles[binary]; !seen {
			executableOrder = append(executableOrder, binary)
		}
		executableRoles[binary] = append(executableRoles[binary], d.Role)
	}
	if len(used) == 0 {
		executableOrder = append(executableOrder, fallback)
	}

	var paths, missing []string
	for _, binary := range executableOrder {
		result, checked := c.executables[executable{cli, binary}]
		path, err := result.path, result.err
		if !checked {
			err = fmt.Errorf("CLI %q has no recorded check for executable %q", cli, binary)
		}
		if err != nil {
			_, scope := usage(executableRoles[binary])
			missing = append(missing, err.Error()+". "+scope)
		} else if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	if len(missing) > 0 {
		status := Warn
		if len(used) > 0 {
			status = Fail
		}
		detail := strings.Join(missing, ". ")
		if hasInstallMethods(def) {
			detail += "; run gig clis install " + cli
		}
		return Check{name, status, detail}
	}
	return Check{name, OK, strings.Join(paths, ", ")}
}

func hasInstallMethods(def *clis.Definition) bool {
	if def.Install == nil {
		return false
	}
	return slices.ContainsFunc(def.Install.Methods, func(m clis.InstallMethod) bool {
		return len(m.Install) > 0
	})
}

func firstArg(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	return argv[0]
}

func hasEnvRefs(env map[string]string) bool {
	for _, val := range env {
		if clis.IsEnvRef(val) {
			return true
		}
	}
	return false
}

func envCheck(def *clis.Definition, used []string) Check {
	name := checkEnvPrefix + def.Name
	var refs, missing []string
	for _, ref := range def.Env {
		if clis.IsEnvRef(ref) {
			refs = append(refs, ref)
		}
	}
	slices.Sort(refs)
	refs = slices.Compact(refs)
	for _, ref := range refs {
		if os.Getenv(strings.TrimPrefix(ref, "$")) == "" {
			missing = append(missing, ref)
		}
	}
	if len(missing) == 0 {
		return Check{name, OK, "Set: " + strings.Join(refs, ", ")}
	}
	status, scope := usage(used)
	return Check{name, status, fmt.Sprintf("Unset: %s. %s", strings.Join(missing, ", "), scope)}
}

func usage(used []string) (Status, string) {
	if len(used) == 0 {
		return Warn, "No role here uses it"
	}
	verb := "resolve"
	if len(used) == 1 {
		verb = "resolves"
	}
	return Fail, strings.Join(used, ", ") + " " + verb + " to it here"
}

func appendWarnings(checks []Check, name, okDetail string, warnings []string) []Check {
	if len(warnings) == 0 {
		return append(checks, Check{name, OK, okDetail})
	}
	for _, warning := range warnings {
		checks = append(checks, Check{name, Warn, warning})
	}
	return checks
}

func appendFileChecks(checks []Check, name string, warnings []string, dirError error) []Check {
	if dirError != nil && !pathAbsent(dirError) {
		return append(checks, Check{name, Warn, dirError.Error()})
	}
	return appendWarnings(checks, name, detailFilesRead, warnings)
}

func appendLegacyHookChecks(checks []Check, hookSet *hooks.Set) []Check {
	if hookSet.LegacyDirError != nil && !pathAbsent(hookSet.LegacyDirError) {
		return append(checks, Check{checkLegacyHookFiles, Warn, hookSet.LegacyDirError.Error()})
	}
	if len(hookSet.LegacyNames) > 0 {
		detail := fmt.Sprintf("legacy entries (%s); re-add with gig context add to migrate to context.d/", strings.Join(hookSet.LegacyNames, ", "))
		checks = append(checks, Check{checkLegacyHookFiles, Warn, detail})
	}
	for _, warning := range hookSet.LegacyWarnings {
		checks = append(checks, Check{checkLegacyHookFiles, Warn, warning})
	}
	return checks
}

func appendPresetCheck(checks []Check, name, preset, empty string, ps *presets.Set, warnings []string) []Check {
	if preset == "" {
		return appendWarnings(checks, name, empty, warnings)
	}
	if _, ok := ps.Lookup(preset); !ok {
		detail := fmt.Sprintf(detailMissingPreset, preset)
		return appendWarnings(checks, name, empty, append(slices.Clone(warnings), detail))
	}
	return appendWarnings(checks, name, fmt.Sprintf(detailNamedPreset, preset), warnings)
}

func hookCheck(hook hooks.Hook) Check {
	name := checkHookPrefix + hook.Name
	path, err := exec.LookPath(hook.Argv[0])
	if errors.Is(err, exec.ErrNotFound) {
		return Check{name, Warn, fmt.Sprintf("%q is not on PATH", hook.Argv[0])}
	}
	if err != nil {
		return Check{name, Warn, err.Error()}
	}
	return Check{name, OK, path}
}
