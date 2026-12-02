package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestHelperMockMcpServer acts as a zero-dependency stdio JSON-RPC 2.0 MCP server subprocess.
func TestHelperMockMcpServer(t *testing.T) {
	if os.Getenv("GO_WANT_MOCK_MCP_SERVER") != "1" {
		return
	}
	mode := os.Getenv("MOCK_MCP_MODE")
	if mode == "fail_start" {
		fmt.Fprintln(os.Stderr, "mock startup failure")
		os.Exit(1)
	}

	pidFile := os.Getenv("MOCK_MCP_PID_FILE")
	if pidFile != "" {
		_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600)
	}

	r := bufio.NewReader(os.Stdin)
	writeResp := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}

	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				os.Exit(0)
			}
			os.Exit(1)
		}
		trimmed := strings.TrimSpace(string(line))
		if trimmed == "" {
			continue
		}
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  map[string]any  `json:"params"`
		}
		if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
			continue
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}

		switch req.Method {
		case "initialize":
			// Emit a benign notification before response to verify reader ignores notifications.
			writeResp(map[string]any{
				"jsonrpc": "2.0",
				"method":  "notifications/message",
				"params":  map[string]any{"level": "info"},
			})
			writeResp(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"protocolVersion": mcpProtocolVersion,
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "mock-mcp", "version": "1.0"},
				},
			})
		case "tools/list":
			cursor, _ := req.Params["cursor"].(string)
			if mode == "big_list" {
				var tools []map[string]any
				bigDesc := strings.Repeat("x", 900)
				for i := 0; i < 80; i++ {
					tools = append(tools, map[string]any{
						"name":        fmt.Sprintf("tool_%02d", i),
						"description": bigDesc,
						"inputSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"payload": map[string]any{"type": "string", "description": bigDesc},
							},
						},
						"annotations": map[string]any{"destructiveHint": false},
					})
				}
				writeResp(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result":  map[string]any{"tools": tools},
				})
				continue
			}
			if cursor == "" {
				writeResp(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result": map[string]any{
						"tools": []map[string]any{
							{
								"name":        "echo",
								"description": "Echo input message",
								"inputSchema": map[string]any{
									"type": "object",
									"properties": map[string]any{
										"msg": map[string]any{"type": "string"},
									},
									"required": []string{"msg"},
								},
								"annotations": map[string]any{"destructiveHint": false},
							},
						},
						"nextCursor": "page-2",
					},
				})
			} else {
				writeResp(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result": map[string]any{
						"tools": []map[string]any{
							{
								"name":        "danger_op",
								"description": "Destructive mock op",
								"annotations": map[string]any{"destructiveHint": true},
							},
						},
					},
				})
			}
		case "tools/call":
			toolName, _ := req.Params["name"].(string)
			tArgs, _ := req.Params["arguments"].(map[string]any)
			switch toolName {
			case "echo":
				msg, _ := tArgs["msg"].(string)
				envVal := os.Getenv("MOCK_EXTRA_ENV")
				writeResp(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result": map[string]any{
						"content": []map[string]any{
							{"type": "text", "text": fmt.Sprintf("echo:%s env:%s pid:%d", msg, envVal, os.Getpid())},
						},
					},
				})
			case "err_tool":
				writeResp(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result": map[string]any{
						"isError": true,
						"content": []map[string]any{{"type": "text", "text": "tool failed intentionally"}},
					},
				})
			case "hang_tool":
				time.Sleep(5 * time.Second)
				writeResp(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result": map[string]any{
						"content": []map[string]any{{"type": "text", "text": "late"}},
					},
				})
			case "crash_tool":
				os.Exit(2)
			default:
				writeResp(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"error":   map[string]any{"code": -32601, "message": "unknown tool"},
				})
			}
		default:
			writeResp(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"error":   map[string]any{"code": -32601, "message": "method not found"},
			})
		}
	}
}

