package workspace

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agy-gemini/internal/tools"
)

type mockDriveServer struct {
	srv                *httptest.Server
	mu                 sync.Mutex
	failNextConversion bool
	lastAuth           string
	lastUploadMeta     map[string]any
	lastUploadBytes    []byte
	lastExportMIME     string
	uploadAttempts     int
}

func newMockDriveServer(t *testing.T) *mockDriveServer {
	t.Helper()
	m := &mockDriveServer{}
	mux := http.NewServeMux()

	// Metadata & media download & export: /drive/v3/files/{id}[/export]
	mux.HandleFunc("/drive/v3/files/", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.lastAuth = r.Header.Get("Authorization")
		m.mu.Unlock()

		if r.Header.Get("Authorization") != "Bearer test-oauth-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
		if strings.HasSuffix(rest, "/export") {
			fileID := strings.TrimSuffix(rest, "/export")
			if fileID == "missing" {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			mt := r.URL.Query().Get("mimeType")
			m.mu.Lock()
			m.lastExportMIME = mt
			m.mu.Unlock()
			w.Header().Set("Content-Type", mt)
			_, _ = w.Write([]byte("EXPORTED:" + fileID + ":" + mt))
			return
		}

		fileID := rest
		if fileID == "missing" {
			http.Error(w, "file not found", http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("alt") == "media" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("HELLO-FROM-DRIVE-" + fileID))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(FileMetadata{
			ID:       fileID,
			Name:     "quarterly_report.txt",
			MimeType: "text/plain",
			Size:     "21",
		})
	})

	// Multipart upload: /upload/drive/v3/files
	mux.HandleFunc("/upload/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.lastAuth = r.Header.Get("Authorization")
		m.uploadAttempts++
		failConv := m.failNextConversion
		m.mu.Unlock()

		if r.Header.Get("Authorization") != "Bearer test-oauth-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || !strings.HasPrefix(mediaType, "multipart/") {
			http.Error(w, "expected multipart upload", http.StatusBadRequest)
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])

		p1, err := mr.NextPart()
		if err != nil {
			http.Error(w, "missing metadata part", http.StatusBadRequest)
			return
		}
		metaBytes, _ := io.ReadAll(p1)
		var meta map[string]any
		_ = json.Unmarshal(metaBytes, &meta)

		p2, err := mr.NextPart()
		if err != nil {
			http.Error(w, "missing media part", http.StatusBadRequest)
			return
		}
		fileBytes, _ := io.ReadAll(p2)

		if failConv {
			if mt, _ := meta["mimeType"].(string); strings.HasPrefix(mt, "application/vnd.google-apps.") {
				m.mu.Lock()
				m.failNextConversion = false
				m.mu.Unlock()
				http.Error(w, "conversion failed", http.StatusBadRequest)
				return
			}
		}

		m.mu.Lock()
		m.lastUploadMeta = meta
		m.lastUploadBytes = fileBytes
		m.mu.Unlock()

		outMIME, _ := meta["mimeType"].(string)
		if outMIME == "" {
			outMIME = p2.Header.Get("Content-Type")
		}
		name, _ := meta["name"].(string)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(FileMetadata{
			ID:          "uploaded-id-123",
			Name:        name,
			MimeType:    outMIME,
			WebViewLink: "https://drive.google.com/file/d/uploaded-id-123/view",
		})
	})

	m.srv = httptest.NewServer(mux)
	t.Cleanup(func() { m.srv.Close() })
	return m
}

func setupWorkspaceTestEnv(t *testing.T, mock *mockDriveServer) (*tools.Registry, *tools.ExecContext, string, string) {
	t.Helper()
	tmpDir := t.TempDir()
	allowedDir := filepath.Join(tmpDir, "connected")
	outsideDir := filepath.Join(tmpDir, "outside")
	_ = os.MkdirAll(allowedDir, 0o755)
	_ = os.MkdirAll(outsideDir, 0o755)

	store, err := tools.NewConnectedFolderStoreWithHome(filepath.Join(tmpDir, "folders.json"), tmpDir)
	if err != nil {
		t.Fatalf("NewConnectedFolderStoreWithHome: %v", err)
	}
	if _, err := store.ConnectGlobal(allowedDir); err != nil {
		t.Fatalf("ConnectGlobal: %v", err)
	}

	svc := NewService(Config{
		APIBaseURL:    mock.srv.URL + "/drive/v3",
		UploadBaseURL: mock.srv.URL + "/upload/drive/v3",
	})
	reg := tools.NewRegistry()
	svc.Register(reg)

	ectx := &tools.ExecContext{
		ConversationID: "conv-1",
		Folders:        store,
		TokenProvider: func(ctx context.Context) (string, error) {
			return "test-oauth-token", nil
		},
	}
	return reg, ectx, allowedDir, outsideDir
}

