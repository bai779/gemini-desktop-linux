package connector

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"agy-gemini/internal/proto"
	"agy-gemini/internal/rpc"
	"agy-gemini/internal/tools"
)

// --- Contract JSON types for Tasks & Schedules ---

type TaskSummary struct {
	ID               string   `json:"id"`
	ConversationID   string   `json:"conversationId"`
	Title            string   `json:"title"`
	Prompt           string   `json:"prompt"`
	Status           string   `json:"status"`
	FolderPaths      []string `json:"folderPaths"`
	EnableTools      bool     `json:"enableTools"`
	CreatedAt        string   `json:"createdAt"`
	UpdatedAt        string   `json:"updatedAt"`
	PendingApprovals int      `json:"pendingApprovals"`
}

type TaskMessage struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	Text      string `json:"text"`
	Timestamp string `json:"timestamp"`
}

type ImageAttachment struct {
	MimeType   string `json:"mimeType"`
	DataBase64 string `json:"dataBase64"`
}

type ToolEventResult struct {
	OK     bool              `json:"ok"`
	Stdout string            `json:"stdout"`
	Stderr string            `json:"stderr"`
	Text   string            `json:"text"`
	Error  string            `json:"error,omitempty"`
	Images []ImageAttachment `json:"images"`
}

type TaskEvent struct {
	ID         string           `json:"id"`
	Kind       string           `json:"kind"`
	ToolCallID string           `json:"toolCallId"`
	ToolName   string           `json:"toolName"`
	Args       map[string]any   `json:"args"`
	Status     string           `json:"status"`
	Result     *ToolEventResult `json:"result,omitempty"`
	Timestamp  string           `json:"timestamp"`
}

type TaskDetail struct {
	TaskSummary
	Messages []TaskMessage `json:"messages"`
	Events   []TaskEvent   `json:"events"`
}

type taskRecord struct {
	summary  TaskSummary
	messages []TaskMessage
	events   []TaskEvent
}

func (r *taskRecord) cloneSummary(pendingApprovals int) TaskSummary {
	cp := r.summary
	cp.PendingApprovals = pendingApprovals
	if len(cp.FolderPaths) == 0 {
		cp.FolderPaths = []string{}
	} else {
		cp.FolderPaths = append([]string(nil), cp.FolderPaths...)
	}
	return cp
}

func (r *taskRecord) cloneDetail(pendingApprovals int) TaskDetail {
	msgs := make([]TaskMessage, len(r.messages))
	copy(msgs, r.messages)
	evs := make([]TaskEvent, len(r.events))
	for i, ev := range r.events {
		evCopy := ev
		if ev.Result != nil {
			resCopy := *ev.Result
			if len(resCopy.Images) == 0 {
				resCopy.Images = []ImageAttachment{}
			} else {
				resCopy.Images = append([]ImageAttachment(nil), resCopy.Images...)
			}
			evCopy.Result = &resCopy
		}
		evs[i] = evCopy
	}
	return TaskDetail{
		TaskSummary: r.cloneSummary(pendingApprovals),
		Messages:    msgs,
		Events:      evs,
	}
}

type ScheduleItem struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Prompt      string   `json:"prompt"`
	Cron        string   `json:"cron"`
	Enabled     bool     `json:"enabled"`
	FolderPaths []string `json:"folderPaths"`
	LastRunAt   string   `json:"lastRunAt"`
	NextRunAt   string   `json:"nextRunAt"`
}

func (sc *ScheduleItem) clone() ScheduleItem {
	cp := *sc
	if len(cp.FolderPaths) == 0 {
		cp.FolderPaths = []string{}
	} else {
		cp.FolderPaths = append([]string(nil), cp.FolderPaths...)
	}
	return cp
}

// --- Remote Tool Execution Sessions (ExecuteRemoteTools) ---

type remoteToolSession struct {
	convID      string
	deviceID    string
	cancel      context.CancelFunc
	stream      *rpc.Stream[*proto.ExecuteRemoteToolsRequest, *proto.ExecuteRemoteToolsResponse]
	connectedCh chan struct{}
	errCh       chan error
	doneCh      chan struct{}
	closeOnce   sync.Once
}

func (rs *remoteToolSession) close() {
	rs.closeOnce.Do(func() {
		_ = rs.stream.CloseSend()
		rs.cancel()
		_ = rs.stream.Close()
	})
}

// HandleTurnLifecycle handles POST /api/v1/turns/lifecycle.
func (s *Server) HandleTurnLifecycle(convID, phase string, clientTools bool, deviceID string) error {
	convID = strings.TrimSpace(convID)
	phase = strings.ToLower(strings.TrimSpace(phase))
	if deviceID == "" {
		deviceID = s.deviceID
	}

	switch phase {
	case "start":
		if !clientTools || convID == "" || s.rpcClient == nil {
			return nil
		}
		return s.ensureRemoteToolSession(convID, deviceID)
	case "complete", "end", "stop":
		if convID != "" {
			s.completeRemoteToolSession(convID)
		}
		return nil
	default:
		return nil
	}
}

