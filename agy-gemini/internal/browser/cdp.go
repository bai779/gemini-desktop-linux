package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	TargetUserBrowser  = "user_browser"
	TargetCUAExtension = "cua_extension"
	TargetLZCBrowser   = "lzc_browser"
	TargetInApp        = "in_app"

	DefaultChromeCDPURL  = "http://127.0.0.1:9222"
	DefaultCromiteCDPURL = "http://127.0.0.1:9223"
	DefaultInAppCDPURL   = "http://127.0.0.1:9224"
)

// Config configures CDP endpoint URLs for browser targets.
type Config struct {
	Endpoints     map[string]string
	DefaultTarget string
	HTTPClient    *http.Client
	CallTimeout   time.Duration
}

// DefaultConfig builds a Config honoring AGY_CHROME_CDP_URL, AGY_CROMITE_CDP_URL, and AGY_IN_APP_CDP_URL.
func DefaultConfig() Config {
	chromeURL := strings.TrimSpace(os.Getenv("AGY_CHROME_CDP_URL"))
	if chromeURL == "" {
		chromeURL = DefaultChromeCDPURL
	}
	cromiteURL := strings.TrimSpace(os.Getenv("AGY_CROMITE_CDP_URL"))
	if cromiteURL == "" {
		cromiteURL = DefaultCromiteCDPURL
	}
	inAppURL := strings.TrimSpace(os.Getenv("AGY_IN_APP_CDP_URL"))
	if inAppURL == "" {
		inAppURL = DefaultInAppCDPURL
	}
	return Config{
		Endpoints: map[string]string{
			TargetUserBrowser:  strings.TrimRight(chromeURL, "/"),
			TargetCUAExtension: strings.TrimRight(cromiteURL, "/"),
			TargetLZCBrowser:   strings.TrimRight(cromiteURL, "/"),
			TargetInApp:        strings.TrimRight(inAppURL, "/"),
		},
		DefaultTarget: TargetUserBrowser,
		HTTPClient:    &http.Client{Timeout: 10 * time.Second},
		CallTimeout:   15 * time.Second,
	}
}

// PageTarget represents a Chrome/Chromium CDP page target from /json/list.
type PageTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	Target               string `json:"-"`
}

// PrefixedID returns "<target>:<id>".
func (p PageTarget) PrefixedID() string {
	return FormatPageID(p.Target, p.ID)
}

// FormatPageID formats a target-prefixed page ID.
func FormatPageID(target, bareID string) string {
	if target == "" {
		return bareID
	}
	return target + ":" + bareID
}

// ParsePageID splits an optional "<target>:<id>" page_id.
// Returns (prefixTarget, bareID). If no known prefix is present, prefixTarget is "".
func ParsePageID(pageID string) (string, string) {
	pageID = strings.TrimSpace(pageID)
	for _, prefix := range []string{TargetInApp, TargetCUAExtension, TargetUserBrowser, TargetLZCBrowser} {
		if strings.HasPrefix(pageID, prefix+":") {
			return prefix, strings.TrimPrefix(pageID, prefix+":")
		}
	}
	return "", pageID
}

// DialogInfo describes an open JavaScript dialog reported via CDP Page.javascriptDialogOpening.
type DialogInfo struct {
	Type              string `json:"type"`
	Message           string `json:"message"`
	URL               string `json:"url"`
	DefaultPrompt     string `json:"defaultPrompt"`
	HasBrowserHandler bool   `json:"hasBrowserHandler"`
}

