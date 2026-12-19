package clis

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Closed vocabulary of built-in MCP config installers.
const (
	MCPInstallerJSONMap      = "json-map"
	MCPInstallerTOMLTable    = "toml-table"
	MCPInstallerOpenCodeJSON = "opencode-json"
)

// MCPInstallers lists the known MCP installers in canonical order.
var MCPInstallers = []string{
	MCPInstallerJSONMap,
	MCPInstallerTOMLTable,
	MCPInstallerOpenCodeJSON,
}

// MCPInstaller names the built-in installer that reads/writes a CLI's MCP config.
type MCPInstaller struct {
	Reader string `yaml:"reader" json:"reader"`
}

// MCP describes where and how an agent CLI stores its MCP server configuration.
type MCP struct {
	Installer *MCPInstaller `yaml:"installer" json:"installer"`
	Path      string        `yaml:"path" json:"path"`
	Project   string        `yaml:"project,omitempty" json:"project,omitempty"`
	Key       string        `yaml:"key" json:"key"`
}

// HasMCP reports whether the definition carries an mcp block.
func (d *Definition) HasMCP() bool { return d.MCP != nil }

func cloneMCP(m *MCP) *MCP {
	if m == nil {
		return nil
	}
	out := &MCP{
		Path:    m.Path,
		Project: m.Project,
		Key:     m.Key,
	}
	if m.Installer != nil {
		out.Installer = &MCPInstaller{Reader: m.Installer.Reader}
	}
	return out
}

func checkMCP(m *MCP) error {
	if m == nil {
		return nil
	}
	if m.Installer == nil {
		return errors.New("mcp.installer is required")
	}
	if m.Installer.Reader == "" {
		return errors.New("mcp.installer.reader is required")
	}
	if !slices.Contains(MCPInstallers, m.Installer.Reader) {
		return fmt.Errorf("mcp.installer.reader %q is not a known installer (known: %s)", m.Installer.Reader, strings.Join(MCPInstallers, ", "))
	}
	if !validUserPath(m.Path) {
		return fmt.Errorf("mcp.path %q must be ~, a ~/ or / path, or ${NAME:-default} with no .. segment", m.Path)
	}
	if m.Project != "" && !validSkillProject(m.Project) {
		return fmt.Errorf("mcp.project %q must be relative: no leading / or ~, no .. segment and no $", m.Project)
	}
	if m.Key == "" {
		return errors.New("mcp.key is required and must not be empty")
	}
	for _, seg := range strings.Split(m.Key, ".") {
		if !tomlBareKeyRE.MatchString(seg) {
			return fmt.Errorf("mcp.key %q must be dot-separated segments matching ^[A-Za-z0-9_-]+$", m.Key)
		}
	}
	return nil
}
