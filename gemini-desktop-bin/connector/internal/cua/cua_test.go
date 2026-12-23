package cua

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"gemini-connector/internal/proto"
)

type fakeBackend struct {
	mu           sync.Mutex
	bounds       image.Rectangle
	img          *image.RGBA
	activeWin    WindowInfo
	activeErr    error
	winAt        map[image.Point]WindowInfo
	winAtErr     error
	locked       bool
	selfPIDs     map[int]bool
	ops          []string
	heldKeys     []KeySpec
	lastText     string
	lastHotkey   []KeySpec
	lastLaunch   string
	launchErr    error
	lastScroll   ScrollDirection
	lastClicks   int
	lastClickBtn MouseButton
	lastRepeats  int
	lastCoords   [4]int
}

func newFakeBackend(w, h int) *fakeBackend {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 128, A: 255})
		}
	}
	return &fakeBackend{
		bounds:   image.Rect(0, 0, w, h),
		img:      img,
		selfPIDs: map[int]bool{9999: true},
		activeWin: WindowInfo{
			AppName: "firefox",
			ExePath: "/usr/bin/firefox",
			Class:   "firefox",
			Title:   "Mozilla Firefox",
			PID:     1234,
			Rect:    image.Rect(0, 0, w, h),
		},
	}
}

func (f *fakeBackend) Name() string { return "fake" }
func (f *fakeBackend) Capture(_ context.Context) (CaptureData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return CaptureData{Image: f.img, Bounds: f.bounds, ActiveApp: f.activeWin.AppName, ActiveTitle: f.activeWin.Title}, nil
}
func (f *fakeBackend) ActiveWindow(_ context.Context) (WindowInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.activeErr != nil {
		return WindowInfo{}, f.activeErr
	}
	return f.activeWin, nil
}
func (f *fakeBackend) WindowAt(_ context.Context, px, py int) (WindowInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.winAtErr != nil {
		return WindowInfo{}, f.winAtErr
	}
	if w, ok := f.winAt[image.Pt(px, py)]; ok {
		return w, nil
	}
	return f.activeWin, nil
}
func (f *fakeBackend) CheckScreenLocked(_ context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.locked, nil
}
func (f *fakeBackend) Click(_ context.Context, normX, normY int, btn MouseButton, repeats int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "click")
	f.lastCoords[0], f.lastCoords[1] = normX, normY
	f.lastClickBtn, f.lastRepeats = btn, repeats
	return nil
}
func (f *fakeBackend) Move(_ context.Context, normX, normY int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "move")
	f.lastCoords[0], f.lastCoords[1] = normX, normY
	return nil
}
func (f *fakeBackend) Drag(_ context.Context, sx, sy, ex, ey int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "drag")
	f.lastCoords = [4]int{sx, sy, ex, ey}
	return nil
}
func (f *fakeBackend) Scroll(_ context.Context, normX, normY int, dir ScrollDirection, clicks int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "scroll")
	f.lastCoords[0], f.lastCoords[1] = normX, normY
	f.lastScroll, f.lastClicks = dir, clicks
	return nil
}
func (f *fakeBackend) TypeText(_ context.Context, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "type")
	f.lastText = text
	return nil
}
func (f *fakeBackend) KeyEvent(_ context.Context, key KeySpec, down, up bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	tag := "key"
	if down && !up {
		tag = "key_down:" + key.Canonical
		f.heldKeys = append(f.heldKeys, key)
	} else if !down && up {
		tag = "key_up:" + key.Canonical
	} else {
		tag = "press:" + key.Canonical
	}
	f.ops = append(f.ops, tag)
	return nil
}
func (f *fakeBackend) Hotkey(_ context.Context, keys []KeySpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "hotkey")
	f.lastHotkey = append([]KeySpec(nil), keys...)
	return nil
}
func (f *fakeBackend) LaunchApp(_ context.Context, appName string) (WindowInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "launch:"+appName)
	f.lastLaunch = appName
	if f.launchErr != nil {
		return WindowInfo{}, f.launchErr
	}
	return WindowInfo{AppName: appName, Title: appName + " Window"}, nil
}
func (f *fakeBackend) UserIdle(_ context.Context) (time.Duration, error) { return time.Second, nil }
func (f *fakeBackend) SelfPIDs() map[int]bool                           { return f.selfPIDs }
func (f *fakeBackend) Close() error                                     { return nil }

