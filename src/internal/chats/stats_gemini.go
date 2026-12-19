package chats

import "strings"

// googlePlannerResponse is the agy transcript step that carries a model call's
// token counts.
const googlePlannerResponse = "PLANNER_RESPONSE"

// agyEffortSuffixes is the effort vocabulary agy appends to model variant IDs.
var agyEffortSuffixes = []string{"none", "low", "medium", "high", "xhigh", "max"}

type googleStatsLine struct {
	Type      string `json:"type"`
	Model     string `json:"model"`
	CreatedAt string `json:"created_at"`
	Timestamp string `json:"timestamp"`
	// agy's flat counts.
	InputTokens      int `json:"input_tokens"`
	CacheReadTokens  int `json:"cache_read_tokens"`
	CacheWriteTokens int `json:"cache_write_tokens"`
	OutputTokens     int `json:"output_tokens"`
	// gemini's per-message summary.
	Tokens *struct {
		Input    int `json:"input"`
		Output   int `json:"output"`
		Cached   int `json:"cached"`
		Thoughts int `json:"thoughts"`
		Tool     int `json:"tool"`
		Total    int `json:"total"`
	} `json:"tokens"`
}

type googleStatsScanner struct {
	m    measurement
	have bool
	acc  sessionAccum
}

func newGoogleStatsScanner() *googleStatsScanner { return &googleStatsScanner{} }

func (s *googleStatsScanner) Feed(line []byte) {
	var l googleStatsLine
	if !decodeLine(line, &l) {
		return
	}
	observed := parseTime(l.CreatedAt)
	if observed.IsZero() {
		observed = parseTime(l.Timestamp)
	}
	s.acc.observeTS(observed)

	var used, in, out, cacheRead, cacheWrite int
	model, effort := l.Model, ""
	switch {
	case l.Type == googlePlannerResponse:
		in, out = l.InputTokens, l.OutputTokens
		cacheRead, cacheWrite = l.CacheReadTokens, l.CacheWriteTokens
		used = in + cacheRead + out
		model, effort = splitAgyModelEffort(l.Model)
	case l.Type == "gemini" && l.Tokens != nil:
		t := l.Tokens
		in, out, cacheRead = t.Input, t.Output+t.Thoughts, t.Cached
		used = t.Total
		if used <= 0 {
			used = t.Input + t.Output + t.Thoughts + t.Tool
		}
	default:
		return
	}
	if used <= 0 {
		return
	}
	s.m = measurement{Model: model, Effort: effort, Used: used, Output: intPtr(out), ObservedAt: observed}
	s.have = true
	s.acc.addTurn(model, in, out, cacheRead, cacheWrite, 0, 0)
}

func (s *googleStatsScanner) Finish() (measurement, *SessionStats, bool) {
	if !s.have {
		return measurement{}, nil, false
	}
	return s.m, s.acc.build(), true
}

// splitAgyModelEffort splits an agy model variant ending in a known effort
// suffix (e.g. "gemini-4-carbon-high") into its family model and effort.
func splitAgyModelEffort(model string) (string, string) {
	for _, level := range agyEffortSuffixes {
		if family, ok := strings.CutSuffix(model, "-"+level); ok && family != "" {
			return family, level
		}
	}
	return model, ""
}
