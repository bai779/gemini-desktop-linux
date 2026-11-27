package cua

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"agy-gemini/internal/tools"
)

func TestCoordConversion(t *testing.T) {
	geo := ScreenGeometry{Width: 1920, Height: 1080}

	px, py := CoordToPixel(0, 0, geo)
	if px != 0 || py != 0 {
		t.Fatalf("origin mismatch: (%d, %d)", px, py)
	}
	px, py = CoordToPixel(999, 999, geo)
	if px != 1919 || py != 1079 {
		t.Fatalf("max corner mismatch: (%d, %d)", px, py)
	}
	px, py = CoordToPixel(500, 500, geo)
	if px != 960 || py != 540 {
		t.Fatalf("center mismatch: got (%d, %d), want (960, 540)", px, py)
	}

	nx, ny := PixelToCoord(960, 540, geo)
	if nx != 500 || ny != 500 {
		t.Fatalf("round-trip PixelToCoord mismatch: got (%d, %d), want (500, 500)", nx, ny)
	}
	// Clamping checks.
	px, py = CoordToPixel(-50, 1500, geo)
	if px != 0 || py != 1079 {
		t.Fatalf("clamping mismatch: got (%d, %d)", px, py)
	}
}

func TestNormalizeKeySym(t *testing.T) {
	cases := map[string]string{
		"Ctrl":      "Control_L",
		"control":   "Control_L",
		"Cmd":       "Super_L",
		"Alt":       "Alt_L",
		"Shift":     "Shift_L",
		"Enter":     "Return",
		"Return":    "Return",
		"BackSpace": "BackSpace",
		"Esc":       "Escape",
		"space":     "space",
		" ":         "space",
		"PageUp":    "Prior",
		"PageDown":  "Next",
		"f12":       "F12",
		"a":         "a",
	}
	for in, want := range cases {
		if got := NormalizeKeySym(in); got != want {
			t.Errorf("NormalizeKeySym(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAllLinuxCUAOpsWithFakeBackend(t *testing.T) {
	fb := NewFakeBackend()
	svc := NewService(fb)
	reg := tools.NewRegistry()
	svc.Register(reg)

	// macOS-only run_applescript must NOT be registered.
	if reg.Has("run_applescript") {
		t.Fatalf("run_applescript must be excluded on Linux")
	}
	// Verify all 24 Linux ops (21 cua_granular + 2 pointer primitives + 1 cua_script).
	expectedOps := []string{
		"click", "double_click", "triple_click", "right_click", "middle_click",
		"mouse_down", "mouse_up", "move", "drag_and_drop", "scroll",
		"type", "press_key", "key_down", "key_up", "hotkey", "wait",
		"take_screenshot", "open_app", "read_screen", "read_som", "click_element",
		"get_clipboard", "set_clipboard", "run_script",
	}
	for _, op := range expectedOps {
		if !reg.Has(op) {
			t.Fatalf("missing expected CUA op %q", op)
		}
	}

	ctx := context.Background()
	tmpDir := t.TempDir()
	allowedDir := filepath.Join(tmpDir, "workspace")
	outsideDir := filepath.Join(tmpDir, "outside")
	_ = os.MkdirAll(allowedDir, 0o755)
	_ = os.MkdirAll(outsideDir, 0o755)

	store, err := tools.NewConnectedFolderStoreWithHome(filepath.Join(tmpDir, "folders.json"), tmpDir)
	if err != nil {
		t.Fatalf("NewConnectedFolderStoreWithHome: %v", err)
	}
	if _, err := store.ConnectGlobal(allowedDir); err != nil {
		t.Fatalf("ConnectGlobal: %v", err)
	}
	ectx := &tools.ExecContext{Folders: store}

	// Pointer operations with normalized 0..999 coordinates.
	if r := reg.Execute(ctx, ectx, "click", map[string]any{"x": 500, "y": 500}); r.IsError || r.Output["pixel_x"] != 960 || r.Output["pixel_y"] != 540 {
		t.Fatalf("click failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "double_click", map[string]any{"x": 100, "y": 200}); r.IsError || r.Output["count"] != 2 {
		t.Fatalf("double_click failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "triple_click", map[string]any{"x": 100, "y": 200}); r.IsError || r.Output["count"] != 3 {
		t.Fatalf("triple_click failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "right_click", map[string]any{"x": 100, "y": 200}); r.IsError || r.Output["button"] != 3 {
		t.Fatalf("right_click failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "middle_click", map[string]any{"x": 100, "y": 200}); r.IsError || r.Output["button"] != 2 {
		t.Fatalf("middle_click failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "mouse_down", map[string]any{"x": 10, "y": 20}); r.IsError {
		t.Fatalf("mouse_down failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "mouse_up", map[string]any{"x": 10, "y": 20}); r.IsError {
		t.Fatalf("mouse_up failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "move", map[string]any{"x": 250, "y": 750}); r.IsError {
		t.Fatalf("move failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "drag_and_drop", map[string]any{"start_x": 100, "start_y": 100, "end_x": 800, "end_y": 800}); r.IsError {
		t.Fatalf("drag_and_drop failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "scroll", map[string]any{"x": 500, "y": 500, "direction": "down", "magnitude_in_wheel_clicks": 5}); r.IsError {
		t.Fatalf("scroll failed: %+v", r)
	}
	// Out-of-range coordinate rejected.
	if r := reg.Execute(ctx, ectx, "click", map[string]any{"x": 1200, "y": 500}); !r.IsError {
		t.Fatalf("expected out-of-range coordinate to fail")
	}

	// Keyboard operations.
	if r := reg.Execute(ctx, ectx, "type", map[string]any{"text": "hello world", "press_enter": true}); r.IsError {
		t.Fatalf("type failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "press_key", map[string]any{"key": "Ctrl"}); r.IsError || r.Output["key"] != "Control_L" {
		t.Fatalf("press_key failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "key_down", map[string]any{"key": "Shift"}); r.IsError || r.Output["key"] != "Shift_L" {
		t.Fatalf("key_down failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "key_up", map[string]any{"key": "Shift"}); r.IsError {
		t.Fatalf("key_up failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "hotkey", map[string]any{"keys": []string{"Ctrl", "c"}}); r.IsError {
		t.Fatalf("hotkey failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "wait", map[string]any{"seconds": 0.01}); r.IsError {
		t.Fatalf("wait failed: %+v", r)
	}

	// Screenshot -> ImageBlob PNG + save_path inside connected folder + reject outside.
	shotPath := filepath.Join(allowedDir, "capture.png")
	shotRes := reg.Execute(ctx, ectx, "take_screenshot", map[string]any{"save_path": shotPath})
	if shotRes.IsError || len(shotRes.Images) != 1 || shotRes.Images[0].MimeType != "image/png" {
		t.Fatalf("take_screenshot failed: %+v", shotRes)
	}
	savedBytes, err := os.ReadFile(shotPath)
	if err != nil || len(savedBytes) != len(fb.ScreenshotPN) {
		t.Fatalf("saved screenshot mismatch: err=%v len=%d", err, len(savedBytes))
	}
	outsideShot := reg.Execute(ctx, ectx, "take_screenshot", map[string]any{"save_path": filepath.Join(outsideDir, "bad.png")})
	if !outsideShot.IsError {
		t.Fatalf("expected save_path outside connected folder to be rejected")
	}

	// open_app
	if r := reg.Execute(ctx, ectx, "open_app", map[string]any{"AppName": "default_web_browser"}); r.IsError {
		t.Fatalf("open_app failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "open_app", map[string]any{"AppName": "ambiguous"}); !r.IsError || !strings.Contains(r.Error, "There are multiple matching apps:") {
		t.Fatalf("expected ambiguous app error, got %+v", r)
	}

	// read_screen, read_som, click_element
	if r := reg.Execute(ctx, ectx, "read_screen", nil); r.IsError || !strings.Contains(r.Output["ui_state"].(string), "Demo App") {
		t.Fatalf("read_screen failed: %+v", r)
	}
	somRes := reg.Execute(ctx, ectx, "read_som", nil)
	if somRes.IsError || somRes.Output["count"] != 2 {
		t.Fatalf("read_som failed: %+v", somRes)
	}
	// Verify canonical Gemini SoM regex format: /^\[(\d+)\]\s+([^:]+):\s*(.*?)\s*@\s*\((-?\d+),\s*(-?\d+)\)\s*$/
	somPattern := regexp.MustCompile(`^\[\d+\]\s+[^:]+:\s*.*?\s*@\s*\(-?\d+,\s*-?\d+\)\s*$`)
	for _, line := range strings.Split(somRes.Output["text"].(string), "\n") {
		if !somPattern.MatchString(line) {
			t.Fatalf("SoM line %q does not match canonical regex", line)
		}
	}
	clickEl := reg.Execute(ctx, ectx, "click_element", map[string]any{"ElementIndex": 1})
	if clickEl.IsError || clickEl.Output["name"] != "Submit" || clickEl.Output["x"] != 500 || clickEl.Output["y"] != 400 {
		t.Fatalf("click_element failed: %+v", clickEl)
	}
	if r := reg.Execute(ctx, ectx, "click_element", map[string]any{"ElementIndex": 99}); !r.IsError {
		t.Fatalf("expected unknown ElementIndex to fail")
	}

	// Clipboard
	if r := reg.Execute(ctx, ectx, "set_clipboard", map[string]any{"Text": "new clip"}); r.IsError {
		t.Fatalf("set_clipboard failed: %+v", r)
	}
	if r := reg.Execute(ctx, ectx, "get_clipboard", nil); r.IsError || r.Output["text"] != "new clip" {
		t.Fatalf("get_clipboard failed: %+v", r)
	}

	// run_script approval gating
	if r := reg.Execute(ctx, ectx, "run_script", map[string]any{"Script": "return 1;"}); !r.IsError {
		t.Fatalf("run_script must fail without Approve func")
	}
	deniedCtx := &tools.ExecContext{
		Approve: func(ctx context.Context, req tools.ApprovalRequest) (bool, error) { return false, nil },
	}
	if r := reg.Execute(ctx, deniedCtx, "run_script", map[string]any{"Script": "return 1;"}); !r.IsError {
		t.Fatalf("run_script must fail when denied")
	}
	approvedCtx := &tools.ExecContext{
		Approve: func(ctx context.Context, req tools.ApprovalRequest) (bool, error) {
			if req.ToolName != "run_script" || req.Kind != "cua_script" {
				t.Errorf("unexpected approval request: %+v", req)
			}
			return true, nil
		},
	}
	if r := reg.Execute(ctx, approvedCtx, "run_script", map[string]any{"Script": "return 'hi';"}); r.IsError || r.Output["result"] != "ok" {
		t.Fatalf("run_script approved failed: %+v", r)
	}
}

type mockCmdCall struct {
	Name  string
	Args  []string
	Stdin string
}

type mockCmdRunner struct {
	available map[string]bool
	calls     []mockCmdCall
	detached  []mockCmdCall
	outputs   map[string][]byte
}

func (m *mockCmdRunner) LookPath(file string) (string, error) {
	if m.available[file] {
		return "/usr/bin/" + file, nil
	}
	return "", errors.New("not found")
}

func (m *mockCmdRunner) Run(ctx context.Context, name string, stdin []byte, args ...string) ([]byte, error) {
	m.calls = append(m.calls, mockCmdCall{Name: name, Args: args, Stdin: string(stdin)})
	key := name
	if len(args) > 0 {
		key = name + " " + args[0]
	}
	if out, ok := m.outputs[key]; ok {
		return out, nil
	}
	if out, ok := m.outputs[name]; ok {
		return out, nil
	}
	return nil, nil
}

func (m *mockCmdRunner) StartDetached(ctx context.Context, name string, args ...string) error {
	m.detached = append(m.detached, mockCmdCall{Name: name, Args: args})
	return nil
}

func TestLinuxBackendWithMockCmdRunner(t *testing.T) {
	desktopDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(desktopDir, "org.xfce.mousepad.desktop"), []byte(
		"[Desktop Entry]\nName=Mousepad\nExec=mousepad %F\n",
	), 0o644)

	mr := &mockCmdRunner{
		available: map[string]bool{
			"xdotool":      true,
			"import":       true,
			"xclip":        true,
			"xdg-settings": true,
			"gtk-launch":   true,
			"uv":           true,
		},
		outputs: map[string][]byte{
			"xdotool getdisplaygeometry": []byte("2560 1440\n"),
			"import":                     []byte("\x89PNG\r\n\x1a\nFAKEPNG"),
			"xclip":                      []byte("copied text"),
			"xdg-settings":               []byte("google-chrome.desktop\n"),
			"uv":                         []byte(`{"elements":[{"index":1,"role":"push button","name":"OK","x":500,"y":500,"width":50,"height":20}]}`),
		},
	}

	lb := &LinuxBackend{
		Runner:      mr,
		DesktopDirs: []string{desktopDir},
		Display:     ":0",
	}
	ctx := context.Background()

	geo, err := lb.ScreenSize(ctx)
	if err != nil || geo.Width != 2560 || geo.Height != 1440 {
		t.Fatalf("ScreenSize failed: %+v %v", geo, err)
	}
	if err := lb.Click(ctx, 100, 200, 1, 2); err != nil {
		t.Fatalf("Click failed: %v", err)
	}
	if err := lb.Scroll(ctx, 100, 200, "down", 4); err != nil {
		t.Fatalf("Scroll failed: %v", err)
	}
	if err := lb.Hotkey(ctx, []string{"Control_L", "v"}); err != nil {
		t.Fatalf("Hotkey failed: %v", err)
	}
	png, err := lb.Screenshot(ctx)
	if err != nil || !strings.HasPrefix(string(png), "\x89PNG") {
		t.Fatalf("Screenshot failed: %v", err)
	}
	if err := lb.SetClipboard(ctx, "hello"); err != nil {
		t.Fatalf("SetClipboard failed: %v", err)
	}
	clip, err := lb.GetClipboard(ctx)
	if err != nil || clip != "copied text" {
		t.Fatalf("GetClipboard failed: %q %v", clip, err)
	}
	app, err := lb.OpenApp(ctx, "Mousepad")
	if err != nil || app != "Mousepad" {
		t.Fatalf("OpenApp .desktop failed: %q %v", app, err)
	}
	browserApp, err := lb.OpenApp(ctx, "default_web_browser")
	if err != nil || browserApp != "google-chrome.desktop" {
		t.Fatalf("OpenApp default_web_browser failed: %q %v", browserApp, err)
	}
	elems, err := lb.ReadSOM(ctx)
	if err != nil || len(elems) != 1 || elems[0].Name != "OK" {
		t.Fatalf("ReadSOM failed: %+v %v", elems, err)
	}
}

func TestRunScriptNodeBridgeOffline(t *testing.T) {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	fb := NewFakeBackend()
	svc := NewService(fb)

	script := `
const app = await cua.openApp("Notes");
const btn = await app.findOne("Submit", {role: "button"});
await btn.click();
await cua.type("hello", {pressEnter: true});
return "script-done";
`
	res, err := runNodeBridge(context.Background(), nodePath, script, svc)
	if err != nil {
		t.Fatalf("runNodeBridge failed: %v", err)
	}
	if res.Value != "script-done" {
		t.Fatalf("unexpected script return value: %v", res.Value)
	}
	if !strings.Contains(res.UIState, "Demo App") {
		t.Fatalf("expected ui_state attached, got %q", res.UIState)
	}
	// Verify open_app, read_som, click, and type were invoked on FakeBackend.
	actions := fb.RecordedActions()
	seen := map[string]bool{}
	for _, a := range actions {
		seen[a.Op] = true
	}
	for _, need := range []string{"open_app", "read_som", "click", "type"} {
		if !seen[need] {
			t.Fatalf("expected bridge to invoke %q on FakeBackend; actions=%+v", need, actions)
		}
	}
}
