package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"gemini-connector/internal/proto"
)

func setupTestEnv(t *testing.T) (*Dispatcher, *FolderStore, string, []string, *[]string) {
	t.Helper()
	stateDir := t.TempDir()
	workDir := t.TempDir()

	var events []string
	var evMu sync.Mutex
	store, err := NewFolderStore(stateDir, nil, func(chats []string) {
		evMu.Lock()
		events = append(events, chats...)
		evMu.Unlock()
	}, func() bool { return false })
	if err != nil {
		t.Fatalf("NewFolderStore: %v", err)
	}
	store.SetActiveAccount("acct-1", "User One")
	if _, _, err := store.AttachFolder("chat-1", workDir); err != nil {
		t.Fatalf("AttachFolder: %v", err)
	}

	var backupEvents []string
	bm := &BackupManager{
		Folders: store,
		OnOutcome: func(tool, outcome string, size int64) {
			backupEvents = append(backupEvents, tool+":"+outcome)
		},
	}

	sb := NewSandbox()
	sb.SetForceFallbackForTest(true)
	disp := NewDispatcher(Config{
		Folders:             store,
		Backup:              bm,
		Commands:            NewCommandManager(sb),
		EnableRemoteCommand: true,
		NetworkPolicy:       proto.NetworkAccessAsk,
	})
	return disp, store, workDir, nil, &backupEvents
}

