package connector

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-gemini/internal/cua"
	"agy-gemini/internal/proto"
	"agy-gemini/internal/tools"
)

type sseFrame struct {
	Event string
	Data  map[string]any
}

type sseClient struct {
	resp   *http.Response
	events chan sseFrame
	cancel context.CancelFunc
}

func startSSEClient(t *testing.T, baseURL, token string) *sseClient {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/v1/events", nil)
	if err != nil {
		cancel()
		t.Fatalf("new sse req: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "text/event-stream")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("sse connect: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		cancel()
		resp.Body.Close()
		t.Fatalf("sse status = %d, want 200", resp.StatusCode)
	}

	sc := &sseClient{
		resp:   resp,
		events: make(chan sseFrame, 256),
		cancel: cancel,
	}

	go func() {
		defer close(sc.events)
		reader := bufio.NewScanner(resp.Body)
		reader.Buffer(make([]byte, 64*1024), 4*1024*1024)
		var evName string
		var dataLines []string
		for reader.Scan() {
			line := reader.Text()
			if line == "" {
				if len(dataLines) > 0 {
					raw := strings.Join(dataLines, "\n")
					var m map[string]any
					_ = json.Unmarshal([]byte(raw), &m)
					if evName == "" {
						evName = "message"
					}
					sc.events <- sseFrame{Event: evName, Data: m}
					evName = ""
					dataLines = nil
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue
			}
			if strings.HasPrefix(line, "event:") {
				evName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				val := strings.TrimPrefix(line, "data:")
				val = strings.TrimPrefix(val, " ")
				dataLines = append(dataLines, val)
			}
		}
	}()

	return sc
}

func (c *sseClient) Close() {
	c.cancel()
	if c.resp != nil && c.resp.Body != nil {
		_ = c.resp.Body.Close()
	}
}

func (c *sseClient) WaitEvent(t *testing.T, name string, match func(map[string]any) bool, timeout time.Duration) sseFrame {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev, ok := <-c.events:
			if !ok {
				t.Fatalf("SSE stream closed while waiting for event %q", name)
			}
			if ev.Event == name && (match == nil || match(ev.Data)) {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for SSE event %q", name)
		}
	}
}

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	userHome := filepath.Join(root, "home")
	workDir := filepath.Join(userHome, "project")
	agentHome := filepath.Join(root, "agent_home")
	wsDir := filepath.Join(root, "workspace")
	skillsDir := filepath.Join(root, "skills")
	for _, d := range []string{userHome, workDir, agentHome, wsDir, skillsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	srv, err := New(Config{
		ListenAddr:   "127.0.0.1:0",
		DeviceID:     "11111111-2222-5333-8444-555555555555",
		DeviceName:   "Linux-Test-Host",
		MockCloud:    true,
		FoldersFile:  filepath.Join(root, "connected_folders.json"),
		MCPConfig:    filepath.Join(root, "mcp_config.json"),
		SkillsDir:    skillsDir,
		AgentHome:    agentHome,
		WorkspaceDir: wsDir,
		UserHome:     userHome,
		Sandbox:      &tools.SandboxRunner{DisableBwrap: true},
		CUABackend:   cua.NewFakeBackend(),
	})
	if err != nil {
		t.Fatalf("connector.New: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("connector.Start: %v", err)
	}
	t.Cleanup(func() {
		_ = srv.Close()
	})
	return srv, workDir
}

func doJSON(t *testing.T, method, urlStr, token string, body any) (*http.Response, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, urlStr, rdr)
	if err != nil {
		t.Fatalf("new req: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, urlStr, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp, out
}

func TestReadinessAuthStatusAndTools(t *testing.T) {
	srv, _ := newTestServer(t)

	// 1. Readiness handshake payload
	ready := srv.Ready()
	if ready.Type != "ready" || !strings.HasPrefix(ready.URL, "http://127.0.0.1:") || len(ready.Token) != 64 || !ready.MockCloud || ready.DeviceID != "11111111-2222-5333-8444-555555555555" {
		t.Fatalf("unexpected ready payload: %+v", ready)
	}

	// Verify RegisterDevice fired on startup
	devs := srv.MockCloudServer().RegisteredDevices()
	if len(devs) != 1 || devs[0].DesktopDeviceInfo == nil || devs[0].DesktopDeviceInfo.DeviceID != ready.DeviceID || !devs[0].DesktopDeviceInfo.EnableRemoteCommand {
		t.Fatalf("expected startup RegisterDevice on mock cloud, got %+v", devs)
	}
	if len(devs[0].DesktopDeviceInfo.ToolDeclarations) < 55 {
		t.Fatalf("expected >=55 tool declarations in RegisterDevice, got %d", len(devs[0].DesktopDeviceInfo.ToolDeclarations))
	}
	// Regression check: ToolDeclarations must serialize OpenAPI GenAISchema (.learning.genai.beyond.Schema) in field 3
	var runCmdDecl *proto.ToolDeclaration
	for _, td := range devs[0].DesktopDeviceInfo.ToolDeclarations {
		if td.Name == "run_command" {
			runCmdDecl = td
			break
		}
	}
	if runCmdDecl == nil || runCmdDecl.Parameters == nil {
		t.Fatalf("expected run_command ToolDeclaration with GenAISchema Parameters")
	}
	if runCmdDecl.Parameters.Type != proto.GenAISchemaTypeObject ||
		runCmdDecl.Parameters.Properties["CommandLine"] == nil ||
		runCmdDecl.Parameters.Properties["CommandLine"].Type != proto.GenAISchemaTypeString ||
		runCmdDecl.Parameters.Properties["WaitMsBeforeAsync"] == nil ||
		runCmdDecl.Parameters.Properties["WaitMsBeforeAsync"].Type != proto.GenAISchemaTypeInteger ||
		runCmdDecl.Parameters.Properties["RequiresNetworkAccess"] == nil ||
		runCmdDecl.Parameters.Properties["RequiresNetworkAccess"].Type != proto.GenAISchemaTypeBoolean {
		t.Fatalf("unexpected run_command GenAISchema: %+v", runCmdDecl.Parameters)
	}
	tdRaw, err := proto.Marshal(runCmdDecl)
	if err != nil {
		t.Fatalf("marshal run_command ToolDeclaration: %v", err)
	}
	var gotParamsBytes []byte
	tdDec := proto.NewDecoder(tdRaw)
	for tdDec.More() {
		fn, wt, err := tdDec.NextTag()
		if err != nil {
			t.Fatalf("ToolDeclaration NextTag: %v", err)
		}
		if fn == 3 {
			if wt != proto.WireBytes {
				t.Fatalf("ToolDeclaration field 3 wire type = %v, want WireBytes", wt)
			}
			gotParamsBytes, err = tdDec.ReadBytes()
			if err != nil {
				t.Fatalf("ToolDeclaration ReadBytes(3): %v", err)
			}
		} else if _, err := tdDec.Skip(fn, wt); err != nil {
			t.Fatalf("ToolDeclaration Skip(%d): %v", fn, err)
		}
	}
	if len(gotParamsBytes) == 0 {
		t.Fatalf("missing field 3 bytes on run_command ToolDeclaration")
	}
	pDec := proto.NewDecoder(gotParamsBytes)
	if fn, wt, err := pDec.NextTag(); err != nil || fn != 1 || wt != proto.WireVarint {
		t.Fatalf("GenAISchema field 1 tag = (%d, %v, %v), want (1, WireVarint, nil)", fn, wt, err)
	}
	if typ, err := pDec.ReadInt32(); err != nil || typ != proto.GenAISchemaTypeObject {
		t.Fatalf("GenAISchema field 1 value = (%d, %v), want (%d, nil)", typ, err, proto.GenAISchemaTypeObject)
	}

	// 2. Auth rejection (missing & wrong token on REST and SSE)
	resp, body := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/status", "", nil)
	if resp.StatusCode != http.StatusUnauthorized || body["error"] != "unauthorized" || body["ok"] != false {
		t.Fatalf("expected 401 unauthorized, got %d %+v", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodGet, srv.URL()+"/api/v1/events", "wrong-token", nil)
	if resp.StatusCode != http.StatusUnauthorized || body["error"] != "unauthorized" {
		t.Fatalf("expected 401 on SSE, got %d %+v", resp.StatusCode, body)
	}

	// 3. GET /api/v1/status
	resp, status := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/status", srv.Token(), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status HTTP %d: %+v", resp.StatusCode, status)
	}
	if status["connected"] != true || status["mockCloud"] != true || status["deviceId"] != ready.DeviceID || status["accountEmail"] != "offline@mock.local" {
		t.Fatalf("unexpected status body: %+v", status)
	}
	toolCount := int(status["toolCount"].(float64))
	if toolCount != 61 {
		t.Fatalf("expected 61 registered tools (19 core + 2 mcp + 13 browser + 24 cua + 3 workspace), got %d", toolCount)
	}

	// 4. GET /api/v1/tools matches toolCount and includes all 5 tool families
	resp, toolsBody := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/tools", srv.Token(), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/tools status %d", resp.StatusCode)
	}
	toolList, _ := toolsBody["tools"].([]any)
	if len(toolList) != toolCount {
		t.Fatalf("tools len=%d != status.toolCount=%d", len(toolList), toolCount)
	}
	seenTools := map[string]bool{}
	for _, raw := range toolList {
		m := raw.(map[string]any)
		seenTools[m["name"].(string)] = true
	}
	for _, required := range []string{
		"list_dir", "write_to_file", "run_command", "read_file", "manage_task", "schedule",
		"list_skills", "list_mcp", "execute_mcp",
		"browser_list_pages", "browser_evaluate_script",
		"click", "take_screenshot", "run_script",
		"download_from_drive", "upload_to_drive",
	} {
		if !seenTools[required] {
			t.Errorf("missing expected tool %q in GET /api/v1/tools", required)
		}
	}
}

