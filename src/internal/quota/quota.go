// Package quota reads strictly local, non-secret quota and rate-limit
// snapshots for agent CLIs. It never calls provider HTTP APIs, never reads
// credential files, and is never called on the resolve path (Constitution III
// and VII).
package quota

import (
	"context"
	"sync"
	"time"

	"github.com/sahil87/gig/internal/clis"
)

// CheckTimeout bounds one quota.argv subprocess probe.
const CheckTimeout = 3 * time.Second

// Window describes one rate-limit or quota window.
type Window struct {
	Name          string   `json:"name"`
	UsedPercent   *float64 `json:"used_percent,omitempty"`
	WindowMinutes *int     `json:"window_minutes,omitempty"`
	ResetAt       string   `json:"reset_at,omitempty"`
}

// Result is one CLI's local non-secret quota snapshot.
type Result struct {
	CLI       string   `json:"cli"`
	Available bool     `json:"available"`
	Windows   []Window `json:"windows"`
	ResetAt   string   `json:"reset_at,omitempty"`
	Note      string   `json:"note,omitempty"`
}

// CheckAll evaluates local non-secret quota for each definition concurrently
// and returns results in the same order as defs.
func CheckAll(ctx context.Context, defs []*clis.Definition, installed func(*clis.Definition) bool) []Result {
	results := make([]Result, len(defs))
	if len(defs) == 0 {
		return results
	}
	var wg sync.WaitGroup
	wg.Add(len(defs))
	for i, def := range defs {
		go func(idx int, d *clis.Definition) {
			defer wg.Done()
			results[idx] = CheckOne(ctx, d, installed)
		}(i, def)
	}
	wg.Wait()
	return results
}

// CheckOne evaluates local non-secret quota for a single CLI definition.
func CheckOne(ctx context.Context, def *clis.Definition, installed func(*clis.Definition) bool) Result {
	if def.Quota == nil {
		return Result{
			CLI:       def.Name,
			Available: false,
			Windows:   []Window{},
			Note:      "no local non-secret quota source",
		}
	}
	if def.Quota.Reader == clis.QuotaReaderCodex {
		return checkCodex(def.Name)
	}
	if len(def.Quota.Argv) > 0 {
		if installed != nil && !installed(def) {
			return Result{
				CLI:       def.Name,
				Available: false,
				Windows:   []Window{},
				Note:      "not installed",
			}
		}
		return checkArgv(ctx, def.Name, def.Quota.Argv)
	}
	return Result{
		CLI:       def.Name,
		Available: false,
		Windows:   []Window{},
		Note:      "unknown quota reader",
	}
}

// earliestResetAt returns the earliest RFC 3339 timestamp across windows, or
// the first non-empty ResetAt if none parse as RFC 3339.
func earliestResetAt(windows []Window) string {
	var best string
	var bestTime time.Time
	for _, w := range windows {
		if w.ResetAt == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, w.ResetAt)
		if err != nil {
			if best == "" {
				best = w.ResetAt
			}
			continue
		}
		if bestTime.IsZero() || t.Before(bestTime) {
			bestTime = t
			best = t.UTC().Format(time.RFC3339)
		}
	}
	return best
}
