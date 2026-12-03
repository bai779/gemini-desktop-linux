package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type fakeFolders struct {
	mu            sync.Mutex
	mounted       []FolderEntry
	attached      map[string][]string
	allowSearch   bool
	alertOnBackup map[string]bool
	accountKey    string
	backupDirs    map[string]string
	sandboxOK     bool
}

func newFakeFolders() *fakeFolders {
	return &fakeFolders{
		attached:      make(map[string][]string),
		alertOnBackup: make(map[string]bool),
		backupDirs:    make(map[string]string),
		accountKey:    "acct-1",
		sandboxOK:     true,
	}
}

func (f *fakeFolders) ListFolders(chat string) ([]FolderEntry, []string, bool, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FolderEntry(nil), f.mounted...), append([]string(nil), f.attached[chat]...), f.allowSearch, f.sandboxOK, nil
}

func (f *fakeFolders) MountFolder(p string) (string, []FolderEntry, error) {
	status, _, mounted, err := f.MountFolderWithOptions("", p, "")
	return status, mounted, err
}

func (f *fakeFolders) MountFolderWithOptions(chat, p, confirmedPath string) (string, string, []FolderEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if confirmedPath != "" && confirmedPath != p {
		return "FAILED_ACCESS_DENIED", "", append([]FolderEntry(nil), f.mounted...), os.ErrPermission
	}
	if p == "/" {
		return "FAILED_DRIVE_ROOT", "", append([]FolderEntry(nil), f.mounted...), os.ErrPermission
	}
	already := false
	for _, m := range f.mounted {
		if m.Path == p {
			already = true
			break
		}
	}
	if !already {
		f.mounted = append(f.mounted, FolderEntry{Path: p, Name: filepath.Base(p)})
	}
	if chat != "" {
		found := false
		for _, a := range f.attached[chat] {
			if a == p {
				found = true
				break
			}
		}
		if !found {
			f.attached[chat] = append(f.attached[chat], p)
			already = false
		}
	}
	if already {
		return "ALREADY_CONNECTED", p, append([]FolderEntry(nil), f.mounted...), nil
	}
	return "NEWLY_CONNECTED", p, append([]FolderEntry(nil), f.mounted...), nil
}

func (f *fakeFolders) AttachFolder(chat, p string) (string, []string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.attached[chat] {
		if a == p {
			return "ALREADY_CONNECTED", append([]string(nil), f.attached[chat]...), nil
		}
	}
	f.attached[chat] = append(f.attached[chat], p)
	return "NEWLY_CONNECTED", append([]string(nil), f.attached[chat]...), nil
}

func (f *fakeFolders) DetachFolder(chat, p string) (string, []string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var next []string
	for _, a := range f.attached[chat] {
		if a != p {
			next = append(next, a)
		}
	}
	f.attached[chat] = next
	return "DETACHED", append([]string(nil), next...), nil
}

func (f *fakeFolders) UnmountFolder(p string) (string, []FolderEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var next []FolderEntry
	for _, m := range f.mounted {
		if m.Path != p {
			next = append(next, m)
		}
	}
	f.mounted = next
	return "UNMOUNTED", append([]FolderEntry(nil), next...), nil
}

func (f *fakeFolders) SetAllowFolderSearch(allow bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allowSearch = allow
	return nil
}

func (f *fakeFolders) ActiveAccountKey() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.accountKey
}

func (f *fakeFolders) AlertOnBackupFailure(accountKey string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if accountKey == "" {
		accountKey = f.accountKey
	}
	v, ok := f.alertOnBackup[accountKey]
	if !ok {
		return true
	}
	return v
}

func (f *fakeFolders) SetAlertOnBackupFailure(accountKey string, alert bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.alertOnBackup[accountKey] = alert
	return "UPDATED", nil
}

func (f *fakeFolders) BackupInfo(chat string) (bool, int, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if dir, ok := f.backupDirs[chat]; ok && dir != "" {
		return true, 24, dir
	}
	return false, 24, ""
}

