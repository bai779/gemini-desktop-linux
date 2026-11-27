package tools

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxFindResults = 50
	maxGrepResults = 50
	maxViewBytes   = 20 * 1024 * 1024 // 20 MiB safety cap
)

// CoreToolset bundles the state needed by the core device tools, scheduler, and skill store.
type CoreToolset struct {
	Commands  *CommandRegistry
	Scheduler *Scheduler
	Skills    *SkillStore
}

// NewCoreToolset constructs a CoreToolset with default dependencies where nil.
func NewCoreToolset(sandbox *SandboxRunner, skillsDir string, onSchedule func(ScheduledJob)) *CoreToolset {
	if sandbox == nil {
		sandbox = NewSandboxRunner()
	}
	return &CoreToolset{
		Commands:  NewCommandRegistry(sandbox),
		Scheduler: NewScheduler(onSchedule),
		Skills:    NewSkillStore(skillsDir),
	}
}

// Close releases background commands and scheduled timers.
func (ct *CoreToolset) Close() {
	if ct == nil {
		return
	}
	if ct.Commands != nil {
		ct.Commands.Close()
	}
	if ct.Scheduler != nil {
		ct.Scheduler.Close()
	}
}

// RegisterAll registers all 13 active device_tools_agent tools plus manage_task, schedule,
// read_file, list_skills, lookup_skill, and lookup_skills into reg.
func (ct *CoreToolset) RegisterAll(reg *Registry) {
	if reg == nil {
		return
	}
	specFor := func(name string) ToolSpec {
		if s, ok := FirstPartyToolSpec(name); ok {
			return s
		}
		for _, s := range ExtraClientToolDeclarations() {
			if s.Name == name {
				return s
			}
		}
		return ToolSpec{Name: name}
	}

	reg.Register(specFor("list_dir"), ct.handleListDir)
	reg.Register(specFor("view_file"), ct.handleViewFile)
	reg.Register(specFor("read_file"), ct.handleReadFile)
	reg.Register(specFor("write_to_file"), ct.handleWriteToFile)
	reg.Register(specFor("replace_file_content"), ct.handleReplaceFileContent)
	reg.Register(specFor("multi_replace_file_content"), ct.handleMultiReplaceFileContent)
	reg.Register(specFor("find_folders"), ct.handleFindFolders)
	reg.Register(specFor("connect_folders"), ct.handleConnectFolders)
	reg.Register(specFor("find_by_name"), ct.handleFindByName)
	reg.Register(specFor("grep_search"), ct.handleGrepSearch)
	reg.Register(specFor("run_command"), ct.Commands.RunCommand)
	reg.Register(specFor("command_status"), ct.Commands.CommandStatus)
	reg.Register(specFor("send_command_input"), ct.Commands.SendCommandInput)
	reg.Register(specFor("run_python"), ct.handleRunPython)
	reg.Register(specFor("manage_task"), ct.Commands.ManageTask)
	reg.Register(specFor("schedule"), ct.Scheduler.HandleSchedule)
	reg.Register(specFor("list_skills"), ct.Skills.HandleListSkills)
	reg.Register(specFor("lookup_skill"), ct.Skills.HandleLookupSkill)
	reg.Register(specFor("lookup_skills"), ct.Skills.HandleLookupSkills)
}

func authorize(ectx *ExecContext, rawPath string) (string, error) {
	if rawPath == "" {
		return "", errors.New("path is required")
	}
	if ectx != nil && ectx.Folders != nil {
		return ectx.Folders.AuthorizePath(ectx.ConversationID, rawPath, ectx.AgentHome, ectx.WorkspaceDir)
	}
	// Fallback when no folder store is attached: still reject traversal and resolve canonical path.
	agentHome := ""
	wsDir := ""
	if ectx != nil {
		agentHome = ectx.AgentHome
		wsDir = ectx.WorkspaceDir
	}
	return ResolveCanonical(ExpandPath(rawPath, agentHome, wsDir))
}

