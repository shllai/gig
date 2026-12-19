package render

import (
	"fmt"
	"strings"

	"github.com/sahil87/gig/internal/mcp"
)

// MCPList renders `gig mcp ls`: one row per CLI.
func MCPList(rows []mcp.ListRow) string {
	table := make([][]string, 0, len(rows))
	for _, row := range rows {
		installer := emptyValue
		if row.Installer != nil {
			installer = *row.Installer
		}
		servers := emptyValue
		if len(row.Servers) > 0 {
			parts := make([]string, len(row.Servers))
			for i, s := range row.Servers {
				parts[i] = fmt.Sprintf("%s(%s)", s.Name, s.Owner)
			}
			servers = strings.Join(parts, ",")
		}
		table = append(table, []string{
			EscapeCell(row.CLI),
			EscapeCell(installer),
			EscapeCell(orDash(row.Path)),
			EscapeCell(servers),
			detailCell(row.Detail),
		})
	}
	return columns([]string{"CLI", "INSTALLER", "PATH", "SERVERS", "DETAIL"}, table)
}

// MCPStatus renders `gig mcp status`: one row per (cli, tool, server).
func MCPStatus(rows []mcp.StatusRow) string {
	table := make([][]string, 0, len(rows))
	for _, row := range rows {
		table = append(table, []string{
			EscapeCell(row.CLI),
			EscapeCell(row.Tool),
			EscapeCell(row.Server),
			EscapeCell(row.State),
			EscapeCell(orDash(row.Path)),
			detailCell(row.Detail),
		})
	}
	return columns([]string{"CLI", "TOOL", "SERVER", "STATE", "PATH", "DETAIL"}, table)
}