func TestResolveSessionPipePath(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	got, err := ResolveSessionPipePath(DefaultWindowsPipe)
	if err != nil {
		t.Fatalf("ResolveSessionPipePath win pipe: %v", err)
	}
	if got != "/run/user/1000/google-gemini-connector.sock" {
		t.Fatalf("got %q", got)
	}

	gotEmpty, err := ResolveSessionPipePath("")
	if err != nil || gotEmpty != "/run/user/1000/google-gemini-connector.sock" {
		t.Fatalf("empty got (%q, %v)", gotEmpty, err)
	}

	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("XDG_STATE_HOME", "/home/u/.local/state")
	gotFallback, err := ResolveSessionPipePath(DefaultWindowsPipe)
	if err != nil || gotFallback != "/home/u/.local/state/gemini-desktop/google-gemini-connector.sock" {
		t.Fatalf("fallback got (%q, %v)", gotFallback, err)
	}

	explicit, err := ResolveSessionPipePath("/custom/dir/c.sock")
	if err != nil || explicit != "/custom/dir/c.sock" {
		t.Fatalf("explicit got (%q, %v)", explicit, err)
	}
}

func TestUDSServerNDJSONProtocol(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "connector.sock")

	// Create a stale file to ensure Listen removes it.
	if err := os.WriteFile(sock, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}

	ff := newFakeFolders()
	var gotDevice, gotToken, gotAcct, gotCleared string
	var gotKeys []string
	var byeCalled bool

	srv, err := Listen(sock, Hooks{
		Folders: ff,
		OnHello: func(id string) { gotDevice = id },
		OnToken: func(tok string, exp int64, acct string) {
			gotToken = tok
			gotAcct = acct
		},
		OnClearAccount: func(acct string) bool {
			gotCleared = acct
			return acct == "acct-1"
		},
		OnSetSessions: func(keys []string) { gotKeys = append([]string(nil), keys...) },
		OnBye:         func() { byeCalled = true },
	})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer srv.Close()

	info, err := os.Stat(sock)
	if err != nil {
		t.Fatalf("stat sock: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 socket perm, got %o", info.Mode().Perm())
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(ctx) }()

	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial unix: %v", err)
	}
	defer conn.Close()

	r := bufio.NewReader(conn)
	sendAndRecv := func(msg any) Reply {
		b, _ := json.Marshal(msg)
		b = append(b, '\n')
		if _, err := conn.Write(b); err != nil {
			t.Fatalf("write: %v", err)
		}
		line, err := r.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read reply: %v", err)
		}
		var rep Reply
		if err := json.Unmarshal(line, &rep); err != nil {
			t.Fatalf("unmarshal reply: %v", err)
		}
		return rep
	}

	if rep := sendAndRecv(map[string]any{"id": "1", "cmd": "HELLO", "device_id": "dev-42"}); !rep.OK {
		t.Fatalf("HELLO reply: %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "2", "cmd": "TOKEN", "access_token": "tok-1", "expires_at_ms": 9999999999999, "account_key": "acct-1"}); !rep.OK {
		t.Fatalf("TOKEN reply: %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "3", "cmd": "SET_SESSIONS", "keys": []string{"c1", "c2"}}); !rep.OK {
		t.Fatalf("SET_SESSIONS reply: %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "4", "cmd": "MOUNT_FOLDER", "path": "/work", "confirmed_path": "/work"}); !rep.OK || rep.Status != "NEWLY_CONNECTED" || rep.Path != "/work" || len(rep.Mounted) != 1 {
		t.Fatalf("MOUNT_FOLDER reply: %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "4b", "cmd": "MOUNT_FOLDER", "path": "/"}); rep.OK || rep.Status != "FAILED_DRIVE_ROOT" {
		t.Fatalf("expected FAILED_DRIVE_ROOT for /, got %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "5", "cmd": "ATTACH_FOLDER", "chat": "c1", "path": "/work"}); !rep.OK || len(rep.Attached) != 1 {
		t.Fatalf("ATTACH_FOLDER reply: %#v", rep)
	}
	allow := true
	if rep := sendAndRecv(map[string]any{"id": "6", "cmd": "SET_ALLOW_FOLDER_SEARCH", "allow_folder_search": &allow}); !rep.OK || rep.AllowFolderSearch == nil || !*rep.AllowFolderSearch {
		t.Fatalf("SET_ALLOW_FOLDER_SEARCH reply: %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "7", "cmd": "LIST_FOLDERS", "chat": "c1"}); !rep.OK || rep.SandboxAvailable == nil || !*rep.SandboxAvailable || len(rep.Attached) != 1 || rep.AccountKey != "acct-1" || rep.AlertOnBackupFailure == nil || !*rep.AlertOnBackupFailure {
		t.Fatalf("LIST_FOLDERS reply: %#v", rep)
	}
	alertOff := false
	if rep := sendAndRecv(map[string]any{"id": "7b", "cmd": "SET_ALERT_ON_BACKUP_FAILURE", "alert_on_backup_failure": &alertOff, "account_key": "acct-1"}); !rep.OK || rep.Status != "UPDATED" || rep.AlertOnBackupFailure == nil || *rep.AlertOnBackupFailure {
		t.Fatalf("SET_ALERT_ON_BACKUP_FAILURE reply: %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "7c", "cmd": "SET_ALERT_ON_BACKUP_FAILURE", "alert_on_backup_failure": &alertOff}); rep.OK || rep.Error != "alert_on_backup_failure and account_key are required" {
		t.Fatalf("expected missing account_key error, got %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "7d", "cmd": "LIST_FOLDERS", "chat": "c1"}); !rep.OK || rep.AlertOnBackupFailure == nil || *rep.AlertOnBackupFailure {
		t.Fatalf("expected LIST_FOLDERS alert_on_backup_failure=false, got %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "7e", "cmd": "GET_BACKUP_INFO", "chat": "c1"}); !rep.OK || rep.HasBackups == nil || *rep.HasBackups || rep.RetentionHours != 24 || rep.BackupDir != "" {
		t.Fatalf("GET_BACKUP_INFO (empty) reply: %#v", rep)
	}
	ff.mu.Lock()
	ff.backupDirs["c1"] = "/home/user/.local/share/gemini-desktop/tasks/acct-1/c1/backups"
	ff.mu.Unlock()
	if rep := sendAndRecv(map[string]any{"id": "7f", "cmd": "GET_BACKUP_INFO", "chat": "c1"}); !rep.OK || rep.HasBackups == nil || !*rep.HasBackups || rep.RetentionHours != 24 || rep.BackupDir != "/home/user/.local/share/gemini-desktop/tasks/acct-1/c1/backups" {
		t.Fatalf("GET_BACKUP_INFO (present) reply: %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "7g", "cmd": "GET_BACKUP_INFO", "chat": ""}); rep.OK || rep.Error != "chat is required" {
		t.Fatalf("expected chat required error, got %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "8", "cmd": "DETACH_FOLDER", "chat": "c1", "path": "/work"}); !rep.OK || len(rep.Attached) != 0 {
		t.Fatalf("DETACH_FOLDER reply: %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "9", "cmd": "UNMOUNT_FOLDER", "path": "/work"}); !rep.OK || len(rep.Mounted) != 0 {
		t.Fatalf("UNMOUNT_FOLDER reply: %#v", rep)
	}
	if rep := sendAndRecv(map[string]any{"id": "10", "cmd": "CLEAR_ACCOUNT", "account_key": "acct-1"}); !rep.OK {
		t.Fatalf("CLEAR_ACCOUNT reply: %#v", rep)
	}

	// Test server push events.
	srv.NotifyFoldersChanged("c1")
	srv.NotifyTokenRequest()
	srv.NotifyBackupOutcome("WriteToFile", "saved", 128)

	seenCmds := map[string]bool{}
	for i := 0; i < 3; i++ {
		line, err := r.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read event %d: %v", i, err)
		}
		var m map[string]any
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatalf("unmarshal event: %v", err)
		}
		seenCmds[m["cmd"].(string)] = true
	}
	for _, want := range []string{"FOLDERS_CHANGED", "TOKEN_REQUEST", "BACKUP_OUTCOME"} {
		if !seenCmds[want] {
			t.Fatalf("missing push event %s, got %#v", want, seenCmds)
		}
	}

	if rep := sendAndRecv(map[string]any{"id": "11", "cmd": "BYE"}); !rep.OK {
		t.Fatalf("BYE reply: %#v", rep)
	}

	select {
	case err := <-srvDone:
		if err != nil {
			t.Fatalf("Serve error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not stop after BYE")
	}

	if gotDevice != "dev-42" || gotToken != "tok-1" || gotAcct != "acct-1" || gotCleared != "acct-1" || !byeCalled || len(gotKeys) != 2 {
		t.Fatalf("unexpected hook captures: dev=%q tok=%q acct=%q clr=%q bye=%v keys=%v", gotDevice, gotToken, gotAcct, gotCleared, byeCalled, gotKeys)
	}
}

func TestServerSandboxPolicyIPC(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "policy.sock")
	cmdSandbox := true
	restrictFiles := true
	browserTools := false
	browserScripts := false
	useAntigravityMcp := true
	fileBackups := false

	srv, err := Listen(sock, Hooks{
		Folders:      newFakeFolders(),
		SandboxAvail: func() bool { return true },
		SandboxPolicy: func() (bool, bool) {
			return cmdSandbox, restrictFiles
		},
		OnSetSandboxPolicy: func(cs, rf *bool) (bool, bool, bool, error) {
			if cs != nil {
				cmdSandbox = *cs
			}
			if rf != nil {
				restrictFiles = *rf
			}
			return cmdSandbox, restrictFiles, true, nil
		},
		BrowserPolicy: func() (bool, bool) {
			return browserTools, browserScripts
		},
		OnSetBrowserPolicy: func(bt, bs *bool) (bool, bool, error) {
			if bt != nil {
				browserTools = *bt
			}
			if bs != nil {
				browserScripts = *bs
			}
			return browserTools, browserScripts, nil
		},
		McpPolicy: func() bool {
			return useAntigravityMcp
		},
		OnSetMcpPolicy: func(uam *bool) (bool, error) {
			if uam != nil {
				useAntigravityMcp = *uam
			}
			return useAntigravityMcp, nil
		},
		BackupPolicy: func() bool {
			return fileBackups
		},
		OnSetBackupPolicy: func(fb *bool) (bool, error) {
			if fb != nil {
				fileBackups = *fb
			}
			return fileBackups, nil
		},
	})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()

	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	r := bufio.NewReader(conn)

	sendAndRecv := func(msg map[string]any) Reply {
		b, _ := json.Marshal(msg)
		b = append(b, '\n')
		if _, err := conn.Write(b); err != nil {
			t.Fatalf("write: %v", err)
		}
		line, err := r.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		var rep Reply
		if err := json.Unmarshal(line, &rep); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return rep
	}

	repList := sendAndRecv(map[string]any{"id": "1", "cmd": "LIST_FOLDERS", "chat": ""})
	if !repList.OK || repList.CommandSandbox == nil || !*repList.CommandSandbox || repList.RestrictFileTools == nil || !*repList.RestrictFileTools || repList.BrowserTools == nil || *repList.BrowserTools || repList.BrowserScriptTools == nil || *repList.BrowserScriptTools || repList.UseAntigravityMcp == nil || !*repList.UseAntigravityMcp || repList.FileBackups == nil || *repList.FileBackups {
		t.Fatalf("unexpected LIST_FOLDERS sandbox policy: %#v", repList)
	}

	repSet := sendAndRecv(map[string]any{"id": "2", "cmd": "SET_SANDBOX_POLICY", "command_sandbox": false, "restrict_file_tools": false, "browser_tools": true, "browser_script_tools": true, "use_antigravity_mcp": false, "file_backups": true})
	if !repSet.OK || repSet.CommandSandbox == nil || *repSet.CommandSandbox || repSet.RestrictFileTools == nil || *repSet.RestrictFileTools || repSet.BrowserTools == nil || !*repSet.BrowserTools || repSet.BrowserScriptTools == nil || !*repSet.BrowserScriptTools || repSet.UseAntigravityMcp == nil || *repSet.UseAntigravityMcp || repSet.FileBackups == nil || !*repSet.FileBackups {
		t.Fatalf("unexpected SET_SANDBOX_POLICY reply: %#v", repSet)
	}

	repListAfter := sendAndRecv(map[string]any{"id": "2b", "cmd": "LIST_FOLDERS", "chat": ""})
	if !repListAfter.OK || repListAfter.FileBackups == nil || !*repListAfter.FileBackups {
		t.Fatalf("unexpected LIST_FOLDERS after SET_SANDBOX_POLICY: %#v", repListAfter)
	}

	_ = sendAndRecv(map[string]any{"id": "3", "cmd": "BYE"})
}

func TestWatchParent(t *testing.T) {
	cmd := exec.Command("sleep", "10")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	exited := make(chan struct{})
	go WatchParent(ctx, cmd.Process.Pid, 25*time.Millisecond, func() {
		close(exited)
	})

	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()

	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatal("WatchParent did not detect killed process")
	}
}

func TestServeCancelClosesActiveConn(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "cancel.sock")
	srv, err := Listen(sock, Hooks{})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(ctx) }()

	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	// Ensure server accepted the connection by sending HELLO and reading REPLY.
	if _, err := conn.Write([]byte(`{"id":"1","cmd":"HELLO"}` + "\n")); err != nil {
		t.Fatalf("write HELLO: %v", err)
	}
	r := bufio.NewReader(conn)
	if _, err := r.ReadBytes('\n'); err != nil {
		t.Fatalf("read HELLO reply: %v", err)
	}

	cancel()

	select {
	case err := <-srvDone:
		if err != nil {
			t.Fatalf("Serve error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not exit promptly after context cancellation while client connected")
	}

	eofCh := make(chan error, 1)
	go func() {
		_, err := r.ReadByte()
		eofCh <- err
	}()
	select {
	case err := <-eofCh:
		if err == nil {
			t.Fatal("expected EOF on client conn after server cancellation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("client conn did not close promptly after server cancellation")
	}
}

func TestCloseDoesNotUnlinkReplacedSocket(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "replace.sock")

	srv1, err := Listen(sock, Hooks{})
	if err != nil {
		t.Fatalf("Listen srv1: %v", err)
	}
	defer srv1.Close()

	srv2, err := Listen(sock, Hooks{})
	if err != nil {
		t.Fatalf("Listen srv2: %v", err)
	}
	defer srv2.Close()

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	go func() { _ = srv2.Serve(ctx2) }()

	// Closing srv1 must not remove srv2's socket file.
	if err := srv1.Close(); err != nil {
		t.Fatalf("srv1.Close: %v", err)
	}
	if _, err := os.Lstat(sock); err != nil {
		t.Fatalf("srv2 socket missing after srv1.Close: %v", err)
	}

	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("Dial srv2 after srv1.Close: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(`{"id":"1","cmd":"HELLO"}` + "\n")); err != nil {
		t.Fatalf("write HELLO to srv2: %v", err)
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read HELLO reply from srv2: %v", err)
	}
	var rep Reply
	if err := json.Unmarshal(line, &rep); err != nil || !rep.OK {
		t.Fatalf("unexpected HELLO reply from srv2: %q err=%v", string(line), err)
	}

	cancel2()
	_ = srv2.Close()
	if _, err := os.Lstat(sock); !os.IsNotExist(err) {
		t.Fatalf("expected srv2.Close to remove its own socket, stat err=%v", err)
	}
}