func (ct *CoreToolset) handleListDir(_ context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	rawPath := ArgString(args, "DirectoryPath", "")
	if rawPath == "" {
		return ErrorResult("DirectoryPath is required")
	}
	dirPath, err := authorize(ectx, rawPath)
	if err != nil {
		return ErrorResult(err.Error())
	}
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return ErrorfResult("list_dir %s: %v", dirPath, err)
	}

	items := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		full := filepath.Join(dirPath, entry.Name())
		if ectx != nil && ectx.Folders != nil && ectx.Folders.IsProhibited(full) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		item := map[string]any{
			"name":   entry.Name(),
			"is_dir": entry.IsDir(),
		}
		if entry.IsDir() {
			item["type"] = "directory"
		} else {
			item["type"] = "file"
			item["size"] = info.Size()
		}
		items = append(items, item)
	}
	return OKResult(map[string]any{
		"directory": dirPath,
		"entries":   items,
		"count":     len(items),
	})
}

func (ct *CoreToolset) handleReadFile(ctx context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	cloned := make(map[string]any, len(args)+1)
	for k, v := range args {
		cloned[k] = v
	}
	if ArgString(cloned, "AbsolutePath", "") == "" {
		if p := ArgString(cloned, "Path", ""); p != "" {
			cloned["AbsolutePath"] = p
		}
	}
	return ct.handleViewFile(ctx, ectx, cloned)
}

func detectMultimodalMime(path string, data []byte) (string, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".png":
		return "image/png", true
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".gif":
		return "image/gif", true
	case ".webp":
		return "image/webp", true
	case ".bmp":
		return "image/bmp", true
	case ".heic", ".heif":
		return "image/heic", true
	case ".pdf":
		return "application/pdf", true
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document", true
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", true
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation", true
	case ".mp3":
		return "audio/mpeg", true
	case ".wav":
		return "audio/wav", true
	case ".ogg":
		return "audio/ogg", true
	case ".mp4":
		return "video/mp4", true
	case ".webm":
		return "video/webm", true
	}

	if len(data) == 0 {
		return "text/plain", false
	}
	sniff := data
	if len(sniff) > 512 {
		sniff = sniff[:512]
	}
	ct := http.DetectContentType(sniff)
	if strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "audio/") || strings.HasPrefix(ct, "video/") || ct == "application/pdf" {
		return ct, true
	}
	if bytes.IndexByte(sniff, 0) >= 0 || !utf8.Valid(sniff) {
		if m := mime.TypeByExtension(ext); m != "" {
			return m, true
		}
		return "application/octet-stream", true
	}
	return "text/plain", false
}

func (ct *CoreToolset) handleViewFile(_ context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	rawPath := ArgString(args, "AbsolutePath", "")
	if rawPath == "" {
		return ErrorResult("AbsolutePath is required")
	}
	filePath, err := authorize(ectx, rawPath)
	if err != nil {
		return ErrorResult(err.Error())
	}
	fi, err := os.Stat(filePath)
	if err != nil {
		return ErrorfResult("view_file %s: %v", filePath, err)
	}
	if fi.IsDir() {
		return ErrorfResult("view_file %s: path is a directory, use list_dir", filePath)
	}
	if fi.Size() > maxViewBytes {
		return ErrorfResult("view_file %s: file too large (%d bytes, limit %d)", filePath, fi.Size(), maxViewBytes)
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		return ErrorfResult("view_file %s: %v", filePath, err)
	}

	mimeType, isBinary := detectMultimodalMime(filePath, data)
	if isBinary {
		blob := ImageBlob{
			MimeType: mimeType,
			Data:     data,
			Name:     filepath.Base(filePath),
		}
		return OKResult(map[string]any{
			"path":       filePath,
			"mime_type":  mimeType,
			"size_bytes": len(data),
			"is_binary":  true,
		}, blob)
	}

	text := string(data)
	lines := strings.Split(text, "\n")
	// Preserve consistent line count when file ends with trailing newline.
	totalLines := len(lines)
	if totalLines > 0 && lines[totalLines-1] == "" && strings.HasSuffix(text, "\n") {
		lines = lines[:totalLines-1]
		totalLines = len(lines)
	}

	startLine := ArgInt(args, "StartLine", 1)
	endLine := ArgInt(args, "EndLine", totalLines)
	if startLine < 1 {
		startLine = 1
	}
	if endLine <= 0 || endLine > totalLines {
		endLine = totalLines
	}
	if totalLines == 0 {
		return OKResult(map[string]any{
			"path":        filePath,
			"content":     "",
			"total_lines": 0,
			"start_line":  0,
			"end_line":    0,
		})
	}
	if startLine > totalLines || startLine > endLine {
		return ErrorfResult("invalid line range %d-%d for file with %d lines", startLine, endLine, totalLines)
	}

	selected := strings.Join(lines[startLine-1:endLine], "\n")
	return OKResult(map[string]any{
		"path":        filePath,
		"content":     selected,
		"total_lines": totalLines,
		"start_line":  startLine,
		"end_line":    endLine,
	})
}

