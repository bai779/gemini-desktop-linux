package tools

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
)

func clearXDGEnv(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
}

func encodeUTF16Test(s string, littleEndian bool) []byte {
	u16 := utf16.Encode([]rune(s))
	out := make([]byte, 2+len(u16)*2)
	if littleEndian {
		out[0], out[1] = 0xFF, 0xFE
		for i, v := range u16 {
			binary.LittleEndian.PutUint16(out[2+i*2:], v)
		}
	} else {
		out[0], out[1] = 0xFE, 0xFF
		for i, v := range u16 {
			binary.BigEndian.PutUint16(out[2+i*2:], v)
		}
	}
	return out
}

func TestListMcpAliases(t *testing.T) {
	disp, _, _, _, _ := setupTestEnv(t)
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-1", AccountKey: "acct-1"}

	for _, name := range []string{"list_mcp", "listmcp", "list_mcp_servers", "listmcpservers", "ListMcpServers", "  list_mcp  "} {
		res := disp.Dispatch(ctx, ec, name, nil)
		if res.Data["error"] != nil {
			t.Fatalf("%q returned unexpected error: %#v", name, res.Data)
		}
		srvsVal, ok := res.Data["servers"].([]any)
		if !ok || len(srvsVal) != 0 {
			t.Fatalf("%q expected empty servers slice, got %#v", name, res.Data)
		}
	}
}

