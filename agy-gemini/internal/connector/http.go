package connector

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agy-gemini/internal/mcp"
	"agy-gemini/internal/proto"
	"agy-gemini/internal/tools"
)

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/status", s.handleStatus)
	mux.HandleFunc("/api/v1/folders", s.handleListFolders)
	mux.HandleFunc("/api/v1/folders/mount", s.handleMountFolder)
	mux.HandleFunc("/api/v1/folders/attach", s.handleAttachFolder)
	mux.HandleFunc("/api/v1/folders/unmount", s.handleUnmountFolder)
	mux.HandleFunc("/api/v1/folders/settings", s.handleFolderSettings)
	mux.HandleFunc("/api/v1/turns/lifecycle", s.handleTurnLifecycle)
	mux.HandleFunc("/api/v1/tasks", s.handleTasksCollection)
	mux.HandleFunc("/api/v1/tasks/", s.handleTasksItem)
	mux.HandleFunc("/api/v1/schedules", s.handleSchedulesCollection)
	mux.HandleFunc("/api/v1/schedules/", s.handleSchedulesItem)
	mux.HandleFunc("/api/v1/mcp/servers", s.handleMCPServers)
	mux.HandleFunc("/api/v1/tools", s.handleListTools)
	mux.HandleFunc("/api/v1/approvals", s.handleApprovalsCollection)
	mux.HandleFunc("/api/v1/approvals/", s.handleApprovalsItem)
	mux.HandleFunc("/api/v1/events", s.handleEvents)

	return s.authMiddleware(mux)
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	expected := "Bearer " + s.token
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("Authorization")
		if len(got) != len(expected) || subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"ok":    false,
				"error": "unauthorized",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func decodeJSONBody(r *http.Request, dst any) error {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	return json.Unmarshal(body, dst)
}

// --- 2. Device & Status ---

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, s.Status())
}

// --- 3. Connected Folders ---

type folderDTO struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Name string `json:"name"`
}

func (s *Server) handleListFolders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	chat := r.URL.Query().Get("chat")
	global := s.folders.ListGlobal()
	sort.Slice(global, func(i, j int) bool { return global[i].Path < global[j].Path })

	mounted := make([]folderDTO, 0, len(global))
	mountedSet := make(map[string]bool, len(global))
	for _, f := range global {
		mounted = append(mounted, folderDTO{
			ID:   f.ID,
			Path: f.Path,
			Name: f.Name,
		})
		mountedSet[f.Path] = true
	}

	attached := make([]string, 0)
	if chat == "" {
		for _, f := range global {
			attached = append(attached, f.Path)
		}
	} else {
		seen := make(map[string]bool)
		s.folderMu.RLock()
		for p, on := range s.attachedByChat[chat] {
			if on && mountedSet[p] {
				seen[p] = true
			}
		}
		s.folderMu.RUnlock()
		for _, f := range s.folders.ListConversation(chat) {
			seen[f.Path] = true
		}
		attached = sortedStrings(seen)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"mounted":           mounted,
		"attached":          attached,
		"allowFolderSearch": s.folders.AllowFolderSearch(),
		"sandboxAvailable":  s.sandboxAvail,
	})
}