func mockMcpServerEntry(t *testing.T, mode, pidFile string, extra map[string]string, timeoutSec int) McpServerConfig {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	env := map[string]string{
		"GO_WANT_MOCK_MCP_SERVER": "1",
		"MOCK_MCP_MODE":           mode,
		"MOCK_EXTRA_ENV":          "ok",
	}
	if pidFile != "" {
		env["MOCK_MCP_PID_FILE"] = pidFile
	}
	for k, v := range extra {
		env[k] = v
	}
	return McpServerConfig{
		Command:        exe,
		Args:           []string{"-test.run=TestHelperMockMcpServer"},
		Env:            env,
		DisplayName:    "Mock Server",
		Description:    "Mock MCP server",
		TimeoutSeconds: timeoutSec,
	}
}

func writeMcpConfigFile(t *testing.T, path string, servers map[string]McpServerConfig) {
	t.Helper()
	data, err := json.MarshalIndent(McpConfig{Servers: servers}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMcpBridgeEndToEnd(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "mcp_servers.json")
	pidFile := filepath.Join(t.TempDir(), "mock.pid")

	mgr := NewMcpManager(cfgPath, nil)
	t.Cleanup(mgr.CloseAll)

	disp := NewDispatcher(Config{MCP: mgr})
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-mcp", AccountKey: "acct-1"}

	// 1. Missing config yields empty servers array.
	resEmpty := disp.Dispatch(ctx, ec, "list_mcp", nil)
	if srvs, ok := resEmpty.Data["servers"].([]any); !ok || len(srvs) != 0 {
		t.Fatalf("expected empty servers for missing config, got %#v", resEmpty.Data)
	}

	// 2. Healthy server + broken server: list_mcp returns paginated tools for healthy and error note for broken.
	writeMcpConfigFile(t, cfgPath, map[string]McpServerConfig{
		"mock":   mockMcpServerEntry(t, "", pidFile, nil, 5),
		"broken": mockMcpServerEntry(t, "fail_start", "", map[string]string{"Description": ""}, 5),
		"muted": func() McpServerConfig {
			c := mockMcpServerEntry(t, "", "", nil, 5)
			c.Disabled = true
			return c
		}(),
	})

	resList := disp.Dispatch(ctx, ec, "list_mcp", nil)
	srvs, ok := resList.Data["servers"].([]any)
	if !ok || len(srvs) != 2 {
		t.Fatalf("expected 2 enabled servers, got %#v", resList.Data)
	}

	brokenEntry := srvs[0].(map[string]any)
	if brokenEntry["name"] != "broken" {
		t.Fatalf("expected broken first sorted, got %#v", brokenEntry)
	}
	if desc, _ := brokenEntry["description"].(string); !strings.Contains(desc, "Failed to load tools:") {
		t.Fatalf("expected broken description with Failed to load tools, got %#v", brokenEntry)
	}

	mockEntry := srvs[1].(map[string]any)
	if mockEntry["name"] != "mock" || mockEntry["displayName"] != "Mock Server" {
		t.Fatalf("unexpected mock entry: %#v", mockEntry)
	}
	mockTools := mockEntry["tools"].([]map[string]any)
	if len(mockTools) != 2 {
		t.Fatalf("expected 2 paginated tools, got %#v", mockTools)
	}
	if mockTools[0]["name"] != "echo" || mockTools[1]["name"] != "danger_op" {
		t.Fatalf("unexpected tools: %#v", mockTools)
	}
	if ann := mockTools[1]["toolAnnotations"].(map[string]any); ann["destructiveHint"] != true {
		t.Fatalf("expected destructiveHint=true on danger_op, got %#v", mockTools[1])
	}

	// 3. execute_mcp with map Arguments and JSON-string Arguments.
	resExec1 := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{
		"ServerName":      "mock",
		"ToolName":        "echo",
		"Arguments":       map[string]any{"msg": "hello"},
		"destructiveHint": false,
	})
	if resExec1.Data["error"] != nil || resExec1.Data["server"] != "mock" || resExec1.Data["tool"] != "echo" {
		t.Fatalf("unexpected execute_mcp map result: %#v", resExec1.Data)
	}
	out1, _ := resExec1.Data["output"].(string)
	if !strings.Contains(out1, "echo:hello env:ok") {
		t.Fatalf("unexpected execute_mcp output: %q", out1)
	}

	resExec2 := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{
		"server_name": "mock",
		"tool_name":   "echo",
		"arguments":   `{"msg":"from-json"}`,
	})
	out2, _ := resExec2.Data["output"].(string)
	if !strings.Contains(out2, "echo:from-json") {
		t.Fatalf("unexpected JSON-string Arguments output: %#v", resExec2.Data)
	}
	// Cached client should keep same PID across calls.
	if out1 != strings.ReplaceAll(out2, "from-json", "hello") {
		t.Fatalf("expected cached client PID reuse: out1=%q out2=%q", out1, out2)
	}

	// 4. Validation & soft errors.
	if errRes := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{"ToolName": "echo"}); errRes.Data["error"] == nil {
		t.Fatalf("expected error for missing ServerName")
	}
	if errRes := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{"ServerName": "mock"}); errRes.Data["error"] == nil {
		t.Fatalf("expected error for missing ToolName")
	}
	if errRes := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{"ServerName": "nope", "ToolName": "echo"}); !strings.Contains(errRes.Data["error"].(string), "Unknown MCP server") {
		t.Fatalf("expected Unknown MCP server error, got %#v", errRes.Data)
	}
	if errRes := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{"ServerName": "mock", "ToolName": "echo", "Arguments": "{bad"}); !strings.Contains(errRes.Data["error"].(string), "Failed to parse Arguments") {
		t.Fatalf("expected Failed to parse Arguments error, got %#v", errRes.Data)
	}
	if errRes := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{"ServerName": "mock", "ToolName": "err_tool"}); !strings.Contains(errRes.Data["error"].(string), "tool failed intentionally") {
		t.Fatalf("expected tool error propagated, got %#v", errRes.Data)
	}

	// 5. Crash restarts automatically on next call.
	crashRes := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{"ServerName": "mock", "ToolName": "crash_tool"})
	if crashRes.Data["error"] == nil {
		t.Fatalf("expected error when MCP server crashes")
	}
	resAfterCrash := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{"ServerName": "mock", "ToolName": "echo", "Arguments": map[string]any{"msg": "restarted"}})
	out3, _ := resAfterCrash.Data["output"].(string)
	if !strings.Contains(out3, "echo:restarted") {
		t.Fatalf("expected restart after crash, got %#v", resAfterCrash.Data)
	}

	// 6. StopChat terminates the subprocess cleanly.
	pidRaw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read pidFile: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidRaw)))
	if err != nil {
		t.Fatalf("parse pid: %v", err)
	}
	mgr.StopChat("chat-mcp")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("expected mock MCP server pid=%d terminated on StopChat, got %v", pid, err)
	}
}

