package mcp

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

// ListRows builds the rows `gig mcp ls` prints.
func ListRows(list []*clis.Definition, installed func(*clis.Definition) bool) ([]ListRow, error) {
	rows := make([]ListRow, 0, len(list))
	for _, def := range list {
		row := ListRow{
			CLI:       def.Name,
			Installed: installed(def),
			Servers:   []ServerSummary{},
		}
		if def.MCP != nil {
			row.Project = def.MCP.Project
			row.Key = def.MCP.Key
			if def.MCP.Installer != nil {
				reader := def.MCP.Installer.Reader
				row.Installer = &reader
			}
			path, err := ExpandMCPPath(def)
			if err != nil {
				var dd *DotDotPathError
				if !errors.As(err, &dd) {
					return nil, err
				}
				row.Path = path
				row.Detail = dd.Error()
				rows = append(rows, row)
				continue
			}
			row.Path = path
			inst, err := installerForDef(def)
			if err != nil {
				return nil, err
			}
			snap, err := inst.Present(def)
			if err != nil {
				return nil, err
			}
			row.Found = snap.Found
			row.Detail = snap.Problem
			for _, name := range snap.Order {
				row.Servers = append(row.Servers, snap.Entries[name].Summary)
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// InstallOptions describes one `gig mcp install` run.
type InstallOptions struct {
	Root   string
	By     string
	Name   string
	Spec   ServerSpec
	CLIs   []*clis.Definition
	DryRun bool
}

// InstallOutcome reports the result of `gig mcp install`.
type InstallOutcome struct {
	Record    string
	RecordErr string
	CLIs      []CLIAction
	Failed    bool
}

// Install writes a marked MCP server entry into every target CLI and updates
// mcp.d/<tool>.yaml when at least one target ended written or unchanged.
func Install(o InstallOptions) InstallOutcome {
	out := InstallOutcome{Record: RecordPath(o.Root, o.By)}
	processed := 0
	for _, def := range o.CLIs {
		inst, err := installerForDef(def)
		if err != nil {
			out.CLIs = append(out.CLIs, CLIAction{CLI: def.Name, Server: o.Name, Action: ActionFailed, Error: err.Error()})
			continue
		}
		res, err := inst.Install(def, o.By, o.Name, o.Spec, o.DryRun)
		action := CLIAction{CLI: def.Name, Path: res.Path, Server: o.Name, Action: res.Action}
		if err != nil {
			action.Action = ActionFailed
			action.Error = err.Error()
		}
		if action.Action == ActionWritten || action.Action == ActionUnchanged {
			processed++
		}
		out.CLIs = append(out.CLIs, action)
	}
	if !o.DryRun && processed > 0 {
		if err := UpsertRecord(o.Root, o.By, o.Name, o.Spec); err != nil {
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

// RemoveOptions describes one `gig mcp rm` run.
type RemoveOptions struct {
	Root     string
	By       string
	Name     string
	CLIs     []*clis.Definition
	DryRun   bool
	Explicit bool // --cli was given: keep mcp.d record untouched
}

// RemoveOutcome reports the result of `gig mcp rm`.
type RemoveOutcome struct {
	Record        string
	RecordRemoved bool
	RecordErr     string
	CLIs          []CLIAction
	Failed        bool
}

// Remove deletes tool's marked MCP server entries from every target CLI.
func Remove(o RemoveOptions) RemoveOutcome {
	out := RemoveOutcome{Record: RecordPath(o.Root, o.By)}
	for _, def := range o.CLIs {
		inst, err := installerForDef(def)
		if err != nil {
			out.CLIs = append(out.CLIs, CLIAction{CLI: def.Name, Server: o.Name, Action: ActionFailed, Error: err.Error()})
			continue
		}
		res, err := inst.Remove(def, o.By, o.Name, o.DryRun)
		action := CLIAction{CLI: def.Name, Path: res.Path, Server: o.Name, Action: res.Action, Removed: res.Removed}
		if err != nil {
			action.Action = ActionFailed
			action.Error = err.Error()
		}
		out.CLIs = append(out.CLIs, action)
	}
	if !o.Explicit && !o.DryRun {
		_, deletedFile, err := RemoveFromRecord(o.Root, o.By, o.Name)
		out.RecordRemoved = deletedFile
		if err != nil {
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

// StatusOptions describes one `gig mcp status` run.
type StatusOptions struct {
	Root      string
	All       []*clis.Definition
	Installed func(*clis.Definition) bool
	Records   map[string]ToolRecord
}

const problemWildcard = "*"

// Status inspects every MCP-capable CLI's config against mcp.d/<tool>.yaml
// records and PATH to detect current, stale, dangling, and missing entries.
func Status(o StatusOptions) ([]StatusRow, error) {
	rows := []StatusRow{}
	for _, def := range withMCP(o.All) {
		inst, err := installerForDef(def)
		if err != nil {
			return nil, err
		}
		snap, err := inst.Present(def)
		if err != nil {
			return nil, err
		}
		if snap.Problem != "" {
			rows = append(rows, StatusRow{
				CLI:     def.Name,
				Tool:    problemWildcard,
				Server:  problemWildcard,
				Path:    snap.Path,
				Present: true,
				State:   StateStale,
				Detail:  snap.Problem,
			})
			continue
		}
		pairs := collectStatusPairs(snap, o.Installed(def), o.Records)
		for _, p := range pairs {
			rows = append(rows, buildStatusRow(def, inst, snap, p.tool, p.server, o.Records))
		}
	}
	return rows, nil
}

type toolServerPair struct {
	tool, server string
}

func collectStatusPairs(snap snapshot, installed bool, records map[string]ToolRecord) []toolServerPair {
	seen := map[toolServerPair]bool{}
	for srvName, entry := range snap.Entries {
		if entry.Owner != "" {
			seen[toolServerPair{entry.Owner, srvName}] = true
		}
	}
	if installed {
		for tool, rec := range records {
			for srvName := range rec.Servers {
				seen[toolServerPair{tool, srvName}] = true
			}
		}
	}
	pairs := make([]toolServerPair, 0, len(seen))
	for p := range seen {
		pairs = append(pairs, p)
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].tool != pairs[j].tool {
			return pairs[i].tool < pairs[j].tool
		}
		return pairs[i].server < pairs[j].server
	})
	return pairs
}

func buildStatusRow(def *clis.Definition, inst installer, snap snapshot, tool, server string, records map[string]ToolRecord) StatusRow {
	entry, ok := snap.Entries[server]
	present := ok && entry.Owner == tool
	row := StatusRow{
		CLI:     def.Name,
		Tool:    tool,
		Server:  server,
		Path:    snap.Path,
		Present: present,
	}
	var spec ServerSpec
	var hasRecord bool
	if rec, ok := records[tool]; ok {
		spec, hasRecord = rec.Servers[server]
	}
	if hasRecord && spec.Transport == TransportStdio {
		runnable := isRunnable(spec.Argv)
		row.Runnable = &runnable
	}
	switch {
	case !present:
		row.State = StateMissing
		row.Detail = "no entry present"
	case !hasRecord:
		row.State = StateStale
		row.Detail = "no mcp.d record — re-run install or rm"
	default:
		row.Current = inst.CurrentEntry(entry, def, tool, server, spec)
		switch {
		case row.Runnable != nil && !*row.Runnable:
			row.State = StateDangling
			row.Detail = fmt.Sprintf("command %q not found on PATH", spec.Argv[0])
		case row.Current:
			row.State = StateCurrent
		default:
			row.State = StateStale
			row.Detail = "entry differs from what install would write from the record"
		}
	}
	return row
}

func withMCP(all []*clis.Definition) []*clis.Definition {
	var out []*clis.Definition
	for _, def := range all {
		if def.HasMCP() {
			out = append(out, def)
		}
	}
	slices.SortFunc(out, func(a, b *clis.Definition) int { return strings.Compare(a.Name, b.Name) })
	return out
}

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