func (s *Server) handleMountFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var req struct {
		Chat string `json:"chat"`
		Path string `json:"path"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "status": "FAILED_UNKNOWN", "error": err.Error()})
		return
	}

	// Check whether already globally mounted before connecting.
	wasGlobal := false
	if resolved, err := tools.ResolveCanonical(tools.ExpandPath(req.Path, s.folders.UserHome(), "")); err == nil {
		for _, f := range s.folders.ListGlobal() {
			if f.Path == resolved {
				wasGlobal = true
				break
			}
		}
	}

	cf, err := s.folders.ConnectGlobal(req.Path)
	if err != nil {
		status := "FAILED_UNKNOWN"
		if isAccessDeniedErr(err) {
			status = "FAILED_ACCESS_DENIED"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     false,
			"status": status,
			"error":  err.Error(),
		})
		return
	}

	wasAttached := false
	if req.Chat != "" {
		s.folderMu.Lock()
		if s.attachedByChat[req.Chat] == nil {
			s.attachedByChat[req.Chat] = make(map[string]bool)
		}
		wasAttached = s.attachedByChat[req.Chat][cf.Path]
		s.attachedByChat[req.Chat][cf.Path] = true
		s.folderMu.Unlock()
	}

	status := "NEWLY_CONNECTED"
	if wasGlobal && (req.Chat == "" || wasAttached) {
		status = "ALREADY_CONNECTED"
	}

	s.sse.Publish("folders_changed", map[string]any{"chat": req.Chat})
	s.registerDeviceAsync()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"status": status,
		"error":  "",
	})
}

func (s *Server) handleAttachFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var req struct {
		Chat     string `json:"chat"`
		Path     string `json:"path"`
		Attached bool   `json:"attached"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "status": "FAILED_UNKNOWN", "error": err.Error()})
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "status": "FAILED_UNKNOWN", "error": "path is required"})
		return
	}

	if req.Attached {
		cf, err := s.folders.ConnectGlobal(req.Path)
		if err != nil {
			status := "FAILED_UNKNOWN"
			if isAccessDeniedErr(err) {
				status = "FAILED_ACCESS_DENIED"
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":     false,
				"status": status,
				"error":  err.Error(),
			})
			return
		}
		status := "NEWLY_CONNECTED"
		if req.Chat != "" {
			s.folderMu.Lock()
			if s.attachedByChat[req.Chat] == nil {
				s.attachedByChat[req.Chat] = make(map[string]bool)
			}
			if s.attachedByChat[req.Chat][cf.Path] {
				status = "ALREADY_CONNECTED"
			}
			s.attachedByChat[req.Chat][cf.Path] = true
			s.folderMu.Unlock()
		}
		s.sse.Publish("folders_changed", map[string]any{"chat": req.Chat})
		s.registerDeviceAsync()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"status": status,
		})
		return
	}

	// Detach path from req.Chat.
	canonical := filepath.Clean(req.Path)
	if resolved, err := tools.ResolveCanonical(tools.ExpandPath(req.Path, s.folders.UserHome(), "")); err == nil {
		canonical = resolved
	}
	wasAttached := false
	if req.Chat != "" {
		s.folderMu.Lock()
		if m := s.attachedByChat[req.Chat]; m != nil && m[canonical] {
			wasAttached = true
			delete(m, canonical)
		}
		s.folderMu.Unlock()
		for _, f := range s.folders.ListConversation(req.Chat) {
			if f.Path == canonical {
				wasAttached = true
				break
			}
		}
		_ = s.folders.DisconnectConversation(req.Chat, canonical)
	}
	status := "NOT_ATTACHED"
	if wasAttached {
		status = "DETACHED"
	}
	s.sse.Publish("folders_changed", map[string]any{"chat": req.Chat})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"status": status,
	})
}

func (s *Server) handleUnmountFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "status": "FAILED_UNKNOWN", "error": err.Error()})
		return
	}

	canonical := filepath.Clean(req.Path)
	if resolved, err := tools.ResolveCanonical(tools.ExpandPath(req.Path, s.folders.UserHome(), "")); err == nil {
		canonical = resolved
	}

	if err := s.folders.DisconnectGlobal(req.Path); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "status": "FAILED_UNKNOWN", "error": err.Error()})
		return
	}

	s.folderMu.Lock()
	chats := make([]string, 0, len(s.attachedByChat))
	for chat, m := range s.attachedByChat {
		delete(m, canonical)
		delete(m, req.Path)
		chats = append(chats, chat)
	}
	s.folderMu.Unlock()
	for _, chat := range chats {
		_ = s.folders.DisconnectConversation(chat, canonical)
	}

	s.sse.Publish("folders_changed", map[string]any{"chat": ""})
	s.registerDeviceAsync()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"status": "UNMOUNTED",
	})
}

func (s *Server) handleFolderSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var req struct {
		AllowFolderSearch bool `json:"allowFolderSearch"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "status": "FAILED_UNKNOWN", "error": err.Error()})
		return
	}
	if err := s.folders.SetAllowFolderSearch(req.AllowFolderSearch); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "status": "FAILED_UNKNOWN", "error": err.Error()})
		return
	}
	s.sse.Publish("folders_changed", map[string]any{"chat": ""})
	s.sse.Publish("status_changed", s.Status())
	s.registerDeviceAsync()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"status":            "OK",
		"allowFolderSearch": s.folders.AllowFolderSearch(),
	})
}

// --- 4. Turn Lifecycle ---

func (s *Server) handleTurnLifecycle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var req struct {
		ConversationID string `json:"conversationId"`
		Phase          string `json:"phase"`
		ClientTools    bool   `json:"clientTools"`
		DeviceID       string `json:"deviceId"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := s.HandleTurnLifecycle(req.ConversationID, req.Phase, req.ClientTools, req.DeviceID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- 5. Tasks ---

func (s *Server) handleTasksCollection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		status := r.URL.Query().Get("status")
		tasks := s.ListTasks(r.Context(), status)
		writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
	case http.MethodPost:
		var req struct {
			Prompt         string   `json:"prompt"`
			ConversationID string   `json:"conversationId"`
			FolderPaths    []string `json:"folderPaths"`
			EnableTools    *bool    `json:"enableTools"`
		}
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		enableTools := true
		if req.EnableTools != nil {
			enableTools = *req.EnableTools
		}
		task, err := s.CreateTask(req.Prompt, req.ConversationID, req.FolderPaths, enableTools)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": task})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
	}
}

