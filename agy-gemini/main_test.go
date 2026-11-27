package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDefaultClientSecret(t *testing.T) {
	s := defaultClientSecret()
	if len(s) != 35 {
		t.Fatalf("expected length 35, got %d", len(s))
	}
	if !strings.HasPrefix(s, "GOCSPX-") {
		t.Fatalf("expected prefix GOCSPX-, got %q", s[:min(len(s), 7)])
	}
	if !strings.HasSuffix(s, "BRsn") {
		t.Fatalf("expected suffix BRsn, got %q", s[len(s)-4:])
	}
}

func TestOAuthTokenResponse(t *testing.T) {
	got := oauthTokenResponse("acc", "ref", 1700000000)
	if len(got) == 0 {
		t.Fatal("expected non-empty protobuf payload")
	}
	for _, want := range [][]byte{[]byte("acc"), []byte("Bearer"), []byte("ref")} {
		if !bytes.Contains(got, want) {
			t.Fatalf("expected payload to contain %q", want)
		}
	}
	// Field 1 (token_info) wire type 2 (length-delimited) => tag 0x0a.
	if got[0] != 0x0a {
		t.Fatalf("expected outer tag 0x0a, got 0x%02x", got[0])
	}
}

func TestParseGlobalArgs(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		wantCfg string
		wantAcc string
		wantSub string
		want    []string
	}{
		{
			name:    "default cli passthrough",
			args:    []string{"-p", "hi"},
			wantSub: "cli",
			want:    []string{"-p", "hi"},
		},
		{
			name:    "account short flag before cli",
			args:    []string{"-a", "work", "-p", "hi"},
			wantAcc: "work",
			wantSub: "cli",
			want:    []string{"-p", "hi"},
		},
		{
			name:    "account equals before hub",
			args:    []string{"--account=bob@gmail.com", "hub", "--hub-port", "4401"},
			wantAcc: "bob@gmail.com",
			wantSub: "hub",
			want:    []string{"--hub-port", "4401"},
		},
		{
			name:    "config and account before login",
			args:    []string{"--config", "/x.json", "-a", "work", "login", "--no-open"},
			wantCfg: "/x.json",
			wantAcc: "work",
			wantSub: "login",
			want:    []string{"--no-open"},
		},
		{
			name:    "run alias maps to cli",
			args:    []string{"run", "models"},
			wantSub: "cli",
			want:    []string{"models"},
		},
		{
			name:    "accounts and aliases",
			args:    []string{"ls"},
			wantSub: "accounts",
			want:    []string{},
		},
		{
			name:    "switch alias maps to use",
			args:    []string{"switch", "work"},
			wantSub: "use",
			want:    []string{"work"},
		},
		{
			name:    "rm alias maps to remove",
			args:    []string{"rm", "work"},
			wantSub: "remove",
			want:    []string{"work"},
		},
		{
			name:    "logout alias maps to remove",
			args:    []string{"logout"},
			wantSub: "remove",
			want:    []string{},
		},
		{
			name:    "token and cookies subcommands",
			args:    []string{"cookies"},
			wantSub: "cookies",
			want:    []string{},
		},
		{
			name:    "help subcommand",
			args:    []string{"help"},
			wantSub: "help",
			want:    []string{},
		},
		{
			name:    "help short and long flags",
			args:    []string{"--help"},
			wantSub: "help",
			want:    []string{},
		},
		{
			name:    "subcommand help passes through",
			args:    []string{"login", "--help"},
			wantSub: "login",
			want:    []string{"--help"},
		},
		{
			name:    "connector subcommand with flags",
			args:    []string{"connector", "--mock-cloud", "--device-id", "dev-1"},
			wantSub: "connector",
			want:    []string{"--mock-cloud", "--device-id", "dev-1"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, acc, sub, rest, err := parseGlobalArgs(tc.args)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg != tc.wantCfg || acc != tc.wantAcc || sub != tc.wantSub || !reflect.DeepEqual(rest, tc.want) {
				t.Fatalf("got (%q, %q, %q, %v), want (%q, %q, %q, %v)", cfg, acc, sub, rest, tc.wantCfg, tc.wantAcc, tc.wantSub, tc.want)
			}
		})
	}
}

func TestParseRunArgs(t *testing.T) {
	cases := []struct {
		name      string
		args      []string
		wantAgy   string
		wantPort  int
		wantExtra []string
	}{
		{
			name:      "mixed port and passthrough",
			args:      []string{"--port", "1234", "--hub-port", "4401", "--gemini_dir=/tmp/g"},
			wantAgy:   "agy",
			wantPort:  1234,
			wantExtra: []string{"--hub-port", "4401", "--gemini_dir=/tmp/g"},
		},
		{
			name:      "equals syntax",
			args:      []string{"--agy=/usr/bin/agy", "--hub-port=4401"},
			wantAgy:   "/usr/bin/agy",
			wantPort:  0,
			wantExtra: []string{"--hub-port=4401"},
		},
		{
			name:      "double dash preserves port",
			args:      []string{"--", "--port", "9999"},
			wantAgy:   "agy",
			wantPort:  0,
			wantExtra: []string{"--port", "9999"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agy, port, extra, err := parseRunArgs(tc.args)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if agy != tc.wantAgy || port != tc.wantPort || !reflect.DeepEqual(extra, tc.wantExtra) {
				t.Fatalf("got (%q, %d, %v), want (%q, %d, %v)", agy, port, extra, tc.wantAgy, tc.wantPort, tc.wantExtra)
			}
		})
	}
}

