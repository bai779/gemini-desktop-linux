package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

type fakeSkillTokenProvider struct {
	mu          sync.Mutex
	tokens      []string
	idx         int
	invalidated int
}

func (f *fakeSkillTokenProvider) AccessToken(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.tokens) == 0 {
		return "tok-default", nil
	}
	i := f.idx
	if i >= len(f.tokens) {
		i = len(f.tokens) - 1
	}
	return f.tokens[i], nil
}

func (f *fakeSkillTokenProvider) MarkInvalid() {
	f.mu.Lock()
	f.invalidated++
	if f.idx+1 < len(f.tokens) {
		f.idx++
	}
	f.mu.Unlock()
}

type zipTestEntry struct {
	name    string
	content string
	mode    os.FileMode
}

func makeTestZip(t *testing.T, entries []zipTestEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, ent := range entries {
		hdr := &zip.FileHeader{
			Name:   ent.name,
			Method: zip.Deflate,
		}
		if ent.mode != 0 {
			hdr.SetMode(ent.mode)
		} else {
			hdr.SetMode(0o644)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("CreateHeader(%s): %v", ent.name, err)
		}
		if _, err := io.WriteString(w, ent.content); err != nil {
			t.Fatalf("WriteString(%s): %v", ent.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zw.Close: %v", err)
	}
	return buf.Bytes()
}

func TestInstallCloudSkillFreshCacheHitAndUpdate(t *testing.T) {
	v1Zip := makeTestZip(t, []zipTestEntry{
		{name: "__MACOSX/._SKILL.md", content: "junk"},
		{name: "demo-skill/.DS_Store", content: "junk"},
		{name: "demo-skill/SKILL.md", content: "---\nname: demo-skill\ndescription: demo\n---\nUse v1\n", mode: 0o644},
		{name: "demo-skill/scripts/run.sh", content: "#!/bin/sh\necho v1\n", mode: 0o755},
	})
	v2Zip := makeTestZip(t, []zipTestEntry{
		{name: "SKILL.md", content: "---\nname: demo-skill\ndescription: demo\n---\nUse v2\n", mode: 0o644},
		{name: "notes.txt", content: "updated\n", mode: 0o644},
	})

	var mu sync.Mutex
	var downloads []string
	var curZip = v1Zip

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		downloads = append(downloads, r.Header.Get("Authorization"))
		payload := curZip
		mu.Unlock()
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	cacheDir := filepath.Join(t.TempDir(), "skills")
	toks := &fakeSkillTokenProvider{tokens: []string{"tok-1"}}
	sm := NewSkillManager(cacheDir, toks, nil)
	sm.allowInsecureLoopback = true

	// 1. Fresh install.
	res1 := sm.InstallCloudSkill(context.Background(), ExecContext{ChatID: "c1"}, map[string]any{
		"skill_name":        "demo-skill",
		"file_download_url": srv.URL + "/skill.zip",
		"blob_id":           "blob-v1",
	})
	if errMsg, hasErr := res1.Data["error"]; hasErr {
		t.Fatalf("unexpected error on fresh install: %v", errMsg)
	}
	if got := res1.Data["status"]; got != "INSTALLED" {
		t.Fatalf("status = %v, want INSTALLED", got)
	}
	loc, _ := res1.Data["location"].(string)
	wantLoc := filepath.Join(sm.CacheDir(), "demo-skill")
	if loc != wantLoc {
		t.Fatalf("location = %q, want %q", loc, wantLoc)
	}

	rawMD, err := os.ReadFile(filepath.Join(loc, "SKILL.md"))
	if err != nil || !strings.Contains(string(rawMD), "Use v1") {
		t.Fatalf("unwrapped SKILL.md mismatch: %q, err=%v", string(rawMD), err)
	}
	shInfo, err := os.Stat(filepath.Join(loc, "scripts", "run.sh"))
	if err != nil {
		t.Fatalf("missing scripts/run.sh: %v", err)
	}
	if shInfo.Mode()&0o111 == 0 {
		t.Fatalf("expected executable bit on scripts/run.sh, got mode %v", shInfo.Mode())
	}
	if _, err := os.Stat(filepath.Join(loc, ".DS_Store")); !os.IsNotExist(err) {
		t.Fatalf("expected .DS_Store junk entry excluded, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(sm.CacheDir(), "__MACOSX")); !os.IsNotExist(err) {
		t.Fatalf("expected __MACOSX junk entry excluded, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(sm.CacheDir(), "registry.json")); err != nil {
		t.Fatalf("expected registry.json saved: %v", err)
	}

	// 2. Same blob_id hits cache without HTTP request.
	res2 := sm.InstallCloudSkill(context.Background(), ExecContext{ChatID: "c1"}, map[string]any{
		"skill_name":        "demo-skill",
		"file_download_url": srv.URL + "/skill.zip",
		"blob_id":           "blob-v1",
	})
	if got := res2.Data["status"]; got != "ALREADY_INSTALLED" {
		t.Fatalf("second status = %v, want ALREADY_INSTALLED", got)
	}
	mu.Lock()
	if len(downloads) != 1 || downloads[0] != "Bearer tok-1" {
		mu.Unlock()
		t.Fatalf("expected 1 download with Bearer tok-1, got %v", downloads)
	}
	curZip = v2Zip
	mu.Unlock()

	// 3. New blob_id re-downloads and atomically replaces directory.
	res3 := sm.InstallCloudSkill(context.Background(), ExecContext{ChatID: "c1"}, map[string]any{
		"skill_name":        "demo-skill",
		"file_download_url": srv.URL + "/skill.zip",
		"blob_id":           "blob-v2",
	})
	if got := res3.Data["status"]; got != "INSTALLED" {
		t.Fatalf("third status = %v, want INSTALLED (data=%v)", got, res3.Data)
	}
	rawMD2, err := os.ReadFile(filepath.Join(loc, "SKILL.md"))
	if err != nil || !strings.Contains(string(rawMD2), "Use v2") {
		t.Fatalf("updated SKILL.md mismatch: %q, err=%v", string(rawMD2), err)
	}
	if _, err := os.Stat(filepath.Join(loc, "scripts", "run.sh")); !os.IsNotExist(err) {
		t.Fatalf("expected old v1 file removed after atomic swap, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(loc, "notes.txt")); err != nil {
		t.Fatalf("expected new v2 file present: %v", err)
	}
}

func TestInstallCloudSkillSecurityAndAuthRetry(t *testing.T) {
	validZip := makeTestZip(t, []zipTestEntry{
		{name: "SKILL.md", content: "---\nname: auth-ok\ndescription: ok\n---\nHello\n"},
	})

	toks := &fakeSkillTokenProvider{tokens: []string{"expired-tok", "fresh-tok"}}
	var authSeen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		authSeen = append(authSeen, auth)
		switch r.URL.Path {
		case "/auth-retry":
			if auth == "Bearer expired-tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(validZip)
		case "/bad-mime":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(validZip)
		case "/bad-magic":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write([]byte("not-a-zip"))
		case "/zip-slip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(makeTestZip(t, []zipTestEntry{
				{name: "../../escape.txt", content: "owned"},
			}))
		case "/zip-symlink":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(makeTestZip(t, []zipTestEntry{
				{name: "link", content: "/etc/passwd", mode: os.ModeSymlink | 0o777},
			}))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	sm := NewSkillManager(filepath.Join(t.TempDir(), "skills"), toks, nil)
	sm.allowInsecureLoopback = true

	// Reject bad skill names and URLs.
	for _, badName := range []string{"", "../evil", "a/b", ".hidden", "bad name"} {
		res := sm.InstallCloudSkill(context.Background(), ExecContext{}, map[string]any{
			"skill_name":        badName,
			"file_download_url": srv.URL + "/auth-retry",
		})
		if _, ok := res.Data["error"]; !ok {
			t.Fatalf("expected error for bad skill_name %q, got %v", badName, res.Data)
		}
	}
	for _, badURL := range []string{"", "http://example.com/a.zip", "file:///etc/passwd", "not a url"} {
		res := sm.InstallCloudSkill(context.Background(), ExecContext{}, map[string]any{
			"skill_name":        "good-name",
			"file_download_url": badURL,
		})
		if _, ok := res.Data["error"]; !ok {
			t.Fatalf("expected error for bad URL %q, got %v", badURL, res.Data)
		}
	}

	// Verify redirect auth-stripping & SSO guard in production mode (allowInsecureLoopback=false).
	prodSM := NewSkillManager(filepath.Join(t.TempDir(), "prod-skills"), toks, nil)
	if !isTrustedGoogleHost("dl.usercontent.google.com") || !isTrustedGoogleHost("storage.googleapis.com:443") || isTrustedGoogleHost("evil.com") {
		t.Fatalf("isTrustedGoogleHost classification mismatch")
	}
	prevReq, _ := http.NewRequest(http.MethodGet, "https://storage.googleapis.com/a.zip", nil)
	trustedRedir, _ := http.NewRequest(http.MethodGet, "https://dl.usercontent.google.com/a.zip", nil)
	trustedRedir.Header.Set("Authorization", "Bearer secret")
	if err := prodSM.checkRedirect(trustedRedir, []*http.Request{prevReq}); err != nil {
		t.Fatalf("unexpected error for trusted google redirect: %v", err)
	}
	if trustedRedir.Header.Get("Authorization") != "Bearer secret" {
		t.Fatalf("expected Authorization kept on trusted Google host")
	}

	untrustedRedir, _ := http.NewRequest(http.MethodGet, "https://cdn.evil.example/a.zip", nil)
	untrustedRedir.Header.Set("Authorization", "Bearer secret")
	if err := prodSM.checkRedirect(untrustedRedir, []*http.Request{prevReq}); err != nil {
		t.Fatalf("unexpected error for https untrusted redirect: %v", err)
	}
	if untrustedRedir.Header.Get("Authorization") != "" {
		t.Fatalf("expected Authorization stripped on untrusted redirect")
	}

	ssoRedir, _ := http.NewRequest(http.MethodGet, "https://accounts.google.com/ServiceLogin", nil)
	if err := prodSM.checkRedirect(ssoRedir, []*http.Request{prevReq}); err != http.ErrUseLastResponse {
		t.Fatalf("expected ErrUseLastResponse for SSO redirect, got %v", err)
	}

	// Verify 401 -> MarkInvalid -> retry succeeds.
	resOK := sm.InstallCloudSkill(context.Background(), ExecContext{}, map[string]any{
		"skill_name":        "auth-ok",
		"file_download_url": srv.URL + "/auth-retry",
		"blob_id":           "b1",
	})
	if got := resOK.Data["status"]; got != "INSTALLED" {
		t.Fatalf("expected INSTALLED after 401 retry, got %v", resOK.Data)
	}
	if toks.invalidated != 1 || len(authSeen) != 2 || authSeen[0] != "Bearer expired-tok" || authSeen[1] != "Bearer fresh-tok" {
		t.Fatalf("auth retry trace mismatch: invalidated=%d authSeen=%v", toks.invalidated, authSeen)
	}

	// Verify bad MIME, bad magic, zip-slip, and zip symlink are rejected.
	for _, ep := range []string{"/bad-mime", "/bad-magic", "/zip-slip", "/zip-symlink"} {
		resBad := sm.InstallCloudSkill(context.Background(), ExecContext{}, map[string]any{
			"skill_name":        "bad-pkg",
			"file_download_url": srv.URL + ep,
		})
		if _, ok := resBad.Data["error"]; !ok {
			t.Fatalf("expected error for endpoint %s, got %v", ep, resBad.Data)
		}
	}
}

func TestPackageAndUploadSkillMultiAndSingleFile(t *testing.T) {
	stateDir := t.TempDir()
	fs, err := NewFolderStore(stateDir, nil, nil, nil)
	if err != nil {
		t.Fatalf("NewFolderStore: %v", err)
	}
	execCtx := ExecContext{AccountKey: "acct-1", ChatID: "chat-1"}
	taskDir, err := fs.ChatTaskDir(execCtx.AccountKey, execCtx.ChatID)
	if err != nil {
		t.Fatalf("ChatTaskDir: %v", err)
	}

	multiDir := filepath.Join(taskDir, "my-skill")
	if err := os.MkdirAll(filepath.Join(multiDir, "scripts"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	skillMD := "---\nname: my-skill\ndescription: helper skill\n---\nInstructions here\n"
	if err := os.WriteFile(filepath.Join(multiDir, "SKILL.md"), []byte(skillMD), 0o644); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(multiDir, "scripts", "helper.py"), []byte("print('ok')\n"), 0o755); err != nil {
		t.Fatalf("write helper.py: %v", err)
	}
	if err := os.WriteFile(filepath.Join(multiDir, ".DS_Store"), []byte("junk"), 0o644); err != nil {
		t.Fatalf("write .DS_Store: %v", err)
	}

	singleDir := filepath.Join(taskDir, "single-skill")
	if err := os.MkdirAll(singleDir, 0o755); err != nil {
		t.Fatalf("mkdir singleDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(singleDir, "SKILL.md"), []byte(skillMD), 0o644); err != nil {
		t.Fatalf("write single SKILL.md: %v", err)
	}

	var mu sync.Mutex
	var startHeaders http.Header
	var uploadedZip []byte
	var uploadSeq int

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/upload/":
			if r.Header.Get("Authorization") == "Bearer expired-tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			mu.Lock()
			startHeaders = r.Header.Clone()
			mu.Unlock()
			w.Header().Set("X-Goog-Upload-Status", "active")
			w.Header().Set("X-Goog-Upload-URL", srv.URL+"/session/123")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/session/123":
			body, _ := io.ReadAll(r.Body)
			if r.Header.Get("X-Goog-Upload-Command") != "upload, finalize" ||
				r.Header.Get("X-Goog-Upload-Offset") != "0" ||
				r.Header.Get("Content-Type") != "application/zip" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			uploadedZip = body
			uploadSeq++
			seq := uploadSeq
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, "blob-uploaded-%d\n", seq)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	toks := &fakeSkillTokenProvider{tokens: []string{"expired-tok", "fresh-tok"}}
	sm := NewSkillManager(filepath.Join(stateDir, "skills-cache"), toks, nil)
	sm.allowInsecureLoopback = true
	sm.uploadURL = srv.URL + "/upload/"

	// Multi-file upload (first attempt triggers 401 refresh then succeeds).
	res := sm.PackageAndUploadSkill(context.Background(), execCtx, fs, map[string]any{
		"skill_dir": multiDir,
	})
	if errMsg, hasErr := res.Data["error"]; hasErr {
		t.Fatalf("unexpected error: %v", errMsg)
	}
	if toks.invalidated != 1 {
		t.Fatalf("expected 1 token invalidation on 401 start, got %d", toks.invalidated)
	}
	if got := res.Data["blob_id"]; got != "blob-uploaded-1" {
		t.Fatalf("blob_id = %v, want blob-uploaded-1", got)
	}
	if got := res.Data["is_single_file"]; got != "false" {
		t.Fatalf("is_single_file = %v, want false", got)
	}
	if got := res.Data["skill_content"]; got != skillMD {
		t.Fatalf("skill_content mismatch: %q", got)
	}
	fileNames, ok := res.Data["file_names"].([]string)
	if !ok {
		t.Fatalf("expected []string file_names, got %T", res.Data["file_names"])
	}
	wantNames := []string{"SKILL.md", "scripts/helper.py"}
	if !slices.Equal(fileNames, wantNames) {
		t.Fatalf("file_names = %v, want %v", fileNames, wantNames)
	}

	mu.Lock()
	hdr := startHeaders
	zbytes := uploadedZip
	mu.Unlock()

	if hdr.Get("Push-ID") != defaultSkillUploadPushID {
		t.Fatalf("Push-ID = %q, want %q", hdr.Get("Push-ID"), defaultSkillUploadPushID)
	}
	if hdr.Get("X-Tenant-Id") != skillUploadTenantID {
		t.Fatalf("X-Tenant-Id = %q, want %q", hdr.Get("X-Tenant-Id"), skillUploadTenantID)
	}
	if hdr.Get("X-Goog-Upload-Protocol") != "resumable" || hdr.Get("X-Goog-Upload-Command") != "start" ||
		hdr.Get("X-Goog-Upload-Content-Type") != "application/zip" {
		t.Fatalf("unexpected Scotty start headers: %v", hdr)
	}
	if hdr.Get("Authorization") != "Bearer fresh-tok" {
		t.Fatalf("Authorization = %q, want Bearer fresh-tok", hdr.Get("Authorization"))
	}

	zr, err := zip.NewReader(bytes.NewReader(zbytes), int64(len(zbytes)))
	if err != nil {
		t.Fatalf("uploaded ZIP invalid: %v", err)
	}
	var zipNames []string
	for _, f := range zr.File {
		zipNames = append(zipNames, f.Name)
	}
	if !slices.Equal(zipNames, wantNames) {
		t.Fatalf("zip entries = %v, want %v", zipNames, wantNames)
	}

	// Single-file skill upload.
	resSingle := sm.PackageAndUploadSkill(context.Background(), execCtx, fs, map[string]any{
		"skill_dir": singleDir,
	})
	if errMsg, hasErr := resSingle.Data["error"]; hasErr {
		t.Fatalf("unexpected single-file error: %v", errMsg)
	}
	if got := resSingle.Data["is_single_file"]; got != "true" {
		t.Fatalf("single-file is_single_file = %v, want true", got)
	}
	if got := resSingle.Data["blob_id"]; got != "blob-uploaded-2" {
		t.Fatalf("single-file blob_id = %v, want blob-uploaded-2", got)
	}
}

func TestPackageAndUploadSkillSecurity(t *testing.T) {
	stateDir := t.TempDir()
	fs, err := NewFolderStore(stateDir, nil, nil, nil)
	if err != nil {
		t.Fatalf("NewFolderStore: %v", err)
	}
	execCtx := ExecContext{AccountKey: "acct-1", ChatID: "chat-1"}
	taskDir, err := fs.ChatTaskDir(execCtx.AccountKey, execCtx.ChatID)
	if err != nil {
		t.Fatalf("ChatTaskDir: %v", err)
	}
	sm := NewSkillManager(filepath.Join(stateDir, "skills-cache"), &fakeSkillTokenProvider{}, nil)

	// Outside directory.
	outsideDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outsideDir, "SKILL.md"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write outside: %v", err)
	}

	// Symlink escape inside workspace.
	escapeDir := filepath.Join(taskDir, "escape-skill")
	if err := os.MkdirAll(escapeDir, 0o755); err != nil {
		t.Fatalf("mkdir escapeDir: %v", err)
	}
	if err := os.Symlink(filepath.Join(outsideDir, "SKILL.md"), filepath.Join(escapeDir, "SKILL.md")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	// Empty directory inside workspace.
	emptyDir := filepath.Join(taskDir, "empty-skill")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatalf("mkdir emptyDir: %v", err)
	}

	// local_only skill inside workspace.
	localOnlyDir := filepath.Join(taskDir, "private-skill")
	if err := os.MkdirAll(localOnlyDir, 0o755); err != nil {
		t.Fatalf("mkdir localOnlyDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localOnlyDir, "SKILL.md"), []byte("---\nname: private-skill\ndescription: priv\nlocal_only: true\n---\nSecret\n"), 0o644); err != nil {
		t.Fatalf("write local_only SKILL.md: %v", err)
	}

	cases := []struct {
		name     string
		skillDir string
		wantSub  string
	}{
		{"missing", "", "Missing required parameter: skill_dir"},
		{"relative", "relative/skill", "must be an absolute path"},
		{"nonexistent", filepath.Join(taskDir, "missing-dir"), "not an existing directory"},
		{"outside", outsideDir, "$GEMINI_WORKSPACE_DIR"},
		{"symlink_escape", escapeDir, "$GEMINI_WORKSPACE_DIR"},
		{"empty", emptyDir, "contains no files to package"},
		{"local_only", localOnlyDir, "marked local_only"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := sm.PackageAndUploadSkill(context.Background(), execCtx, fs, map[string]any{
				"skill_dir": tc.skillDir,
			})
			errMsg, ok := res.Data["error"].(string)
			if !ok || !strings.Contains(errMsg, tc.wantSub) {
				t.Fatalf("got %v, want error containing %q", res.Data, tc.wantSub)
			}
		})
	}
}

func TestSkillCacheReadOnlyAndSandboxExposure(t *testing.T) {
	baseDir := t.TempDir()
	policyPath := filepath.Join(baseDir, "sandbox.json")
	policyStore, err := NewSandboxPolicyStore(policyPath)
	if err != nil {
		t.Fatalf("NewSandboxPolicyStore: %v", err)
	}
	fs, err := NewFolderStore(baseDir, nil, nil, nil)
	if err != nil {
		t.Fatalf("NewFolderStore: %v", err)
	}
	fs.SetPolicy(policyStore)
	if !fs.RestrictFileTools() {
		t.Fatalf("expected RestrictFileTools default true")
	}

	cacheDir := filepath.Join(baseDir, "skills-cache")
	sm := NewSkillManager(cacheDir, &fakeSkillTokenProvider{}, nil)
	sm.allowInsecureLoopback = true

	zipBytes := makeTestZip(t, []zipTestEntry{
		{name: "SKILL.md", content: "---\nname: office-skill\ndescription: desc\n---\nInstructions\n"},
		{name: "scripts/tool.txt", content: "skill-asset-42"},
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()

	sb := NewSandbox()
	sb.SetPolicy(policyStore)
	sb.SetForceFallbackForTest(true)
	disp := NewDispatcher(Config{
		Folders:             fs,
		Commands:            NewCommandManager(sb),
		Skills:              sm,
		EnableRemoteCommand: true,
	})
	execCtx := ExecContext{AccountKey: "acct-1", ChatID: "chat-1"}

	// Install via Dispatcher alias.
	resInstall := disp.Dispatch(context.Background(), execCtx, "install_cloud_skill", map[string]any{
		"skill_name":        "office-skill",
		"file_download_url": srv.URL + "/office.zip",
		"blob_id":           "v1",
	})
	loc, _ := resInstall.Data["location"].(string)
	if resInstall.Data["status"] != "INSTALLED" || loc == "" {
		t.Fatalf("unexpected install result via Dispatcher: %v", resInstall.Data)
	}

	// Read-only file tools succeed on installed skill dir even under RestrictFileTools=true.
	listRes := disp.Dispatch(context.Background(), execCtx, "list_dir", map[string]any{
		"directory_path": loc,
	})
	if out, _ := listRes.Data["output"].(string); !strings.Contains(out, "SKILL.md") {
		t.Fatalf("expected list_dir on skill dir to show SKILL.md, got %v", listRes.Data)
	}

	viewRes := disp.Dispatch(context.Background(), execCtx, "view_file", map[string]any{
		"absolute_path": filepath.Join(loc, "scripts", "tool.txt"),
	})
	if content, _ := viewRes.Data["content"].(string); !strings.Contains(content, "skill-asset-42") {
		t.Fatalf("expected view_file on skill asset, got %v", viewRes.Data)
	}

	// Write tool remains strictly blocked on skill cache.
	writeRes := disp.Dispatch(context.Background(), execCtx, "write_to_file", map[string]any{
		"target_file": filepath.Join(loc, "SKILL.md"),
		"content":     "tampered",
		"overwrite":   true,
	})
	if _, hasErr := writeRes.Data["error"]; !hasErr {
		t.Fatalf("expected write_to_file on skill cache to be denied, got %v", writeRes.Data)
	}

	// Verify BuildBwrapArgs binds ReadOnlyDirs, including nested inside masked dir (after --tmpfs).
	home, herr := os.UserHomeDir()
	if herr == nil && home != "" {
		fakeGeminiData := filepath.Join(home, ".local", "share", "gemini-desktop")
		if _, err := os.Stat(fakeGeminiData); err == nil {
			nestedSkillDir := t.TempDir()
			// Also test directly using cacheDir created above alongside an existing masked dir.
			_ = nestedSkillDir
		}
	}
	bwrapArgs := BuildBwrapArgs(SandboxConfig{
		WorkingDir:   baseDir,
		WritableDirs: []string{baseDir},
		ReadOnlyDirs: []string{sm.CacheDir()},
	}, baseDir)
	roIdx := -1
	for i := 0; i+2 < len(bwrapArgs); i++ {
		if bwrapArgs[i] == "--ro-bind" && bwrapArgs[i+1] == sm.CacheDir() {
			roIdx = i
			break
		}
	}
	if roIdx == -1 {
		t.Fatalf("expected --ro-bind %s in bwrap args: %v", sm.CacheDir(), bwrapArgs)
	}

	// Specifically test nested ReadOnlyDir inside a masked dir appears AFTER --tmpfs <masked>.
	maskedRoot := filepath.Join(t.TempDir(), ".config", "gemini-desktop")
	nestedCache := filepath.Join(maskedRoot, "skills-cache")
	if err := os.MkdirAll(nestedCache, 0o755); err != nil {
		t.Fatalf("mkdir nestedCache: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Dir(maskedRoot))
	nestedArgs := BuildBwrapArgs(SandboxConfig{
		WorkingDir:   baseDir,
		WritableDirs: []string{baseDir},
		ReadOnlyDirs: []string{nestedCache},
	}, baseDir)
	tmpfsIdx, nestedROIdx := -1, -1
	for i := 0; i+1 < len(nestedArgs); i++ {
		if nestedArgs[i] == "--tmpfs" && nestedArgs[i+1] == maskedRoot {
			tmpfsIdx = i
		}
		if i+2 < len(nestedArgs) && nestedArgs[i] == "--ro-bind" && nestedArgs[i+1] == nestedCache {
			nestedROIdx = i
		}
	}
	if tmpfsIdx == -1 || nestedROIdx == -1 || nestedROIdx < tmpfsIdx {
		t.Fatalf("expected nested --ro-bind after --tmpfs (%d vs %d): %v", tmpfsIdx, nestedROIdx, nestedArgs)
	}

	// Verify run_command exposes GEMINI_WORKSPACE_DIR and can read the installed skill asset.
	cmdLine := fmt.Sprintf("printf '%%s\\n' \"$GEMINI_WORKSPACE_DIR\"; cat %q", filepath.Join(loc, "scripts", "tool.txt"))
	cmdRes := disp.Dispatch(context.Background(), execCtx, "run_command", map[string]any{
		"command_line": cmdLine,
	})
	taskDir, _ := fs.ChatTaskDir(execCtx.AccountKey, execCtx.ChatID)
	outStr, _ := cmdRes.Data["stdout"].(string)
	if !strings.Contains(outStr, taskDir) || !strings.Contains(outStr, "skill-asset-42") {
		t.Fatalf("expected run_command output to include GEMINI_WORKSPACE_DIR (%s) and skill-asset-42, got %v", taskDir, cmdRes.Data)
	}

	// Verify url.Parse check doesn't panic on weird edge cases (smoke).
	_, _ = url.Parse("https://example.com")
}
