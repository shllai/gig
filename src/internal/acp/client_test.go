package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHelperACPServer runs as a fake ACP JSON-RPC 2.0 stdio subprocess when
// GO_WANT_ACP_HELPER=1 is set.
func TestHelperACPServer(t *testing.T) {
	if os.Getenv("GO_WANT_ACP_HELPER") != "1" {
		return
	}
	scenario := os.Getenv("ACP_SCENARIO")
	logFile := os.Getenv("ACP_LOG_FILE")
	pidFile := os.Getenv("ACP_GRANDCHILD_PID_FILE")

	var grandchild *exec.Cmd
	if pidFile != "" {
		grandchild = exec.Command("sleep", "30")
		if err := grandchild.Start(); err == nil {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(grandchild.Process.Pid)), 0o600)
		}
	}

	logLine := func(s string) {
		if logFile == "" {
			return
		}
		f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintln(f, s)
		_ = f.Close()
	}

	fmt.Fprintln(os.Stderr, "fake acp server starting on stderr")

	reader := bufio.NewReaderSize(os.Stdin, 1024*1024)
	writeFrame := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}

	signedIn := false
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				logLine(trimmed)
				var req struct {
					JSONRPC string          `json:"jsonrpc"`
					ID      json.RawMessage `json:"id"`
					Method  string          `json:"method"`
					Params  json.RawMessage `json:"params"`
				}
				if jerr := json.Unmarshal([]byte(trimmed), &req); jerr == nil {
					switch req.Method {
					case "initialize":
						writeFrame(map[string]any{
							"jsonrpc": "2.0",
							"id":      req.ID,
							"result": map[string]any{
								"protocolVersion": 1,
								"agentInfo":       map[string]any{"name": "fake-acp", "version": "1.2.3"},
								"authMethods":     []map[string]any{{"id": "browser"}, {"id": "api-key"}},
							},
						})

					case "authenticate":
						signedIn = true
						writeFrame(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})

					case "session/new":
						if scenario == "auth-required" {
							if signedIn {
								writeFrame(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"sessionId": "ses_auth"}})
							} else {
								writeFrame(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32000, "message": "Authentication required"}})
							}
							continue
						}
						switch scenario {
						case "large-and-interleaved":
							var opts []map[string]any
							for i := 0; i < 400; i++ {
								opts = append(opts, map[string]any{
									"value":       fmt.Sprintf("provider/model-%03d-with-long-description-padding", i),
									"name":        fmt.Sprintf("Model %03d (%s)", i, strings.Repeat("x", 160)),
									"description": "Large catalog entry",
								})
							}
							// Send an interleaved config_option_update before session/new returns.
							writeFrame(map[string]any{
								"jsonrpc": "2.0",
								"method":  "session/update",
								"params": map[string]any{
									"sessionId": "ses_large",
									"update": map[string]any{
										"sessionUpdate": "config_option_update",
										"configOptions": []map[string]any{
											{
												"id":           "model",
												"category":     "model",
												"type":         "select",
												"currentValue": "provider/model-001-with-long-description-padding",
												"options":      opts,
											},
											{
												"id":           "effort",
												"category":     "thought_level",
												"type":         "select",
												"currentValue": "medium",
												"options": []map[string]any{
													{"value": "low", "name": "Low"},
													{"value": "medium", "name": "Medium"},
													{"value": "high", "name": "High"},
												},
											},
										},
									},
								},
							})
							writeFrame(map[string]any{
								"jsonrpc": "2.0",
								"id":      req.ID,
								"result": map[string]any{
									"sessionId":     "ses_large",
									"configOptions": []map[string]any{},
								},
							})
						default:
							writeFrame(map[string]any{
								"jsonrpc": "2.0",
								"id":      req.ID,
								"result": map[string]any{
									"sessionId": "ses_1",
									"configOptions": []map[string]any{
										{
											"id":           "model",
											"category":     "model",
											"type":         "select",
											"currentValue": "m-default",
											"options": []map[string]any{
												{"value": "m-default", "name": "Default Model"},
												{"value": "m-fast", "name": "Fast Model"},
											},
										},
										{
											"id":           "thought_level",
											"category":     "thought_level",
											"type":         "select",
											"currentValue": "medium",
											"options": []map[string]any{
												{"value": "low", "name": "Low"},
												{"value": "medium", "name": "Medium"},
												{"value": "high", "name": "High"},
											},
										},
										{
											"id":           "mode",
											"category":     "mode",
											"type":         "select",
											"currentValue": "code",
											"options": []map[string]any{
												{"value": "code", "name": "Code"},
												{"value": "plan", "name": "Plan"},
											},
										},
										{
											"id":           "permissions",
											"category":     "permissions",
											"type":         "select",
											"currentValue": "ask",
											"options": []map[string]any{
												{"value": "ask", "name": "Ask"},
												{"value": "on", "name": "On"},
											},
										},
									},
								},
							})
						}

					case "session/set_config_option", "session/set_model", "session/set_mode":
						writeFrame(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})

					case "session/prompt":
						if scenario == "block-for-cancel" {
							// Wait for session/cancel notification or EOF.
							continue
						}
						if scenario == "flood-notifications" {
							for i := 0; i < 100; i++ {
								writeFrame(map[string]any{
									"jsonrpc": "2.0",
									"method":  "session/update",
									"params": map[string]any{
										"sessionId": "ses_1",
										"update":    map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "flood"}},
									},
								})
							}
							time.Sleep(5 * time.Second)
							continue
						}
						if scenario == "fast-exit" {
							writeFrame(map[string]any{
								"jsonrpc": "2.0",
								"id":      req.ID,
								"result":  map[string]any{"stopReason": "end_turn"},
							})
							os.Exit(0)
						}
						// Emit thought, unknown update, tool_call + tool_call_update, server->client unknown RPC,
						// permission request, text chunk, usage_update, and prompt result.
						writeFrame(map[string]any{
							"jsonrpc": "2.0",
							"method":  "session/update",
							"params": map[string]any{
								"sessionId": "ses_1",
								"update":    map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "thinking..."}},
							},
						})
						writeFrame(map[string]any{
							"jsonrpc": "2.0",
							"method":  "session/update",
							"params": map[string]any{
								"sessionId": "ses_1",
								"update":    map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []any{}},
							},
						})
						writeFrame(map[string]any{
							"jsonrpc": "2.0",
							"method":  "session/update",
							"params": map[string]any{
								"sessionId": "ses_1",
								"update": map[string]any{
									"sessionUpdate": "tool_call",
									"toolCallId":    "call_1",
									"title":         "Read README.md",
									"kind":          "read",
									"status":        "in_progress",
								},
							},
						})
						writeFrame(map[string]any{
							"jsonrpc": "2.0",
							"method":  "session/update",
							"params": map[string]any{
								"sessionId": "ses_1",
								"update": map[string]any{
									"sessionUpdate": "tool_call_update",
									"toolCallId":    "call_1",
									"status":        "completed",
								},
							},
						})
						// Unknown server->client RPC request; client must reply -32601 so we don't deadlock.
						writeFrame(map[string]any{
							"jsonrpc": "2.0",
							"id":      9001,
							"method":  "unknown/ping",
							"params":  map[string]any{},
						})
						unknownLine, _ := reader.ReadBytes('\n')
						logLine("REPLY_UNKNOWN:" + strings.TrimSpace(string(unknownLine)))

						// Permission request RPC.
						permOptions := []map[string]any{
							{"optionId": "allow_once", "name": "Allow once", "kind": "allow_once"},
							{"optionId": "reject_once", "name": "Reject once", "kind": "reject_once"},
						}
						if scenario == "perm-no-reject" {
							permOptions = []map[string]any{
								{"optionId": "allow_once", "name": "Allow once", "kind": "allow_once"},
							}
						}
						writeFrame(map[string]any{
							"jsonrpc": "2.0",
							"id":      9002,
							"method":  "session/request_permission",
							"params": map[string]any{
								"sessionId": "ses_1",
								"toolCall":  map[string]any{"toolCallId": "call_2", "title": "Run shell command"},
								"options":   permOptions,
							},
						})
						permLine, _ := reader.ReadBytes('\n')
						logLine("REPLY_PERM:" + strings.TrimSpace(string(permLine)))

						writeFrame(map[string]any{
							"jsonrpc": "2.0",
							"method":  "session/update",
							"params": map[string]any{
								"sessionId": "ses_1",
								"update":    map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "Done!"}},
							},
						})
						writeFrame(map[string]any{
							"jsonrpc": "2.0",
							"method":  "session/update",
							"params": map[string]any{
								"sessionId": "ses_1",
								"update":    map[string]any{"sessionUpdate": "usage_update", "used": 1200, "size": 200000},
							},
						})
						writeFrame(map[string]any{
							"jsonrpc": "2.0",
							"id":      req.ID,
							"result": map[string]any{
								"stopReason": "end_turn",
								"usage":      map[string]any{"inputTokens": 1200, "outputTokens": 340, "capacityTokens": 200000},
							},
						})

					case "session/cancel":
						if scenario == "block-for-cancel" {
							os.Exit(0)
						}
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			break
		}
	}
	os.Exit(0)
}