func TestFoldersCRUDAndSSE(t *testing.T) {
	srv, workDir := newTestServer(t)
	sse := startSSEClient(t, srv.URL(), srv.Token())
	defer sse.Close()

	// Initial status_changed frame on SSE connect
	sse.WaitEvent(t, "status_changed", nil, 3*time.Second)

	const convID = "c_folder_test_01"

	// Prohibited path (/etc) rejected cleanly with FAILED_ACCESS_DENIED
	resp, denied := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/folders/mount", srv.Token(), map[string]any{
		"chat": convID,
		"path": "/etc",
	})
	if resp.StatusCode != http.StatusOK || denied["ok"] != false || denied["status"] != "FAILED_ACCESS_DENIED" {
		t.Fatalf("expected FAILED_ACCESS_DENIED for /etc, got %d %+v", resp.StatusCode, denied)
	}

	// Mount valid folder
	resp, mounted := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/folders/mount", srv.Token(), map[string]any{
		"chat": convID,
		"path": workDir,
	})
	if resp.StatusCode != http.StatusOK || mounted["ok"] != true || mounted["status"] != "NEWLY_CONNECTED" {
		t.Fatalf("mount failed: %d %+v", resp.StatusCode, mounted)
	}
	ev := sse.WaitEvent(t, "folders_changed", func(m map[string]any) bool { return m["chat"] == convID }, 3*time.Second)
	if ev.Data["chat"] != convID {
		t.Fatalf("unexpected folders_changed payload: %+v", ev.Data)
	}

	// Duplicate mount returns ALREADY_CONNECTED
	_, dup := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/folders/mount", srv.Token(), map[string]any{
		"chat": convID,
		"path": workDir,
	})
	if dup["ok"] != true || dup["status"] != "ALREADY_CONNECTED" {
		t.Fatalf("expected ALREADY_CONNECTED, got %+v", dup)
	}

	// GET /api/v1/folders?chat=...
	_, listBody := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/folders?chat="+convID, srv.Token(), nil)
	mountedArr := listBody["mounted"].([]any)
	attachedArr := listBody["attached"].([]any)
	if len(mountedArr) != 1 || len(attachedArr) != 1 {
		t.Fatalf("unexpected list folders: %+v", listBody)
	}

	// Detach from conversation without unmounting globally
	_, det := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/folders/attach", srv.Token(), map[string]any{
		"chat":     convID,
		"path":     workDir,
		"attached": false,
	})
	if det["ok"] != true || det["status"] != "DETACHED" {
		t.Fatalf("detach failed: %+v", det)
	}
	_, listAfterDetach := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/folders?chat="+convID, srv.Token(), nil)
	if len(listAfterDetach["mounted"].([]any)) != 1 || len(listAfterDetach["attached"].([]any)) != 0 {
		t.Fatalf("expected mounted=1 attached=0 after detach, got %+v", listAfterDetach)
	}

	// Re-attach
	_, reatt := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/folders/attach", srv.Token(), map[string]any{
		"chat":     convID,
		"path":     workDir,
		"attached": true,
	})
	if reatt["ok"] != true || reatt["status"] != "NEWLY_CONNECTED" {
		t.Fatalf("re-attach failed: %+v", reatt)
	}

	// Settings toggle
	_, setResp := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/folders/settings", srv.Token(), map[string]any{
		"allowFolderSearch": true,
	})
	if setResp["ok"] != true || setResp["allowFolderSearch"] != true {
		t.Fatalf("settings toggle failed: %+v", setResp)
	}
	sse.WaitEvent(t, "status_changed", func(m map[string]any) bool { return m["allowFolderSearch"] == true }, 3*time.Second)

	// Unmount globally
	_, unm := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/folders/unmount", srv.Token(), map[string]any{
		"path": workDir,
	})
	if unm["ok"] != true || unm["status"] != "UNMOUNTED" {
		t.Fatalf("unmount failed: %+v", unm)
	}
	_, listAfterUnmount := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/folders?chat="+convID, srv.Token(), nil)
	if len(listAfterUnmount["mounted"].([]any)) != 0 || len(listAfterUnmount["attached"].([]any)) != 0 {
		t.Fatalf("expected empty folders after unmount, got %+v", listAfterUnmount)
	}
}

