package chats

import (
	"math"
	"path"
	"strings"
	"time"
)

const (
	costSourceTranscript  = "transcript"
	costSourceFamilyTable = "family_table"
)

// priceRate holds offline USD-per-1M-tokens rates for one model family.
type priceRate struct {
	Input      float64
	Output     float64
	CacheRead  float64
	CacheWrite float64
}

var (
	rateClaudeOpusNew = priceRate{Input: 5.00, Output: 25.00, CacheRead: 0.50, CacheWrite: 6.25}
	rateClaudeOpusOld = priceRate{Input: 15.00, Output: 75.00, CacheRead: 1.50, CacheWrite: 18.75}
	rateClaudeSonnet  = priceRate{Input: 3.00, Output: 15.00, CacheRead: 0.30, CacheWrite: 3.75}
	rateClaudeHaiku   = priceRate{Input: 1.00, Output: 5.00, CacheRead: 0.10, CacheWrite: 1.25}

	rateGPTStandard = priceRate{Input: 2.50, Output: 10.00, CacheRead: 0.25, CacheWrite: 2.50}
	rateGPTMini     = priceRate{Input: 0.50, Output: 4.00, CacheRead: 0.05, CacheWrite: 0.50}
	rateGPTNano     = priceRate{Input: 0.25, Output: 2.00, CacheRead: 0.025, CacheWrite: 0.25}

	rateGeminiPro   = priceRate{Input: 1.25, Output: 10.00, CacheRead: 0.3125, CacheWrite: 1.25}
	rateGeminiFlash = priceRate{Input: 0.15, Output: 0.60, CacheRead: 0.0375, CacheWrite: 0.15}

	rateKimi = priceRate{Input: 0.60, Output: 2.50, CacheRead: 0.15, CacheWrite: 0.60}
)

// familyPrice returns approximate offline USD-per-1M-tokens rates for known
// model families, or false when the model family cannot be identified.
func familyPrice(model string) (priceRate, bool) {
	m := normalizeModelForPrice(model)
	if m == "" {
		return priceRate{}, false
	}
	switch {
	case isNewClaudeOpus(m):
		return rateClaudeOpusNew, true
	case strings.HasPrefix(m, "claude-opus-"):
		return rateClaudeOpusOld, true
	case strings.HasPrefix(m, "claude-sonnet-"):
		return rateClaudeSonnet, true
	case strings.HasPrefix(m, "claude-haiku-"):
		return rateClaudeHaiku, true
	case strings.HasPrefix(m, "gpt-"):
		return gptFamilyPrice(m), true
	case strings.HasPrefix(m, "gemini-"):
		if strings.Contains(m, "-flash") {
			return rateGeminiFlash, true
		}
		return rateGeminiPro, true
	case strings.HasPrefix(m, "kimi-"):
		return rateKimi, true
	default:
		return priceRate{}, false
	}
}

func normalizeModelForPrice(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" {
		return ""
	}
	if base, _, ok := strings.Cut(m, "#"); ok {
		m = base
	}
	m = path.Base(m)
	m, _ = splitAgyModelEffort(m)
	return m
}

func isNewClaudeOpus(m string) bool {
	if strings.HasPrefix(m, "claude-fable-") || strings.HasPrefix(m, "claude-mythos-") {
		return true
	}
	if rest, ok := strings.CutPrefix(m, "claude-opus-4-"); ok && len(rest) > 0 {
		if rest[0] >= '5' && rest[0] <= '9' {
			return true
		}
		// e.g. claude-opus-4-10 or higher
		if len(rest) >= 2 && rest[0] >= '1' && rest[0] <= '9' && rest[1] >= '0' && rest[1] <= '9' {
			return true
		}
	}
	if rest, ok := strings.CutPrefix(m, "claude-opus-"); ok && len(rest) > 0 {
		return rest[0] >= '5' && rest[0] <= '9'
	}
	return false
}

func gptFamilyPrice(m string) priceRate {
	if strings.Contains(m, "-nano") || strings.Contains(m, "-luna") {
		return rateGPTNano
	}
	if strings.Contains(m, "-mini") {
		return rateGPTMini
	}
	return rateGPTStandard
}

// sessionAccum accumulates cumulative session-wide totals across all turns
// in a single pass.
type sessionAccum struct {
	turns           int
	input           int
	output          int
	cacheRead       int
	cacheWrite      int
	firstTS         time.Time
	lastTS          time.Time
	sumDurationMs   float64
	lastModel       string
	costSum         float64
	resultCostSum   float64
	usedTranscript  bool
	usedFamilyTable bool
	costUnknown     bool
}

func (a *sessionAccum) observeTS(t time.Time) {
	if t.IsZero() {
		return
	}
	if a.firstTS.IsZero() || t.Before(a.firstTS) {
		a.firstTS = t
	}
	if a.lastTS.IsZero() || t.After(a.lastTS) {
		a.lastTS = t
	}
}

func (a *sessionAccum) addDuration(ms float64) {
	if ms > 0 {
		a.sumDurationMs += ms
	}
}

func (a *sessionAccum) recordResultCost(usd float64) {
	if usd > 0 {
		a.resultCostSum += usd
	}
}

func (a *sessionAccum) addTurn(model string, in, out, cacheRead, cacheWrite int, nativeCost, durationMs float64) {
	a.turns++
	a.input += in
	a.output += out
	a.cacheRead += cacheRead
	a.cacheWrite += cacheWrite
	a.addDuration(durationMs)

	if model != "" {
		a.lastModel = model
	}
	effectiveModel := model
	if effectiveModel == "" {
		effectiveModel = a.lastModel
	}

	if nativeCost > 0 {
		a.costSum += nativeCost
		a.usedTranscript = true
		return
	}
	if r, ok := familyPrice(effectiveModel); ok {
		turnCost := (float64(in)*r.Input + float64(out)*r.Output + float64(cacheRead)*r.CacheRead + float64(cacheWrite)*r.CacheWrite) / 1e6
		a.costSum += turnCost
		a.usedFamilyTable = true
		return
	}
	a.costUnknown = true
}

func (a *sessionAccum) build() *SessionStats {
	if a.turns == 0 {
		return nil
	}
	s := &SessionStats{
		Turns:            a.turns,
		InputTokens:      a.input,
		OutputTokens:     a.output,
		CacheReadTokens:  a.cacheRead,
		CacheWriteTokens: a.cacheWrite,
	}
	if !a.firstTS.IsZero() && a.lastTS.After(a.firstTS) {
		ms := a.lastTS.Sub(a.firstTS).Milliseconds()
		s.DurationMs = &ms
	} else if a.sumDurationMs > 0 {
		ms := int64(math.Round(a.sumDurationMs))
		s.DurationMs = &ms
	}
	switch {
	case !a.usedTranscript && a.resultCostSum > 0:
		rounded := round4(a.resultCostSum)
		s.EstimatedCostUSD = &rounded
		s.CostSource = ptr(costSourceTranscript)
	case !a.costUnknown && (a.usedTranscript || a.usedFamilyTable):
		rounded := round4(a.costSum)
		s.EstimatedCostUSD = &rounded
		if a.usedFamilyTable {
			s.CostSource = ptr(costSourceFamilyTable)
		} else {
			s.CostSource = ptr(costSourceTranscript)
		}
	}
	return s
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