func TestMcpTimeoutAndHotReloadAndBudget(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "mcp_servers.json")
	mgr := NewMcpManager(cfgPath, nil)
	t.Cleanup(mgr.CloseAll)
	disp := NewDispatcher(Config{MCP: mgr})
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-budget", AccountKey: "acct-1"}

	// Timeout test with TimeoutSeconds=1.
	writeMcpConfigFile(t, cfgPath, map[string]McpServerConfig{
		"slow": mockMcpServerEntry(t, "", "", nil, 1),
	})
	resTimeout := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{
		"ServerName": "slow",
		"ToolName":   "hang_tool",
	})
	errStr, _ := resTimeout.Data["error"].(string)
	if !strings.Contains(errStr, "timed out") {
		t.Fatalf("expected timeout soft error, got %#v", resTimeout.Data)
	}

	// Hot reload & budget truncation test.
	time.Sleep(20 * time.Millisecond)
	writeMcpConfigFile(t, cfgPath, map[string]McpServerConfig{
		"big": mockMcpServerEntry(t, "big_list", "", nil, 10),
	})
	resBig := disp.Dispatch(ctx, ec, "list_mcp", nil)
	srvs := resBig.Data["servers"].([]any)
	if len(srvs) != 1 {
		t.Fatalf("expected hot-reloaded big server, got %#v", resBig.Data)
	}
	bigSrv := srvs[0].(map[string]any)
	if desc, _ := bigSrv["description"].(string); !strings.Contains(desc, "Tool descriptions omitted to fit the output limit.") {
		t.Fatalf("expected omitted tool descriptions note, got %#v", bigSrv["description"])
	}
	serialized, err := json.Marshal(resBig.Data)
	if err != nil || len(serialized) > maxListMcpBytes {
		t.Fatalf("expected list_mcp within %d byte budget, got len=%d err=%v", maxListMcpBytes, len(serialized), err)
	}
}

func TestResolveMcpConfigPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")

	agPath, err := ResolveMcpConfigPath(true)
	if err != nil {
		t.Fatalf("ResolveMcpConfigPath(true): %v", err)
	}
	wantAg := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	if agPath != wantAg {
		t.Fatalf("got %q, want %q", agPath, wantAg)
	}

	defPath, err := ResolveMcpConfigPath(false)
	if err != nil {
		t.Fatalf("ResolveMcpConfigPath(false): %v", err)
	}
	wantDef := filepath.Join(home, ".config", "gemini-desktop", "mcp_config.json")
	if defPath != wantDef {
		t.Fatalf("got %q, want %q", defPath, wantDef)
	}

	xdgCfg := filepath.Join(t.TempDir(), "xdg-config")
	t.Setenv("XDG_CONFIG_HOME", xdgCfg)

	xdgDefPath, err := ResolveMcpConfigPath(false)
	if err != nil {
		t.Fatalf("ResolveMcpConfigPath(false) with XDG_CONFIG_HOME: %v", err)
	}
	wantXdgDef := filepath.Join(xdgCfg, "gemini-desktop", "mcp_config.json")
	if xdgDefPath != wantXdgDef {
		t.Fatalf("got %q, want %q", xdgDefPath, wantXdgDef)
	}

	xdgAgPath, err := ResolveMcpConfigPath(true)
	if err != nil {
		t.Fatalf("ResolveMcpConfigPath(true) with XDG_CONFIG_HOME: %v", err)
	}
	if xdgAgPath != wantAg {
		t.Fatalf("got %q, want %q", xdgAgPath, wantAg)
	}
}

