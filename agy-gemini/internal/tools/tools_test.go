package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestFirstPartySchemas(t *testing.T) {
	specs := FirstPartyToolDeclarations()
	if len(specs) == 0 {
		t.Fatal("expected non-empty first-party tool declarations")
	}

	byName := make(map[string]ToolSpec, len(specs))
	for _, s := range specs {
		byName[s.Name] = s
	}

	// Disabled & macOS-only tools must be stripped.
	for _, forbidden := range []string{"paste_to_cursor", "generate_and_paste", "close_stream", "run_applescript"} {
		if _, exists := byName[forbidden]; exists {
			t.Errorf("forbidden/disabled tool %q should be stripped", forbidden)
		}
	}

	// All 13 active device_tools_agent tools must be present.
	deviceOps := FirstPartyToolDeclarationsByGroup("device_tools_agent")
	if len(deviceOps) != 13 {
		t.Errorf("expected 13 active device_tools_agent ops, got %d", len(deviceOps))
	}
	expectedDevice := []string{
		"list_dir", "view_file", "write_to_file", "replace_file_content",
		"multi_replace_file_content", "find_folders", "connect_folders",
		"find_by_name", "grep_search", "run_command", "command_status",
		"send_command_input", "run_python",
	}
	for _, name := range expectedDevice {
		if _, ok := byName[name]; !ok {
			t.Errorf("missing expected device tool %q", name)
		}
	}

	// run_command must have dynamically injected Linux/bash schema.
	rc, ok := FirstPartyToolSpec("run_command")
	if !ok {
		t.Fatal("run_command spec not found")
	}
	if !strings.Contains(rc.Description, "Linux") || strings.Contains(rc.Description, "macOS") {
		t.Errorf("run_command description not adapted for Linux: %q", rc.Description)
	}
	props, _ := rc.InputSchema["properties"].(map[string]any)
	for _, field := range []string{"CommandLine", "WaitMsBeforeAsync", "Cwd", "RequiresNetworkAccess", "intent"} {
		if _, exists := props[field]; !exists {
			t.Errorf("run_command schema missing injected property %q", field)
		}
	}
}

func TestRegistryAndClientPrefix(t *testing.T) {
	reg := NewRegistry()
	reg.Register(ToolSpec{Name: "echo", Description: "echoes"}, func(_ context.Context, _ *ExecContext, args map[string]any) ToolResult {
		return OKResult(map[string]any{"msg": ArgString(args, "msg", "")})
	})

	if !reg.Has("echo") || !reg.Has("client:echo") {
		t.Fatal("expected Has to match bare and client:-prefixed names")
	}
	if len(reg.Declarations()) != 1 {
		t.Fatalf("expected 1 declaration, got %d", len(reg.Declarations()))
	}

	res := reg.Execute(context.Background(), nil, "client:echo", map[string]any{"msg": "hi"})
	if res.IsError || res.Output["msg"] != "hi" {
		t.Fatalf("unexpected execute result: %+v", res)
	}

	bad := reg.Execute(context.Background(), nil, "nonexistent", nil)
	if !bad.IsError {
		t.Fatal("expected error for unknown tool")
	}

	reg.Unregister("echo")
	if reg.Has("echo") {
		t.Fatal("expected tool to be unregistered")
	}
}