func TestTurnLifecycleExecuteRemoteToolsAndApprovalGate(t *testing.T) {
	srv, workDir := newTestServer(t)
	sse := startSSEClient(t, srv.URL(), srv.Token())
	defer sse.Close()
	sse.WaitEvent(t, "status_changed", nil, 3*time.Second)

	const convID = "c_remote_tools_01"

	// Mount workDir so file tools & run_command Cwd are authorized.
	_, mres := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/folders/mount", srv.Token(), map[string]any{
		"chat": convID,
		"path": workDir,
	})
	if mres["ok"] != true {
		t.Fatalf("mount failed: %+v", mres)
	}

	// Trigger turn lifecycle start -> opens ExecuteRemoteTools bidi stream
	resp, lc := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/turns/lifecycle", srv.Token(), map[string]any{
		"conversationId": convID,
		"phase":          "start",
		"clientTools":    true,
		"deviceId":       srv.DeviceID(),
	})
	if resp.StatusCode != http.StatusOK || lc["ok"] != true {
		t.Fatalf("turns/lifecycle start failed: %d %+v", resp.StatusCode, lc)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.MockCloudServer().WaitForRemoteToolSession(ctx, convID); err != nil {
		t.Fatalf("WaitForRemoteToolSession: %v", err)
	}

	// 1. write_to_file over ExecuteRemoteTools
	targetFile := filepath.Join(workDir, "hello.txt")
	wArgs, _ := proto.StructFromMap(map[string]any{
		"TargetFile": targetFile,
		"Content":    "hello from connector\n",
		"Overwrite":  true,
	})
	wRes, err := srv.MockCloudServer().DispatchRemoteToolCall(ctx, convID, &proto.FunctionCall{
		Name: "write_to_file",
		ID:   "call-write-1",
		Args: wArgs,
	})
	if err != nil {
		t.Fatalf("Dispatch write_to_file: %v", err)
	}
	if wRes.ToolResult == nil || len(wRes.ToolResult.FunctionResponses) != 1 || wRes.ToolResult.FunctionResponses[0].ID != "call-write-1" {
		t.Fatalf("unexpected write_to_file result: %+v", wRes)
	}
	gotBytes, err := os.ReadFile(targetFile)
	if err != nil || string(gotBytes) != "hello from connector\n" {
		t.Fatalf("written file mismatch: (%q, %v)", string(gotBytes), err)
	}
	sse.WaitEvent(t, "tool_result", func(m map[string]any) bool {
		return m["toolCallId"] == "call-write-1" && m["ok"] == true
	}, 3*time.Second)

	// 2. list_dir over ExecuteRemoteTools
	lArgs, _ := proto.StructFromMap(map[string]any{"DirectoryPath": workDir})
	lRes, err := srv.MockCloudServer().DispatchRemoteToolCall(ctx, convID, &proto.FunctionCall{
		Name: "list_dir",
		ID:   "call-list-1",
		Args: lArgs,
	})
	if err != nil {
		t.Fatalf("Dispatch list_dir: %v", err)
	}
	if lRes.ToolResult == nil || len(lRes.ToolResult.FunctionResponses) != 1 {
		t.Fatalf("unexpected list_dir result: %+v", lRes)
	}
	listMap := lRes.ToolResult.FunctionResponses[0].Response.AsMap()
	if listMap["count"].(float64) < 1 {
		t.Fatalf("expected >=1 entry in list_dir, got %+v", listMap)
	}

	// 3. run_command (no network -> runs directly without approval)
	cArgs, _ := proto.StructFromMap(map[string]any{
		"CommandLine":       "cat hello.txt",
		"Cwd":               workDir,
		"WaitMsBeforeAsync": 5000,
	})
	cRes, err := srv.MockCloudServer().DispatchRemoteToolCall(ctx, convID, &proto.FunctionCall{
		Name: "run_command",
		ID:   "call-cmd-1",
		Args: cArgs,
	})
	if err != nil {
		t.Fatalf("Dispatch run_command: %v", err)
	}
	cmdOut := cRes.ToolResult.FunctionResponses[0].Response.AsMap()
	if !strings.Contains(cmdOut["stdout"].(string), "hello from connector") {
		t.Fatalf("unexpected run_command stdout: %+v", cmdOut)
	}

	// 4. Approval gate: run_command with RequiresNetworkAccess=true blocks until POST /api/v1/approvals/:id
	netArgs, _ := proto.StructFromMap(map[string]any{
		"CommandLine":           "echo approved-net-cmd",
		"Cwd":                   workDir,
		"WaitMsBeforeAsync":     5000,
		"RequiresNetworkAccess": true,
		"intent":                "Verify network approval gate",
	})
	netResultCh := make(chan *proto.ExecuteRemoteToolsRequest, 1)
	netErrCh := make(chan error, 1)
	go func() {
		r, derr := srv.MockCloudServer().DispatchRemoteToolCall(ctx, convID, &proto.FunctionCall{
			Name: "run_command",
			ID:   "call-net-1",
			Args: netArgs,
		})
		if derr != nil {
			netErrCh <- derr
			return
		}
		netResultCh <- r
	}()

	// Wait for SSE approval_required
	aprEv := sse.WaitEvent(t, "approval_required", func(m map[string]any) bool {
		ap, ok := m["approval"].(map[string]any)
		return ok && ap["toolCallId"] == "call-net-1"
	}, 5*time.Second)
	aprObj := aprEv.Data["approval"].(map[string]any)
	aprID := aprObj["id"].(string)
	if aprObj["requiresNetwork"] != true || aprObj["intent"] != "Verify network approval gate" {
		t.Fatalf("unexpected approval item: %+v", aprObj)
	}

	// Verify GET /api/v1/approvals lists it
	_, aprListBody := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/approvals", srv.Token(), nil)
	if len(aprListBody["approvals"].([]any)) != 1 {
		t.Fatalf("expected 1 pending approval, got %+v", aprListBody)
	}

	// Approve via POST /api/v1/approvals/:id
	resp, aprRes := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/approvals/"+aprID, srv.Token(), map[string]any{
		"approved": true,
	})
	if resp.StatusCode != http.StatusOK || aprRes["ok"] != true || aprRes["approved"] != true {
		t.Fatalf("resolve approval failed: %d %+v", resp.StatusCode, aprRes)
	}
	sse.WaitEvent(t, "approval_resolved", func(m map[string]any) bool {
		return m["id"] == aprID && m["approved"] == true
	}, 3*time.Second)

	select {
	case derr := <-netErrCh:
		t.Fatalf("approved run_command failed: %v", derr)
	case r := <-netResultCh:
		if r.ToolResult == nil || len(r.ToolResult.FunctionResponses) != 1 {
			t.Fatalf("expected ToolResult after approval, got %+v", r)
		}
		stdout := r.ToolResult.FunctionResponses[0].Response.AsMap()["stdout"].(string)
		if !strings.Contains(stdout, "approved-net-cmd") {
			t.Fatalf("unexpected approved command stdout: %q", stdout)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for approved run_command result")
	}

	// Complete turn lifecycle cleanly
	_, lcDone := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/turns/lifecycle", srv.Token(), map[string]any{
		"conversationId": convID,
		"phase":          "complete",
		"clientTools":    true,
		"deviceId":       srv.DeviceID(),
	})
	if lcDone["ok"] != true {
		t.Fatalf("turns/lifecycle complete failed: %+v", lcDone)
	}
}

