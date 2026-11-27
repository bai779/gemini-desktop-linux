package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agy-gemini/internal/tools"
)

func setupConnectedEnv(t *testing.T) (*tools.ExecContext, string) {
	t.Helper()
	base := t.TempDir()
	work := filepath.Join(base, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := tools.NewConnectedFolderStoreWithHome(filepath.Join(base, "folders.json"), base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConnectGlobal(work); err != nil {
		t.Fatal(err)
	}
	return &tools.ExecContext{
		ConversationID: "mcp-test",
		AgentHome:      filepath.Join(base, "agent_home"),
		WorkspaceDir:   filepath.Join(base, "ws"),
		Folders:        store,
	}, work
}

func TestStdioAndHTTPMCPClientsAndConfig(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. Mock stdio JSON-RPC 2.0 MCP server script.
	mockPy := filepath.Join(tmp, "mock_mcp.py")
	script := `import json, sys
for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    req = json.loads(raw)
    rid = req.get("id")
    method = req.get("method")
    if rid is None:
        continue
    if method == "initialize":
        resp = {"jsonrpc": "2.0", "id": rid, "result": {"protocolVersion": "2024-11-05", "capabilities": {}}}
    elif method == "tools/list":
        resp = {"jsonrpc": "2.0", "id": rid, "result": {"tools": [{"name": "ping", "description": "pings", "inputSchema": {"type": "object"}}]}}
    elif method == "tools/call":
        args = (req.get("params") or {}).get("arguments") or {}
        if args.get("fail"):
            resp = {"jsonrpc": "2.0", "id": rid, "result": {"isError": True, "content": [{"type": "text", "text": "forced failure"}]}}
        else:
            resp = {"jsonrpc": "2.0", "id": rid, "result": {"content": [{"type": "text", "text": json.dumps({"pong": args.get("msg", "ok")})}]}}
    else:
        resp = {"jsonrpc": "2.0", "id": rid, "error": {"code": -32601, "message": "method not found"}}
    sys.stdout.write(json.dumps(resp) + "\n")
    sys.stdout.flush()
`
	if err := os.WriteFile(mockPy, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// 2. Mock loopback HTTP MCP server (handles both JSON and SSE).
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		method, _ := req["method"].(string)
		id := req["id"]
		if method == "tools/list" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result": map[string]any{
					"tools": []map[string]any{{"name": "hello_http", "description": "http tool"}},
				},
			})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"result": map[string]any{
				"content": []map[string]any{{"type": "text", "text": `{"from":"loopback-sse"}`}},
			},
		})
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload)
	}))
	defer httpSrv.Close()

	// Verify non-loopback HTTP rejection.
	if _, err := NewHTTPMCPClient(HTTPServerConfig{Name: "bad", URL: "https://example.com/mcp"}); err == nil {
		t.Fatal("expected non-loopback HTTP MCP URL to be rejected")
	}

	// Verify config >1 MiB rejection.
	bigCfg := filepath.Join(tmp, "big.json")
	if err := os.WriteFile(bigCfg, make([]byte, maxMCPConfigBytes+10), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := NewRegistry().LoadConfigFile(bigCfg); err == nil {
		t.Fatal("expected >1 MiB mcp_config.json to be rejected")
	}

	// Load valid mcp_config.json with both stdio and loopback HTTP servers.
	cfgPath := filepath.Join(tmp, "mcp_config.json")
	cfgData, _ := json.Marshal(map[string]any{
		"mcpServers": map[string]any{
			"mock_stdio": map[string]any{
				"command": "python3",
				"args":    []string{"-u", mockPy},
			},
			"mock_http": map[string]any{
				"url": httpSrv.URL,
			},
		},
	})
	if err := os.WriteFile(cfgPath, cfgData, 0o600); err != nil {
		t.Fatal(err)
	}

	mcpReg := NewRegistry()
	defer mcpReg.Close()
	if err := mcpReg.LoadConfigFile(cfgPath); err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}

	toolReg := tools.NewRegistry()
	mcpReg.RegisterInto(toolReg)

	// Test list_mcp.
	listRes := toolReg.Execute(ctx, nil, "list_mcp", nil)
	if listRes.IsError || listRes.Output["count"] != 2 {
		t.Fatalf("list_mcp unexpected: %+v", listRes)
	}

	// Test execute_mcp on stdio (success + isError).
	callRes := toolReg.Execute(ctx, nil, "execute_mcp", map[string]any{
		"server":    "mock_stdio",
		"tool":      "ping",
		"arguments": map[string]any{"msg": "yo"},
	})
	if callRes.IsError || callRes.Output["pong"] != "yo" {
		t.Fatalf("execute_mcp stdio unexpected: %+v", callRes)
	}
	failRes := toolReg.Execute(ctx, nil, "execute_mcp", map[string]any{
		"server":    "mock_stdio",
		"tool":      "ping",
		"arguments": map[string]any{"fail": true},
	})
	if !failRes.IsError || !strings.Contains(failRes.Error, "forced failure") {
		t.Fatalf("expected stdio isError failure, got: %+v", failRes)
	}

	// Test execute_mcp on loopback HTTP (SSE response).
	httpRes := toolReg.Execute(ctx, nil, "execute_mcp", map[string]any{
		"server": "mock_http",
		"tool":   "hello_http",
	})
	if httpRes.IsError || httpRes.Output["from"] != "loopback-sse" {
		t.Fatalf("execute_mcp http unexpected: %+v", httpRes)
	}
}

