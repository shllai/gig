package chats

import "strings"

type piStatsLine struct {
	Type          string `json:"type"`
	Timestamp     string `json:"timestamp"`
	ThinkingLevel string `json:"thinkingLevel"`
	Message       struct {
		Role          string  `json:"role"`
		Provider      string  `json:"provider"`
		Model         string  `json:"model"`
		ThinkingLevel string  `json:"thinkingLevel"`
		DurationMs    float64 `json:"durationMs"`
		Usage         *struct {
			Input       int `json:"input"`
			Output      int `json:"output"`
			CacheRead   int `json:"cacheRead"`
			CacheWrite  int `json:"cacheWrite"`
			TotalTokens int `json:"totalTokens"`
			Cost        *struct {
				Total             float64 `json:"total"`
				TotalFromProvider float64 `json:"totalFromProvider"`
			} `json:"cost"`
		} `json:"usage"`
	} `json:"message"`
}

type piStatsScanner struct {
	m             measurement
	have          bool
	thinkingLevel string
	acc           sessionAccum
}

func newPiStatsScanner() *piStatsScanner { return &piStatsScanner{} }

func (s *piStatsScanner) Feed(line []byte) {
	var l piStatsLine
	if !decodeLine(line, &l) {
		return
	}
	ts := parseTime(l.Timestamp)
	s.acc.observeTS(ts)
	switch {
	case l.Type == "thinking_level_change":
		if l.ThinkingLevel != "" {
			s.thinkingLevel = l.ThinkingLevel
		}
	case l.Type == "compaction", l.Type == "model_change":
		s.have = false
	case l.Type == "message" && l.Message.Role == "assistant" && l.Message.Usage != nil:
		u := l.Message.Usage
		used := u.TotalTokens
		if used <= 0 {
			used = u.Input + u.CacheRead + u.CacheWrite + u.Output
		}
		if used <= 0 {
			return
		}
		effort := l.Message.ThinkingLevel
		if effort == "" {
			effort = s.thinkingLevel
		}
		model := piModel(l.Message.Provider, l.Message.Model)
		s.m = measurement{
			Model:      model,
			Effort:     effort,
			Used:       used,
			Output:     intPtr(u.Output),
			TPS:        tokensPerSecond(u.Output, l.Message.DurationMs/1000),
			ObservedAt: ts,
		}
		s.have = true
		var nativeCost float64
		if u.Cost != nil {
			if u.Cost.Total > 0 {
				nativeCost = u.Cost.Total
			} else if u.Cost.TotalFromProvider > 0 {
				nativeCost = u.Cost.TotalFromProvider
			}
		}
		s.acc.addTurn(model, u.Input, u.Output, u.CacheRead, u.CacheWrite, nativeCost, l.Message.DurationMs)
	}
}

func (s *piStatsScanner) Finish() (measurement, *SessionStats, bool) {
	if !s.have {
		return measurement{}, nil, false
	}
	return s.m, s.acc.build(), true
}

// piModel qualifies a bare model id with its provider, the form `pi
// --list-models` and gig's model cache use.
func piModel(provider, model string) string {
	if model == "" || provider == "" || strings.Contains(model, "/") {
		return model
	}
	return provider + "/" + model
}
