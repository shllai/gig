// Package mcp inspects and safely manages tool-owned MCP server entries in
// agent CLIs' own configuration files under content-based ownership marks.
package mcp

import (
	"fmt"

	"github.com/sahil87/gig/internal/clis"
)

// Content ownership mark and default user owner label.
const (
	OwnerField = "_gig_owner"
	OwnerUser  = "user"
)

// MCP server transports.
const (
	TransportStdio   = "stdio"
	TransportHTTP    = "http"
	TransportUnknown = "unknown"
)

// Row action values for install and rm.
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

// Status row state labels.
const (
	StateCurrent  = "current"
	StateStale    = "stale"
	StateDangling = "dangling"
	StateMissing  = "missing"
)

// MaxConfigSize bounds a config file gig reads or writes (4 MiB).
const MaxConfigSize = 4 << 20

// ServerSpec is the desired MCP server definition stored in mcp.d/<tool>.yaml
// and passed to installers. Env holds only $NAME references or boolean toggles.
type ServerSpec struct {
	Transport string            `yaml:"transport" json:"transport"`
	Argv      []string          `yaml:"argv,omitempty" json:"argv,omitempty"`
	URL       string            `yaml:"url,omitempty" json:"url,omitempty"`
	Env       map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
}

// ServerSummary is the redacted read-only view of one MCP server entry
// returned by `gig mcp ls`. Env values and HTTP header values are never read.
type ServerSummary struct {
	Name       string   `json:"name"`
	Transport  string   `json:"transport"`
	Owner      string   `json:"owner"`
	Command    []string `json:"command,omitempty"`
	URL        string   `json:"url,omitempty"`
	EnvKeys    []string `json:"env_keys,omitempty"`
	HeaderKeys []string `json:"header_keys,omitempty"`
}

// ListRow is one row of `gig mcp ls`.
type ListRow struct {
	CLI       string          `json:"cli"`
	Installed bool            `json:"installed"`
	Installer *string         `json:"installer"`
	Path      string          `json:"path"`
	Project   string          `json:"project,omitempty"`
	Key       string          `json:"key"`
	Found     bool            `json:"found"`
	Servers   []ServerSummary `json:"servers"`
	Detail    string          `json:"detail,omitempty"`
}

// CLIAction is one CLI's result in `gig mcp install` or `gig mcp rm`.
type CLIAction struct {
	CLI     string `json:"cli"`
	Path    string `json:"path,omitempty"`
	Action  string `json:"action"`
	Server  string `json:"server,omitempty"`
	Removed int    `json:"removed,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Error   string `json:"error,omitempty"`
}

// StatusRow is one row of `gig mcp status`.
type StatusRow struct {
	CLI      string `json:"cli"`
	Tool     string `json:"tool"`
	Server   string `json:"server"`
	Path     string `json:"path,omitempty"`
	Present  bool   `json:"present"`
	Current  bool   `json:"current"`
	Runnable *bool  `json:"runnable"`
	State    string `json:"state"`
	Detail   string `json:"detail"`
}

// Failed reports whether a status row represents a failure (stale or dangling).
func (r StatusRow) Failed() bool {
	return r.State == StateStale || r.State == StateDangling
}

// presentEntry is one server entry read from a CLI's config for snapshot
// comparison and collision checks.
type presentEntry struct {
	Summary ServerSummary
	Owner   string // raw _gig_owner value ("" for unmarked user-owned)
	RawKey  string // canonical JSON or normalized spec key for drift checks
}

// snapshot holds one read of a CLI's MCP config.
type snapshot struct {
	Path    string
	Found   bool
	Order   []string
	Entries map[string]presentEntry
	Problem string
}

type installResult struct {
	Path   string
	Action string
}

type removeResult struct {
	Path    string
	Action  string
	Removed int
}

type installer interface {
	Install(def *clis.Definition, tool, name string, spec ServerSpec, dryRun bool) (installResult, error)
	Remove(def *clis.Definition, tool, name string, dryRun bool) (removeResult, error)
	Present(def *clis.Definition) (snapshot, error)
	CurrentEntry(entry presentEntry, def *clis.Definition, tool, name string, spec ServerSpec) bool
}

var installerFor = map[string]func() installer{}

func registerInstaller(name string, make func() installer) { installerFor[name] = make }

// installerForDef returns the built-in MCP installer named by def.
func installerForDef(def *clis.Definition) (installer, error) {
	if def.MCP == nil || def.MCP.Installer == nil {
		return nil, fmt.Errorf("CLI %q has no MCP configuration", def.Name)
	}
	makeFn, ok := installerFor[def.MCP.Installer.Reader]
	if !ok {
		return nil, fmt.Errorf("CLI %q names an unknown MCP installer %q", def.Name, def.MCP.Installer.Reader)
	}
	return makeFn(), nil
}