func TestExtractGeminiDir(t *testing.T) {
	if d, ok := extractGeminiDir([]string{"--gemini_dir=/a/b", "-p", "hi"}); !ok || d != "/a/b" {
		t.Fatalf("got (%q, %v), want (/a/b, true)", d, ok)
	}
	if d, ok := extractGeminiDir([]string{"--gemini_dir", "/c/d", "models"}); !ok || d != "/c/d" {
		t.Fatalf("got (%q, %v), want (/c/d, true)", d, ok)
	}
	if d, ok := extractGeminiDir([]string{"models"}); ok || d != "" {
		t.Fatalf("got (%q, %v), want (\"\", false)", d, ok)
	}
}

func TestSyncCLITokenFiles(t *testing.T) {
	dir := t.TempDir()
	if err := syncCLITokenFiles(dir, "acc-1", "ref-1", 1700000000, "u@example.com"); err != nil {
		t.Fatalf("syncCLITokenFiles failed: %v", err)
	}

	marker := filepath.Join(dir, "antigravity-cli", "cache", "antigravity-keyring-unavailable")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected keyring marker at %s: %v", marker, err)
	}

	statePath := filepath.Join(dir, "antigravity-cli", "antigravity_state.pbtxt")
	stateRaw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("expected seeded state file at %s: %v", statePath, err)
	}
	if !bytes.Contains(stateRaw, []byte("AGENT_ONBOARDING_STATE_COMPLETED")) {
		t.Fatalf("unexpected state file content: %q", string(stateRaw))
	}

	tokPath := filepath.Join(dir, "antigravity-cli", "antigravity-oauth-token")
	info, err := os.Stat(tokPath)
	if err != nil {
		t.Fatalf("expected token file at %s: %v", tokPath, err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected perm 0600, got %o", info.Mode().Perm())
	}

	raw, err := os.ReadFile(tokPath)
	if err != nil {
		t.Fatalf("read token file: %v", err)
	}
	var got struct {
		Token struct {
			AccessToken  string `json:"access_token"`
			TokenType    string `json:"token_type"`
			RefreshToken string `json:"refresh_token"`
			Expiry       string `json:"expiry"`
		} `json:"token"`
		AuthMethod   string `json:"auth_method"`
		IDTokenEmail string `json:"id_token_email"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal token file: %v", err)
	}
	if got.AuthMethod != "consumer" || got.IDTokenEmail != "u@example.com" || got.Token.AccessToken != "acc-1" || got.Token.RefreshToken != "ref-1" || got.Token.TokenType != "Bearer" || got.Token.Expiry != "2023-11-14T22:13:20Z" {
		t.Fatalf("unexpected token json: %+v", got)
	}
}

func TestEmbeddedAssets(t *testing.T) {
	if !bytes.Contains(antigravityStatePbtxt, []byte("AGENT_ONBOARDING_STATE_COMPLETED")) {
		t.Fatalf("unexpected embedded antigravity_state.pbtxt: %q", string(antigravityStatePbtxt))
	}
	if !strings.Contains(authCompletionHTML, "{{SPARKLE}}") || !strings.Contains(authCompletionHTML, "{{TITLE}}") {
		t.Fatalf("unexpected embedded auth_completion.html")
	}
	if !strings.Contains(sparkleSVG, "<svg") {
		t.Fatalf("unexpected embedded sparkle.svg")
	}
}

func TestRenderCompletionPage(t *testing.T) {
	page := renderCompletionPage(true, "You're signed in", "Close this tab.")
	for _, ph := range []string{"{{SPARKLE}}", "{{TITLE}}", "{{MESSAGE}}", "{{RETURN_URL}}", "{{BUTTON_LABEL}}", "{{SCRIPT}}"} {
		if strings.Contains(page, ph) {
			t.Fatalf("placeholder %s was not replaced", ph)
		}
	}
	if !strings.Contains(page, "<svg") || !strings.Contains(page, "You&#39;re signed in") {
		t.Fatalf("rendered page missing expected content")
	}
}

func TestDefaultScopesCount(t *testing.T) {
	fields := strings.Fields(defaultScopes)
	if len(fields) != 19 {
		t.Fatalf("expected 19 scopes, got %d: %v", len(fields), fields)
	}
	joined := " " + defaultScopes + " "
	for _, want := range []string{"https://www.googleapis.com/auth/gemini", "https://www.googleapis.com/auth/aicode", "https://www.googleapis.com/auth/flexible-api"} {
		if !strings.Contains(joined, " "+want+" ") {
			t.Fatalf("missing scope %s", want)
		}
	}
}

func TestDecodeIDTokenClaimsAndStripXSSI(t *testing.T) {
	pay := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"123","email":"a@b.com","hd":"b.com"}`))
	sub, email, hd := decodeIDTokenClaims("hdr." + pay + ".sig")
	if sub != "123" || email != "a@b.com" || hd != "b.com" {
		t.Fatalf("got (%q, %q, %q)", sub, email, hd)
	}

	stripped := stripXSSIPrefix([]byte(")]}'\n{\"ok\":true}"))
	if string(stripped) != `{"ok":true}` {
		t.Fatalf("unexpected stripped output: %q", string(stripped))
	}
}