func TestTasksProcessQueryInlineToolsAndActions(t *testing.T) {
	srv, workDir := newTestServer(t)
	sse := startSSEClient(t, srv.URL(), srv.Token())
	defer sse.Close()
	sse.WaitEvent(t, "status_changed", nil, 3*time.Second)

	// Prepare a file in workDir and configure mock cloud to issue an inline view_file call (ext 1008 -> ext 1011).
	readme := filepath.Join(workDir, "README.md")
	if err := os.WriteFile(readme, []byte("# Linux Connector\nReady.\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	inlineArgs, _ := proto.StructFromMap(map[string]any{"AbsolutePath": readme})
	srv.MockCloudServer().SetDefaultInlineToolCall(&proto.FunctionCall{
		Name: "view_file",
		ID:   "inline-tc-1",
		Args: inlineArgs,
	})

	resp, created := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/tasks", srv.Token(), map[string]any{
		"prompt":      "Inspect README.md",
		"folderPaths": []string{workDir},
		"enableTools": true,
	})
	if resp.StatusCode != http.StatusOK || created["ok"] != true {
		t.Fatalf("POST /api/v1/tasks failed: %d %+v", resp.StatusCode, created)
	}
	taskObj := created["task"].(map[string]any)
	taskID := taskObj["id"].(string)

	// Wait for streamed turn_chunk (done: true) and completed task_update
	sse.WaitEvent(t, "turn_chunk", func(m map[string]any) bool {
		return m["taskId"] == taskID && m["done"] == false && strings.Contains(m["delta"].(string), "Linux Connector")
	}, 5*time.Second)
	sse.WaitEvent(t, "task_update", func(m map[string]any) bool {
		tk, ok := m["task"].(map[string]any)
		return ok && tk["id"] == taskID && tk["status"] == "completed"
	}, 5*time.Second)

	// Inspect full task detail (messages + inline tool event timeline)
	_, detailBody := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/tasks/"+taskID, srv.Token(), nil)
	det := detailBody["task"].(map[string]any)
	msgs := det["messages"].([]any)
	evs := det["events"].([]any)
	if len(msgs) < 2 {
		t.Fatalf("expected user+assistant messages, got %+v", msgs)
	}
	if len(evs) != 1 || evs[0].(map[string]any)["toolName"] != "view_file" {
		t.Fatalf("expected 1 inline view_file event, got %+v", evs)
	}
	// Regression check: 0-image tool result must emit [] not null
	evResult := evs[0].(map[string]any)["result"].(map[string]any)
	if imgs, ok := evResult["images"].([]any); !ok || len(imgs) != 0 {
		t.Fatalf("expected non-null empty images array, got %#v", evResult["images"])
	}
	// Regression check: seeded task-mock-1 must emit folderPaths: [] not null
	_, allTasks := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/tasks", srv.Token(), nil)
	for _, raw := range allTasks["tasks"].([]any) {
		tm := raw.(map[string]any)
		if _, ok := tm["folderPaths"].([]any); !ok {
			t.Fatalf("task %v has non-array folderPaths: %#v", tm["id"], tm["folderPaths"])
		}
	}

	// Task actions: pause -> resume -> archive -> delete
	for _, tc := range []struct {
		action string
		want   string
	}{
		{"pause", "paused"},
		{"resume", "in_progress"},
		{"archive", "archived"},
	} {
		resp, actBody := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/tasks/"+taskID+"/action", srv.Token(), map[string]any{
			"action": tc.action,
		})
		if resp.StatusCode != http.StatusOK || actBody["ok"] != true {
			t.Fatalf("action %s failed: %d %+v", tc.action, resp.StatusCode, actBody)
		}
		if actBody["task"].(map[string]any)["status"] != tc.want {
			t.Fatalf("action %s status = %v, want %s", tc.action, actBody["task"], tc.want)
		}
	}

	// Filter GET /api/v1/tasks?status=archived
	_, filtered := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/tasks?status=archived", srv.Token(), nil)
	foundArchived := false
	for _, raw := range filtered["tasks"].([]any) {
		if raw.(map[string]any)["id"] == taskID {
			foundArchived = true
		}
	}
	if !foundArchived {
		t.Fatalf("expected task %s in archived list, got %+v", taskID, filtered)
	}

	// Delete task
	_, delResp := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/tasks/"+taskID+"/action", srv.Token(), map[string]any{
		"action": "delete",
	})
	if delResp["ok"] != true {
		t.Fatalf("delete task failed: %+v", delResp)
	}
	resp, _ = doJSON(t, http.MethodGet, srv.URL()+"/api/v1/tasks/"+taskID, srv.Token(), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d", resp.StatusCode)
	}
}

