package chats

// claudeSyntheticModel is the placeholder model Claude Code records on
// messages it wrote itself.
const claudeSyntheticModel = "<synthetic>"

type claudeStatsLine struct {
	Type          string  `json:"type"`
	Subtype       string  `json:"subtype"`
	IsSidechain   bool    `json:"isSidechain"`
	Timestamp     string  `json:"timestamp"`
	Effort        string  `json:"effort"`
	PerTurnEffort string  `json:"perTurnEffort"`
	CostUSD       float64 `json:"costUSD"`
	TotalCostUSD  float64 `json:"total_cost_usd"`
	DurationMs    float64 `json:"durationMs"`
	Message       struct {
		Model string `json:"model"`
		Usage *struct {
			Input         int `json:"input_tokens"`
			CacheRead     int `json:"cache_read_input_tokens"`
			CacheCreation int `json:"cache_creation_input_tokens"`
			Output        int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

type claudeStatsScanner struct {
	m    measurement
	have bool
	acc  sessionAccum
}

func newClaudeStatsScanner() *claudeStatsScanner { return &claudeStatsScanner{} }

func (s *claudeStatsScanner) Feed(line []byte) {
	var l claudeStatsLine
	if !decodeLine(line, &l) {
		return
	}
	ts := parseTime(l.Timestamp)
	if !l.IsSidechain {
		s.acc.observeTS(ts)
	}
	switch {
	case l.Type == "summary":
		s.have = false
	case l.Type == "system":
		if l.DurationMs > 0 {
			s.acc.addDuration(l.DurationMs)
		}
		if l.Subtype == "compact_boundary" {
			s.have = false
		}
	case l.Type == "result":
		s.acc.recordResultCost(l.TotalCostUSD)
	case l.Type == "assistant" && !l.IsSidechain && l.Message.Usage != nil:
		u := l.Message.Usage
		used := u.Input + u.CacheRead + u.CacheCreation + u.Output
		if used <= 0 {
			return
		}
		model := l.Message.Model
		if model == claudeSyntheticModel {
			model = ""
		}
		effort := l.Effort
		if effort == "" {
			effort = l.PerTurnEffort
		}
		s.m = measurement{Model: model, Effort: effort, Used: used, Output: intPtr(u.Output), ObservedAt: ts}
		s.have = true
		s.acc.addTurn(model, u.Input, u.Output, u.CacheRead, u.CacheCreation, l.CostUSD, 0)
	}
}

func (s *claudeStatsScanner) Finish() (measurement, *SessionStats, bool) {
	if !s.have {
		return measurement{}, nil, false
	}
	return s.m, s.acc.build(), true
}
