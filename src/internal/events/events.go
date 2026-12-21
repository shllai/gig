package events

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/sahil87/gig/internal/clis"
)

// The action values a row reports.
const (
	ActionWritten    = "written"
	ActionUnchanged  = "unchanged"
	ActionWouldWrite = "would-write"
	ActionSkipped    = "skipped"
	ActionFailed     = "failed"
	ActionRemoved    = "removed"
	ActionAbsent     = "absent"
	ActionWouldRm    = "would-remove"
)

// ListRow is one row of `gig events ls`.
type ListRow struct {
	CLI        string   `json:"cli"`
	Installed  bool     `json:"installed"`
	Installer  *string  `json:"installer"`
	Path       string   `json:"path"`
	DisableEnv string   `json:"disable_env,omitempty"`
	Found      bool     `json:"found"`
	Moments    []string `json:"moments"`
	Tools      []string `json:"tools"`
	Note       string   `json:"note"`
	Detail     string   `json:"detail,omitempty"`
}

// CLIAction is one CLI's result in install or rm.
type CLIAction struct {
	CLI     string  `json:"cli"`
	Path    string  `json:"path,omitempty"`
	Action  string  `json:"action"`
	Entries []Entry `json:"entries,omitempty"`
	Removed int     `json:"removed,omitempty"`
	Note    string  `json:"note,omitempty"`
	Reason  string  `json:"reason,omitempty"`
	Error   string  `json:"error,omitempty"`
}

// StatusRow is one row of `gig events status`.
type StatusRow struct {
	CLI      string `json:"cli"`
	Tool     string `json:"tool"`
	Path     string `json:"path,omitempty"`
	Present  bool   `json:"present"`
	Current  bool   `json:"current"`
	Runnable *bool  `json:"runnable"`
	Detail   string `json:"detail"`
}

// State is the text-mode state label for a status row.
func (r StatusRow) State() string {
	switch {
	case !r.Present:
		return "missing"
	case r.Runnable != nil && !*r.Runnable:
		return "dangling"
	case !r.Current:
		return "stale"
	default:
		return "current"
	}
}

// Failed reports whether a status row is a failure: a stale or dangling entry.
func (r StatusRow) Failed() bool {
	s := r.State()
	return s == "stale" || s == "dangling"
}

// InstallResult is what an installer reports for a write.
type InstallResult struct {
	Path    string
	Action  string
	Entries []Entry
}

// RemoveResult is what an installer reports for a removal.
type RemoveResult struct {
	Path    string
	Action  string
	Removed int
}

// problemAll is the Problems key for a problem with the config as a whole; any
// other key names the tool whose own file has the problem, so a healthy
// sibling is never blamed for it.
const problemAll = ""

// Snapshot is one read of a CLI's config: whether it exists, its exact body
// (per tool for whole-file installers), the entries each marked tool holds
// there, and the problems that stopped a read. One snapshot per CLI keeps a
// report internally consistent.
type Snapshot struct {
	Path     string
	Found    bool
	Body     string             // the config file's body (single-file installers)
	Bodies   map[string]string  // tool -> whole owned file's body (whole-file installers)
	Entries  map[string][]Entry // tool -> present entries (Type/Timeout included)
	Tools    []string           // sorted
	Problems map[string]string  // "" (the whole config) or tool -> problem
}

// problemSnapshot reports a config that could not even be located (a directory
// that does not resolve, say) as a file-level problem for that CLI. Status and
// doctor then report the problem as this CLI's row and keep reporting every
// other CLI, instead of aborting the whole snapshot.
func problemSnapshot(def *clis.Definition, err error) Snapshot {
	path, _ := EventPath(def)
	return Snapshot{Path: path, Problems: map[string]string{problemAll: err.Error()}}
}

// installer writes one CLI's hook configuration in its native format.
type installer interface {
	// Install writes the desired entries for tool, or returns the planned
	// changes under dryRun.
	Install(def *clis.Definition, tool string, argv []string, dryRun bool) (InstallResult, error)
	// Remove removes tool's entries, or plans to under dryRun.
	Remove(def *clis.Definition, tool string, dryRun bool) (RemoveResult, error)
	// Present reads the config once and reports the marked entries it holds.
	Present(def *clis.Definition) (Snapshot, error)
	// CurrentFrom reports whether the tool's entries in the snapshot equal what
	// install would write now from argv.
	CurrentFrom(snap Snapshot, def *clis.Definition, tool string, argv []string) bool
}

