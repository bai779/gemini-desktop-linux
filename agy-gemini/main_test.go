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
		wantSub string
		want    []string
	}{
		{
			name:    "default cli passthrough",
			args:    []string{"-p", "hi"},
			wantCfg: "/def.json",
			wantSub: "cli",
			want:    []string{"-p", "hi"},
		},
		{
			name:    "explicit hub subcommand",
			args:    []string{"hub", "--hub-port", "4401"},
			wantCfg: "/def.json",
			wantSub: "hub",
			want:    []string{"--hub-port", "4401"},
		},
		{
			name:    "run alias maps to cli",
			args:    []string{"run", "models"},
			wantCfg: "/def.json",
			wantSub: "cli",
			want:    []string{"models"},
		},
		{
			name:    "config before login",
			args:    []string{"--config", "/x.json", "login", "--no-open"},
			wantCfg: "/x.json",
			wantSub: "login",
			want:    []string{"--no-open"},
		},
		{
			name:    "config equals before cli flag",
			args:    []string{"--config=/x.json", "--model", "gemini-3.8-flash-low"},
			wantCfg: "/x.json",
			wantSub: "cli",
			want:    []string{"--model", "gemini-3.8-flash-low"},
		},
		{
			name:    "token subcommand",
			args:    []string{"token"},
			wantCfg: "/def.json",
			wantSub: "token",
			want:    []string{},
		},
		{
			name:    "cookies subcommand",
			args:    []string{"cookies"},
			wantCfg: "/def.json",
			wantSub: "cookies",
			want:    []string{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, sub, rest := parseGlobalArgs(tc.args, "/def.json")
			if cfg != tc.wantCfg || sub != tc.wantSub || !reflect.DeepEqual(rest, tc.want) {
				t.Fatalf("got (%q, %q, %v), want (%q, %q, %v)", cfg, sub, rest, tc.wantCfg, tc.wantSub, tc.want)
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