func TestConnectedFolderStoreSecurityAndPersistence(t *testing.T) {
	base := t.TempDir()
	fakeHome := filepath.Join(base, "home")
	projA := filepath.Join(fakeHome, "projA")
	projB := filepath.Join(fakeHome, "projB")
	secretDir := filepath.Join(fakeHome, "outside_secret")
	for _, d := range []string{
		projA, projB, secretDir,
		filepath.Join(fakeHome, ".ssh"),
		filepath.Join(fakeHome, ".gnupg"),
		filepath.Join(fakeHome, ".aws"),
		filepath.Join(fakeHome, ".config", "agy-gemini"),
		filepath.Join(fakeHome, ".gemini", "tasks", "t1", "backup"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cfgPath := filepath.Join(base, "state", "connected_folders.json")
	store, err := NewConnectedFolderStoreWithHome(cfgPath, fakeHome)
	if err != nil {
		t.Fatal(err)
	}

	// Prohibited roots must all be rejected.
	prohibited := []string{
		"/",
		"/etc",
		"/usr",
		"/var",
		"/proc",
		"/sys",
		filepath.Join(fakeHome, ".ssh"),
		filepath.Join(fakeHome, ".gnupg"),
		filepath.Join(fakeHome, ".aws"),
		filepath.Join(fakeHome, ".config", "agy-gemini"),
		filepath.Join(fakeHome, ".gemini", "tasks"),
		filepath.Join(fakeHome, ".gemini", "tasks", "t1", "backup"),
	}
	for _, p := range prohibited {
		if _, err := store.ConnectGlobal(p); err == nil {
			t.Errorf("expected prohibited path %q to be rejected", p)
		}
	}

	// Connect global projA and conv-only projB.
	if _, err := store.ConnectGlobal(projA); err != nil {
		t.Fatalf("ConnectGlobal(projA): %v", err)
	}
	if _, err := store.ConnectConversation("conv-1", projB); err != nil {
		t.Fatalf("ConnectConversation(projB): %v", err)
	}
	if err := store.SetAllowFolderSearch(true); err != nil {
		t.Fatalf("SetAllowFolderSearch: %v", err)
	}

	// Reload from disk and verify persistence.
	reloaded, err := NewConnectedFolderStoreWithHome(cfgPath, fakeHome)
	if err != nil {
		t.Fatalf("reload store: %v", err)
	}
	if !reloaded.AllowFolderSearch() {
		t.Error("expected allowFolderSearch=true after reload")
	}
	if len(reloaded.List("conv-1")) != 2 {
		t.Errorf("expected 2 folders for conv-1, got %d", len(reloaded.List("conv-1")))
	}
	if len(reloaded.List("conv-2")) != 1 {
		t.Errorf("expected 1 folder for conv-2, got %d", len(reloaded.List("conv-2")))
	}
	if len(reloaded.ListConversation("conv-1")) != 1 {
		t.Errorf("expected 1 conversation-attached folder for conv-1, got %d", len(reloaded.ListConversation("conv-1")))
	}

	// Traversal must be rejected.
	if _, err := reloaded.AuthorizePath("conv-1", filepath.Join(projA, "..", "outside_secret"), "", ""); err == nil {
		t.Error("expected .. traversal to be rejected")
	}

	// Symlink escaping connected folder must be rejected.
	escapeLink := filepath.Join(projA, "escape_link")
	if err := os.Symlink(secretDir, escapeLink); err != nil {
		t.Fatal(err)
	}
	if _, err := reloaded.AuthorizePath("conv-1", filepath.Join(escapeLink, "file.txt"), "", ""); err == nil {
		t.Error("expected escaping symlink to be rejected")
	}

	// Non-existent new file inside connected folder must be authorized.
	newFile := filepath.Join(projA, "nested", "new.txt")
	if got, err := reloaded.AuthorizePath("conv-1", newFile, "", ""); err != nil || !strings.HasSuffix(got, "/nested/new.txt") {
		t.Errorf("expected new nested file inside projA to be authorized, got %q err=%v", got, err)
	}

	// Conversation isolation: conv-2 cannot access conv-1's projB.
	if _, err := reloaded.AuthorizePath("conv-2", filepath.Join(projB, "a.txt"), "", ""); err == nil {
		t.Error("expected conv-2 to be denied access to conv-1 folder")
	}
}

func TestSandboxArgsAndExecution(t *testing.T) {
	base := t.TempDir()
	agentHome := filepath.Join(base, "agent_home")
	wsDir := filepath.Join(base, "workspace")
	connDir := filepath.Join(base, "connected")
	outsideDir := filepath.Join(base, "outside")
	for _, d := range []string{agentHome, wsDir, connDir, outsideDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(connDir, "ok.txt"), []byte("hello-sandbox"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Verify BuildBwrapArgs flags for no-network vs network.
	argsNoNet, err := BuildBwrapArgs(SandboxConfig{
		AgentHome:        agentHome,
		WorkspaceDir:     wsDir,
		ConnectedFolders: []string{connDir},
		AllowNetwork:     false,
	}, []string{"/bin/echo", "hi"})
	if err != nil {
		t.Fatalf("BuildBwrapArgs: %v", err)
	}
	joinedNoNet := strings.Join(argsNoNet, " ")
	for _, want := range []string{"--dev /dev", "--proc /proc", "--tmpfs /tmp", "--unshare-net", "--bind " + connDir} {
		if !strings.Contains(joinedNoNet, want) {
			t.Errorf("expected bwrap args to contain %q; got: %s", want, joinedNoNet)
		}
	}

	argsNet, err := BuildBwrapArgs(SandboxConfig{
		AgentHome:    agentHome,
		WorkspaceDir: wsDir,
		AllowNetwork: true,
	}, []string{"/bin/echo", "hi"})
	if err != nil {
		t.Fatalf("BuildBwrapArgs(net): %v", err)
	}
	if strings.Contains(strings.Join(argsNet, " "), "--unshare-net") {
		t.Error("expected --unshare-net to be omitted when AllowNetwork=true")
	}

	// Execute real SandboxRunner (bwrap if available, else fallback).
	runner := NewSandboxRunner()
	ctx := context.Background()
	cmd, usedBwrap, err := runner.PrepareCommand(ctx, SandboxConfig{
		AgentHome:        agentHome,
		WorkspaceDir:     wsDir,
		ConnectedFolders: []string{connDir},
		AllowNetwork:     false,
	}, []string{"/bin/bash", "-c", fmt.Sprintf("echo HOME=$HOME; echo WS=$GEMINI_WORKSPACE_DIR; cat %s/ok.txt", connDir)})
	if err != nil {
		t.Fatalf("PrepareCommand: %v", err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sandbox command failed: %v\noutput: %s", err, string(out))
	}
	s := string(out)
	if !strings.Contains(s, "hello-sandbox") {
		t.Errorf("expected connected file content in output, got: %s", s)
	}

	// When bwrap is active, verify unconnected host directory is hidden!
	if usedBwrap {
		cmdSecret, _, err := runner.PrepareCommand(ctx, SandboxConfig{
			AgentHome:        agentHome,
			WorkspaceDir:     wsDir,
			ConnectedFolders: []string{connDir},
			AllowNetwork:     false,
		}, []string{"/bin/bash", "-c", fmt.Sprintf("cat %s/secret.txt", outsideDir)})
		if err != nil {
			t.Fatalf("PrepareCommand secret check: %v", err)
		}
		if outSecret, err := cmdSecret.CombinedOutput(); err == nil || strings.Contains(string(outSecret), "top-secret") {
			t.Errorf("bwrap failed to hide unconnected directory! err=%v out=%s", err, string(outSecret))
		}
	}

	// Test explicit non-bwrap fallback.
	fallback := &SandboxRunner{DisableBwrap: true}
	fcmd, usedFallbackBwrap, err := fallback.PrepareCommand(ctx, SandboxConfig{
		AgentHome:    agentHome,
		WorkspaceDir: wsDir,
	}, []string{"/bin/bash", "-c", "echo $HOME"})
	if err != nil || usedFallbackBwrap {
		t.Fatalf("expected fallback mode, usedBwrap=%v err=%v", usedFallbackBwrap, err)
	}
	fout, err := fcmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(fout)) != agentHome {
		t.Errorf("fallback HOME mismatch: got %q err=%v", string(fout), err)
	}
}

func TestDeviceToolsFullLifecycle(t *testing.T) {
	base := t.TempDir()
	fakeHome := filepath.Join(base, "home")
	agentHome := filepath.Join(base, "agent_home")
	wsDir := filepath.Join(base, "workspace")
	workDir := filepath.Join(fakeHome, "my_project")
	otherDir := filepath.Join(fakeHome, "finance_reports")
	sshDir := filepath.Join(fakeHome, ".ssh")
	for _, d := range []string{agentHome, wsDir, workDir, otherDir, sshDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(otherDir, "q4_budget.csv"), []byte("a,b\n1,2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sshDir, "id_ed25519"), []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := NewConnectedFolderStoreWithHome(filepath.Join(base, "folders.json"), fakeHome)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConnectGlobal(workDir); err != nil {
		t.Fatal(err)
	}

	reg := NewRegistry()
	ct := NewCoreToolset(NewSandboxRunner(), filepath.Join(base, "skills"), nil)
	defer ct.Close()
	ct.RegisterAll(reg)

	ctx := context.Background()
	ectx := &ExecContext{
		ConversationID: "conv-test",
		AgentHome:      agentHome,
		WorkspaceDir:   wsDir,
		Folders:        store,
		Approve: func(_ context.Context, req ApprovalRequest) (bool, error) {
			return true, nil
		},
	}

	// 1. write_to_file (new, overwrite guard, overwrite=true, base64 PNG)
	noteFile := filepath.Join(workDir, "notes.txt")
	res := reg.Execute(ctx, ectx, "write_to_file", map[string]any{
		"TargetFile": noteFile,
		"Content":    "line1 alpha\nline2 beta\nline3 alpha\nline4 delta\n",
	})
	if res.IsError {
		t.Fatalf("write_to_file failed: %s", res.Error)
	}
	resDup := reg.Execute(ctx, ectx, "write_to_file", map[string]any{
		"TargetFile": noteFile,
		"Content":    "overwrite attempt",
	})
	if !resDup.IsError {
		t.Fatal("expected write_to_file without Overwrite=true to fail")
	}

	// 1x1 valid PNG bytes via Base64Content
	pngBytes := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
	}
	imgFile := filepath.Join(workDir, "tiny.png")
	resImgWrite := reg.Execute(ctx, ectx, "write_to_file", map[string]any{
		"TargetFile":    imgFile,
		"Base64Content": base64.StdEncoding.EncodeToString(pngBytes),
		"Overwrite":     true,
	})
	if resImgWrite.IsError {
		t.Fatalf("write_to_file base64 failed: %s", resImgWrite.Error)
	}

	// 2. list_dir
	resList := reg.Execute(ctx, ectx, "list_dir", map[string]any{"DirectoryPath": workDir})
	if resList.IsError || resList.Output["count"] != 2 {
		t.Fatalf("list_dir unexpected: %+v", resList)
	}

	// 3. view_file (line range + read_file alias + binary image blob)
	resView := reg.Execute(ctx, ectx, "view_file", map[string]any{
		"AbsolutePath": noteFile,
		"StartLine":    2,
		"EndLine":      3,
	})
	if resView.IsError || resView.Output["content"] != "line2 beta\nline3 alpha" {
		t.Fatalf("view_file range unexpected: %+v", resView)
	}
	resReadAlias := reg.Execute(ctx, ectx, "read_file", map[string]any{
		"Path":      noteFile,
		"StartLine": 1,
		"EndLine":   1,
	})
	if resReadAlias.IsError || resReadAlias.Output["content"] != "line1 alpha" {
		t.Fatalf("read_file alias unexpected: %+v", resReadAlias)
	}
	resImgView := reg.Execute(ctx, ectx, "view_file", map[string]any{"AbsolutePath": imgFile})
	if resImgView.IsError || len(resImgView.Images) != 1 || resImgView.Images[0].MimeType != "image/png" {
		t.Fatalf("view_file image unexpected: %+v", resImgView)
	}

	// 4. replace_file_content (single, multiple rejection, AllowMultiple)
	resRepFail := reg.Execute(ctx, ectx, "replace_file_content", map[string]any{
		"TargetFile":         noteFile,
		"TargetContent":      "alpha",
		"ReplacementContent": "ALPHA",
		"StartLine":          1,
		"EndLine":            4,
	})
	if !resRepFail.IsError {
		t.Fatal("expected ambiguity error without AllowMultiple")
	}
	resRepOK := reg.Execute(ctx, ectx, "replace_file_content", map[string]any{
		"TargetFile":         noteFile,
		"TargetContent":      "alpha",
		"ReplacementContent": "ALPHA",
		"StartLine":          1,
		"EndLine":            4,
		"AllowMultiple":      true,
	})
	if resRepOK.IsError || resRepOK.Output["replacements"] != 2 {
		t.Fatalf("replace_file_content unexpected: %+v", resRepOK)
	}

	// 5. multi_replace_file_content
	chunksJSON, _ := json.Marshal([]map[string]any{
		{"StartLine": 2, "EndLine": 2, "TargetContent": "beta", "ReplacementContent": "BETA"},
		{"StartLine": 4, "EndLine": 4, "TargetContent": "delta", "ReplacementContent": "DELTA"},
	})
	resMulti := reg.Execute(ctx, ectx, "multi_replace_file_content", map[string]any{
		"TargetFile":        noteFile,
		"ReplacementChunks": string(chunksJSON),
	})
	if resMulti.IsError || resMulti.Output["chunks_applied"] != 2 {
		t.Fatalf("multi_replace_file_content unexpected: %+v", resMulti)
	}
	afterMulti, _ := os.ReadFile(noteFile)
	if !strings.Contains(string(afterMulti), "BETA") || !strings.Contains(string(afterMulti), "DELTA") {
		t.Errorf("multi_replace did not persist changes: %s", string(afterMulti))
	}

	// 6. find_folders (disabled -> error; enabled -> finds finance_reports, skips .ssh)
	resFFDisabled := reg.Execute(ctx, ectx, "find_folders", map[string]any{"FolderPattern": "*finance*"})
	if !resFFDisabled.IsError {
		t.Fatal("expected find_folders to fail when allowFolderSearch=false")
	}
	_ = store.SetAllowFolderSearch(true)
	if !reg.Execute(ctx, ectx, "find_folders", map[string]any{"FolderPattern": "*"}).IsError {
		t.Fatal("expected wildcard-only FolderPattern to be rejected")
	}
	resFF := reg.Execute(ctx, ectx, "find_folders", map[string]any{"FilePattern": "*budget*"})
	if resFF.IsError || resFF.Output["count"] != 1 {
		t.Fatalf("find_folders unexpected: %+v", resFF)
	}
	resFFSSH := reg.Execute(ctx, ectx, "find_folders", map[string]any{"FilePattern": "*ed25519*"})
	if resFFSSH.IsError || resFFSSH.Output["count"] != 0 {
		t.Fatalf("find_folders must skip .ssh denylist: %+v", resFFSSH)
	}

	// 7. connect_folders (list + connect new + deny test)
	resCFList := reg.Execute(ctx, ectx, "connect_folders", map[string]any{})
	if resCFList.IsError || resCFList.Output["count"] != 1 {
		t.Fatalf("connect_folders list unexpected: %+v", resCFList)
	}
	resCFAdd := reg.Execute(ctx, ectx, "connect_folders", map[string]any{"Paths": []any{otherDir}})
	if resCFAdd.IsError {
		t.Fatalf("connect_folders add failed: %s", resCFAdd.Error)
	}
	if len(store.List("conv-test")) != 2 {
		t.Errorf("expected 2 connected folders after connect_folders")
	}

	// 8. find_by_name
	resFind := reg.Execute(ctx, ectx, "find_by_name", map[string]any{
		"SearchDirectory": workDir,
		"Pattern":         "*.txt",
		"Type":            "file",
	})
	if resFind.IsError || resFind.Output["count"] != 1 {
		t.Fatalf("find_by_name unexpected: %+v", resFind)
	}

	// 9. grep_search (regex, case-insensitive, unconnected path)
	resGrep := reg.Execute(ctx, ectx, "grep_search", map[string]any{
		"SearchPath":      workDir,
		"Query":           "line[12].*(alpha|beta)",
		"IsRegex":         true,
		"CaseInsensitive": true,
	})
	if resGrep.IsError || resGrep.Output["count"] != 2 {
		t.Fatalf("grep_search unexpected: %+v", resGrep)
	}
	resGrepUnconn := reg.Execute(ctx, ectx, "grep_search", map[string]any{
		"SearchPath": filepath.Join(base, "unconnected_dir"),
		"Query":      "anything",
	})
	if !resGrepUnconn.IsError {
		t.Fatal("expected grep_search on unconnected dir to fail")
	}
	if ufs, ok := resGrepUnconn.Output["unconnected_folders"].([]string); !ok || len(ufs) != 1 {
		t.Errorf("expected unconnected_folders in grep_search result, got %+v", resGrepUnconn.Output)
	}

	// 10. run_python (normal, non-zero exit code, closed stdin)
	resPy := reg.Execute(ctx, ectx, "run_python", map[string]any{
		"Code": "import os; print('sum=', 2+3); print('home_ok=', bool(os.environ.get('HOME')))",
	})
	if resPy.IsError || resPy.Output["exit_code"] != 0 || !strings.Contains(fmt.Sprint(resPy.Output["stdout"]), "sum= 5") {
		t.Fatalf("run_python unexpected: %+v", resPy)
	}
	resPyErr := reg.Execute(ctx, ectx, "run_python", map[string]any{
		"Code": "import sys; print('boom', file=sys.stderr); sys.exit(3)",
	})
	if resPyErr.IsError || resPyErr.Output["exit_code"] != 3 {
		t.Fatalf("run_python non-zero exit should be valid ToolResult with exit_code=3: %+v", resPyErr)
	}
	resPyEOF := reg.Execute(ctx, ectx, "run_python", map[string]any{
		"Code": "input('prompt')",
	})
	if resPyEOF.IsError || resPyEOF.Output["exit_code"] == 0 || !strings.Contains(fmt.Sprint(resPyEOF.Output["stderr"]), "EOFError") {
		t.Fatalf("expected run_python input() to fail immediately with EOFError: %+v", resPyEOF)
	}

	// Verify cap 50 on find_by_name and grep_search.
	manyDir := filepath.Join(workDir, "many")
	_ = os.MkdirAll(manyDir, 0o755)
	for i := 0; i < 60; i++ {
		_ = os.WriteFile(filepath.Join(manyDir, fmt.Sprintf("f%02d.log", i)), []byte("needle-hit\n"), 0o644)
	}
	resFindCap := reg.Execute(ctx, ectx, "find_by_name", map[string]any{"SearchDirectory": manyDir, "Pattern": "*.log"})
	if resFindCap.IsError || resFindCap.Output["count"] != 50 || resFindCap.Output["truncated"] != true {
		t.Fatalf("expected find_by_name cap 50 + truncated=true, got: %+v", resFindCap)
	}
	resGrepCap := reg.Execute(ctx, ectx, "grep_search", map[string]any{"SearchPath": manyDir, "Query": "needle-hit"})
	if resGrepCap.IsError || resGrepCap.Output["count"] != 50 || resGrepCap.Output["truncated"] != true {
		t.Fatalf("expected grep_search cap 50 + truncated=true, got: %+v", resGrepCap)
	}
}

func TestCommandRegistryLifecycleAndApprovals(t *testing.T) {
	base := t.TempDir()
	agentHome := filepath.Join(base, "agent_home")
	wsDir := filepath.Join(base, "workspace")
	_ = os.MkdirAll(agentHome, 0o755)
	_ = os.MkdirAll(wsDir, 0o755)

	cr := NewCommandRegistry(NewSandboxRunner())
	defer cr.Close()
	ctx := context.Background()

	var approvalReq ApprovalRequest
	allowNet := false
	ectx := &ExecContext{
		AgentHome:    agentHome,
		WorkspaceDir: wsDir,
		Approve: func(_ context.Context, req ApprovalRequest) (bool, error) {
			approvalReq = req
			return allowNet, nil
		},
	}

	// 1. Network approval gate: denied then approved.
	denied := cr.RunCommand(ctx, ectx, map[string]any{
		"CommandLine":           "echo net",
		"WaitMsBeforeAsync":     2000,
		"RequiresNetworkAccess": true,
		"intent":                "fetch package metadata",
	})
	if !denied.IsError {
		t.Fatal("expected network command to be denied")
	}
	if approvalReq.Kind != "network" || approvalReq.Intent != "fetch package metadata" {
		t.Errorf("unexpected approval request: %+v", approvalReq)
	}
	allowNet = true
	allowed := cr.RunCommand(ctx, ectx, map[string]any{
		"CommandLine":           "echo net-ok",
		"WaitMsBeforeAsync":     3000,
		"RequiresNetworkAccess": true,
		"intent":                "check offline echo",
	})
	if allowed.IsError || allowed.Output["status"] != "done" || !strings.Contains(fmt.Sprint(allowed.Output["stdout"]), "net-ok") {
		t.Fatalf("approved run_command unexpected: %+v", allowed)
	}

	// 2. Interactive background command + send_command_input + command_status + manage_task
	bg := cr.RunCommand(ctx, ectx, map[string]any{
		"CommandLine":       "read line; echo GOT:$line",
		"WaitMsBeforeAsync": 100,
	})
	if bg.IsError || bg.Output["status"] != "background" {
		t.Fatalf("expected background status, got: %+v", bg)
	}
	cmdID := fmt.Sprint(bg.Output["command_id"])

	// XOR validation on send_command_input.
	if !cr.SendCommandInput(ctx, ectx, map[string]any{"CommandId": cmdID, "WaitMs": 500}).IsError {
		t.Error("expected error when neither Input nor Terminate set")
	}
	if !cr.SendCommandInput(ctx, ectx, map[string]any{"CommandId": cmdID, "Input": "x\n", "Terminate": true, "WaitMs": 500}).IsError {
		t.Error("expected error when both Input and Terminate set")
	}

	// List via manage_task.
	listed := cr.ManageTask(ctx, ectx, map[string]any{"Action": "list"})
	if listed.IsError {
		t.Fatalf("manage_task list failed: %s", listed.Error)
	}

	// Send stdin line and verify output.
	sent := cr.SendCommandInput(ctx, ectx, map[string]any{
		"CommandId": cmdID,
		"Input":     "hello-stdin\n",
		"WaitMs":    2000,
	})
	if sent.IsError || !strings.Contains(fmt.Sprint(sent.Output["stdout"]), "GOT:hello-stdin") {
		t.Fatalf("send_command_input unexpected: %+v", sent)
	}

	// command_status with OutputCharacterCount truncation.
	st := cr.CommandStatus(ctx, ectx, map[string]any{
		"CommandId":            cmdID,
		"WaitDurationSeconds":  2,
		"OutputCharacterCount": 8,
	})
	if st.IsError || st.Output["status"] != "done" || len(fmt.Sprint(st.Output["stdout"])) > 8 {
		t.Fatalf("command_status unexpected: %+v", st)
	}

	// 3. Long-running process terminated via manage_task kill.
	sleeper := cr.RunCommand(ctx, ectx, map[string]any{
		"CommandLine":       "sleep 30",
		"WaitMsBeforeAsync": 50,
	})
	if sleeper.IsError || sleeper.Output["status"] != "background" {
		t.Fatalf("expected sleep to background: %+v", sleeper)
	}
	sleepID := fmt.Sprint(sleeper.Output["command_id"])
	killed := cr.ManageTask(ctx, ectx, map[string]any{"Action": "kill", "TaskId": sleepID})
	if killed.IsError || killed.Output["status"] != "done" {
		t.Fatalf("manage_task kill unexpected: %+v", killed)
	}
}

func TestSchedulerAndCronParser(t *testing.T) {
	// Cron parser checks.
	spec, err := ParseCron("*/15 9-17 * * 1-5")
	if err != nil {
		t.Fatalf("ParseCron failed: %v", err)
	}
	// Friday 2026-01-02 09:01 -> next fire 09:15.
	ref := time.Date(2026, 1, 2, 9, 1, 0, 0, time.UTC)
	next, err := spec.Next(ref)
	if err != nil {
		t.Fatalf("Next failed: %v", err)
	}
	want := time.Date(2026, 1, 2, 9, 15, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Errorf("cron next = %v, want %v", next, want)
	}

	// Sunday 7 wrap check.
	sunSpec, err := ParseCron("0 10 * * 7")
	if err != nil || !sunSpec.DOW[0] {
		t.Fatalf("expected dow 7 to map to Sunday (0): err=%v", err)
	}
	if _, err := ParseCron("bad cron"); err == nil {
		t.Error("expected error for invalid 2-field cron")
	}

	// Live timer trigger check.
	var mu sync.Mutex
	fired := make(chan ScheduledJob, 1)
	sched := NewScheduler(func(j ScheduledJob) {
		mu.Lock()
		defer mu.Unlock()
		fired <- j
	})
	defer sched.Close()

	job, err := sched.ScheduleTimer("ping!", 40*time.Millisecond)
	if err != nil {
		t.Fatalf("ScheduleTimer: %v", err)
	}
	select {
	case got := <-fired:
		if got.ID != job.ID || got.Prompt != "ping!" || got.Iterations != 1 {
			t.Errorf("unexpected fired job: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for scheduled timer to fire")
	}

	// HandleSchedule XOR and cron registration.
	ctx := context.Background()
	if !sched.HandleSchedule(ctx, nil, map[string]any{"Prompt": "x"}).IsError {
		t.Error("expected error when neither DurationSeconds nor CronExpression set")
	}
	resCron := sched.HandleSchedule(ctx, nil, map[string]any{
		"Prompt":         "daily check",
		"CronExpression": "0 8 * * *",
		"MaxIterations":  3,
	})
	if resCron.IsError || resCron.Output["kind"] != "cron" {
		t.Fatalf("HandleSchedule cron unexpected: %+v", resCron)
	}
	if !sched.Cancel(fmt.Sprint(resCron.Output["job_id"])) {
		t.Error("expected Cancel to return true")
	}
}

func TestSkillStore(t *testing.T) {
	dir := t.TempDir()
	alphaDir := filepath.Join(dir, "alpha-skill")
	betaDir := filepath.Join(dir, "beta")
	_ = os.MkdirAll(alphaDir, 0o755)
	_ = os.MkdirAll(betaDir, 0o755)

	_ = os.WriteFile(filepath.Join(alphaDir, "SKILL.md"), []byte("---\nname: alpha\ndescription: Alpha skill desc\n---\n# Alpha instructions\nDo X.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(betaDir, "SKILL.md"), []byte("---\nname: beta\ndescription: Beta desc\n---\n# Beta\n"), 0o644)

	ss := NewSkillStore(dir)
	ctx := context.Background()

	listRes := ss.HandleListSkills(ctx, nil, nil)
	if listRes.IsError || listRes.Output["count"] != 2 {
		t.Fatalf("list_skills unexpected: %+v", listRes)
	}

	oneRes := ss.HandleLookupSkill(ctx, nil, map[string]any{"Name": "alpha"})
	if oneRes.IsError || !strings.Contains(fmt.Sprint(oneRes.Output["content"]), "Do X.") {
		t.Fatalf("lookup_skill unexpected: %+v", oneRes)
	}

	multiRes := ss.HandleLookupSkills(ctx, nil, map[string]any{"Names": []any{"alpha", "missing-one"}})
	if multiRes.IsError {
		t.Fatalf("lookup_skills failed: %s", multiRes.Error)
	}
	missing, _ := multiRes.Output["missing"].([]string)
	if len(missing) != 1 || missing[0] != "missing-one" {
		t.Errorf("unexpected missing skills: %+v", multiRes.Output)
	}
}