func (ct *CoreToolset) handleWriteToFile(_ context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	rawPath := ArgString(args, "TargetFile", "")
	if rawPath == "" {
		return ErrorResult("TargetFile is required")
	}
	targetPath, err := authorize(ectx, rawPath)
	if err != nil {
		return ErrorResult(err.Error())
	}

	overwrite := ArgBool(args, "Overwrite", false)
	isArtifact := ArgBool(args, "IsArtifact", false)
	existed := false
	if _, err := os.Stat(targetPath); err == nil {
		existed = true
		if !overwrite {
			return ErrorfResult("file already exists: %s (set Overwrite=true to replace)", targetPath)
		}
	}

	var payload []byte
	if b64 := ArgString(args, "Base64Content", ""); b64 != "" {
		decoded, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(b64)
			if err != nil {
				return ErrorfResult("invalid Base64Content: %v", err)
			}
		}
		payload = decoded
	} else {
		if _, ok := args["Content"]; !ok {
			return ErrorResult("Content or Base64Content is required")
		}
		payload = []byte(ArgString(args, "Content", ""))
	}

	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return ErrorfResult("create parent directories: %v", err)
	}
	if err := os.WriteFile(targetPath, payload, 0o644); err != nil {
		return ErrorfResult("write_to_file %s: %v", targetPath, err)
	}

	return OKResult(map[string]any{
		"path":          targetPath,
		"bytes_written": len(payload),
		"overwritten":   existed,
		"is_artifact":   isArtifact,
	})
}

type replaceChunk struct {
	StartLine          int    `json:"StartLine"`
	EndLine            int    `json:"EndLine"`
	TargetContent      string `json:"TargetContent"`
	ReplacementContent string `json:"ReplacementContent"`
	AllowMultiple      bool   `json:"AllowMultiple"`
}

func applyReplacementChunk(lines []string, chunk replaceChunk) ([]string, int, error) {
	if chunk.TargetContent == "" {
		return nil, 0, errors.New("TargetContent cannot be empty")
	}
	if chunk.StartLine < 1 || chunk.EndLine < chunk.StartLine || chunk.EndLine > len(lines) {
		return nil, 0, fmt.Errorf("invalid line range %d-%d (file has %d lines)", chunk.StartLine, chunk.EndLine, len(lines))
	}
	window := strings.Join(lines[chunk.StartLine-1:chunk.EndLine], "\n")
	count := strings.Count(window, chunk.TargetContent)
	if count == 0 {
		return nil, 0, fmt.Errorf("TargetContent not found in lines %d-%d", chunk.StartLine, chunk.EndLine)
	}
	if count > 1 && !chunk.AllowMultiple {
		return nil, 0, fmt.Errorf("TargetContent matched %d times in lines %d-%d (set AllowMultiple=true to replace all)", count, chunk.StartLine, chunk.EndLine)
	}

	var replaced string
	replacements := count
	if chunk.AllowMultiple {
		replaced = strings.ReplaceAll(window, chunk.TargetContent, chunk.ReplacementContent)
	} else {
		replaced = strings.Replace(window, chunk.TargetContent, chunk.ReplacementContent, 1)
		replacements = 1
	}

	newLines := strings.Split(replaced, "\n")
	out := make([]string, 0, len(lines)-(chunk.EndLine-chunk.StartLine+1)+len(newLines))
	out = append(out, lines[:chunk.StartLine-1]...)
	out = append(out, newLines...)
	out = append(out, lines[chunk.EndLine:]...)
	return out, replacements, nil
}

func splitFileLines(content string) ([]string, bool) {
	hasTrailingNewline := strings.HasSuffix(content, "\n")
	trimmed := content
	if hasTrailingNewline {
		trimmed = strings.TrimSuffix(content, "\n")
	}
	if trimmed == "" {
		return []string{}, hasTrailingNewline
	}
	return strings.Split(trimmed, "\n"), hasTrailingNewline
}

func joinFileLines(lines []string, trailingNewline bool) string {
	out := strings.Join(lines, "\n")
	if trailingNewline && len(lines) > 0 {
		out += "\n"
	}
	return out
}