func helperCmd(t *testing.T, scenario string, extraEnv ...string) (path string, argv []string, env []string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env = append(os.Environ(), "GO_WANT_ACP_HELPER=1", "ACP_SCENARIO="+scenario)
	env = append(env, extraEnv...)
	return exe, []string{exe, "-test.run=^TestHelperACPServer$"}, env
}

func TestClient_InitializeNewSessionLargeAndInterleaved(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	path, argv, env := helperCmd(t, "large-and-interleaved")
	c, err := Start(ctx, path, argv, env, t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	initRes, err := c.Initialize(ctx, "0.2.0")
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if initRes.ProtocolVersion != ProtocolVersion || initRes.AgentInfo == nil || initRes.AgentInfo.Name != "fake-acp" {
		t.Errorf("initRes = %+v", initRes)
	}

	sess, err := c.NewSession(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("NewSession (>64 KiB payload + interleaved update): %v", err)
	}
	if sess.SessionID != "ses_large" {
		t.Errorf("sessionID = %q, want ses_large", sess.SessionID)
	}
	models, defID := ExtractModels(sess)
	if len(models) != 400 {
		t.Fatalf("extracted %d models, want 400", len(models))
	}
	if defID != "provider/model-001-with-long-description-padding" {
		t.Errorf("defaultID = %q", defID)
	}
	if !reflect.DeepEqual(models[0].Efforts, []string{"low", "medium", "high"}) {
		t.Errorf("efforts = %v", models[0].Efforts)
	}
}

func TestClient_ConfigureSessionAndPromptStreaming(t *testing.T) {
	for _, approvalMode := range []string{"bypass", "ask"} {
		t.Run("approval-"+approvalMode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			logFile := filepath.Join(t.TempDir(), "rpc.log")
			path, argv, env := helperCmd(t, "default", "ACP_LOG_FILE="+logFile)
			c, err := Start(ctx, path, argv, env, t.TempDir())
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			defer c.Close()

			if _, err := c.Initialize(ctx, "0.2.0"); err != nil {
				t.Fatal(err)
			}
			sess, err := c.NewSession(ctx, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := c.ConfigureSession(ctx, sess, ConfigureOptions{
				Model:    "m-fast",
				Effort:   "high",
				Approval: approvalMode,
			}); err != nil {
				t.Fatalf("ConfigureSession: %v", err)
			}

			var events []StreamEvent
			res, err := c.Prompt(ctx, sess.SessionID, "hello", approvalMode, func(ev StreamEvent) {
				events = append(events, ev)
			})
			if err != nil {
				t.Fatalf("Prompt: %v", err)
			}
			if res.StopReason != "end_turn" {
				t.Errorf("StopReason = %q, want end_turn", res.StopReason)
			}

			var types []string
			for _, ev := range events {
				types = append(types, ev.Type)
			}
			wantTypes := []string{"thought", "tool_start", "tool_end", "text", "usage", "usage"}
			if approvalMode == "ask" {
				wantTypes = []string{"thought", "tool_start", "tool_end", "error", "text", "usage", "usage"}
			}
			if !reflect.DeepEqual(types, wantTypes) {
				t.Errorf("event types = %v, want %v\nevents = %+v", types, wantTypes, events)
			}
			if events[1].ID != "call_1" || events[1].Name != "read" || events[1].Title != "Read README.md" {
				t.Errorf("tool_start = %+v", events[1])
			}
			if events[2].ID != "call_1" || events[2].Name != "read" || events[2].Status != ToolStatusOK {
				t.Errorf("tool_end = %+v", events[2])
			}
			if approvalMode == "ask" {
				if !strings.Contains(events[3].Message, "permission declined in headless ask mode") || !strings.Contains(events[3].Message, "Run shell command") {
					t.Errorf("error event = %+v", events[3])
				}
			}

			logBytes, err := os.ReadFile(logFile)
			if err != nil {
				t.Fatal(err)
			}
			logStr := string(logBytes)
			if !strings.Contains(logStr, `"-32601"`) && !strings.Contains(logStr, `-32601`) {
				t.Errorf("missing -32601 reply to unknown server RPC in log:\n%s", logStr)
			}
			if approvalMode == "bypass" {
				if !strings.Contains(logStr, `"optionId":"allow_once"`) {
					t.Errorf("bypass should select allow_once, log:\n%s", logStr)
				}
				if !strings.Contains(logStr, `"configId":"permissions"`) || !strings.Contains(logStr, `"value":"on"`) {
					t.Errorf("bypass should set permissions=on, log:\n%s", logStr)
				}
			} else {
				if !strings.Contains(logStr, `"optionId":"reject_once"`) {
					t.Errorf("ask should select reject_once, log:\n%s", logStr)
				}
			}
		})
	}
}

func TestClient_PermissionPlanCancelledFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	logFile := filepath.Join(t.TempDir(), "rpc.log")
	path, argv, env := helperCmd(t, "perm-no-reject", "ACP_LOG_FILE="+logFile)
	c, err := Start(ctx, path, argv, env, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	if _, err := c.Initialize(ctx, "0.2.0"); err != nil {
		t.Fatal(err)
	}
	sess, err := c.NewSession(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ConfigureSession(ctx, sess, ConfigureOptions{Approval: "plan"}); err != nil {
		t.Fatal(err)
	}

	var errs []StreamEvent
	if _, err := c.Prompt(ctx, sess.SessionID, "plan it", "plan", func(ev StreamEvent) {
		if ev.Type == EventError {
			errs = append(errs, ev)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Message, "headless plan mode") {
		t.Errorf("error events = %+v", errs)
	}
	logBytes, _ := os.ReadFile(logFile)
	logStr := string(logBytes)
	if !strings.Contains(logStr, `"configId":"mode"`) || !strings.Contains(logStr, `"value":"plan"`) {
		t.Errorf("plan should set mode=plan, log:\n%s", logStr)
	}
	if !strings.Contains(logStr, `"outcome":"cancelled"`) {
		t.Errorf("plan with no reject option should reply cancelled, log:\n%s", logStr)
	}
}

func TestClient_CancelAndProcessGroupTeardownNoOrphans(t *testing.T) {
	procCtx, procCancel := context.WithCancel(context.Background())
	defer procCancel()

	dir := t.TempDir()
	logFile := filepath.Join(dir, "rpc.log")
	pidFile := filepath.Join(dir, "grandchild.pid")
	path, argv, env := helperCmd(t, "block-for-cancel", "ACP_LOG_FILE="+logFile, "ACP_GRANDCHILD_PID_FILE="+pidFile)

	c, err := Start(procCtx, path, argv, env, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Initialize(procCtx, "0.2.0"); err != nil {
		t.Fatal(err)
	}
	sess, err := c.NewSession(procCtx, dir)
	if err != nil {
		t.Fatal(err)
	}

	turnCtx, turnCancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		turnCancel()
	}()
	_, err = c.Prompt(turnCtx, sess.SessionID, "wait", "bypass", func(StreamEvent) {})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Prompt err = %v, want context.Canceled", err)
	}
	_ = c.Close()

	logBytes, _ := os.ReadFile(logFile)
	if !strings.Contains(string(logBytes), `"method":"session/cancel"`) {
		t.Errorf("expected session/cancel notification on cancel, log:\n%s", string(logBytes))
	}

	pidRaw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read grandchild pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidRaw)))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid grandchild pid %q: %v", pidRaw, err)
	}
	// Give kernel a brief moment to reap killed process group.
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if kerr := syscall.Kill(pid, 0); errors.Is(kerr, syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatalf("grandchild PID %d survived Close() — process group teardown failed", pid)
}

