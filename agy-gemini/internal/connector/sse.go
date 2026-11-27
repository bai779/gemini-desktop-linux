package connector

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type sseEvent struct {
	Name string
	Data []byte
}

// SSEHub fans out Server-Sent Events to all connected /api/v1/events subscribers.
type SSEHub struct {
	mu      sync.RWMutex
	clients map[chan sseEvent]struct{}
	closed  bool
	done    chan struct{}
}

// NewSSEHub creates a new SSEHub.
func NewSSEHub() *SSEHub {
	return &SSEHub{
		clients: make(map[chan sseEvent]struct{}),
		done:    make(chan struct{}),
	}
}

// Subscribe registers a new subscriber channel and returns an unsubscribe function.
func (h *SSEHub) Subscribe() (<-chan sseEvent, func()) {
	ch := make(chan sseEvent, 128)
	h.mu.Lock()
	if h.closed {
		close(ch)
		h.mu.Unlock()
		return ch, func() {}
	}
	h.clients[ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			h.mu.Lock()
			if _, ok := h.clients[ch]; ok {
				delete(h.clients, ch)
				close(ch)
			}
			h.mu.Unlock()
		})
	}
	return ch, unsub
}

// Publish broadcasts an SSE event with JSON-encoded payload to all subscribers.
func (h *SSEHub) Publish(event string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ev := sseEvent{Name: event, Data: raw}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed {
		return
	}
	for ch := range h.clients {
		select {
		case ch <- ev:
		default:
			// Drop if a slow client's buffer is completely full so publishers never block.
		}
	}
}

// Close disconnects all active SSE subscribers.
func (h *SSEHub) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	close(h.done)
	for ch := range h.clients {
		delete(h.clients, ch)
		close(ch)
	}
	h.mu.Unlock()
}

// ServeHTTP streams SSE frames to an authenticated client until disconnect or shutdown.
func (h *SSEHub) ServeHTTP(w http.ResponseWriter, r *http.Request, initialStatus func() any) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "streaming unsupported"})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ch, unsub := h.Subscribe()
	defer unsub()

	if initialStatus != nil {
		if raw, err := json.Marshal(initialStatus()); err == nil {
			_, _ = fmt.Fprintf(w, "event: status_changed\ndata: %s\n\n", raw)
		}
	} else {
		_, _ = fmt.Fprint(w, ": connected\n\n")
	}
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-h.done:
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Name, ev.Data); err != nil {
				return
			}
			flusher.Flush()
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