func (s *Server) ensureRemoteToolSession(convID, deviceID string) error {
	s.rtMu.Lock()
	if existing, ok := s.remoteSessions[convID]; ok {
		select {
		case <-existing.doneCh:
			delete(s.remoteSessions, convID)
		default:
			s.rtMu.Unlock()
			return nil
		}
	}

	sessCtx, cancel := context.WithCancel(s.ctx)
	stream, err := s.rpcClient.ExecuteRemoteTools(sessCtx)
	if err != nil {
		cancel()
		s.rtMu.Unlock()
		return err
	}

	rs := &remoteToolSession{
		convID:      convID,
		deviceID:    deviceID,
		cancel:      cancel,
		stream:      stream,
		connectedCh: make(chan struct{}),
		errCh:       make(chan error, 1),
		doneCh:      make(chan struct{}),
	}
	s.remoteSessions[convID] = rs
	s.rtMu.Unlock()

	if err := stream.Send(&proto.ExecuteRemoteToolsRequest{
		Connect: &proto.RemoteToolConnectRequest{
			SessionRoutingKey: convID,
			DeviceID:          deviceID,
		},
		Metadata: &proto.RequestMetadata{
			LanguageCode: "en",
			LoggingMetadata: &proto.LoggingMetadata{
				DeviceID: deviceID,
			},
		},
	}); err != nil {
		rs.close()
		s.removeRemoteSession(convID, rs)
		return err
	}

	s.wg.Add(1)
	go s.runRemoteToolSession(rs)

	// Wait briefly for ConnectAck so local/loopback streams are immediately ready for tool dispatch.
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-rs.connectedCh:
		return nil
	case err := <-rs.errCh:
		return err
	case <-timer.C:
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

func (s *Server) runRemoteToolSession(rs *remoteToolSession) {
	defer s.wg.Done()
	defer close(rs.doneCh)
	defer rs.close()
	defer s.removeRemoteSession(rs.convID, rs)

	var ackOnce sync.Once
	markConnected := func() {
		ackOnce.Do(func() { close(rs.connectedCh) })
	}

	for {
		msg, err := rs.stream.Recv()
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
				select {
				case rs.errCh <- err:
				default:
				}
			}
			markConnected()
			return
		}
		if msg.ConnectAck != nil {
			markConnected()
		}
		if msg.ToolCall != nil {
			markConnected()
			convID := msg.ConversationID
			if convID == "" {
				convID = rs.convID
			}
			taskID := s.findTaskIDByConv(convID)
			for _, fc := range msg.ToolCall.FunctionCalls {
				if fc == nil {
					continue
				}
				args := map[string]any{}
				if fc.Args != nil {
					if m := fc.Args.AsMap(); m != nil {
						args = m
					}
				}
				res := s.executeToolCall(s.ctx, taskID, convID, fc.ID, fc.Name, args)
				if res.IsError {
					_ = rs.stream.Send(&proto.ExecuteRemoteToolsRequest{
						ToolFailure: &proto.RemoteToolFailure{
							CallID:       fc.ID,
							ErrorMessage: res.Error,
							ErrorCode:    int32(rpc.CodeFailedPrecondition),
						},
					})
				} else {
					st, stErr := toProtoStruct(res.Output)
					if stErr != nil {
						st, _ = proto.StructFromMap(map[string]any{"ok": true})
					}
					atts := imagesToProtoAttachments(res.Images)
					_ = rs.stream.Send(&proto.ExecuteRemoteToolsRequest{
						ToolResult: &proto.ClientFunctionCallResult{
							FunctionResponses: []*proto.FunctionResponse{
								{
									Name:        fc.Name,
									ID:          fc.ID,
									Response:    st,
									Attachments: atts,
								},
							},
						},
					})
				}
			}
		}
		if msg.SessionComplete != nil {
			markConnected()
			_ = rs.stream.CloseSend()
			return
		}
	}
}

func (s *Server) removeRemoteSession(convID string, rs *remoteToolSession) {
	s.rtMu.Lock()
	if cur, ok := s.remoteSessions[convID]; ok && cur == rs {
		delete(s.remoteSessions, convID)
	}
	s.rtMu.Unlock()
}

func (s *Server) completeRemoteToolSession(convID string) {
	s.rtMu.Lock()
	rs, ok := s.remoteSessions[convID]
	if ok {
		delete(s.remoteSessions, convID)
	}
	s.rtMu.Unlock()
	if ok && rs != nil {
		rs.close()
	}
}

func (s *Server) closeAllRemoteSessions() {
	s.rtMu.Lock()
	list := make([]*remoteToolSession, 0, len(s.remoteSessions))
	for k, rs := range s.remoteSessions {
		delete(s.remoteSessions, k)
		list = append(list, rs)
	}
	s.rtMu.Unlock()
	for _, rs := range list {
		rs.close()
	}
}

// --- Unified Tool Execution & SSE Event Emission ---

