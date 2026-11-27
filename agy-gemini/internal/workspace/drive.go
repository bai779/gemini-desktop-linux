package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultDriveAPIBaseURL    = "https://www.googleapis.com/drive/v3"
	DefaultDriveUploadBaseURL = "https://www.googleapis.com/upload/drive/v3"
	maxDownloadBytes          = 256 * 1024 * 1024 // 256 MiB
)

// AllowedExportMIMETypes maps canonical export MIME types to their default file extensions.
var AllowedExportMIMETypes = map[string]string{
	"application/pdf": ".pdf",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":       ".xlsx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
	"text/csv":   ".csv",
	"text/plain": ".txt",
	"text/html":  ".html",
}

var exportShorthandAliases = map[string]string{
	"pdf":  "application/pdf",
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"csv":  "text/csv",
	"txt":  "text/plain",
	"html": "text/html",
}

var workspaceConversionTarget = map[string]string{
	".docx": "application/vnd.google-apps.document",
	".doc":  "application/vnd.google-apps.document",
	".odt":  "application/vnd.google-apps.document",
	".rtf":  "application/vnd.google-apps.document",
	".xlsx": "application/vnd.google-apps.spreadsheet",
	".xls":  "application/vnd.google-apps.spreadsheet",
	".ods":  "application/vnd.google-apps.spreadsheet",
	".csv":  "application/vnd.google-apps.spreadsheet",
	".tsv":  "application/vnd.google-apps.spreadsheet",
	".pptx": "application/vnd.google-apps.presentation",
	".ppt":  "application/vnd.google-apps.presentation",
	".odp":  "application/vnd.google-apps.presentation",
}

var officeExtensionMIME = map[string]string{
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".doc":  "application/msword",
	".odt":  "application/vnd.oasis.opendocument.text",
	".rtf":  "application/rtf",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".xls":  "application/vnd.ms-excel",
	".ods":  "application/vnd.oasis.opendocument.spreadsheet",
	".csv":  "text/csv",
	".tsv":  "text/tab-separated-values",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".ppt":  "application/vnd.ms-powerpoint",
	".odp":  "application/vnd.oasis.opendocument.presentation",
	".pdf":  "application/pdf",
	".txt":  "text/plain",
	".html": "text/html",
	".json": "application/json",
	".md":   "text/markdown",
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
}

// Config configures the Google Drive REST v3 client.
type Config struct {
	APIBaseURL    string
	UploadBaseURL string
	HTTPClient    *http.Client
}

// DriveClient speaks Google Drive REST API v3 over configurable endpoints.
type DriveClient struct {
	apiBase    string
	uploadBase string
	httpClient *http.Client
}

// NewDriveClient creates a DriveClient with default Google Drive v3 URLs unless overridden.
func NewDriveClient(cfg Config) *DriveClient {
	apiBase := strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/")
	if apiBase == "" {
		apiBase = DefaultDriveAPIBaseURL
	}
	uploadBase := strings.TrimRight(strings.TrimSpace(cfg.UploadBaseURL), "/")
	if uploadBase == "" {
		uploadBase = DefaultDriveUploadBaseURL
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	return &DriveClient{
		apiBase:    apiBase,
		uploadBase: uploadBase,
		httpClient: hc,
	}
}

// FileMetadata represents basic Google Drive file metadata.
type FileMetadata struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	MimeType    string `json:"mimeType"`
	Size        string `json:"size,omitempty"`
	WebViewLink string `json:"webViewLink,omitempty"`
}

