package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// ProtocolVersion is the ACP JSON-RPC protocol version spoken by this client.
const ProtocolVersion = 1

// AgentInfo describes the ACP agent reported by initialize.
type AgentInfo struct {
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
}

// InitializeResult is returned by Client.Initialize.
type InitializeResult struct {
	ProtocolVersion   int            `json:"protocolVersion"`
	AgentInfo         *AgentInfo     `json:"agentInfo,omitempty"`
	AgentCapabilities map[string]any `json:"agentCapabilities,omitempty"`
	AuthMethods       []AuthMethod   `json:"authMethods,omitempty"`
}

// AuthMethod is one sign-in method advertised by initialize.
type AuthMethod struct {
	ID string `json:"id"`
}

// ConfigOptionChoice is one selectable value in a ConfigOption.
type ConfigOptionChoice struct {
	Value       string         `json:"value"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Meta        map[string]any `json:"_meta,omitempty"`
}

// ConfigOptionEntry holds either a flat choice or a group of choices.
type ConfigOptionEntry struct {
	Value       string               `json:"value,omitempty"`
	Name        string               `json:"name,omitempty"`
	Description string               `json:"description,omitempty"`
	Meta        map[string]any       `json:"_meta,omitempty"`
	Group       string               `json:"group,omitempty"`
	Options     []ConfigOptionChoice `json:"options,omitempty"`
}

// ConfigOption is one session configuration option advertised by ACP v1.
type ConfigOption struct {
	ID           string              `json:"id"`
	Name         string              `json:"name,omitempty"`
	Category     string              `json:"category,omitempty"`
	Type         string              `json:"type,omitempty"`
	CurrentValue string              `json:"currentValue,omitempty"`
	Options      []ConfigOptionEntry `json:"options,omitempty"`
}

// AvailableModel is a model entry in the legacy SessionModelState payload.
type AvailableModel struct {
	ModelID     string         `json:"modelId"`
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	Meta        map[string]any `json:"_meta,omitempty"`
}

// SessionModels is the legacy/compat model state in session/new.
type SessionModels struct {
	CurrentModelID  string           `json:"currentModelId,omitempty"`
	AvailableModels []AvailableModel `json:"availableModels,omitempty"`
}

// AvailableMode is one mode entry in SessionModes.
type AvailableMode struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// SessionModes holds session mode state returned by session/new.
type SessionModes struct {
	CurrentModeID  string          `json:"currentModeId,omitempty"`
	AvailableModes []AvailableMode `json:"availableModes,omitempty"`
}

// SessionResult is returned by Client.NewSession.
type SessionResult struct {
	SessionID     string         `json:"sessionId"`
	ConfigOptions []ConfigOption `json:"configOptions,omitempty"`
	Models        *SessionModels `json:"models,omitempty"`
	Modes         *SessionModes  `json:"modes,omitempty"`
}

// ConfigureOptions selects desired model, effort, and approval mode on a session.
type ConfigureOptions struct {
	Model    string
	Effort   string
	Approval string
}

// PromptResult is returned by Client.Prompt when the turn completes.
type PromptResult struct {
	StopReason string `json:"stopReason,omitempty"`
}

// DiscoveredModel is a model extracted from session/new for model discovery.
type DiscoveredModel struct {
	ID            string
	Label         string
	Efforts       []string
	ContextWindow int
}

// Initialize performs the ACP v1 initialize handshake.
func (c *Client) Initialize(ctx context.Context, clientVersion string) (*InitializeResult, error) {
	params := map[string]any{
		"protocolVersion":    ProtocolVersion,
		"clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{
			"name":    "gig",
			"version": clientVersion,
		},
	}
	var res InitializeResult
	if err := c.call(ctx, "initialize", params, &res, nil); err != nil {
		return nil, err
	}
	return &res, nil
}

// NewSession opens a new ACP session at cwd and merges any interleaved
// config_option_update notifications received before the response arrives.
func (c *Client) NewSession(ctx context.Context, cwd string) (*SessionResult, error) {
	params := map[string]any{
		"cwd":        cwd,
		"mcpServers": []any{},
	}
	var res SessionResult
	var interleaved []ConfigOption
	err := c.call(ctx, "session/new", params, &res, func(msg rpcMessage) {
		if msg.Method != "session/update" {
			return
		}
		var env struct {
			Update struct {
				SessionUpdate string         `json:"sessionUpdate"`
				ConfigOptions []ConfigOption `json:"configOptions"`
			} `json:"update"`
		}
		if json.Unmarshal(msg.Params, &env) == nil && env.Update.SessionUpdate == "config_option_update" {
			interleaved = env.Update.ConfigOptions
		}
	})
	if err != nil {
		return nil, err
	}
	if len(res.ConfigOptions) == 0 && len(interleaved) > 0 {
		res.ConfigOptions = interleaved
	}
	return &res, nil
}

// NewAuthenticatedSession opens a session. When the agent answers that
// authentication is required, it signs in with the first advertised method in
// auth (environment variable -> method id) whose variable is set in env, then
// retries once. An agent that is already signed in is never re-authenticated.
func (c *Client) NewAuthenticatedSession(ctx context.Context, cwd string, methods []AuthMethod, auth map[string]string, env []string) (*SessionResult, error) {
	sess, err := c.NewSession(ctx, cwd)
	if !IsAuthRequired(err) {
		return sess, err
	}
	id := envAuthMethod(methods, auth, env)
	if id == "" {
		return nil, err
	}
	if aerr := c.call(ctx, "authenticate", map[string]any{"methodId": id}, nil, nil); aerr != nil {
		return nil, aerr
	}
	return c.NewSession(ctx, cwd)
}

// IsAuthRequired reports whether err is the agent's authentication-required reply.
func IsAuthRequired(err error) bool {
	var rpcErr *RPCError
	return errors.As(err, &rpcErr) && rpcErr.Code == errAuthRequired
}

func envAuthMethod(methods []AuthMethod, auth map[string]string, env []string) string {
	for _, m := range methods {
		for name, id := range auth {
			if id == m.ID && slices.ContainsFunc(env, func(kv string) bool {
				v, ok := strings.CutPrefix(kv, name+"=")
				return ok && v != ""
			}) {
				return id
			}
		}
	}
	return ""
}

// SetConfigOption invokes session/set_config_option.
func (c *Client) SetConfigOption(ctx context.Context, sessionID, configID, value string) error {
	return c.call(ctx, "session/set_config_option", map[string]any{
		"sessionId": sessionID,
		"configId":  configID,
		"value":     value,
	}, nil, nil)
}

// SetModel invokes session/set_model.
func (c *Client) SetModel(ctx context.Context, sessionID, modelID string) error {
	return c.call(ctx, "session/set_model", map[string]any{
		"sessionId": sessionID,
		"modelId":   modelID,
	}, nil, nil)
}

// SetMode invokes session/set_mode.
func (c *Client) SetMode(ctx context.Context, sessionID, modeID string) error {
	return c.call(ctx, "session/set_mode", map[string]any{
		"sessionId": sessionID,
		"modeId":    modeID,
	}, nil, nil)
}

// ConfigureSession applies requested model, effort, and approval mode to sess
// when present and different from the current value.
func (c *Client) ConfigureSession(ctx context.Context, sess *SessionResult, opts ConfigureOptions) error {
	if opts.Model != "" {
		if err := c.configureModel(ctx, sess, opts.Model); err != nil {
			return err
		}
	}
	if opts.Effort != "" {
		if opt := findEffortOption(sess.ConfigOptions); opt != nil && opt.CurrentValue != opts.Effort {
			if err := c.SetConfigOption(ctx, sess.SessionID, opt.ID, opts.Effort); err != nil {
				return err
			}
		}
	}
	return c.configureApproval(ctx, sess, opts.Approval)
}

func (c *Client) configureModel(ctx context.Context, sess *SessionResult, model string) error {
	if opt := findModelOption(sess.ConfigOptions); opt != nil {
		if opt.CurrentValue == model {
			return nil
		}
		err := c.SetConfigOption(ctx, sess.SessionID, opt.ID, model)
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) && !opt.offers(model) {
			return fmt.Errorf("model %q is not one the agent offers for this account: %w", model, err)
		}
		return err
	}
	if sess.Models != nil && sess.Models.CurrentModelID != model {
		return c.SetModel(ctx, sess.SessionID, model)
	}
	return nil
}

func (c *Client) configureApproval(ctx context.Context, sess *SessionResult, approval string) error {
	switch approval {
	case "plan":
		if opt := findCategoryOption(sess.ConfigOptions, "mode"); opt != nil {
			if val, ok := findPlanChoice(opt); ok && opt.CurrentValue != val {
				return c.SetConfigOption(ctx, sess.SessionID, opt.ID, val)
			}
			return nil
		}
		if sess.Modes != nil {
			for _, m := range sess.Modes.AvailableModes {
				if m.ID == "plan" || strings.HasSuffix(m.ID, "#plan") {
					if sess.Modes.CurrentModeID != m.ID {
						return c.SetMode(ctx, sess.SessionID, m.ID)
					}
					return nil
				}
			}
		}
	case "bypass":
		if opt := findCategoryOption(sess.ConfigOptions, "permissions"); opt != nil && opt.CurrentValue != "on" {
			if hasChoiceValue(opt, "on") {
				return c.SetConfigOption(ctx, sess.SessionID, opt.ID, "on")
			}
		}
	}
	return nil
}

// Cancel sends a best-effort session/cancel notification.
func (c *Client) Cancel(sessionID string) error {
	return c.sendNotify("session/cancel", map[string]any{"sessionId": sessionID})
}

// Prompt sends session/prompt and streams translated events to emit until the
// turn completes or ctx is cancelled.
func (c *Client) Prompt(ctx context.Context, sessionID, text, approvalMode string, emit func(StreamEvent)) (*PromptResult, error) {
	id, err := c.sendRequest("session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    []map[string]any{{"type": "text", "text": text}},
	})
	if err != nil {
		return nil, c.wrapErr("session/prompt", err)
	}

	toolNames := make(map[string]string)
	for {
		select {
		case <-ctx.Done():
			_ = c.Cancel(sessionID)
			return nil, ctx.Err()
		case frame, ok := <-c.frames:
			if !ok {
				return nil, c.wrapErr("session/prompt", io.EOF)
			}
			if frame.err != nil {
				return nil, c.wrapErr("session/prompt", frame.err)
			}
			msg := frame.msg
			if matchesID(msg.ID, id) {
				return finishPrompt(msg, emit)
			}
			if len(msg.ID) > 0 && msg.Method != "" {
				c.handleServerRequest(msg, approvalMode, emit)
				continue
			}
			if msg.Method == "session/update" {
				translateUpdate(msg.Params, toolNames, emit)
			}
		}
	}
}

func finishPrompt(msg rpcMessage, emit func(StreamEvent)) (*PromptResult, error) {
	if msg.Error != nil {
		return nil, &RPCError{Method: "session/prompt", Code: msg.Error.Code, Message: msg.Error.Message}
	}
	var raw struct {
		StopReason string         `json:"stopReason"`
		Usage      map[string]any `json:"usage"`
	}
	if len(msg.Result) > 0 {
		if err := json.Unmarshal(msg.Result, &raw); err != nil {
			return nil, fmt.Errorf("acp session/prompt: decode result: %w", err)
		}
	}
	if ev, ok := usageEventFromMap(raw.Usage); ok && emit != nil {
		emit(ev)
	}
	return &PromptResult{StopReason: raw.StopReason}, nil
}

func (c *Client) handleServerRequest(msg rpcMessage, approvalMode string, emit func(StreamEvent)) {
	if msg.Method != "session/request_permission" {
		_ = c.sendReply(msg.ID, nil, &rpcError{Code: errMethodNotFound, Message: "method not found"})
		return
	}
	var req struct {
		ToolCall struct {
			Title string `json:"title"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if err := json.Unmarshal(msg.Params, &req); err != nil {
		_ = c.sendReply(msg.ID, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil)
		return
	}

	if approvalMode == "" || approvalMode == "bypass" {
		optID := firstMatchingOption(req.Options, "allow_always", "allow_once")
		if optID == "" && len(req.Options) > 0 {
			optID = req.Options[0].OptionID
		}
		replyPermission(c, msg.ID, optID)
		return
	}

	optID := firstMatchingOption(req.Options, "reject_once", "reject_always")
	replyPermission(c, msg.ID, optID)
	if emit != nil {
		title := req.ToolCall.Title
		if title == "" {
			title = "tool permission"
		}
		emit(StreamEvent{
			Type:    EventError,
			Message: fmt.Sprintf("permission declined in headless %s mode: %s", approvalMode, title),
		})
	}
}

