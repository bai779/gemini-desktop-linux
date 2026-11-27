package browser

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"agy-gemini/internal/tools"
)

// mockCDPServer is a 100% local offline HTTP + RFC 6455 WebSocket CDP server for tests.
type mockCDPServer struct {
	srv     *httptest.Server
	mu      sync.Mutex
	pages   []PageTarget
	calls   []mockCDPCall
	evalSeq int
	waitHit int // poll count after which browser_wait_for text appears

	activeWSConn net.Conn
	activeWSBr   *bufio.Reader
	wsWriteMu    sync.Mutex

	// Optional hook to test fragmented frames / pings on raw WS endpoint.
	fragmentTest bool
}

type mockCDPCall struct {
	Method string
	Params map[string]any
}

func newMockCDPServer(t *testing.T) *mockCDPServer {
	t.Helper()
	m := &mockCDPServer{
		waitHit: 2,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/json/list", m.handleJSONList)
	mux.HandleFunc("/json", m.handleJSONList)
	mux.HandleFunc("/json/new", m.handleJSONNew)
	mux.HandleFunc("/json/activate/", m.handleJSONActivate)
	mux.HandleFunc("/devtools/page/", m.handleWS)
	mux.HandleFunc("/ws-frag-test", m.handleWSFragTest)

	m.srv = httptest.NewServer(mux)
	wsBase := "ws" + strings.TrimPrefix(m.srv.URL, "http")
	m.pages = []PageTarget{
		{
			ID:                   "tab1",
			Type:                 "page",
			Title:                "Example Home",
			URL:                  "https://example.com/",
			WebSocketDebuggerURL: wsBase + "/devtools/page/tab1",
		},
		{
			ID:                   "tab2",
			Type:                 "page",
			Title:                "Docs Page",
			URL:                  "https://example.com/docs",
			WebSocketDebuggerURL: wsBase + "/devtools/page/tab2",
		},
	}
	t.Cleanup(func() {
		m.srv.Close()
	})
	return m
}

func (m *mockCDPServer) handleJSONList(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	cp := make([]PageTarget, len(m.pages))
	copy(cp, m.pages)
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(cp)
}

func (m *mockCDPServer) handleJSONNew(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	id := fmt.Sprintf("tab%d", len(m.pages)+1)
	wsBase := "ws" + strings.TrimPrefix(m.srv.URL, "http")
	pt := PageTarget{
		ID:                   id,
		Type:                 "page",
		Title:                "New Tab",
		URL:                  r.URL.RawQuery,
		WebSocketDebuggerURL: wsBase + "/devtools/page/" + id,
	}
	m.pages = append(m.pages, pt)
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(pt)
}

func (m *mockCDPServer) handleJSONActivate(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/json/activate/")
	m.mu.Lock()
	found := false
	for _, p := range m.pages {
		if p.ID == id {
			found = true
			break
		}
	}
	m.mu.Unlock()
	if !found {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	_, _ = w.Write([]byte("Target activated"))
}

func upgradeTestWS(w http.ResponseWriter, r *http.Request) (net.Conn, *bufio.Reader, error) {
	key := r.Header.Get("Sec-WebSocket-Key")
	accept := computeWSAcceptKey(key)
	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("hijack unsupported")
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return nil, nil, err
	}
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
	if _, err := io.WriteString(conn, resp); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return conn, rw.Reader, nil
}

func writeServerWSFrame(conn net.Conn, fin bool, opcode byte, payload []byte) error {
	var hdr [10]byte
	b0 := opcode & 0x0F
	if fin {
		b0 |= 0x80
	}
	hdr[0] = b0
	n := len(payload)
	idx := 2
	switch {
	case n < 126:
		hdr[1] = byte(n)
	case n <= 65535:
		hdr[1] = 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(n))
		idx = 4
	default:
		hdr[1] = 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(n))
		idx = 10
	}
	if _, err := conn.Write(hdr[:idx]); err != nil {
		return err
	}
	if n > 0 {
		_, err := conn.Write(payload)
		return err
	}
	return nil
}