// DownloadResult describes a completed Drive download or export.
type DownloadResult struct {
	FileID    string `json:"file_id"`
	FileName  string `json:"file_name,omitempty"`
	MimeType  string `json:"mime_type,omitempty"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
}

// UploadResult describes a completed Drive upload.
type UploadResult struct {
	FileID      string `json:"file_id"`
	FileName    string `json:"file_name"`
	MimeType    string `json:"mime_type"`
	WebViewLink string `json:"web_view_link,omitempty"`
	Converted   bool   `json:"converted"`
}

// GetMetadata fetches Drive file metadata via GET /files/{fileId}.
func (c *DriveClient) GetMetadata(ctx context.Context, token, fileID string) (FileMetadata, error) {
	if strings.TrimSpace(fileID) == "" {
		return FileMetadata{}, errors.New("FileId is required")
	}
	endpoint := fmt.Sprintf("%s/files/%s?fields=id,name,mimeType,size,webViewLink&supportsAllDrives=true",
		c.apiBase, url.PathEscape(fileID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return FileMetadata{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return FileMetadata{}, fmt.Errorf("drive metadata request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return FileMetadata{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return FileMetadata{}, fmt.Errorf("drive metadata failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var meta FileMetadata
	if err := json.Unmarshal(body, &meta); err != nil {
		return FileMetadata{}, fmt.Errorf("decode drive metadata: %w", err)
	}
	return meta, nil
}

// DownloadFile downloads a Drive file's binary contents to destPath.
func (c *DriveClient) DownloadFile(ctx context.Context, token, fileID, destPath string) (DownloadResult, error) {
	if strings.TrimSpace(fileID) == "" {
		return DownloadResult{}, errors.New("FileId is required")
	}
	if strings.TrimSpace(destPath) == "" {
		return DownloadResult{}, errors.New("destination path is required")
	}

	meta, _ := c.GetMetadata(ctx, token, fileID)

	endpoint := fmt.Sprintf("%s/files/%s?alt=media&supportsAllDrives=true",
		c.apiBase, url.PathEscape(fileID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return DownloadResult{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return DownloadResult{}, fmt.Errorf("drive download request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return DownloadResult{}, fmt.Errorf("drive download failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	written, err := writeStreamToFile(destPath, io.LimitReader(resp.Body, maxDownloadBytes))
	if err != nil {
		return DownloadResult{}, err
	}

	mimeType := meta.MimeType
	if mimeType == "" {
		mimeType = resp.Header.Get("Content-Type")
	}
	return DownloadResult{
		FileID:    fileID,
		FileName:  meta.Name,
		MimeType:  mimeType,
		Path:      destPath,
		SizeBytes: written,
	}, nil
}

// NormalizeExportMIMEType validates and canonicalizes a Drive export MIME type (or shorthand like "pdf", "docx").
func NormalizeExportMIMEType(raw string) (string, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "application/pdf", ".pdf", nil
	}
	lower := strings.ToLower(raw)
	if mapped, ok := exportShorthandAliases[lower]; ok {
		return mapped, AllowedExportMIMETypes[mapped], nil
	}
	if ext, ok := AllowedExportMIMETypes[raw]; ok {
		return raw, ext, nil
	}
	if ext, ok := AllowedExportMIMETypes[lower]; ok {
		return lower, ext, nil
	}
	return "", "", fmt.Errorf("unsupported export MimeType %q", raw)
}

// ExportFile exports a Google Workspace document to mimeType and saves it to destPath.
func (c *DriveClient) ExportFile(ctx context.Context, token, fileID, mimeType, destPath string) (DownloadResult, error) {
	if strings.TrimSpace(fileID) == "" {
		return DownloadResult{}, errors.New("FileId is required")
	}
	canonicalMIME, _, err := NormalizeExportMIMEType(mimeType)
	if err != nil {
		return DownloadResult{}, err
	}
	if strings.TrimSpace(destPath) == "" {
		return DownloadResult{}, errors.New("destination path is required")
	}

	endpoint := fmt.Sprintf("%s/files/%s/export?mimeType=%s",
		c.apiBase, url.PathEscape(fileID), url.QueryEscape(canonicalMIME))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return DownloadResult{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return DownloadResult{}, fmt.Errorf("drive export request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return DownloadResult{}, fmt.Errorf("drive export failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	written, err := writeStreamToFile(destPath, io.LimitReader(resp.Body, maxDownloadBytes))
	if err != nil {
		return DownloadResult{}, err
	}
	return DownloadResult{
		FileID:    fileID,
		FileName:  filepath.Base(destPath),
		MimeType:  canonicalMIME,
		Path:      destPath,
		SizeBytes: written,
	}, nil
}

// UploadFile uploads a local non-empty file to Google Drive via multipart/related upload.
// If convertToWorkspace is true and the file has a supported Office/tabular extension, it requests
// conversion to native Google Docs/Sheets/Slides, falling back to original format if conversion fails.
func (c *DriveClient) UploadFile(ctx context.Context, token, filePath, fileName, parentFolderID string, convertToWorkspace bool) (UploadResult, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return UploadResult{}, fmt.Errorf("stat local file: %w", err)
	}
	if info.IsDir() {
		return UploadResult{}, fmt.Errorf("cannot upload directory %q", filePath)
	}
	if info.Size() == 0 {
		return UploadResult{}, fmt.Errorf("refusing to upload empty (0-byte) file %q", filePath)
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		return UploadResult{}, fmt.Errorf("read local file: %w", err)
	}

	if strings.TrimSpace(fileName) == "" {
		fileName = filepath.Base(filePath)
	}

	ext := strings.ToLower(filepath.Ext(filePath))
	sourceMIME := detectFileMIME(ext)
	targetMIME := ""
	if convertToWorkspace {
		targetMIME = workspaceConversionTarget[ext]
	}

	meta, statusCode, err := c.doMultipartUpload(ctx, token, fileName, parentFolderID, sourceMIME, targetMIME, data)
	if err != nil && targetMIME != "" && (statusCode == http.StatusBadRequest || statusCode == http.StatusUnsupportedMediaType || statusCode >= 500) {
		// Schema requirement: if conversion fails, upload in original format.
		meta, _, err = c.doMultipartUpload(ctx, token, fileName, parentFolderID, sourceMIME, "", data)
		if err != nil {
			return UploadResult{}, err
		}
		return UploadResult{
			FileID:      meta.ID,
			FileName:    meta.Name,
			MimeType:    meta.MimeType,
			WebViewLink: meta.WebViewLink,
			Converted:   false,
		}, nil
	}
	if err != nil {
		return UploadResult{}, err
	}

	return UploadResult{
		FileID:      meta.ID,
		FileName:    meta.Name,
		MimeType:    meta.MimeType,
		WebViewLink: meta.WebViewLink,
		Converted:   targetMIME != "" && meta.MimeType == targetMIME,
	}, nil
}

func (c *DriveClient) doMultipartUpload(ctx context.Context, token, fileName, parentFolderID, sourceMIME, targetMIME string, data []byte) (FileMetadata, int, error) {
	metadata := map[string]any{
		"name": fileName,
	}
	if strings.TrimSpace(parentFolderID) != "" {
		metadata["parents"] = []string{strings.TrimSpace(parentFolderID)}
	}
	if targetMIME != "" {
		metadata["mimeType"] = targetMIME
	}
	metaJSON, err := json.Marshal(metadata)
	if err != nil {
		return FileMetadata{}, 0, err
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	metaHeader := make(textproto.MIMEHeader)
	metaHeader.Set("Content-Type", "application/json; charset=UTF-8")
	metaPart, err := mw.CreatePart(metaHeader)
	if err != nil {
		return FileMetadata{}, 0, err
	}
	if _, err := metaPart.Write(metaJSON); err != nil {
		return FileMetadata{}, 0, err
	}

	mediaHeader := make(textproto.MIMEHeader)
	mediaHeader.Set("Content-Type", sourceMIME)
	mediaPart, err := mw.CreatePart(mediaHeader)
	if err != nil {
		return FileMetadata{}, 0, err
	}
	if _, err := mediaPart.Write(data); err != nil {
		return FileMetadata{}, 0, err
	}

	if err := mw.Close(); err != nil {
		return FileMetadata{}, 0, err
	}

	endpoint := fmt.Sprintf("%s/files?uploadType=multipart&fields=id,name,mimeType,webViewLink&supportsAllDrives=true", c.uploadBase)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return FileMetadata{}, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "multipart/related; boundary="+mw.Boundary())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return FileMetadata{}, 0, fmt.Errorf("drive upload request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return FileMetadata{}, resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return FileMetadata{}, resp.StatusCode, fmt.Errorf("drive upload failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var out FileMetadata
	if err := json.Unmarshal(respBody, &out); err != nil {
		return FileMetadata{}, resp.StatusCode, fmt.Errorf("decode drive upload response: %w", err)
	}
	return out, resp.StatusCode, nil
}

func detectFileMIME(ext string) string {
	if m, ok := officeExtensionMIME[ext]; ok {
		return m
	}
	if m := mime.TypeByExtension(ext); m != "" {
		if idx := strings.Index(m, ";"); idx > 0 {
			m = strings.TrimSpace(m[:idx])
		}
		return m
	}
	return "application/octet-stream"
}

func writeStreamToFile(destPath string, r io.Reader) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return 0, fmt.Errorf("create destination directory: %w", err)
	}
	f, err := os.Create(destPath)
	if err != nil {
		return 0, fmt.Errorf("create destination file: %w", err)
	}
	n, copyErr := io.Copy(f, r)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(destPath)
		return 0, fmt.Errorf("write destination file: %w", copyErr)
	}
	if closeErr != nil {
		return 0, fmt.Errorf("close destination file: %w", closeErr)
	}
	return n, nil
}

// SanitizeFilename strips directory separators and traversal segments from a Drive filename.
func SanitizeFilename(name, fallback string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	name = filepath.Base(name)
	if name == "" || name == "." || name == ".." {
		return fallback
	}
	return name
}
