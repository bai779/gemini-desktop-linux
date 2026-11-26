package main

import (
	"bytes"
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