// CDPError represents a JSON-RPC error returned by Chrome DevTools Protocol.
type CDPError struct {
	Code    int64  `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
}

func (e *CDPError) Error() string {
	if e.Data != "" {
		return fmt.Sprintf("cdp error %d: %s (%s)", e.Code, e.Message, e.Data)
	}
	return fmt.Sprintf("cdp error %d: %s", e.Code, e.Message)
}

type cdpRequest struct {
	ID     int64  `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

type cdpEnvelope struct {
	ID     int64           `json:"id,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *CDPError       `json:"error,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
}

// CDPSession manages a WebSocket JSON-RPC session to a single browser page target.
type CDPSession struct {
	ws      *WSConn
	pageKey string
	nextID  atomic.Int64

	pendingMu sync.Mutex
	pending   map[int64]chan cdpEnvelope
	closedErr error
	closed    bool

	stateMu        sync.RWMutex
	pendingDialog  *DialogInfo
	domainsEnabled bool
	onNavigate     func(pageKey string)
}

// DialCDPSession connects to a CDP WebSocket URL and starts its read dispatcher loop.
func DialCDPSession(ctx context.Context, wsURL, pageKey string, onNavigate func(pageKey string)) (*CDPSession, error) {
	ws, err := DialWS(ctx, wsURL)
	if err != nil {
		return nil, err
	}
	s := &CDPSession{
		ws:         ws,
		pageKey:    pageKey,
		pending:    make(map[int64]chan cdpEnvelope),
		onNavigate: onNavigate,
	}
	go s.readLoop()
	return s, nil
}

func (s *CDPSession) readLoop() {
	for {
		msg, err := s.ws.ReadMessage()
		if err != nil {
			s.failAll(err)
			return
		}
		var env cdpEnvelope
		if err := json.Unmarshal(msg, &env); err != nil {
			continue
		}
		if env.ID != 0 {
			s.pendingMu.Lock()
			ch, ok := s.pending[env.ID]
			if ok {
				delete(s.pending, env.ID)
			}
			s.pendingMu.Unlock()
			if ok {
				ch <- env
			}
			continue
		}
		if env.Method != "" {
			s.handleEvent(env.Method, env.Params)
		}
	}
}

func (s *CDPSession) handleEvent(method string, params json.RawMessage) {
	switch method {
	case "Page.javascriptDialogOpening":
		var dlg DialogInfo
		if err := json.Unmarshal(params, &dlg); err == nil {
			s.stateMu.Lock()
			s.pendingDialog = &dlg
			s.stateMu.Unlock()
		}
	case "Page.javascriptDialogClosed":
		s.stateMu.Lock()
		s.pendingDialog = nil
		s.stateMu.Unlock()
	case "Page.frameNavigated", "Page.navigatedWithinDocument", "DOM.documentUpdated":
		if s.onNavigate != nil {
			s.onNavigate(s.pageKey)
		}
	}
}

func (s *CDPSession) failAll(err error) {
	s.pendingMu.Lock()
	if s.closed {
		s.pendingMu.Unlock()
		return
	}
	s.closed = true
	s.closedErr = err
	for id, ch := range s.pending {
		delete(s.pending, id)
		close(ch)
	}
	s.pendingMu.Unlock()
}

// PendingDialog returns any currently blocking JavaScript dialog.
func (s *CDPSession) PendingDialog() *DialogInfo {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	if s.pendingDialog == nil {
		return nil
	}
	cp := *s.pendingDialog
	return &cp
}

// ClearPendingDialog clears the cached dialog state after handling it.
func (s *CDPSession) ClearPendingDialog() {
	s.stateMu.Lock()
	s.pendingDialog = nil
	s.stateMu.Unlock()
}

// IsClosed reports whether the underlying WebSocket read loop has ended.
func (s *CDPSession) IsClosed() bool {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	return s.closed
}

// Call invokes a CDP JSON-RPC method and waits for its response.
func (s *CDPSession) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := s.nextID.Add(1)
	ch := make(chan cdpEnvelope, 1)

	s.pendingMu.Lock()
	if s.closed {
		err := s.closedErr
		s.pendingMu.Unlock()
		if err == nil {
			err = errors.New("cdp session closed")
		}
		return nil, err
	}
	s.pending[id] = ch
	s.pendingMu.Unlock()

	payload, err := json.Marshal(cdpRequest{
		ID:     id,
		Method: method,
		Params: params,
	})
	if err != nil {
		s.pendingMu.Lock()
		delete(s.pending, id)
		s.pendingMu.Unlock()
		return nil, err
	}

	if err := s.ws.WriteText(payload); err != nil {
		s.pendingMu.Lock()
		delete(s.pending, id)
		s.pendingMu.Unlock()
		return nil, fmt.Errorf("cdp send %s: %w", method, err)
	}

	select {
	case <-ctx.Done():
		s.pendingMu.Lock()
		delete(s.pending, id)
		s.pendingMu.Unlock()
		return nil, ctx.Err()
	case env, ok := <-ch:
		if !ok {
			s.pendingMu.Lock()
			err := s.closedErr
			s.pendingMu.Unlock()
			if err == nil {
				err = errors.New("cdp session closed")
			}
			return nil, err
		}
		if env.Error != nil {
			return nil, env.Error
		}
		return env.Result, nil
	}
}

// EnsureDomains enables the core CDP domains once per session.
func (s *CDPSession) EnsureDomains(ctx context.Context) {
	s.stateMu.Lock()
	if s.domainsEnabled {
		s.stateMu.Unlock()
		return
	}
	s.domainsEnabled = true
	s.stateMu.Unlock()

	_, _ = s.Call(ctx, "Page.enable", nil)
	_, _ = s.Call(ctx, "DOM.enable", nil)
	_, _ = s.Call(ctx, "Accessibility.enable", nil)
	_, _ = s.Call(ctx, "Runtime.enable", nil)
}

// Close closes the CDP WebSocket session.
func (s *CDPSession) Close() error {
	s.failAll(errors.New("session closed"))
	return s.ws.Close()
}