func TestBuildBwrapArgsMaskingAndWritableBypass(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	clearXDGEnv(t)

	for _, rel := range sensitiveHomeDirs {
		if err := os.MkdirAll(filepath.Join(fakeHome, filepath.FromSlash(rel)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range sensitiveHomeFiles {
		if err := os.WriteFile(filepath.Join(fakeHome, name), []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Remove one dir and one file to verify missing targets are skipped cleanly.
	_ = os.RemoveAll(filepath.Join(fakeHome, ".azure"))
	_ = os.Remove(filepath.Join(fakeHome, ".pypirc"))

	workDir := filepath.Join(fakeHome, "project")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	awsDir := filepath.Join(fakeHome, ".aws")
	taskDir := filepath.Join(fakeHome, ".local", "share", "gemini-desktop", "tasks", "acct-1", "chat-1")
	if err := os.MkdirAll(taskDir, 0o700); err != nil {
		t.Fatal(err)
	}

	args := BuildBwrapArgs(SandboxConfig{
		WorkingDir:   workDir,
		WritableDirs: []string{workDir, awsDir, taskDir},
	}, workDir)

	hasPair := func(flag, val string) bool {
		for i := 0; i+1 < len(args); i++ {
			if args[i] == flag && args[i+1] == val {
				return true
			}
		}
		return false
	}
	hasTriple := func(a, b, c string) bool {
		for i := 0; i+2 < len(args); i++ {
			if args[i] == a && args[i+1] == b && args[i+2] == c {
				return true
			}
		}
		return false
	}
	indexOfPair := func(flag, val string) int {
		for i := 0; i+1 < len(args); i++ {
			if args[i] == flag && args[i+1] == val {
				return i
			}
		}
		return -1
	}

	for _, rel := range sensitiveHomeDirs {
		p := filepath.Join(fakeHome, filepath.FromSlash(rel))
		if rel == ".azure" || rel == ".aws" {
			if hasPair("--tmpfs", p) {
				t.Fatalf("did not expect --tmpfs for %s in args: %v", p, args)
			}
			continue
		}
		if !hasPair("--tmpfs", p) {
			t.Fatalf("expected --tmpfs %s in args: %v", p, args)
		}
	}
	for _, name := range sensitiveHomeFiles {
		p := filepath.Join(fakeHome, name)
		if name == ".pypirc" {
			if hasTriple("--ro-bind", "/dev/null", p) {
				t.Fatalf("did not expect --ro-bind /dev/null %s for missing file", p)
			}
			continue
		}
		if !hasTriple("--ro-bind", "/dev/null", p) {
			t.Fatalf("expected --ro-bind /dev/null %s in args: %v", p, args)
		}
	}

	// taskDir lives under ~/.local/share/gemini-desktop and must be bound AFTER --tmpfs on that dir.
	geminiDataDir := filepath.Join(fakeHome, ".local", "share", "gemini-desktop")
	tmpfsIdx := indexOfPair("--tmpfs", geminiDataDir)
	taskBindIdx := indexOfPair("--bind", taskDir)
	if tmpfsIdx < 0 || taskBindIdx < 0 || taskBindIdx < tmpfsIdx {
		t.Fatalf("expected --bind %s after --tmpfs %s, got tmpfsIdx=%d taskBindIdx=%d args=%v", taskDir, geminiDataDir, tmpfsIdx, taskBindIdx, args)
	}
}

func TestBuildBwrapArgsFedoraCABinds(t *testing.T) {
	hasROBind := func(args []string, p string) bool {
		for i := 0; i+2 < len(args); i++ {
			if args[i] == "--ro-bind" && args[i+1] == p && args[i+2] == p {
				return true
			}
		}
		return false
	}

	candidates := systemROBindCandidates(false)
	for _, want := range []string{"/etc/pki", "/etc/crypto-policies"} {
		if !slices.Contains(candidates, want) {
			t.Fatalf("expected %q in systemROBindCandidates, got %v", want, candidates)
		}
	}

	// Simulate a Fedora/RHEL host where /etc/pki and /etc/crypto-policies exist.
	present := map[string]bool{
		"/etc/ssl":             true,
		"/etc/pki":             true,
		"/etc/crypto-policies": true,
	}
	simArgs := appendExistingROBinds(nil, candidates, make(map[string]bool), func(p string) bool {
		return present[p]
	})
	for _, want := range []string{"/etc/pki", "/etc/crypto-policies"} {
		if !hasROBind(simArgs, want) {
			t.Fatalf("expected --ro-bind %s %s when present, got %v", want, want, simArgs)
		}
	}

	// Simulate a host where /etc/pki and /etc/crypto-policies do not exist.
	simMissing := appendExistingROBinds(nil, candidates, make(map[string]bool), func(p string) bool {
		return p == "/etc/ssl"
	})
	for _, absent := range []string{"/etc/pki", "/etc/crypto-policies"} {
		if hasROBind(simMissing, absent) {
			t.Fatalf("did not expect --ro-bind %s %s when absent, got %v", absent, absent, simMissing)
		}
	}

	// Verify real BuildBwrapArgs matches host existence for both paths.
	workDir := t.TempDir()
	realArgs := BuildBwrapArgs(SandboxConfig{WorkingDir: workDir}, workDir)
	for _, p := range []string{"/etc/pki", "/etc/crypto-policies"} {
		_, err := os.Stat(p)
		wantBound := err == nil
		if got := hasROBind(realArgs, p); got != wantBound {
			t.Fatalf("BuildBwrapArgs --ro-bind %s = %v, want %v (stat err=%v)", p, got, wantBound, err)
		}
	}
}

func TestBwrapRealIsolation(t *testing.T) {
	sb := NewSandbox()
	if !sb.Available() {
		t.Skip("bwrap unavailable on this host")
	}

	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	clearXDGEnv(t)

	sshDir := filepath.Join(fakeHome, ".ssh")
	geminiDataDir := filepath.Join(fakeHome, ".local", "share", "gemini-desktop")
	taskDir := filepath.Join(geminiDataDir, "tasks", "acct-1", "chat-1")
	workDir := filepath.Join(fakeHome, "work")
	for _, d := range []string{sshDir, taskDir, workDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sshKey := filepath.Join(sshDir, "id_rsa")
	netrcFile := filepath.Join(fakeHome, ".netrc")
	dbFile := filepath.Join(geminiDataDir, "connected_folders.json")
	if err := os.WriteFile(sshKey, []byte("PRIVATE-KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(netrcFile, []byte("machine example password secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbFile, []byte(`{"version":2}`), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Even when fakeHome itself is mounted writable, sensitive dirs/files must remain masked,
	// while taskDir remains writable.
	script := fmt.Sprintf(
		`test ! -e %q && test ! -e %q && ! grep -q secret %q 2>/dev/null && echo ok > %q`,
		sshKey, dbFile, netrcFile, filepath.Join(taskDir, "probe.txt"),
	)
	cmd, sandboxed, err := sb.PrepareCommand(ctx, SandboxConfig{
		CommandLine:  script,
		WorkingDir:   workDir,
		WritableDirs: []string{fakeHome, workDir, taskDir},
	})
	if err != nil {
		t.Fatalf("PrepareCommand: %v", err)
	}
	if !sandboxed {
		t.Fatalf("expected sandboxed=true")
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bwrap isolation check failed: %v\noutput:\n%s", err, string(out))
	}
	got, err := os.ReadFile(filepath.Join(taskDir, "probe.txt"))
	if err != nil || strings.TrimSpace(string(got)) != "ok" {
		t.Fatalf("expected taskDir writable inside bwrap, got err=%v content=%q", err, string(got))
	}
}

func TestNixOSSandboxPathsAndBinds(t *testing.T) {
	hasROBind := func(args []string, p string) bool {
		for i := 0; i+2 < len(args); i++ {
			if args[i] == "--ro-bind" && args[i+1] == p && args[i+2] == p {
				return true
			}
		}
		return false
	}

	nixBindPaths := []string{
		"/nix/store",
		"/nix/var/nix/profiles",
		"/run/current-system",
		"/etc/static",
		"/etc/profiles",
	}
	candidates := systemROBindCandidates(false)
	for _, want := range nixBindPaths {
		if !slices.Contains(candidates, want) {
			t.Fatalf("expected %q in systemROBindCandidates, got %v", want, candidates)
		}
	}

	// Simulate NixOS host binds via appendExistingROBinds (works on non-NixOS CI).
	nixPresent := map[string]bool{
		"/nix/store":            true,
		"/nix/var/nix/profiles": true,
		"/run/current-system":   true,
		"/etc/static":           true,
		"/etc/profiles":         true,
	}
	simNixArgs := appendExistingROBinds(nil, candidates, make(map[string]bool), func(p string) bool {
		return nixPresent[p]
	})
	for _, want := range nixBindPaths {
		if !hasROBind(simNixArgs, want) {
			t.Fatalf("expected --ro-bind %s %s when present, got %v", want, want, simNixArgs)
		}
	}
	simNonNixArgs := appendExistingROBinds(nil, candidates, make(map[string]bool), func(p string) bool {
		return p == "/usr"
	})
	for _, absent := range nixBindPaths {
		if hasROBind(simNonNixArgs, absent) {
			t.Fatalf("did not expect --ro-bind %s %s on non-NixOS host, got %v", absent, absent, simNonNixArgs)
		}
	}

	// Non-NixOS PATH fallback.
	if got := buildSandboxPath(false, "alice", "/nix/store/abc-bash/bin:/tmp/evil", func(string) bool { return true }); got != defaultFHSSandboxPath {
		t.Fatalf("buildSandboxPath(false) = %q, want %q", got, defaultFHSSandboxPath)
	}

	// NixOS PATH filtering: allowlisted /nix/store/ entries pass; /tmp, home, traversal, and missing entries are rejected.
	existingDirs := map[string]bool{
		"/etc/profiles/per-user/alice/bin":  true,
		"/etc/profiles/per-user/bin":        true, // would be hit if USER="." were accepted
		"/etc/profiles/bin":                 true, // would be hit if USER=".." were accepted
		"/nix/var/nix/profiles/default/bin": true,
		"/run/current-system/sw/bin":        true,
		"/nix/store/abc123-coreutils/bin":   true,
		"/nix/store/def456-bash/bin":        true,
		"/nix/store/other/bin":              true,
		"/nix/store":                        true,
		"/nix/store-fake/bin":               true,
		"/tmp/untrusted-sandbox-bin":        true,
		"/home/alice/bin":                   true,
	}
	hostPath := strings.Join([]string{
		"/nix/store/abc123-coreutils/bin",
		"/nix/store/abc123-coreutils/bin", // duplicate
		"/nix/store/def456-bash/bin",
		"/nix/store/missing-pkg/bin",                 // does not exist
		"/nix/store",                                 // bare store root
		"/nix/store-fake/bin",                        // prefix bypass attempt
		"/nix/store/pkg/../other/bin",                // traversal inside /nix/store/
		"/nix/store/../../tmp/untrusted-sandbox-bin", // traversal escaping /nix/store/
		"/tmp/untrusted-sandbox-bin",
		"/home/alice/bin",
		"",
	}, string(os.PathListSeparator))

	gotNixPath := buildSandboxPath(true, "alice", hostPath, func(p string) bool { return existingDirs[p] })
	entries := filepath.SplitList(gotNixPath)
	for _, want := range []string{
		"/etc/profiles/per-user/alice/bin",
		"/nix/var/nix/profiles/default/bin",
		"/run/current-system/sw/bin",
		"/nix/store/abc123-coreutils/bin",
		"/nix/store/def456-bash/bin",
		"/usr/bin",
		"/bin",
	} {
		if !slices.Contains(entries, want) {
			t.Fatalf("expected %q in NixOS sandbox PATH %q", want, gotNixPath)
		}
	}
	for _, forbidden := range []string{
		"/nix/store/missing-pkg/bin",
		"/nix/store",
		"/nix/store-fake/bin",
		"/nix/store/other/bin",
		"/tmp/untrusted-sandbox-bin",
		"/home/alice/bin",
	} {
		if slices.Contains(entries, forbidden) {
			t.Fatalf("did not expect %q in NixOS sandbox PATH %q", forbidden, gotNixPath)
		}
	}

	// Reject ".", "..", slash, backslash, and empty USER values.
	for _, badUser := range []string{"", "   ", ".", "..", "../root", "alice/bob", `alice\bob`} {
		got := buildSandboxPath(true, badUser, "", func(p string) bool { return existingDirs[p] })
		gotEntries := filepath.SplitList(got)
		for _, e := range gotEntries {
			if strings.HasPrefix(e, "/etc/profiles") {
				t.Fatalf("USER=%q unexpectedly added per-user profile dir %q in PATH %q", badUser, e, got)
			}
		}
	}

	// Host-level behavior check.
	if _, err := os.Stat("/nix/store"); err != nil {
		if got := defaultSandboxPath(); got != defaultFHSSandboxPath {
			t.Fatalf("expected FHS defaultSandboxPath %q, got %q", defaultFHSSandboxPath, got)
		}
	} else {
		workDir := t.TempDir()
		args := BuildBwrapArgs(SandboxConfig{WorkingDir: workDir}, workDir)
		for _, p := range nixBindPaths {
			if _, err := os.Stat(p); err == nil && !hasROBind(args, p) {
				t.Fatalf("expected --ro-bind %s %s in args: %v", p, p, args)
			}
		}
	}
}

func TestNixOSSSLCertEnvAllowlist(t *testing.T) {
	existingFiles := map[string]bool{
		"/etc/ssl/certs/ca-bundle.crt":                      true,
		"/nix/store/xyz789-nss-cacert/etc/ssl/certs/ca.crt": true,
		"/nix/store/other/ca.crt":                           true,
		"/etc/shadow":                                       true,
		"/etc/ssl-evil/ca.crt":                              true,
		"/tmp/evil-ca.crt":                                  true,
	}
	isFile := func(p string) bool { return existingFiles[p] }

	// Valid /etc/ssl/ and /nix/store/ paths are allowlisted on NixOS.
	envMap := map[string]string{}
	envSrc := map[string]string{
		"SSL_CERT_FILE":     " /etc/ssl/certs/ca-bundle.crt ",
		"NIX_SSL_CERT_FILE": "/nix/store/xyz789-nss-cacert/etc/ssl/certs/ca.crt",
	}
	applyNixOSSSLCertEnv(envMap, true, func(k string) string { return envSrc[k] }, isFile)
	if envMap["SSL_CERT_FILE"] != "/etc/ssl/certs/ca-bundle.crt" {
		t.Fatalf("unexpected SSL_CERT_FILE = %q", envMap["SSL_CERT_FILE"])
	}
	if envMap["NIX_SSL_CERT_FILE"] != "/nix/store/xyz789-nss-cacert/etc/ssl/certs/ca.crt" {
		t.Fatalf("unexpected NIX_SSL_CERT_FILE = %q", envMap["NIX_SSL_CERT_FILE"])
	}

	// Non-NixOS hosts do not inject cert env vars.
	nonNixEnv := map[string]string{}
	applyNixOSSSLCertEnv(nonNixEnv, false, func(k string) string { return envSrc[k] }, isFile)
	if len(nonNixEnv) != 0 {
		t.Fatalf("expected no cert env vars on non-NixOS host, got %#v", nonNixEnv)
	}

	// Untrusted, traversal, missing, and empty paths must all be rejected.
	rejected := []string{
		"",
		"   ",
		"/tmp/evil-ca.crt",
		"/etc/ssl-evil/ca.crt",
		"/etc/ssl/../shadow",
		"/etc/ssl/certs/../../../tmp/evil-ca.crt",
		"/nix/store/a/../other/ca.crt",
		"/nix/store/missing/ca.crt",
		"/etc/ssl/certs/nonexistent.crt",
	}
	for _, raw := range rejected {
		if got, ok := allowedNixCertPath(raw, isFile); ok {
			t.Fatalf("expected allowedNixCertPath(%q) rejected, got %q", raw, got)
		}
	}
}

func TestValidateConnectPathRejectsSensitiveAndGeminiDirs(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	clearXDGEnv(t)

	stateDir := filepath.Join(fakeHome, ".local", "share", "gemini-desktop")
	store, err := NewFolderStore(stateDir, nil, nil, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	store.SetActiveAccount("acct-1", "User")

	for _, rel := range sensitiveHomeDirs {
		p := filepath.Join(fakeHome, filepath.FromSlash(rel))
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		status, _, merr := store.MountFolder(p)
		if !errors.Is(merr, ErrPathAccessDenied) || status != StatusFailedAccessDenied {
			t.Fatalf("expected MountFolder(%s) denied, got status=%q err=%v", p, status, merr)
		}
	}

	// Subdirectory inside Gemini's own data dir must also be rejected as a connected folder.
	taskDir, err := store.ChatTaskDir("acct-1", "chat-1")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, aerr := store.AttachFolder("chat-1", taskDir); !errors.Is(aerr, ErrPathAccessDenied) || status != StatusFailedAccessDenied {
		t.Fatalf("expected AttachFolder(%s) denied, got status=%q err=%v", taskDir, status, aerr)
	}

	// However, the chat's own taskDir remains authorized for scratch operations,
	// while sibling files in ~/.local/share/gemini-desktop remain denied.
	if _, err := store.AuthorizePath("acct-1", "chat-1", filepath.Join(taskDir, "scratch.txt")); err != nil {
		t.Fatalf("expected own taskDir authorized, got %v", err)
	}
	if _, err := store.AuthorizePath("acct-1", "chat-1", filepath.Join(stateDir, "connected_folders.json")); !errors.Is(err, ErrPathAccessDenied) {
		t.Fatalf("expected connected_folders.json denied, got %v", err)
	}

	// Normal workspace folder succeeds.
	proj := filepath.Join(fakeHome, "workspace")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if status, _, err := store.MountFolder(proj); err != nil || status != StatusNewlyConnected {
		t.Fatalf("expected normal project mountable, got status=%q err=%v", status, err)
	}
}

func TestViewFileHardeningUTF16MaxSizeAndTOCTOU(t *testing.T) {
	disp, _, workDir, _, _ := setupTestEnv(t)
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-1", AccountKey: "acct-1"}

	// UTF-16 LE BOM
	lePath := filepath.Join(workDir, "utf16le.txt")
	if err := os.WriteFile(lePath, encodeUTF16Test("alpha\nbeta\n", true), 0o644); err != nil {
		t.Fatal(err)
	}
	resLE := disp.Dispatch(ctx, ec, "ViewFile", map[string]any{"AbsolutePath": lePath})
	if resLE.Data["error"] != nil {
		t.Fatalf("ViewFile UTF-16 LE error: %#v", resLE.Data)
	}
	contentLE, _ := resLE.Data["content"].(string)
	if !strings.Contains(contentLE, "   1: alpha\n   2: beta\n") {
		t.Fatalf("unexpected UTF-16 LE content: %q", contentLE)
	}

	// UTF-16 BE BOM with non-ASCII text
	bePath := filepath.Join(workDir, "utf16be.txt")
	if err := os.WriteFile(bePath, encodeUTF16Test("你好\n世界\n", false), 0o644); err != nil {
		t.Fatal(err)
	}
	resBE := disp.Dispatch(ctx, ec, "view_file", map[string]any{"absolute_path": bePath})
	if resBE.Data["error"] != nil {
		t.Fatalf("ViewFile UTF-16 BE error: %#v", resBE.Data)
	}
	contentBE, _ := resBE.Data["content"].(string)
	if !strings.Contains(contentBE, "   1: 你好\n   2: 世界\n") {
		t.Fatalf("unexpected UTF-16 BE content: %q", contentBE)
	}

	// Oversized file (> 4 MiB) returns soft error suggesting run_command.
	bigPath := filepath.Join(workDir, "huge.log")
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxViewFileBytes + 1); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	resBig := disp.Dispatch(ctx, ec, "ViewFile", map[string]any{"AbsolutePath": bigPath})
	errMsg, _ := resBig.Data["error"].(string)
	if !strings.Contains(errMsg, "run_command") {
		t.Fatalf("expected oversized soft error mentioning run_command, got %#v", resBig.Data)
	}

	// Symlink escape via ViewFile and TOCTOU direct safeReadFileInRoots.
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("top-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	symFile := filepath.Join(workDir, "escape-file")
	if err := os.Symlink(outsideFile, symFile); err != nil {
		t.Fatal(err)
	}
	resSym := disp.Dispatch(ctx, ec, "ViewFile", map[string]any{"AbsolutePath": symFile})
	if resSym.Data["error"] == nil {
		t.Fatalf("expected ViewFile symlink escape soft error, got %#v", resSym.Data)
	}
	if _, err := safeReadFileInRoots(symFile, []string{workDir}, maxViewFileBytes); !errors.Is(err, errSymlinkRace) {
		t.Fatalf("expected errSymlinkRace for file symlink, got %v", err)
	}
	symDir := filepath.Join(workDir, "escape-dir")
	if err := os.Symlink(outsideDir, symDir); err != nil {
		t.Fatal(err)
	}
	if _, err := safeReadFileInRoots(filepath.Join(symDir, "secret.txt"), []string{workDir}, maxViewFileBytes); !errors.Is(err, errSymlinkRace) {
		t.Fatalf("expected errSymlinkRace for parent dir symlink, got %v", err)
	}
}

func TestSearchUnreadableAndLargeFiles(t *testing.T) {
	disp, _, workDir, _, _ := setupTestEnv(t)
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-1", AccountKey: "acct-1"}

	if err := os.WriteFile(filepath.Join(workDir, "ok.txt"), []byte("needle here\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	lockedDir := filepath.Join(workDir, "locked")
	if err := os.MkdirAll(lockedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lockedDir, "hidden.txt"), []byte("needle hidden\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(lockedDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(lockedDir, 0o755) })

	outsideDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outsideDir, "ext.txt"), []byte("needle ext\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unconnectedLink := filepath.Join(workDir, "ext-link")
	if err := os.Symlink(outsideDir, unconnectedLink); err != nil {
		t.Fatal(err)
	}

	largeFile := filepath.Join(workDir, "large.txt")
	lf, err := os.Create(largeFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lf.WriteString("needle large\n"); err != nil {
		lf.Close()
		t.Fatal(err)
	}
	if err := lf.Truncate(maxGrepFileBytes + 64); err != nil {
		lf.Close()
		t.Fatal(err)
	}
	lf.Close()

	// FindByName should report unreadable paths and note.
	fn := disp.Dispatch(ctx, ec, "FindByName", map[string]any{
		"SearchDirectory": workDir,
		"Pattern":         "*.txt",
	})
	unreadableFN, _ := fn.Data["unreadable"].([]string)
	if !slices.Contains(unreadableFN, lockedDir) || !slices.Contains(unreadableFN, unconnectedLink) {
		t.Fatalf("FindByName expected unreadable containing %q and %q, got %#v", lockedDir, unconnectedLink, fn.Data)
	}
	if note, _ := fn.Data["note"].(string); note == "" {
		t.Fatalf("FindByName expected note for unreadable dirs, got %#v", fn.Data)
	}

	// GrepSearch should report unreadable paths, skipped_large_files, and note.
	gs := disp.Dispatch(ctx, ec, "GrepSearch", map[string]any{
		"SearchPath": workDir,
		"Query":      "needle",
	})
	if gs.Data["match_count"] != 1 {
		t.Fatalf("GrepSearch expected 1 match from ok.txt, got %#v", gs.Data)
	}
	unreadableGS, _ := gs.Data["unreadable"].([]string)
	if !slices.Contains(unreadableGS, lockedDir) || !slices.Contains(unreadableGS, unconnectedLink) {
		t.Fatalf("GrepSearch expected unreadable containing %q and %q, got %#v", lockedDir, unconnectedLink, gs.Data)
	}
	skippedGS, _ := gs.Data["skipped_large_files"].([]string)
	if !slices.Contains(skippedGS, largeFile) {
		t.Fatalf("GrepSearch expected skipped_large_files containing %q, got %#v", largeFile, gs.Data)
	}
	noteGS, _ := gs.Data["note"].(string)
	if !strings.Contains(noteGS, "unreadable") || !strings.Contains(noteGS, "exceeding") {
		t.Fatalf("GrepSearch expected descriptive note, got %#v", gs.Data)
	}
}

func TestCommandManagerTerminateChatAndAll(t *testing.T) {
	sb := NewSandbox()
	sb.SetForceFallbackForTest(true)
	cm := NewCommandManager(sb)
	workDir := t.TempDir()

	startSleep := func(chatID string) (string, int) {
		res, err := cm.Start(chatID, "sleep 30 & echo $!; wait", workDir, []string{workDir}, "", false, 200)
		if err != nil {
			t.Fatalf("Start(%s): %v", chatID, err)
		}
		if res["status"] != "background" {
			t.Fatalf("expected background, got %#v", res)
		}
		cmdID := res["command_id"].(string)

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			st, err := cm.Status(chatID, cmdID, 0, 0)
			if err != nil {
				t.Fatalf("Status: %v", err)
			}
			snap, _ := st["stdout_snapshot"].(string)
			if pidStr := strings.TrimSpace(snap); pidStr != "" {
				pid, perr := strconv.Atoi(pidStr)
				if perr != nil {
					t.Fatalf("invalid child pid %q: %v", pidStr, perr)
				}
				return cmdID, pid
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for child sleep pid")
		return "", 0
	}

	cmd1, pid1 := startSleep("chat-1")
	cmd2, pid2 := startSleep("chat-2")

	isProcessTerminated := func(pid int) (bool, string) {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return true, "ESRCH"
		}
		statBytes, rerr := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if os.IsNotExist(rerr) {
			return true, "no-proc"
		}
		if rerr == nil {
			stat := string(statBytes)
			if rparen := strings.LastIndexByte(stat, ')'); rparen >= 0 && rparen+2 < len(stat) {
				state := stat[rparen+2]
				if state == 'Z' || state == 'X' {
					return true, fmt.Sprintf("state=%c", state)
				}
				return false, fmt.Sprintf("kill=%v state=%c", err, state)
			}
		}
		return false, fmt.Sprintf("kill=%v proc=%v", err, rerr)
	}

	// TerminateChat("chat-1") kills sleep1 and clears only chat-1 entries.
	cm.TerminateChat("chat-1")
	if _, err := cm.Status("chat-1", cmd1, 0, 0); err == nil {
		t.Fatalf("expected chat-1 command removed from map after TerminateChat")
	}
	if gone, detail := isProcessTerminated(pid1); !gone {
		t.Fatalf("expected child sleep pid1=%d gone, got %s", pid1, detail)
	}
	if st2, err := cm.Status("chat-2", cmd2, 0, 0); err != nil || st2["status"] != "background" {
		t.Fatalf("expected chat-2 still running, got st=%#v err=%v", st2, err)
	}

	// TerminateAll() kills remaining processes and clears map.
	cm.TerminateAll()
	if _, err := cm.Status("chat-2", cmd2, 0, 0); err == nil {
		t.Fatalf("expected chat-2 command removed from map after TerminateAll")
	}
	if gone, detail := isProcessTerminated(pid2); !gone {
		t.Fatalf("expected child sleep pid2=%d gone, got %s", pid2, detail)
	}
	cm.mu.Lock()
	remaining := len(cm.items)
	cm.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected empty CommandManager items after TerminateAll, got %d", remaining)
	}
}

func TestStartPeriodicSweep(t *testing.T) {
	tasksBase := t.TempDir()
	oldTime := time.Now().Add(-40 * 24 * time.Hour)

	makeExpiredBackup := func(chat string) string {
		bDir := filepath.Join(tasksBase, "acct-1", chat, "backups")
		if err := os.MkdirAll(bDir, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(bDir, oldTime, oldTime)
		return bDir
	}

	first := makeExpiredBackup("chat-first")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		StartPeriodicSweep(ctx, tasksBase, 25*time.Millisecond, 30*24*time.Hour, 30*24*time.Hour, nil)
	}()

	waitGone := func(path string) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(path); os.IsNotExist(err) {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("expected %s to be swept", path)
	}

	// Initial immediate sweep removes first backup dir.
	waitGone(first)

	// Periodic tick removes second expired backup dir created afterward.
	second := makeExpiredBackup("chat-second")
	waitGone(second)

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("StartPeriodicSweep did not exit after ctx cancellation")
	}
}
