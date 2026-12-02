package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"gemini-connector/internal/proto"
)

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	return u
}

func makeTestPNG(t *testing.T, w, h int, noisy bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if noisy {
		rng := rand.New(rand.NewSource(42))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				img.SetRGBA(x, y, color.RGBA{
					R: uint8(rng.Intn(256)),
					G: uint8(rng.Intn(256)),
					B: uint8(rng.Intn(256)),
					A: 255,
				})
			}
		}
	} else {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				img.SetRGBA(x, y, color.RGBA{R: 12, G: 120, B: 220, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeTestDOCX(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(`<w:document/>`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAttachmentManagerScottyUploadAndRetry(t *testing.T) {
	var startAuth []string
	var chunkOffsets []string
	var putBody bytes.Buffer
	var directFinal atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/upload/":
			auth := r.Header.Get("Authorization")
			startAuth = append(startAuth, auth)
			if auth == "Bearer expired-tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("Push-ID") != defaultAttachmentUploadPushID {
				http.Error(w, "wrong Push-ID", http.StatusBadRequest)
				return
			}
			if r.Header.Get("X-Tenant-Id") != attachmentUploadTenantID {
				http.Error(w, "wrong X-Tenant-Id", http.StatusBadRequest)
				return
			}
			if r.Header.Get("X-Goog-Upload-Command") != "start" || r.Header.Get("X-Goog-Upload-Protocol") != "resumable" {
				http.Error(w, "bad upload headers", http.StatusBadRequest)
				return
			}
			if directFinal.Load() {
				w.Header().Set("X-Goog-Upload-Status", "final")
				_, _ = w.Write([]byte("blob-direct-final"))
				return
			}
			w.Header().Set("X-Goog-Upload-Status", "active")
			w.Header().Set("X-Goog-Upload-URL", "http://"+r.Host+"/session/1")
			w.Header().Set("X-Goog-Upload-Chunk-Granularity", "262144")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/session/1":
			chunkOffsets = append(chunkOffsets, r.Header.Get("X-Goog-Upload-Offset")+":"+r.Header.Get("X-Goog-Upload-Command"))
			b, _ := io.ReadAll(r.Body)
			putBody.Write(b)
			if strings.Contains(r.Header.Get("X-Goog-Upload-Command"), "finalize") {
				w.Header().Set("X-Goog-Upload-Status", "final")
				_, _ = w.Write([]byte("blob-upload-ok\n"))
			} else {
				w.Header().Set("X-Goog-Upload-Status", "active")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	toks := &fakeSkillTokenProvider{tokens: []string{"expired-tok", "fresh-tok"}}
	mgr := NewAttachmentManager(toks, nil)
	mgr.uploadURL = srv.URL + "/upload/"
	mgr.allowTestHosts = true

	payload := []byte("hello-scotty-attachment")
	blobID, err := mgr.UploadBytes(context.Background(), payload, "image/png", "sample.png")
	if err != nil {
		t.Fatalf("UploadBytes: %v", err)
	}
	if blobID != "blob-upload-ok" {
		t.Fatalf("blobID = %q, want blob-upload-ok", blobID)
	}
	if toks.invalidated != 1 {
		t.Fatalf("expected 1 MarkInvalid call, got %d", toks.invalidated)
	}
	if len(startAuth) != 2 || startAuth[0] != "Bearer expired-tok" || startAuth[1] != "Bearer fresh-tok" {
		t.Fatalf("unexpected start auth attempts: %v", startAuth)
	}
	if !bytes.Equal(putBody.Bytes(), payload) {
		t.Fatalf("uploaded body mismatch")
	}
	if len(chunkOffsets) != 1 || chunkOffsets[0] != "0:upload, finalize" {
		t.Fatalf("unexpected chunk commands: %v", chunkOffsets)
	}

	// Short-circuit X-Goog-Upload-Status: final on start response.
	directFinal.Store(true)
	blobID2, err := mgr.UploadBytes(context.Background(), payload, "image/png", "sample2.png")
	if err != nil || blobID2 != "blob-direct-final" {
		t.Fatalf("direct final upload = (%q, %v), want blob-direct-final", blobID2, err)
	}
}

func TestAttachmentImageDownscaling(t *testing.T) {
	smallPNG := makeTestPNG(t, 64, 64, false)
	outSmall, mtSmall, metaSmall, err := reduceImageIfNeeded(smallPNG, "image/png")
	if err != nil {
		t.Fatalf("reduceImageIfNeeded(small): %v", err)
	}
	if metaSmall.Resized || mtSmall != "image/png" || !bytes.Equal(outSmall, smallPNG) {
		t.Fatalf("expected small PNG unchanged, got resized=%v mt=%q", metaSmall.Resized, mtSmall)
	}

	// Oversized dimensions (> 4096px) trigger proportional downscaling to <= 4096px.
	widePNG := makeTestPNG(t, 4500, 120, false)
	outWide, mtWide, metaWide, err := reduceImageIfNeeded(widePNG, "image/png")
	if err != nil {
		t.Fatalf("reduceImageIfNeeded(wide): %v", err)
	}
	if !metaWide.Resized || mtWide != "image/jpeg" {
		t.Fatalf("expected wide image resized to jpeg, got resized=%v mt=%q", metaWide.Resized, mtWide)
	}
	if metaWide.OriginalWidth != 4500 || metaWide.Width > maxImageDimension || metaWide.Height > maxImageDimension {
		t.Fatalf("unexpected resized dimensions: %+v", metaWide)
	}
	if len(outWide) == 0 || len(outWide) > maxImageDirectBytes {
		t.Fatalf("unexpected output size: %d", len(outWide))
	}
}

func TestViewFileAndReadFileMultimodal(t *testing.T) {
	workDir := t.TempDir()
	pngPath := filepath.Join(workDir, "shot.png")
	bigImgPath := filepath.Join(workDir, "wide.png")
	pdfPath := filepath.Join(workDir, "spec.pdf")
	docxPath := filepath.Join(workDir, "doc.docx")
	txtPath := filepath.Join(workDir, "notes.txt")
	binPath := filepath.Join(workDir, "prog.bin")

	if err := os.WriteFile(pngPath, makeTestPNG(t, 16, 16, false), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bigImgPath, makeTestPNG(t, 4200, 80, false), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docxPath, makeTestDOCX(t), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(txtPath, []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binPath, []byte{0x7f, 'E', 'L', 'F', 0, 1, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}

	var seq atomic.Int32
	scotty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/upload/" {
			w.Header().Set("X-Goog-Upload-Status", "final")
			_, _ = w.Write([]byte("vf-blob-" + string(rune('0'+seq.Add(1)))))
			return
		}
		http.NotFound(w, r)
	}))
	defer scotty.Close()

	folders, err := NewFolderStore(filepath.Join(t.TempDir(), "folders.json"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	folders.SetActiveAccount("acct", "")
	if _, _, err := folders.AttachFolder("chat-vf", workDir); err != nil {
		t.Fatal(err)
	}

	attMgr := NewAttachmentManager(&fakeSkillTokenProvider{tokens: []string{"tok-vf"}}, nil)
	attMgr.uploadURL = scotty.URL + "/upload/"
	attMgr.allowTestHosts = true

	disp := NewDispatcher(Config{Folders: folders, Attachments: attMgr})
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-vf", AccountKey: "acct"}

	// PNG via read_file alias
	resPNG := disp.Dispatch(ctx, ec, "read_file", map[string]any{"path": pngPath})
	if resPNG.Data["error"] != nil || len(resPNG.Attachments) != 1 {
		t.Fatalf("read_file PNG failed: data=%#v atts=%#v", resPNG.Data, resPNG.Attachments)
	}
	if resPNG.Attachments[0].FileType != proto.FileTypeImage || resPNG.Attachments[0].MimeType != "image/png" || resPNG.Attachments[0].BlobID == "" {
		t.Fatalf("unexpected PNG attachment: %#v", resPNG.Attachments[0])
	}

	// Oversized PNG -> downscaled note
	resBig := disp.Dispatch(ctx, ec, "view_file", map[string]any{"AbsolutePath": bigImgPath})
	if resBig.Data["resized"] != true || !strings.Contains(resBig.Data["note"].(string), "downscaled copy") {
		t.Fatalf("expected resized note, got %#v", resBig.Data)
	}

	// PDF
	resPDF := disp.Dispatch(ctx, ec, "view_file", map[string]any{"AbsolutePath": pdfPath})
	if len(resPDF.Attachments) != 1 || resPDF.Attachments[0].FileType != proto.FileTypePDF {
		t.Fatalf("expected PDF attachment, got %#v", resPDF.Attachments)
	}

	// DOCX
	resDOCX := disp.Dispatch(ctx, ec, "view_file", map[string]any{"AbsolutePath": docxPath})
	if len(resDOCX.Attachments) != 1 || resDOCX.Attachments[0].FileType != proto.FileTypeWord {
		t.Fatalf("expected Word attachment, got %#v", resDOCX.Attachments)
	}

	// Text regression check
	resTxt := disp.Dispatch(ctx, ec, "view_file", map[string]any{"AbsolutePath": txtPath, "StartLine": 2, "EndLine": 2})
	if len(resTxt.Attachments) != 0 || resTxt.Data["content"] != "   2: line2\n" {
		t.Fatalf("unexpected text view_file result: %#v", resTxt)
	}

	// Non-multimodal binary regression check
	resBin := disp.Dispatch(ctx, ec, "view_file", map[string]any{"AbsolutePath": binPath})
	if len(resBin.Attachments) != 0 || !strings.Contains(resBin.Data["content"].(string), "cannot render as UTF-8 text") {
		t.Fatalf("unexpected non-multimodal binary result: %#v", resBin)
	}
}

func TestWriteToFileDownloadUri(t *testing.T) {
	workDir := t.TempDir()
	folders, err := NewFolderStore(filepath.Join(t.TempDir(), "folders.json"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	folders.SetActiveAccount("acct", "")
	if _, _, err := folders.AttachFolder("chat-dl", workDir); err != nil {
		t.Fatal(err)
	}

	wantBytes := makeTestPNG(t, 8, 8, false)
	var redirectAuth string

	extHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("redirected-bytes"))
	}))
	defer extHost.Close()

	var authAttempts atomic.Int32
	contribSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			if r.Header.Get("Authorization") != "Bearer good-tok" {
				authAttempts.Add(1)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(wantBytes)
		case "/sso":
			if r.Header.Get("Authorization") != "Bearer good-tok" {
				w.Header().Set("Content-Type", "text/html")
				http.Redirect(w, r, "https://accounts.google.com/ServiceLogin", http.StatusFound)
				return
			}
			_, _ = w.Write([]byte("after-sso-refresh"))
		case "/redir":
			// Use 127.0.0.1 vs localhost or direct external target to verify Authorization handling.
			http.Redirect(w, r, extHost.URL+"/file", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer contribSrv.Close()

	toks := &fakeSkillTokenProvider{tokens: []string{"bad-tok", "good-tok"}}
	attMgr := NewAttachmentManager(toks, nil)
	attMgr.allowTestHosts = true
	backupMgr := &BackupManager{Folders: folders}
	disp := NewDispatcher(Config{Folders: folders, Backup: backupMgr, Attachments: attMgr})
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-dl", AccountKey: "acct"}

	// 1. Reject disallowed DownloadUri hosts/schemes.
	strictMgr := NewAttachmentManager(toks, nil)
	if _, err := strictMgr.DownloadChatAttachment(ctx, "http://contribution.usercontent.google.com/a.png"); err == nil || !strings.Contains(err.Error(), "Invalid DownloadUri") {
		t.Fatalf("expected http DownloadUri rejected, got %v", err)
	}
	if _, err := strictMgr.DownloadChatAttachment(ctx, "https://evil.example.com/a.png"); err == nil || !strings.Contains(err.Error(), "Invalid DownloadUri") {
		t.Fatalf("expected non-contrib DownloadUri rejected, got %v", err)
	}
	if !strictMgr.isAllowedContribURL(mustParseURL(t, "https://contribution.usercontent.google.com/abc")) {
		t.Fatal("expected contribution.usercontent.google.com allowed")
	}
	if !strictMgr.isAllowedContribURL(mustParseURL(t, "https://contribution-pa.usercontent.google.com/abc")) {
		t.Fatal("expected contribution-pa.usercontent.google.com allowed")
	}

	// 2. Download with 401 token refresh retry and write to disk.
	dest := filepath.Join(workDir, "downloaded.png")
	res := disp.Dispatch(ctx, ec, "write_to_file", map[string]any{
		"TargetFile":  dest,
		"DownloadUri": contribSrv.URL + "/ok.png",
	})
	if res.Data["error"] != nil {
		t.Fatalf("write_to_file DownloadUri failed: %#v", res.Data)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, wantBytes) {
		t.Fatalf("downloaded file mismatch: err=%v len=%d", err, len(got))
	}
	if authAttempts.Load() != 1 || toks.invalidated != 1 {
		t.Fatalf("expected 1 auth retry, attempts=%d invalidated=%d", authAttempts.Load(), toks.invalidated)
	}

	// 3. Existing file without Overwrite fails; with Overwrite=true backs up and writes.
	resNoOverwrite := disp.Dispatch(ctx, ec, "write_to_file", map[string]any{
		"TargetFile":  dest,
		"DownloadUri": contribSrv.URL + "/ok.png",
	})
	if resNoOverwrite.Data["error"] == nil || !strings.Contains(resNoOverwrite.Data["error"].(string), "already exists") {
		t.Fatalf("expected already exists error, got %#v", resNoOverwrite.Data)
	}

	resOverwrite := disp.Dispatch(ctx, ec, "write_to_file", map[string]any{
		"TargetFile":  dest,
		"DownloadUri": contribSrv.URL + "/sso",
		"Overwrite":   true,
	})
	if resOverwrite.Data["error"] != nil {
		t.Fatalf("overwrite DownloadUri failed: %#v", resOverwrite.Data)
	}
	got2, _ := os.ReadFile(dest)
	if string(got2) != "after-sso-refresh" {
		t.Fatalf("unexpected overwritten content: %q", string(got2))
	}

	// 4. Verify cross-domain redirect strips Authorization in production mode.
	redirReq, _ := http.NewRequest(http.MethodGet, "https://cdn.example.com/file", nil)
	redirReq.Header.Set("Authorization", "Bearer secret-tok")
	origReq, _ := http.NewRequest(http.MethodGet, "https://contribution.usercontent.google.com/abc", nil)
	if err := strictMgr.checkRedirect(redirReq, []*http.Request{origReq}); err != nil {
		t.Fatalf("checkRedirect unexpected err: %v", err)
	}
	if gotAuth := redirReq.Header.Get("Authorization"); gotAuth != "" {
		t.Fatalf("expected Authorization stripped on non-Google redirect, got %q", gotAuth)
	}
	_ = redirectAuth
}