func TestExtractModels_GroupedAndLegacyFallback(t *testing.T) {
	// Grouped configOptions with _meta contextWindow.
	sessGrouped := &SessionResult{
		ConfigOptions: []ConfigOption{
			{
				ID:           "model",
				CurrentValue: "anthropic/claude-sonnet-5",
				Options: []ConfigOptionEntry{
					{
						Group: "Anthropic",
						Name:  "Anthropic",
						Options: []ConfigOptionChoice{
							{
								Value: "anthropic/claude-sonnet-5",
								Name:  "Claude Sonnet 5",
								Meta:  map[string]any{"contextWindow": float64(200000)},
							},
						},
					},
				},
			},
			{
				ID: "thinking",
				Options: []ConfigOptionEntry{
					{Value: "default", Name: "Default"},
					{Value: "low", Name: "Low"},
					{Value: "high", Name: "High"},
				},
			},
		},
	}
	models, defID := ExtractModels(sessGrouped)
	if defID != "anthropic/claude-sonnet-5" || len(models) != 1 {
		t.Fatalf("grouped = %+v, def=%q", models, defID)
	}
	if models[0].ID != "anthropic/claude-sonnet-5" || models[0].Label != "Claude Sonnet 5" || models[0].ContextWindow != 200000 {
		t.Errorf("model = %+v", models[0])
	}
	if !reflect.DeepEqual(models[0].Efforts, []string{"low", "high"}) {
		t.Errorf("efforts = %v, want [low high]", models[0].Efforts)
	}

	// Legacy SessionModelState fallback.
	sessLegacy := &SessionResult{
		Models: &SessionModels{
			CurrentModelID: "legacy-1",
			AvailableModels: []AvailableModel{
				{ModelID: "legacy-1", Name: "Legacy One", Meta: map[string]any{"maxContextTokens": float64(128000)}},
				{ModelID: "legacy-2", Name: "Legacy Two", Meta: map[string]any{"context_window": float64(64000)}},
			},
		},
	}
	models, defID = ExtractModels(sessLegacy)
	if defID != "legacy-1" || len(models) != 2 || models[0].ContextWindow != 128000 || models[1].ContextWindow != 64000 {
		t.Errorf("legacy = %+v, def=%q", models, defID)
	}
}