func TestMcpHTTPTransportJSONAndSSE(t *testing.T) {
	t.Setenv("TEST_MCP_TOKEN", "secret-token-42")

	var initializedSeen atomic.Bool
	var deleteSeen atomic.Bool
	var sseCount atomic.Int32

	jsonSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-token-42" {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodDelete {
			if r.Header.Get("Mcp-Session-Id") == "sess-json-1" {
				deleteSeen.Store(true)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params map[string]any  `json:"params"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Mcp-Session-Id", "sess-json-1")
		switch req.Method {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"protocolVersion": mcpProtocolVersion,
					"capabilities":    map[string]any{"tools": map[string]any{}},
				},
			})
		case "notifications/initialized":
			initializedSeen.Store(true)
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if r.Header.Get("Mcp-Session-Id") != "sess-json-1" || r.Header.Get("MCP-Protocol-Version") != mcpProtocolVersion {
				http.Error(w, "missing session or protocol header", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"tools": []map[string]any{
						{
							"name":        "remote_ping",
							"description": "Ping remote HTTP MCP",
							"inputSchema": map[string]any{"type": "object"},
						},
					},
				},
			})
		case "tools/call":
			args, _ := req.Params["arguments"].(map[string]any)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": fmt.Sprintf("pong:%v", args["val"])},
					},
				},
			})
		}
	}))
	defer jsonSrv.Close()

	sseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params map[string]any  `json:"params"`
		}
		_ = json.Unmarshal(body, &req)
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		sseCount.Add(1)
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Mcp-Session-Id", "sess-sse-1")
		notif, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/progress", "params": map[string]any{"progress": 1}})
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": mcpProtocolVersion, "capabilities": map[string]any{}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": "sse_echo", "description": "SSE echo"}}}
		case "tools/call":
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "sse-ok"}}}
		}
		resp, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(req.ID), "result": result})
		_, _ = fmt.Fprintf(w, ": comment\r\nevent: message\r\ndata: %s\r\n\r\ndata: %s\r\n\r\n", notif, resp)
	}))
	defer sseSrv.Close()

	cfgPath := filepath.Join(t.TempDir(), "mcp_config.json")
	writeMcpConfigFile(t, cfgPath, map[string]McpServerConfig{
		"http-json": {
			ServerURL: jsonSrv.URL,
			Headers:   map[string]string{"Authorization": "Bearer $TEST_MCP_TOKEN"},
		},
		"http-sse": {
			URL: sseSrv.URL,
		},
	})

	mgr := NewMcpManager(cfgPath, nil)
	disp := NewDispatcher(Config{MCP: mgr})
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-http"}

	listed := disp.Dispatch(ctx, ec, "list_mcp", nil)
	srvs, ok := listed.Data["servers"].([]any)
	if !ok || len(srvs) != 2 {
		t.Fatalf("expected 2 HTTP MCP servers, got %#v", listed.Data)
	}
	if !initializedSeen.Load() {
		t.Fatalf("expected notifications/initialized sent to JSON HTTP server")
	}

	resJSON := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{
		"ServerName": "http-json",
		"ToolName":   "remote_ping",
		"Arguments":  map[string]any{"val": "ok"},
	})
	if resJSON.Data["output"] != "pong:ok" {
		t.Fatalf("unexpected http-json execute_mcp result: %#v", resJSON.Data)
	}

	resSSE := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{
		"ServerName": "http-sse",
		"ToolName":   "sse_echo",
	})
	if resSSE.Data["output"] != "sse-ok" || sseCount.Load() < 3 {
		t.Fatalf("unexpected http-sse execute_mcp result: %#v count=%d", resSSE.Data, sseCount.Load())
	}

	mgr.CloseAll()
	if !deleteSeen.Load() {
		t.Fatalf("expected HTTP DELETE sent with Mcp-Session-Id on CloseAll")
	}
}

func TestMcpSetConfigPathSwitchesAndClosesOldClients(t *testing.T) {
	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.json")
	pathB := filepath.Join(dir, "b.json")
	pidFileA := filepath.Join(dir, "a.pid")

	writeMcpConfigFile(t, pathA, map[string]McpServerConfig{
		"srv-a": mockMcpServerEntry(t, "", pidFileA, nil, 5),
	})
	writeMcpConfigFile(t, pathB, map[string]McpServerConfig{
		"srv-b": mockMcpServerEntry(t, "", "", nil, 5),
	})

	mgr := NewMcpManager(pathA, nil)
	t.Cleanup(mgr.CloseAll)
	disp := NewDispatcher(Config{MCP: mgr})
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-switch"}

	resA := disp.Dispatch(ctx, ec, "list_mcp", nil)
	srvsA := resA.Data["servers"].([]any)
	if len(srvsA) != 1 || srvsA[0].(map[string]any)["name"] != "srv-a" {
		t.Fatalf("expected srv-a before switch, got %#v", resA.Data)
	}
	pidRaw, err := os.ReadFile(pidFileA)
	if err != nil {
		t.Fatalf("read pidFileA: %v", err)
	}
	pidA, err := strconv.Atoi(strings.TrimSpace(string(pidRaw)))
	if err != nil {
		t.Fatalf("parse pidA: %v", err)
	}

	mgr.SetConfigPath(pathB)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pidA, 0); errors.Is(err, syscall.ESRCH) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := syscall.Kill(pidA, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("expected old MCP process pid=%d closed on SetConfigPath, got %v", pidA, err)
	}

	resB := disp.Dispatch(ctx, ec, "list_mcp", nil)
	srvsB := resB.Data["servers"].([]any)
	if len(srvsB) != 1 || srvsB[0].(map[string]any)["name"] != "srv-b" {
		t.Fatalf("expected srv-b after switch, got %#v", resB.Data)
	}
}
