package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSandboxPolicyDefaultsUpdateAndEnvOverrides(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "gemini-desktop", "sandbox.json")
	store, err := NewSandboxPolicyStore(cfgPath)
	if err != nil {
		t.Fatalf("NewSandboxPolicyStore: %v", err)
	}
	p := store.Policy()
	if !p.CommandSandbox || !p.RestrictFileTools || p.BrowserTools || p.BrowserScriptTools || !p.UseAntigravityMcp || p.FileBackups {
		t.Fatalf("expected defaults true/true/false/false/true/false, got %+v", p)
	}
	if store.BrowserToolsEnabled() || store.BrowserScriptToolsEnabled() {
		t.Fatalf("expected browser tools and scripts disabled by default")
	}
	if !store.UseAntigravityMcp() {
		t.Fatalf("expected UseAntigravityMcp default true")
	}
	if store.FileBackupsEnabled() {
		t.Fatalf("expected FileBackupsEnabled default false")
	}

	f := false
	tr := true
	updated, err := store.Update(&f, &f)
	if err != nil {
		t.Fatalf("Update(false, false): %v", err)
	}
	if updated.CommandSandbox || updated.RestrictFileTools {
		t.Fatalf("expected false/false after update, got %+v", updated)
	}

	// BrowserScriptToolsEnabled must remain false when BrowserTools is false.
	if _, err := store.UpdateAll(nil, nil, nil, &tr); err != nil {
		t.Fatalf("UpdateAll browserScriptTools=true: %v", err)
	}
	if store.BrowserScriptToolsEnabled() {
		t.Fatal("expected BrowserScriptToolsEnabled=false when BrowserTools=false")
	}
	if _, err := store.UpdateAll(nil, nil, &tr, nil); err != nil {
		t.Fatalf("UpdateAll browserTools=true: %v", err)
	}
	if !store.BrowserToolsEnabled() || !store.BrowserScriptToolsEnabled() {
		t.Fatalf("expected both browser flags enabled after UpdateAll, got %+v", store.Policy())
	}

	reloaded, err := NewSandboxPolicyStore(cfgPath)
	if err != nil {
		t.Fatalf("reload SandboxPolicyStore: %v", err)
	}
	if reloaded.CommandSandboxEnabled() || reloaded.RestrictFileTools() || !reloaded.BrowserToolsEnabled() || !reloaded.BrowserScriptToolsEnabled() {
		t.Fatalf("expected persisted flags across reload, got %+v", reloaded.Policy())
	}

	if _, err := reloaded.Update(&tr, &tr); err != nil {
		t.Fatalf("Update(true, true): %v", err)
	}
	t.Setenv("GEMINI_DISABLE_SANDBOX", "1")
	t.Setenv("GEMINI_UNRESTRICTED_FILES", "true")
	if reloaded.CommandSandboxEnabled() || reloaded.RestrictFileTools() {
		t.Fatalf("expected env overrides to disable both, got %+v", reloaded.Policy())
	}
	if _, err := reloaded.UpdateAll(nil, nil, &f, &f); err != nil {
		t.Fatalf("reset browser flags: %v", err)
	}
	t.Setenv("GEMINI_ENABLE_BROWSER_TOOLS", "true")
	t.Setenv("GEMINI_ENABLE_BROWSER_SCRIPT_TOOLS", "1")
	if !reloaded.BrowserToolsEnabled() || !reloaded.BrowserScriptToolsEnabled() {
		t.Fatalf("expected browser env overrides to enable both, got %+v", reloaded.Policy())
	}

	if _, err := reloaded.UpdateMcp(&f); err != nil {
		t.Fatalf("UpdateMcp(false): %v", err)
	}
	reloaded2, err := NewSandboxPolicyStore(cfgPath)
	if err != nil {
		t.Fatalf("reload2 SandboxPolicyStore: %v", err)
	}
	if reloaded2.UseAntigravityMcp() {
		t.Fatalf("expected persisted UseAntigravityMcp=false across reload")
	}
	if _, err := reloaded2.UpdateMcp(&tr); err != nil {
		t.Fatalf("UpdateMcp(true): %v", err)
	}
	if !reloaded2.UseAntigravityMcp() {
		t.Fatalf("expected UseAntigravityMcp=true after UpdateMcp(true)")
	}

	if _, err := reloaded2.UpdateFileBackups(&tr); err != nil {
		t.Fatalf("UpdateFileBackups(true): %v", err)
	}
	reloaded3, err := NewSandboxPolicyStore(cfgPath)
	if err != nil {
		t.Fatalf("reload3 SandboxPolicyStore: %v", err)
	}
	if !reloaded3.FileBackupsEnabled() {
		t.Fatalf("expected persisted FileBackups=true across reload")
	}
	if _, err := reloaded3.UpdateFileBackups(&f); err != nil {
		t.Fatalf("UpdateFileBackups(false): %v", err)
	}
	if reloaded3.FileBackupsEnabled() {
		t.Fatalf("expected FileBackups=false after UpdateFileBackups(false)")
	}
	t.Setenv("GEMINI_ENABLE_FILE_BACKUPS", "true")
	if !reloaded3.FileBackupsEnabled() {
		t.Fatalf("expected GEMINI_ENABLE_FILE_BACKUPS env override to enable FileBackups")
	}
}