func TestStreamWriter_Schema1NDJSON(t *testing.T) {
	var buf bytes.Buffer
	sw := NewStreamWriter(&buf)
	zero := 0
	if err := sw.Emit(StreamEvent{Type: EventStart, CLI: "opencode", Role: "worker", Transport: TransportACP, SessionID: "s1"}); err != nil {
		t.Fatal(err)
	}
	if err := sw.Emit(StreamEvent{Type: EventDone, ExitCode: &zero, StopReason: StopReasonEndTurn}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d: %q", len(lines), buf.String())
	}
	if strings.Contains(lines[0], "exit_code") {
		t.Errorf("start event must omit exit_code: %s", lines[0])
	}
	if !strings.Contains(lines[0], `"schema":1`) || !strings.Contains(lines[0], `"transport":"acp"`) {
		t.Errorf("start line = %s", lines[0])
	}
	if !strings.Contains(lines[1], `"exit_code":0`) || !strings.Contains(lines[1], `"stop_reason":"end_turn"`) {
		t.Errorf("done line = %s", lines[1])
	}
}

func TestClient_CloseDoesNotDeadlockWhenFramesFull(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	path, argv, env := helperCmd(t, "flood-notifications")
	c, err := Start(ctx, path, argv, env, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Initialize(ctx, "0.2.0"); err != nil {
		t.Fatal(err)
	}
	sess, err := c.NewSession(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Send session/prompt directly so 100 notifications pile up in c.frames
	// without being drained, then Close() must return promptly.
	if _, err := c.sendRequest("session/prompt", map[string]any{
		"sessionId": sess.SessionID,
		"prompt":    []map[string]any{{"type": "text", "text": "flood"}},
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)

	closed := make(chan error, 1)
	go func() {
		closed <- c.Close()
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Client.Close() deadlocked when c.frames buffer was full")
	}
}

func TestClient_FastExitDeliversFinalResponse(t *testing.T) {
	for i := 0; i < 15; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		path, argv, env := helperCmd(t, "fast-exit")
		c, err := Start(ctx, path, argv, env, t.TempDir())
		if err != nil {
			cancel()
			t.Fatalf("iter %d Start: %v", i, err)
		}
		if _, err := c.Initialize(ctx, "0.2.0"); err != nil {
			_ = c.Close()
			cancel()
			t.Fatalf("iter %d Initialize: %v", i, err)
		}
		sess, err := c.NewSession(ctx, t.TempDir())
		if err != nil {
			_ = c.Close()
			cancel()
			t.Fatalf("iter %d NewSession: %v", i, err)
		}
		res, err := c.Prompt(ctx, sess.SessionID, "quick", "bypass", nil)
		_ = c.Close()
		cancel()
		if err != nil {
			t.Fatalf("iter %d Prompt failed on fast exit: %v", i, err)
		}
		if res.StopReason != "end_turn" {
			t.Fatalf("iter %d StopReason = %q, want end_turn", i, res.StopReason)
		}
	}
}

func TestClient_NewAuthenticatedSession(t *testing.T) {
	auth := map[string]string{"FAKE_API_KEY": "api-key"}
	for name, tc := range map[string]struct {
		env     []string
		wantErr string
	}{
		"key set":   {env: []string{"FAKE_API_KEY=k"}},
		"key empty": {env: []string{"FAKE_API_KEY="}, wantErr: "Authentication required"},
		"key unset": {wantErr: "Authentication required"},
	} {
		t.Run(name, func(t *testing.T) {
			path, argv, env := helperCmd(t, "auth-required", tc.env...)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			client, err := Start(ctx, path, argv, env, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Close() }()
			res, err := client.Initialize(ctx, "test")
			if err != nil {
				t.Fatal(err)
			}
			sess, err := client.NewAuthenticatedSession(ctx, "/", res.AuthMethods, auth, tc.env)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || sess.SessionID != "ses_auth" {
				t.Fatalf("session = %+v, err = %v", sess, err)
			}
		})
	}
}