// registerInstaller records the constructor for one installer reader name.
func registerInstaller(name string, make func() installer) { installerFor[name] = make }

var installerFor = map[string]func() installer{}

// For returns the installer a definition names.
func For(def *clis.Definition) (installer, error) {
	if def.Events == nil || def.Events.Installer == nil {
		return nil, fmt.Errorf("CLI %q has no lifecycle events", def.Name)
	}
	make, ok := installerFor[def.Events.Installer.Reader]
	if !ok {
		return nil, fmt.Errorf("CLI %q names an unknown installer %q", def.Name, def.Events.Installer.Reader)
	}
	return make(), nil
}

// DotDotPathError reports an events path whose expanded form contains a `..`
// component, or a symlink target met while resolving the path that contains one.
// Such a path is refused before any file is read, resolved or written: after a
// symlinked component the kernel's reading of `..` differs from a lexical
// collapse, and gig will not guess which file was meant.
type DotDotPathError struct {
	Path string
	// LinkTarget names the symlink whose target carried the `..`; it is empty
	// when the configured path itself did.
	LinkTarget string
}

func (e *DotDotPathError) Error() string {
	if e.LinkTarget != "" {
		return fmt.Sprintf("%s: \"..\" is not allowed in an events path, including in a symlink target (%s)", e.Path, e.LinkTarget)
	}
	return fmt.Sprintf("%s: \"..\" is not allowed in an events path", e.Path)
}

// EventPath expands the definition's events path at call time and refuses one
// whose expanded form — after ~ and ${NAME:-default} expansion, so an
// environment value cannot smuggle one in — contains a `..` component.
func EventPath(def *clis.Definition) (string, error) {
	if def.Events == nil {
		return "", fmt.Errorf("CLI %q has no lifecycle events", def.Name)
	}
	return expandEventPath(def.Events.Path)
}

func expandEventPath(raw string) (string, error) {
	path, err := clis.ExpandSkillDir(raw)
	if err != nil {
		return "", err
	}
	if slices.Contains(pathComponents(path), "..") {
		return path, &DotDotPathError{Path: path}
	}
	return path, nil
}

// configConflict names one side of a shared config path.
type configConflict struct {
	Path  string
	Other string
}

// configConflicts maps every definition whose events config is shared with
// another definition to that conflict. Two definitions writing one file cannot
// be told apart by their mark, so the rule is the same everywhere: install and
// rm refuse such a target, ls and status report it. Paths are compared by
// filesystem identity, so a real and a symlinked route to one file are the same
// config, and the rule is computed over ALL definitions, so a conflict with a
// definition that is not a target is still caught.
func configConflicts(all []*clis.Definition) (map[string]configConflict, error) {
	byIdentity := map[string][]*clis.Definition{}
	identityPath := map[string]string{}
	for _, def := range all {
		if !def.HasEvents() {
			continue
		}
		path, err := EventPath(def)
		if err != nil {
			// A `..` path is refused on every surface, so it is never a
			// shared-path conflict; another error (a missing $HOME) is real.
			var dd *DotDotPathError
			if errors.As(err, &dd) {
				continue
			}
			return nil, err
		}
		id, err := configIdentity(path)
		if err != nil {
			// A `..` in the path or a symlink target is refused per CLI by every
			// surface, so it is never a shared-path conflict; another error is real.
			var dd *DotDotPathError
			if errors.As(err, &dd) {
				continue
			}
			return nil, err
		}
		byIdentity[id] = append(byIdentity[id], def)
		if _, ok := identityPath[id]; !ok {
			identityPath[id] = path
		}
	}
	out := map[string]configConflict{}
	for id, defs := range byIdentity {
		if len(defs) < 2 {
			continue
		}
		for _, def := range defs {
			others := make([]string, 0, len(defs)-1)
			for _, other := range defs {
				if other.Name != def.Name {
					others = append(others, other.Name)
				}
			}
			out[def.Name] = configConflict{Path: identityPath[id], Other: strings.Join(others, ", ")}
		}
	}
	return out, nil
}