func TestSchedulesAndMCPServers(t *testing.T) {
	srv, workDir := newTestServer(t)

	// 1. Schedules CRUD + execute
	_, initScheds := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/schedules", srv.Token(), nil)
	schedList := initScheds["schedules"].([]any)
	if len(schedList) == 0 {
		t.Fatalf("expected mock cloud seeded schedule, got %+v", initScheds)
	}
	// Regression check: seeded schedule folderPaths must serialize as [] not null
	for _, raw := range schedList {
		sm := raw.(map[string]any)
		if _, ok := sm["folderPaths"].([]any); !ok {
			t.Fatalf("schedule %v has non-array folderPaths: %#v", sm["id"], sm["folderPaths"])
		}
	}

	resp, created := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/schedules", srv.Token(), map[string]any{
		"name":        "Nightly Check",
		"prompt":      "Check project status",
		"cron":        "0 2 * * *",
		"enabled":     true,
		"folderPaths": []string{workDir},
	})
	if resp.StatusCode != http.StatusOK || created["ok"] != true {
		t.Fatalf("POST /api/v1/schedules failed: %d %+v", resp.StatusCode, created)
	}
	sched := created["schedule"].(map[string]any)
	schedID := sched["id"].(string)
	if sched["nextRunAt"] == "" {
		t.Fatalf("expected computed nextRunAt, got %+v", sched)
	}

	// Execute schedule immediately -> creates a task
	resp, execRes := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/schedules/"+schedID+"/execute", srv.Token(), map[string]any{})
	if resp.StatusCode != http.StatusOK || execRes["ok"] != true || execRes["taskId"] == "" {
		t.Fatalf("execute schedule failed: %d %+v", resp.StatusCode, execRes)
	}

	// Delete schedule
	resp, delRes := doJSON(t, http.MethodDelete, srv.URL()+"/api/v1/schedules/"+schedID, srv.Token(), nil)
	if resp.StatusCode != http.StatusOK || delRes["ok"] != true {
		t.Fatalf("delete schedule failed: %d %+v", resp.StatusCode, delRes)
	}
	_, afterDel := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/schedules", srv.Token(), nil)
	for _, raw := range afterDel["schedules"].([]any) {
		if raw.(map[string]any)["id"] == schedID {
			t.Fatalf("deleted schedule %s still listed", schedID)
		}
	}

	// 2. MCP Servers (bundled git/obsidian/blender + POST custom server)
	_, mcpList := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/mcp/servers", srv.Token(), nil)
	seenMCP := map[string]int{}
	for _, raw := range mcpList["servers"].([]any) {
		m := raw.(map[string]any)
		seenMCP[m["name"].(string)] = int(m["toolCount"].(float64))
	}
	if seenMCP["git"] != 13 || seenMCP["obsidian"] != 15 || seenMCP["blender"] != 9 {
		t.Fatalf("unexpected bundled MCP servers/counts: %+v", seenMCP)
	}

	resp, added := doJSON(t, http.MethodPost, srv.URL()+"/api/v1/mcp/servers", srv.Token(), map[string]any{
		"name":    "local-echo",
		"command": "/bin/cat",
		"args":    []string{},
		"env":     map[string]string{"FOO": "bar"},
		"enabled": true,
	})
	if resp.StatusCode != http.StatusOK || added["ok"] != true {
		t.Fatalf("POST /api/v1/mcp/servers failed: %d %+v", resp.StatusCode, added)
	}

	// Verify persisted to mcp_config.json and returned by GET
	_, mcpList2 := doJSON(t, http.MethodGet, srv.URL()+"/api/v1/mcp/servers", srv.Token(), nil)
	foundCustom := false
	for _, raw := range mcpList2["servers"].([]any) {
		if raw.(map[string]any)["name"] == "local-echo" {
			foundCustom = true
		}
	}
	if !foundCustom {
		t.Fatalf("expected custom MCP server local-echo in GET /api/v1/mcp/servers: %+v", mcpList2)
	}
}
