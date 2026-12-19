package chats

type copilotStatsLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Data      struct {
		Usage *struct {
			Model              string  `json:"model"`
			InputTokens        int     `json:"inputTokens"`
			OutputTokens       int     `json:"outputTokens"`
			ReasoningTokens    int     `json:"reasoningTokens"`
			CacheReadTokens    int     `json:"cacheReadTokens"`
			CacheWriteTokens   int     `json:"cacheWriteTokens"`
			MaxPromptTokens    int     `json:"maxPromptTokens"`
			Duration           float64 `json:"duration"`
			TimeToFirstTokenMs float64 `json:"timeToFirstTokenMs"`
			Cost               float64 `json:"cost"`
		} `json:"usage"`
	} `json:"data"`
}

type copilotStatsScanner struct {
	m    measurement
	have bool
	acc  sessionAccum
}

func newCopilotStatsScanner() *copilotStatsScanner { return &copilotStatsScanner{} }

func (s *copilotStatsScanner) Feed(line []byte) {
	var l copilotStatsLine
	if !decodeLine(line, &l) {
		return
	}
	ts := parseTime(l.Timestamp)
	s.acc.observeTS(ts)
	if l.Type != "session.usage_record" || l.Data.Usage == nil {
		return
	}
	u := l.Data.Usage
	used := u.InputTokens + u.OutputTokens
	if used <= 0 {
		return
	}
	out := u.OutputTokens + u.ReasoningTokens
	s.m = measurement{
		Model:      u.Model,
		Used:       used,
		Capacity:   max(u.MaxPromptTokens, 0),
		Output:     intPtr(out),
		TPS:        tokensPerSecond(out, copilotGenerationSeconds(u.Duration, u.TimeToFirstTokenMs)),
		ObservedAt: ts,
	}
	s.have = true
	s.acc.addTurn(u.Model, u.InputTokens, out, u.CacheReadTokens, u.CacheWriteTokens, u.Cost, u.Duration)
}

func (s *copilotStatsScanner) Finish() (measurement, *SessionStats, bool) {
	if !s.have {
		return measurement{}, nil, false
	}
	return s.m, s.acc.build(), true
}

// copilotGenerationSeconds is the time spent generating: the request duration
// less the wait for the first token when that is known and shorter.
func copilotGenerationSeconds(durationMs, firstTokenMs float64) float64 {
	if firstTokenMs > 0 && durationMs > firstTokenMs {
		return (durationMs - firstTokenMs) / 1000
	}
	return durationMs / 1000
}