func firstMatchingOption(options []struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}, kinds ...string) string {
	for _, kind := range kinds {
		for _, o := range options {
			if o.Kind == kind && o.OptionID != "" {
				return o.OptionID
			}
		}
	}
	return ""
}

func replyPermission(c *Client, id json.RawMessage, optionID string) {
	if optionID == "" {
		_ = c.sendReply(id, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil)
		return
	}
	_ = c.sendReply(id, map[string]any{
		"outcome": map[string]any{"outcome": "selected", "optionId": optionID},
	}, nil)
}

func translateUpdate(params json.RawMessage, toolNames map[string]string, emit func(StreamEvent)) {
	if emit == nil {
		return
	}
	var env struct {
		Update map[string]any `json:"update"`
	}
	if err := json.Unmarshal(params, &env); err != nil || env.Update == nil {
		return
	}
	u := env.Update
	kind, _ := u["sessionUpdate"].(string)
	switch kind {
	case "agent_thought_chunk":
		if text := extractChunkText(u); text != "" {
			emit(StreamEvent{Type: EventThought, Text: text})
		}
	case "agent_message_chunk":
		if text := extractChunkText(u); text != "" {
			emit(StreamEvent{Type: EventText, Text: text})
		}
	case "tool_call":
		emitToolCall(u, toolNames, emit)
	case "tool_call_update":
		emitToolCallUpdate(u, toolNames, emit)
	case "usage_update":
		if ev, ok := usageEventFromMap(u); ok {
			emit(ev)
		}
	}
}