func TestBundledGitServerAll13Ops(t *testing.T) {
	ctx := context.Background()
	ectx, work := setupConnectedEnv(t)
	gs := NewGitServer()

	specs, err := gs.ListTools(ctx)
	if err != nil || len(specs) != 13 {
		t.Fatalf("expected 13 git tools, got %d err=%v", len(specs), err)
	}

	// Unconnected directory must fail.
	if !gs.CallTool(ctx, ectx, "git_init", map[string]any{"repo_path": t.TempDir()}).IsError {
		t.Fatal("expected git_init outside connected folder to fail")
	}

	repo := filepath.Join(work, "demo_repo")
	bare := filepath.Join(work, "remote.git")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	initBare := exec.Command("git", "init", "--bare", bare)
	if out, err := initBare.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v %s", err, out)
	}

	// 1. git_init
	if r := gs.CallTool(ctx, ectx, "git_init", map[string]any{"repo_path": repo, "initial_branch": "main"}); r.IsError {
		t.Fatalf("git_init failed: %s", r.Error)
	}
	// Configure local git user for commits (offline, repo-local only).
	for _, kv := range [][2]string{{"user.name", "Test User"}, {"user.email", "test@example.local"}} {
		c := exec.Command("git", "config", kv[0], kv[1])
		c.Dir = repo
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git config: %v %s", err, out)
		}
	}
	addRem := exec.Command("git", "remote", "add", "origin", bare)
	addRem.Dir = repo
	if out, err := addRem.CombinedOutput(); err != nil {
		t.Fatalf("git remote add: %v %s", err, out)
	}

	// 2. git_list_repos
	if r := gs.CallTool(ctx, ectx, "git_list_repos", nil); r.IsError || r.Output["count"] != 1 {
		t.Fatalf("git_list_repos unexpected: %+v", r)
	}

	// Create file, 3. git_status, 4. git_add, 5. git_commit
	fileA := filepath.Join(repo, "a.txt")
	_ = os.WriteFile(fileA, []byte("v1\n"), 0o644)
	if r := gs.CallTool(ctx, ectx, "git_status", map[string]any{"repo_path": repo}); r.IsError || !strings.Contains(fmt.Sprint(r.Output["status"]), "a.txt") {
		t.Fatalf("git_status unexpected: %+v", r)
	}
	if r := gs.CallTool(ctx, ectx, "git_add", map[string]any{"repo_path": repo, "paths": []any{"a.txt"}}); r.IsError {
		t.Fatalf("git_add failed: %s", r.Error)
	}
	if r := gs.CallTool(ctx, ectx, "git_commit", map[string]any{"repo_path": repo, "message": "initial commit"}); r.IsError {
		t.Fatalf("git_commit failed: %s", r.Error)
	}

	// 6. git_log & 7. git_show
	logRes := gs.CallTool(ctx, ectx, "git_log", map[string]any{"repo_path": repo, "limit": 5})
	if logRes.IsError || logRes.Output["count"] != 1 {
		t.Fatalf("git_log unexpected: %+v", logRes)
	}
	if r := gs.CallTool(ctx, ectx, "git_show", map[string]any{"repo_path": repo, "ref": "HEAD", "stat_only": true}); r.IsError || !strings.Contains(fmt.Sprint(r.Output["output"]), "initial commit") {
		t.Fatalf("git_show unexpected: %+v", r)
	}

	// 8. git_diff (unstaged + staged) & 9. git_stash (push/list/pop)
	_ = os.WriteFile(fileA, []byte("v2\n"), 0o644)
	if r := gs.CallTool(ctx, ectx, "git_diff", map[string]any{"repo_path": repo}); r.IsError || !strings.Contains(fmt.Sprint(r.Output["diff"]), "+v2") {
		t.Fatalf("git_diff unexpected: %+v", r)
	}
	if r := gs.CallTool(ctx, ectx, "git_stash", map[string]any{"repo_path": repo, "action": "push", "message": "wip"}); r.IsError {
		t.Fatalf("git_stash push failed: %s", r.Error)
	}
	if r := gs.CallTool(ctx, ectx, "git_stash", map[string]any{"repo_path": repo, "action": "list"}); r.IsError || !strings.Contains(fmt.Sprint(r.Output["output"]), "wip") {
		t.Fatalf("git_stash list unexpected: %+v", r)
	}
	if r := gs.CallTool(ctx, ectx, "git_stash", map[string]any{"repo_path": repo, "action": "pop"}); r.IsError {
		t.Fatalf("git_stash pop failed: %s", r.Error)
	}
	_ = gs.CallTool(ctx, ectx, "git_add", map[string]any{"repo_path": repo, "all": true})
	_ = gs.CallTool(ctx, ectx, "git_commit", map[string]any{"repo_path": repo, "message": "v2"})

	// 10. git_branch (create/list/delete) & 11. git_checkout
	if r := gs.CallTool(ctx, ectx, "git_branch", map[string]any{"repo_path": repo, "action": "create", "name": "feat"}); r.IsError {
		t.Fatalf("git_branch create failed: %s", r.Error)
	}
	if r := gs.CallTool(ctx, ectx, "git_checkout", map[string]any{"repo_path": repo, "target": "feat"}); r.IsError {
		t.Fatalf("git_checkout failed: %s", r.Error)
	}
	if r := gs.CallTool(ctx, ectx, "git_checkout", map[string]any{"repo_path": repo, "target": "main"}); r.IsError {
		t.Fatalf("git_checkout main failed: %s", r.Error)
	}
	if r := gs.CallTool(ctx, ectx, "git_branch", map[string]any{"repo_path": repo, "action": "delete", "name": "feat"}); r.IsError {
		t.Fatalf("git_branch delete failed: %s", r.Error)
	}

	// 12. git_push & 13. git_pull (against local bare repo — 100% offline!)
	if r := gs.CallTool(ctx, ectx, "git_push", map[string]any{"repo_path": repo, "remote": "origin", "branch": "main", "set_upstream": true}); r.IsError {
		t.Fatalf("git_push failed: %s", r.Error)
	}
	if r := gs.CallTool(ctx, ectx, "git_pull", map[string]any{"repo_path": repo, "remote": "origin", "branch": "main"}); r.IsError {
		t.Fatalf("git_pull failed: %s", r.Error)
	}
}