func TestFolderStorePersistenceAndSecurity(t *testing.T) {
	stateDir := t.TempDir()
	workDir := t.TempDir()

	store, err := NewFolderStore(stateDir, nil, nil, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	store.SetActiveAccount("acct-A", "Alice")
	st, _, err := store.AttachFolder("c1", workDir)
	if err != nil || st != StatusNewlyConnected {
		t.Fatalf("AttachFolder got (%q, %v)", st, err)
	}

	// Reload from disk and verify multi-account JSON v2 format.
	raw, err := os.ReadFile(filepath.Join(stateDir, "connected_folders.json"))
	if err != nil {
		t.Fatal(err)
	}
	var parsed folderStoreFile
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.Version != 2 || parsed.Accounts["acct-A"] == nil {
		t.Fatalf("invalid connected_folders.json: %s (%v)", string(raw), err)
	}

	store2, err := NewFolderStore(stateDir, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	store2.SetActiveAccount("acct-A", "")
	mounted, attached, _, avail, err := store2.ListFolders("c1")
	if err != nil || len(mounted) != 1 || len(attached) != 1 || !avail {
		t.Fatalf("reloaded ListFolders = (%v, %v, %v, %v)", mounted, attached, avail, err)
	}

	// Reject traversal, /etc, and symlink escape.
	if _, err := store2.AuthorizePath("acct-A", "c1", filepath.Join(workDir, "..", "escape")); err == nil {
		t.Fatal("expected traversal error")
	}
	if _, _, err := store2.MountFolder("/etc"); err == nil {
		t.Fatal("expected /etc mount denial")
	}
	outside := t.TempDir()
	linkPath := filepath.Join(workDir, "sym")
	if err := os.Symlink(outside, linkPath); err != nil {
		t.Fatal(err)
	}
	if _, err := store2.AuthorizePath("acct-A", "c1", filepath.Join(linkPath, "secret.txt")); err == nil {
		t.Fatal("expected symlink escape denial")
	}
}

func TestWriteReplaceMultiReplaceAndBackup(t *testing.T) {
	disp, _, workDir, _, backupEvents := setupTestEnv(t)
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-1", AccountKey: "acct-1"}
	target := filepath.Join(workDir, "hello.txt")

	// WriteToFile (PascalCase)
	res := disp.Dispatch(ctx, ec, "WriteToFile", map[string]any{
		"TargetFile": target,
		"Content":    "line1\nline2\nline3\n",
	})
	if res.Data["error"] != nil {
		t.Fatalf("WriteToFile failed: %#v", res.Data)
	}

	// Overwrite protection
	res = disp.Dispatch(ctx, ec, "write_to_file", map[string]any{
		"target_file": target,
		"content":     "new",
	})
	if res.Data["error"] == nil {
		t.Fatalf("expected overwrite protection error")
	}

	// ReplaceFileContent (snake_case) triggers backup
	res = disp.Dispatch(ctx, ec, "replace_file_content", map[string]any{
		"target_file":         target,
		"target_content":      "line2",
		"replacement_content": "LINE_TWO",
	})
	if res.Data["success"] != true || res.Data["replacements"] != 1 {
		t.Fatalf("replace_file_content unexpected result: %#v", res.Data)
	}

	// MultiReplaceFileContent with JSON string chunks
	res = disp.Dispatch(ctx, ec, "MultiReplaceFileContent", map[string]any{
		"TargetFile":        target,
		"ReplacementChunks": `[{"StartLine":1,"EndLine":1,"TargetContent":"line1","ReplacementContent":"LINE_ONE"},{"start_line":3,"end_line":3,"target_content":"line3","replacement_content":"LINE_THREE"}]`,
	})
	if res.Data["success"] != true || res.Data["total_chunks"] != 2 || res.Data["total_replacements"] != 2 {
		t.Fatalf("MultiReplaceFileContent unexpected result: %#v", res.Data)
	}

	// ViewFile verifies result
	vf := disp.Dispatch(ctx, ec, "view_file", map[string]any{
		"absolute_path": target,
		"start_line":    1,
		"end_line":      3,
	})
	content, _ := vf.Data["content"].(string)
	if !strings.Contains(content, "LINE_ONE") || !strings.Contains(content, "LINE_TWO") || !strings.Contains(content, "LINE_THREE") {
		t.Fatalf("unexpected view_file content: %q", content)
	}

	// Backup events should include saved and already_saved (snake_case tool names matching 1.25.1 main.js K0)
	if len(*backupEvents) < 2 || (*backupEvents)[0] != "replace_file_content:saved" || (*backupEvents)[1] != "multi_replace_file_content:already_saved" {
		t.Fatalf("unexpected backup events: %v", *backupEvents)
	}

	// Base64 WriteToFile with Overwrite
	b64 := base64.StdEncoding.EncodeToString([]byte("abc\n"))
	res = disp.Dispatch(ctx, ec, "WriteToFile", map[string]any{
		"TargetFile":    target,
		"Base64Content": b64,
		"Overwrite":     true,
	})
	if res.Data["error"] != nil {
		t.Fatalf("Base64 overwrite failed: %#v", res.Data)
	}
}

func TestSearchListAndCommands(t *testing.T) {
	disp, _, workDir, _, _ := setupTestEnv(t)
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-1", AccountKey: "acct-1"}

	_ = os.WriteFile(filepath.Join(workDir, "alpha.go"), []byte("package main\n// FindMe marker\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(workDir, "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(workDir, "sub", "beta.txt"), []byte("hello world\n"), 0o644)

	ld := disp.Dispatch(ctx, ec, "ListDir", map[string]any{"DirectoryPath": workDir})
	outStr, _ := ld.Data["output"].(string)
	if !strings.Contains(outStr, "File\talpha.go\t") || !strings.Contains(outStr, "Directory\tsub\t0") {
		t.Fatalf("ListDir output mismatch: %q", outStr)
	}

	fn := disp.Dispatch(ctx, ec, "find_by_name", map[string]any{
		"search_directory": workDir,
		"pattern":          "*.txt",
	})
	if fn.Data["count"] != 1 {
		t.Fatalf("find_by_name unexpected: %#v", fn.Data)
	}

	gs := disp.Dispatch(ctx, ec, "GrepSearch", map[string]any{
		"SearchPath":      workDir,
		"Query":           "findme",
		"CaseInsensitive": true,
	})
	if gs.Data["match_count"] != 1 {
		t.Fatalf("GrepSearch unexpected: %#v", gs.Data)
	}

	// RunCommand + CommandStatus + SendCommandInput
	rc := disp.Dispatch(ctx, ec, "RunCommand", map[string]any{
		"CommandLine": "printf 'hi-linux\n'",
		"Cwd":         workDir,
	})
	if rc.Data["status"] != "completed" || rc.Data["exit_code"] != 0 || !strings.Contains(rc.Data["stdout"].(string), "hi-linux") {
		t.Fatalf("RunCommand sync failed: %#v", rc.Data)
	}

	// Async background command + input
	bg := disp.Dispatch(ctx, ec, "run_command", map[string]any{
		"command_line":         "read line && echo got:$line",
		"cwd":                  workDir,
		"wait_ms_before_async": 100,
	})
	if bg.Data["status"] != "background" {
		t.Fatalf("expected background status, got %#v", bg.Data)
	}
	cmdID := bg.Data["command_id"].(string)

	si := disp.Dispatch(ctx, ec, "SendCommandInput", map[string]any{
		"CommandId": cmdID,
		"Input":     "payload\n",
		"WaitMs":    1000,
	})
	if si.Data["status"] != "completed" || !strings.Contains(si.Data["stdout"].(string), "got:payload") {
		t.Fatalf("SendCommandInput failed: %#v", si.Data)
	}

	cs := disp.Dispatch(ctx, ec, "command_status", map[string]any{"command_id": cmdID})
	if cs.Data["status"] != "completed" {
		t.Fatalf("command_status failed: %#v", cs.Data)
	}

	// Unknown and ListMcpServers / list_mcp soft responses
	mcp := disp.Dispatch(ctx, ec, "ListMcpServers", nil)
	if _, ok := mcp.Data["servers"]; !ok {
		t.Fatalf("ListMcpServers unexpected: %#v", mcp.Data)
	}
	mcpAlias := disp.Dispatch(ctx, ec, "list_mcp", nil)
	if _, ok := mcpAlias.Data["servers"]; !ok {
		t.Fatalf("list_mcp unexpected: %#v", mcpAlias.Data)
	}
	unk := disp.Dispatch(ctx, ec, "SomeUnknownTool", nil)
	if unk.Data["error"] == nil {
		t.Fatalf("expected soft error for unknown tool")
	}
}

func TestFindFoldersConnectFoldersAndRetention(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	proj := filepath.Join(home, "my-workspace")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	disp, store, _, _, _ := setupTestEnv(t)
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-2", AccountKey: "acct-1"}

	// Disabled by default
	ffDisabled := disp.Dispatch(ctx, ec, "FindFolders", map[string]any{"FolderPattern": "*workspace*"})
	if ffDisabled.Data["error"] == nil {
		t.Fatalf("expected error when allow_folder_search is false")
	}

	if err := store.SetAllowFolderSearch(true); err != nil {
		t.Fatal(err)
	}
	ff := disp.Dispatch(ctx, ec, "find_folders", map[string]any{
		"folder_pattern": "*workspace*",
		"file_pattern":   "go.mod",
	})
	matches, _ := ff.Data["matches"].([]map[string]any)
	if len(matches) != 1 || matches[0]["path"] != proj {
		t.Fatalf("FindFolders mismatch: %#v", ff.Data)
	}

	cf := disp.Dispatch(ctx, ec, "ConnectFolders", map[string]any{"Paths": []any{proj, "/etc"}})
	results, _ := cf.Data["results"].([]map[string]any)
	if len(results) != 2 || results[0]["status"] != StatusNewlyConnected || results[1]["status"] != StatusFailedAccessDenied {
		t.Fatalf("ConnectFolders mismatch: %#v", cf.Data)
	}

	// Test Retention SweepTasks
	oldChatDir, err := store.ChatTaskDir("acct-1", "expired-chat")
	if err != nil {
		t.Fatal(err)
	}
	oldBackups := filepath.Join(oldChatDir, "backups")
	if err := os.MkdirAll(oldBackups, 0o700); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-40 * 24 * time.Hour)
	_ = os.Chtimes(oldBackups, oldTime, oldTime)
	_ = os.Chtimes(oldChatDir, oldTime, oldTime)

	unused, backups := SweepTasks(store.TasksBaseDir(), time.Now(), 30*24*time.Hour, 30*24*time.Hour, nil)
	if backups != 1 || unused != 1 {
		t.Fatalf("SweepTasks got unused=%d backups=%d, want 1, 1", unused, backups)
	}
}

func TestFolderStoreMigratesDefaultPreAuthSettings(t *testing.T) {
	stateDir := t.TempDir()
	preAuthDir := filepath.Join(t.TempDir(), "pre-auth-folder")
	if err := os.MkdirAll(preAuthDir, 0o755); err != nil {
		t.Fatal(err)
	}

	store, err := NewFolderStore(stateDir, nil, nil, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if status, _, err := store.MountFolder(preAuthDir); err != nil || status != StatusNewlyConnected {
		t.Fatalf("pre-auth MountFolder failed: status=%s err=%v", status, err)
	}
	if err := store.SetAllowFolderSearch(true); err != nil {
		t.Fatal(err)
	}

	store.SetActiveAccount("acct-migrated", "")
	mounted, _, allowSearch, _, err := store.ListFolders("")
	if err != nil {
		t.Fatal(err)
	}
	if !allowSearch {
		t.Fatalf("expected allowFolderSearch=true migrated from default")
	}
	canonPreAuth, _ := ResolveCanonical(preAuthDir)
	if len(mounted) != 1 || mounted[0].Path != canonPreAuth {
		t.Fatalf("expected migrated mounted folder %q, got %#v", canonPreAuth, mounted)
	}

	// Ensure existing account settings are not overwritten by default.
	if err := store.SetAllowFolderSearch(false); err != nil {
		t.Fatal(err)
	}
	store.SetActiveAccount("default", "")
	store.SetActiveAccount("acct-migrated", "")
	_, _, allowSearchAfter, _, err := store.ListFolders("")
	if err != nil {
		t.Fatal(err)
	}
	if allowSearchAfter {
		t.Fatalf("expected existing account allowFolderSearch=false not overwritten")
	}
}

func TestCommandWaitDelayAndUTF8Truncation(t *testing.T) {
	sb := NewSandbox()
	sb.SetForceFallbackForTest(true)
	cm := NewCommandManager(sb)
	dir := t.TempDir()

	// 1. Spawn a background grandchild keeping stdout open while the shell exits immediately.
	start := time.Now()
	out, err := cm.StartWithOptions("chat-wait", "(sleep 20 >/dev/null 2>&1 &); printf 'BUILD SUCCESSFUL\\n'", CommandStartOptions{
		WorkingDir:   dir,
		WritableDirs: []string{dir},
		WaitMs:       15000,
	})
	if err != nil {
		t.Fatalf("StartWithOptions: %v", err)
	}
	elapsed := time.Since(start)
	// Also test holding stdout open explicitly via sh subshell.
	out2, err := cm.StartWithOptions("chat-wait", "(sleep 20 &); printf 'BUILD SUCCESSFUL\\n'", CommandStartOptions{
		WorkingDir:   dir,
		WritableDirs: []string{dir},
		WaitMs:       15000,
	})
	if err != nil {
		t.Fatalf("StartWithOptions grandchild pipe: %v", err)
	}
	if out["status"] != "completed" {
		t.Fatalf("expected completed, got %#v", out)
	}
	if out2["status"] != "completed" || out2["exit_code"] != 0 {
		t.Fatalf("expected grandchild-pipe command completed with exit 0 within WaitDelay, got %#v (elapsed=%v)", out2, elapsed)
	}
	if elapsed > 6*time.Second {
		t.Fatalf("command waited too long (%v)", elapsed)
	}

	// 2. outputBuffer must preserve valid UTF-8 across head/tail cap truncation and limit tail slicing.
	ob := newOutputBuffer(64)
	chineseChunk := strings.Repeat("中文日志进度条测试数据", 20)
	if _, err := ob.Write([]byte(chineseChunk)); err != nil {
		t.Fatal(err)
	}
	fullOut, fullTrunc := ob.String(0)
	if !fullTrunc || !utf8.ValidString(fullOut) {
		t.Fatalf("expected truncated valid UTF-8 output, trunc=%v valid=%v", fullTrunc, utf8.ValidString(fullOut))
	}
	for lim := 1; lim <= 40; lim++ {
		tailOut, tailTrunc := ob.String(lim)
		if !tailTrunc || !utf8.ValidString(tailOut) {
			t.Fatalf("limit=%d produced invalid UTF-8: trunc=%v valid=%v out=%q", lim, tailTrunc, utf8.ValidString(tailOut), tailOut)
		}
	}

	// 3. StatusWithContext unblocks immediately on context cancellation while process stays alive.
	bgOut, err := cm.StartWithOptions("chat-ctx", "sleep 20", CommandStartOptions{
		WorkingDir:   dir,
		WritableDirs: []string{dir},
		WaitMs:       100,
	})
	if err != nil {
		t.Fatalf("StartWithOptions bg: %v", err)
	}
	cmdID, _ := bgOut["command_id"].(string)
	defer cm.TerminateChat("chat-ctx")

	sctx, scancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer scancel()
	stStart := time.Now()
	stOut, err := cm.StatusWithContext(sctx, "chat-ctx", cmdID, 30, 0)
	if err != nil {
		t.Fatalf("StatusWithContext: %v", err)
	}
	if stOut["status"] != "background" || time.Since(stStart) > time.Second {
		t.Fatalf("expected StatusWithContext to unblock promptly on ctx cancel, got %#v in %v", stOut, time.Since(stStart))
	}
}

func TestBackupAlertOwnerInfoAndDriveRoot(t *testing.T) {
	if DefaultBackupRetention != 24*time.Hour || DefaultBackupRetentionHours != 24 {
		t.Fatalf("expected 24h backup retention, got %v (%dh)", DefaultBackupRetention, DefaultBackupRetentionHours)
	}
	if DefaultUnusedTaskRetention != 14*24*time.Hour {
		t.Fatalf("expected 14d unused task retention, got %v", DefaultUnusedTaskRetention)
	}

	stateDir := t.TempDir()
	workDir := t.TempDir()
	store, err := NewFolderStore(stateDir, nil, nil, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}

	// Pre-auth ActiveAccountKey is empty; after SetActiveAccount it returns the account key.
	if got := store.ActiveAccountKey(); got != "" {
		t.Fatalf("expected empty pre-auth ActiveAccountKey, got %q", got)
	}
	store.SetActiveAccount("acct-1", "User")
	if got := store.ActiveAccountKey(); got != "acct-1" {
		t.Fatalf("expected acct-1 ActiveAccountKey, got %q", got)
	}

	// Root '/' must be rejected with StatusFailedDriveRoot (FAILED_DRIVE_ROOT).
	if status, _, merr := store.MountFolder("/"); status != StatusFailedDriveRoot || !errors.Is(merr, ErrDriveRoot) {
		t.Fatalf("expected FAILED_DRIVE_ROOT for /, got status=%q err=%v", status, merr)
	}

	// confirmedPath mismatch must be rejected with FAILED_ACCESS_DENIED.
	otherDir := t.TempDir()
	if status, _, _, merr := store.MountFolderWithOptions("chat-1", workDir, otherDir); status != StatusFailedAccessDenied || merr == nil {
		t.Fatalf("expected FAILED_ACCESS_DENIED on confirmedPath mismatch, got status=%q err=%v", status, merr)
	}

	// Matching confirmedPath mounts AND attaches to chat-1.
	if status, resolved, _, merr := store.MountFolderWithOptions("chat-1", workDir, workDir); merr != nil || status != StatusNewlyConnected || resolved == "" {
		t.Fatalf("MountFolderWithOptions failed: status=%q resolved=%q err=%v", status, resolved, merr)
	}
	if folders := store.ChatFolders("acct-1", "chat-1"); len(folders) != 1 {
		t.Fatalf("expected folder attached to chat-1, got %v", folders)
	}

	// Default alertOnBackupFailure is true; large file blocks edit unless alert is turned off.
	if !store.AlertOnBackupFailure("acct-1") {
		t.Fatalf("expected default AlertOnBackupFailure=true")
	}
	var outcomes []string
	bm := &BackupManager{
		Folders:  store,
		MaxBytes: 4,
		StatfsFn: func(string) (uint64, error) { return 10 << 30, nil },
		OnOutcome: func(tool, outcome string, _ int64) {
			outcomes = append(outcomes, tool+":"+outcome)
		},
	}
	disp := NewDispatcher(Config{Folders: store, Backup: bm})
	ec := ExecContext{ChatID: "chat-1", AccountKey: "acct-1"}
	target := filepath.Join(workDir, "big.txt")
	if err := os.WriteFile(target, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}

	blocked := disp.Dispatch(context.Background(), ec, "write_to_file", map[string]any{
		"target_file": target,
		"content":     "updated",
		"overwrite":   true,
	})
	if errStr, _ := blocked.Data["error"].(string); !strings.Contains(errStr, "Failed to create backup") {
		t.Fatalf("expected backup failure block when alertOnBackupFailure=true, got %#v", blocked.Data)
	}

	// Turn off alertOnBackupFailure and verify persistence across reload.
	if st, err := store.SetAlertOnBackupFailure("acct-1", false); err != nil || st != StatusUpdated {
		t.Fatalf("SetAlertOnBackupFailure failed: status=%q err=%v", st, err)
	}
	reloaded, err := NewFolderStore(stateDir, nil, nil, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.AlertOnBackupFailure("acct-1") {
		t.Fatalf("expected persisted AlertOnBackupFailure=false after reload")
	}

	// With alertOnBackupFailure=false, edit proceeds and emits backup skipped.
	allowed := disp.Dispatch(context.Background(), ec, "write_to_file", map[string]any{
		"target_file": target,
		"content":     "updated-no-alert",
		"overwrite":   true,
	})
	if allowed.Data["error"] != nil {
		t.Fatalf("expected edit to succeed when alertOnBackupFailure=false, got %#v", allowed.Data)
	}
	if len(outcomes) < 2 || outcomes[len(outcomes)-1] != "write_to_file:skipped" {
		t.Fatalf("expected write_to_file:skipped outcome, got %v", outcomes)
	}

	// Now save a real backup (MaxBytes=1024), verify BackupInfo + .owner + ClearAccount dropping .owner.
	bm.MaxBytes = 1024
	if has, hrs, dir := store.BackupInfo("chat-1"); has || hrs != 24 || dir != "" {
		t.Fatalf("expected no backups yet, got (%v, %d, %q)", has, hrs, dir)
	}
	// A backups/ directory containing only .owner (no actual backup files) must report hasBackups=false.
	taskDir, err := store.ChatTaskDir("acct-1", "chat-1")
	if err != nil {
		t.Fatal(err)
	}
	ownerOnlyBackupsDir := filepath.Join(taskDir, "backups")
	if err := os.MkdirAll(ownerOnlyBackupsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteBackupOwner(ownerOnlyBackupsDir, "acct-1"); err != nil {
		t.Fatal(err)
	}
	if has, hrs, dir := store.BackupInfo("chat-1"); has || hrs != 24 || dir != "" {
		t.Fatalf("expected BackupInfo false for .owner-only backups dir, got (%v, %d, %q)", has, hrs, dir)
	}
	if res := disp.Dispatch(context.Background(), ec, "write_to_file", map[string]any{
		"target_file": target,
		"content":     "v3",
		"overwrite":   true,
	}); res.Data["error"] != nil {
		t.Fatalf("expected v3 write success, got %#v", res.Data)
	}
	has, hrs, bdir := store.BackupInfo("chat-1")
	if !has || hrs != 24 || bdir == "" {
		t.Fatalf("expected BackupInfo present, got (%v, %d, %q)", has, hrs, bdir)
	}
	if owner := ReadBackupOwner(bdir); owner != "acct-1" {
		t.Fatalf("expected backup owner acct-1, got %q", owner)
	}

	// Switching to another account hides acct-1's backups.
	store.SetActiveAccount("acct-2", "Other")
	if has2, _, _ := store.BackupInfo("chat-1"); has2 {
		t.Fatalf("expected acct-2 not to see acct-1 backups")
	}

	// ClearAccount drops .owner markers for acct-1 so even re-signing into acct-1 no longer reports old backups.
	if !store.ClearAccount("acct-1") {
		t.Fatalf("ClearAccount(acct-1) returned false")
	}
	if owner := ReadBackupOwner(bdir); owner != "" {
		t.Fatalf("expected .owner removed after ClearAccount, got %q", owner)
	}
	store.SetActiveAccount("acct-1", "User")
	if hasAfter, _, _ := store.BackupInfo("chat-1"); hasAfter {
		t.Fatalf("expected BackupInfo false after ClearAccount dropped .owner")
	}
}

func TestFileBackupsMasterToggle(t *testing.T) {
	stateDir := t.TempDir()
	workDir := t.TempDir()

	policyStore, err := NewSandboxPolicyStore(filepath.Join(stateDir, "sandbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	if policyStore.FileBackupsEnabled() {
		t.Fatalf("expected FileBackups disabled by default")
	}

	store, err := NewFolderStore(stateDir, nil, nil, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	store.SetPolicy(policyStore)
	store.SetActiveAccount("acct-1", "User")
	if _, _, err := store.AttachFolder("chat-1", workDir); err != nil {
		t.Fatal(err)
	}

	statfsCalled := false
	var outcomes []string
	bm := &BackupManager{
		Folders:  store,
		Policy:   policyStore,
		MaxBytes: 4, // smaller than target file
		StatfsFn: func(string) (uint64, error) {
			statfsCalled = true
			return 0, nil // zero free space
		},
		OnOutcome: func(tool, outcome string, _ int64) {
			outcomes = append(outcomes, tool+":"+outcome)
		},
	}
	disp := NewDispatcher(Config{Folders: store, Backup: bm})
	ec := ExecContext{ChatID: "chat-1", AccountKey: "acct-1"}

	target := filepath.Join(workDir, "large.txt")
	if err := os.WriteFile(target, []byte("0123456789abcdef"), 0o644); err != nil {
		t.Fatal(err)
	}

	// With FileBackups=false, SaveOriginal returns nil immediately: no backups dir created,
	// no MaxBytes / Statfs checks, no error, and no BACKUP_OUTCOME emitted.
	res := disp.Dispatch(context.Background(), ec, "write_to_file", map[string]any{
		"target_file": target,
		"content":     "overwritten-without-backup",
		"overwrite":   true,
	})
	if res.Data["error"] != nil {
		t.Fatalf("expected write_to_file to succeed when FileBackups=false, got %#v", res.Data)
	}
	if statfsCalled {
		t.Fatalf("expected StatfsFn not to be called when FileBackups=false")
	}
	if len(outcomes) != 0 {
		t.Fatalf("expected no OnOutcome emissions when FileBackups=false, got %v", outcomes)
	}
	backupsDir := filepath.Join(store.TasksBaseDir(), "acct-1", "chat-1", "backups")
	if _, err := os.Stat(backupsDir); !os.IsNotExist(err) {
		t.Fatalf("expected backups dir not to exist when FileBackups=false, stat err=%v", err)
	}
	if has, hrs, bdir := store.BackupInfo("chat-1"); has || hrs != 0 || bdir != "" {
		t.Fatalf("expected BackupInfo=(false, 0, \"\") when FileBackups=false, got (%v, %d, %q)", has, hrs, bdir)
	}

	// Enable FileBackups: backup runs normally and creates backups/ + .orig + .owner.
	tr := true
	if _, err := policyStore.UpdateFileBackups(&tr); err != nil {
		t.Fatal(err)
	}
	bm.MaxBytes = 1024
	bm.StatfsFn = func(string) (uint64, error) { return 10 << 30, nil }

	res2 := disp.Dispatch(context.Background(), ec, "write_to_file", map[string]any{
		"target_file": target,
		"content":     "overwritten-with-backup",
		"overwrite":   true,
	})
	if res2.Data["error"] != nil {
		t.Fatalf("expected write_to_file to succeed when FileBackups=true, got %#v", res2.Data)
	}
	if len(outcomes) != 1 || outcomes[0] != "write_to_file:saved" {
		t.Fatalf("expected write_to_file:saved outcome when FileBackups=true, got %v", outcomes)
	}
	has, hrs, bdir := store.BackupInfo("chat-1")
	if !has || hrs != DefaultBackupRetentionHours || bdir == "" {
		t.Fatalf("expected BackupInfo present when FileBackups=true, got (%v, %d, %q)", has, hrs, bdir)
	}

	// Disable FileBackups again while backup files still exist on disk:
	// BackupInfo must report (false, 0, "").
	f := false
	if _, err := policyStore.UpdateFileBackups(&f); err != nil {
		t.Fatal(err)
	}
	if hasOff, hrsOff, bdirOff := store.BackupInfo("chat-1"); hasOff || hrsOff != 0 || bdirOff != "" {
		t.Fatalf("expected BackupInfo=(false, 0, \"\") when FileBackups=false even with files on disk, got (%v, %d, %q)", hasOff, hrsOff, bdirOff)
	}
}

func TestClearAccountPurgesDirsAndRetriesPendingPurge(t *testing.T) {
	stateDir := t.TempDir()
	store, err := NewFolderStore(stateDir, nil, nil, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	store.SetActiveAccount("acct-1", "user1")
	store.SetActiveAccount("acct-2", "user2")

	// Create task dirs for acct-1 (both accountKey and userAlias) and acct-2.
	acct1Dir, err := store.ChatTaskDir("acct-1", "chat-a")
	if err != nil {
		t.Fatal(err)
	}
	alias1Dir := filepath.Join(store.TasksBaseDir(), "user1", "chat-a")
	if err := os.MkdirAll(alias1Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	acct2Dir, err := store.ChatTaskDir("acct-2", "chat-b")
	if err != nil {
		t.Fatal(err)
	}

	// ClearAccount(acct-1) removes acct-1's task dirs and user1 alias dir without touching acct-2.
	if !store.ClearAccount("acct-1") {
		t.Fatalf("ClearAccount(acct-1) returned false")
	}
	if _, err := os.Stat(filepath.Dir(acct1Dir)); !os.IsNotExist(err) {
		t.Fatalf("expected acct-1 tasks dir removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Dir(alias1Dir)); !os.IsNotExist(err) {
		t.Fatalf("expected user1 tasks dir removed, stat err=%v", err)
	}
	if _, err := os.Stat(acct2Dir); err != nil {
		t.Fatalf("expected acct-2 tasks dir preserved, stat err=%v", err)
	}

	// Simulate an offline purge tombstone written by main.js (`pendingPurge: true`).
	store2Path := filepath.Join(stateDir, "connected_folders.json")
	pendingPayload := map[string]any{
		"version": 2,
		"accounts": map[string]any{
			"acct-offline": map[string]any{
				"userAlias":    "user9",
				"pendingPurge": true,
			},
			"acct-2": map[string]any{
				"userAlias": "user2",
			},
		},
	}
	raw, _ := json.Marshal(pendingPayload)
	if err := os.WriteFile(store2Path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	offlineDir := filepath.Join(store.TasksBaseDir(), "acct-offline", "chat-c")
	offlineAliasDir := filepath.Join(store.TasksBaseDir(), "user9", "chat-c")
	if err := os.MkdirAll(offlineDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(offlineAliasDir, 0o700); err != nil {
		t.Fatal(err)
	}

	reloaded, err := NewFolderStore(stateDir, nil, nil, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	reloaded.SetActiveAccount("acct-2", "user2")
	reloaded.RetryPendingPurges()

	if _, err := os.Stat(filepath.Dir(offlineDir)); !os.IsNotExist(err) {
		t.Fatalf("expected acct-offline dir removed by RetryPendingPurges, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Dir(offlineAliasDir)); !os.IsNotExist(err) {
		t.Fatalf("expected user9 dir removed by RetryPendingPurges, stat err=%v", err)
	}
	if _, err := os.Stat(acct2Dir); err != nil {
		t.Fatalf("expected acct-2 tasks dir preserved after RetryPendingPurges, stat err=%v", err)
	}
	afterRaw, err := os.ReadFile(store2Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(afterRaw), "acct-offline") {
		t.Fatalf("expected acct-offline removed from store, got %s", string(afterRaw))
	}

	// Re-activating an account with pendingPurge=true clears the flag cleanly.
	pendingReactivate := map[string]any{
		"version": 2,
		"accounts": map[string]any{
			"acct-re": map[string]any{
				"userAlias":    "user3",
				"pendingPurge": true,
			},
		},
	}
	rawRe, _ := json.Marshal(pendingReactivate)
	if err := os.WriteFile(store2Path, rawRe, 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded2, err := NewFolderStore(stateDir, nil, nil, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	reloaded2.SetActiveAccount("acct-re", "user3")
	reloaded2.RetryPendingPurges()
	reloaded2.mu.Lock()
	acctRe := reloaded2.accounts["acct-re"]
	reloaded2.mu.Unlock()
	if acctRe == nil || acctRe.PendingPurge {
		t.Fatalf("expected PendingPurge cleared on SetActiveAccount, got %#v", acctRe)
	}
}