func readClientWSFrame(br *bufio.Reader) (opcode byte, payload []byte, err error) {
	var hdr [2]byte
	if _, err = io.ReadFull(br, hdr[:]); err != nil {
		return 0, nil, err
	}
	opcode = hdr[0] & 0x0F
	masked := (hdr[1] & 0x80) != 0
	length := uint64(hdr[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err = io.ReadFull(br, ext[:]); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err = io.ReadFull(br, ext[:]); err != nil {
			return 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	var mask [4]byte
	if masked {
		if _, err = io.ReadFull(br, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	if length > 0 {
		payload = make([]byte, length)
		if _, err = io.ReadFull(br, payload); err != nil {
			return 0, nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= mask[i%4]
			}
		}
	}
	return opcode, payload, nil
}

func (m *mockCDPServer) handleWSFragTest(w http.ResponseWriter, r *http.Request) {
	conn, br, err := upgradeTestWS(w, r)
	if err != nil {
		return
	}
	defer conn.Close()

	// Send a Ping frame first; client must auto-reply Pong.
	_ = writeServerWSFrame(conn, true, opPing, []byte("ping-body"))
	op, pongPayload, err := readClientWSFrame(br)
	if err != nil || op != opPong || string(pongPayload) != "ping-body" {
		return
	}

	// Send a large fragmented message split across 3 frames (> 126 bytes).
	part1 := strings.Repeat("A", 140)
	part2 := strings.Repeat("B", 140)
	part3 := "END"
	_ = writeServerWSFrame(conn, false, opText, []byte(part1))
	_ = writeServerWSFrame(conn, false, opContinuation, []byte(part2))
	_ = writeServerWSFrame(conn, true, opContinuation, []byte(part3))

	// Read client echo and close cleanly.
	_, _, _ = readClientWSFrame(br)
	_ = writeServerWSFrame(conn, true, opClose, nil)
}

func (m *mockCDPServer) pushEvent(method string, params any) error {
	m.wsWriteMu.Lock()
	defer m.wsWriteMu.Unlock()
	if m.activeWSConn == nil {
		return fmt.Errorf("no active ws conn")
	}
	b, _ := json.Marshal(map[string]any{
		"method": method,
		"params": params,
	})
	return writeServerWSFrame(m.activeWSConn, true, opText, b)
}

func (m *mockCDPServer) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, br, err := upgradeTestWS(w, r)
	if err != nil {
		return
	}
	defer conn.Close()

	m.wsWriteMu.Lock()
	m.activeWSConn = conn
	m.activeWSBr = br
	m.wsWriteMu.Unlock()

	for {
		op, payload, err := readClientWSFrame(br)
		if err != nil {
			return
		}
		if op == opClose {
			_ = writeServerWSFrame(conn, true, opClose, nil)
			return
		}
		if op != opText {
			continue
		}

		var req struct {
			ID     int64          `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			continue
		}

		m.mu.Lock()
		m.calls = append(m.calls, mockCDPCall{Method: req.Method, Params: req.Params})
		m.mu.Unlock()

		result := m.dispatchCDP(req.Method, req.Params)
		respBytes, _ := json.Marshal(map[string]any{
			"id":     req.ID,
			"result": result,
		})
		m.wsWriteMu.Lock()
		werr := writeServerWSFrame(conn, true, opText, respBytes)
		m.wsWriteMu.Unlock()
		if werr != nil {
			return
		}
	}
}

func (m *mockCDPServer) dispatchCDP(method string, params map[string]any) map[string]any {
	switch method {
	case "Accessibility.getFullAXTree":
		return map[string]any{
			"nodes": []map[string]any{
				{
					"nodeId":   "n1",
					"role":     map[string]any{"type": "role", "value": "RootWebArea"},
					"name":     map[string]any{"type": "computedString", "value": "Example Home"},
					"childIds": []string{"n2", "n3", "n4", "n5", "n6"},
				},
				{
					"nodeId":           "n2",
					"role":             map[string]any{"type": "role", "value": "heading"},
					"name":             map[string]any{"type": "computedString", "value": "Welcome to Gemini"},
					"properties":       []map[string]any{{"name": "level", "value": map[string]any{"type": "integer", "value": 1}}},
					"backendDOMNodeId": 102,
				},
				{
					"nodeId":           "n3",
					"role":             map[string]any{"type": "role", "value": "textbox"},
					"name":             map[string]any{"type": "computedString", "value": "Email"},
					"value":            map[string]any{"type": "string", "value": ""},
					"backendDOMNodeId": 103,
				},
				{
					"nodeId":           "n4",
					"role":             map[string]any{"type": "role", "value": "button"},
					"name":             map[string]any{"type": "computedString", "value": "Submit"},
					"backendDOMNodeId": 104,
				},
				{
					"nodeId":           "n5",
					"role":             map[string]any{"type": "role", "value": "link"},
					"name":             map[string]any{"type": "computedString", "value": "Documentation"},
					"properties":       []map[string]any{{"name": "url", "value": map[string]any{"type": "string", "value": "https://example.com/docs"}}},
					"backendDOMNodeId": 105,
				},
				{
					"nodeId":           "n6",
					"role":             map[string]any{"type": "role", "value": "StaticText"},
					"name":             map[string]any{"type": "computedString", "value": "Footer Offscreen"},
					"properties":       []map[string]any{{"name": "offscreen", "value": map[string]any{"type": "boolean", "value": true}}},
					"backendDOMNodeId": 106,
				},
			},
		}
	case "Page.getNavigationHistory":
		return map[string]any{
			"currentIndex": 1,
			"entries": []map[string]any{
				{"id": 10, "url": "https://example.com/prev"},
				{"id": 11, "url": "https://example.com/"},
				{"id": 12, "url": "https://example.com/next"},
			},
		}
	case "DOM.getDocument":
		return map[string]any{"root": map[string]any{"nodeId": 1}}
	case "DOM.querySelectorAll":
		return map[string]any{"nodeIds": []int{401}}
	case "DOM.describeNode":
		return map[string]any{"node": map[string]any{"backendNodeId": 104, "localName": "button"}}
	case "DOM.getBoxModel":
		return map[string]any{
			"model": map[string]any{
				"content": []float64{100, 200, 180, 200, 180, 240, 100, 240},
			},
		}
	case "DOM.resolveNode":
		return map[string]any{
			"object": map[string]any{"objectId": fmt.Sprintf("obj-%v", params["backendNodeId"])},
		}
	case "Runtime.evaluate":
		expr, _ := params["expression"].(string)
		switch {
		case strings.Contains(expr, "location.href"):
			return map[string]any{
				"result": map[string]any{
					"type":  "object",
					"value": map[string]any{"url": "https://example.com/", "title": "Example Home"},
				},
			}
		case strings.Contains(expr, "window.scrollX"):
			return map[string]any{
				"result": map[string]any{
					"type":  "object",
					"value": map[string]any{"x": 0, "y": 420},
				},
			}
		case strings.Contains(expr, "document.body.innerText"):
			m.mu.Lock()
			m.evalSeq++
			hit := m.evalSeq >= m.waitHit && strings.Contains(expr, "Ready")
			m.mu.Unlock()
			return map[string]any{
				"result": map[string]any{"type": "boolean", "value": hit},
			}
		default:
			return map[string]any{
				"result": map[string]any{"type": "string", "value": "eval-result-ok"},
			}
		}
	default:
		return map[string]any{}
	}
}

func (m *mockCDPServer) hasCall(method string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.calls {
		if c.Method == method {
			return true
		}
	}
	return false
}

func TestWSClientFragmentedAndPingPong(t *testing.T) {
	mock := newMockCDPServer(t)
	wsURL := "ws" + strings.TrimPrefix(mock.srv.URL, "http") + "/ws-frag-test"

	conn, err := DialWS(context.Background(), wsURL)
	if err != nil {
		t.Fatalf("DialWS failed: %v", err)
	}
	defer conn.Close()

	msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage failed: %v", err)
	}
	want := strings.Repeat("A", 140) + strings.Repeat("B", 140) + "END"
	if string(msg) != want {
		t.Fatalf("got fragmented payload len=%d, want len=%d", len(msg), len(want))
	}
	if err := conn.WriteText([]byte("ack")); err != nil {
		t.Fatalf("WriteText failed: %v", err)
	}
}

func TestEndpointRoutingAndEnvOverrides(t *testing.T) {
	t.Setenv("AGY_CHROME_CDP_URL", "http://127.0.0.1:19222")
	t.Setenv("AGY_CROMITE_CDP_URL", "http://127.0.0.1:19223")

	cfg := DefaultConfig()
	if cfg.Endpoints[TargetUserBrowser] != "http://127.0.0.1:19222" {
		t.Fatalf("expected AGY_CHROME_CDP_URL override, got %q", cfg.Endpoints[TargetUserBrowser])
	}
	if cfg.Endpoints[TargetCUAExtension] != "http://127.0.0.1:19223" || cfg.Endpoints[TargetLZCBrowser] != "http://127.0.0.1:19223" {
		t.Fatalf("expected AGY_CROMITE_CDP_URL override, got %v", cfg.Endpoints)
	}

	mgr := NewManager(cfg)
	target, bare, err := mgr.ResolveTargetAndPage("", "cua_extension:42")
	if err != nil || target != TargetCUAExtension || bare != "42" {
		t.Fatalf("ResolveTargetAndPage prefix failed: (%q, %q, %v)", target, bare, err)
	}
	target, bare, err = mgr.ResolveTargetAndPage("in_app", "tab9")
	if err != nil || target != TargetInApp || bare != "tab9" {
		t.Fatalf("ResolveTargetAndPage explicit target failed: (%q, %q, %v)", target, bare, err)
	}
}

func TestValidateAndCompilePattern(t *testing.T) {
	valid := []string{
		`submit`,
		`button.*submit`,
		`^(link|button)\s+"[^"]+"$`,
		`\d+\s+\w+`,
		`a\.b\+c`,
	}
	for _, p := range valid {
		if _, err := ValidateAndCompilePattern(p); err != nil {
			t.Errorf("expected valid pattern %q, got error: %v", p, err)
		}
	}

	invalid := []string{
		"",
		strings.Repeat("a", 201),
		"(ab)+",
		"(a|b)*",
		"a{2,4}",
		`a\1`,
		`(?=foo)bar`,
		`(?!foo)bar`,
		`a++`,
		`a*?`,
		`[unclosed`,
	}
	for _, p := range invalid {
		if _, err := ValidateAndCompilePattern(p); err == nil {
			t.Errorf("expected error for refused pattern %q, got nil", p)
		}
	}
}

func TestAll13BrowserOps(t *testing.T) {
	mock := newMockCDPServer(t)
	svc := NewService(Config{
		Endpoints: map[string]string{
			TargetUserBrowser:  mock.srv.URL,
			TargetCUAExtension: mock.srv.URL,
			TargetInApp:        mock.srv.URL,
		},
		DefaultTarget: TargetUserBrowser,
	})
	defer svc.Close()

	reg := tools.NewRegistry()
	svc.Register(reg)

	if len(reg.Declarations()) != 13 {
		t.Fatalf("expected 13 browser tool declarations, got %d", len(reg.Declarations()))
	}

	ctx := context.Background()
	ectx := &tools.ExecContext{}

	// 1. browser_list_pages (with limit=1 to test truncation footer)
	res := reg.Execute(ctx, ectx, "browser_list_pages", map[string]any{"limit": 1})
	if res.IsError {
		t.Fatalf("browser_list_pages failed: %s", res.Error)
	}
	if !strings.Contains(res.Output["text"].(string), "1 more tabs") {
		t.Fatalf("expected truncation footer, got %q", res.Output["text"])
	}

	// 2. browser_navigate (type=url with NO selected page yet -> opens new tab)
	res = reg.Execute(ctx, ectx, "browser_navigate", map[string]any{
		"url":            "https://example.com/fresh",
		"browser_target": "cua_extension",
	})
	if res.IsError || res.Output["opened_new_tab"] != true {
		t.Fatalf("expected browser_navigate without selected page to open new tab: %+v", res)
	}

	// 3. browser_new_page
	res = reg.Execute(ctx, ectx, "browser_new_page", map[string]any{
		"url":            "https://example.com/created",
		"browser_target": "user_browser",
	})
	if res.IsError {
		t.Fatalf("browser_new_page failed: %s", res.Error)
	}
	if !strings.HasPrefix(res.Output["page_id"].(string), "user_browser:") {
		t.Fatalf("expected prefixed page_id, got %v", res.Output["page_id"])
	}

	// 4. browser_select_page
	res = reg.Execute(ctx, ectx, "browser_select_page", map[string]any{
		"page_id": "user_browser:tab1",
	})
	if res.IsError {
		t.Fatalf("browser_select_page failed: %s", res.Error)
	}

	// 5. browser_navigate (url, back, forward, reload)
	for _, args := range []map[string]any{
		{"type": "url", "url": "https://example.com/page2", "page_id": "user_browser:tab1"},
		{"type": "back", "page_id": "user_browser:tab1"},
		{"type": "forward", "page_id": "user_browser:tab1"},
		{"type": "reload", "ignore_cache": true, "page_id": "user_browser:tab1"},
	} {
		if r := reg.Execute(ctx, ectx, "browser_navigate", args); r.IsError {
			t.Fatalf("browser_navigate %v failed: %s", args, r.Error)
		}
	}

	// 6. browser_snapshot (viewport skips offscreen, full includes offscreen, interactive filter, cached slice)
	snapViewport := reg.Execute(ctx, ectx, "browser_snapshot", map[string]any{
		"page_id": "user_browser:tab1",
		"scope":   "viewport",
	})
	if snapViewport.IsError {
		t.Fatalf("browser_snapshot viewport failed: %s", snapViewport.Error)
	}
	if strings.Contains(snapViewport.Output["snapshot"].(string), "Footer Offscreen") {
		t.Fatalf("viewport snapshot should skip offscreen nodes: %s", snapViewport.Output["snapshot"])
	}

	snapFull := reg.Execute(ctx, ectx, "browser_snapshot", map[string]any{
		"page_id": "user_browser:tab1",
		"scope":   "full",
	})
	if snapFull.IsError {
		t.Fatalf("browser_snapshot full failed: %s", snapFull.Error)
	}
	snapID := snapFull.Output["snapshot_id"].(string)
	fullText := snapFull.Output["snapshot"].(string)
	if !strings.Contains(fullText, "Footer Offscreen") || !strings.Contains(fullText, `href="https://example.com/docs"`) {
		t.Fatalf("full snapshot missing expected nodes: %s", fullText)
	}

	// Cached pagination slice
	snapSlice := reg.Execute(ctx, ectx, "browser_snapshot", map[string]any{
		"page_id":     "user_browser:tab1",
		"snapshot_id": snapID,
		"start_line":  2,
		"end_line":    3,
	})
	if snapSlice.IsError || snapSlice.Output["start_line"] != 2 || snapSlice.Output["end_line"] != 3 {
		t.Fatalf("cached snapshot slice failed: %+v", snapSlice)
	}

	// Cannot combine snapshot_id with scope
	badCombo := reg.Execute(ctx, ectx, "browser_snapshot", map[string]any{
		"snapshot_id": snapID,
		"scope":       "full",
	})
	if !badCombo.IsError {
		t.Fatalf("expected error combining snapshot_id with scope")
	}

	// Interactive filter
	snapInteractive := reg.Execute(ctx, ectx, "browser_snapshot", map[string]any{
		"page_id": "user_browser:tab1",
		"scope":   "full",
		"filter":  "interactive",
	})
	if snapInteractive.IsError {
		t.Fatalf("interactive snapshot failed: %s", snapInteractive.Error)
	}
	if strings.Contains(snapInteractive.Output["snapshot"].(string), "Welcome to Gemini") {
		t.Fatalf("interactive filter should exclude non-interactive headings: %s", snapInteractive.Output["snapshot"])
	}

	// Re-take full snapshot to get known UIDs for find/click/fill/fill_form.
	snapFresh := reg.Execute(ctx, ectx, "browser_snapshot", map[string]any{"page_id": "user_browser:tab1", "scope": "full"})
	freshID := snapFresh.Output["snapshot_id"].(string)

	// 7. browser_find (text, role, selector, pattern)
	findText := reg.Execute(ctx, ectx, "browser_find", map[string]any{"query": "submit", "by": "text"})
	if findText.IsError || findText.Output["total_matches"] != 1 {
		t.Fatalf("browser_find text failed: %+v", findText)
	}
	submitUID := findText.Output["uids"].([]string)[0]

	findRole := reg.Execute(ctx, ectx, "browser_find", map[string]any{"query": "textbox", "by": "role"})
	if findRole.IsError || findRole.Output["total_matches"] != 1 {
		t.Fatalf("browser_find role failed: %+v", findRole)
	}
	emailUID := findRole.Output["uids"].([]string)[0]

	findSel := reg.Execute(ctx, ectx, "browser_find", map[string]any{"query": "button.submit", "by": "selector"})
	if findSel.IsError || findSel.Output["total_matches"] != 1 {
		t.Fatalf("browser_find selector failed: %+v", findSel)
	}

	findPat := reg.Execute(ctx, ectx, "browser_find", map[string]any{
		"query":       `button\s+"submit"`,
		"by":          "pattern",
		"snapshot_id": freshID,
	})
	if findPat.IsError || findPat.Output["total_matches"] != 1 {
		t.Fatalf("browser_find pattern failed: %+v", findPat)
	}

	// 8. browser_fill_form (fills textbox using current snapshot)
	fillForm := reg.Execute(ctx, ectx, "browser_fill_form", map[string]any{
		"elements": []map[string]any{
			{"uid": emailUID, "value": "alice@example.com"},
		},
		"include_snapshot": true,
	})
	if fillForm.IsError || fillForm.Output["count"] != 1 {
		t.Fatalf("browser_fill_form failed: %+v", fillForm)
	}
	// Old snapshot_id is now stale!
	staleRes := reg.Execute(ctx, ectx, "browser_snapshot", map[string]any{
		"page_id":     "user_browser:tab1",
		"snapshot_id": freshID,
		"start_line":  1,
	})
	if !staleRes.IsError || staleRes.Output["extension_error_code"] != "stale_snapshot" {
		t.Fatalf("expected stale_snapshot error, got %+v", staleRes)
	}

	// Re-find uids in latest snapshot after include_snapshot=true.
	submitUID = reg.Execute(ctx, ectx, "browser_find", map[string]any{"query": "submit", "by": "text"}).Output["uids"].([]string)[0]
	emailUID = reg.Execute(ctx, ectx, "browser_find", map[string]any{"query": "textbox", "by": "role"}).Output["uids"].([]string)[0]

	// 9. browser_fill
	fillRes := reg.Execute(ctx, ectx, "browser_fill", map[string]any{
		"uid":              emailUID,
		"value":            "bob@example.com",
		"include_snapshot": true,
	})
	if fillRes.IsError {
		t.Fatalf("browser_fill failed: %s", fillRes.Error)
	}
	submitUID = reg.Execute(ctx, ectx, "browser_find", map[string]any{"query": "submit", "by": "text"}).Output["uids"].([]string)[0]

	// 10. browser_click (double_click + include_snapshot)
	clickRes := reg.Execute(ctx, ectx, "browser_click", map[string]any{
		"uid":              submitUID,
		"double_click":     true,
		"include_snapshot": true,
	})
	if clickRes.IsError || !mock.hasCall("Input.dispatchMouseEvent") {
		t.Fatalf("browser_click failed: %+v", clickRes)
	}

	// 11. browser_scroll (direction/amount + uid)
	scrollRes := reg.Execute(ctx, ectx, "browser_scroll", map[string]any{
		"direction":        "down",
		"amount":           "half",
		"include_snapshot": true,
	})
	if scrollRes.IsError || scrollRes.Output["scroll_y"] != 420 {
		t.Fatalf("browser_scroll failed: %+v", scrollRes)
	}
	submitUID = reg.Execute(ctx, ectx, "browser_find", map[string]any{"query": "submit", "by": "text"}).Output["uids"].([]string)[0]
	scrollUIDRes := reg.Execute(ctx, ectx, "browser_scroll", map[string]any{"uid": submitUID})
	if scrollUIDRes.IsError || !mock.hasCall("DOM.scrollIntoViewIfNeeded") {
		t.Fatalf("browser_scroll uid failed: %+v", scrollUIDRes)
	}

	// 12. browser_wait_for (finds text on poll #2; also checks timeout_ms cap at 12000)
	waitRes := reg.Execute(ctx, ectx, "browser_wait_for", map[string]any{
		"text":       "Ready",
		"timeout_ms": 99999,
	})
	if waitRes.IsError || waitRes.Output["found"] != true || waitRes.Output["timeout_ms"] != 12000 {
		t.Fatalf("browser_wait_for failed: %+v", waitRes)
	}

	// 13. browser_handle_dialog (simulate blocking dialog event -> blocked click -> handle dialog -> unblocked)
	if err := mock.pushEvent("Page.javascriptDialogOpening", map[string]any{
		"type":    "confirm",
		"message": "Are you sure?",
	}); err != nil {
		t.Fatalf("push dialog event failed: %v", err)
	}
	// Give readLoop a moment to process the event.
	time.Sleep(30 * time.Millisecond)

	blockedSnap := reg.Execute(ctx, ectx, "browser_snapshot", map[string]any{"page_id": "user_browser:tab1"})
	if !blockedSnap.IsError || blockedSnap.Output["extension_error_code"] != "dialog_open" {
		t.Fatalf("expected dialog_open block, got %+v", blockedSnap)
	}
	dlgRes := reg.Execute(ctx, ectx, "browser_handle_dialog", map[string]any{
		"action":      "accept",
		"prompt_text": "yes",
	})
	if dlgRes.IsError || !mock.hasCall("Page.handleJavaScriptDialog") {
		t.Fatalf("browser_handle_dialog failed: %+v", dlgRes)
	}

	// 14. browser_evaluate_script (approval gate required!)
	evalNoApprover := reg.Execute(ctx, &tools.ExecContext{}, "browser_evaluate_script", map[string]any{
		"function": "() => document.title",
	})
	if !evalNoApprover.IsError {
		t.Fatalf("expected browser_evaluate_script to fail without approver")
	}

	evalDenied := reg.Execute(ctx, &tools.ExecContext{
		Approve: func(ctx context.Context, req tools.ApprovalRequest) (bool, error) {
			return false, nil
		},
	}, "browser_evaluate_script", map[string]any{
		"function": "() => document.title",
	})
	if !evalDenied.IsError {
		t.Fatalf("expected browser_evaluate_script to fail when denied")
	}

	var approvedReq tools.ApprovalRequest
	evalAllowed := reg.Execute(ctx, &tools.ExecContext{
		Approve: func(ctx context.Context, req tools.ApprovalRequest) (bool, error) {
			approvedReq = req
			return true, nil
		},
	}, "browser_evaluate_script", map[string]any{
		"function": "(a) => a",
		"args":     []string{"hello"},
	})
	if evalAllowed.IsError || evalAllowed.Output["result"] != "eval-result-ok" {
		t.Fatalf("browser_evaluate_script allowed failed: %+v", evalAllowed)
	}
	if approvedReq.ToolName != "browser_evaluate_script" || approvedReq.Kind != "browser_script_tools" {
		t.Fatalf("unexpected approval request metadata: %+v", approvedReq)
	}
}