// Manager coordinates CDP endpoints, target routing, active pages, sessions, and snapshot caches.
type Manager struct {
	cfg Config

	mu            sync.RWMutex
	activeTarget  string
	selectedPages map[string]string      // target -> barePageID
	sessions      map[string]*CDPSession // "<target>:<bareID>" -> session
	snapshots     map[string]*Snapshot   // "<target>:<bareID>" -> latest snapshot
	snapshotGen   atomic.Int64
}

// NewManager creates a new CDP browser Manager.
func NewManager(cfg Config) *Manager {
	def := DefaultConfig()
	if cfg.Endpoints == nil {
		cfg.Endpoints = def.Endpoints
	} else {
		merged := make(map[string]string, len(def.Endpoints)+len(cfg.Endpoints))
		for k, v := range def.Endpoints {
			merged[k] = strings.TrimRight(v, "/")
		}
		for k, v := range cfg.Endpoints {
			merged[k] = strings.TrimRight(v, "/")
		}
		// Keep lzc_browser in sync with cua_extension if only one was customized.
		if _, ok := cfg.Endpoints[TargetLZCBrowser]; !ok {
			if v, ok := cfg.Endpoints[TargetCUAExtension]; ok {
				merged[TargetLZCBrowser] = strings.TrimRight(v, "/")
			}
		}
		cfg.Endpoints = merged
	}
	if cfg.DefaultTarget == "" {
		cfg.DefaultTarget = def.DefaultTarget
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = def.HTTPClient
	}
	if cfg.CallTimeout <= 0 {
		cfg.CallTimeout = def.CallTimeout
	}
	return &Manager{
		cfg:           cfg,
		activeTarget:  cfg.DefaultTarget,
		selectedPages: make(map[string]string),
		sessions:      make(map[string]*CDPSession),
		snapshots:     make(map[string]*Snapshot),
	}
}

// EndpointForTarget returns the HTTP CDP endpoint base URL for the given target name.
func (m *Manager) EndpointForTarget(target string) (string, error) {
	if target == "" {
		m.mu.RLock()
		target = m.activeTarget
		m.mu.RUnlock()
	}
	ep, ok := m.cfg.Endpoints[target]
	if !ok || ep == "" {
		return "", fmt.Errorf("unknown browser_target %q", target)
	}
	return ep, nil
}

// ResolveTargetAndPage resolves the target and bare page ID according to schema precedence:
// 1. Target prefix on page_id (e.g. "cua_extension:42")
// 2. Explicit browser_target
// 3. Active target
func (m *Manager) ResolveTargetAndPage(browserTarget, pageID string) (string, string, error) {
	prefixTarget, bareID := ParsePageID(pageID)
	target := strings.TrimSpace(browserTarget)
	if prefixTarget != "" {
		if target != "" && target != prefixTarget {
			// Allow lzc_browser and cua_extension to interoperate seamlessly, otherwise prefer prefix.
			target = prefixTarget
		} else {
			target = prefixTarget
		}
	}
	if target == "" {
		m.mu.RLock()
		target = m.activeTarget
		m.mu.RUnlock()
	}
	if _, err := m.EndpointForTarget(target); err != nil {
		return "", "", err
	}
	if bareID == "" {
		m.mu.RLock()
		bareID = m.selectedPages[target]
		m.mu.RUnlock()
	}
	return target, bareID, nil
}

// SetSelectedPage updates the active target and selected page for that target.
func (m *Manager) SetSelectedPage(target, bareID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if target != "" {
		m.activeTarget = target
		if bareID != "" {
			m.selectedPages[target] = bareID
		}
	}
}

// SelectedPage returns the selected bare page ID for a target.
func (m *Manager) SelectedPage(target string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.selectedPages[target]
}

// ListPages queries CDP /json/list (with /json fallback) for the given target.
func (m *Manager) ListPages(ctx context.Context, target string) ([]PageTarget, error) {
	base, err := m.EndpointForTarget(target)
	if err != nil {
		return nil, err
	}
	var all []PageTarget
	var lastErr error
	for _, path := range []string{"/json/list", "/json"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		if err != nil {
			return nil, err
		}
		resp, err := m.cfg.HTTPClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("cdp %s returned HTTP %d", path, resp.StatusCode)
			continue
		}
		if err := json.Unmarshal(body, &all); err != nil {
			lastErr = fmt.Errorf("parse cdp targets: %w", err)
			continue
		}
		lastErr = nil
		break
	}
	if lastErr != nil {
		return nil, fmt.Errorf("connect to %s (%s): %w", target, base, lastErr)
	}

	pages := make([]PageTarget, 0, len(all))
	for _, t := range all {
		if t.Type != "" && t.Type != "page" {
			continue
		}
		t.Target = target
		pages = append(pages, t)
	}
	return pages, nil
}

