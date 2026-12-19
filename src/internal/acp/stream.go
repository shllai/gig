package acp

import (
	"encoding/json"
	"io"
	"sync"
)

// SchemaVersion is the schema version emitted on every NDJSON event line.
const SchemaVersion = 1

// Closed vocabulary of schema-1 NDJSON stream event types.
const (
	EventStart     = "start"
	EventThought   = "thought"
	EventText      = "text"
	EventToolStart = "tool_start"
	EventToolEnd   = "tool_end"
	EventUsage     = "usage"
	EventDone      = "done"
	EventError     = "error"
)

// Transport names emitted on the start event.
const (
	TransportACP = "acp"
	TransportCLI = "cli"
)

// Tool status values emitted on tool_end events.
const (
	ToolStatusOK    = "ok"
	ToolStatusError = "error"
)

// Stop reason values emitted on done events.
const (
	StopReasonEndTurn   = "end_turn"
	StopReasonMaxTokens = "max_tokens"
	StopReasonCancelled = "cancelled"
	StopReasonError     = "error"
)

// StreamEvent is one schema-1 NDJSON line emitted by `gig run --stream`.
type StreamEvent struct {
	Schema         int    `json:"schema"`
	Type           string `json:"type"`
	CLI            string `json:"cli,omitempty"`
	Role           string `json:"role,omitempty"`
	Model          string `json:"model,omitempty"`
	Effort         string `json:"effort,omitempty"`
	Transport      string `json:"transport,omitempty"`
	SessionID      string `json:"session_id,omitempty"`
	Text           string `json:"text,omitempty"`
	ID             string `json:"id,omitempty"`
	Name           string `json:"name,omitempty"`
	Title          string `json:"title,omitempty"`
	Status         string `json:"status,omitempty"`
	InputTokens    *int   `json:"input_tokens,omitempty"`
	OutputTokens   *int   `json:"output_tokens,omitempty"`
	CapacityTokens *int   `json:"capacity_tokens,omitempty"`
	ExitCode       *int   `json:"exit_code,omitempty"`
	StopReason     string `json:"stop_reason,omitempty"`
	Message        string `json:"message,omitempty"`
}

// StreamWriter emits flushed, thread-safe schema-1 NDJSON lines to an io.Writer.
type StreamWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// NewStreamWriter wraps w as a schema-1 NDJSON event writer.
func NewStreamWriter(w io.Writer) *StreamWriter {
	return &StreamWriter{w: w}
}

// Emit serializes ev as one JSON line and flushes when the underlying writer
// supports Flush().
func (sw *StreamWriter) Emit(ev StreamEvent) error {
	ev.Schema = SchemaVersion
	data, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	sw.mu.Lock()
	defer sw.mu.Unlock()
	if _, err := sw.w.Write(data); err != nil {
		return err
	}
	if flusher, ok := sw.w.(interface{ Flush() error }); ok {
		return flusher.Flush()
	}
	return nil
}