func TestDenormalizeAndClamp(t *testing.T) {
	rect := image.Rect(100, 50, 1380, 770) // 1280x720
	x, y := Denormalize(0, 0, rect)
	if x != 100 || y != 50 {
		t.Fatalf("origin mismatch: (%d,%d)", x, y)
	}
	x, y = Denormalize(-10, 1500, rect)
	if x != 100 || y != 769 {
		t.Fatalf("clamp mismatch: (%d,%d)", x, y)
	}
	x, y = Denormalize(500, 500, rect)
	if x != 100+(500*1280+500)/1000 || y != 50+(500*720+500)/1000 {
		t.Fatalf("midpoint mismatch: (%d,%d)", x, y)
	}
	x, y = Denormalize(999, 999, rect)
	if x != 1379 || y != 769 {
		t.Fatalf("max corner mismatch: (%d,%d)", x, y)
	}
}

func TestEncodeScreenCaptureDownscalesTo1024(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	enc, err := EncodeScreenCapture(src, DefaultMaxScreenshotWidth)
	if err != nil {
		t.Fatalf("EncodeScreenCapture: %v", err)
	}
	if enc.Width != 1024 || enc.Height != 576 {
		t.Fatalf("got %dx%d, want 1024x576", enc.Width, enc.Height)
	}
	if len(enc.JPEG) < 2 || enc.JPEG[0] != 0xff || enc.JPEG[1] != 0xd8 {
		t.Fatalf("output is not valid JPEG header: %x", enc.JPEG[:min(4, len(enc.JPEG))])
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(enc.JPEG))
	if err != nil || cfg.Width != 1024 || cfg.Height != 576 {
		t.Fatalf("decoded JPEG mismatch: %dx%d err=%v", cfg.Width, cfg.Height, err)
	}
}

func TestToolNameNormalization(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"click", "click", true},
		{"  CLIENT:Double_Click ", "double_click", true},
		{"foo:bar:take_screenshot", "take_screenshot", true},
		{"bundled_mcp__click", "bundled_mcp__click", false},
		{"custom_local_mcp__type", "custom_local_mcp__type", false},
		{"unknown_tool", "unknown_tool", false},
	}
	for _, tc := range cases {
		if got := NormalizeToolName(tc.in); got != tc.want {
			t.Fatalf("NormalizeToolName(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if got := IsToolName(tc.in); got != tc.ok {
			t.Fatalf("IsToolName(%q) = %v, want %v", tc.in, got, tc.ok)
		}
	}
}