func (s *Server) handleTasksItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/tasks/")
	if rest == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "task not found"})
		return
	}
	if strings.HasSuffix(rest, "/action") {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
			return
		}
		rawID := strings.TrimSuffix(rest, "/action")
		id, err := url.PathUnescape(rawID)
		if err != nil {
			id = rawID
		}
		var req struct {
			Action string `json:"action"`
		}
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		sum, found, err := s.ApplyTaskAction(r.Context(), id, req.Action)
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "task not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": sum})
		return
	}

	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	id, err := url.PathUnescape(rest)
	if err != nil {
		id = rest
	}
	det, found := s.GetTask(r.Context(), id)
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "task not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": det})
}

// --- 6. Schedules ---

func (s *Server) handleSchedulesCollection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"schedules": s.ListSchedules(r.Context())})
	case http.MethodPost:
		var req struct {
			Name        string   `json:"name"`
			Prompt      string   `json:"prompt"`
			Cron        string   `json:"cron"`
			Enabled     *bool    `json:"enabled"`
			FolderPaths []string `json:"folderPaths"`
		}
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		sc, err := s.CreateSchedule(r.Context(), req.Name, req.Prompt, req.Cron, enabled, req.FolderPaths)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "schedule": sc})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
	}
}

func (s *Server) handleSchedulesItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/schedules/")
	if rest == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "schedule not found"})
		return
	}
	if strings.HasSuffix(rest, "/execute") {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
			return
		}
		rawID := strings.TrimSuffix(rest, "/execute")
		id, err := url.PathUnescape(rawID)
		if err != nil {
			id = rawID
		}
		taskID, found, err := s.ExecuteSchedule(r.Context(), id)
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "schedule not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "taskId": taskID})
		return
	}

	if r.Method != http.MethodDelete {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	id, err := url.PathUnescape(rest)
	if err != nil {
		id = rest
	}
	s.DeleteSchedule(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- 7. MCP Servers & Tools ---

type mcpServerDTO struct {
	Name      string            `json:"name"`
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env"`
	Enabled   bool              `json:"enabled"`
	Status    string            `json:"status"`
	ToolCount int               `json:"toolCount"`
	Error     string            `json:"error"`
}

func (s *Server) handleMCPServers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.mcpMetaMu.RLock()
		names := make([]string, 0, len(s.mcpMeta))
		for k := range s.mcpMeta {
			if k == "_config_error" {
				continue
			}
			names = append(names, k)
		}
		sort.Strings(names)
		metas := make([]mcpServerConfigMeta, 0, len(names))
		for _, n := range names {
			metas = append(metas, s.mcpMeta[n])
		}
		s.mcpMetaMu.RUnlock()

		servers := make([]mcpServerDTO, 0, len(metas))
		for _, m := range metas {
			args := m.Args
			if args == nil {
				args = []string{}
			}
			env := m.Env
			if env == nil {
				env = map[string]string{}
			}
			cmd := m.Command
			if cmd == "" && m.URL != "" {
				cmd = m.URL
			}
			dto := mcpServerDTO{
				Name:    m.Name,
				Command: cmd,
				Args:    args,
				Env:     env,
				Enabled: m.Enabled,
				Status:  "configured",
				Error:   m.Error,
			}
			if !m.Enabled {
				dto.Status = "disabled"
			} else if m.Bundled {
				if srv, ok := s.mcpReg.Server(m.Name); ok {
					if list, err := srv.ListTools(r.Context()); err == nil {
						dto.ToolCount = len(list)
						dto.Status = "connected"
					} else {
						dto.Status = "error"
						dto.Error = err.Error()
					}
				}
			} else if _, ok := s.mcpReg.Server(m.Name); ok {
				dto.Status = "connected"
			}
			servers = append(servers, dto)
		}
		writeJSON(w, http.StatusOK, map[string]any{"servers": servers})

	case http.MethodPost:
		var req struct {
			Name    string            `json:"name"`
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
			URL     string            `json:"url"`
			Enabled *bool             `json:"enabled"`
		}
		if err := decodeJSONBody(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "name is required"})
			return
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		if req.Args == nil {
			req.Args = []string{}
		}
		if req.Env == nil {
			req.Env = map[string]string{}
		}

		// Register in runtime MCP registry when enabled.
		status := "disabled"
		if enabled {
			if strings.TrimSpace(req.URL) != "" {
				client, err := mcp.NewHTTPMCPClient(mcp.HTTPServerConfig{
					Name: name,
					URL:  strings.TrimSpace(req.URL),
				})
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
					return
				}
				s.mcpReg.RegisterServer(client, false)
				status = "connected"
			} else if strings.TrimSpace(req.Command) != "" {
				client := mcp.NewStdioMCPClient(mcp.StdioServerConfig{
					Name:    name,
					Command: strings.TrimSpace(req.Command),
					Args:    req.Args,
					Env:     req.Env,
				})
				s.mcpReg.RegisterServer(client, false)
				status = "connected"
			} else {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "command or url is required"})
				return
			}
		}

		meta := mcpServerConfigMeta{
			Name:    name,
			Command: strings.TrimSpace(req.Command),
			Args:    req.Args,
			Env:     req.Env,
			URL:     strings.TrimSpace(req.URL),
			Enabled: enabled,
			Bundled: false,
		}
		s.mcpMetaMu.Lock()
		s.mcpMeta[name] = meta
		s.mcpMetaMu.Unlock()

		_ = s.persistMCPConfigEntry(meta)

		if s.rpcClient != nil && meta.URL != "" {
			callCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			_, _ = s.rpcClient.CreateCustomMcpServer(callCtx, &proto.CreateCustomMcpServerRequest{
				CustomMcpServer: &proto.ClientCustomMcpServer{
					DisplayName: meta.Name,
					URL:         meta.URL,
				},
			})
			cancel()
		}

		cmd := meta.Command
		if cmd == "" {
			cmd = meta.URL
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true,
			"server": mcpServerDTO{
				Name:      meta.Name,
				Command:   cmd,
				Args:      meta.Args,
				Env:       meta.Env,
				Enabled:   meta.Enabled,
				Status:    status,
				ToolCount: 0,
				Error:     "",
			},
		})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
	}
}