// NewPage opens a new tab at rawURL in target via /json/new.
func (m *Manager) NewPage(ctx context.Context, target, rawURL string, background bool) (PageTarget, error) {
	base, err := m.EndpointForTarget(target)
	if err != nil {
		return PageTarget{}, err
	}
	endpoint := base + "/json/new?" + url.QueryEscape(rawURL)

	doReq := func(method string) (*http.Response, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
		if err != nil {
			return nil, nil, err
		}
		resp, err := m.cfg.HTTPClient.Do(req)
		if err != nil {
			return nil, nil, err
		}
		b, rerr := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
		_ = resp.Body.Close()
		return resp, b, rerr
	}

	// Modern Chrome requires PUT for /json/new; older endpoints accept GET.
	resp, body, err := doReq(http.MethodPut)
	if err != nil {
		return PageTarget{}, fmt.Errorf("create page on %s: %w", target, err)
	}
	if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotFound {
		resp, body, err = doReq(http.MethodGet)
		if err != nil {
			return PageTarget{}, fmt.Errorf("create page on %s: %w", target, err)
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PageTarget{}, fmt.Errorf("create page failed: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var pt PageTarget
	if err := json.Unmarshal(body, &pt); err != nil {
		return PageTarget{}, fmt.Errorf("parse new page response: %w", err)
	}
	pt.Target = target
	if !background && pt.ID != "" {
		_ = m.ActivatePage(ctx, target, pt.ID)
	}
	if pt.ID != "" {
		m.SetSelectedPage(target, pt.ID)
	}
	return pt, nil
}

// ActivatePage brings a tab to the front via /json/activate/<id>.
func (m *Manager) ActivatePage(ctx context.Context, target, bareID string) error {
	base, err := m.EndpointForTarget(target)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/json/activate/"+url.PathEscape(bareID), nil)
	if err != nil {
		return err
	}
	resp, err := m.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("activate page %s failed: HTTP %d", bareID, resp.StatusCode)
	}
	return nil
}

// EnsureSession returns (or dials) a live CDPSession for target and bareID.
// If bareID is empty, it falls back to the currently selected page or first available page.
func (m *Manager) EnsureSession(ctx context.Context, browserTarget, pageID string) (string, string, *CDPSession, error) {
	target, bareID, err := m.ResolveTargetAndPage(browserTarget, pageID)
	if err != nil {
		return "", "", nil, err
	}
	if bareID == "" {
		pages, err := m.ListPages(ctx, target)
		if err != nil {
			return "", "", nil, err
		}
		if len(pages) == 0 {
			return "", "", nil, fmt.Errorf("no open pages in browser target %q; call browser_new_page first", target)
		}
		bareID = pages[0].ID
		m.SetSelectedPage(target, bareID)
	}

	key := FormatPageID(target, bareID)
	m.mu.RLock()
	sess := m.sessions[key]
	m.mu.RUnlock()
	if sess != nil && !sess.IsClosed() {
		return target, bareID, sess, nil
	}

	pages, err := m.ListPages(ctx, target)
	if err != nil {
		return "", "", nil, err
	}
	var wsURL string
	for _, p := range pages {
		if p.ID == bareID {
			wsURL = p.WebSocketDebuggerURL
			break
		}
	}
	if wsURL == "" {
		return "", "", nil, fmt.Errorf("page %q not found in browser target %q", key, target)
	}

	sess, err = DialCDPSession(ctx, wsURL, key, m.InvalidateSnapshot)
	if err != nil {
		return "", "", nil, err
	}
	sess.EnsureDomains(ctx)

	m.mu.Lock()
	if old := m.sessions[key]; old != nil && old != sess {
		_ = old.Close()
	}
	m.sessions[key] = sess
	m.activeTarget = target
	m.selectedPages[target] = bareID
	m.mu.Unlock()

	return target, bareID, sess, nil
}

// InvalidateSnapshot marks any cached snapshot for pageKey as stale.
func (m *Manager) InvalidateSnapshot(pageKey string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if snap, ok := m.snapshots[pageKey]; ok && snap != nil {
		snap.Stale = true
	}
}

// StoreSnapshot saves a fresh snapshot for pageKey.
func (m *Manager) StoreSnapshot(pageKey string, snap *Snapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snapshots[pageKey] = snap
}

// LatestSnapshot returns the latest cached snapshot for pageKey (may be nil or Stale).
func (m *Manager) LatestSnapshot(pageKey string) *Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshots[pageKey]
}

// NextSnapshotGeneration returns the next monotonic snapshot generation number.
func (m *Manager) NextSnapshotGeneration() int64 {
	return m.snapshotGen.Add(1)
}

// Close closes all open CDP WebSocket sessions.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, s := range m.sessions {
		_ = s.Close()
		delete(m.sessions, k)
	}
}
