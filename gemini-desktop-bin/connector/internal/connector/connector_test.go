package connector

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gemini-connector/internal/ipc"
	"gemini-connector/internal/proto"
	"gemini-connector/internal/rpc"
	"gemini-connector/internal/tools"
)

func TestBuildCapabilitiesAndRegisterRequest(t *testing.T) {
	capsAsk := BuildCapabilities(proto.NetworkAccessAsk, true, true, false, false, false, false)
	wantAsk := []int32{379, 451, 467, 453, 491, 506, 524, 567, 559}
	if !reflect.DeepEqual(capsAsk, wantAsk) {
		t.Fatalf("capsAsk = %v, want %v", capsAsk, wantAsk)
	}

	capsNever := BuildCapabilities(proto.NetworkAccessNever, false, false, false, false, false, false)
	wantNever := []int32{379, 451, 467, 453, 491, 506, 524, 503}
	if !reflect.DeepEqual(capsNever, wantNever) {
		t.Fatalf("capsNever = %v, want %v", capsNever, wantNever)
	}

	capsFullFS := BuildCapabilities(proto.NetworkAccessAsk, false, false, true, false, false, false)
	wantFullFS := []int32{379, 451, 467, 453, 491, 506, 524, 497}
	if !reflect.DeepEqual(capsFullFS, wantFullFS) {
		t.Fatalf("capsFullFS = %v, want %v", capsFullFS, wantFullFS)
	}

	capsPython := BuildCapabilities(proto.NetworkAccessAsk, false, false, false, true, false, false)
	wantPython := []int32{379, 451, 467, 453, 491, 506, 524, 471}
	if !reflect.DeepEqual(capsPython, wantPython) {
		t.Fatalf("capsPython = %v, want %v", capsPython, wantPython)
	}

	capsBrowserNoScript := BuildCapabilities(proto.NetworkAccessAsk, false, false, false, false, true, false)
	wantBrowserNoScript := []int32{379, 451, 467, 453, 491, 506, 524, 569}
	if !reflect.DeepEqual(capsBrowserNoScript, wantBrowserNoScript) {
		t.Fatalf("capsBrowserNoScript = %v, want %v", capsBrowserNoScript, wantBrowserNoScript)
	}

	capsBrowserAll := BuildCapabilities(proto.NetworkAccessAsk, false, false, false, false, true, true)
	wantBrowserAll := []int32{379, 451, 467, 453, 491, 506, 524, 569, 570}
	if !reflect.DeepEqual(capsBrowserAll, wantBrowserAll) {
		t.Fatalf("capsBrowserAll = %v, want %v", capsBrowserAll, wantBrowserAll)
	}

	req := BuildRegisterDeviceRequest("dev-1", "box", []string{"/w1"}, true, true, proto.NetworkAccessAlways, capsAsk, time.Unix(1770000000, 0))
	if req.DeviceInfo.AppVersion != "1.8.0" || req.FCMToken != "dev-1" {
		t.Fatalf("unexpected RegisterDeviceRequest header fields: %#v", req)
	}
	if req.TargetSurface != proto.TargetSurfaceUnspecified {
		t.Fatalf("TargetSurface should remain unset, got %v", req.TargetSurface)
	}
	if len(req.DesktopDeviceInfo.ConnectedFolders) != 1 || req.DesktopDeviceInfo.ConnectedFolders[0].Name != "/w1" {
		t.Fatalf("unexpected connected folders: %#v", req.DesktopDeviceInfo.ConnectedFolders)
	}
}

func TestTokenSinkValidation(t *testing.T) {
	var reqCount int
	ts := NewTokenSink(nil)
	ts.SetCallbacks(func() { reqCount++ }, nil, nil)

	// Reject PII account_key containing '@'.
	ts.Set("tok-1", time.Now().Add(time.Hour).UnixMilli(), "alice@example.com")
	if ts.HasValidToken() {
		t.Fatal("expected PII account_key token to be rejected")
	}

	// Expired token triggers TOKEN_REQUEST and is not valid.
	ts.Set("tok-exp", time.Now().Add(-time.Minute).UnixMilli(), "acct-123")
	if ts.HasValidToken() || reqCount == 0 {
		t.Fatalf("expected expired token invalid and token request sent (reqCount=%d)", reqCount)
	}

	// Valid non-PII token succeeds.
	ts.Set("tok-ok", time.Now().Add(time.Hour).UnixMilli(), "acct-123")
	if !ts.HasValidToken() {
		t.Fatal("expected valid token")
	}
	gotTok, err := ts.AccessToken(context.Background())
	if err != nil || gotTok != "tok-ok" {
		t.Fatalf("AccessToken = (%q, %v)", gotTok, err)
	}

	// Sign-out clears token.
	ts.Set("", 0, "")
	if ts.HasValidToken() {
		t.Fatal("expected signed out state")
	}
}