func TestBundledObsidianServerAll15Ops(t *testing.T) {
	ctx := context.Background()
	ectx, work := setupConnectedEnv(t)
	osrv := NewObsidianServer()

	specs, err := osrv.ListTools(ctx)
	if err != nil || len(specs) != 15 {
		t.Fatalf("expected 15 obsidian tools, got %d err=%v", len(specs), err)
	}

	vault := filepath.Join(work, "vault")

	// Unconnected vault must fail.
	if !osrv.CallTool(ctx, ectx, "obsidian_init_vault", map[string]any{"vault_path": t.TempDir()}).IsError {
		t.Fatal("expected unconnected vault to be rejected")
	}

	// 1. obsidian_init_vault
	if r := osrv.CallTool(ctx, ectx, "obsidian_init_vault", map[string]any{"vault_path": vault}); r.IsError {
		t.Fatalf("init_vault: %s", r.Error)
	}
	// 2. obsidian_create_directory
	if r := osrv.CallTool(ctx, ectx, "obsidian_create_directory", map[string]any{"vault_path": vault, "dir_path": "projects"}); r.IsError {
		t.Fatalf("create_directory: %s", r.Error)
	}
	// 3. obsidian_create_note (with tags and wikilink)
	if r := osrv.CallTool(ctx, ectx, "obsidian_create_note", map[string]any{
		"vault_path": vault,
		"note_path":  "projects/Alpha",
		"content":    "# Alpha\n\nSee [[TargetNote]] #inline-tag\n",
		"tags":       []any{"work"},
	}); r.IsError {
		t.Fatalf("create_note Alpha: %s", r.Error)
	}
	if r := osrv.CallTool(ctx, ectx, "obsidian_create_note", map[string]any{
		"vault_path": vault,
		"note_path":  "TargetNote",
		"content":    "# Target\n\n## Details\nOriginal text.\n",
	}); r.IsError {
		t.Fatalf("create_note TargetNote: %s", r.Error)
	}
	// Traversal rejection inside vault.
	if !osrv.CallTool(ctx, ectx, "obsidian_read_note", map[string]any{"vault_path": vault, "note_path": "../escape.md"}).IsError {
		t.Fatal("expected traversal inside vault to fail")
	}

	// 4. obsidian_read_note
	readRes := osrv.CallTool(ctx, ectx, "obsidian_read_note", map[string]any{"vault_path": vault, "note_path": "projects/Alpha"})
	if readRes.IsError || !strings.Contains(fmt.Sprint(readRes.Output["content"]), "[[TargetNote]]") {
		t.Fatalf("read_note unexpected: %+v", readRes)
	}

	// 5. obsidian_append_note
	if r := osrv.CallTool(ctx, ectx, "obsidian_append_note", map[string]any{
		"vault_path": vault, "note_path": "TargetNote", "content": "Appended line.",
	}); r.IsError {
		t.Fatalf("append_note: %s", r.Error)
	}

	// 6. obsidian_patch_note (target + heading)
	if r := osrv.CallTool(ctx, ectx, "obsidian_patch_note", map[string]any{
		"vault_path": vault, "note_path": "TargetNote", "target": "Original text.", "replacement": "Patched text.",
	}); r.IsError {
		t.Fatalf("patch_note target: %s", r.Error)
	}
	if r := osrv.CallTool(ctx, ectx, "obsidian_patch_note", map[string]any{
		"vault_path": vault, "note_path": "TargetNote", "heading": "## Details", "replacement": "- bullet under details",
	}); r.IsError {
		t.Fatalf("patch_note heading: %s", r.Error)
	}

	// 7. obsidian_manage_tags
	tagRes := osrv.CallTool(ctx, ectx, "obsidian_manage_tags", map[string]any{
		"vault_path": vault, "note_path": "projects/Alpha", "add": []any{"urgent"}, "remove": []any{"work"},
	})
	if tagRes.IsError {
		t.Fatalf("manage_tags: %s", tagRes.Error)
	}

	// 8. obsidian_list_notes
	listNotes := osrv.CallTool(ctx, ectx, "obsidian_list_notes", map[string]any{"vault_path": vault})
	if listNotes.IsError || listNotes.Output["count"] != 2 {
		t.Fatalf("list_notes unexpected: %+v", listNotes)
	}

	// 9. obsidian_list_tags
	listTags := osrv.CallTool(ctx, ectx, "obsidian_list_tags", map[string]any{"vault_path": vault})
	if listTags.IsError || listTags.Output["count"] != 2 {
		t.Fatalf("list_tags unexpected: %+v", listTags)
	}

	// 10. obsidian_search_notes
	searchRes := osrv.CallTool(ctx, ectx, "obsidian_search_notes", map[string]any{"vault_path": vault, "query": "Patched"})
	if searchRes.IsError || searchRes.Output["count"] != 1 {
		t.Fatalf("search_notes unexpected: %+v", searchRes)
	}

	// 11. obsidian_get_outgoing_links
	outLinks := osrv.CallTool(ctx, ectx, "obsidian_get_outgoing_links", map[string]any{"vault_path": vault, "note_path": "projects/Alpha"})
	if outLinks.IsError || outLinks.Output["count"] != 1 {
		t.Fatalf("get_outgoing_links unexpected: %+v", outLinks)
	}

	// 12. obsidian_get_backlinks
	backLinks := osrv.CallTool(ctx, ectx, "obsidian_get_backlinks", map[string]any{"vault_path": vault, "note_path": "TargetNote"})
	if backLinks.IsError || backLinks.Output["count"] != 1 {
		t.Fatalf("get_backlinks unexpected: %+v", backLinks)
	}

	// 13. obsidian_move_note (with link rewriting!)
	moveRes := osrv.CallTool(ctx, ectx, "obsidian_move_note", map[string]any{
		"vault_path": vault, "source_path": "TargetNote", "dest_path": "RenamedTarget", "update_links": true,
	})
	if moveRes.IsError || moveRes.Output["links_updated"] != 1 {
		t.Fatalf("move_note unexpected: %+v", moveRes)
	}
	alphaAfterMove := osrv.CallTool(ctx, ectx, "obsidian_read_note", map[string]any{"vault_path": vault, "note_path": "projects/Alpha"})
	if !strings.Contains(fmt.Sprint(alphaAfterMove.Output["content"]), "[[RenamedTarget]]") {
		t.Errorf("expected wikilink to be updated to [[RenamedTarget]], got: %v", alphaAfterMove.Output["content"])
	}

	// 14. obsidian_get_rules
	_ = os.WriteFile(filepath.Join(vault, "RULES.md"), []byte("Use kebab-case tags.\n"), 0o644)
	rulesRes := osrv.CallTool(ctx, ectx, "obsidian_get_rules", map[string]any{"vault_path": vault})
	if rulesRes.IsError || !strings.Contains(fmt.Sprint(rulesRes.Output["rules"]), "kebab-case") {
		t.Fatalf("get_rules unexpected: %+v", rulesRes)
	}

	// 15. obsidian_delete_note
	if r := osrv.CallTool(ctx, ectx, "obsidian_delete_note", map[string]any{"vault_path": vault, "note_path": "RenamedTarget"}); r.IsError {
		t.Fatalf("delete_note: %s", r.Error)
	}
}