type toolDTO struct {
	Name             string `json:"name"`
	Group            string `json:"group"`
	Description      string `json:"description"`
	Destructive      bool   `json:"destructive"`
	RequiresApproval bool   `json:"requiresApproval"`
	Enabled          bool   `json:"enabled"`
	Source           string `json:"source"`
}

func (s *Server) handleListTools(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	specs := s.registry.Declarations()
	out := make([]toolDTO, 0, len(specs))
	for _, spec := range specs {
		source := "first_party"
		if spec.Name == "list_mcp" || spec.Name == "execute_mcp" {
			source = "mcp"
		}
		reqApproval := spec.Destructive ||
			spec.Name == "connect_folders" ||
			spec.Name == "run_command" ||
			spec.Name == "browser_evaluate_script"
		out = append(out, toolDTO{
			Name:             spec.Name,
			Group:            spec.Group,
			Description:      spec.Description,
			Destructive:      spec.Destructive,
			RequiresApproval: reqApproval,
			Enabled:          true,
			Source:           source,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tools": out})
}

// --- 8. Tool Approvals ---

func (s *Server) handleApprovalsCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approvals": s.approvals.List()})
}

func (s *Server) handleApprovalsItem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	rawID := strings.TrimPrefix(r.URL.Path, "/api/v1/approvals/")
	id, err := url.PathUnescape(rawID)
	if err != nil {
		id = rawID
	}
	if id == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "approval not found"})
		return
	}
	var req struct {
		Approved bool `json:"approved"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if _, ok := s.approvals.Resolve(id, req.Approved); !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "approval not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"id":       id,
		"approved": req.Approved,
	})
}

// --- 9. Server-Sent Events ---

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	s.sse.ServeHTTP(w, r, func() any { return s.Status() })
}