func TestAll16ToolsViaDispatcher(t *testing.T) {
	fb := newFakeBackend(1280, 720)
	d := NewDispatcher(fb, nil)
	d.SetSettleDelay(0)
	ctx := context.Background()

	checkOK := func(name string, args map[string]any) map[string]any {
		t.Helper()
		res := d.Execute(ctx, name, args)
		if res["success"] != "true" || res["platform"] != "linux" {
			t.Fatalf("%s failed: %#v", name, res)
		}
		img, ok := res["screenshot"].(*proto.RobinImage)
		if !ok || img == nil || img.WidthPx != 1024 || img.HeightPx != 576 || img.Value == nil || len(img.Value.Content) == 0 {
			t.Fatalf("%s missing valid RobinImage screenshot: %#v", name, res["screenshot"])
		}
		return res
	}

	checkOK("click", map[string]any{"x": 100.0, "y": 200.0, "button": "right", "repeats": 2.0})
	if fb.lastClickBtn != ButtonRight || fb.lastRepeats != 2 {
		t.Fatalf("click mismatch: btn=%v repeats=%d", fb.lastClickBtn, fb.lastRepeats)
	}
	checkOK("double_click", map[string]any{"x": 100.0, "y": 200.0})
	checkOK("triple_click", map[string]any{"x": 100.0, "y": 200.0})
	checkOK("right_click", map[string]any{"x": 100.0, "y": 200.0})
	checkOK("middle_click", map[string]any{"x": 100.0, "y": 200.0})
	checkOK("move", map[string]any{"x": 300.0, "y": 400.0})
	checkOK("drag_and_drop", map[string]any{"start_x": 10.0, "start_y": 20.0, "end_x": 500.0, "end_y": 600.0})
	checkOK("scroll", map[string]any{"x": 500.0, "y": 500.0, "direction": "down", "magnitude_in_wheel_clicks": 5.0})
	if fb.lastScroll != ScrollDown || fb.lastClicks != 5 {
		t.Fatalf("scroll mismatch: dir=%v clicks=%d", fb.lastScroll, fb.lastClicks)
	}
	rType := checkOK("type", map[string]any{"text": "hello\r\nworld", "press_enter": true})
	if fb.lastText != "hello\nworld" || rType["length"] != "11" {
		t.Fatalf("type mismatch: text=%q len=%v", fb.lastText, rType["length"])
	}
	checkOK("press_key", map[string]any{"key": "return"})
	checkOK("key_down", map[string]any{"key": "shift"})
	checkOK("key_up", map[string]any{"key": "shift"})
	rHK := checkOK("hotkey", map[string]any{"keys": []any{"cmd", "c"}})
	if rHK["keys"] != "ctrl+c" || !strings.Contains(rHK["key_mapping_note"].(string), "cmd") {
		t.Fatalf("hotkey cmd->ctrl mismatch: %#v", rHK)
	}
	rWait := checkOK("wait", map[string]any{"seconds": 0.01})
	if rWait["seconds"] != "0.01" {
		t.Fatalf("wait mismatch: %#v", rWait)
	}
	rShot := checkOK("take_screenshot", map[string]any{"deliverable": true})
	if rShot["deliverable"] != "true" {
		t.Fatalf("take_screenshot deliverable mismatch: %#v", rShot)
	}
	rApp := checkOK("open_app", map[string]any{"AppName": "firefox"})
	if rApp["app_name"] != "firefox" {
		t.Fatalf("open_app mismatch: %#v", rApp)
	}

	// Reject button/repeats override on specialized click tools.
	if res := d.Execute(ctx, "double_click", map[string]any{"x": 10.0, "y": 10.0, "button": "right"}); res["error_code"] != ErrCodeInvalidParams {
		t.Fatalf("expected INVALID_PARAMS for double_click button override, got %#v", res)
	}
	// Reject save_path on take_screenshot.
	if res := d.Execute(ctx, "take_screenshot", map[string]any{"save_path": "/tmp/a.png"}); res["error_code"] != ErrCodeUnknownOperation {
		t.Fatalf("expected UNKNOWN_OPERATION for save_path, got %#v", res)
	}
}