func TestTokenSinkPassiveExpiryTriggersRefresh(t *testing.T) {
	now := time.Unix(1770000000, 0).UTC()
	var reqCount, validCount int
	ts := NewTokenSink(nil)
	ts.now = func() time.Time { return now }
	ts.SetCallbacks(
		func() { reqCount++ },
		nil,
		func(string) { validCount++ },
	)

	// Signed-out sink should not trigger refresh requests.
	ts.RequestRefreshIfExpired()
	if reqCount != 0 {
		t.Fatalf("expected no refresh request when signed out, got %d", reqCount)
	}

	// Token valid for 90s (> 60s refresh margin) triggers initial valid callback.
	ts.Set("tok-1", now.Add(90*time.Second).UnixMilli(), "acct-123")
	if validCount != 1 || !ts.HasValidToken() {
		t.Fatalf("expected valid token and validCount=1, got validCount=%d valid=%v", validCount, ts.HasValidToken())
	}

	// Advance clock by 80s (10s remaining < 15s margin): passively expired.
	now = now.Add(80 * time.Second)
	if ts.HasValidToken() {
		t.Fatal("expected passive expiration within 15s margin")
	}

	// RequestRefreshIfExpired fires once and throttles immediate repeats.
	ts.RequestRefreshIfExpired()
	ts.RequestRefreshIfExpired()
	if reqCount != 1 {
		t.Fatalf("expected 1 throttled refresh request, got %d", reqCount)
	}

	// Refreshed token for the same account triggers onValidToken("token_available").
	ts.Set("tok-2", now.Add(time.Hour).UnixMilli(), "acct-123")
	if validCount != 2 || !ts.HasValidToken() {
		t.Fatalf("expected refreshed token to fire validCount=2, got validCount=%d valid=%v", validCount, ts.HasValidToken())
	}
}