func extractChunkText(u map[string]any) string {
	content, ok := u["content"].(map[string]any)
	if !ok {
		return ""
	}
	text, _ := content["text"].(string)
	return text
}

func emitToolCall(u map[string]any, toolNames map[string]string, emit func(StreamEvent)) {
	id, _ := u["toolCallId"].(string)
	title, _ := u["title"].(string)
	kind, _ := u["kind"].(string)
	name := firstNonEmpty(kind, title, id)
	if id != "" && name != "" {
		toolNames[id] = name
	}
	emit(StreamEvent{Type: EventToolStart, ID: id, Name: name, Title: title})
	if st, ok := toolTerminalStatus(u); ok {
		emit(StreamEvent{Type: EventToolEnd, ID: id, Name: name, Status: st})
	}
}

func emitToolCallUpdate(u map[string]any, toolNames map[string]string, emit func(StreamEvent)) {
	st, ok := toolTerminalStatus(u)
	if !ok {
		return
	}
	id, _ := u["toolCallId"].(string)
	title, _ := u["title"].(string)
	kind, _ := u["kind"].(string)
	name := firstNonEmpty(kind, title, toolNames[id], id)
	emit(StreamEvent{Type: EventToolEnd, ID: id, Name: name, Status: st})
}

func toolTerminalStatus(u map[string]any) (string, bool) {
	status, _ := u["status"].(string)
	switch status {
	case "completed":
		return ToolStatusOK, true
	case "failed", "cancelled":
		return ToolStatusError, true
	}
	return "", false
}

