package connector

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// ApprovalItem matches the exact JSON schema in linux-desktop/CONTRACT.md section 8.
type ApprovalItem struct {
	ID              string         `json:"id"`
	TaskID          string         `json:"taskId"`
	ConversationID  string         `json:"conversationId"`
	ToolCallID      string         `json:"toolCallId"`
	ToolName        string         `json:"toolName"`
	Intent          string         `json:"intent"`
	Reason          string         `json:"reason"`
	Args            map[string]any `json:"args"`
	Destructive     bool           `json:"destructive"`
	RequiresNetwork bool           `json:"requiresNetwork"`
	CreatedAt       string         `json:"createdAt"`
}

type pendingApproval struct {
	item ApprovalItem
	ch   chan bool
}

// ApprovalManager coordinates interactive approval prompts over HTTP/SSE.
type ApprovalManager struct {
	sse             *SSEHub
	onPendingChange func(taskID string)

	seq    atomic.Uint64
	mu     sync.Mutex
	order  []string
	items  map[string]*pendingApproval
	closed bool
	done   chan struct{}
}

// NewApprovalManager creates a new ApprovalManager wired to sse.
func NewApprovalManager(sse *SSEHub, onPendingChange func(taskID string)) *ApprovalManager {
	return &ApprovalManager{
		sse:             sse,
		onPendingChange: onPendingChange,
		items:           make(map[string]*pendingApproval),
		done:            make(chan struct{}),
	}
}

// Request enqueues an approval prompt, emits SSE approval_required, and blocks until resolved or cancelled.
func (m *ApprovalManager) Request(ctx context.Context, item ApprovalItem) (bool, error) {
	if item.Args == nil {
		item.Args = map[string]any{}
	}
	item.ID = fmt.Sprintf("apr-%d", m.seq.Add(1))
	item.CreatedAt = time.Now().UTC().Format(time.RFC3339)

	pa := &pendingApproval{
		item: item,
		ch:   make(chan bool, 1),
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return false, errors.New("approval manager closed")
	}
	m.items[item.ID] = pa
	m.order = append(m.order, item.ID)
	m.mu.Unlock()

	if m.onPendingChange != nil && item.TaskID != "" {
		m.onPendingChange(item.TaskID)
	}
	if m.sse != nil {
		m.sse.Publish("approval_required", map[string]any{
			"approval": item,
		})
	}

	select {
	case approved := <-pa.ch:
		return approved, nil
	case <-ctx.Done():
		m.remove(item.ID)
		if m.onPendingChange != nil && item.TaskID != "" {
			m.onPendingChange(item.TaskID)
		}
		return false, ctx.Err()
	case <-m.done:
		return false, errors.New("connector shutting down")
	}
}

// Resolve decides a pending approval by ID and emits SSE approval_resolved.
func (m *ApprovalManager) Resolve(id string, approved bool) (ApprovalItem, bool) {
	m.mu.Lock()
	pa, ok := m.items[id]
	if !ok {
		m.mu.Unlock()
		return ApprovalItem{}, false
	}
	delete(m.items, id)
	m.removeOrderLocked(id)
	m.mu.Unlock()

	select {
	case pa.ch <- approved:
	default:
	}

	if m.onPendingChange != nil && pa.item.TaskID != "" {
		m.onPendingChange(pa.item.TaskID)
	}
	if m.sse != nil {
		m.sse.Publish("approval_resolved", map[string]any{
			"id":       pa.item.ID,
			"taskId":   pa.item.TaskID,
			"approved": approved,
		})
	}
	return pa.item, true
}

// List returns all currently pending approvals in creation order.
func (m *ApprovalManager) List() []ApprovalItem {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ApprovalItem, 0, len(m.order))
	for _, id := range m.order {
		if pa, ok := m.items[id]; ok {
			out = append(out, pa.item)
		}
	}
	return out
}

// PendingCountForTask counts pending approvals associated with taskID.
func (m *ApprovalManager) PendingCountForTask(taskID string) int {
	if taskID == "" {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, pa := range m.items {
		if pa.item.TaskID == taskID {
			n++
		}
	}
	return n
}

// Close denies and releases all waiting approval requests.
func (m *ApprovalManager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.done)
	for id, pa := range m.items {
		delete(m.items, id)
		select {
		case pa.ch <- false:
		default:
		}
	}
	m.order = nil
	m.mu.Unlock()
}

func (m *ApprovalManager) remove(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[id]; ok {
		delete(m.items, id)
		m.removeOrderLocked(id)
	}
}

func (m *ApprovalManager) removeOrderLocked(id string) {
	filtered := m.order[:0]
	for _, cur := range m.order {
		if cur != id {
			filtered = append(filtered, cur)
		}
	}
	m.order = filtered
}
