package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeDriveTokens struct {
	mu           sync.Mutex
	accountKey   string
	token        string
	refreshedTok string
	signedOut    bool
	invalidCount int
}

func (f *fakeDriveTokens) AccessTokenForAccount(ctx context.Context, accountKey string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.signedOut || (accountKey != "" && f.accountKey != "" && accountKey != f.accountKey) {
		return "", ErrAccountSignedOut
	}
	if f.token == "" {
		return "", context.DeadlineExceeded
	}
	return f.token, nil
}

func (f *fakeDriveTokens) MarkInvalid() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.invalidCount++
	if f.refreshedTok != "" {
		f.token = f.refreshedTok
	} else {
		f.token = ""
	}
}

func setupDriveTestEnv(t *testing.T, handler http.HandlerFunc) (*Dispatcher, *DriveManager, *FolderStore, *fakeDriveTokens, string) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	stateDir := t.TempDir()
	workDir := t.TempDir()
	store, err := NewFolderStore(stateDir, nil, nil, func() bool { return true })
	if err != nil {
		t.Fatalf("NewFolderStore: %v", err)
	}
	store.SetActiveAccount("acct-1", "User One")
	if _, _, err := store.AttachFolder("chat-1", workDir); err != nil {
		t.Fatalf("AttachFolder: %v", err)
	}
	backup := &BackupManager{
		Folders:  store,
		StatfsFn: func(string) (uint64, error) { return 10 << 30, nil },
	}
	tokens := &fakeDriveTokens{accountKey: "acct-1", token: "tok-initial"}
	dm := NewDriveManager(tokens, store, backup, nil)
	dm.BaseURL = srv.URL
	dm.TokenRetryTimeout = 200 * time.Millisecond

	disp := NewDispatcher(Config{
		Folders: store,
		Backup:  backup,
		Drive:   dm,
	})
	return disp, dm, store, tokens, workDir
}

