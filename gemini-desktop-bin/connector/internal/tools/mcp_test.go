package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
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

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gemini-connector/internal/proto"
)

const testMcpProtocolVersion = "2025-11-25"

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
			protoVer, _ := req.Params["protocolVersion"].(string)
			if protoVer == "" {
				protoVer = testMcpProtocolVersion
			}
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
					"protocolVersion": protoVer,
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
			case "image_tool":
				var buf bytes.Buffer
				img := image.NewRGBA(image.Rect(0, 0, 4, 4))
				img.Set(0, 0, color.RGBA{R: 255, A: 255})
				_ = png.Encode(&buf, img)
				writeResp(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result": map[string]any{
						"content": []map[string]any{
							{"type": "text", "text": "screenshot captured"},
							{"type": "image", "data": base64.StdEncoding.EncodeToString(buf.Bytes()), "mimeType": "image/png"},
						},
					},
				})
			case "audio_tool":
				wav := []byte("RIFF\x24\x00\x00\x00WAVEfmt ")
				writeResp(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result": map[string]any{
						"content": []map[string]any{
							{"type": "audio", "data": base64.StdEncoding.EncodeToString(wav), "mimeType": "audio/wav"},
						},
					},
				})
			case "resource_tool":
				pdf := []byte("%PDF-1.4\n%mock\n")
				writeResp(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result": map[string]any{
						"content": []map[string]any{
							{
								"type": "resource",
								"resource": map[string]any{
									"uri":      "file:///tmp/report.pdf",
									"mimeType": "application/pdf",
									"blob":     base64.StdEncoding.EncodeToString(pdf),
								},
							},
						},
					},
				})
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
	var jsonProto atomic.Value
	var sseProto atomic.Value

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
			w.Header().Set("Allow", "POST, DELETE")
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
		switch req.Method {
		case "initialize":
			pv, _ := req.Params["protocolVersion"].(string)
			if pv == "" {
				pv = testMcpProtocolVersion
			}
			jsonProto.Store(pv)
			w.Header().Set("Mcp-Session-Id", "sess-json-1")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"protocolVersion": pv,
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "json-mock", "version": "1.0"},
				},
			})
		case "notifications/initialized":
			initializedSeen.Store(true)
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			wantPV, _ := jsonProto.Load().(string)
			if r.Header.Get("Mcp-Session-Id") != "sess-json-1" || r.Header.Get("MCP-Protocol-Version") != wantPV {
				http.Error(w, "missing session or protocol header", http.StatusBadRequest)
				return
			}
			w.Header().Set("Mcp-Session-Id", "sess-json-1")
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
			w.Header().Set("Mcp-Session-Id", "sess-json-1")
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
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"error":   map[string]any{"code": -32601, "message": "method not found"},
			})
		}
	}))
	defer jsonSrv.Close()

	sseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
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
		if req.Method == "initialize" || sseProto.Load() != nil {
			w.Header().Set("Mcp-Session-Id", "sess-sse-1")
		}
		notif, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/progress", "params": map[string]any{"progress": 1}})
		var result any
		var rpcErr any
		switch req.Method {
		case "initialize":
			pv, _ := req.Params["protocolVersion"].(string)
			if pv == "" {
				pv = testMcpProtocolVersion
			}
			sseProto.Store(pv)
			result = map[string]any{
				"protocolVersion": pv,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "sse-mock", "version": "1.0"},
			}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": "sse_echo", "description": "SSE echo", "inputSchema": map[string]any{"type": "object"}}}}
		case "tools/call":
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "sse-ok"}}}
		default:
			rpcErr = map[string]any{"code": -32601, "message": "method not found"}
		}
		payload := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(req.ID)}
		if rpcErr != nil {
			payload["error"] = rpcErr
		} else {
			payload["result"] = result
		}
		resp, _ := json.Marshal(payload)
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

