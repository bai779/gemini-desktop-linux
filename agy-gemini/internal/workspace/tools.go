package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agy-gemini/internal/tools"
)

const groupWorkspace = "client_workspace_agent"

// Service exposes the 3 Google Drive client_workspace_agent operations scoped strictly to connected folders.
type Service struct {
	client *DriveClient
}

// NewService creates a workspace Drive tool Service with the given Config.
func NewService(cfg Config) *Service {
	return &Service{client: NewDriveClient(cfg)}
}

// Client returns the underlying DriveClient.
func (s *Service) Client() *DriveClient {
	return s.client
}

// Register registers the 3 client_workspace_agent operations in reg:
//   - download_from_drive
//   - export_from_drive
//   - upload_to_drive
func (s *Service) Register(reg *tools.Registry) {
	if reg == nil {
		return
	}

	reg.Register(tools.ToolSpec{
		Group:       groupWorkspace,
		Name:        "download_from_drive",
		Description: "Download a file from Google Drive by its file ID into a connected folder.",
		ReadOnly:    true,
		Gate:        "always",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"FileId":          map[string]any{"type": "string"},
				"DestinationPath": map[string]any{"type": "string"},
			},
			"required": []string{"FileId"},
		},
	}, s.handleDownloadFromDrive)

	reg.Register(tools.ToolSpec{
		Group:       groupWorkspace,
		Name:        "export_from_drive",
		Description: "Export a Google Workspace file (Docs, Sheets, Slides) to a specified format within a connected folder.",
		ReadOnly:    true,
		Gate:        "always",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"FileId":          map[string]any{"type": "string"},
				"MimeType":        map[string]any{"type": "string"},
				"DestinationPath": map[string]any{"type": "string"},
			},
			"required": []string{"FileId"},
		},
	}, s.handleExportFromDrive)

	reg.Register(tools.ToolSpec{
		Group:       groupWorkspace,
		Name:        "upload_to_drive",
		Description: "Upload a local file from a connected folder to Google Drive.",
		Gate:        "always",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"FilePath":                 map[string]any{"type": "string"},
				"FileName":                 map[string]any{"type": "string"},
				"ParentFolderId":           map[string]any{"type": "string"},
				"ConvertToWorkspaceFormat": map[string]any{"type": "boolean"},
			},
			"required": []string{"FilePath"},
		},
	}, s.handleUploadToDrive)
}

func requireToken(ctx context.Context, ectx *tools.ExecContext) (string, error) {
	if ectx == nil || ectx.TokenProvider == nil {
		return "", fmt.Errorf("OAuth TokenProvider is not configured")
	}
	tok, err := ectx.TokenProvider(ctx)
	if err != nil {
		return "", fmt.Errorf("obtain OAuth token: %w", err)
	}
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return "", fmt.Errorf("OAuth TokenProvider returned empty token")
	}
	return tok, nil
}

// resolveConnectedDestination ensures every Drive download/export writes strictly inside a connected folder.
func resolveConnectedDestination(ectx *tools.ExecContext, destPath, fallbackFilename string) (string, error) {
	if ectx == nil || ectx.Folders == nil {
		return "", fmt.Errorf("ConnectedFolderStore is required for Google Drive file operations")
	}
	destPath = strings.TrimSpace(destPath)
	if destPath == "" {
		folders := ectx.Folders.List(ectx.ConversationID)
		if len(folders) == 0 {
			return "", fmt.Errorf("no connected folders available; connect a folder or provide a DestinationPath inside a connected folder")
		}
		destPath = filepath.Join(folders[0].Path, fallbackFilename)
	}

	canonical, err := ectx.Folders.AuthorizePath(ectx.ConversationID, destPath, ectx.AgentHome, ectx.WorkspaceDir)
	if err != nil {
		return "", err
	}
	// If the target path is an existing directory, append the sanitized filename inside it.
	if info, statErr := os.Stat(canonical); statErr == nil && info.IsDir() {
		candidate := filepath.Join(canonical, fallbackFilename)
		return ectx.Folders.AuthorizePath(ectx.ConversationID, candidate, ectx.AgentHome, ectx.WorkspaceDir)
	}
	return canonical, nil
}