func TestSandboxPolicyLegacyConfigKeepsAntigravityMcpDefault(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "sandbox.json")
	if err := os.WriteFile(cfgPath, []byte(`{"commandSandbox":false,"restrictFileTools":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewSandboxPolicyStore(cfgPath)
	if err != nil {
		t.Fatalf("NewSandboxPolicyStore: %v", err)
	}
	p := store.Policy()
	if p.CommandSandbox || p.RestrictFileTools || !p.UseAntigravityMcp || p.FileBackups {
		t.Fatalf("expected false/false/true/false for legacy config, got %+v", p)
	}
}

func TestSandboxCommandBypassAndRestore(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "sandbox.json")
	store, err := NewSandboxPolicyStore(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	sb := NewSandbox()
	sb.SetPolicy(store)
	// Even if bwrap probe fails, disabling command sandbox keeps EffectiveAvailable true.
	sb.SetForceFallbackForTest(true)
	if sb.EffectiveAvailable() {
		t.Fatalf("expected EffectiveAvailable=false when bwrap missing and CommandSandbox=true")
	}

	f := false
	if _, err := store.Update(&f, nil); err != nil {
		t.Fatal(err)
	}
	if !sb.EffectiveAvailable() {
		t.Fatalf("expected EffectiveAvailable=true when CommandSandbox=false")
	}

	t.Setenv("GEMINI_HOST_ENV_SENTINEL", "host-visible-123")
	work := t.TempDir()
	cmd, sandboxed, err := sb.PrepareCommand(context.Background(), SandboxConfig{
		CommandLine: "printf '%s' \"$GEMINI_HOST_ENV_SENTINEL\"",
		WorkingDir:  work,
		Env:         []string{"EXTRA_TEST_VAR=ok"},
	})
	if err != nil {
		t.Fatalf("PrepareCommand: %v", err)
	}
	if sandboxed {
		t.Fatalf("expected sandboxed=false when CommandSandbox=false")
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("host command run: %v", err)
	}
	if string(out) != "host-visible-123" {
		t.Fatalf("expected host env preserved, got %q", string(out))
	}

	tr := true
	if _, err := store.Update(&tr, nil); err != nil {
		t.Fatal(err)
	}
	cmd2, _, err := sb.PrepareCommand(context.Background(), SandboxConfig{
		CommandLine: "echo hi",
		WorkingDir:  work,
	})
	if err != nil {
		t.Fatalf("PrepareCommand after restore: %v", err)
	}
	joined := strings.Join(cmd2.Env, "\n")
	if strings.Contains(joined, "GEMINI_HOST_ENV_SENTINEL=") {
		t.Fatalf("expected sanitized env once CommandSandbox re-enabled")
	}
}

func TestFolderStoreUnrestrictedFileToolsAndRestore(t *testing.T) {
	stateDir := t.TempDir()
	connected := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "note.txt")
	if err := os.WriteFile(outsideFile, []byte("outside-ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	policyStore, err := NewSandboxPolicyStore(filepath.Join(stateDir, "sandbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	fs, err := NewFolderStore(stateDir, nil, nil, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	fs.SetPolicy(policyStore)
	if _, _, err := fs.AttachFolder("c_1", connected); err != nil {
		t.Fatal(err)
	}

	// Default restricted: outsideDir is denied.
	if _, err := fs.AuthorizePath("", "c_1", outsideFile); err == nil {
		t.Fatalf("expected outside path denied when RestrictFileTools=true")
	}

	// Turn off RestrictFileTools: outsideFile is allowed and relative paths work.
	f := false
	if _, err := policyStore.Update(nil, &f); err != nil {
		t.Fatal(err)
	}
	got, err := fs.AuthorizePath("", "c_1", outsideFile)
	if err != nil {
		t.Fatalf("expected outside path allowed when RestrictFileTools=false: %v", err)
	}
	canonOutside, _ := ResolveCanonical(outsideFile)
	if got != canonOutside {
		t.Fatalf("got %q want %q", got, canonOutside)
	}
	if err := fs.VerifyResolvedPath("", "c_1", canonOutside); err != nil {
		t.Fatalf("VerifyResolvedPath unrestricted failed: %v", err)
	}
	if _, err := fs.AuthorizePath("", "c_1", "bad\x00path"); err == nil {
		t.Fatalf("expected NUL byte rejected even when unrestricted")
	}

	// Re-enable RestrictFileTools: outsideFile is denied again.
	tr := true
	if _, err := policyStore.Update(nil, &tr); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.AuthorizePath("", "c_1", outsideFile); err == nil {
		t.Fatalf("expected outside path denied after re-enabling RestrictFileTools")
	}
}

func TestRunCommandUnrestrictedWithoutConnectedFolders(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	stateDir := t.TempDir()
	policyStore, err := NewSandboxPolicyStore(filepath.Join(stateDir, "sandbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	f := false
	if _, err := policyStore.Update(&f, &f); err != nil {
		t.Fatal(err)
	}
	fs, err := NewFolderStore(stateDir, nil, nil, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	fs.SetPolicy(policyStore)
	sb := NewSandbox()
	sb.SetPolicy(policyStore)

	disp := NewDispatcher(Config{
		Folders:             fs,
		Commands:            NewCommandManager(sb),
		EnableRemoteCommand: true,
	})
	res := disp.Dispatch(context.Background(), ExecContext{ChatID: "c_no_folders"}, "run_command", map[string]any{
		"command_line": "pwd",
	})
	if res.Data["error"] != nil {
		t.Fatalf("expected unrestricted run_command without connected folders to succeed, got %#v", res.Data)
	}
	if !strings.Contains(res.Data["stdout"].(string), home) {
		t.Fatalf("expected fallback CWD %q in stdout, got %#v", home, res.Data["stdout"])
	}
}

func TestSandboxPolicyHotReloadAndNoOverwrite(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "sandbox.json")
	store, err := NewSandboxPolicyStore(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	// Initial defaults.
	if p := store.Policy(); !p.CommandSandbox || !p.RestrictFileTools || p.BrowserTools || p.BrowserScriptTools || !p.UseAntigravityMcp {
		t.Fatalf("unexpected initial defaults: %+v", p)
	}

	// Simulate external atomic replace (e.g. Electron writing sandbox.json) with browserTools=true.
	writeAtomic := func(content string) {
		tmp := cfgPath + ".ext.tmp"
		if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, cfgPath); err != nil {
			t.Fatal(err)
		}
	}
	writeAtomic(`{"commandSandbox":true,"restrictFileTools":true,"browserTools":true,"browserScriptTools":false,"useAntigravityMcp":true}`)
	if !store.BrowserToolsEnabled() {
		t.Fatalf("expected hot-reloaded BrowserToolsEnabled=true")
	}

	// Atomic replace of exact same byte length toggling browserTools false and browserScriptTools true,
	// plus restrictFileTools false; os.SameFile detects inode replacement even if mtime/size match.
	writeAtomic(`{"commandSandbox":true,"restrictFileTools":false,"browserTools":false,"browserScriptTools":true,"useAntigravityMcp":true}`)
	p := store.Policy()
	if p.BrowserTools || !p.BrowserScriptTools || p.RestrictFileTools {
		t.Fatalf("expected hot-reload after same-size atomic replace, got %+v", p)
	}

	// External write sets browserTools=true and fileBackups=true, then connector performs a partial Update(commandSandbox=false).
	// Partial Update must NOT overwrite external browserTools=true or fileBackups=true with stale memory.
	writeAtomic(`{"commandSandbox":true,"restrictFileTools":true,"browserTools":true,"browserScriptTools":true,"useAntigravityMcp":false,"fileBackups":true}`)
	f := false
	updated, err := store.Update(&f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if updated.CommandSandbox || !updated.BrowserTools || !updated.BrowserScriptTools || updated.UseAntigravityMcp || !updated.FileBackups {
		t.Fatalf("partial Update overwrote external fields: %+v", updated)
	}

	reloaded, err := NewSandboxPolicyStore(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if rp := reloaded.Policy(); rp != updated {
		t.Fatalf("persisted policy mismatch: got %+v, want %+v", rp, updated)
	}
}
