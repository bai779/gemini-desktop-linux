package cua

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log"
	"os"
	"os/exec"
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
	captureCount int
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
	lastClickBtn  MouseButton
	lastRepeats   int
	lastCoords    [4]int
	clipboardText string
	openedFiles   []string
	mouseEvents   []string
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
func (f *fakeBackend) ScreenBounds(_ context.Context) (image.Rectangle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bounds, nil
}
func (f *fakeBackend) Capture(_ context.Context) (CaptureData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.captureCount++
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
	checkOK("open_app", map[string]any{"AppName": "firefox"})
	if rApp := d.Execute(ctx, "open_app", map[string]any{"AppName": "firefox"}); rApp["app_name"] != "firefox" {
		t.Fatalf("open_app mismatch: %#v", rApp)
	}

	// Verify pointer actions only capture once (post-action screenshot), using ScreenBounds for policy checks.
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"click", map[string]any{"x": 100.0, "y": 200.0}},
		{"move", map[string]any{"x": 300.0, "y": 400.0}},
		{"drag_and_drop", map[string]any{"start_x": 10.0, "start_y": 20.0, "end_x": 500.0, "end_y": 600.0}},
		{"scroll", map[string]any{"x": 500.0, "y": 500.0, "direction": "down", "magnitude_in_wheel_clicks": 2.0}},
	} {
		fb.mu.Lock()
		before := fb.captureCount
		fb.mu.Unlock()
		checkOK(tc.name, tc.args)
		fb.mu.Lock()
		delta := fb.captureCount - before
		fb.mu.Unlock()
		if delta != 1 {
			t.Fatalf("%s invoked Capture %d times, want 1", tc.name, delta)
		}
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
	for _, bad := range []string{"sudo", "bash", "/usr/bin/pkexec", "xfce4-terminal", "keepassxc", "firefox --incognito", "-e", "foo -e", "-", "- foo", "foo -", "https://example.com", "../bin/foo"} {
		if err := CheckAppNameAllowed(bad); err == nil {
			t.Fatalf("expected AppName %q to be blocked", bad)
		}
	}
	// Allowed window titles with standalone infix "-".
	for _, okName := range []string{"next - Thunar", "README.md - Visual Studio Code", "Thunar"} {
		if err := CheckAppNameAllowed(okName); err != nil {
			t.Fatalf("expected AppName %q to be allowed, got %v", okName, err)
		}
	}

	// Panel refusal guides caller to open_app; self-PID refusal includes window details.
	if err := CheckWindowAllowed(WindowInfo{PID: 504, AppName: "xfce4-panel", Class: "xfce4-panel", Title: "xfce4-panel"}, fb.selfPIDs); err == nil || !strings.Contains(err.Error(), "open_app") {
		t.Fatalf("expected panel refusal mentioning open_app, got %v", err)
	}
	if err := CheckWindowAllowed(WindowInfo{PID: 123, AppName: "custom-bar", IsDock: true, Title: "Bar"}, fb.selfPIDs); err == nil || !strings.Contains(err.Error(), "open_app") {
		t.Fatalf("expected dock refusal mentioning open_app, got %v", err)
	}
	if err := CheckWindowAllowed(WindowInfo{PID: 9999, AppName: "electron", Title: "Gemini"}, fb.selfPIDs); err == nil || !strings.Contains(err.Error(), "Gemini") || !strings.Contains(err.Error(), "electron") {
		t.Fatalf("expected self-PID refusal with window details, got %v", err)
	}
	// wlroots Wayland self-window protection when PID is 0.
	if err := CheckWindowAllowed(WindowInfo{PID: 0, AppName: "com.google.Gemini", Title: "Gemini"}, fb.selfPIDs); err == nil || !strings.Contains(err.Error(), "own process window") {
		t.Fatalf("expected wlroots self-window refusal for com.google.Gemini, got %v", err)
	}
	// Tightened title markers allow normal docs while still blocking auth/DevTools dialogs.
	for _, allowed := range []WindowInfo{
		{PID: 123, AppName: "firefox", Title: "How to authenticate with OAuth - Firefox"},
		{PID: 123, AppName: "firefox", Title: "Chrome Developer Tools Guide - Firefox"},
	} {
		if err := CheckWindowAllowed(allowed, fb.selfPIDs); err != nil {
			t.Fatalf("expected normal page %q allowed, got %v", allowed.Title, err)
		}
	}
	for _, blocked := range []WindowInfo{
		{PID: 123, AppName: "polkit", Title: "Authenticate"},
		{PID: 123, AppName: "chromium", Title: "DevTools - example.com"},
		{PID: 123, AppName: "chromium", Title: "Developer Tools - example.com"},
	} {
		if err := CheckWindowAllowed(blocked, fb.selfPIDs); err == nil {
			t.Fatalf("expected protected window %q blocked", blocked.Title)
		}
	}
	// CheckWindowQueryAllowed permits title punctuation while still blocking dangerous binaries.
	for _, qOK := range []string{"What is X? - Chromium", "foo | bar - Firefox"} {
		if err := CheckWindowQueryAllowed(qOK); err != nil {
			t.Fatalf("expected query %q allowed, got %v", qOK, err)
		}
	}
	for _, qBad := range []string{"sudo", "keepassxc", "xfce4-terminal"} {
		if err := CheckWindowQueryAllowed(qBad); err == nil {
			t.Fatalf("expected query %q blocked", qBad)
		}
	}
}