func (s *Service) handleDownloadFromDrive(ctx context.Context, ectx *tools.ExecContext, args map[string]any) tools.ToolResult {
	fileID := strings.TrimSpace(tools.ArgString(args, "FileId", ""))
	if fileID == "" {
		return tools.ErrorResult("FileId is required")
	}
	destPath := tools.ArgString(args, "DestinationPath", "")

	tok, err := requireToken(ctx, ectx)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}

	fallbackName := SanitizeFilename(fileID, "drive_download")
	if strings.TrimSpace(destPath) == "" {
		if meta, merr := s.client.GetMetadata(ctx, tok, fileID); merr == nil && meta.Name != "" {
			fallbackName = SanitizeFilename(meta.Name, fallbackName)
		}
	}

	resolvedDest, err := resolveConnectedDestination(ectx, destPath, fallbackName)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}

	res, err := s.client.DownloadFile(ctx, tok, fileID, resolvedDest)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{
		"file_id":    res.FileID,
		"file_name":  res.FileName,
		"mime_type":  res.MimeType,
		"path":       res.Path,
		"size_bytes": res.SizeBytes,
	})
}

func (s *Service) handleExportFromDrive(ctx context.Context, ectx *tools.ExecContext, args map[string]any) tools.ToolResult {
	fileID := strings.TrimSpace(tools.ArgString(args, "FileId", ""))
	if fileID == "" {
		return tools.ErrorResult("FileId is required")
	}
	rawMIME := tools.ArgString(args, "MimeType", "application/pdf")
	canonicalMIME, ext, err := NormalizeExportMIMEType(rawMIME)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	destPath := tools.ArgString(args, "DestinationPath", "")

	tok, err := requireToken(ctx, ectx)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}

	fallbackName := SanitizeFilename(fileID, "drive_export") + ext
	if strings.TrimSpace(destPath) == "" {
		if meta, merr := s.client.GetMetadata(ctx, tok, fileID); merr == nil && meta.Name != "" {
			base := SanitizeFilename(meta.Name, fileID)
			if !strings.HasSuffix(strings.ToLower(base), ext) {
				base += ext
			}
			fallbackName = base
		}
	}

	resolvedDest, err := resolveConnectedDestination(ectx, destPath, fallbackName)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}

	res, err := s.client.ExportFile(ctx, tok, fileID, canonicalMIME, resolvedDest)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{
		"file_id":    res.FileID,
		"file_name":  res.FileName,
		"mime_type":  res.MimeType,
		"path":       res.Path,
		"size_bytes": res.SizeBytes,
	})
}

func (s *Service) handleUploadToDrive(ctx context.Context, ectx *tools.ExecContext, args map[string]any) tools.ToolResult {
	filePath := strings.TrimSpace(tools.ArgString(args, "FilePath", ""))
	if filePath == "" {
		return tools.ErrorResult("FilePath is required")
	}
	if ectx == nil || ectx.Folders == nil {
		return tools.ErrorResult("ConnectedFolderStore is required for Google Drive file operations")
	}
	resolvedSrc, err := ectx.Folders.AuthorizePath(ectx.ConversationID, filePath, ectx.AgentHome, ectx.WorkspaceDir)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}

	tok, err := requireToken(ctx, ectx)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}

	fileName := tools.ArgString(args, "FileName", "")
	parentFolderID := tools.ArgString(args, "ParentFolderId", "")
	convert := tools.ArgBool(args, "ConvertToWorkspaceFormat", false)

	res, err := s.client.UploadFile(ctx, tok, resolvedSrc, fileName, parentFolderID, convert)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{
		"file_id":       res.FileID,
		"file_name":     res.FileName,
		"mime_type":     res.MimeType,
		"web_view_link": res.WebViewLink,
		"converted":     res.Converted,
	})
}