func TestWaitInterruptionAndHeldKeyRelease(t *testing.T) {
	fb := newFakeBackend(800, 600)
	d := NewDispatcher(fb, nil)
	d.SetSettleDelay(0)

	if res := d.Execute(context.Background(), "key_down", map[string]any{"key": "ctrl"}); res["success"] != "true" {
		t.Fatalf("key_down failed: %#v", res)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan map[string]any, 1)
	go func() {
		done <- d.Execute(ctx, "wait", map[string]any{"seconds": 20.0})
	}()
	time.Sleep(40 * time.Millisecond)
	cancel()

	select {
	case res := <-done:
		if res["success"] != "false" || res["error_code"] != ErrCodeUserStopped {
			t.Fatalf("expected USER_STOPPED on cancel, got %#v", res)
		}
		if _, hasShot := res["screenshot"]; hasShot {
			t.Fatalf("stop error must not include screenshot")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wait did not abort promptly on context cancel")
	}

	fb.mu.Lock()
	defer fb.mu.Unlock()
	foundRelease := false
	for _, op := range fb.ops {
		if op == "key_up:ctrl" {
			foundRelease = true
		}
	}
	if !foundRelease {
		t.Fatalf("expected held ctrl key to be released on cancel, ops=%v", fb.ops)
	}
}

func TestSafetyPoliciesAndWaylandUnavailableWindow(t *testing.T) {
	fb := newFakeBackend(1280, 720)
	d := NewDispatcher(fb, nil)
	d.SetSettleDelay(0)
	ctx := context.Background()

	// Screen locked blocks action with no screenshot.
	fb.locked = true
	if res := d.Execute(ctx, "click", map[string]any{"x": 100.0, "y": 100.0}); res["error_code"] != ErrCodeSecurityBlocked || res["screenshot"] != nil {
		t.Fatalf("locked screen should block without screenshot: %#v", res)
	}
	fb.locked = false

	// Blocked windows: self PID, password manager, polkit, DevTools, terminal.
	blockedWins := []WindowInfo{
		{PID: 9999, AppName: "gemini", Title: "Gemini"},
		{PID: 500, AppName: "keepassxc", ExePath: "/usr/bin/keepassxc", Title: "KeePassXC"},
		{PID: 501, AppName: "polkit-gnome-authentication-agent-1", Title: "Authenticate"},
		{PID: 502, AppName: "chromium", Class: "devtools", Title: "DevTools - example.com"},
		{PID: 503, AppName: "xfce4-terminal", ExePath: "/usr/bin/xfce4-terminal", Title: "Terminal"},
	}
	for _, w := range blockedWins {
		if err := CheckWindowAllowed(w, fb.selfPIDs); err == nil {
			t.Fatalf("expected window %+v to be blocked", w)
		}
	}

	// Wayland ErrWindowInfoUnavailable allows click/type when compositor withholds window metadata.
	fb.activeErr = ErrWindowInfoUnavailable
	fb.winAtErr = ErrWindowInfoUnavailable
	if res := d.Execute(ctx, "click", map[string]any{"x": 50.0, "y": 50.0}); res["success"] != "true" {
		t.Fatalf("ErrWindowInfoUnavailable should allow click on Wayland, got %#v", res)
	}
	if res := d.Execute(ctx, "type", map[string]any{"text": "safe text"}); res["success"] != "true" {
		t.Fatalf("ErrWindowInfoUnavailable should allow type on Wayland, got %#v", res)
	}

	// Blocked hotkeys.
	for _, hk := range [][]string{{"ctrl", "alt", "delete"}, {"ctrl", "alt", "backspace"}, {"ctrl", "alt", "f2"}, {"alt", "tab"}, {"alt", "escape"}, {"super", "l"}} {
		specs, _, err := ParseKeyList(hk)
		if err != nil {
			t.Fatalf("ParseKeyList(%v): %v", hk, err)
		}
		if err := CheckHotkeyAllowed(specs); err == nil {
			t.Fatalf("expected hotkey %v to be blocked", hk)
		}
	}

	// Blocked typed text.
	for _, bad := range []string{"javascript:alert(1)", "file:///etc/passwd", "  d a t a :text/html,hi", "hello\x07world", "chrome://settings"} {
		if err := CheckTypedTextAllowed(bad); err == nil {
			t.Fatalf("expected typed text %q to be blocked", bad)
		}
	}
	// Allowed normal text.
	if err := CheckTypedTextAllowed("hello https://example.com\nline 2\t中文"); err != nil {
		t.Fatalf("normal text unexpectedly blocked: %v", err)
	}

	// Blocked open_app targets.
	for _, bad := range []string{"sudo", "bash", "/usr/bin/pkexec", "xfce4-terminal", "keepassxc", "firefox --incognito", "https://example.com", "../bin/foo"} {
		if err := CheckAppNameAllowed(bad); err == nil {
			t.Fatalf("expected AppName %q to be blocked", bad)
		}
	}
}

func TestReadNextJPEGFrameAndPortalResponse(t *testing.T) {
	img1 := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img2 := image.NewRGBA(image.Rect(0, 0, 24, 12))
	var stream bytes.Buffer
	if err := jpeg.Encode(&stream, img1, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&stream, img2, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(&stream)
	f1, err := readNextJPEGFrame(br)
	if err != nil {
		t.Fatalf("frame 1: %v", err)
	}
	c1, err := jpeg.DecodeConfig(bytes.NewReader(f1))
	if err != nil || c1.Width != 16 || c1.Height != 16 {
		t.Fatalf("frame 1 dims %dx%d err=%v", c1.Width, c1.Height, err)
	}
	f2, err := readNextJPEGFrame(br)
	if err != nil {
		t.Fatalf("frame 2: %v", err)
	}
	c2, err := jpeg.DecodeConfig(bytes.NewReader(f2))
	if err != nil || c2.Width != 24 || c2.Height != 12 {
		t.Fatalf("frame 2 dims %dx%d err=%v", c2.Width, c2.Height, err)
	}

	// Portal D-Bus Response decoding.
	code, res, err := decodePortalResponse([]any{uint32(0), map[string]dbus.Variant{"restore_token": dbus.MakeVariant("tok-xyz")}})
	if err != nil || code != 0 || res["restore_token"].Value().(string) != "tok-xyz" {
		t.Fatalf("unexpected portal response decode: code=%d res=%v err=%v", code, res, err)
	}
	if _, _, err := decodePortalResponse(nil); err == nil {
		t.Fatal("expected error for empty Response body")
	}
}

func TestDesktopFileParsingAndLookup(t *testing.T) {
	dir := t.TempDir()
	desk := `[Desktop Entry]
Type=Application
Name=My Editor
Exec=/usr/bin/myeditor --new-window %U
Terminal=false
`
	termDesk := `[Desktop Entry]
Type=Application
Name=My Term
Exec=/usr/bin/myterm
Terminal=true
`
	if err := os.WriteFile(filepath.Join(dir, "org.example.myeditor.desktop"), []byte(desk), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "myterm.desktop"), []byte(termDesk), 0o644); err != nil {
		t.Fatal(err)
	}
	argv, ent, err := findDesktopApp("my editor", []string{dir})
	if err != nil {
		t.Fatalf("findDesktopApp: %v", err)
	}
	if ent.Name != "My Editor" || len(argv) != 2 || argv[0] != "/usr/bin/myeditor" || argv[1] != "--new-window" {
		t.Fatalf("unexpected desktop lookup: argv=%v ent=%+v", argv, ent)
	}
	if _, _, err := findDesktopApp("my term", []string{dir}); err == nil {
		t.Fatal("expected Terminal=true desktop entry to be refused")
	} else {
		var pe *PolicyError
		if !errors.As(err, &pe) || pe.Code != ErrCodeSecurityBlocked {
			t.Fatalf("expected SECURITY_BLOCKED for Terminal=true app, got %v", err)
		}
	}
}

func TestKeyLookupAndUnicodeKeysym(t *testing.T) {
	if sym := RuneToXKBKeysym('中'); sym != (0x01000000 | uint32('中')) {
		t.Fatalf("RuneToXKBKeysym('中') = %#x", sym)
	}
	spec, mc, err := LookupKey("command")
	if err != nil || !mc || spec.Canonical != "ctrl" || spec.EvdevCode != evdevKeyLeftCtrl {
		t.Fatalf("command lookup mismatch: spec=%+v mc=%v err=%v", spec, mc, err)
	}
	spec, mc, err = LookupKey("Enter")
	if err != nil || mc || spec.XKBKeysym != 0xff0d || spec.EvdevCode != evdevKeyEnter {
		t.Fatalf("Enter lookup mismatch: spec=%+v err=%v", spec, err)
	}
}