func usageEventFromMap(m map[string]any) (StreamEvent, bool) {
	if len(m) == 0 {
		return StreamEvent{}, false
	}
	if nested, ok := m["usage"].(map[string]any); ok {
		m = nested
	}
	inTok := firstIntPtr(m, "inputTokens", "input_tokens", "used")
	outTok := firstIntPtr(m, "outputTokens", "output_tokens")
	capTok := firstIntPtr(m, "capacityTokens", "capacity_tokens", "size")
	if inTok == nil && outTok == nil && capTok == nil {
		return StreamEvent{}, false
	}
	return StreamEvent{
		Type:           EventUsage,
		InputTokens:    inTok,
		OutputTokens:   outTok,
		CapacityTokens: capTok,
	}, true
}

func firstIntPtr(m map[string]any, keys ...string) *int {
	for _, k := range keys {
		if raw, exists := m[k]; exists && raw != nil {
			if f, ok := raw.(float64); ok {
				v := int(f)
				return &v
			}
		}
	}
	return nil
}

// ExtractModels extracts advertised models and default model ID from a
// session/new result, preferring ACP v1 configOptions and falling back to
// legacy SessionModelState.
func ExtractModels(sess *SessionResult) ([]DiscoveredModel, string) {
	if sess == nil {
		return nil, ""
	}
	efforts := extractEfforts(sess.ConfigOptions)
	if opt := findModelOption(sess.ConfigOptions); opt != nil {
		choices := flattenChoices(opt.Options)
		if len(choices) > 0 {
			out := make([]DiscoveredModel, 0, len(choices))
			for _, ch := range choices {
				if ch.Value == "" {
					continue
				}
				out = append(out, DiscoveredModel{
					ID:            ch.Value,
					Label:         ch.Name,
					Efforts:       slices.Clone(efforts),
					ContextWindow: contextWindowFromMeta(ch.Meta),
				})
			}
			return out, opt.CurrentValue
		}
	}
	if sess.Models != nil && len(sess.Models.AvailableModels) > 0 {
		out := make([]DiscoveredModel, 0, len(sess.Models.AvailableModels))
		for _, m := range sess.Models.AvailableModels {
			if m.ModelID == "" {
				continue
			}
			out = append(out, DiscoveredModel{
				ID:            m.ModelID,
				Label:         m.Name,
				Efforts:       slices.Clone(efforts),
				ContextWindow: contextWindowFromMeta(m.Meta),
			})
		}
		return out, sess.Models.CurrentModelID
	}
	return nil, ""
}