func TestCollectSelfPIDsExcludesExternalChild(t *testing.T) {
	// Spawn an external child whose /proc/<pid>/exe differs from the test binary.
	cmd := exec.Command("sh", "-c", "sleep 5")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start external child: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	self := collectSelfPIDs(os.Getpid())
	if !self[os.Getpid()] {
		t.Fatalf("expected current PID %d in selfPIDs", os.Getpid())
	}
	if self[cmd.Process.Pid] {
		t.Fatalf("external child PID %d must not be in selfPIDs", cmd.Process.Pid)
	}
}

func TestFindBestMatchingWindowPriority(t *testing.T) {
	selfPIDs := map[int]bool{9999: true}
	wins := []WindowInfo{
		{ID: 1, PID: 9999, AppName: "electron", Title: "next - Thunar"},
		{ID: 2, PID: 100, AppName: "xfce4-panel", Title: "xfce4-panel"},
		{ID: 3, PID: 200, AppName: "thunar", Class: "Thunar", Title: "Downloads - Thunar"},
		{ID: 4, PID: 200, AppName: "thunar", Class: "Thunar", Title: "next - Thunar"},
		{ID: 5, PID: 300, AppName: "firefox", Class: "firefox", Title: "next docs - Mozilla Firefox"},
	}
	// Exact title wins over earlier substring matches; self/panel skipped.
	got, ok := findBestMatchingWindow("next - Thunar", nil, wins, selfPIDs)
	if !ok || got.ID != 4 {
		t.Fatalf("expected exact title match ID 4, got ok=%v win=%+v", ok, got)
	}
	// Substring in title beats app/class match.
	got, ok = findBestMatchingWindow("next docs", nil, wins, selfPIDs)
	if !ok || got.ID != 5 {
		t.Fatalf("expected title substring match ID 5, got ok=%v win=%+v", ok, got)
	}
	// App/class match returns top-most allowed matching window.
	got, ok = findBestMatchingWindow("Thunar", nil, wins, selfPIDs)
	if !ok || got.ID != 3 {
		t.Fatalf("expected app match ID 3, got ok=%v win=%+v", ok, got)
	}
	// Multi-word query matches across title + app.
	got, ok = findBestMatchingWindow("downloads thunar", nil, wins, selfPIDs)
	if !ok || got.ID != 3 {
		t.Fatalf("expected multi-word match ID 3, got ok=%v win=%+v", ok, got)
	}
	// Exact app/class match beats browser tab mentioning app name in title.
	mixedWins := []WindowInfo{
		{ID: 10, PID: 300, AppName: "chrome", Class: "google-chrome", Title: "Install Thunar on Arch - Google Chrome"},
		{ID: 11, PID: 300, AppName: "chrome", Class: "google-chrome", Title: "nautilus bug - Chrome"},
		{ID: 12, PID: 400, AppName: "thunar", Class: "Thunar", Title: "Downloads - Thunar"},
		{ID: 13, PID: 401, AppName: "nautilus", Class: "org.gnome.Nautilus", Title: "Home"},
	}
	got, ok = findBestMatchingWindow("Thunar", nil, mixedWins, selfPIDs)
	if !ok || got.ID != 12 {
		t.Fatalf("expected Thunar app window ID 12 over browser tab, got ok=%v win=%+v", ok, got)
	}
	got, ok = findBestMatchingWindow("nautilus", nil, mixedWins, selfPIDs)
	if !ok || got.ID != 13 {
		t.Fatalf("expected nautilus app window ID 13 over browser tab, got ok=%v win=%+v", ok, got)
	}
	// windowKey handles both numeric ID and Hyprland NativeRef.
	if windowKey(WindowInfo{ID: 42}) != "id:42" || windowKey(WindowInfo{NativeRef: "0xdeadbeef"}) != "ref:0xdeadbeef" {
		t.Fatalf("unexpected windowKey output")
	}
}

