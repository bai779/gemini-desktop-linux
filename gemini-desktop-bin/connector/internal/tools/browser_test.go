package tools

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// mockCDPServer implements an RFC 6455 WebSocket + HTTP /json/version CDP mock in pure stdlib.
type mockCDPServer struct {
	srv *httptest.Server

	sendFragPing  atomic.Bool
	mu            sync.Mutex
	targets       []cdpTargetInfo
	histIdx       int
	dialogOpen    bool
	dialogHandled []string
	mouseEvents   []string
	filledValues  map[string]string
	lastEval      string
}

func newMockCDPServer(t *testing.T) *mockCDPServer {
	t.Helper()
	m := &mockCDPServer{
		targets: []cdpTargetInfo{
			{TargetID: "tab-1", Type: "page", Title: "Home Page", URL: "https://example.com/"},
			{TargetID: "ui-1", Type: "browser_ui", Title: "Omnibox", URL: "chrome://omnibox/"},
		},
		histIdx:      1,
		filledValues: make(map[string]string),
	}
	m.sendFragPing.Store(true)

	mux := http.NewServeMux()
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, r *http.Request) {
		wsURL := "ws://" + r.Host + "/devtools/browser/mock-1"
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"Browser":"Chrome/153.0","webSocketDebuggerUrl":%q}`, wsURL)
	})
	mux.HandleFunc("/devtools/browser/mock-1", m.handleWS)

	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockCDPServer) handleWS(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if key == "" {
		http.Error(w, "missing key", http.StatusBadRequest)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()

	sum := sha1.Sum([]byte(key + wsMagicGUID))
	accept := base64.StdEncoding.EncodeToString(sum[:])
	_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + accept + "\r\n\r\n")
	_ = brw.Flush()

	var writeMu sync.Mutex
	writeFrame := func(fin bool, opcode byte, payload []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		var hdr [10]byte
		if fin {
			hdr[0] = 0x80 | opcode
		} else {
			hdr[0] = opcode
		}
		n := len(payload)
		hlen := 2
		switch {
		case n <= 125:
			hdr[1] = byte(n)
		case n <= 65535:
			hdr[1] = 126
			binary.BigEndian.PutUint16(hdr[2:4], uint16(n))
			hlen = 4
		default:
			hdr[1] = 127
			binary.BigEndian.PutUint64(hdr[2:10], uint64(n))
			hlen = 10
		}
		if _, err := brw.Write(hdr[:hlen]); err != nil {
			return err
		}
		if n > 0 {
			if _, err := brw.Write(payload); err != nil {
				return err
			}
		}
		return brw.Flush()
	}

	writeText := func(v any) {
		b, _ := json.Marshal(v)
		// Exercise fragmented + ping-interleaved server frames on the first larger message.
		if len(b) > 20 && m.sendFragPing.CompareAndSwap(true, false) {
			mid := len(b) / 2
			_ = writeFrame(false, 0x1, b[:mid])
			_ = writeFrame(true, 0x9, []byte("hb"))
			_ = writeFrame(true, 0x0, b[mid:])
			return
		}
		_ = writeFrame(true, 0x1, b)
	}

	for {
		msg, op, err := readClientWSFrame(brw.Reader)
		if err != nil {
			return
		}
		if op == 0x8 {
			_ = writeFrame(true, 0x8, nil)
			return
		}
		if op == 0x9 {
			_ = writeFrame(true, 0xA, msg)
			continue
		}
		if op != 0x1 && op != 0x2 {
			continue
		}
		var req struct {
			ID        int64           `json:"id"`
			Method    string          `json:"method"`
			Params    json.RawMessage `json:"params"`
			SessionID string          `json:"sessionId"`
		}
		if json.Unmarshal(msg, &req) != nil {
			continue
		}
		m.dispatchMockCDP(req.ID, req.SessionID, req.Method, req.Params, writeText)
	}
}

func readClientWSFrame(r *bufio.Reader) ([]byte, byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, 0, err
	}
	op := hdr[0] & 0x0f
	masked := (hdr[1] & 0x80) != 0
	plen := uint64(hdr[1] & 0x7f)
	switch plen {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return nil, 0, err
		}
		plen = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return nil, 0, err
		}
		plen = binary.BigEndian.Uint64(ext[:])
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(r, mask[:]); err != nil {
			return nil, 0, err
		}
	}
	payload := make([]byte, int(plen))
	if plen > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return nil, 0, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= mask[i&3]
			}
		}
	}
	return payload, op, nil
}

func (m *mockCDPServer) dispatchMockCDP(id int64, sessionID, method string, rawParams json.RawMessage, send func(any)) {
	reply := func(res any) {
		send(map[string]any{"id": id, "result": res})
	}
	var params map[string]any
	_ = json.Unmarshal(rawParams, &params)

	m.mu.Lock()
	defer m.mu.Unlock()

	switch method {
	case "Target.getTargets":
		reply(map[string]any{"targetInfos": m.targets})
	case "Target.createTarget":
		u, _ := params["url"].(string)
		newID := fmt.Sprintf("tab-%d", len(m.targets)+1)
		m.targets = append(m.targets, cdpTargetInfo{TargetID: newID, Type: "page", Title: "Created Tab", URL: u})
		reply(map[string]any{"targetId": newID})
	case "Target.activateTarget":
		reply(map[string]any{})
	case "Target.attachToTarget":
		tid, _ := params["targetId"].(string)
		reply(map[string]any{"sessionId": "sess-" + tid})
	case "Page.enable", "Runtime.enable":
		reply(map[string]any{})
	case "Page.navigate":
		u, _ := params["url"].(string)
		tid := strings.TrimPrefix(sessionID, "sess-")
		for i := range m.targets {
			if m.targets[i].TargetID == tid {
				m.targets[i].URL = u
			}
		}
		reply(map[string]any{"frameId": "f1"})
		send(map[string]any{
			"sessionId": sessionID,
			"method":    "Page.frameNavigated",
			"params":    map[string]any{"frame": map[string]any{"id": "f1"}},
		})
	case "Page.getNavigationHistory":
		reply(map[string]any{
			"currentIndex": m.histIdx,
			"entries": []map[string]any{
				{"id": 10, "url": "https://example.com/prev"},
				{"id": 11, "url": "https://example.com/cur"},
				{"id": 12, "url": "https://example.com/next"},
			},
		})
	case "Page.navigateToHistoryEntry":
		m.histIdx--
		reply(map[string]any{})
	case "Page.reload":
		reply(map[string]any{})
	case "Input.dispatchMouseEvent":
		tp, _ := params["type"].(string)
		m.mouseEvents = append(m.mouseEvents, tp)
		reply(map[string]any{})
	case "Page.handleJavaScriptDialog":
		act := "dismiss"
		if accept, _ := params["accept"].(bool); accept {
			act = "accept"
		}
		m.dialogOpen = false
		m.dialogHandled = append(m.dialogHandled, act)
		reply(map[string]any{})
		send(map[string]any{
			"sessionId": sessionID,
			"method":    "Page.javascriptDialogClosed",
			"params":    map[string]any{"result": true},
		})
	case "Runtime.evaluate":
		expr, _ := params["expression"].(string)
		m.lastEval = expr
		var val any
		switch {
		case expr == `document.readyState`:
			val = "complete"
		case strings.HasPrefix(expr, "({url: location.href"):
			tid := strings.TrimPrefix(sessionID, "sess-")
			curURL, curTitle := "https://example.com/", "Mock"
			for _, tg := range m.targets {
				if tg.TargetID == tid {
					curURL, curTitle = tg.URL, tg.Title
				}
			}
			val = map[string]any{"url": curURL, "title": curTitle}
		case strings.Contains(expr, "__geminiBrowserUids"):
			switch {
			case strings.Contains(expr, `title: document.title || "", lines`):
				val = map[string]any{
					"url":   "https://example.com/",
					"title": "Mock Page",
					"lines": []string{
						`[b1_1] heading "Welcome Heading"`,
						`[b1_2] textbox "Email"`,
						`[b1_3] button "Submit Form"`,
					},
				}
			case strings.Contains(expr, "totalMatches"):
				val = map[string]any{
					"matches":      []string{`[b1_3] button "Submit Form"`},
					"totalMatches": 1,
				}
			case strings.Contains(expr, "scrollWidth"):
				val = map[string]any{"scrollX": 0.0, "scrollY": 420.0, "scrollWidth": 1280.0, "scrollHeight": 2400.0}
			case strings.Contains(expr, "hasXY"):
				val = map[string]any{"hasXY": true, "x": 120.0, "y": 240.0}
			case strings.Contains(expr, "HTMLTextAreaElement"):
				val = map[string]any{"ok": true}
			default:
				val = map[string]any{"ok": true}
			}
		case strings.Contains(expr, ".includes("):
			val = true
		case strings.Contains(expr, "document.title"):
			val = "Evaluated Mock Title"
		default:
			val = "ok"
		}
		reply(map[string]any{"result": map[string]any{"type": "object", "value": val}})
	default:
		send(map[string]any{
			"id":    id,
			"error": map[string]any{"code": -32601, "message": "unknown method " + method},
		})
	}
}

func TestBrowserToolsAll13AndEdgeCases(t *testing.T) {
	srv := newMockCDPServer(t)
	mgr := NewBrowserManager(srv.srv.URL, true, "none", nil)
	t.Cleanup(mgr.CloseAll)

	disp := NewDispatcher(Config{Browser: mgr})
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-br", AccountKey: "acct-1"}

	if !mgr.Available() {
		t.Fatal("expected BrowserManager.Available() == true")
	}

	// 1. browser_list_pages filters non-page targets.
	rList := disp.Dispatch(ctx, ec, "browser_list_pages", map[string]any{})
	if rList.Data["error"] != nil || rList.Data["total"] != 1 {
		t.Fatalf("browser_list_pages unexpected: %#v", rList.Data)
	}
	outStr := rList.Data["output"].(string)
	if !strings.Contains(outStr, "tab-1") || strings.Contains(outStr, "ui-1") {
		t.Fatalf("expected only page target tab-1, got %q", outStr)
	}

	// 2. browser_new_page validates URL and opens tab-3.
	if rBad := disp.Dispatch(ctx, ec, "browser_new_page", map[string]any{"url": "file:///etc/passwd"}); rBad.Data["error"] == nil {
		t.Fatal("expected non-http scheme rejected")
	}
	rNew := disp.Dispatch(ctx, ec, "browser_new_page", map[string]any{"url": "https://example.org/test"})
	if rNew.Data["error"] != nil || rNew.Data["page_id"] != "tab-3" {
		t.Fatalf("browser_new_page unexpected: %#v", rNew.Data)
	}

	// 3. browser_select_page handles prefixed page_id.
	rSel := disp.Dispatch(ctx, ec, "browser_select_page", map[string]any{"page_id": "user_browser:tab-1"})
	if rSel.Data["error"] != nil || rSel.Data["page_id"] != "tab-1" {
		t.Fatalf("browser_select_page unexpected: %#v", rSel.Data)
	}

	// 4. browser_snapshot & cached slice + stale_snapshot after navigate.
	rSnap := disp.Dispatch(ctx, ec, "browser_snapshot", map[string]any{})
	if rSnap.Data["error"] != nil {
		t.Fatalf("browser_snapshot failed: %#v", rSnap.Data)
	}
	sid, _ := rSnap.Data["snapshot_id"].(string)
	if sid == "" || rSnap.Data["total_lines"] != 3 {
		t.Fatalf("unexpected snapshot metadata: %#v", rSnap.Data)
	}
	rSnapSlice := disp.Dispatch(ctx, ec, "browser_snapshot", map[string]any{"snapshot_id": sid, "start_line": 2, "end_line": 3})
	if rSnapSlice.Data["error"] != nil || !strings.Contains(rSnapSlice.Data["snapshot"].(string), `[b1_2] textbox "Email"`) {
		t.Fatalf("cached snapshot slice failed: %#v", rSnapSlice.Data)
	}
	if rBadCombo := disp.Dispatch(ctx, ec, "browser_snapshot", map[string]any{"snapshot_id": sid, "scope": "full"}); rBadCombo.Data["error"] == nil {
		t.Fatal("expected conflict between snapshot_id and scope")
	}

	// 5. browser_find by="pattern" and by="role".
	rFindPat := disp.Dispatch(ctx, ec, "browser_find", map[string]any{"by": "pattern", "query": "email", "snapshot_id": sid})
	if rFindPat.Data["error"] != nil || rFindPat.Data["match_count"] != 1 {
		t.Fatalf("browser_find by=pattern failed: %#v", rFindPat.Data)
	}
	rFindRole := disp.Dispatch(ctx, ec, "browser_find", map[string]any{"by": "role", "query": "button"})
	if rFindRole.Data["error"] != nil || rFindRole.Data["match_count"] != 1 {
		t.Fatalf("browser_find by=role failed: %#v", rFindRole.Data)
	}

	// 6. browser_scroll + browser_click + browser_fill + browser_fill_form + browser_wait_for.
	rScroll := disp.Dispatch(ctx, ec, "browser_scroll", map[string]any{"direction": "down", "amount": "half", "include_snapshot": true})
	if rScroll.Data["error"] != nil || rScroll.Data["scroll_y"] != 420.0 || rScroll.Data["snapshot"] == nil {
		t.Fatalf("browser_scroll unexpected: %#v", rScroll.Data)
	}
	rClick := disp.Dispatch(ctx, ec, "browser_click", map[string]any{"uid": "b1_3", "double_click": true, "include_snapshot": true})
	if rClick.Data["error"] != nil || rClick.Data["snapshot"] == nil {
		t.Fatalf("browser_click unexpected: %#v", rClick.Data)
	}
	rFill := disp.Dispatch(ctx, ec, "browser_fill", map[string]any{"uid": "b1_2", "value": "alice@example.com"})
	if rFill.Data["error"] != nil || rFill.Data["filled"] != 1 {
		t.Fatalf("browser_fill unexpected: %#v", rFill.Data)
	}
	rFillForm := disp.Dispatch(ctx, ec, "browser_fill_form", map[string]any{
		"elements": []map[string]any{
			{"uid": "b1_2", "value": "bob@example.com"},
		},
		"include_snapshot": true,
	})
	if rFillForm.Data["error"] != nil || rFillForm.Data["filled"] != 1 || rFillForm.Data["snapshot"] == nil {
		t.Fatalf("browser_fill_form unexpected: %#v", rFillForm.Data)
	}
	rWait := disp.Dispatch(ctx, ec, "browser_wait_for", map[string]any{"text": "Welcome", "timeout_ms": 1000})
	if rWait.Data["error"] != nil || rWait.Data["found"] != true {
		t.Fatalf("browser_wait_for unexpected: %#v", rWait.Data)
	}

	// 7. browser_handle_dialog.
	rDlg := disp.Dispatch(ctx, ec, "browser_handle_dialog", map[string]any{"action": "accept", "prompt_text": "yes"})
	if rDlg.Data["error"] != nil || rDlg.Data["handled"] != true {
		t.Fatalf("browser_handle_dialog unexpected: %#v", rDlg.Data)
	}

	// 8. browser_evaluate_script enabled vs disabled.
	rEval := disp.Dispatch(ctx, ec, "browser_evaluate_script", map[string]any{"function": "() => document.title"})
	if rEval.Data["error"] != nil || rEval.Data["result"] != "Evaluated Mock Title" {
		t.Fatalf("browser_evaluate_script unexpected: %#v", rEval.Data)
	}
	mgrNoScript := NewBrowserManager(srv.srv.URL, false, "none", nil)
	t.Cleanup(mgrNoScript.CloseAll)
	dispNoScript := NewDispatcher(Config{Browser: mgrNoScript})
	if rDis := dispNoScript.Dispatch(ctx, ec, "browser_evaluate_script", map[string]any{"function": "() => 1"}); rDis.Data["error"] == nil {
		t.Fatal("expected disabled guard for browser_evaluate_script")
	}

	// 9. browser_navigate invalidates previous snapshot (stale_snapshot).
	rNav := disp.Dispatch(ctx, ec, "browser_navigate", map[string]any{"type": "url", "url": "https://example.com/v2"})
	if rNav.Data["error"] != nil {
		t.Fatalf("browser_navigate url failed: %#v", rNav.Data)
	}
	rStale := disp.Dispatch(ctx, ec, "browser_snapshot", map[string]any{"snapshot_id": sid, "start_line": 1})
	if rStale.Data["extension_error_code"] != "stale_snapshot" {
		t.Fatalf("expected stale_snapshot error code, got %#v", rStale.Data)
	}
	rBack := disp.Dispatch(ctx, ec, "browser_navigate", map[string]any{"type": "back"})
	if rBack.Data["error"] != nil {
		t.Fatalf("browser_navigate back failed: %#v", rBack.Data)
	}
	rReload := disp.Dispatch(ctx, ec, "browser_navigate", map[string]any{"type": "reload", "ignore_cache": true})
	if rReload.Data["error"] != nil {
		t.Fatalf("browser_navigate reload failed: %#v", rReload.Data)
	}
}

func TestCDPDiscoveryDevToolsActivePort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	f := filepath.Join(t.TempDir(), "DevToolsActivePort")
	if err := os.WriteFile(f, []byte(fmt.Sprintf("%d\n/devtools/browser/test-id\n", port)), 0o600); err != nil {
		t.Fatal(err)
	}
	wsURL, err := readDevToolsActivePort(context.Background(), f)
	if err != nil {
		t.Fatalf("readDevToolsActivePort failed: %v", err)
	}
	want := fmt.Sprintf("ws://127.0.0.1:%d/devtools/browser/test-id", port)
	if wsURL != want {
		t.Fatalf("wsURL = %q, want %q", wsURL, want)
	}
}

func TestLiveCDPReadOnlySmoke(t *testing.T) {
	if os.Getenv("GEMINI_LIVE_CDP_SMOKE") != "1" {
		t.Skip("set GEMINI_LIVE_CDP_SMOKE=1 to run read-only live CDP smoke test")
	}
	mgr := NewBrowserManager("", true, "none", nil)
	t.Cleanup(mgr.CloseAll)
	if !mgr.Available() {
		t.Fatal("expected local CDP browser to be reachable")
	}
	res := mgr.ListPages(context.Background(), ExecContext{ChatID: "live-smoke"}, map[string]any{"limit": 10})
	if res.Data["error"] != nil {
		t.Fatalf("live browser_list_pages failed: %#v", res.Data)
	}
	t.Logf("live browser_list_pages total=%v selected=%v", res.Data["total"], res.Data["selected_page_id"])
}

func TestBrowserPolicyGating(t *testing.T) {
	srv := newMockCDPServer(t)
	policyStore, err := NewSandboxPolicyStore(filepath.Join(t.TempDir(), "sandbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewBrowserManager(srv.srv.URL, false, "none", nil)
	mgr.SetPolicy(policyStore)
	mgr.SetForceFlags(false, false)
	t.Cleanup(mgr.CloseAll)

	disp := NewDispatcher(Config{Browser: mgr})
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-policy", AccountKey: "acct-1"}

	// Default off: browser_list_pages and browser_evaluate_script are blocked.
	if mgr.ToolsEnabled() || mgr.ScriptsEnabled() {
		t.Fatalf("expected ToolsEnabled=false and ScriptsEnabled=false by default")
	}
	if r := disp.Dispatch(ctx, ec, "browser_list_pages", nil); r.Data["error"] == nil {
		t.Fatalf("expected browser_list_pages blocked when policy off, got %#v", r.Data)
	}

	// Enable BrowserTools only: list works, script stays blocked.
	tr := true
	if _, err := policyStore.UpdateAll(nil, nil, &tr, nil); err != nil {
		t.Fatal(err)
	}
	if !mgr.ToolsEnabled() || mgr.ScriptsEnabled() {
		t.Fatalf("expected ToolsEnabled=true and ScriptsEnabled=false")
	}
	if r := disp.Dispatch(ctx, ec, "browser_list_pages", nil); r.Data["error"] != nil {
		t.Fatalf("expected browser_list_pages allowed when BrowserTools=true, got %#v", r.Data)
	}
	if r := disp.Dispatch(ctx, ec, "browser_evaluate_script", map[string]any{"function": "() => 1"}); r.Data["error"] == nil {
		t.Fatalf("expected browser_evaluate_script blocked when BrowserScriptTools=false")
	}

	// Enable BrowserScriptTools too: script succeeds.
	if _, err := policyStore.UpdateAll(nil, nil, nil, &tr); err != nil {
		t.Fatal(err)
	}
	if !mgr.ScriptsEnabled() {
		t.Fatalf("expected ScriptsEnabled=true")
	}
	if r := disp.Dispatch(ctx, ec, "browser_evaluate_script", map[string]any{"function": "() => document.title"}); r.Data["error"] != nil {
		t.Fatalf("expected browser_evaluate_script allowed, got %#v", r.Data)
	}
}

func TestBrowserInvalidateProbeCache(t *testing.T) {
	mgr := NewBrowserManager("http://127.0.0.1:1", false, "none", nil)
	mgr.mu.Lock()
	mgr.probeAt = mgr.probeAt.Add(0) // just verify field access
	mgr.probeOK = true
	mgr.mu.Unlock()

	// Seed non-zero probeAt via time.Now() by calling Available() on unreachable port,
	// then mark probeOK=true and ensure InvalidateProbeCache clears both.
	if mgr.Available() {
		t.Fatal("expected Available()=false on closed port")
	}
	mgr.mu.Lock()
	if mgr.probeAt.IsZero() {
		mgr.mu.Unlock()
		t.Fatal("expected probeAt set after Available()")
	}
	mgr.probeOK = true
	mgr.mu.Unlock()

	if !mgr.Available() {
		t.Fatal("expected cached probeOK=true to be returned before invalidation")
	}

	mgr.InvalidateProbeCache()
	mgr.mu.Lock()
	if !mgr.probeAt.IsZero() || mgr.probeOK {
		mgr.mu.Unlock()
		t.Fatalf("expected probeAt zero and probeOK false after InvalidateProbeCache")
	}
	mgr.mu.Unlock()
	if mgr.Available() {
		t.Fatal("expected Available() to re-probe and return false after InvalidateProbeCache")
	}
}