func TestDownloadFromDrive(t *testing.T) {
	mock := newMockDriveServer(t)
	reg, ectx, allowedDir, outsideDir := setupWorkspaceTestEnv(t, mock)
	ctx := context.Background()

	if len(reg.Declarations()) != 3 {
		t.Fatalf("expected 3 workspace tool declarations, got %d", len(reg.Declarations()))
	}

	// Explicit path inside connected folder.
	dest := filepath.Join(allowedDir, "sub", "downloaded.txt")
	res := reg.Execute(ctx, ectx, "download_from_drive", map[string]any{
		"FileId":          "file-42",
		"DestinationPath": dest,
	})
	if res.IsError {
		t.Fatalf("download_from_drive failed: %s", res.Error)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "HELLO-FROM-DRIVE-file-42" {
		t.Fatalf("unexpected downloaded content: %q err=%v", string(got), err)
	}

	// Omitted DestinationPath defaults inside first connected folder using metadata filename.
	resDefault := reg.Execute(ctx, ectx, "download_from_drive", map[string]any{
		"FileId": "file-99",
	})
	if resDefault.IsError {
		t.Fatalf("download_from_drive default path failed: %s", resDefault.Error)
	}
	defaultPath := resDefault.Output["path"].(string)
	if filepath.Base(defaultPath) != "quarterly_report.txt" || !tools.IsWithin(defaultPath, allowedDir) {
		t.Fatalf("expected default download inside connected folder, got %q", defaultPath)
	}

	// Path outside connected folder MUST be rejected.
	badRes := reg.Execute(ctx, ectx, "download_from_drive", map[string]any{
		"FileId":          "file-42",
		"DestinationPath": filepath.Join(outsideDir, "escape.txt"),
	})
	if !badRes.IsError {
		t.Fatalf("expected download outside connected folder to fail")
	}

	// Missing token provider MUST fail.
	noTok := reg.Execute(ctx, &tools.ExecContext{Folders: ectx.Folders}, "download_from_drive", map[string]any{
		"FileId": "file-42",
	})
	if !noTok.IsError {
		t.Fatalf("expected missing TokenProvider to fail")
	}

	// 404 from Drive propagates as error.
	notFound := reg.Execute(ctx, ectx, "download_from_drive", map[string]any{
		"FileId":          "missing",
		"DestinationPath": filepath.Join(allowedDir, "missing.txt"),
	})
	if !notFound.IsError {
		t.Fatalf("expected 404 download to fail")
	}
}

func TestExportFromDrive(t *testing.T) {
	mock := newMockDriveServer(t)
	reg, ectx, allowedDir, outsideDir := setupWorkspaceTestEnv(t, mock)
	ctx := context.Background()

	// Default MimeType -> application/pdf inside connected folder.
	resPDF := reg.Execute(ctx, ectx, "export_from_drive", map[string]any{
		"FileId": "doc-1",
	})
	if resPDF.IsError {
		t.Fatalf("export_from_drive default PDF failed: %s", resPDF.Error)
	}
	pdfPath := resPDF.Output["path"].(string)
	if !strings.HasSuffix(pdfPath, ".pdf") || !tools.IsWithin(pdfPath, allowedDir) {
		t.Fatalf("unexpected export PDF path: %q", pdfPath)
	}
	data, _ := os.ReadFile(pdfPath)
	if string(data) != "EXPORTED:doc-1:application/pdf" {
		t.Fatalf("unexpected export body: %q", string(data))
	}

	// Explicit shorthand MimeType "csv" -> text/csv.
	csvPath := filepath.Join(allowedDir, "sheet.csv")
	resCSV := reg.Execute(ctx, ectx, "export_from_drive", map[string]any{
		"FileId":          "sheet-2",
		"MimeType":        "csv",
		"DestinationPath": csvPath,
	})
	if resCSV.IsError || resCSV.Output["mime_type"] != "text/csv" {
		t.Fatalf("export_from_drive csv failed: %+v", resCSV)
	}

	// Unsupported MimeType rejected.
	badMIME := reg.Execute(ctx, ectx, "export_from_drive", map[string]any{
		"FileId":   "doc-1",
		"MimeType": "application/x-executable",
	})
	if !badMIME.IsError {
		t.Fatalf("expected unsupported MimeType to fail")
	}

	// Destination outside connected folder rejected.
	badDest := reg.Execute(ctx, ectx, "export_from_drive", map[string]any{
		"FileId":          "doc-1",
		"DestinationPath": filepath.Join(outsideDir, "out.pdf"),
	})
	if !badDest.IsError {
		t.Fatalf("expected export outside connected folder to fail")
	}
}

func TestUploadToDrive(t *testing.T) {
	mock := newMockDriveServer(t)
	reg, ectx, allowedDir, outsideDir := setupWorkspaceTestEnv(t, mock)
	ctx := context.Background()

	// Normal upload with ParentFolderId and custom FileName.
	docxPath := filepath.Join(allowedDir, "proposal.docx")
	_ = os.WriteFile(docxPath, []byte("PK-docx-content"), 0o644)

	res := reg.Execute(ctx, ectx, "upload_to_drive", map[string]any{
		"FilePath":                 docxPath,
		"FileName":                 "Q4 Proposal",
		"ParentFolderId":           "folder-xyz",
		"ConvertToWorkspaceFormat": true,
	})
	if res.IsError {
		t.Fatalf("upload_to_drive failed: %s", res.Error)
	}
	if res.Output["file_id"] != "uploaded-id-123" || res.Output["mime_type"] != "application/vnd.google-apps.document" || res.Output["converted"] != true {
		t.Fatalf("unexpected upload output: %+v", res.Output)
	}
	if string(mock.lastUploadBytes) != "PK-docx-content" {
		t.Fatalf("uploaded bytes mismatch: %q", string(mock.lastUploadBytes))
	}
	parents, _ := mock.lastUploadMeta["parents"].([]any)
	if len(parents) != 1 || parents[0] != "folder-xyz" {
		t.Fatalf("expected ParentFolderId in metadata, got %+v", mock.lastUploadMeta)
	}

	// Conversion failure falls back to original format.
	mock.mu.Lock()
	mock.failNextConversion = true
	mock.uploadAttempts = 0
	mock.mu.Unlock()

	csvPath := filepath.Join(allowedDir, "data.csv")
	_ = os.WriteFile(csvPath, []byte("a,b\n1,2\n"), 0o644)
	fallbackRes := reg.Execute(ctx, ectx, "upload_to_drive", map[string]any{
		"FilePath":                 csvPath,
		"ConvertToWorkspaceFormat": true,
	})
	if fallbackRes.IsError || fallbackRes.Output["converted"] != false || fallbackRes.Output["mime_type"] != "text/csv" {
		t.Fatalf("expected fallback upload in original format, got %+v", fallbackRes)
	}
	if mock.uploadAttempts != 2 {
		t.Fatalf("expected 2 upload attempts (convert + fallback), got %d", mock.uploadAttempts)
	}

	// 0-byte file MUST be blocked.
	emptyPath := filepath.Join(allowedDir, "empty.txt")
	_ = os.WriteFile(emptyPath, nil, 0o644)
	emptyRes := reg.Execute(ctx, ectx, "upload_to_drive", map[string]any{"FilePath": emptyPath})
	if !emptyRes.IsError || !strings.Contains(emptyRes.Error, "empty") {
		t.Fatalf("expected 0-byte upload to be rejected, got %+v", emptyRes)
	}

	// File outside connected folder MUST be rejected.
	outsidePath := filepath.Join(outsideDir, "secret.txt")
	_ = os.WriteFile(outsidePath, []byte("secret"), 0o644)
	outsideRes := reg.Execute(ctx, ectx, "upload_to_drive", map[string]any{"FilePath": outsidePath})
	if !outsideRes.IsError {
		t.Fatalf("expected upload outside connected folder to fail")
	}
}