func TestEndToEndAppUDSAndToolStream(t *testing.T) {
	stateDir := t.TempDir()
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "note.txt"), []byte("hello connector"), 0o644); err != nil {
		t.Fatal(err)
	}
	sockPath := filepath.Join(t.TempDir(), "conn.sock")

	var mu sync.Mutex
	var registeredReq *proto.RegisterDeviceRequest
	var toolResp *proto.FunctionResponse

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case rpc.MethodRegister:
				frame, err := rpc.ReadFrame(r.Body)
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var req proto.RegisterDeviceRequest
				_ = proto.Unmarshal(frame, &req)
				mu.Lock()
				registeredReq = &req
				mu.Unlock()

				rb, _ := proto.Marshal(&proto.RegisterDeviceResponse{FCMToken: req.FCMToken})
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				_ = rpc.WriteFrame(w, rb)
				w.Header().Set("Grpc-Status", "0")
			case rpc.MethodExecuteRemote:
				f1, err := rpc.ReadFrame(r.Body)
				if err != nil {
					return
				}
				var cReq proto.ExecuteRemoteToolsRequest
				_ = proto.Unmarshal(f1, &cReq)

				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)

				ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConnectAck: &proto.RemoteToolConnectResponse{Connected: true, SessionID: "s-1"},
				})
				_ = rpc.WriteFrame(w, ack)
				args, _ := proto.StructFromMap(map[string]any{"directory_path": workDir})
				call, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConversationID: "chat-e2e",
					ToolCall: &proto.ClientFunctionCallArgs{
						FunctionCalls: []*proto.FunctionCall{
							{Name: "ListDir", ID: "call-1", Args: args},
						},
					},
				})
				_ = rpc.WriteFrame(w, call)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}

				f2, err := rpc.ReadFrame(r.Body)
				if err == nil {
					var resReq proto.ExecuteRemoteToolsRequest
					if proto.Unmarshal(f2, &resReq) == nil && resReq.ToolResult != nil && len(resReq.ToolResult.FunctionResponses) == 1 {
						mu.Lock()
						toolResp = resReq.ToolResult.FunctionResponses[0]
						mu.Unlock()
					}
				}
				done, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					SessionComplete: &proto.RemoteToolSessionComplete{},
				})
				_ = rpc.WriteFrame(w, done)
				w.Header().Set("Grpc-Status", "0")
			}
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	app, err := NewApp(Options{
		SessionPipe:         sockPath,
		ServerOverride:      ln.Addr().String(),
		Insecure:            true,
		StateDir:            stateDir,
		EnableRemoteCommand: true,
		NetworkPolicy:       proto.NetworkAccessAsk,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	// Speed up registrar debounce for test.
	app.registrar.debounce = 50 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	appDone := make(chan error, 1)
	go func() { appDone <- app.Run(ctx) }()

	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial unix: %v", err)
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	send := func(m any) ipc.Reply {
		b, _ := json.Marshal(m)
		_, _ = conn.Write(append(b, '\n'))
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				t.Fatalf("read line: %v", err)
			}
			var probe map[string]any
			_ = json.Unmarshal(line, &probe)
			if probe["cmd"] == "REPLY" {
				var rep ipc.Reply
				_ = json.Unmarshal(line, &rep)
				return rep
			}
		}
	}

	if rep := send(map[string]any{"id": "1", "cmd": "HELLO", "device_id": "dev-e2e"}); !rep.OK {
		t.Fatalf("HELLO failed: %#v", rep)
	}
	if rep := send(map[string]any{
		"id":            "2",
		"cmd":           "TOKEN",
		"access_token":  "tok-e2e",
		"expires_at_ms": time.Now().Add(time.Hour).UnixMilli(),
		"account_key":   "acct-e2e",
	}); !rep.OK {
		t.Fatalf("TOKEN failed: %#v", rep)
	}
	if rep := send(map[string]any{"id": "3", "cmd": "ATTACH_FOLDER", "chat": "chat-e2e", "path": workDir}); !rep.OK {
		t.Fatalf("ATTACH_FOLDER failed: %#v", rep)
	}
	if rep := send(map[string]any{"id": "4", "cmd": "SET_SESSIONS", "keys": []string{"chat-e2e"}}); !rep.OK {
		t.Fatalf("SET_SESSIONS failed: %#v", rep)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		regOK := registeredReq != nil
		trOK := toolResp != nil
		mu.Unlock()
		if regOK && trOK {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if registeredReq == nil || registeredReq.DeviceInfo.AppVersion != "1.8.0" {
		t.Fatalf("missing or bad RegisterDeviceRequest: %#v", registeredReq)
	}
	if toolResp == nil || toolResp.Response == nil {
		t.Fatalf("missing ListDir FunctionResponse")
	}
	outStr, _ := toolResp.Response.AsMap()["output"].(string)
	if outStr == "" {
		t.Fatalf("expected non-empty ListDir output, got %#v", toolResp.Response.AsMap())
	}

	if rep := send(map[string]any{"id": "5", "cmd": "BYE"}); !rep.OK {
		t.Fatalf("BYE failed: %#v", rep)
	}
	select {
	case err := <-appDone:
		if err != nil {
			t.Fatalf("App.Run exited with error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("App.Run did not exit on BYE")
	}
}

func TestEndToEndToolAttachmentsStream(t *testing.T) {
	stateDir := t.TempDir()
	workDir := t.TempDir()
	shotPath := filepath.Join(workDir, "shot.png")

	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{G: 200, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shotPath, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	// Local MCP Streamable HTTP server returning an ImageContent block.
	sdkSrv := mcp.NewServer(&mcp.Implementation{Name: "e2e-mcp", Version: "1.0"}, nil)
	type emptyArgs struct{}
	mcp.AddTool(sdkSrv, &mcp.Tool{
		Name:        "snap",
		Description: "Return PNG",
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ emptyArgs) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: "mcp-shot"},
				&mcp.ImageContent{Data: pngBuf.Bytes(), MIMEType: "image/png"},
			},
		}, nil, nil
	})
	mcpSrv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return sdkSrv
	}, nil))
	t.Cleanup(mcpSrv.Close)

	mcpCfgPath := filepath.Join(t.TempDir(), "mcp_config.json")
	mcpCfgRaw, _ := json.Marshal(map[string]any{
		"mcpServers": map[string]any{
			"demo": map[string]any{
				"serverUrl": mcpSrv.URL,
			},
		},
	})
	if err := os.WriteFile(mcpCfgPath, mcpCfgRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	// Mock Scotty upload endpoint returning deterministic blob IDs.
	var blobSeq atomic.Int32
	scottySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/upload/" {
			if r.Header.Get("Push-ID") != "feeds/mcudyrk2a4khkz" || r.Header.Get("X-Tenant-Id") != "bard-storage" {
				http.Error(w, "bad scotty headers", http.StatusBadRequest)
				return
			}
			_, _ = io.ReadAll(r.Body)
			w.Header().Set("X-Goog-Upload-Status", "final")
			_, _ = fmt.Fprintf(w, "e2e-blob-%d", blobSeq.Add(1))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(scottySrv.Close)

	var mu sync.Mutex
	var gotResponses []*proto.FunctionResponse

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case rpc.MethodRegister:
				frame, err := rpc.ReadFrame(r.Body)
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var req proto.RegisterDeviceRequest
				_ = proto.Unmarshal(frame, &req)
				rb, _ := proto.Marshal(&proto.RegisterDeviceResponse{FCMToken: req.FCMToken})
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				_ = rpc.WriteFrame(w, rb)
				w.Header().Set("Grpc-Status", "0")
			case rpc.MethodExecuteRemote:
				f1, err := rpc.ReadFrame(r.Body)
				if err != nil {
					return
				}
				var cReq proto.ExecuteRemoteToolsRequest
				_ = proto.Unmarshal(f1, &cReq)

				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)

				ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConnectAck: &proto.RemoteToolConnectResponse{Connected: true, SessionID: "s-att"},
				})
				_ = rpc.WriteFrame(w, ack)

				vfArgs, _ := proto.StructFromMap(map[string]any{"AbsolutePath": shotPath})
				mcpArgs, _ := proto.StructFromMap(map[string]any{"ServerName": "demo", "ToolName": "snap"})
				call, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConversationID: "chat-att",
					ToolCall: &proto.ClientFunctionCallArgs{
						FunctionCalls: []*proto.FunctionCall{
							{Name: "view_file", ID: "call-vf", Args: vfArgs},
							{Name: "execute_mcp", ID: "call-mcp", Args: mcpArgs},
						},
					},
				})
				_ = rpc.WriteFrame(w, call)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}

				f2, err := rpc.ReadFrame(r.Body)
				if err == nil {
					var resReq proto.ExecuteRemoteToolsRequest
					if proto.Unmarshal(f2, &resReq) == nil && resReq.ToolResult != nil {
						mu.Lock()
						gotResponses = append(gotResponses, resReq.ToolResult.FunctionResponses...)
						mu.Unlock()
					}
				}
				done, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					SessionComplete: &proto.RemoteToolSessionComplete{},
				})
				_ = rpc.WriteFrame(w, done)
				w.Header().Set("Grpc-Status", "0")
			}
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	t.Cleanup(func() { _ = h2cSrv.Close() })

	sockPath := filepath.Join(t.TempDir(), "conn.sock")
	app, err := NewApp(Options{
		SessionPipe:    sockPath,
		ServerOverride: ln.Addr().String(),
		Insecure:       true,
		StateDir:       stateDir,
		McpConfigPath:  mcpCfgPath,
		NetworkPolicy:  proto.NetworkAccessAsk,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	app.registrar.debounce = 50 * time.Millisecond
	app.attachments.SetUploadURLForTest(scottySrv.URL + "/upload/")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	appDone := make(chan error, 1)
	go func() { appDone <- app.Run(ctx) }()

	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial unix: %v", err)
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	send := func(m any) ipc.Reply {
		b, _ := json.Marshal(m)
		_, _ = conn.Write(append(b, '\n'))
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				t.Fatalf("read line: %v", err)
			}
			var probe map[string]any
			_ = json.Unmarshal(line, &probe)
			if probe["cmd"] == "REPLY" {
				var rep ipc.Reply
				_ = json.Unmarshal(line, &rep)
				return rep
			}
		}
	}

	if rep := send(map[string]any{"id": "1", "cmd": "HELLO", "device_id": "dev-att"}); !rep.OK {
		t.Fatalf("HELLO failed: %#v", rep)
	}
	if rep := send(map[string]any{
		"id":            "2",
		"cmd":           "TOKEN",
		"access_token":  "tok-att",
		"expires_at_ms": time.Now().Add(time.Hour).UnixMilli(),
		"account_key":   "acct-att",
	}); !rep.OK {
		t.Fatalf("TOKEN failed: %#v", rep)
	}
	if rep := send(map[string]any{"id": "3", "cmd": "ATTACH_FOLDER", "chat": "chat-att", "path": workDir}); !rep.OK {
		t.Fatalf("ATTACH_FOLDER failed: %#v", rep)
	}
	if rep := send(map[string]any{"id": "4", "cmd": "SET_SESSIONS", "keys": []string{"chat-att"}}); !rep.OK {
		t.Fatalf("SET_SESSIONS failed: %#v", rep)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(gotResponses)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(gotResponses) != 2 {
		t.Fatalf("expected 2 FunctionResponses, got %d", len(gotResponses))
	}
	for i, fr := range gotResponses {
		if len(fr.Attachments) != 1 {
			t.Fatalf("response[%d] (%s) expected 1 attachment, got %d (resp=%#v)", i, fr.Name, len(fr.Attachments), fr.Response.AsMap())
		}
		att := fr.Attachments[0]
		if att.Blob == nil || att.Blob.BlobID == "" ||
			att.Blob.FileType != proto.FileTypeImage ||
			att.Blob.MimeType != "image/png" ||
			att.Blob.FileSource != proto.FileSourceToolGenerated {
			t.Fatalf("response[%d] (%s) unexpected attachment: %#v", i, fr.Name, att)
		}
	}

	if rep := send(map[string]any{"id": "5", "cmd": "BYE"}); !rep.OK {
		t.Fatalf("BYE failed: %#v", rep)
	}
	select {
	case err := <-appDone:
		if err != nil {
			t.Fatalf("App.Run exited with error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("App.Run did not exit on BYE")
	}
}

func TestDeviceRegistrarTriggerImmediateAndCallback(t *testing.T) {
	var mu sync.Mutex
	var regCount int
	cbCh := make(chan string, 4)

	reg := NewDeviceRegistrar(RegistrarConfig{
		Debounce:      10 * time.Second,
		Heartbeat:     time.Hour,
		HasDeviceID:   func() bool { return true },
		HasValidToken: func() bool { return true },
		RegisterFn: func(context.Context) error {
			mu.Lock()
			regCount++
			mu.Unlock()
			return nil
		},
		OnRegistered: func(reason string) {
			cbCh <- reason
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reg.Run(ctx)

	reg.TriggerImmediate("capabilities_changed")
	// Subsequent normal Trigger must not overwrite pending capabilities_changed reason.
	reg.Trigger("folders_changed")

	select {
	case reason := <-cbCh:
		if reason != "capabilities_changed" {
			t.Fatalf("OnRegistered reason = %q, want capabilities_changed", reason)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("TriggerImmediate did not bypass 10s debounce")
	}

	mu.Lock()
	if regCount < 1 {
		mu.Unlock()
		t.Fatalf("expected regCount >= 1, got %d", regCount)
	}
	mu.Unlock()
}

func TestSandboxPolicyIPCImmediateRegisterAndReconnect(t *testing.T) {
	stateDir := t.TempDir()
	workDir := t.TempDir()
	sockPath := filepath.Join(t.TempDir(), "conn.sock")

	streamOpenedCh := make(chan struct{}, 8)
	regCh := make(chan *proto.RegisterDeviceRequest, 8)

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case rpc.MethodRegister:
				frame, err := rpc.ReadFrame(r.Body)
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var req proto.RegisterDeviceRequest
				_ = proto.Unmarshal(frame, &req)
				regCh <- &req

				rb, _ := proto.Marshal(&proto.RegisterDeviceResponse{FCMToken: req.FCMToken})
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				_ = rpc.WriteFrame(w, rb)
				w.Header().Set("Grpc-Status", "0")
			case rpc.MethodExecuteRemote:
				f1, err := rpc.ReadFrame(r.Body)
				if err != nil {
					return
				}
				var cReq proto.ExecuteRemoteToolsRequest
				_ = proto.Unmarshal(f1, &cReq)

				streamOpenedCh <- struct{}{}

				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConnectAck: &proto.RemoteToolConnectResponse{Connected: true, SessionID: "s-1"},
				})
				_ = rpc.WriteFrame(w, ack)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				// Hold stream open until client cancels (e.g. ReconnectAll).
				<-r.Context().Done()
			}
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	app, err := NewApp(Options{
		SessionPipe:         sockPath,
		ServerOverride:      ln.Addr().String(),
		Insecure:            true,
		StateDir:            stateDir,
		EnableRemoteCommand: true,
		NetworkPolicy:       proto.NetworkAccessAsk,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	// Intentionally keep a long debounce (5s) so only TriggerImmediate can pass within 1.5s,
	// after seeding initial registration quickly.
	app.registrar.debounce = 20 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	appDone := make(chan error, 1)
	go func() { appDone <- app.Run(ctx) }()

	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial unix: %v", err)
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	send := func(m any) ipc.Reply {
		b, _ := json.Marshal(m)
		_, _ = conn.Write(append(b, '\n'))
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				t.Fatalf("read line: %v", err)
			}
			var probe map[string]any
			_ = json.Unmarshal(line, &probe)
			if probe["cmd"] == "REPLY" {
				var rep ipc.Reply
				_ = json.Unmarshal(line, &rep)
				return rep
			}
		}
	}

	if rep := send(map[string]any{"id": "1", "cmd": "HELLO", "device_id": "dev-pol"}); !rep.OK {
		t.Fatalf("HELLO failed: %#v", rep)
	}
	if rep := send(map[string]any{
		"id":            "2",
		"cmd":           "TOKEN",
		"access_token":  "tok-pol",
		"expires_at_ms": time.Now().Add(time.Hour).UnixMilli(),
		"account_key":   "acct-pol",
	}); !rep.OK {
		t.Fatalf("TOKEN failed: %#v", rep)
	}
	if rep := send(map[string]any{"id": "3", "cmd": "ATTACH_FOLDER", "chat": "chat-pol", "path": workDir}); !rep.OK {
		t.Fatalf("ATTACH_FOLDER failed: %#v", rep)
	}
	if rep := send(map[string]any{"id": "4", "cmd": "SET_SESSIONS", "keys": []string{"chat-pol"}}); !rep.OK {
		t.Fatalf("SET_SESSIONS failed: %#v", rep)
	}

	// Wait for initial registration and initial stream open.
	select {
	case <-regCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial RegisterDevice")
	}
	select {
	case <-streamOpenedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial ExecuteRemoteTools stream")
	}

	// Drain any extra initial debounced registrations, then set a 10s debounce to prove
	// SET_SANDBOX_POLICY bypasses debounce immediately.
drainLoop:
	for {
		select {
		case <-regCh:
		case <-time.After(80 * time.Millisecond):
			break drainLoop
		}
	}
	app.registrar.debounce = 10 * time.Second

	// Send SET_SANDBOX_POLICY flipping all 5 fields.
	rep := send(map[string]any{
		"id":                   "5",
		"cmd":                  "SET_SANDBOX_POLICY",
		"command_sandbox":      false,
		"restrict_file_tools":  false,
		"browser_tools":        true,
		"browser_script_tools": true,
		"use_antigravity_mcp":  false,
	})
	if !rep.OK || rep.CommandSandbox == nil || *rep.CommandSandbox ||
		rep.RestrictFileTools == nil || *rep.RestrictFileTools ||
		rep.BrowserTools == nil || !*rep.BrowserTools ||
		rep.BrowserScriptTools == nil || !*rep.BrowserScriptTools ||
		rep.UseAntigravityMcp == nil || *rep.UseAntigravityMcp {
		t.Fatalf("unexpected SET_SANDBOX_POLICY reply: %#v", rep)
	}

	// Expect immediate RegisterDevice with CapabilityFullFSAccess (497).
	var gotFullFS bool
	select {
	case req := <-regCh:
		for _, c := range req.DesktopDeviceInfo.SupportedClientCapabilities {
			if c == proto.CapabilityFullFSAccess {
				gotFullFS = true
				break
			}
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("SET_SANDBOX_POLICY did not trigger immediate RegisterDevice")
	}
	if !gotFullFS {
		t.Fatalf("expected CapabilityFullFSAccess (%d) in RegisterDevice", proto.CapabilityFullFSAccess)
	}

	// Expect active ExecuteRemoteTools stream to reconnect after capabilities_changed.
	select {
	case <-streamOpenedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected ExecuteRemoteTools stream reconnect after capabilities_changed")
	}

	if rep := send(map[string]any{"id": "6", "cmd": "BYE"}); !rep.OK {
		t.Fatalf("BYE failed: %#v", rep)
	}
	select {
	case err := <-appDone:
		if err != nil {
			t.Fatalf("App.Run exited with error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("App.Run did not exit on BYE")
	}
}

func TestTokenSinkAccessTokenForAccount(t *testing.T) {
	ts := NewTokenSink(nil)
	exp := time.Now().Add(time.Hour).UnixMilli()
	ts.Set("tok-acct-1", exp, "acct-1")

	ctx := context.Background()
	tok, err := ts.AccessTokenForAccount(ctx, "acct-1")
	if err != nil || tok != "tok-acct-1" {
		t.Fatalf("AccessTokenForAccount(acct-1) = (%q, %v)", tok, err)
	}

	// Mismatched account must fail immediately with ErrAccountSignedOut instead of leaking another account's token.
	if _, err := ts.AccessTokenForAccount(ctx, "acct-2"); !errors.Is(err, tools.ErrAccountSignedOut) {
		t.Fatalf("expected ErrAccountSignedOut for acct-2, got %v", err)
	}

	// MarkInvalid preserves accountKey and waits for a refreshed token for the same account.
	ts.MarkInvalid()
	go func() {
		time.Sleep(25 * time.Millisecond)
		ts.Set("tok-acct-1-fresh", time.Now().Add(time.Hour).UnixMilli(), "acct-1")
	}()
	waitCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	fresh, err := ts.AccessTokenForAccount(waitCtx, "acct-1")
	if err != nil || fresh != "tok-acct-1-fresh" {
		t.Fatalf("AccessTokenForAccount after MarkInvalid = (%q, %v)", fresh, err)
	}

	// Sign-out unblocks / returns ErrAccountSignedOut.
	ts.Set("", 0, "")
	if _, err := ts.AccessTokenForAccount(ctx, "acct-1"); !errors.Is(err, tools.ErrAccountSignedOut) {
		t.Fatalf("expected ErrAccountSignedOut after sign-out, got %v", err)
	}
}

func TestSessionManagerAbortAccountAndWait(t *testing.T) {
	var opened atomic.Int32
	acct1Cancelled := make(chan struct{})
	acct2Alive := make(chan struct{}, 1)

	sm := NewSessionManager(SessionManagerConfig{
		DeviceID: func() string { return "dev-1" },
		AuthState: func() (string, uint64, bool) {
			return "acct-1", 1, true
		},
		Opener: func(ctx context.Context) (*rpc.Stream[*proto.ExecuteRemoteToolsRequest, proto.ExecuteRemoteToolsResponse, *proto.ExecuteRemoteToolsResponse], error) {
			opened.Add(1)
			<-ctx.Done()
			close(acct1Cancelled)
			return nil, ctx.Err()
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Seed an active acct-1 session via Reconcile and an acct-2 session directly in active map.
	sm.SetDesired(ctx, []string{"chat-1"})
	deadline := time.Now().Add(2 * time.Second)
	for opened.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if opened.Load() == 0 {
		t.Fatal("expected acct-1 session stream to start")
	}

	acct2Ctx, acct2Cancel := context.WithCancel(ctx)
	defer acct2Cancel()
	sm.mu.Lock()
	sm.active["chat-2"] = &managedSession{
		key:     "chat-2",
		acctKey: "acct-2",
		acctSeq: 2,
		cancel:  acct2Cancel,
		done:    make(chan struct{}),
	}
	sm.mu.Unlock()
	go func() {
		<-acct2Ctx.Done()
		acct2Alive <- struct{}{}
	}()

	sm.AbortAccountAndWait("acct-1")

	select {
	case <-acct1Cancelled:
	case <-time.After(time.Second):
		t.Fatal("expected acct-1 session to be cancelled and awaited")
	}

	sm.mu.Lock()
	_, hasAcct1 := sm.active["chat-1"]
	_, hasAcct2 := sm.active["chat-2"]
	sm.mu.Unlock()
	if hasAcct1 {
		t.Fatalf("expected chat-1 removed from active sessions")
	}
	if !hasAcct2 {
		t.Fatalf("expected acct-2 session chat-2 to remain active")
	}
	select {
	case <-acct2Alive:
		t.Fatal("expected acct-2 session not to be cancelled")
	default:
	}

	// Clean up synthetic acct-2 entry.
	acct2Cancel()
}

func TestBuildCapabilitiesOmitsCUACapabilities(t *testing.T) {
	forbidden := map[int32]bool{
		490: true, // CAPABILITY_CLIENT_CUA_APPLESCRIPT_TOOL
		492: true, // CAPABILITY_CLIENT_CUA_VISUAL_TOOLS
		521: true, // CAPABILITY_CLIENT_CUA_FIND_APP_TOOL
		548: true, // CAPABILITY_CLIENT_CUA_POINTER_PRIMITIVES
		557: true, // CAPABILITY_CLIENT_CUA_SCRIPT_TOOL
		562: true, // CAPABILITY_CLIENT_CUA_BATCH_EXECUTION
		631: true, // CAPABILITY_CLIENT_CUA_PROACTIVE_TAKE_CONTROL
		633: true, // CAPABILITY_BROWSER_ACTUATION_CHANGE_PASSWORD
		634: true, // CAPABILITY_JANUS_EXPLICIT_PERSONAL_DATA_STORE_CONNECTIONS
		635: true, // CAPABILITY_JANUS_IN_APP_BROWSER_CONFIRMATION
		636: true, // CAPABILITY_MUTATING_OP_UPLOAD_LOCAL_FILE
	}
	caps := BuildCapabilities(proto.NetworkAccessNever, true, true, true, true, true, true)
	for _, c := range caps {
		if forbidden[c] {
			t.Fatalf("BuildCapabilities unexpectedly advertised capability %d", c)
		}
	}
}

func TestApp1287CuaAndLocalFSFlagCompatibility(t *testing.T) {
	stateDir := t.TempDir()
	workDir := t.TempDir()
	sockPath := filepath.Join(t.TempDir(), "conn-1287.sock")

	regCh := make(chan *proto.RegisterDeviceRequest, 4)
	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != rpc.MethodRegister {
				http.NotFound(w, r)
				return
			}
			frame, err := rpc.ReadFrame(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var req proto.RegisterDeviceRequest
			_ = proto.Unmarshal(frame, &req)
			regCh <- &req
			rb, _ := proto.Marshal(&proto.RegisterDeviceResponse{FCMToken: req.FCMToken})
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			w.WriteHeader(http.StatusOK)
			_ = rpc.WriteFrame(w, rb)
			w.Header().Set("Grpc-Status", "0")
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	app, err := NewApp(Options{
		SessionPipe:    sockPath,
		ServerOverride: ln.Addr().String(),
		Insecure:       true,
		StateDir:       stateDir,
		NetworkPolicy:  proto.NetworkAccessAsk,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	app.registrar.debounce = 25 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	appDone := make(chan error, 1)
	go func() { appDone <- app.Run(ctx) }()

	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial unix: %v", err)
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	send := func(m any) ipc.Reply {
		b, _ := json.Marshal(m)
		_, _ = conn.Write(append(b, '\n'))
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				t.Fatalf("read line: %v", err)
			}
			var probe map[string]any
			_ = json.Unmarshal(line, &probe)
			if probe["cmd"] == "REPLY" {
				var rep ipc.Reply
				_ = json.Unmarshal(line, &rep)
				return rep
			}
		}
	}

	if rep := send(map[string]any{"id": "1", "cmd": "HELLO", "device_id": "dev-1287", "local_file_system_flag": false, "computer_use_flag": true}); !rep.OK {
		t.Fatalf("HELLO failed: %#v", rep)
	}
	if rep := send(map[string]any{"id": "2", "cmd": "TOKEN", "access_token": "tok-1287", "expires_at_ms": time.Now().Add(time.Hour).UnixMilli(), "account_key": "acct-1287"}); !rep.OK {
		t.Fatalf("TOKEN failed: %#v", rep)
	}

	// Verify RegisterDevice never advertises desktop CUA capabilities even when computer_use_flag=true,
	// and omits local-FS capabilities (379, 451, 491, 524) while local_file_system_flag=false.
	select {
	case req := <-regCh:
		for _, c := range req.DesktopDeviceInfo.SupportedClientCapabilities {
			switch c {
			case 490, 492, 521, 548, 557, 562, 631:
				t.Fatalf("RegisterDevice advertised CUA capability %d on Linux", c)
			case proto.CapabilityCoreA, proto.CapabilityCoreB, proto.CapabilityCoreE, proto.CapabilityCoreG:
				t.Fatalf("RegisterDevice advertised local-FS capability %d while local_file_system_flag=false", c)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for RegisterDevice")
	}

	// LIST_FOLDERS returns computer_use_enabled=false while LFS flag is false.
	if rep := send(map[string]any{"id": "3", "cmd": "LIST_FOLDERS", "chat": ""}); !rep.OK || rep.ComputerUseEnabled == nil || *rep.ComputerUseEnabled {
		t.Fatalf("LIST_FOLDERS expected computer_use_enabled=false, got %#v", rep)
	}
	if rep := send(map[string]any{"id": "4", "cmd": "MOUNT_FOLDER", "path": workDir}); rep.OK || rep.Status != tools.StatusFailedAccessDenied {
		t.Fatalf("MOUNT_FOLDER should be refused while local_file_system_flag=false, got %#v", rep)
	}
	if rep := send(map[string]any{"id": "5", "cmd": "SET_LOCAL_FILE_SYSTEM_FLAG", "local_file_system_flag": true}); !rep.OK {
		t.Fatalf("SET_LOCAL_FILE_SYSTEM_FLAG failed: %#v", rep)
	}
	// Re-enabling local_file_system_flag immediately re-registers local-FS capabilities.
	select {
	case req := <-regCh:
		seen := map[int32]bool{}
		for _, c := range req.DesktopDeviceInfo.SupportedClientCapabilities {
			seen[c] = true
		}
		for _, want := range []int32{proto.CapabilityCoreA, proto.CapabilityCoreB, proto.CapabilityCoreE, proto.CapabilityCoreG} {
			if !seen[want] {
				t.Fatalf("expected capability %d after local_file_system_flag=true, got %v", want, req.DesktopDeviceInfo.SupportedClientCapabilities)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for re-registration after local_file_system_flag=true")
	}
	if rep := send(map[string]any{"id": "6", "cmd": "MOUNT_FOLDER", "path": workDir}); !rep.OK || rep.Status != tools.StatusNewlyConnected {
		t.Fatalf("MOUNT_FOLDER should succeed after local_file_system_flag=true, got %#v", rep)
	}

	// SET_COMPUTER_USE_ENABLED rejects PII account keys and enable=true, allows enable=false.
	if rep := send(map[string]any{"id": "7", "cmd": "SET_COMPUTER_USE_ENABLED", "account_key": "user@example.com", "computer_use_enabled": false}); rep.OK || rep.Status != tools.StatusFailedAccessDenied {
		t.Fatalf("expected FAILED_ACCESS_DENIED for invalid account_key, got %#v", rep)
	}
	if rep := send(map[string]any{"id": "8", "cmd": "SET_COMPUTER_USE_ENABLED", "account_key": "acct-1287", "computer_use_enabled": false}); !rep.OK || rep.Status != tools.StatusUpdated || rep.ComputerUseEnabled == nil || *rep.ComputerUseEnabled {
		t.Fatalf("unexpected disable reply: %#v", rep)
	}
	if rep := send(map[string]any{"id": "9", "cmd": "SET_COMPUTER_USE_ENABLED", "account_key": "acct-1287", "computer_use_enabled": true}); rep.OK || rep.Status != "FAILED_UNSUPPORTED" || rep.ComputerUseEnabled == nil || *rep.ComputerUseEnabled {
		t.Fatalf("unexpected enable reply: %#v", rep)
	}
	if rep := send(map[string]any{"id": "10", "cmd": "CUA_STATUS"}); !rep.OK || rep.Status != "DISABLED" || rep.Active == nil || *rep.Active || rep.ComputerUseEnabled == nil || *rep.ComputerUseEnabled {
		t.Fatalf("unexpected CUA_STATUS reply: %#v", rep)
	}
	if rep := send(map[string]any{"id": "11", "cmd": "CUA_STOP"}); !rep.OK || rep.Status != "STOPPED" || rep.Active == nil || *rep.Active || rep.ComputerUseEnabled == nil || *rep.ComputerUseEnabled {
		t.Fatalf("unexpected CUA_STOP reply: %#v", rep)
	}

	if rep := send(map[string]any{"id": "12", "cmd": "BYE"}); !rep.OK {
		t.Fatalf("BYE failed: %#v", rep)
	}
	select {
	case err := <-appDone:
		if err != nil {
			t.Fatalf("App.Run error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("App.Run did not exit on BYE")
	}
}

func TestPunctualWakeupSetSessionsReopensCompletedSession(t *testing.T) {
	var opened atomic.Int32
	openedCh := make(chan int32, 4)

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != rpc.MethodExecuteRemote {
				http.NotFound(w, r)
				return
			}
			_, err := rpc.ReadFrame(r.Body)
			if err != nil {
				return
			}
			n := opened.Add(1)
			openedCh <- n

			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			w.WriteHeader(http.StatusOK)
			ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConnectAck: &proto.RemoteToolConnectResponse{Connected: true, SessionID: fmt.Sprintf("s-%d", n)},
			})
			_ = rpc.WriteFrame(w, ack)
			done, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				SessionComplete: &proto.RemoteToolSessionComplete{},
			})
			_ = rpc.WriteFrame(w, done)
			w.Header().Set("Grpc-Status", "0")
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	client, err := rpc.NewClient(rpc.ClientConfig{Endpoint: ln.Addr().String(), Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	sm := NewSessionManager(SessionManagerConfig{
		Opener:      client.ExecuteRemoteTools,
		DeviceID:    func() string { return "dev-wakeup" },
		AuthState:   func() (string, uint64, bool) { return "acct-wakeup", 1, true },
		RemoveGrace: -1,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Initial wakeup via SET_SESSIONS opens stream #1 and completes.
	sm.SetDesired(ctx, []string{"wake-key-1"})
	select {
	case n := <-openedCh:
		if n != 1 {
			t.Fatalf("first stream n=%d, want 1", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial wakeup stream")
	}
	sm.Wait()

	// Re-publishing the same wakeup key (sameSet) clears failure latch and opens stream #2.
	sm.SetDesired(ctx, []string{"wake-key-1"})
	select {
	case n := <-openedCh:
		if n != 2 {
			t.Fatalf("second stream n=%d, want 2", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for re-published wakeup stream")
	}
	sm.Wait()

	// Clearing desired keys leaves no active sessions.
	sm.SetDesired(ctx, nil)
	sm.Wait()
	sm.mu.Lock()
	activeCount := len(sm.active)
	sm.mu.Unlock()
	if activeCount != 0 {
		t.Fatalf("expected 0 active sessions after clearing desired set, got %d", activeCount)
	}
}
