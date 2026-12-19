package quota

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

const (
	codexTailLimit   = 2 << 20
	maxCodexRollouts = 5
)

type codexRolloutFile struct {
	path string
	mod  time.Time
}

type codexQuotaLine struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type codexQuotaPayload struct {
	Type       string           `json:"type"`
	RateLimits *codexRateLimits `json:"rate_limits"`
}

type codexRateLimits struct {
	PlanType  string           `json:"plan_type"`
	Primary   *codexRateWindow `json:"primary"`
	Secondary *codexRateWindow `json:"secondary"`
}

type codexRateWindow struct {
	UsedPercent   *float64 `json:"used_percent"`
	WindowMinutes *int     `json:"window_minutes"`
	ResetsAt      float64  `json:"resets_at"`
}

func checkCodex(cliName string) Result {
	files := findCodexRollouts(codexRoot())
	limit := min(len(files), maxCodexRollouts)
	for _, f := range files[:limit] {
		if res, ok := readCodexRolloutQuota(cliName, f.path); ok {
			return res
		}
	}
	return Result{
		CLI:       cliName,
		Available: false,
		Windows:   []Window{},
		Note:      "no local rate-limit snapshot found",
	}
}

func codexRoot() string {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

// findCodexRollouts walks <root>/sessions/<Y>/<M>/<D>/rollout-*.jsonl using
// literal os.ReadDir calls (never globbing $CODEX_HOME) and sorts newest first.
func findCodexRollouts(root string) []codexRolloutFile {
	sessions := filepath.Join(root, "sessions")
	var files []codexRolloutFile
	for _, y := range readDirNames(sessions) {
		yDir := filepath.Join(sessions, y)
		for _, m := range readDirNames(yDir) {
			mDir := filepath.Join(yDir, m)
			for _, d := range readDirNames(mDir) {
				dDir := filepath.Join(mDir, d)
				for _, name := range readDirNames(dDir) {
					if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
						continue
					}
					p := filepath.Join(dDir, name)
					info, err := os.Stat(p)
					if err != nil || !info.Mode().IsRegular() {
						continue
					}
					files = append(files, codexRolloutFile{path: p, mod: info.ModTime()})
				}
			}
		}
	}
	sort.SliceStable(files, func(i, j int) bool {
		if files[i].mod.Equal(files[j].mod) {
			return files[i].path > files[j].path
		}
		return files[i].mod.After(files[j].mod)
	})
	return files
}

func readDirNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func readCodexRolloutQuota(cliName, path string) (Result, bool) {
	data, err := readRegularTail(path, codexTailLimit)
	if err != nil {
		return Result{}, false
	}
	var latest *codexRateLimits
	forEachTailLine(data, func(line []byte) {
		var l codexQuotaLine
		if json.Unmarshal(line, &l) != nil || l.Type != "event_msg" || len(l.Payload) == 0 {
			return
		}
		var p codexQuotaPayload
		if json.Unmarshal(l.Payload, &p) != nil || p.Type != "token_count" || p.RateLimits == nil {
			return
		}
		if p.RateLimits.Primary != nil || p.RateLimits.Secondary != nil {
			latest = p.RateLimits
		}
	})
	if latest == nil {
		return Result{}, false
	}
	windows := make([]Window, 0, 2)
	if latest.Primary != nil {
		windows = append(windows, buildCodexWindow("primary", latest.Primary))
	}
	if latest.Secondary != nil {
		windows = append(windows, buildCodexWindow("secondary", latest.Secondary))
	}
	if len(windows) == 0 {
		return Result{}, false
	}
	var note string
	if plan := strings.Join(strings.Fields(latest.PlanType), " "); plan != "" {
		note = "plan: " + plan
	}
	return Result{
		CLI:       cliName,
		Available: true,
		Windows:   windows,
		ResetAt:   earliestResetAt(windows),
		Note:      note,
	}, true
}

func buildCodexWindow(name string, w *codexRateWindow) Window {
	win := Window{Name: name}
	if w.UsedPercent != nil {
		v := math.Round(*w.UsedPercent*10) / 10
		win.UsedPercent = &v
	}
	if w.WindowMinutes != nil {
		m := *w.WindowMinutes
		win.WindowMinutes = &m
	}
	if w.ResetsAt > 0 {
		win.ResetAt = time.Unix(int64(w.ResetsAt), 0).UTC().Format(time.RFC3339)
	}
	return win
}

func readRegularTail(path string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	start := max(info.Size()-limit, 0)
	data, err := io.ReadAll(io.NewSectionReader(f, start, info.Size()-start))
	if err != nil || start == 0 {
		return data, err
	}
	var prev [1]byte
	if _, err := f.ReadAt(prev[:], start-1); err != nil {
		return nil, err
	}
	if prev[0] == '\n' {
		return data, nil
	}
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return data[i+1:], nil
	}
	return nil, nil
}

func forEachTailLine(data []byte, fn func([]byte)) {
	for len(data) > 0 {
		line := data
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			data = nil
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			fn(line)
		}
	}
}
