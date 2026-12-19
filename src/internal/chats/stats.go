package chats

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"github.com/sahil87/gig/internal/clis"
)

const (
	// statsTailLimit bounds the tail fallback for oversized files (> statsScanLimit).
	statsTailLimit = 2 << 20
	// statsScanLimit bounds full streaming scans for cumulative session stats.
	statsScanLimit = 128 << 20
	// statsMaxLineBytes bounds one JSONL line during streaming so a pathological
	// line cannot cause unbounded memory allocation.
	statsMaxLineBytes = 16 << 20
)

// statsExport names the parser for an exported chat (opencode), which has no
// file reader of its own.
const statsExport = "export"

// ErrNoMeasurement is the sentinel for a located chat that holds no valid
// current-window usage measurement: no assistant turn yet, or the last event
// was a compaction, rollback or model change with no turn after it.
var ErrNoMeasurement = errors.New("no current-window usage measurement yet")

// SessionStats holds cumulative session-wide totals across all turns in a
// transcript. All fields are numeric/metadata only — never conversation text
// (Constitution X).
type SessionStats struct {
	Turns            int      `json:"turns"`
	InputTokens      int      `json:"input_tokens"`
	OutputTokens     int      `json:"output_tokens"`
	CacheReadTokens  int      `json:"cache_read_tokens"`
	CacheWriteTokens int      `json:"cache_write_tokens"`
	DurationMs       *int64   `json:"duration_ms"`
	EstimatedCostUSD *float64 `json:"estimated_cost_usd"`
	CostSource       *string  `json:"cost_source"`
}

// Stats is the `gig chat stats` result: the context window the latest turn of
// a chat occupied, plus optional cumulative session totals. It carries numbers,
// a model id, an effort level and a timestamp, never conversation text
// (Constitution X).
type Stats struct {
	Chat           string        `json:"chat"`
	CLI            string        `json:"cli"`
	ID             string        `json:"id"`
	Model          *string       `json:"model"`
	Effort         *string       `json:"effort"`
	UsedTokens     int           `json:"used_tokens"`
	CapacityTokens *int          `json:"capacity_tokens"`
	CapacitySource *string       `json:"capacity_source"`
	OutputTokens   *int          `json:"output_tokens"`
	TPS            *float64      `json:"tps"`
	ObservedAt     string        `json:"observed_at"`
	Session        *SessionStats `json:"session,omitempty"`
}

// measurement is what a per-CLI parser extracts from a transcript. A zero
// Capacity means the transcript reported none; a zero ObservedAt means it
// carried no usable timestamp.
type measurement struct {
	Model      string
	Effort     string
	Used       int
	Capacity   int
	Output     *int
	TPS        *float64
	ObservedAt time.Time
}

// statsScanner accumulates latest-turn measurement and cumulative SessionStats
// in one streaming pass over JSONL lines.
type statsScanner interface {
	Feed(line []byte)
	Finish() (measurement, *SessionStats, bool)
}

// scannerFactories are keyed by the definition's chat.locate.reader for JSONL
// streaming transcripts.
var scannerFactories = map[string]func() statsScanner{
	clis.ChatReaderAgy:     func() statsScanner { return newGoogleStatsScanner() },
	clis.ChatReaderClaude:  func() statsScanner { return newClaudeStatsScanner() },
	clis.ChatReaderCodex:   func() statsScanner { return newCodexStatsScanner() },
	clis.ChatReaderCopilot: func() statsScanner { return newCopilotStatsScanner() },
	clis.ChatReaderGemini:  func() statsScanner { return newGoogleStatsScanner() },
	clis.ChatReaderKimi:    func() statsScanner { return newKimiStatsScanner() },
	clis.ChatReaderPi:      func() statsScanner { return newPiStatsScanner() },
}

func parseStats(reader string, data []byte) (measurement, error) {
	m, _, err := parseStatsWithSession(reader, data)
	return m, err
}

func parseStatsWithSession(reader string, data []byte) (measurement, *SessionStats, error) {
	if reader == statsExport {
		m, sess, ok := parseOpencodeFullStats(data)
		if !ok {
			return measurement{}, nil, ErrNoMeasurement
		}
		return m, sess, nil
	}
	newScanner, ok := scannerFactories[reader]
	if !ok {
		return measurement{}, nil, fmt.Errorf("gig cannot read statistics from %q chats", reader)
	}
	sc := newScanner()
	forEachLine(data, sc.Feed)
	m, sess, ok := sc.Finish()
	if !ok {
		return measurement{}, nil, ErrNoMeasurement
	}
	return m, sess, nil
}

// CapacityFunc resolves a model's context window from gig's model metadata, nil
// when it is not known. The caller supplies it: only the models command reads
// the model cache and discovery, so this package does not import them.
type CapacityFunc func(def *clis.Definition, model string) (*int, string)

