package chats

import (
	"encoding/json"
	"slices"
)

// codexResetEvents are the event_msg payload types that end the window a
// token_count measured: a new turn, a compaction or a rollback.
var codexResetEvents = []string{"turn_started", "task_started", "context_compacted", "thread_rolled_back"}

type codexLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexTokenUsage struct {
	InputTokens           int `json:"input_tokens"`
	CachedInputTokens     int `json:"cached_input_tokens"`
	CacheWriteInputTokens int `json:"cache_write_input_tokens"`
	TotalTokens           int `json:"total_tokens"`
	OutputTokens          int `json:"output_tokens"`
	ReasoningOutputTokens int `json:"reasoning_output_tokens"`
}

type codexPayload struct {
	Type   string `json:"type"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
	Info   *struct {
		Last               codexTokenUsage `json:"last_token_usage"`
		Total              codexTokenUsage `json:"total_token_usage"`
		ModelContextWindow int             `json:"model_context_window"`
	} `json:"info"`
}

// codexScan is the running state of one pass over a rollout.
type codexScan struct {
	m       measurement
	have    bool // a token_count was accepted
	invalid bool // something ended its window since
	model   string
	effort  string
	lastSum int // the cumulative total of the accepted token_count
	acc     sessionAccum
}

func newCodexStatsScanner() *codexScan { return &codexScan{} }

func (s *codexScan) Feed(line []byte) {
	var l codexLine
	if !decodeLine(line, &l) {
		return
	}
	s.acc.observeTS(parseTime(l.Timestamp))
	var p codexPayload
	if len(l.Payload) > 0 {
		_ = json.Unmarshal(l.Payload, &p) // a payload of another shape reads as empty
	}
	s.consume(l, p)
}

func (s *codexScan) Finish() (measurement, *SessionStats, bool) {
	if !s.have || s.invalid {
		return measurement{}, nil, false
	}
	return s.m, s.acc.build(), true
}

func (s *codexScan) consume(l codexLine, p codexPayload) {
	switch {
	case l.Type == "turn_context":
		if p.Model != "" && s.model != "" && p.Model != s.model && s.have {
			s.invalid = true
		}
		if p.Model != "" {
			s.model = p.Model
		}
		if p.Effort != "" {
			s.effort = p.Effort
		}
	case l.Type == "compacted":
		s.invalid = true
	case l.Type == "event_msg" && slices.Contains(codexResetEvents, p.Type):
		s.invalid = true
	case l.Type == "event_msg" && p.Type == "token_count":
		s.tokenCount(l, p)
	}
}

func (s *codexScan) tokenCount(l codexLine, p codexPayload) {
	if p.Info == nil || p.Info.Last.TotalTokens <= 0 {
		return
	}
	sum := p.Info.Total.TotalTokens
	if s.have && sum > 0 && sum == s.lastSum {
		return // a replayed event
	}
	last := p.Info.Last
	out := last.OutputTokens + last.ReasoningOutputTokens
	cached := last.CachedInputTokens
	cacheWrite := last.CacheWriteInputTokens
	in := last.InputTokens
	if in == 0 && last.TotalTokens > 0 {
		in = max(last.TotalTokens-out-cached-cacheWrite, 0)
	}
	s.m = measurement{
		Model:      s.model,
		Effort:     s.effort,
		Used:       last.TotalTokens,
		Capacity:   max(p.Info.ModelContextWindow, 0),
		Output:     intPtr(out),
		ObservedAt: parseTime(l.Timestamp),
	}
	s.have, s.invalid, s.lastSum = true, false, sum
	s.acc.addTurn(s.model, in, out, cached, cacheWrite, 0, 0)
}