func (s *Server) executeToolCall(
	ctx context.Context,
	taskID, convID, toolCallID, toolName string,
	args map[string]any,
) tools.ToolResult {
	if args == nil {
		args = map[string]any{}
	}
	if toolCallID == "" {
		toolCallID = fmt.Sprintf("tc-%d", s.eventSeq.Add(1))
	}
	now := time.Now().UTC().Format(time.RFC3339)
	evID := fmt.Sprintf("ev-%d", s.eventSeq.Add(1))

	s.appendTaskEvent(taskID, TaskEvent{
		ID:         evID,
		Kind:       "tool_call",
		ToolCallID: toolCallID,
		ToolName:   toolName,
		Args:       args,
		Status:     "running",
		Timestamp:  now,
	})

	s.sse.Publish("tool_call", map[string]any{
		"taskId":         taskID,
		"conversationId": convID,
		"toolCallId":     toolCallID,
		"toolName":       toolName,
		"args":           args,
		"timestamp":      now,
	})

	specDestructive := false
	cleanName := strings.TrimPrefix(toolName, "client:")
	for _, decl := range s.registry.Declarations() {
		if decl.Name == cleanName {
			specDestructive = decl.Destructive
			break
		}
	}

	ectx := &tools.ExecContext{
		ConversationID: convID,
		AgentHome:      s.agentHome,
		WorkspaceDir:   s.workspaceDir,
		Folders:        s.folders,
		TokenProvider:  s.cfg.TokenProvider,
		Approve: func(appCtx context.Context, req tools.ApprovalRequest) (bool, error) {
			reason := req.Summary
			if reason == "" {
				reason = fmt.Sprintf("Approve execution of %s", req.ToolName)
			}
			intent := req.Intent
			if intent == "" {
				intent = tools.ArgString(args, "intent", "")
			}
			appArgs := args
			if len(req.Details) > 0 {
				merged := make(map[string]any, len(args)+len(req.Details))
				for k, v := range args {
					merged[k] = v
				}
				for k, v := range req.Details {
					if _, exists := merged[k]; !exists {
						merged[k] = v
					}
				}
				appArgs = merged
			}
			return s.approvals.Request(appCtx, ApprovalItem{
				TaskID:          taskID,
				ConversationID:  convID,
				ToolCallID:      toolCallID,
				ToolName:        toolName,
				Intent:          intent,
				Reason:          reason,
				Args:            appArgs,
				Destructive:     specDestructive || req.Kind == "destructive" || req.Kind == "browser_script",
				RequiresNetwork: req.Kind == "network" || tools.ArgBool(args, "RequiresNetworkAccess", false),
			})
		},
	}

	res := s.registry.Execute(ctx, ectx, toolName, args)

	if cleanName == "connect_folders" && !res.IsError {
		s.syncConnectedFoldersAfterTool(convID)
	}

	evRes := formatToolEventResult(res)
	doneStatus := "done"
	if !evRes.OK {
		doneStatus = "error"
	}
	doneTime := time.Now().UTC().Format(time.RFC3339)

	s.updateTaskEvent(taskID, evID, doneStatus, &evRes)

	s.sse.Publish("tool_result", map[string]any{
		"taskId":         taskID,
		"conversationId": convID,
		"toolCallId":     toolCallID,
		"toolName":       toolName,
		"ok":             evRes.OK,
		"stdout":         evRes.Stdout,
		"stderr":         evRes.Stderr,
		"text":           evRes.Text,
		"error":          evRes.Error,
		"images":         evRes.Images,
		"timestamp":      doneTime,
	})

	return res
}

func (s *Server) syncConnectedFoldersAfterTool(convID string) {
	if convID != "" {
		s.folderMu.Lock()
		if s.attachedByChat[convID] == nil {
			s.attachedByChat[convID] = make(map[string]bool)
		}
		for _, f := range s.folders.ListConversation(convID) {
			s.attachedByChat[convID][f.Path] = true
		}
		s.folderMu.Unlock()
	}
	s.sse.Publish("folders_changed", map[string]any{"chat": convID})
	s.registerDeviceAsync()
}

func formatToolEventResult(res tools.ToolResult) ToolEventResult {
	images := make([]ImageAttachment, 0, len(res.Images))
	for _, img := range res.Images {
		images = append(images, ImageAttachment{
			MimeType:   img.MimeType,
			DataBase64: base64.StdEncoding.EncodeToString(img.Data),
		})
	}
	stdout := ""
	stderr := ""
	text := ""
	if res.Output != nil {
		if v, ok := res.Output["stdout"].(string); ok {
			stdout = v
		}
		if v, ok := res.Output["stderr"].(string); ok {
			stderr = v
		}
		if v, ok := res.Output["text"].(string); ok {
			text = v
		} else if v, ok := res.Output["content"].(string); ok {
			text = v
		} else if b, err := json.Marshal(res.Output); err == nil {
			text = string(b)
		}
	}
	return ToolEventResult{
		OK:     !res.IsError,
		Stdout: stdout,
		Stderr: stderr,
		Text:   text,
		Error:  res.Error,
		Images: images,
	}
}

func imagesToProtoAttachments(images []tools.ImageBlob) []*proto.UserQueryAttachment {
	if len(images) == 0 {
		return nil
	}
	out := make([]*proto.UserQueryAttachment, 0, len(images))
	for _, img := range images {
		out = append(out, &proto.UserQueryAttachment{
			Name: img.Name,
			FileRawContents: &proto.FileRawContents{
				FileBytes: img.Data,
				MimeType:  img.MimeType,
			},
		})
	}
	return out
}

// --- Tasks & ProcessQuery Orchestration ---

func mapVegaStatus(code int32) string {
	switch code {
	case 1:
		return "ready"
	case 2:
		return "completed"
	case 3:
		return "paused"
	case 4:
		return "archived"
	case 5:
		return "failed"
	default:
		return "ready"
	}
}