func TestSeedOnboardingState(t *testing.T) {
	p := filepath.Join(t.TempDir(), "antigravity", "antigravity_state.pbtxt")
	if err := seedOnboardingState(p); err != nil {
		t.Fatalf("seedOnboardingState failed: %v", err)
	}
	if err := os.WriteFile(p, []byte("custom\n"), 0o600); err != nil {
		t.Fatalf("write custom: %v", err)
	}
	if err := seedOnboardingState(p); err != nil {
		t.Fatalf("second seedOnboardingState failed: %v", err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "custom\n" {
		t.Fatalf("existing state file was overwritten: %q", string(got))
	}
}

func TestSaveConfigAtomic(t *testing.T) {
	dir := t.TempDir()
	mu.Lock()
	oldPath, oldConf := path, conf
	path = filepath.Join(dir, "accounts", "a", "config.json")
	conf = Config{ClientID: "cid", AccessToken: "tok", Expiry: 123}
	mu.Unlock()
	defer func() {
		mu.Lock()
		path, conf = oldPath, oldConf
		mu.Unlock()
	}()

	if err := saveConfig(); err != nil {
		t.Fatalf("saveConfig failed: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat saved config: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected perm 0600, got %o", info.Mode().Perm())
	}
}

func TestAccountStoreLifecycle(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "a/b", "a\\b", "a b"} {
		if validateAccountName(bad) == nil {
			t.Fatalf("expected error for invalid account name %q", bad)
		}
	}

	base := t.TempDir()
	t.Setenv("AGY_GEMINI_ACCOUNT", "")

	// Legacy config.json fallback
	if err := writeFileAtomic(legacyConfigPath(base), []byte(`{"email":"old@example.com"}`), 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	acc, cfgP, gemD, err := resolveTarget(base, "", "")
	if err != nil || acc != "default" || cfgP != legacyConfigPath(base) || gemD != filepath.Join(base, "gemini") {
		t.Fatalf("legacy resolve got (%q, %q, %q, %v)", acc, cfgP, gemD, err)
	}

	// Two named accounts with independent config & gemini dirs
	for _, tc := range []struct{ name, email string }{
		{"alice@gmail.com", "alice@gmail.com"},
		{"work", "work@corp.com"},
	} {
		p := filepath.Join(base, "accounts", tc.name, "config.json")
		if err := writeFileAtomic(p, []byte(`{"email":"`+tc.email+`"}`), 0o600); err != nil {
			t.Fatalf("write %s: %v", tc.name, err)
		}
	}
	names, err := listAccountNames(base)
	if err != nil {
		t.Fatalf("listAccountNames: %v", err)
	}
	if !reflect.DeepEqual(names, []string{"alice@gmail.com", "default", "work"}) {
		t.Fatalf("got names %v", names)
	}

	if err := writeActiveAccount(base, "work"); err != nil {
		t.Fatalf("writeActiveAccount: %v", err)
	}
	if got := readActiveAccount(base); got != "work" {
		t.Fatalf("readActiveAccount got %q, want work", got)
	}

	acc1, cfg1, gem1, _ := resolveTarget(base, "", "alice@gmail.com")
	acc2, cfg2, gem2, _ := resolveTarget(base, "", "")
	if acc1 != "alice@gmail.com" || acc2 != "work" || cfg1 == cfg2 || gem1 == gem2 {
		t.Fatalf("accounts not isolated: (%q,%q,%q) vs (%q,%q,%q)", acc1, cfg1, gem1, acc2, cfg2, gem2)
	}

	// cmdRemove active account falls back to remaining account
	oldBase, oldExplicitCfg := baseDir, explicitConfig
	baseDir, explicitConfig = base, false
	defer func() { baseDir, explicitConfig = oldBase, oldExplicitCfg }()
	if err := cmdRemove([]string{"work"}); err != nil {
		t.Fatalf("cmdRemove work failed: %v", err)
	}
	if got := readActiveAccount(base); got != "alice@gmail.com" {
		t.Fatalf("expected active fallback to alice@gmail.com, got %q", got)
	}
}

func TestPrintHelp(t *testing.T) {
	var buf bytes.Buffer
	printHelp(&buf)
	out := buf.String()
	for _, want := range []string{
		"--account", "--config", "cli", "hub", "connector", "login", "accounts", "use", "remove",
		"token", "cookies", "help", "--no-cookie-exchange", "AGY_GEMINI_ACCOUNT",
		"accounts/<name>/gemini/", "--hub-port 4401",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("help output missing %q", want)
		}
	}
}
