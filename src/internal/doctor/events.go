package doctor

import (
	"sort"
	"strings"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/events"
	"github.com/sahil87/gig/internal/launch"
)

// CheckHooksPrefix names one installed CLI's lifecycle-hooks row, e.g.
// hooks:claude.
const CheckHooksPrefix = "hooks:"

// CheckHookSubPrefix names one lifecycle-hook subscriber row, e.g.
// hook-sub:hexokit.
const CheckHookSubPrefix = "hook-sub:"

// captureEventsChecks reports, per installed CLI that holds marked lifecycle
// entries, whether they are current and runnable. It reads files only (no
// exec) and mirrors `gig hooks status`. A stale or dangling entry warns and
// never fails: the entries belong to another tool, and `gig hooks status` is
// the command that exits 1.
func captureEventsChecks(root string, defs []*clis.Definition) []Check {
	var all []*clis.Definition
	byName := map[string]*clis.Definition{}
	for _, def := range defs {
		if def.HasEvents() {
			all = append(all, def)
			byName[def.Name] = def
		}
	}
	records, _ := events.ReadRecords(root)
	rows, err := events.Status(events.StatusOptions{Root: root, All: all, Installed: launch.Installed, Records: records})
	if err != nil {
		return nil
	}
	byCLI := map[string][]events.StatusRow{}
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
			switch row.State() {
			case "current":
				details = append(details, row.Tool+" current")
			case "missing":
				// present false handled above
			default:
				warn = true
				// A row that already explains itself (a read problem or a
				// shared config path) keeps its own detail.
				if row.Detail != "" && row.Detail != "entries differ from what install would write from the record" {
					details = append(details, row.Detail)
					continue
				}
				details = append(details, row.Tool+" "+row.State())
			}
		}
		if !present {
			continue
		}
		detail := strings.Join(details, ", ")
		if warn {
			detail += "; run gig hooks status"
			checks = append(checks, Check{CheckHooksPrefix + cli, Warn, detail})
		} else {
			checks = append(checks, Check{CheckHooksPrefix + cli, OK, detail})
		}
	}
	subs, _ := events.SubscribersStatus(root)
	if len(subs) > 0 {
		relayInstalled := events.RelayInstalled(root)
		for _, sub := range subs {
			var issues []string
			if !sub.Runnable {
				issues = append(issues, sub.Detail+"; run gig hooks status")
			}
			if !relayInstalled {
				issues = append(issues, "gig relay hooks not installed; run gig hooks install")
			}
			if len(issues) == 0 {
				checks = append(checks, Check{CheckHookSubPrefix + sub.Tool, OK, "runnable (" + sub.Argv[0] + ")"})
			} else {
				checks = append(checks, Check{CheckHookSubPrefix + sub.Tool, Warn, strings.Join(issues, "; ")})
			}
		}
	}
	return checks
}