// conflictMessage explains a shared config path the way every surface prints
// it: name the other CLI and the way out. A definition that inherits its events
// block has nothing local to remove, so the primary advice is a distinct path.
func conflictMessage(c configConflict) string {
	return fmt.Sprintf("shares the events config %s with %s; give the user definition a distinct events.path", c.Path, c.Other)
}

// withEvents returns the definitions that carry an events block, in name order.
func withEvents(all []*clis.Definition) []*clis.Definition {
	var out []*clis.Definition
	for _, def := range all {
		if def.HasEvents() {
			out = append(out, def)
		}
	}
	slices.SortFunc(out, func(a, b *clis.Definition) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// ListRows builds the rows `gig events ls` prints. When named, it is the lookup
// of one CLI (installed or not); otherwise it is every installed definition
// with events. all is every definition with events, so a shared config path is
// reported even when the other side is not listed.
func ListRows(all []*clis.Definition, list []*clis.Definition, installed func(*clis.Definition) bool) ([]ListRow, error) {
	conflicts, err := configConflicts(all)
	if err != nil {
		return nil, err
	}
	rows := make([]ListRow, 0, len(list))
	for _, def := range list {
		row := ListRow{CLI: def.Name, Installed: installed(def)}
		if def.Events != nil {
			row.Moments = def.SortedMoments()
			row.DisableEnv = def.Events.DisableEnv
			row.Note = def.Events.Note
			if def.Events.Installer != nil {
				reader := def.Events.Installer.Reader
				row.Installer = &reader
			}
			path, err := EventPath(def)
			if err != nil {
				// A `..` path is a detail row for this CLI, not an error for the
				// whole listing: no file is read or resolved.
				var dd *DotDotPathError
				if !errors.As(err, &dd) {
					return nil, err
				}
				row.Path = path
				row.Detail = dd.Error()
				rows = append(rows, normalizeListRow(row))
				continue
			}
			row.Path = path
			inst, err := For(def)
			if err != nil {
				return nil, err
			}
			// found reports whether the config exists for every row, including a
			// conflicted shared path: existence is independent of the conflict.
			snap, err := inst.Present(def)
			if err != nil {
				return nil, err
			}
			row.Found = snap.Found
			problem := snap.Problems[problemAll]
			if c, dup := conflicts[def.Name]; dup {
				// The config is shared: say so instead of reporting another
				// definition's entries as this CLI's. A resolution or read problem
				// is kept alongside the conflict, so neither diagnostic hides the
				// other.
				row.Detail = joinDetail(problem, conflictMessage(c))
			} else {
				row.Tools = snap.Tools
				// A config that could not be resolved or read keeps its problem
				// in detail, so a not-found row is never silent.
				row.Detail = problem
			}
		} else {
			row.Moments = []string{}
			row.Tools = []string{}
		}
		rows = append(rows, normalizeListRow(row))
	}
	return rows, nil
}

// joinDetail joins the diagnostics one row carries with "; ", dropping an empty
// one so a row with a single problem reads as before.
func joinDetail(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "; ")
}

// normalizeListRow fills the list fields every row carries, so the JSON shapes
// stay stable whether or not a definition has events.
func normalizeListRow(row ListRow) ListRow {
	if row.Moments == nil {
		row.Moments = []string{}
	}
	if row.Tools == nil {
		row.Tools = []string{}
	}
	return row
}

// ResolveGigBinary resolves gig's executable path once at install time for
// the relay hook command. It prefers exec.LookPath(os.Args[0]) converted to an
// absolute path without resolving symlinks (so in-place upgrades via
// shll/Homebrew symlinks remain valid), falling back to os.Executable().
func ResolveGigBinary() (string, error) {
	arg0 := ""
	if len(os.Args) > 0 {
		arg0 = os.Args[0]
	}
	return resolveGigBinary(arg0, exec.LookPath, os.Executable)
}

func resolveGigBinary(arg0 string, lookPath func(string) (string, error), executable func() (string, error)) (string, error) {
	if arg0 != "" {
		if found, err := lookPath(arg0); err == nil && found != "" {
			if abs, absErr := filepath.Abs(found); absErr == nil {
				return abs, nil
			}
			return found, nil
		}
	}
	exe, err := executable()
	if err != nil {
		return "", err
	}
	if abs, absErr := filepath.Abs(exe); absErr == nil {
		return abs, nil
	}
	return exe, nil
}

// RelayArgv returns the default relay command argv installed under gig-events:gig.
func RelayArgv(gigBin string) []string {
	return []string{gigBin, "hooks", "emit", "--cli", phCLI, "--moment", phMoment}
}

// InstallOptions is one `gig hooks install` run. All is every definition with
// events (for shared-path detection); CLIs are the resolved targets.
type InstallOptions struct {
	Root     string
	By       string
	Argv     []string
	All      []*clis.Definition
	CLIs     []*clis.Definition
	Adopt    []string
	Explicit bool
	DryRun   bool
}

// InstallOutcome is what an install run reports. RecordErr names a failure to
// write the events.d record; it fails the run.
type InstallOutcome struct {
	Record         string
	RecordErr      string
	AdoptedRemoved []string
	CLIs           []CLIAction
	Failed         bool
}

// Install writes tool's entries into every target CLI and records argv. The
// record is written only when at least one target ended written or unchanged;
// refusals and skips never count, so a run that changed nothing cannot replace a
// working registration.
func Install(o InstallOptions) InstallOutcome {
	out := InstallOutcome{Record: RecordPath(o.Root, o.By)}
	conflicts, err := configConflicts(o.All)
	if err != nil {
		out.Failed = true
		out.CLIs = append(out.CLIs, CLIAction{Action: ActionFailed, Error: err.Error()})
		return out
	}
	prevRecords, _ := ReadFullRecords(o.Root)
	prevRec := prevRecords[o.By]
	rec := Record{
		Argv:               o.Argv,
		CodexConfigEnabled: prevRec.CodexConfigEnabled,
		CodexConfigPrev:    prevRec.CodexConfigPrev,
	}
	processed := 0
	adoptFailed := map[string]bool{}
	targeted := map[string]bool{}
	transferredFrom := map[string]bool{}

	for _, def := range o.CLIs {
		targeted[def.Name] = true
		if c, dup := conflicts[def.Name]; dup {
			out.CLIs = append(out.CLIs, CLIAction{CLI: def.Name, Path: c.Path, Action: ActionFailed, Error: conflictMessage(c)})
			for _, adoptTool := range o.Adopt {
				adoptFailed[adoptTool] = true
			}
			continue
		}
		inst, err := For(def)
		if err != nil {
			out.CLIs = append(out.CLIs, CLIAction{CLI: def.Name, Action: ActionFailed, Error: err.Error()})
			for _, adoptTool := range o.Adopt {
				adoptFailed[adoptTool] = true
			}
			continue
		}
		adoptedRemoved, adoptErr := removeAdoptedOnCLI(inst, def, o.Adopt, o.DryRun, adoptFailed)
		if adoptErr != nil {
			out.CLIs = append(out.CLIs, CLIAction{CLI: def.Name, Action: ActionFailed, Error: adoptErr.Error()})
			continue
		}
		res, err := inst.Install(def, o.By, o.Argv, o.DryRun)
		action := CLIAction{CLI: def.Name, Path: res.Path, Action: res.Action, Entries: res.Entries, Removed: adoptedRemoved, Note: def.Events.Note}
		if err != nil {
			action.Action = ActionFailed
			action.Error = err.Error()
			for _, adoptTool := range o.Adopt {
				adoptFailed[adoptTool] = true
			}
		} else {
			if adoptedRemoved > 0 && action.Action == ActionUnchanged {
				if o.DryRun {
					action.Action = ActionWouldWrite
				} else {
					action.Action = ActionWritten
				}
			}
			if def.Events.ConfigFlag != nil {
				transferAdoptedConfigFlag(&rec, o.Adopt, prevRecords, transferredFrom)
				_, cfChanged, flipped, prev, cfErr := ensureConfigFlag(def.Events.ConfigFlag, o.DryRun)
				if cfErr != nil {
					action.Action = ActionFailed
					action.Error = cfErr.Error()
				} else {
					if cfChanged && action.Action == ActionUnchanged {
						if o.DryRun {
							action.Action = ActionWouldWrite
						} else {
							action.Action = ActionWritten
						}
					}
					if flipped {
						if !rec.CodexConfigEnabled && prev == "false" {
							rec.CodexConfigPrev = "false"
						}
						rec.CodexConfigEnabled = true
					}
				}
			}
		}
		if action.Action == ActionWritten || action.Action == ActionUnchanged {
			processed++
		}
		out.CLIs = append(out.CLIs, action)
	}

	if !o.Explicit && len(o.Adopt) > 0 {
		cleanupAdoptedNonTargets(&out, o, targeted, conflicts, prevRecords, adoptFailed)
	}

	if !o.DryRun && processed > 0 {
		if err := WriteFullRecord(o.Root, o.By, rec); err != nil {
			out.RecordErr = err.Error()
		}
	}
	finalizeAdoptedRecords(&out, o, prevRecords, transferredFrom, adoptFailed)
	for _, a := range out.CLIs {
		if a.Action == ActionFailed {
			out.Failed = true
		}
	}
	if out.RecordErr != "" {
		out.Failed = true
	}
	return out
}

func removeAdoptedOnCLI(inst installer, def *clis.Definition, adopt []string, dryRun bool, adoptFailed map[string]bool) (int, error) {
	removed := 0
	for _, adoptTool := range adopt {
		rmRes, err := inst.Remove(def, adoptTool, dryRun)
		if err != nil {
			adoptFailed[adoptTool] = true
			return removed, err
		}
		removed += rmRes.Removed
	}
	return removed, nil
}

func transferAdoptedConfigFlag(rec *Record, adopt []string, prevRecords map[string]Record, transferredFrom map[string]bool) {
	for _, adoptTool := range adopt {
		arec, ok := prevRecords[adoptTool]
		if !ok || !arec.CodexConfigEnabled {
			continue
		}
		if !rec.CodexConfigEnabled {
			rec.CodexConfigEnabled = true
		}
		if rec.CodexConfigPrev == "" && arec.CodexConfigPrev != "" {
			rec.CodexConfigPrev = arec.CodexConfigPrev
		}
		transferredFrom[adoptTool] = true
	}
}

func cleanupAdoptedNonTargets(out *InstallOutcome, o InstallOptions, targeted map[string]bool, conflicts map[string]configConflict, prevRecords map[string]Record, adoptFailed map[string]bool) {
	for _, def := range withEvents(o.All) {
		if targeted[def.Name] {
			continue
		}
		if _, dup := conflicts[def.Name]; dup {
			continue
		}
		inst, err := For(def)
		if err != nil {
			continue
		}
		for _, adoptTool := range o.Adopt {
			rmRes, rmErr := inst.Remove(def, adoptTool, o.DryRun)
			if rmErr != nil {
				adoptFailed[adoptTool] = true
				out.CLIs = append(out.CLIs, CLIAction{CLI: def.Name, Path: rmRes.Path, Action: ActionFailed, Error: rmErr.Error()})
				continue
			}
			if rmRes.Removed > 0 {
				action := rmRes.Action
				if def.Events.ConfigFlag != nil {
					if arec, ok := prevRecords[adoptTool]; ok && arec.CodexConfigEnabled {
						snap, snapErr := inst.Present(def)
						if snapErr == nil && len(otherPresentTools(snap.Tools, adoptTool)) == 0 {
							_, _ = revertConfigFlag(def.Events.ConfigFlag, arec.CodexConfigPrev, o.DryRun)
						}
					}
				}
				out.CLIs = append(out.CLIs, CLIAction{CLI: def.Name, Path: rmRes.Path, Action: action, Removed: rmRes.Removed})
			}
		}
	}
}

func finalizeAdoptedRecords(out *InstallOutcome, o InstallOptions, prevRecords map[string]Record, transferredFrom, adoptFailed map[string]bool) {
	if o.DryRun || len(o.Adopt) == 0 {
		return
	}
	for _, adoptTool := range o.Adopt {
		if adoptFailed[adoptTool] {
			continue
		}
		if !o.Explicit {
			removed, err := RemoveRecord(o.Root, adoptTool)
			if err != nil {
				out.RecordErr = joinDetail(out.RecordErr, err.Error())
			} else if removed {
				out.AdoptedRemoved = append(out.AdoptedRemoved, RecordPath(o.Root, adoptTool))
			}
		} else if transferredFrom[adoptTool] {
			arec := prevRecords[adoptTool]
			arec.CodexConfigEnabled = false
			arec.CodexConfigPrev = ""
			if err := WriteFullRecord(o.Root, adoptTool, arec); err != nil {
				out.RecordErr = joinDetail(out.RecordErr, err.Error())
			}
		}
	}
}

// RemoveOptions is one `gig events rm` run.
type RemoveOptions struct {
	Root     string
	By       string
	All      []*clis.Definition
	CLIs     []*clis.Definition
	DryRun   bool
	Explicit bool // --cli was given: keep the record
}

// RemoveOutcome is what an rm run reports.
type RemoveOutcome struct {
	Record        string
	RecordRemoved bool
	RecordErr     string
	CLIs          []CLIAction
	Failed        bool
}

// Remove deletes tool's entries from every CLI.
func Remove(o RemoveOptions) RemoveOutcome {
	out := RemoveOutcome{Record: RecordPath(o.Root, o.By)}
	conflicts, err := configConflicts(o.All)
	if err != nil {
		out.Failed = true
		out.CLIs = append(out.CLIs, CLIAction{Action: ActionFailed, Error: err.Error()})
		return out
	}
	allRecords, _ := ReadFullRecords(o.Root)
	byRec, hasByRec := allRecords[o.By]
	clearOwnership := false
	for _, def := range o.CLIs {
		if c, dup := conflicts[def.Name]; dup {
			out.CLIs = append(out.CLIs, CLIAction{CLI: def.Name, Path: c.Path, Action: ActionFailed, Error: conflictMessage(c)})
			continue
		}
		inst, err := For(def)
		if err != nil {
			out.CLIs = append(out.CLIs, CLIAction{CLI: def.Name, Action: ActionFailed, Error: err.Error()})
			continue
		}
		res, err := inst.Remove(def, o.By, o.DryRun)
		action := CLIAction{CLI: def.Name, Path: res.Path, Action: res.Action, Removed: res.Removed}
		if err != nil {
			action.Action = ActionFailed
			action.Error = err.Error()
		} else if def.Events.ConfigFlag != nil {
			snap, snapErr := inst.Present(def)
			if snapErr != nil {
				action.Action = ActionFailed
				action.Error = snapErr.Error()
			} else if len(otherPresentTools(snap.Tools, o.By)) == 0 {
				if hasByRec && byRec.CodexConfigEnabled {
					cfChanged, cfErr := revertConfigFlag(def.Events.ConfigFlag, byRec.CodexConfigPrev, o.DryRun)
					if cfErr != nil {
						action.Action = ActionFailed
						action.Error = cfErr.Error()
					} else {
						clearOwnership = true
						if cfChanged && action.Action == ActionAbsent {
							if o.DryRun {
								action.Action = ActionWouldRm
							} else {
								action.Action = ActionRemoved
							}
						}
					}
				}
			} else if !o.DryRun && hasByRec && byRec.CodexConfigEnabled {
				if handoffRecordOwnership(o.Root, otherPresentTools(snap.Tools, o.By), allRecords, byRec) {
					clearOwnership = true
				}
			}
		}
		out.CLIs = append(out.CLIs, action)
	}
	if !o.Explicit && !o.DryRun {
		removed, err := RemoveRecord(o.Root, o.By)
		out.RecordRemoved = removed
		if err != nil {
			out.RecordErr = err.Error()
		}
	} else if o.Explicit && !o.DryRun && clearOwnership && hasByRec {
		byRec.CodexConfigEnabled = false
		byRec.CodexConfigPrev = ""
		if err := WriteFullRecord(o.Root, o.By, byRec); err != nil {
			out.RecordErr = err.Error()
		}
	}
	for _, a := range out.CLIs {
		if a.Action == ActionFailed {
			out.Failed = true
		}
	}
	if out.RecordErr != "" {
		out.Failed = true
	}
	return out
}

func otherPresentTools(tools []string, self string) []string {
	var out []string
	for _, t := range tools {
		if t != self {
			out = append(out, t)
		}
	}
	return out
}

func handoffRecordOwnership(root string, others []string, allRecords map[string]Record, from Record) bool {
	for _, other := range others {
		otherRec, ok := allRecords[other]
		if !ok {
			continue
		}
		otherRec.CodexConfigEnabled = true
		if otherRec.CodexConfigPrev == "" {
			otherRec.CodexConfigPrev = from.CodexConfigPrev
		}
		if err := WriteFullRecord(root, other, otherRec); err == nil {
			return true
		}
	}
	return false
}

// StatusOptions is one `gig events status` run.
type StatusOptions struct {
	Root      string
	All       []*clis.Definition // every definition with events
	Installed func(*clis.Definition) bool
	Records   map[string][]string // tool -> argv
}

// problemTool labels a file-level status row: the config as a whole could not
// be read, or a file at gig's name is broken, so no single tool can be blamed
// or cleared.
const problemTool = "*"

// Status builds the status rows from one snapshot per CLI: the marked entries
// present in each config, plus every recorded tool on each installed CLI. A
// config that cannot be read or parsed yields one file-level error row naming
// the problem (ownership is unknowable, so no registered tool is reported
// present); a problem with one tool's own file is that tool's row and never a
// healthy sibling's. A definition whose config path is shared with another is
// reported as a conflict row instead of being inspected.
func Status(o StatusOptions) ([]StatusRow, error) {
	rows := []StatusRow{}
	records := o.Records
	tools := make([]string, 0, len(records))
	for tool := range records {
		tools = append(tools, tool)
	}
	sort.Strings(tools)

	conflicts, err := configConflicts(o.All)
	if err != nil {
		return nil, err
	}
	for _, def := range withEvents(o.All) {
		if c, dup := conflicts[def.Name]; dup {
			rows = append(rows, StatusRow{CLI: def.Name, Path: c.Path, Present: true, Detail: conflictMessage(c)})
			continue
		}
		inst, err := For(def)
		if err != nil {
			return nil, err
		}
		snap, err := inst.Present(def)
		if err != nil {
			return nil, err
		}
		if snap.Problems[problemAll] != "" {
			// The config cannot be read: ownership cannot be established, so
			// report the file once instead of marking every registered tool
			// present in it.
			rows = append(rows, StatusRow{CLI: def.Name, Tool: problemTool, Path: snap.Path, Present: true, Detail: snap.Problems[problemAll]})
			continue
		}
		presentTools := map[string]bool{}
		for _, t := range snap.Tools {
			presentTools[t] = true
		}
		rowTools := map[string]bool{}
		for t := range presentTools {
			rowTools[t] = true
		}
		// A tool whose own file is broken has a row even with no record.
		for t := range snap.Problems {
			if t != problemAll {
				rowTools[t] = true
			}
		}
		if o.Installed(def) {
			for _, t := range tools {
				rowTools[t] = true
			}
		}
		names := make([]string, 0, len(rowTools))
		for t := range rowTools {
			names = append(names, t)
		}
		sort.Strings(names)
		for _, tool := range names {
			present := presentTools[tool] || snap.Problems[tool] != ""
			row := StatusRow{CLI: def.Name, Tool: tool, Path: snap.Path, Present: present}
			argv, hasRecord := records[tool]
			if hasRecord {
				runnable := isRunnable(argv)
				row.Runnable = &runnable
			}
			switch {
			case snap.Problems[tool] != "":
				row.Detail = snap.Problems[tool]
			case !present:
				row.Detail = "no entries present"
			case !hasRecord:
				row.Detail = "no events.d record — re-run install or rm"
			default:
				row.Current = inst.CurrentFrom(snap, def, tool, argv)
				if !row.Current {
					row.Detail = "entries differ from what install would write from the record"
				}
			}
			rows = append(rows, row)
		}
	}
	return rows, nil
}

// isRunnable reports whether a record's argv[0] resolves: an absolute path must
// be an existing executable regular file, a bare name must be on PATH.
func isRunnable(argv []string) bool {
	if len(argv) == 0 || argv[0] == "" {
		return false
	}
	bin := argv[0]
	if strings.ContainsRune(bin, '/') {
		if !filepath.IsAbs(bin) {
			return false
		}
		info, err := os.Stat(bin)
		return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
	}
	_, err := exec.LookPath(bin)
	return err == nil
}