func (ct *CoreToolset) handleReplaceFileContent(_ context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	rawPath := ArgString(args, "TargetFile", "")
	if rawPath == "" {
		return ErrorResult("TargetFile is required")
	}
	targetPath, err := authorize(ectx, rawPath)
	if err != nil {
		return ErrorResult(err.Error())
	}

	data, err := os.ReadFile(targetPath)
	if err != nil {
		return ErrorfResult("read %s: %v", targetPath, err)
	}
	lines, trailingNL := splitFileLines(string(data))

	chunk := replaceChunk{
		StartLine:          ArgInt(args, "StartLine", 0),
		EndLine:            ArgInt(args, "EndLine", 0),
		TargetContent:      ArgString(args, "TargetContent", ""),
		ReplacementContent: ArgString(args, "ReplacementContent", ""),
		AllowMultiple:      ArgBool(args, "AllowMultiple", false),
	}
	updated, count, err := applyReplacementChunk(lines, chunk)
	if err != nil {
		return ErrorResult(err.Error())
	}

	if err := os.WriteFile(targetPath, []byte(joinFileLines(updated, trailingNL)), 0o644); err != nil {
		return ErrorfResult("write %s: %v", targetPath, err)
	}
	return OKResult(map[string]any{
		"path":         targetPath,
		"replacements": count,
	})
}

func (ct *CoreToolset) handleMultiReplaceFileContent(_ context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	rawPath := ArgString(args, "TargetFile", "")
	if rawPath == "" {
		return ErrorResult("TargetFile is required")
	}
	targetPath, err := authorize(ectx, rawPath)
	if err != nil {
		return ErrorResult(err.Error())
	}

	var chunks []replaceChunk
	switch rawChunks := args["ReplacementChunks"].(type) {
	case string:
		if err := json.Unmarshal([]byte(rawChunks), &chunks); err != nil {
			return ErrorfResult("invalid ReplacementChunks JSON: %v", err)
		}
	default:
		b, err := json.Marshal(rawChunks)
		if err != nil {
			return ErrorfResult("invalid ReplacementChunks: %v", err)
		}
		if err := json.Unmarshal(b, &chunks); err != nil {
			return ErrorfResult("invalid ReplacementChunks: %v", err)
		}
	}
	if len(chunks) == 0 {
		return ErrorResult("ReplacementChunks must contain at least one chunk")
	}

	// Sort descending by StartLine and check for overlapping ranges.
	sort.Slice(chunks, func(i, j int) bool {
		if chunks[i].StartLine == chunks[j].StartLine {
			return chunks[i].EndLine > chunks[j].EndLine
		}
		return chunks[i].StartLine > chunks[j].StartLine
	})
	for i := 0; i < len(chunks)-1; i++ {
		if chunks[i+1].EndLine >= chunks[i].StartLine {
			return ErrorfResult("overlapping replacement chunks: %d-%d and %d-%d",
				chunks[i+1].StartLine, chunks[i+1].EndLine, chunks[i].StartLine, chunks[i].EndLine)
		}
	}

	data, err := os.ReadFile(targetPath)
	if err != nil {
		return ErrorfResult("read %s: %v", targetPath, err)
	}
	lines, trailingNL := splitFileLines(string(data))

	totalReplacements := 0
	for _, ch := range chunks {
		var count int
		lines, count, err = applyReplacementChunk(lines, ch)
		if err != nil {
			return ErrorResult(err.Error())
		}
		totalReplacements += count
	}

	if err := os.WriteFile(targetPath, []byte(joinFileLines(lines, trailingNL)), 0o644); err != nil {
		return ErrorfResult("write %s: %v", targetPath, err)
	}
	return OKResult(map[string]any{
		"path":           targetPath,
		"chunks_applied": len(chunks),
		"replacements":   totalReplacements,
	})
}