func extractEfforts(opts []ConfigOption) []string {
	opt := findEffortOption(opts)
	if opt == nil {
		return nil
	}
	var efforts []string
	for _, ch := range flattenChoices(opt.Options) {
		if ch.Value != "" && ch.Value != "default" {
			efforts = append(efforts, ch.Value)
		}
	}
	return efforts
}

func flattenChoices(entries []ConfigOptionEntry) []ConfigOptionChoice {
	var out []ConfigOptionChoice
	for _, e := range entries {
		if len(e.Options) > 0 {
			out = append(out, e.Options...)
			continue
		}
		if e.Value != "" {
			out = append(out, ConfigOptionChoice{
				Value:       e.Value,
				Name:        e.Name,
				Description: e.Description,
				Meta:        e.Meta,
			})
		}
	}
	return out
}

func contextWindowFromMeta(meta map[string]any) int {
	for _, key := range []string{"contextWindow", "context_window", "maxContextTokens"} {
		if raw, ok := meta[key]; ok {
			if f, ok := raw.(float64); ok && int(f) > 0 {
				return int(f)
			}
		}
	}
	return 0
}

func (o *ConfigOption) offers(value string) bool {
	return slices.ContainsFunc(o.Options, func(e ConfigOptionEntry) bool {
		return e.Value == value || slices.ContainsFunc(e.Options, func(c ConfigOptionChoice) bool { return c.Value == value })
	})
}

func findModelOption(opts []ConfigOption) *ConfigOption {
	return findByCategoryOrID(opts, "model", "model")
}

func findEffortOption(opts []ConfigOption) *ConfigOption {
	return findByCategoryOrID(opts, "thought_level", "effort", "thinking", "reasoning_effort")
}

func findCategoryOption(opts []ConfigOption, category string) *ConfigOption {
	return findByCategoryOrID(opts, category)
}

func findByCategoryOrID(opts []ConfigOption, category string, ids ...string) *ConfigOption {
	for i := range opts {
		if opts[i].Category == category {
			return &opts[i]
		}
	}
	for i := range opts {
		if slices.Contains(ids, opts[i].ID) {
			return &opts[i]
		}
	}
	return nil
}

func findPlanChoice(opt *ConfigOption) (string, bool) {
	for _, ch := range flattenChoices(opt.Options) {
		if ch.Value == "plan" || strings.HasSuffix(ch.Value, "#plan") {
			return ch.Value, true
		}
	}
	return "", false
}

func hasChoiceValue(opt *ConfigOption, val string) bool {
	for _, ch := range flattenChoices(opt.Options) {
		if ch.Value == val {
			return true
		}
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