type mockSwitcher struct {
	wins        []WindowInfo
	listErr     error
	activateErr error
	activated   []WindowInfo
	selfPIDs    map[int]bool
	onActivate  func(WindowInfo)
}

func (m *mockSwitcher) ListWindows(_ context.Context) ([]WindowInfo, error) {
	return m.wins, m.listErr
}

func (m *mockSwitcher) ActivateWindow(_ context.Context, win WindowInfo) error {
	m.activated = append(m.activated, win)
	if m.activateErr != nil {
		return m.activateErr
	}
	if m.onActivate != nil {
		m.onActivate(win)
	}
	return nil
}

func (m *mockSwitcher) SelfPIDs() map[int]bool { return m.selfPIDs }

func TestLaunchLinuxAppFocusesExistingAndUsesHomeDir(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	appsDir := filepath.Join(tmp, "applications")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cwdOut := filepath.Join(tmp, "spawn-cwd.txt")
	script := filepath.Join(tmp, "dummy-app.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\npwd > "+cwdOut+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	desk := "[Desktop Entry]\nType=Application\nName=DummyApp\nExec=" + script + "\nTerminal=false\n"
	if err := os.WriteFile(filepath.Join(appsDir, "dummyapp.desktop"), []byte(desk), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", tmp)
	t.Setenv("XDG_DATA_DIRS", "")

	// 1. Existing matching window is activated without spawning.
	active := WindowInfo{ID: 1, PID: 9999, AppName: "electron", Title: "Gemini"}
	sw := &mockSwitcher{
		selfPIDs: map[int]bool{9999: true},
		wins: []WindowInfo{
			active,
			{ID: 42, PID: 200, AppName: "thunar", Class: "Thunar", Title: "next - Thunar"},
		},
		onActivate: func(w WindowInfo) { active = w },
	}
	got, err := launchLinuxApp(ctx, "next - Thunar", func(context.Context) (WindowInfo, error) { return active, nil }, sw)
	if err != nil {
		t.Fatalf("expected existing window activation, got err: %v", err)
	}
	if got.ID != 42 || len(sw.activated) != 1 || sw.activated[0].ID != 42 {
		t.Fatalf("unexpected activated window: got=%+v activated=%+v", got, sw.activated)
	}
	if _, serr := os.Stat(cwdOut); serr == nil {
		t.Fatal("must not spawn new process when existing window matches")
	}

	// 2. Activation failure returns error rather than spawning duplicate.
	swFail := &mockSwitcher{
		selfPIDs:    map[int]bool{9999: true},
		wins:        []WindowInfo{{ID: 42, PID: 200, AppName: "dummyapp", Title: "DummyApp"}},
		activateErr: errors.New("wm refused"),
	}
	if _, err := launchLinuxApp(ctx, "DummyApp", nil, swFail); err == nil || !strings.Contains(err.Error(), "wm refused") {
		t.Fatalf("expected activation error, got %v", err)
	}
	if _, serr := os.Stat(cwdOut); serr == nil {
		t.Fatal("must not spawn duplicate process when activation fails")
	}

	// 2b. Existing window with title punctuation (?, |) activates cleanly; flag launch still rejected when unmatched.
	swPunct := &mockSwitcher{
		selfPIDs: map[int]bool{9999: true},
		wins:     []WindowInfo{{ID: 55, PID: 300, AppName: "chromium", Title: "What is X? - Chromium"}},
	}
	gotPunct, err := launchLinuxApp(ctx, "What is X? - Chromium", nil, swPunct)
	if err != nil || gotPunct.ID != 55 {
		t.Fatalf("expected punctuated window title activation ID 55, got %+v err=%v", gotPunct, err)
	}
	if _, err := launchLinuxApp(ctx, "firefox --incognito", nil, &mockSwitcher{selfPIDs: map[int]bool{9999: true}}); err == nil || !strings.Contains(err.Error(), "flags") {
		t.Fatalf("expected strict flag rejection when unmatched, got %v", err)
	}

	// 3. Spawning uses user home dir as cmd.Dir and errors if focus stays stuck on selfPIDs.
	stuckSelf := WindowInfo{ID: 1, PID: 9999, AppName: "electron", Title: "Gemini"}
	swEmpty := &mockSwitcher{selfPIDs: map[int]bool{9999: true}, wins: []WindowInfo{stuckSelf}}
	shortCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	_, err = launchLinuxApp(shortCtx, "DummyApp", func(context.Context) (WindowInfo, error) { return stuckSelf, nil }, swEmpty)
	if err == nil || !strings.Contains(err.Error(), "focus remained") {
		t.Fatalf("expected focus-stuck error, got %v", err)
	}
	// Wait briefly for wrapper script to finish writing pwd.
	deadline := time.Now().Add(2 * time.Second)
	var raw []byte
	for time.Now().Before(deadline) {
		raw, err = os.ReadFile(cwdOut)
		if err == nil && len(bytes.TrimSpace(raw)) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("expected spawned app to record cwd: %v", err)
	}
	if gotCwd, wantCwd := strings.TrimSpace(string(raw)), userHomeOrRoot(); gotCwd != wantCwd {
		t.Fatalf("spawned cwd = %q, want %q", gotCwd, wantCwd)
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
	t.Setenv("LC_ALL", "zh_CN.UTF-8")
	dir := t.TempDir()
	desk := `[Desktop Entry]
Type=Application
Name=My Editor
Name[zh_CN]=我的编辑器
GenericName=Code Editor
StartupWMClass=my-editor-wm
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
	for _, q := range []string{"my editor", "我的编辑器", "Code Editor", "my-editor-wm"} {
		argv, ent, err := findDesktopApp(q, []string{dir})
		if err != nil {
			t.Fatalf("findDesktopApp(%q): %v", q, err)
		}
		if ent.Name != "My Editor" || len(argv) != 2 || argv[0] != "/usr/bin/myeditor" || argv[1] != "--new-window" {
			t.Fatalf("unexpected desktop lookup for %q: argv=%v ent=%+v", q, argv, ent)
		}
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
	for _, name := range []string{"plus", "+"} {
		sp, _, err := LookupKey(name)
		if err != nil || sp.Canonical != "plus" || sp.EvdevCode != evdevKeyEqual || !sp.NeedsShift {
			t.Fatalf("LookupKey(%q) mismatch: spec=%+v err=%v", name, sp, err)
		}
	}
	gotChord := stringListArg(map[string]any{"keys": "ctrl++"}, "keys")
	if len(gotChord) != 2 || gotChord[0] != "ctrl" || gotChord[1] != "+" {
		t.Fatalf("stringListArg(ctrl++) = %#v, want [ctrl +]", gotChord)
	}
	gotScript := formatDotoolTypeScript("hello\nclick left\r\nworld")
	wantScript := "type hello\nkey enter\ntype click left\nkey enter\ntype world"
	if gotScript != wantScript {
		t.Fatalf("formatDotoolTypeScript = %q, want %q", gotScript, wantScript)
	}
}

func (f *fakeBackend) MouseButton(_ context.Context, normX, normY int, btn MouseButton, down bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	state := "up"
	if down {
		state = "down"
	}
	f.mouseEvents = append(f.mouseEvents, fmt.Sprintf("%s:%s@%d,%d", btn, state, normX, normY))
	return nil
}

func (f *fakeBackend) GetClipboard(_ context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.clipboardText, nil
}

func (f *fakeBackend) SetClipboard(_ context.Context, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clipboardText = text
	return nil
}

func (f *fakeBackend) OpenFile(_ context.Context, path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.openedFiles = append(f.openedFiles, path)
	return nil
}

func TestDispatcher1305Tools(t *testing.T) {
	fb := newFakeBackend(1280, 720)
	d := NewDispatcher(fb, log.New(io.Discard, "", 0))
	d.SetSettleDelay(0)
	defer d.Close()

	// mouse_down / mouse_up + rejects repeats + ReleaseHeldKeys releasing held mouse buttons.
	res := d.Execute(context.Background(), "mouse_down", map[string]any{"x": 100, "y": 200, "button": "right"})
	if res["success"] != "true" || res["button"] != "right" {
		t.Fatalf("mouse_down failed: %#v", res)
	}
	res = d.Execute(context.Background(), "mouse_down", map[string]any{"x": 100, "y": 200, "repeats": 2})
	if res["success"] != "false" || res["error_code"] != ErrCodeInvalidParams {
		t.Fatalf("mouse_down repeats should fail with INVALID_PARAMS: %#v", res)
	}
	// Error path in Execute must also release held buttons.
	if len(fb.mouseEvents) != 2 || fb.mouseEvents[0] != "right:down@100,200" || fb.mouseEvents[1] != "right:up@-1,-1" {
		t.Fatalf("unexpected mouseEvents after error cleanup: %#v", fb.mouseEvents)
	}
	res = d.Execute(context.Background(), "mouse_down", map[string]any{"x": 100, "y": 200, "button": "middle"})
	if res["success"] != "true" || res["button"] != "middle" {
		t.Fatalf("mouse_down middle failed: %#v", res)
	}
	d.ReleaseHeldKeys(context.Background())
	if len(fb.mouseEvents) != 4 || fb.mouseEvents[2] != "middle:down@100,200" || fb.mouseEvents[3] != "middle:up@-1,-1" {
		t.Fatalf("unexpected mouseEvents after ReleaseHeldKeys: %#v", fb.mouseEvents)
	}
	res = d.Execute(context.Background(), "mouse_up", map[string]any{"x": 150, "y": 250})
	if res["success"] != "true" || res["button"] != "left" {
		t.Fatalf("mouse_up failed: %#v", res)
	}

	// set_clipboard / get_clipboard + size, empty & safety checks.
	res = d.Execute(context.Background(), "set_clipboard", map[string]any{"text": ""})
	if res["success"] != "false" || res["error_code"] != ErrCodeInvalidParams {
		t.Fatalf("expected INVALID_PARAMS for empty set_clipboard, got %#v", res)
	}
	res = d.Execute(context.Background(), "set_clipboard", map[string]any{"text": "hello 你好"})
	if res["success"] != "true" || res["characters_set"] != "8" || res["length"] != "8" {
		t.Fatalf("set_clipboard failed: %#v", res)
	}
	res = d.Execute(context.Background(), "get_clipboard", nil)
	if res["success"] != "true" || res["text"] != "hello 你好" || res["length"] != "8" {
		t.Fatalf("get_clipboard failed: %#v", res)
	}
	if _, hasTrunc := res["truncated"]; hasTrunc {
		t.Fatalf("get_clipboard must omit truncated when not truncated: %#v", res)
	}
	// Oversized clipboard read sets truncated="true".
	fb.clipboardText = strings.Repeat("a", MaxClipboardBytes+10)
	res = d.Execute(context.Background(), "get_clipboard", nil)
	if res["success"] != "true" || res["truncated"] != "true" || res["length"] != "65536" {
		t.Fatalf("get_clipboard truncated failed: %#v", res)
	}
	res = d.Execute(context.Background(), "set_clipboard", map[string]any{"text": strings.Repeat("a", MaxClipboardBytes+1)})
	if res["success"] != "false" || res["error_code"] != ErrCodeInvalidParams {
		t.Fatalf("expected INVALID_PARAMS for oversized clipboard, got %#v", res)
	}
	for _, blockedURI := range []string{"javascript:alert(1)", "chrome-untrusted://settings"} {
		res = d.Execute(context.Background(), "set_clipboard", map[string]any{"text": blockedURI})
		if res["success"] != "false" || res["error_code"] != ErrCodeSecurityBlocked {
			t.Fatalf("expected SECURITY_BLOCKED for %q clipboard, got %#v", blockedURI, res)
		}
	}

	// open_file allowed vs blocked paths, extensions, relative/no-ext.
	dir := t.TempDir()
	okFile := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(okFile, []byte("hi"), 0o600); err != nil {
		t.Fatalf("write okFile: %v", err)
	}
	res = d.Execute(context.Background(), "open_file", map[string]any{"path": okFile})
	if res["success"] != "true" || len(fb.openedFiles) != 1 {
		t.Fatalf("open_file failed: %#v (opened=%#v)", res, fb.openedFiles)
	}
	if _, hasPath := res["path"]; hasPath {
		t.Fatalf("open_file should not return path field per upstream 1.30.5: %#v", res)
	}
	noExtFile := filepath.Join(dir, "README")
	_ = os.WriteFile(noExtFile, []byte("hi"), 0o600)
	res = d.Execute(context.Background(), "open_file", map[string]any{"path": noExtFile})
	if res["success"] != "false" || res["error_code"] != ErrCodeInvalidParams {
		t.Fatalf("open_file without extension = %#v, want INVALID_PARAMS", res)
	}
	res = d.Execute(context.Background(), "open_file", map[string]any{"path": "relative/notes.txt"})
	if res["success"] != "false" || res["error_code"] != ErrCodeInvalidParams {
		t.Fatalf("open_file relative path = %#v, want INVALID_PARAMS", res)
	}
	for _, badExt := range []string{"run.sh", "evil.exe", "macro.docm", "page.html", "pic.svg", "launch.desktop", "tool.AppImage"} {
		p := filepath.Join(dir, badExt)
		_ = os.WriteFile(p, []byte("x"), 0o600)
		res = d.Execute(context.Background(), "open_file", map[string]any{"path": p})
		if res["success"] != "false" || res["error_code"] != ErrCodeSecurityBlocked {
			t.Fatalf("open_file(%q) = %#v, want SECURITY_BLOCKED", badExt, res)
		}
	}
	envFile := filepath.Join(dir, ".env")
	_ = os.WriteFile(envFile, []byte("SECRET=1"), 0o600)
	geminiCfg := filepath.Join(dir, ".gemini", "secret.txt")
	_ = os.MkdirAll(filepath.Dir(geminiCfg), 0o700)
	_ = os.WriteFile(geminiCfg, []byte("x"), 0o600)
	for _, blocked := range []string{"/etc/passwd", envFile, geminiCfg, dir + "/../notes.txt", "file:///etc/passwd"} {
		res = d.Execute(context.Background(), "open_file", map[string]any{"path": blocked})
		if res["success"] != "false" || res["error_code"] != ErrCodeSecurityBlocked {
			t.Fatalf("open_file(%q) = %#v, want SECURITY_BLOCKED", blocked, res)
		}
	}

	// type blocks Alt+Tab bypass when Alt is held.
	res = d.Execute(context.Background(), "key_down", map[string]any{"key": "alt"})
	if res["success"] != "true" {
		t.Fatalf("key_down alt failed: %#v", res)
	}
	res = d.Execute(context.Background(), "type", map[string]any{"text": "a\tb"})
	if res["success"] != "false" || res["error_code"] != ErrCodeSecurityBlocked {
		t.Fatalf("expected SECURITY_BLOCKED for typing tab with Alt held, got %#v", res)
	}

	// All 24 tool names recognized.
	for _, tool := range []string{"read_screen", "read_som", "click_element"} {
		if !IsToolName(tool) {
			t.Fatalf("IsToolName(%q) = false, want true", tool)
		}
	}
}
