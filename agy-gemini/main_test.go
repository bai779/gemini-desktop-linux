package main

import (
	"bytes"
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
			name:    "passthrough hub-port",
			args:    []string{"--hub-port", "4401"},
			wantCfg: "/def.json",
			wantSub: "run",
			want:    []string{"--hub-port", "4401"},
		},
		{
			name:    "config before login",
			args:    []string{"--config", "/x.json", "login", "--no-open"},
			wantCfg: "/x.json",
			wantSub: "login",
			want:    []string{"--no-open"},
		},
		{
			name:    "config equals before hub-port",
			args:    []string{"--config=/x.json", "--hub-port", "4401"},
			wantCfg: "/x.json",
			wantSub: "run",
			want:    []string{"--hub-port", "4401"},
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