func TestDownloadAndExportFromDrive(t *testing.T) {
	var seenAuth []string
	var mu sync.Mutex
	disp, dm, store, tokens, workDir := setupDriveTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		mu.Unlock()

		switch {
		case r.URL.Path == "/drive/v3/files/file_ok_123":
			if r.URL.Query().Get("alt") != "media" || r.URL.Query().Get("supportsAllDrives") != "true" {
				http.Error(w, "bad query", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte("hello drive media"))
		case r.URL.Path == "/drive/v3/files/doc_export_456/export":
			mime := r.URL.Query().Get("mimeType")
			_, _ = w.Write([]byte("exported:" + mime))
		case r.URL.Path == "/drive/v3/files/retry_401":
			if r.Header.Get("Authorization") != "Bearer tok-refreshed" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"Invalid Credentials"}}`))
				return
			}
			_, _ = w.Write([]byte("after-refresh"))
		case r.URL.Path == "/drive/v3/files/gdoc_not_downloadable":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"message":"Only files with binary content can be downloaded","errors":[{"reason":"fileNotDownloadable"}]}}`))
		case r.URL.Path == "/drive/v3/files/bin_not_exportable/export":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"message":"Export only supports Docs Editors files","errors":[{"reason":"fileNotExportable"}]}}`))
		case r.URL.Path == "/drive/v3/files/too_big":
			_, _ = w.Write([]byte(strings.Repeat("x", 2048)))
		case r.URL.Path == "/drive/v3/files/cross_host_redir":
			http.Redirect(w, r, "https://evil.example.com/steal", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	})

	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-1", AccountKey: "acct-1"}

	// 1. Download to explicit path (PascalCase + snake_case args)
	dest := filepath.Join(workDir, "sub", "downloaded.txt")
	res := disp.Dispatch(ctx, ec, "download_from_drive", map[string]any{
		"file_id":          "file_ok_123",
		"destination_path": dest,
	})
	if res.Data["status"] != "success" || res.Data["file_path"] != dest {
		t.Fatalf("download_from_drive failed: %#v", res.Data)
	}
	raw, err := os.ReadFile(dest)
	if err != nil || string(raw) != "hello drive media" {
		t.Fatalf("downloaded content mismatch: %q err=%v", string(raw), err)
	}

	// 2. Download to default task scratch dir when DestinationPath omitted
	res = disp.Dispatch(ctx, ec, "DownloadFromDrive", map[string]any{
		"FileId": "file_ok_123",
	})
	if res.Data["status"] != "success" {
		t.Fatalf("default download failed: %#v", res.Data)
	}
	defPath, _ := res.Data["file_path"].(string)
	if !strings.HasSuffix(defPath, filepath.Join("drive_downloads", "file_ok_123")) {
		t.Fatalf("unexpected default download path: %q", defPath)
	}

	// 3. Export default PDF + explicit docx extension + unsupported format
	res = disp.Dispatch(ctx, ec, "export_from_drive", map[string]any{
		"file_id": "doc_export_456",
	})
	if res.Data["status"] != "success" {
		t.Fatalf("default PDF export failed: %#v", res.Data)
	}
	expPDF, _ := res.Data["file_path"].(string)
	if !strings.HasSuffix(expPDF, filepath.Join("drive_exports", "doc_export_456.pdf")) {
		t.Fatalf("unexpected default export path: %q", expPDF)
	}
	raw, _ = os.ReadFile(expPDF)
	if string(raw) != "exported:application/pdf" {
		t.Fatalf("unexpected exported PDF bytes: %q", string(raw))
	}

	docxDest := filepath.Join(workDir, "out.docx")
	res = disp.Dispatch(ctx, ec, "ExportFromDrive", map[string]any{
		"FileId":          "doc_export_456",
		"MimeType":        ".DOCX",
		"DestinationPath": docxDest,
	})
	if res.Data["status"] != "success" {
		t.Fatalf("docx export failed: %#v", res.Data)
	}
	raw, _ = os.ReadFile(docxDest)
	if string(raw) != "exported:application/vnd.openxmlformats-officedocument.wordprocessingml.document" {
		t.Fatalf("unexpected exported docx bytes: %q", string(raw))
	}

	badFmt := disp.Dispatch(ctx, ec, "export_from_drive", map[string]any{
		"file_id":   "doc_export_456",
		"mime_type": "image/png",
	})
	if errStr, _ := badFmt.Data["error"].(string); !strings.Contains(errStr, "Unsupported export format. Supported formats: csv, docx, html, pdf, pptx, txt, xlsx") {
		t.Fatalf("unexpected unsupported format error: %#v", badFmt.Data)
	}

	// 4. HTTP 401 triggers MarkInvalid + single retry with refreshed bearer
	tokens.mu.Lock()
	tokens.refreshedTok = "tok-refreshed"
	tokens.mu.Unlock()
	retryDest := filepath.Join(workDir, "retried.txt")
	res = disp.Dispatch(ctx, ec, "download_from_drive", map[string]any{
		"file_id":          "retry_401",
		"destination_path": retryDest,
	})
	if res.Data["status"] != "success" {
		t.Fatalf("401 retry failed: %#v", res.Data)
	}
	if tokens.invalidCount != 1 {
		t.Fatalf("expected MarkInvalid called once, got %d", tokens.invalidCount)
	}

	// 5. fileNotDownloadable & fileNotExportable hints
	notDL := disp.Dispatch(ctx, ec, "download_from_drive", map[string]any{
		"file_id": "gdoc_not_downloadable",
	})
	if errStr, _ := notDL.Data["error"].(string); !strings.Contains(errStr, "Use export_from_drive") {
		t.Fatalf("expected export_from_drive hint, got: %#v", notDL.Data)
	}
	notExp := disp.Dispatch(ctx, ec, "export_from_drive", map[string]any{
		"file_id": "bin_not_exportable",
	})
	if errStr, _ := notExp.Data["error"].(string); !strings.Contains(errStr, "Use download_from_drive") {
		t.Fatalf("expected download_from_drive hint, got: %#v", notExp.Data)
	}

	// 6. Size limit enforcement
	dm.MaxDownloadBytes = 1024
	tooBig := disp.Dispatch(ctx, ec, "download_from_drive", map[string]any{
		"file_id": "too_big",
	})
	if errStr, _ := tooBig.Data["error"].(string); !strings.Contains(errStr, "larger than") {
		t.Fatalf("expected size limit error, got: %#v", tooBig.Data)
	}
	dm.MaxDownloadBytes = DefaultDriveMaxDownloadBytes

	// 7. Cross-host redirect refusal
	redirErr := disp.Dispatch(ctx, ec, "download_from_drive", map[string]any{
		"file_id": "cross_host_redir",
	})
	if errStr, _ := redirErr.Data["error"].(string); !strings.Contains(errStr, "refusing a redirect") {
		t.Fatalf("expected cross-host redirect refusal, got: %#v", redirErr.Data)
	}

	// 8. Invalid FileId, directory destination, unauthorized path, signed-out account
	if badID := disp.Dispatch(ctx, ec, "download_from_drive", map[string]any{"file_id": "../evil"}); badID.Data["error"] == nil {
		t.Fatalf("expected invalid file_id error")
	}
	if dirDest := disp.Dispatch(ctx, ec, "download_from_drive", map[string]any{"file_id": "file_ok_123", "destination_path": workDir}); !strings.Contains(dirDest.Data["error"].(string), "is a directory") {
		t.Fatalf("expected directory destination error, got: %#v", dirDest.Data)
	}
	if unauth := disp.Dispatch(ctx, ec, "download_from_drive", map[string]any{"file_id": "file_ok_123", "destination_path": "/etc/passwd"}); unauth.Data["error"] == nil {
		t.Fatalf("expected unauthorized path error")
	}
	// Overwriting an existing file saves backup & records backup owner
	if res := disp.Dispatch(ctx, ec, "download_from_drive", map[string]any{"file_id": "file_ok_123", "destination_path": dest}); res.Data["status"] != "success" {
		t.Fatalf("overwrite download failed: %#v", res.Data)
	}
	if hasBackups, hrs, bdir := store.BackupInfo("chat-1"); !hasBackups || hrs != 24 || bdir == "" {
		t.Fatalf("expected BackupInfo after drive overwrite, got (%v, %d, %q)", hasBackups, hrs, bdir)
	}

	// Signed-out account error
	tokens.mu.Lock()
	tokens.signedOut = true
	tokens.mu.Unlock()
	signedOut := disp.Dispatch(ctx, ec, "download_from_drive", map[string]any{"file_id": "file_ok_123"})
	if errStr, _ := signedOut.Data["error"].(string); !strings.Contains(errStr, "no longer signed in") {
		t.Fatalf("expected signed out message, got: %#v", signedOut.Data)
	}
}

func TestUploadToDrive(t *testing.T) {
	var initCount atomic.Int32
	var lastInitMeta map[string]any
	var lastUploadMIME string
	var lastPutBytes []byte
	var failConvertOnce atomic.Bool
	var badLocation atomic.Bool
	var folderMeta driveFolderMeta
	var mu sync.Mutex

	var srvURL string
	disp, dm, _, _, workDir := setupDriveTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/drive/v3/files/"):
			mu.Lock()
			meta := folderMeta
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(meta)
		case r.Method == http.MethodPost && r.URL.Path == "/upload/drive/v3/files":
			if r.URL.Query().Get("uploadType") != "resumable" || r.URL.Query().Get("supportsAllDrives") != "true" {
				http.Error(w, "bad upload query", http.StatusBadRequest)
				return
			}
			body, _ := io.ReadAll(r.Body)
			var parsed map[string]any
			_ = json.Unmarshal(body, &parsed)
			mu.Lock()
			lastInitMeta = parsed
			lastUploadMIME = r.Header.Get("X-Upload-Content-Type")
			mu.Unlock()
			initCount.Add(1)
			if failConvertOnce.CompareAndSwap(true, false) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"Conversion failed"}}`))
				return
			}
			if badLocation.Load() {
				w.Header().Set("Location", "https://evil.example.com/upload-session")
				w.WriteHeader(http.StatusOK)
				return
			}
			w.Header().Set("Location", srvURL+"/upload/session/abc")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/upload/session/abc":
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			lastPutBytes = b
			meta := lastInitMeta
			mu.Unlock()
			mime := "application/octet-stream"
			if m, ok := meta["mimeType"].(string); ok && m != "" {
				mime = m
			} else {
				mime = r.Header.Get("Content-Type")
			}
			name, _ := meta["name"].(string)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "drv-file-999",
				"name":     name,
				"mimeType": mime,
			})
		default:
			http.NotFound(w, r)
		}
	})
	srvURL = dm.BaseURL

	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-1", AccountKey: "acct-1"}

	// Create sample files
	reportPath := filepath.Join(workDir, "report.docx")
	if err := os.WriteFile(reportPath, []byte("PK-docx-payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	emptyPath := filepath.Join(workDir, "empty.txt")
	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Plain upload without conversion
	res := disp.Dispatch(ctx, ec, "upload_to_drive", map[string]any{
		"file_path": reportPath,
	})
	if res.Data["status"] != "success" || res.Data["drive_file_id"] != "drv-file-999" {
		t.Fatalf("upload_to_drive failed: %#v", res.Data)
	}
	mu.Lock()
	if lastUploadMIME != "application/vnd.openxmlformats-officedocument.wordprocessingml.document" || string(lastPutBytes) != "PK-docx-payload" {
		mu.Unlock()
		t.Fatalf("unexpected upload MIME/body: %q / %q", lastUploadMIME, string(lastPutBytes))
	}
	if _, hasConvert := lastInitMeta["mimeType"]; hasConvert {
		mu.Unlock()
		t.Fatalf("did not expect workspace mimeType when convert=false: %#v", lastInitMeta)
	}
	mu.Unlock()

	// 2. ConvertToWorkspaceFormat strips .docx extension and sets Google Doc MIME type
	res = disp.Dispatch(ctx, ec, "UploadToDrive", map[string]any{
		"FilePath":                 reportPath,
		"ConvertToWorkspaceFormat": true,
	})
	if res.Data["status"] != "success" || res.Data["mime_type"] != "application/vnd.google-apps.document" {
		t.Fatalf("converting upload failed: %#v", res.Data)
	}
	mu.Lock()
	if lastInitMeta["name"] != "report" {
		mu.Unlock()
		t.Fatalf("expected convertible extension stripped, got name=%v", lastInitMeta["name"])
	}
	mu.Unlock()

	// 3. Converting upload fails with 400 -> automatic fallback to original format with note
	failConvertOnce.Store(true)
	res = disp.Dispatch(ctx, ec, "upload_to_drive", map[string]any{
		"file_path":                   reportPath,
		"convert_to_workspace_format": true,
	})
	if res.Data["status"] != "success" {
		t.Fatalf("fallback upload failed: %#v", res.Data)
	}
	if msg, _ := res.Data["message"].(string); !strings.Contains(msg, "Conversion to Google Workspace format failed; the file was uploaded in its original format.") {
		t.Fatalf("expected fallback note in message, got: %q", msg)
	}

	// 4. Shared folder warning blocks unless IgnoreSharedFolderWarning=true
	mu.Lock()
	folderMeta = driveFolderMeta{Name: "Team Shared", Shared: true}
	mu.Unlock()
	res = disp.Dispatch(ctx, ec, "upload_to_drive", map[string]any{
		"file_path":        reportPath,
		"parent_folder_id": "folder_shared_1",
	})
	if res.Data["error"] != "Upload target folder is shared with other users." || res.Data["shared_folder_name"] != "Team Shared" {
		t.Fatalf("expected shared folder refusal, got: %#v", res.Data)
	}

	res = disp.Dispatch(ctx, ec, "upload_to_drive", map[string]any{
		"file_path":                    reportPath,
		"parent_folder_id":             "folder_shared_1",
		"ignore_shared_folder_warning": true,
	})
	if res.Data["status"] != "success" {
		t.Fatalf("upload with ignore_shared_folder_warning failed: %#v", res.Data)
	}

	// 5. Untrusted upload session Location host is rejected
	badLocation.Store(true)
	res = disp.Dispatch(ctx, ec, "upload_to_drive", map[string]any{
		"file_path": reportPath,
	})
	badLocation.Store(false)
	if errStr, _ := res.Data["error"].(string); !strings.Contains(errStr, "Drive did not return a valid upload session") {
		t.Fatalf("expected invalid upload session error, got: %#v", res.Data)
	}

	// 6. Empty file, directory, missing file, bad parent ID, size limit
	if r := disp.Dispatch(ctx, ec, "upload_to_drive", map[string]any{"file_path": emptyPath}); !strings.Contains(r.Data["error"].(string), "empty (0-byte)") {
		t.Fatalf("expected empty file error, got: %#v", r.Data)
	}
	if r := disp.Dispatch(ctx, ec, "upload_to_drive", map[string]any{"file_path": workDir}); !strings.Contains(r.Data["error"].(string), "is a directory") {
		t.Fatalf("expected directory error, got: %#v", r.Data)
	}
	if r := disp.Dispatch(ctx, ec, "upload_to_drive", map[string]any{"file_path": filepath.Join(workDir, "missing.txt")}); !strings.Contains(r.Data["error"].(string), "File not found") {
		t.Fatalf("expected missing file error, got: %#v", r.Data)
	}
	if r := disp.Dispatch(ctx, ec, "upload_to_drive", map[string]any{"file_path": reportPath, "parent_folder_id": "bad/id"}); !strings.Contains(r.Data["error"].(string), "Invalid ParentFolderId") {
		t.Fatalf("expected invalid parent_folder_id error, got: %#v", r.Data)
	}
	dm.MaxUploadBytes = 4
	if r := disp.Dispatch(ctx, ec, "upload_to_drive", map[string]any{"file_path": reportPath}); !strings.Contains(r.Data["error"].(string), "larger than") {
		t.Fatalf("expected upload size limit error, got: %#v", r.Data)
	}
}

func TestSafeWriteFileDoesNotTruncateWhenVerifyFails(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(target, []byte("original-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := safeWriteFile(target, []byte("overwritten"), func(string) error {
		return ErrPathAccessDenied
	})
	if err == nil {
		t.Fatal("expected safeWriteFile to reject when verifyFn fails")
	}
	got, rerr := os.ReadFile(target)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if string(got) != "original-content" {
		t.Fatalf("safeWriteFile truncated or modified rejected target: got %q", string(got))
	}
}