func TestMcpMultimodalAttachmentsAndLegacySSE(t *testing.T) {
	// 1. Legacy SSE server via official go-sdk mcp.NewServer + mcp.NewSSEHandler.
	sdkSrv := mcp.NewServer(&mcp.Implementation{Name: "sdk-sse", Version: "1.0"}, nil)
	type emptyArgs struct{}
	mcp.AddTool(sdkSrv, &mcp.Tool{
		Name:        "sdk_image",
		Description: "Returns PNG image via SDK server",
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ emptyArgs) (*mcp.CallToolResult, any, error) {
		var buf bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, 2, 2))
		_ = png.Encode(&buf, img)
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: "sdk png"},
				&mcp.ImageContent{Data: buf.Bytes(), MIMEType: "image/png"},
			},
		}, nil, nil
	})
	sseHTTP := httptest.NewServer(mcp.NewSSEHandler(func(*http.Request) *mcp.Server {
		return sdkSrv
	}, nil))
	t.Cleanup(sseHTTP.Close)

	// 2. Mock Scotty upload server verifying Push-ID and X-Tenant-Id for attachments.
	var uploadSeq atomic.Int32
	scottySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/upload/":
			if r.Header.Get("Push-ID") != defaultAttachmentUploadPushID {
				http.Error(w, "bad Push-ID", http.StatusBadRequest)
				return
			}
			if r.Header.Get("X-Tenant-Id") != attachmentUploadTenantID {
				http.Error(w, "bad X-Tenant-Id", http.StatusBadRequest)
				return
			}
			w.Header().Set("X-Goog-Upload-Status", "active")
			w.Header().Set("X-Goog-Upload-URL", "http://"+r.Host+"/session/att")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/session/att":
			_, _ = io.ReadAll(r.Body)
			seq := uploadSeq.Add(1)
			w.Header().Set("X-Goog-Upload-Status", "final")
			_, _ = fmt.Fprintf(w, "mcp-blob-%d", seq)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(scottySrv.Close)

	toks := &fakeSkillTokenProvider{tokens: []string{"tok-mcp-att"}}
	attMgr := NewAttachmentManager(toks, nil)
	attMgr.uploadURL = scottySrv.URL + "/upload/"
	attMgr.allowTestHosts = true

	cfgPath := filepath.Join(t.TempDir(), "mcp_config.json")
	writeMcpConfigFile(t, cfgPath, map[string]McpServerConfig{
		"mock":    mockMcpServerEntry(t, "", "", nil, 10),
		"sdk-sse": {Type: "sse", URL: sseHTTP.URL},
	})

	mgr := NewMcpManager(cfgPath, nil)
	mgr.SetAttachments(attMgr)
	t.Cleanup(mgr.CloseAll)
	disp := NewDispatcher(Config{MCP: mgr, Attachments: attMgr})
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-mm"}

	// ImageContent via stdio mock
	imgRes := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{"ServerName": "mock", "ToolName": "image_tool"})
	if len(imgRes.Attachments) != 1 {
		t.Fatalf("expected 1 image attachment, got %#v (data=%#v)", imgRes.Attachments, imgRes.Data)
	}
	if imgRes.Attachments[0].BlobID != "mcp-blob-1" ||
		imgRes.Attachments[0].FileType != proto.FileTypeImage ||
		imgRes.Attachments[0].MimeType != "image/png" ||
		imgRes.Attachments[0].FileSource != proto.FileSourceToolGenerated {
		t.Fatalf("unexpected image attachment: %#v", imgRes.Attachments[0])
	}

	// AudioContent via stdio mock
	audRes := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{"ServerName": "mock", "ToolName": "audio_tool"})
	if len(audRes.Attachments) != 1 || audRes.Attachments[0].FileType != proto.FileTypeAudio || audRes.Attachments[0].MimeType != "audio/wav" {
		t.Fatalf("unexpected audio attachment: %#v", audRes.Attachments)
	}

	// EmbeddedResource PDF via stdio mock
	pdfRes := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{"ServerName": "mock", "ToolName": "resource_tool"})
	if len(pdfRes.Attachments) != 1 || pdfRes.Attachments[0].FileType != proto.FileTypePDF || pdfRes.Attachments[0].Name != "report.pdf" {
		t.Fatalf("unexpected pdf attachment: %#v", pdfRes.Attachments)
	}

	// Legacy SSE + ImageContent via SDK server
	sseRes := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{"ServerName": "sdk-sse", "ToolName": "sdk_image"})
	if len(sseRes.Attachments) != 1 || sseRes.Attachments[0].FileType != proto.FileTypeImage || !strings.Contains(fmt.Sprint(sseRes.Data["output"]), "sdk png") {
		t.Fatalf("unexpected sdk-sse result: data=%#v atts=%#v", sseRes.Data, sseRes.Attachments)
	}

	// Offline fallback (no token provider) -> inline FileRawContents bytes
	mgr.SetAttachments(nil)
	offRes := disp.Dispatch(ctx, ec, "execute_mcp", map[string]any{"ServerName": "mock", "ToolName": "image_tool"})
	if len(offRes.Attachments) != 1 || offRes.Attachments[0].BlobID != "" || len(offRes.Attachments[0].RawBytes) == 0 {
		t.Fatalf("expected inline fallback RawBytes, got %#v", offRes.Attachments)
	}
}