// ReadStats locates a chat, as Locate does, and reports its latest usage
// measurement plus cumulative session totals (when the file size is within
// statsScanLimit). The capacity is the transcript's own when it reports one,
// else the model's from capacity (which may be nil), else nil.
func ReadStats(def *clis.Definition, id string, capacity CapacityFunc) (Stats, error) {
	p, err := Locate(def, id)
	if err != nil {
		return Stats{}, err
	}
	if p.Kind == KindExport {
		data, err := readStatsExport(p.Path)
		if err != nil {
			return Stats{}, fmt.Errorf("chat %s: cannot read it: %w", p.Chat, err)
		}
		m, sess, err := parseStatsWithSession(statsExport, data)
		if err != nil {
			return Stats{}, fmt.Errorf("chat %s: %w", p.Chat, err)
		}
		return buildStats(def, p, m, sess, capacity), nil
	}
	reader := def.Chat.Locate.Reader
	m, sess, err := readJSONLStats(p.Path, reader)
	if err != nil {
		if errors.Is(err, ErrNoMeasurement) || strings.HasPrefix(err.Error(), "gig cannot read") {
			return Stats{}, fmt.Errorf("chat %s: %w", p.Chat, err)
		}
		return Stats{}, fmt.Errorf("chat %s: cannot read it: %w", p.Chat, err)
	}
	return buildStats(def, p, m, sess, capacity), nil
}

func readStatsExport(path string) ([]byte, error) {
	f, err := openRegularFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, statsScanLimit))
}

func readJSONLStats(path, reader string) (measurement, *SessionStats, error) {
	newScanner, ok := scannerFactories[reader]
	if !ok {
		return measurement{}, nil, fmt.Errorf("gig cannot read statistics from %q chats", reader)
	}
	f, err := openRegularFile(path)
	if err != nil {
		return measurement{}, nil, err
	}
	info, statErr := f.Stat()
	if statErr != nil {
		f.Close()
		return measurement{}, nil, statErr
	}
	if info.Size() <= statsScanLimit {
		defer f.Close()
		sc := newScanner()
		if err := streamJSONLLines(f, statsMaxLineBytes, sc.Feed); err != nil {
			return measurement{}, nil, err
		}
		m, sess, ok := sc.Finish()
		if !ok {
			return measurement{}, nil, ErrNoMeasurement
		}
		return m, sess, nil
	}
	f.Close()
	// Oversized file: fall back to the 2 MiB tail for latest-turn stats and
	// omit cumulative session totals rather than reporting partial sums.
	data, err := readStatsTail(path, statsTailLimit)
	if err != nil {
		return measurement{}, nil, err
	}
	m, err := parseStats(reader, data)
	if err != nil {
		return measurement{}, nil, err
	}
	return m, nil, nil
}

// streamJSONLLines calls fn with each trimmed non-empty line from r, bounding
// per-line buffering to maxLine bytes.
func streamJSONLLines(r io.Reader, maxLine int, fn func(line []byte)) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			if len(buf)+len(chunk) <= maxLine {
				buf = append(buf, chunk...)
				continue
			}
			buf = buf[:0]
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = br.ReadSlice('\n')
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			continue
		}
		if len(buf) > 0 {
			if len(buf)+len(chunk) <= maxLine {
				buf = append(buf, chunk...)
				chunk = buf
			} else {
				chunk = nil
			}
			buf = buf[:0]
		}
		if line := bytes.TrimSpace(chunk); len(line) > 0 {
			fn(line)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// readStatsTail returns the last limit bytes of a regular file, starting at a
// line boundary: when the cut falls inside a line, that partial line is
// dropped.
func readStatsTail(path string, limit int64) ([]byte, error) {
	f, err := openRegularFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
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
		return data, nil // the cut fell on a line boundary
	}
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return data[i+1:], nil
	}
	return nil, nil
}

func buildStats(def *clis.Definition, p Path, m measurement, sess *SessionStats, capacity CapacityFunc) Stats {
	s := Stats{
		Chat:         p.Chat,
		CLI:          p.CLI,
		ID:           p.ID,
		UsedTokens:   m.Used,
		OutputTokens: m.Output,
		TPS:          m.TPS,
		Session:      sess,
	}
	if m.Model != "" {
		s.Model = ptr(m.Model)
	}
	if m.Effort != "" {
		s.Effort = ptr(m.Effort)
	}
	switch {
	case m.Capacity > 0:
		s.CapacityTokens = &m.Capacity
		s.CapacitySource = ptr("reported")
	case m.Model != "" && capacity != nil:
		tokens, source := capacity(def, m.Model)
		if tokens != nil {
			s.CapacityTokens = tokens
			s.CapacitySource = ptr(source)
		}
	}
	observed := m.ObservedAt
	if observed.IsZero() {
		// A transcript with no usable timestamp is dated by its file.
		if info, err := os.Stat(p.Path); err == nil {
			observed = info.ModTime()
		}
	}
	s.ObservedAt = observed.UTC().Format(time.RFC3339)
	return s
}

// forEachLine calls fn with each non-empty line of data.
func forEachLine(data []byte, fn func(line []byte)) {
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

// decodeLine unmarshals one JSONL record into v, reporting whether it parsed.
// The shapes passed in name only numeric, model and timestamp fields, so no
// conversation text is ever copied out of a line.
func decodeLine(line []byte, v any) bool {
	return json.Unmarshal(line, v) == nil
}

// round1 rounds to one decimal place.
func round1(v float64) float64 { return math.Round(v*10) / 10 }

// tokensPerSecond is out tokens over seconds, rounded to one decimal; nil when
// either is not positive or the rate rounds to nothing.
func tokensPerSecond(out int, seconds float64) *float64 {
	if out <= 0 || seconds <= 0 {
		return nil
	}
	v := round1(float64(out) / seconds)
	if v <= 0 {
		return nil
	}
	return &v
}

// parseTime reads an RFC 3339 timestamp; zero when it is not one.
func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// epochMillis converts epoch milliseconds to a time; zero for a non-positive value.
func epochMillis(ms float64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(int64(ms))
}

func intPtr(v int) *int { return &v }