func (s *Server) syncTasksFromCloud(ctx context.Context) {
	if s.rpcClient == nil {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resp, err := s.rpcClient.ListVegaTasks(callCtx, &proto.ListVegaTasksRequest{})
	if err != nil || resp == nil {
		return
	}

	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	for _, vt := range resp.Tasks {
		if vt == nil || vt.TaskID == "" || s.deletedTasks[vt.TaskID] {
			continue
		}
		// Skip if we already track this conversation locally under a local task ID.
		if vt.ConversationID != "" {
			if existingID, ok := s.taskByConv[vt.ConversationID]; ok && existingID != vt.TaskID {
				continue
			}
		}
		if rec, exists := s.tasks[vt.TaskID]; exists {
			if vt.Title != "" && rec.summary.Title == "" {
				rec.summary.Title = vt.Title
			}
			continue
		}
		created := time.Now().UTC().Format(time.RFC3339)
		if vt.CreatedAt != nil && !vt.CreatedAt.AsTime().IsZero() {
			created = vt.CreatedAt.AsTime().Format(time.RFC3339)
		}
		updated := created
		if vt.UpdatedAt != nil && !vt.UpdatedAt.AsTime().IsZero() {
			updated = vt.UpdatedAt.AsTime().Format(time.RFC3339)
		}
		rec := &taskRecord{
			summary: TaskSummary{
				ID:             vt.TaskID,
				ConversationID: vt.ConversationID,
				Title:          vt.Title,
				Prompt:         vt.Description,
				Status:         mapVegaStatus(vt.Status),
				FolderPaths:    []string{},
				EnableTools:    true,
				CreatedAt:      created,
				UpdatedAt:      updated,
			},
			messages: []TaskMessage{},
			events:   []TaskEvent{},
		}
		if vt.Description != "" {
			rec.messages = append(rec.messages, TaskMessage{
				ID:        fmt.Sprintf("m-%d", s.msgSeq.Add(1)),
				Role:      "user",
				Text:      vt.Description,
				Timestamp: created,
			})
		}
		s.tasks[vt.TaskID] = rec
		if vt.ConversationID != "" {
			s.taskByConv[vt.ConversationID] = vt.TaskID
		}
	}
}

func (s *Server) ListTasks(ctx context.Context, statusFilter string) []TaskSummary {
	s.syncTasksFromCloud(ctx)
	statusFilter = strings.ToLower(strings.TrimSpace(statusFilter))

	s.taskMu.RLock()
	out := make([]TaskSummary, 0, len(s.tasks))
	for _, rec := range s.tasks {
		if s.deletedTasks[rec.summary.ID] {
			continue
		}
		pending := s.approvals.PendingCountForTask(rec.summary.ID)
		sum := rec.cloneSummary(pending)
		if pending > 0 && sum.Status == "in_progress" {
			sum.Status = "needs_attention"
		}
		if statusFilter != "" && statusFilter != "all" && sum.Status != statusFilter {
			continue
		}
		out = append(out, sum)
	}
	s.taskMu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (s *Server) GetTask(ctx context.Context, id string) (TaskDetail, bool) {
	s.syncTasksFromCloud(ctx)
	s.taskMu.RLock()
	rec, ok := s.tasks[id]
	deleted := s.deletedTasks[id]
	if !ok || deleted {
		s.taskMu.RUnlock()
		return TaskDetail{}, false
	}
	pending := s.approvals.PendingCountForTask(id)
	det := rec.cloneDetail(pending)
	s.taskMu.RUnlock()
	if pending > 0 && det.Status == "in_progress" {
		det.Status = "needs_attention"
	}
	return det, true
}

func (s *Server) findTaskIDByConv(convID string) string {
	if convID == "" {
		return ""
	}
	s.taskMu.RLock()
	defer s.taskMu.RUnlock()
	return s.taskByConv[convID]
}

func (s *Server) onTaskPendingApprovalsChanged(taskID string) {
	s.taskMu.RLock()
	rec, ok := s.tasks[taskID]
	if !ok {
		s.taskMu.RUnlock()
		return
	}
	pending := s.approvals.PendingCountForTask(taskID)
	sum := rec.cloneSummary(pending)
	s.taskMu.RUnlock()
	if pending > 0 && sum.Status == "in_progress" {
		sum.Status = "needs_attention"
	}
	s.sse.Publish("task_update", map[string]any{"task": sum})
}

func (s *Server) appendTaskEvent(taskID string, ev TaskEvent) {
	if taskID == "" {
		return
	}
	s.taskMu.Lock()
	if rec, ok := s.tasks[taskID]; ok {
		rec.events = append(rec.events, ev)
		rec.summary.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	s.taskMu.Unlock()
}

func (s *Server) updateTaskEvent(taskID, evID, status string, res *ToolEventResult) {
	if taskID == "" {
		return
	}
	s.taskMu.Lock()
	if rec, ok := s.tasks[taskID]; ok {
		for i := range rec.events {
			if rec.events[i].ID == evID {
				rec.events[i].Status = status
				rec.events[i].Result = res
				break
			}
		}
		rec.summary.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	s.taskMu.Unlock()
}

// CreateTask creates a new task (or continues an existing conversation) and launches ProcessQuery.
func (s *Server) CreateTask(prompt, convID string, folderPaths []string, enableTools bool) (TaskDetail, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return TaskDetail{}, errors.New("prompt is required")
	}
	convID = strings.TrimSpace(convID)
	now := time.Now().UTC().Format(time.RFC3339)

	// Normalize & attach any requested folders.
	cleanFolders := make([]string, 0, len(folderPaths))
	for _, fp := range folderPaths {
		fp = strings.TrimSpace(fp)
		if fp == "" {
			continue
		}
		if cf, err := s.folders.ConnectGlobal(fp); err == nil {
			cleanFolders = append(cleanFolders, cf.Path)
			if convID != "" {
				s.folderMu.Lock()
				if s.attachedByChat[convID] == nil {
					s.attachedByChat[convID] = make(map[string]bool)
				}
				s.attachedByChat[convID][cf.Path] = true
				s.folderMu.Unlock()
			}
		} else {
			cleanFolders = append(cleanFolders, fp)
		}
	}

	s.taskMu.Lock()
	var rec *taskRecord
	if convID != "" {
		if existingID, ok := s.taskByConv[convID]; ok {
			rec = s.tasks[existingID]
		}
	}
	if rec == nil {
		taskID := fmt.Sprintf("task_%02d", s.taskSeq.Add(1))
		if convID == "" {
			convID = fmt.Sprintf("c_%s", randomHex(8))
		}
		title := prompt
		if len(title) > 64 {
			title = title[:64]
		}
		rec = &taskRecord{
			summary: TaskSummary{
				ID:             taskID,
				ConversationID: convID,
				Title:          title,
				Prompt:         prompt,
				Status:         "in_progress",
				FolderPaths:    cleanFolders,
				EnableTools:    enableTools,
				CreatedAt:      now,
				UpdatedAt:      now,
			},
			messages: []TaskMessage{},
			events:   []TaskEvent{},
		}
		s.tasks[taskID] = rec
		s.taskByConv[convID] = taskID
		// Also attach cleanFolders to newly assigned convID.
		if len(cleanFolders) > 0 {
			s.folderMu.Lock()
			if s.attachedByChat[convID] == nil {
				s.attachedByChat[convID] = make(map[string]bool)
			}
			for _, fp := range cleanFolders {
				s.attachedByChat[convID][fp] = true
			}
			s.folderMu.Unlock()
		}
	} else {
		rec.summary.Prompt = prompt
		rec.summary.Status = "in_progress"
		rec.summary.EnableTools = enableTools
		rec.summary.UpdatedAt = now
		if len(cleanFolders) > 0 {
			rec.summary.FolderPaths = cleanFolders
		}
	}

	rec.messages = append(rec.messages, TaskMessage{
		ID:        fmt.Sprintf("m-%d", s.msgSeq.Add(1)),
		Role:      "user",
		Text:      prompt,
		Timestamp: now,
	})
	taskID := rec.summary.ID
	effectiveConvID := rec.summary.ConversationID
	det := rec.cloneDetail(s.approvals.PendingCountForTask(taskID))
	sum := det.TaskSummary

	// Cancel any previous in-flight run for this task.
	if prevCancel, ok := s.taskCancels[taskID]; ok {
		prevCancel()
	}
	taskCtx, taskCancel := context.WithCancel(s.ctx)
	s.taskCancels[taskID] = taskCancel
	s.taskMu.Unlock()

	s.sse.Publish("task_update", map[string]any{"task": sum})

	s.wg.Add(1)
	go s.runProcessQuery(taskCtx, taskCancel, taskID, effectiveConvID, prompt, enableTools)

	return det, nil
}

func (s *Server) runProcessQuery(
	taskCtx context.Context,
	taskCancel context.CancelFunc,
	taskID, convID, prompt string,
	enableTools bool,
) {
	defer s.wg.Done()
	defer func() {
		taskCancel()
		s.taskMu.Lock()
		delete(s.taskCancels, taskID)
		s.taskMu.Unlock()
	}()

	if s.rpcClient == nil {
		s.finishTask(taskID, convID, "", "failed", errors.New("rpc client not configured"))
		return
	}

	stream, err := s.rpcClient.ProcessQuery(taskCtx)
	if err != nil {
		s.finishTask(taskID, convID, "", "failed", err)
		return
	}
	defer stream.Close()

	// 1. Send Initial (ext 1000)
	if err := stream.Send(&proto.ProcessQueryRequest{
		TurnSequenceNumber: 1,
		Initial: &proto.ProcessQueryInitialRequest{
			Metadata: &proto.RequestMetadata{
				LanguageCode: "en",
				LoggingMetadata: &proto.LoggingMetadata{
					DeviceID: s.deviceID,
				},
			},
			ContinuationIdentifiers: &proto.ContinuationIdentifiers{
				ConversationID: convID,
			},
			EnableLongRunningAgency: true,
		},
	}); err != nil {
		s.finishTask(taskID, convID, "", "failed", err)
		return
	}

	dctx := s.buildDesktopDeviceContext(taskCtx, convID)

	// 2. Send ClientToolsUpdate (ext 1013) when tools enabled
	if enableTools {
		if err := stream.Send(&proto.ProcessQueryRequest{
			TurnSequenceNumber: 1,
			ClientToolsUpdate: &proto.ClientToolsUpdateRequest{
				ID: fmt.Sprintf("ct-%d", s.eventSeq.Add(1)),
				ClientTools: &proto.ClientTools{
					ToolDeclarations:     s.buildToolDeclarations(),
					DesktopDeviceContext: dctx,
				},
				EndOfData: true,
			},
		}); err != nil {
			s.finishTask(taskID, convID, "", "failed", err)
			return
		}
	}

	// 3. Send PrefetchInput (ext 1007) with Commit=true
	if err := stream.Send(&proto.ProcessQueryRequest{
		TurnSequenceNumber: 1,
		PrefetchInput: &proto.PrefetchInputRequest{
			Prompt:        prompt,
			DeviceContext: dctx,
			Commit:        true,
		},
	}); err != nil {
		s.finishTask(taskID, convID, "", "failed", err)
		return
	}

	msgID := fmt.Sprintf("m-%d", s.msgSeq.Add(1))
	var accumulated string
	var msgCreated bool

	for {
		resp, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if errors.Is(err, context.Canceled) {
				return
			}
			s.finishTask(taskID, convID, msgID, "failed", err)
			return
		}

		if resp.ContinuationIdentifiers != nil {
			if cid := resp.ContinuationIdentifiers.EffectiveConversationID(); cid != "" && cid != convID {
				convID = cid
				s.taskMu.Lock()
				if rec, ok := s.tasks[taskID]; ok {
					rec.summary.ConversationID = cid
					s.taskByConv[cid] = taskID
				}
				s.taskMu.Unlock()
			}
		}

		// Handle inline RobinOpRequestStream (ext 1008) -> execute locally -> send ext 1011
		if resp.Execution != nil && resp.Execution.RobinOpRequest != nil {
			s.handleInlineRobinOp(taskCtx, stream, taskID, convID, resp.TurnSequenceNumber, resp.Execution.RobinOpRequest)
		}

		// Handle streamed assistant response (ext 1003)
		if resp.ClientGenerate != nil && resp.ClientGenerate.Response != nil {
			gen := resp.ClientGenerate.Response
			if gen.TitleUpdate != nil && gen.TitleUpdate.NewTitle != "" {
				s.taskMu.Lock()
				if rec, ok := s.tasks[taskID]; ok {
					rec.summary.Title = gen.TitleUpdate.NewTitle
				}
				s.taskMu.Unlock()
			}
			for _, mr := range gen.ModelResponses {
				if mr == nil {
					continue
				}
				txt := ""
				if mr.TextResponse != nil && mr.TextResponse.Text != "" {
					txt = mr.TextResponse.Text
				} else if mr.ShareableTextResponse != "" {
					txt = mr.ShareableTextResponse
				}
				if txt == "" {
					continue
				}
				delta := txt
				if strings.HasPrefix(txt, accumulated) {
					delta = txt[len(accumulated):]
					accumulated = txt
				} else {
					accumulated += txt
				}
				now := time.Now().UTC().Format(time.RFC3339)
				s.taskMu.Lock()
				if rec, ok := s.tasks[taskID]; ok {
					if !msgCreated {
						rec.messages = append(rec.messages, TaskMessage{
							ID:        msgID,
							Role:      "assistant",
							Text:      accumulated,
							Timestamp: now,
						})
						msgCreated = true
					} else {
						for i := len(rec.messages) - 1; i >= 0; i-- {
							if rec.messages[i].ID == msgID {
								rec.messages[i].Text = accumulated
								rec.messages[i].Timestamp = now
								break
							}
						}
					}
					rec.summary.UpdatedAt = now
				}
				s.taskMu.Unlock()

				if delta != "" {
					s.sse.Publish("turn_chunk", map[string]any{
						"taskId":         taskID,
						"conversationId": convID,
						"messageId":      msgID,
						"delta":          delta,
						"done":           false,
					})
				}
			}
		}

		if resp.HalfClose != nil {
			_ = stream.CloseSend()
		}
	}

	s.finishTask(taskID, convID, msgID, "completed", nil)
}

func (s *Server) handleInlineRobinOp(
	ctx context.Context,
	stream *rpc.Stream[*proto.ProcessQueryRequest, *proto.ProcessQueryResponse],
	taskID, convID string,
	turnSeq int32,
	opReq *proto.RobinOpRequest,
) {
	if opReq == nil || opReq.RobinOp == nil {
		return
	}
	var fcArgs proto.ClientFunctionCallArgs
	if err := proto.Unmarshal(opReq.RobinOp.MutatingOpPayload, &fcArgs); err != nil {
		_ = stream.Send(&proto.ProcessQueryRequest{
			TurnSequenceNumber: turnSeq,
			ExecutionResult: &proto.RobinOpResultStream{
				RobinOpResult: &proto.RobinOpResult{
					ID: opReq.ID,
					Failure: &proto.RobinOpResultFailure{
						ExecutionFailureArgs: &proto.RobinOpExecutionFailureArgs{
							FailureDetails: &proto.RobinOpExecutionFailureDetails{
								ErrorMessage: err.Error(),
							},
						},
					},
				},
			},
		})
		return
	}

	execResps := make([]*proto.ExecutionFunctionResponse, 0, len(fcArgs.FunctionCalls))
	var firstErr string
	for _, fc := range fcArgs.FunctionCalls {
		if fc == nil {
			continue
		}
		args := map[string]any{}
		if fc.Args != nil {
			if m := fc.Args.AsMap(); m != nil {
				args = m
			}
		}
		res := s.executeToolCall(ctx, taskID, convID, fc.ID, fc.Name, args)
		if res.IsError {
			if firstErr == "" {
				firstErr = res.Error
			}
			rs, _ := toRobinStruct(map[string]any{"error": res.Error, "ok": false})
			execResps = append(execResps, &proto.ExecutionFunctionResponse{
				Name:     fc.Name,
				ID:       fc.ID,
				Response: rs,
			})
		} else {
			rs, err := toRobinStruct(res.Output)
			if err != nil {
				rs, _ = proto.RobinStructFromMap(map[string]any{"ok": true})
			}
			execResps = append(execResps, &proto.ExecutionFunctionResponse{
				Name:        fc.Name,
				ID:          fc.ID,
				Response:    rs,
				Attachments: imagesToProtoAttachments(res.Images),
			})
		}
	}

	if opReq.SkipSendingResults {
		return
	}

	var opResult *proto.RobinOpResult
	if len(execResps) == 0 && firstErr != "" {
		opResult = &proto.RobinOpResult{
			ID: opReq.ID,
			Failure: &proto.RobinOpResultFailure{
				ExecutionFailureArgs: &proto.RobinOpExecutionFailureArgs{
					FailureDetails: &proto.RobinOpExecutionFailureDetails{
						ErrorMessage: firstErr,
					},
				},
			},
		}
	} else {
		opResult = &proto.RobinOpResult{
			ID: opReq.ID,
			Success: &proto.RobinOpResultSuccess{
				ExecutionSuccessArgs: &proto.RobinOpExecutionSuccessArgs{
					FunctionCallResult: &proto.ClientFunctionCallExecutionResult{
						FunctionResponses: execResps,
					},
				},
			},
		}
	}

	_ = stream.Send(&proto.ProcessQueryRequest{
		TurnSequenceNumber: turnSeq,
		ExecutionResult: &proto.RobinOpResultStream{
			RobinOpResult: opResult,
		},
	})
}

func (s *Server) finishTask(taskID, convID, msgID, finalStatus string, runErr error) {
	now := time.Now().UTC().Format(time.RFC3339)

	s.taskMu.Lock()
	rec, ok := s.tasks[taskID]
	if !ok {
		s.taskMu.Unlock()
		return
	}
	if rec.summary.Status == "in_progress" || rec.summary.Status == "needs_attention" {
		rec.summary.Status = finalStatus
	}
	if runErr != nil {
		rec.messages = append(rec.messages, TaskMessage{
			ID:        fmt.Sprintf("m-%d", s.msgSeq.Add(1)),
			Role:      "assistant",
			Text:      "Error: " + runErr.Error(),
			Timestamp: now,
		})
	}
	rec.summary.UpdatedAt = now
	sum := rec.cloneSummary(s.approvals.PendingCountForTask(taskID))
	s.taskMu.Unlock()

	if msgID != "" {
		s.sse.Publish("turn_chunk", map[string]any{
			"taskId":         taskID,
			"conversationId": convID,
			"messageId":      msgID,
			"delta":          "",
			"done":           true,
		})
	}
	s.sse.Publish("task_update", map[string]any{"task": sum})
}

// ApplyTaskAction handles POST /api/v1/tasks/:id/action.
func (s *Server) ApplyTaskAction(ctx context.Context, id, action string) (TaskSummary, bool, error) {
	action = strings.ToLower(strings.TrimSpace(action))
	s.syncTasksFromCloud(ctx)

	s.taskMu.Lock()
	rec, ok := s.tasks[id]
	if !ok || s.deletedTasks[id] {
		s.taskMu.Unlock()
		return TaskSummary{}, false, nil
	}
	cancelFn := s.taskCancels[id]
	s.taskMu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	switch action {
	case "pause":
		if s.rpcClient != nil {
			_, _ = s.rpcClient.PauseTask(callCtx, &proto.PauseTaskRequest{TaskID: id})
		}
		s.taskMu.Lock()
		rec.summary.Status = "paused"
		rec.summary.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		sum := rec.cloneSummary(s.approvals.PendingCountForTask(id))
		s.taskMu.Unlock()
		s.sse.Publish("task_update", map[string]any{"task": sum})
		return sum, true, nil

	case "resume":
		if s.rpcClient != nil {
			_, _ = s.rpcClient.ResumeTask(callCtx, &proto.ResumeTaskRequest{TaskID: id})
		}
		s.taskMu.Lock()
		rec.summary.Status = "in_progress"
		rec.summary.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		sum := rec.cloneSummary(s.approvals.PendingCountForTask(id))
		s.taskMu.Unlock()
		s.sse.Publish("task_update", map[string]any{"task": sum})
		return sum, true, nil

	case "stop":
		if cancelFn != nil {
			cancelFn()
		}
		if s.rpcClient != nil {
			_, _ = s.rpcClient.StopInProgressWork(callCtx, &proto.StopInProgressWorkRequest{})
		}
		s.taskMu.Lock()
		rec.summary.Status = "paused"
		rec.summary.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		sum := rec.cloneSummary(s.approvals.PendingCountForTask(id))
		s.taskMu.Unlock()
		s.sse.Publish("task_update", map[string]any{"task": sum})
		return sum, true, nil

	case "archive":
		if cancelFn != nil {
			cancelFn()
		}
		if s.rpcClient != nil {
			_, _ = s.rpcClient.ApplyVegaTaskAction(callCtx, &proto.ApplyVegaTaskActionRequest{
				Action: &proto.VegaTaskAction{
					ClientActionID: fmt.Sprintf("act-%d", s.eventSeq.Add(1)),
					TaskID:         id,
					Control:        4,
				},
			})
		}
		s.taskMu.Lock()
		rec.summary.Status = "archived"
		rec.summary.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		sum := rec.cloneSummary(s.approvals.PendingCountForTask(id))
		s.taskMu.Unlock()
		s.sse.Publish("task_update", map[string]any{"task": sum})
		return sum, true, nil

	case "delete":
		if cancelFn != nil {
			cancelFn()
		}
		s.taskMu.Lock()
		sum := rec.cloneSummary(0)
		sum.Status = "deleted"
		delete(s.tasks, id)
		delete(s.taskByConv, rec.summary.ConversationID)
		s.deletedTasks[id] = true
		s.taskMu.Unlock()
		s.sse.Publish("task_update", map[string]any{"task": sum})
		return sum, true, nil

	default:
		return TaskSummary{}, true, fmt.Errorf("unsupported action %q", action)
	}
}

func (s *Server) cancelAllTasks() {
	s.taskMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.taskCancels))
	for id, fn := range s.taskCancels {
		delete(s.taskCancels, id)
		cancels = append(cancels, fn)
	}
	s.taskMu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

// --- Schedules ---

func (s *Server) onScheduledJobTriggered(job tools.ScheduledJob) {
	_, _ = s.CreateTask(job.Prompt, "", nil, true)
}

func (s *Server) syncSchedulesFromCloud(ctx context.Context) {
	if s.rpcClient == nil {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resp, err := s.rpcClient.ListRemySchedules(callCtx, &proto.ListRemySchedulesRequest{})
	if err != nil || resp == nil {
		return
	}

	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	for _, sc := range resp.Schedules {
		if sc == nil || sc.ID == "" || s.deletedSchedules[sc.ID] {
			continue
		}
		if _, exists := s.schedules[sc.ID]; exists {
			continue
		}
		lastRun := ""
		if sc.LastRunAt != nil && !sc.LastRunAt.AsTime().IsZero() {
			lastRun = sc.LastRunAt.AsTime().Format(time.RFC3339)
		}
		cronExpr := sc.TriggerDescription
		if cronExpr == "" {
			cronExpr = "0 9 * * *"
		}
		nextRun := ""
		if spec, err := tools.ParseCron(cronExpr); err == nil {
			if next, err := spec.Next(time.Now().UTC()); err == nil {
				nextRun = next.UTC().Format(time.RFC3339)
			}
		}
		s.schedules[sc.ID] = &ScheduleItem{
			ID:          sc.ID,
			Name:        sc.Title,
			Prompt:      sc.OnTriggerPrompt,
			Cron:        cronExpr,
			Enabled:     sc.IsEnabled,
			FolderPaths: []string{},
			LastRunAt:   lastRun,
			NextRunAt:   nextRun,
		}
	}
}

func (s *Server) ListSchedules(ctx context.Context) []ScheduleItem {
	s.syncSchedulesFromCloud(ctx)
	s.schedMu.RLock()
	out := make([]ScheduleItem, 0, len(s.schedules))
	for _, sc := range s.schedules {
		if !s.deletedSchedules[sc.ID] {
			out = append(out, sc.clone())
		}
	}
	s.schedMu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out
}

func (s *Server) CreateSchedule(ctx context.Context, name, prompt, cronExpr string, enabled bool, folderPaths []string) (ScheduleItem, error) {
	name = strings.TrimSpace(name)
	prompt = strings.TrimSpace(prompt)
	cronExpr = strings.TrimSpace(cronExpr)
	if prompt == "" {
		return ScheduleItem{}, errors.New("prompt is required")
	}
	if name == "" {
		name = prompt
		if len(name) > 48 {
			name = name[:48]
		}
	}
	if cronExpr == "" {
		cronExpr = "0 9 * * *"
	}
	spec, err := tools.ParseCron(cronExpr)
	if err != nil {
		return ScheduleItem{}, fmt.Errorf("invalid cron expression: %w", err)
	}
	nextRun := ""
	if next, err := spec.Next(time.Now().UTC()); err == nil {
		nextRun = next.UTC().Format(time.RFC3339)
	}

	id := fmt.Sprintf("sched-%d", s.schedSeq.Add(1))
	if s.rpcClient != nil {
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		resp, err := s.rpcClient.CreateRemySchedule(callCtx, &proto.CreateRemyScheduleRequest{
			Schedule: &proto.ClientRemySchedule{
				Title:              name,
				IsEnabled:          enabled,
				Timezone:           "UTC",
				OnTriggerPrompt:    prompt,
				TriggerDescription: cronExpr,
				Status:             1,
			},
		})
		cancel()
		if err == nil && resp != nil && resp.Schedule != nil && resp.Schedule.ID != "" {
			id = resp.Schedule.ID
		}
	}

	copiedFolders := make([]string, len(folderPaths))
	copy(copiedFolders, folderPaths)
	item := &ScheduleItem{
		ID:          id,
		Name:        name,
		Prompt:      prompt,
		Cron:        cronExpr,
		Enabled:     enabled,
		FolderPaths: copiedFolders,
		LastRunAt:   "",
		NextRunAt:   nextRun,
	}

	s.schedMu.Lock()
	s.schedules[id] = item
	delete(s.deletedSchedules, id)
	if enabled && s.coreTools != nil && s.coreTools.Scheduler != nil {
		if job, err := s.coreTools.Scheduler.ScheduleCron(prompt, cronExpr, 0); err == nil {
			s.localSchedJobs[id] = job.ID
		}
	}
	cp := item.clone()
	s.schedMu.Unlock()

	return cp, nil
}

func (s *Server) ExecuteSchedule(ctx context.Context, id string) (string, bool, error) {
	s.syncSchedulesFromCloud(ctx)
	s.schedMu.Lock()
	sc, ok := s.schedules[id]
	if !ok || s.deletedSchedules[id] {
		s.schedMu.Unlock()
		return "", false, nil
	}
	prompt := sc.Prompt
	folders := append([]string(nil), sc.FolderPaths...)
	sc.LastRunAt = time.Now().UTC().Format(time.RFC3339)
	s.schedMu.Unlock()

	if s.rpcClient != nil {
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = s.rpcClient.ExecuteRemySchedule(callCtx, &proto.ExecuteRemyScheduleRequest{ScheduleID: id})
		cancel()
	}

	task, err := s.CreateTask(prompt, "", folders, true)
	if err != nil {
		return "", true, err
	}
	return task.ID, true, nil
}

func (s *Server) DeleteSchedule(id string) bool {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	if jobID, ok := s.localSchedJobs[id]; ok {
		if s.coreTools != nil && s.coreTools.Scheduler != nil {
			s.coreTools.Scheduler.Cancel(jobID)
		}
		delete(s.localSchedJobs, id)
	}
	_, existed := s.schedules[id]
	delete(s.schedules, id)
	s.deletedSchedules[id] = true
	return existed
}