func TestMcpListServersRunsInParallel(t *testing.T) {
	newSlowServer := func(name string) *httptest.Server {
		sdkSrv := mcp.NewServer(&mcp.Implementation{Name: name, Version: "1.0"}, nil)
		type emptyArgs struct{}
		mcp.AddTool(sdkSrv, &mcp.Tool{Name: "ping_" + name, Description: "ping"}, func(ctx context.Context, req *mcp.CallToolRequest, _ emptyArgs) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: name}}}, nil, nil
		})
		handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
			return sdkSrv
		}, nil)
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if bytes.Contains(body, []byte(`"tools/list"`)) {
				time.Sleep(110 * time.Millisecond)
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			handler.ServeHTTP(w, r)
		}))
	}

	s1 := newSlowServer("alpha")
	t.Cleanup(s1.Close)
	s2 := newSlowServer("beta")
	t.Cleanup(s2.Close)
	s3 := newSlowServer("gamma")
	t.Cleanup(s3.Close)

	cfgPath := filepath.Join(t.TempDir(), "mcp_config.json")
	writeMcpConfigFile(t, cfgPath, map[string]McpServerConfig{
		"gamma": {ServerURL: s3.URL},
		"alpha": {ServerURL: s1.URL},
		"beta":  {ServerURL: s2.URL},
	})

	mgr := NewMcpManager(cfgPath, nil)
	t.Cleanup(mgr.CloseAll)

	start := time.Now()
	res := mgr.ListServers(context.Background(), "chat-par-list", "")
	elapsed := time.Since(start)

	servers, _ := res["servers"].([]any)
	if len(servers) != 3 {
		t.Fatalf("expected 3 servers, got %#v", res)
	}
	for i, want := range []string{"alpha", "beta", "gamma"} {
		ent, _ := servers[i].(map[string]any)
		if ent["name"] != want {
			t.Fatalf("server[%d].name = %v, want %q", i, ent["name"], want)
		}
	}
	if elapsed >= 260*time.Millisecond {
		t.Fatalf("ListServers took %v, expected parallel execution (<260ms vs >=330ms serial)", elapsed)
	}
}

func TestMcpScheduleStopChatKeepsWarmAndExpiresWhenIdle(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "mcp_servers.json")
	pidFile := filepath.Join(t.TempDir(), "mock.pid")
	writeMcpConfigFile(t, cfgPath, map[string]McpServerConfig{
		"mock": mockMcpServerEntry(t, "", pidFile, nil, 10),
	})

	mgr := NewMcpManager(cfgPath, nil)
	mgr.SetIdleTTL(90 * time.Millisecond)
	t.Cleanup(mgr.CloseAll)

	res := mgr.ListServers(context.Background(), "chat-warm", "")
	if servers, _ := res["servers"].([]any); len(servers) != 1 {
		t.Fatalf("expected 1 server, got %#v", res)
	}
	rawPID1, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read pidFile: %v", err)
	}
	pid1, err := strconv.Atoi(strings.TrimSpace(string(rawPID1)))
	if err != nil || pid1 <= 0 {
		t.Fatalf("invalid pid1 %q: %v", string(rawPID1), err)
	}

	// Schedule stop and reuse within idleTTL: process must stay warm with same PID.
	mgr.ScheduleStopChat("chat-warm")
	time.Sleep(30 * time.Millisecond)
	_ = mgr.ListServers(context.Background(), "chat-warm", "")
	time.Sleep(80 * time.Millisecond)
	if err := syscall.Kill(pid1, 0); err != nil {
		t.Fatalf("expected warm MCP process pid=%d to stay alive across reuse, got %v", pid1, err)
	}
	rawPID2, _ := os.ReadFile(pidFile)
	pid2, _ := strconv.Atoi(strings.TrimSpace(string(rawPID2)))
	if pid2 != pid1 {
		t.Fatalf("expected warm cache hit to keep pid=%d, got pid=%d", pid1, pid2)
	}

	// Schedule stop and wait past idleTTL without reuse: process must terminate.
	mgr.ScheduleStopChat("chat-warm")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid1, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("expected idle MCP process pid=%d to terminate after idleTTL", pid1)
}
