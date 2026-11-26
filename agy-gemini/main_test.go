package main

import (
	"bytes"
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
	if err := syncCLITokenFiles(dir, "acc-1", "ref-1", 1700000000); err != nil {
		t.Fatalf("syncCLITokenFiles failed: %v", err)
	}

	marker := filepath.Join(dir, "antigravity-cli", "cache", "antigravity-keyring-unavailable")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected keyring marker at %s: %v", marker, err)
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
		AuthMethod string `json:"auth_method"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal token file: %v", err)
	}
	if got.AuthMethod != "consumer" || got.Token.AccessToken != "acc-1" || got.Token.RefreshToken != "ref-1" || got.Token.TokenType != "Bearer" || got.Token.Expiry != "2023-11-14T22:13:20Z" {
		t.Fatalf("unexpected token json: %+v", got)
	}
}
