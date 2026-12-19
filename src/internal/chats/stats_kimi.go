package chats

type kimiStatsLine struct {
	Type           string  `json:"type"`
	Time           float64 `json:"time"`
	Model          string  `json:"model"`
	ThinkingEffort string  `json:"thinkingEffort"`
	UsageScope     string  `json:"usageScope"`
	Tokens         int     `json:"tokens"`
	Usage          struct {
		InputOther         int `json:"inputOther"`
		InputCacheRead     int `json:"inputCacheRead"`
		InputCacheCreation int `json:"inputCacheCreation"`
		Output             int `json:"output"`
	} `json:"usage"`
}

type kimiStatsScanner struct {
	m      measurement
	have   bool
	start  float64 // time of the latest turn.prompt or tools.settled, ms
	effort string
	acc    sessionAccum
}

func newKimiStatsScanner() *kimiStatsScanner { return &kimiStatsScanner{} }

func (s *kimiStatsScanner) Feed(line []byte) {
	var l kimiStatsLine
	if !decodeLine(line, &l) {
		return
	}
	ts := epochMillis(l.Time)
	s.acc.observeTS(ts)
	switch l.Type {
	case "profile.bind":
		if l.ThinkingEffort != "" {
			s.effort = l.ThinkingEffort
		}
	case "turn.prompt", "tools.settled":
		s.start = l.Time
	case "usage.record":
		if l.UsageScope != "" && l.UsageScope != "turn" {
			return
		}
		u := l.Usage
		used := u.InputOther + u.InputCacheRead + u.InputCacheCreation + u.Output
		if used <= 0 {
			return
		}
		s.m = measurement{Model: l.Model, Effort: s.effort, Used: used, Output: intPtr(u.Output), ObservedAt: ts}
		if s.start > 0 && l.Time > s.start {
			s.m.TPS = tokensPerSecond(u.Output, (l.Time-s.start)/1000)
		}
		s.have, s.start = true, 0
		s.acc.addTurn(l.Model, u.InputOther, u.Output, u.InputCacheRead, u.InputCacheCreation, 0, 0)
	case "token_counting.turn_recorded", "token_counting.measured":
		if s.have && l.Tokens > 0 {
			s.m.Used, s.m.ObservedAt = l.Tokens, ts
		}
	}
}

func (s *kimiStatsScanner) Finish() (measurement, *SessionStats, bool) {
	if !s.have {
		return measurement{}, nil, false
	}
	return s.m, s.acc.build(), true
}