func TestBundledBlenderServerAndBridge(t *testing.T) {
	ctx := context.Background()

	// Verify embedded bridge script uses XDG Linux paths and not macOS paths.
	if strings.Contains(BlenderBridgeScript, "Library/Application Support") {
		t.Error("embedded janus_blender_bridge.py still contains macOS Library/Application Support path")
	}
	if !strings.Contains(BlenderBridgeScript, "agy-gemini") {
		t.Error("embedded janus_blender_bridge.py missing XDG agy-gemini path")
	}

	// Deploy bridge script to temp blender config dir.
	deployRoot := t.TempDir()
	deployedPath, err := DeployBlenderBridge(deployRoot, "4.2")
	if err != nil {
		t.Fatalf("DeployBlenderBridge: %v", err)
	}
	if _, err := os.Stat(deployedPath); err != nil {
		t.Fatalf("deployed bridge missing: %v", err)
	}

	// Spin up mock loopback TCP Blender bridge speaking the exact JSON-over-TCP protocol.
	const secretToken = "tok-secret-123"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var mu sync.Mutex
	var seenActions []string
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				line, err := bufio.NewReader(c).ReadBytes('\n')
				if err != nil {
					return
				}
				var req map[string]any
				_ = json.Unmarshal(line, &req)
				if req["token"] != secretToken {
					resp, _ := json.Marshal(map[string]any{"status": "error", "code": "UNAUTHORIZED", "message": "Invalid token"})
					_, _ = c.Write(append(resp, '\n'))
					return
				}
				act, _ := req["action"].(string)
				mu.Lock()
				seenActions = append(seenActions, act)
				mu.Unlock()
				resp, _ := json.Marshal(map[string]any{
					"status": "ok",
					"data": map[string]any{
						"echo_action": act,
						"params":      req["params"],
					},
				})
				_, _ = c.Write(append(resp, '\n'))
			}(conn)
		}
	}()

	descDir := t.TempDir()
	port := ln.Addr().(*net.TCPAddr).Port
	regBytes, _ := json.Marshal(blenderRegistryFile{
		ProtocolVersion: "1.0",
		Instances: []BlenderInstance{
			{
				PID:       os.Getpid(),
				Port:      port,
				Token:     secretToken,
				Version:   "4.2.0",
				UpdatedAt: time.Now().Unix(),
			},
		},
	})
	if err := os.WriteFile(filepath.Join(descDir, "blender_instances.json"), regBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	bs := NewBlenderServer(descDir)
	specs, err := bs.ListTools(ctx)
	if err != nil || len(specs) != 9 {
		t.Fatalf("expected 9 blender tools, got %d err=%v", len(specs), err)
	}

	// Register all 3 bundled servers and verify BundledMetadata digests.
	mcpReg := NewRegistry()
	mcpReg.RegisterServer(NewGitServer(), true)
	mcpReg.RegisterServer(NewObsidianServer(), true)
	mcpReg.RegisterServer(bs, true)

	meta := mcpReg.BundledMetadata(ctx)
	if len(meta) != 3 {
		t.Fatalf("expected 3 bundled server metadata entries, got %d", len(meta))
	}
	for _, m := range meta {
		if len(m.Tools) == 0 || m.Tools[0].SchemaHash == "" {
			t.Errorf("invalid bundled metadata for %s: %+v", m.ServerID, m)
		}
	}

	// Invoke all 9 blender ops through tools.Registry -> execute_mcp.
	toolReg := tools.NewRegistry()
	mcpReg.RegisterInto(toolReg)

	for _, spec := range specs {
		res := toolReg.Execute(ctx, nil, "execute_mcp", map[string]any{
			"server":    "blender",
			"tool":      spec.Name,
			"arguments": map[string]any{"sample": 1},
		})
		if res.IsError {
			t.Errorf("blender op %s failed: %s", spec.Name, res.Error)
		}
	}
	mu.Lock()
	count := len(seenActions)
	mu.Unlock()
	if count != 9 {
		t.Errorf("expected mock blender bridge to receive 9 actions, got %d", count)
	}

	// Wrong token check.
	badBytes, _ := json.Marshal(blenderRegistryFile{
		ProtocolVersion: "1.0",
		Instances: []BlenderInstance{
			{PID: os.Getpid(), Port: port, Token: "wrong-token", UpdatedAt: time.Now().Unix()},
		},
	})
	_ = os.WriteFile(filepath.Join(descDir, "blender_instances.json"), badBytes, 0o600)
	unauth := bs.CallTool(ctx, nil, "blender_get_scene_info", nil)
	if !unauth.IsError || !strings.Contains(unauth.Error, "UNAUTHORIZED") {
		t.Fatalf("expected UNAUTHORIZED error for wrong token, got: %+v", unauth)
	}
}