func hasKeyword(pattern string) bool {
	for _, r := range pattern {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func globMatchCI(pattern, name string) bool {
	if pattern == "" {
		return true
	}
	lp := strings.ToLower(pattern)
	ln := strings.ToLower(name)
	if matched, err := filepath.Match(lp, ln); err == nil && matched {
		return true
	}
	// If pattern has no glob metacharacters, allow substring match.
	if !strings.ContainsAny(lp, "*?[") {
		return strings.Contains(ln, lp)
	}
	return false
}

func (ct *CoreToolset) handleFindFolders(ctx context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	if ectx == nil || ectx.Folders == nil {
		return ErrorResult("connected folder store is not configured")
	}
	if !ectx.Folders.AllowFolderSearch() {
		return ErrorResult("folder search is disabled by user settings (allowFolderSearch=false)")
	}

	folderPattern := strings.TrimSpace(ArgString(args, "FolderPattern", ""))
	filePattern := strings.TrimSpace(ArgString(args, "FilePattern", ""))
	if folderPattern == "" && filePattern == "" {
		return ErrorResult("at least one of FolderPattern or FilePattern must be specified")
	}
	if folderPattern != "" && !hasKeyword(folderPattern) {
		return ErrorResult("FolderPattern must contain a specific keyword (wildcard-only patterns are not allowed)")
	}
	if filePattern != "" && !hasKeyword(filePattern) {
		return ErrorResult("FilePattern must contain a specific keyword (wildcard-only patterns are not allowed)")
	}

	root := ectx.Folders.UserHome()
	if root == "" {
		return ErrorResult("cannot determine user home directory for find_folders")
	}

	const (
		maxDepth      = 6
		maxVisited    = 5000
		maxMatchCount = 30
	)
	skipNames := map[string]bool{
		".git": true, "node_modules": true, ".cache": true,
		".local": true, ".npm": true, ".cargo": true, ".venv": true, "__pycache__": true,
	}

	type queueItem struct {
		path  string
		depth int
	}
	queue := []queueItem{{path: root, depth: 0}}
	visited := 0
	results := make([]map[string]any, 0)

	for len(queue) > 0 && visited < maxVisited && len(results) < maxMatchCount {
		select {
		case <-ctx.Done():
			return ErrorResult("find_folders cancelled")
		default:
		}

		cur := queue[0]
		queue = queue[1:]
		visited++

		if cur.depth > 0 && ectx.Folders.IsProhibited(cur.path) {
			continue
		}

		entries, err := os.ReadDir(cur.path)
		if err != nil {
			continue
		}

		var matchedFiles []string
		for _, entry := range entries {
			name := entry.Name()
			childPath := filepath.Join(cur.path, name)
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			if entry.IsDir() {
				if skipNames[name] || ectx.Folders.IsProhibited(childPath) {
					continue
				}
				if cur.depth < maxDepth {
					queue = append(queue, queueItem{path: childPath, depth: cur.depth + 1})
				}
			} else if filePattern != "" && globMatchCI(filePattern, name) {
				matchedFiles = append(matchedFiles, name)
			}
		}

		if cur.depth == 0 {
			// Do not return home directory itself.
			continue
		}

		folderOK := folderPattern == "" || globMatchCI(folderPattern, filepath.Base(cur.path))
		fileOK := filePattern == "" || len(matchedFiles) > 0
		if folderOK && fileOK {
			item := map[string]any{
				"path": cur.path,
				"name": filepath.Base(cur.path),
			}
			if len(matchedFiles) > 0 {
				item["matched_files"] = matchedFiles
			}
			results = append(results, item)
		}
	}

	return OKResult(map[string]any{
		"folders": results,
		"count":   len(results),
	})
}

func (ct *CoreToolset) handleConnectFolders(ctx context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	if ectx == nil || ectx.Folders == nil {
		return ErrorResult("connected folder store is not configured")
	}

	paths, hasPaths := ArgStringSlice(args, "Paths")
	if !hasPaths || len(paths) == 0 {
		list := ectx.Folders.List(ectx.ConversationID)
		return OKResult(map[string]any{
			"connected_folders": list,
			"count":             len(list),
		})
	}

	// Pre-validate all requested folders before prompting user.
	validated := make([]string, 0, len(paths))
	for _, p := range paths {
		canonical, err := ectx.Folders.validateFolderToConnect(p)
		if err != nil {
			return ErrorResult(err.Error())
		}
		validated = append(validated, canonical)
	}

	if ectx.Approve != nil {
		approved, err := ectx.Approve(ctx, ApprovalRequest{
			ToolName: "connect_folders",
			Kind:     "connect_folders",
			Summary:  fmt.Sprintf("Grant access to folders: %s", strings.Join(validated, ", ")),
			Details:  map[string]any{"paths": validated},
		})
		if err != nil {
			return ErrorfResult("connect_folders approval error: %v", err)
		}
		if !approved {
			return ErrorResult("user denied folder connection request")
		}
	}

	connected := make([]ConnectedFolder, 0, len(validated))
	for _, p := range validated {
		cf, err := ectx.Folders.ConnectConversation(ectx.ConversationID, p)
		if err != nil {
			return ErrorResult(err.Error())
		}
		connected = append(connected, cf)
	}

	return OKResult(map[string]any{
		"connected":         connected,
		"connected_folders": ectx.Folders.List(ectx.ConversationID),
	})
}

func (ct *CoreToolset) handleFindByName(ctx context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	rawDir := ArgString(args, "SearchDirectory", "")
	pattern := ArgString(args, "Pattern", "")
	if rawDir == "" || pattern == "" {
		return ErrorResult("SearchDirectory and Pattern are required")
	}
	searchDir, err := authorize(ectx, rawDir)
	if err != nil {
		return ErrorResult(err.Error())
	}
	fi, err := os.Stat(searchDir)
	if err != nil || !fi.IsDir() {
		return ErrorfResult("SearchDirectory is not an accessible directory: %s", searchDir)
	}

	maxDepth := ArgInt(args, "MaxDepth", 10)
	if maxDepth < 1 {
		maxDepth = 1
	}
	typeFilter := strings.ToLower(strings.TrimSpace(ArgString(args, "Type", "any")))
	if typeFilter != "file" && typeFilter != "directory" && typeFilter != "any" {
		return ErrorfResult("invalid Type %q; expected 'file', 'directory', or 'any'", typeFilter)
	}

	matches := make([]map[string]any, 0)
	truncated := false

	err = filepath.WalkDir(searchDir, func(path string, d fs.DirEntry, walkErr error) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if walkErr != nil {
			return nil
		}
		if path == searchDir {
			return nil
		}
		if ectx != nil && ectx.Folders != nil && ectx.Folders.IsProhibited(path) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(searchDir, path)
		if err != nil {
			return nil
		}
		depth := strings.Count(rel, string(filepath.Separator)) + 1
		if depth > maxDepth {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		isDir := d.IsDir()
		if (typeFilter == "file" && isDir) || (typeFilter == "directory" && !isDir) {
			return nil
		}

		if globMatchCI(pattern, d.Name()) {
			if len(matches) >= maxFindResults {
				truncated = true
				return fs.SkipAll
			}
			info, err := d.Info()
			var size int64
			var modTime string
			if err == nil {
				size = info.Size()
				modTime = info.ModTime().UTC().Format(time.RFC3339)
			}
			kind := "file"
			if isDir {
				kind = "directory"
			}
			matches = append(matches, map[string]any{
				"path":          path,
				"relative_path": rel,
				"type":          kind,
				"size":          size,
				"mod_time":      modTime,
			})
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.SkipAll) {
		return ErrorfResult("find_by_name failed: %v", err)
	}

	return OKResult(map[string]any{
		"search_directory": searchDir,
		"matches":          matches,
		"count":            len(matches),
		"truncated":        truncated,
	})
}

func (ct *CoreToolset) handleGrepSearch(ctx context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	rawPath := ArgString(args, "SearchPath", "")
	query := ArgString(args, "Query", "")
	if rawPath == "" || query == "" {
		return ErrorResult("SearchPath and Query are required")
	}

	caseInsensitive := ArgBool(args, "CaseInsensitive", true)
	isRegex := ArgBool(args, "IsRegex", false)

	var re *regexp.Regexp
	if isRegex {
		pat := query
		if caseInsensitive {
			pat = "(?i)" + pat
		}
		var err error
		re, err = regexp.Compile(pat)
		if err != nil {
			return ErrorfResult("invalid regular expression: %v", err)
		}
	}
	lowerQuery := strings.ToLower(query)

	searchPath, err := authorize(ectx, rawPath)
	if err != nil {
		return ToolResult{
			Output: map[string]any{
				"error":               err.Error(),
				"unconnected_folders": []string{rawPath},
				"unreadable_files":    []string{},
			},
			Error:   err.Error(),
			IsError: true,
		}
	}

	matches := make([]map[string]any, 0)
	unconnected := make([]string, 0)
	unreadable := make([]string, 0)
	truncated := false

	scanFile := func(filePath string) {
		data, err := os.ReadFile(filePath)
		if err != nil {
			unreadable = append(unreadable, filePath)
			return
		}
		// Skip binary files.
		sniff := data
		if len(sniff) > 512 {
			sniff = sniff[:512]
		}
		if bytes.IndexByte(sniff, 0) >= 0 {
			return
		}
		lines := strings.Split(string(data), "\n")
		for idx, line := range lines {
			matched := false
			if re != nil {
				matched = re.MatchString(line)
			} else if caseInsensitive {
				matched = strings.Contains(strings.ToLower(line), lowerQuery)
			} else {
				matched = strings.Contains(line, query)
			}
			if matched {
				if len(matches) >= maxGrepResults {
					truncated = true
					return
				}
				matches = append(matches, map[string]any{
					"file":    filePath,
					"line":    idx + 1,
					"content": line,
				})
			}
		}
	}

	fi, err := os.Stat(searchPath)
	if err != nil {
		return ErrorfResult("grep_search %s: %v", searchPath, err)
	}
	if !fi.IsDir() {
		scanFile(searchPath)
	} else {
		_ = filepath.WalkDir(searchPath, func(path string, d fs.DirEntry, walkErr error) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			if walkErr != nil {
				unreadable = append(unreadable, path)
				return nil
			}
			if ectx != nil && ectx.Folders != nil && ectx.Folders.IsProhibited(path) {
				unconnected = append(unconnected, path)
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				if _, authErr := authorize(ectx, path); authErr != nil {
					unconnected = append(unconnected, path)
					return nil
				}
			}
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			scanFile(path)
			if truncated {
				return fs.SkipAll
			}
			return nil
		})
	}

	return OKResult(map[string]any{
		"matches":             matches,
		"count":               len(matches),
		"truncated":           truncated,
		"unconnected_folders": unconnected,
		"unreadable_files":    unreadable,
	})
}

func (ct *CoreToolset) handleRunPython(ctx context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	code := ArgString(args, "Code", "")
	if code == "" {
		return ErrorResult("Code is required")
	}

	agentHome := ""
	wsDir := ""
	var connected []string
	if ectx != nil {
		agentHome = ectx.AgentHome
		wsDir = ectx.WorkspaceDir
		if ectx.Folders != nil {
			connected = ectx.Folders.AllowedRoots(ectx.ConversationID)
		}
	}
	if agentHome == "" {
		agentHome = DefaultAgentHome()
	}
	if wsDir == "" {
		wsDir = DefaultWorkspaceDir()
	}

	sandbox := ct.Commands.Sandbox
	if sandbox == nil {
		sandbox = NewSandboxRunner()
	}

	useBwrap := sandbox.BwrapAvailable(ctx)
	var cmdArgs []string
	var roBinds []string

	// Prefer `uv run --offline --no-project python` when uv is in a standard path (or when not in bwrap),
	// falling back cleanly to `python3` which is always available inside /usr in bwrap.
	uvPath, uvErr := exec.LookPath("uv")
	pyPath, pyErr := exec.LookPath("python3")

	if uvErr == nil && (!useBwrap || strings.HasPrefix(uvPath, "/usr/")) {
		cmdArgs = []string{uvPath, "run", "--offline", "--no-project", "python", "-c", code}
	} else if pyErr == nil {
		cmdArgs = []string{pyPath, "-c", code}
	} else if uvErr == nil {
		// Bind uv's parent directory read-only into bwrap as last resort.
		roBinds = append(roBinds, filepath.Dir(uvPath))
		cmdArgs = []string{uvPath, "run", "--offline", "--no-project", "python", "-c", code}
	} else {
		return ErrorResult("neither uv nor python3 found in PATH")
	}

	runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	cmd, sandboxed, err := sandbox.PrepareCommand(runCtx, SandboxConfig{
		AgentHome:        agentHome,
		WorkspaceDir:     wsDir,
		ConnectedFolders: connected,
		ReadOnlyBinds:    roBinds,
		Cwd:              agentHome,
		AllowNetwork:     false,
		Env: []string{
			"PYTHONDONTWRITEBYTECODE=1",
			"UV_CACHE_DIR=" + filepath.Join(agentHome, ".cache", "uv"),
		},
	}, cmdArgs)
	if err != nil {
		return ErrorfResult("prepare run_python: %v", err)
	}

	// No stdin: input() must fail immediately rather than hanging.
	cmd.Stdin = nil
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			return ErrorfResult("run_python failed to execute: %v", runErr)
		}
	}

	return OKResult(map[string]any{
		"stdout":    stdout.String(),
		"stderr":    stderr.String(),
		"exit_code": exitCode,
		"sandboxed": sandboxed,
	})
}
