package doctor

import (
	"sort"
	"strings"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/launch"
	"github.com/sahil87/gig/internal/mcp"
)

// CheckMCPPrefix names one installed CLI's MCP row, e.g. mcp:claude.
const CheckMCPPrefix = "mcp:"

// captureMCPChecks reports, per installed CLI that holds marked MCP entries,
// whether they are current and runnable. It reads files and probes PATH only
// and mirrors `gig mcp status`. A stale or dangling entry warns and never fails.
func captureMCPChecks(root string, defs []*clis.Definition) []Check {
	var all []*clis.Definition
	byName := map[string]*clis.Definition{}
	for _, def := range defs {
		if def.HasMCP() {
			all = append(all, def)
			byName[def.Name] = def
		}
	}
	records, _ := mcp.ReadRecords(root)
	rows, err := mcp.Status(mcp.StatusOptions{Root: root, All: all, Installed: launch.Installed, Records: records})
	if err != nil {
		return nil
	}
	byCLI := map[string][]mcp.StatusRow{}
	var order []string
	for _, row := range rows {
		if _, seen := byCLI[row.CLI]; !seen {
			order = append(order, row.CLI)
		}
		byCLI[row.CLI] = append(byCLI[row.CLI], row)
	}
	sort.Strings(order)

	var checks []Check
	for _, cli := range order {
		def, ok := byName[cli]
		if !ok || !launch.Installed(def) {
			continue
		}
		present := false
		warn := false
		var details []string
		for _, row := range byCLI[cli] {
			if !row.Present {
				continue
			}
			present = true
			switch row.State {
			case mcp.StateCurrent:
				details = append(details, row.Tool+"/"+row.Server+" current")
			case mcp.StateMissing:
				// handled by !row.Present
			default:
				warn = true
				if row.Tool == "*" {
					details = append(details, row.Detail)
					continue
				}
				details = append(details, row.Tool+"/"+row.Server+" "+row.State)
			}
		}
		if !present {
			continue
		}
		detail := strings.Join(details, ", ")
		if warn {
			detail += "; run gig mcp status"
			checks = append(checks, Check{CheckMCPPrefix + cli, Warn, detail})
		} else {
			checks = append(checks, Check{CheckMCPPrefix + cli, OK, detail})
		}
	}
	return checks
}
