package cua

import (
	"context"
	"fmt"
	"sync"
)

// RecordedAction records one backend operation invoked during tests.
type RecordedAction struct {
	Op     string
	Params map[string]any
}

// FakeBackend is an in-memory mock implementation of Backend for 100% offline unit tests.
type FakeBackend struct {
	mu sync.Mutex

	Geometry     ScreenGeometry
	Clipboard    string
	ScreenTree   string
	SOMElements  []SOMElement
	ScreenshotPN []byte
	OpenedApps   []string
	Actions      []RecordedAction
	RunScriptFn  func(ctx context.Context, script string, reset bool, svc *Service) (ScriptResult, error)
}

// NewFakeBackend returns a FakeBackend with sensible defaults (1920x1080, sample PNG header, sample SOM elements).
func NewFakeBackend() *FakeBackend {
	// Minimal valid 1x1 PNG signature bytes for testing.
	pngHeader := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
		0xde,
	}
	return &FakeBackend{
		Geometry:     ScreenGeometry{Width: 1920, Height: 1080},
		Clipboard:    "initial clipboard",
		ScreenTree:   "window: Demo App\n  push button: Submit @ (500, 400)\n  text: Search @ (300, 200)",
		ScreenshotPN: pngHeader,
		SOMElements: []SOMElement{
			{Index: 1, Role: "button", Name: "Submit", X: 500, Y: 400, Width: 80, Height: 30},
			{Index: 2, Role: "textbox", Name: "Search", X: 300, Y: 200, Width: 200, Height: 28},
		},
	}
}

func (f *FakeBackend) record(op string, params map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Actions = append(f.Actions, RecordedAction{Op: op, Params: params})
}

// RecordedActions returns a snapshot copy of all recorded actions.
func (f *FakeBackend) RecordedActions() []RecordedAction {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]RecordedAction, len(f.Actions))
	copy(cp, f.Actions)
	return cp
}

func (f *FakeBackend) ScreenSize(ctx context.Context) (ScreenGeometry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Geometry, nil
}

func (f *FakeBackend) Click(ctx context.Context, px, py int, button int, count int) error {
	f.record("click", map[string]any{"px": px, "py": py, "button": button, "count": count})
	return nil
}

func (f *FakeBackend) MouseDown(ctx context.Context, px, py int, button int) error {
	f.record("mouse_down", map[string]any{"px": px, "py": py, "button": button})
	return nil
}

func (f *FakeBackend) MouseUp(ctx context.Context, px, py int, button int) error {
	f.record("mouse_up", map[string]any{"px": px, "py": py, "button": button})
	return nil
}

func (f *FakeBackend) Move(ctx context.Context, px, py int) error {
	f.record("move", map[string]any{"px": px, "py": py})
	return nil
}

func (f *FakeBackend) DragAndDrop(ctx context.Context, startX, startY, endX, endY int) error {
	f.record("drag_and_drop", map[string]any{
		"start_x": startX, "start_y": startY,
		"end_x": endX, "end_y": endY,
	})
	return nil
}

func (f *FakeBackend) Scroll(ctx context.Context, px, py int, direction string, clicks int) error {
	f.record("scroll", map[string]any{"px": px, "py": py, "direction": direction, "clicks": clicks})
	return nil
}

func (f *FakeBackend) Type(ctx context.Context, text string, pressEnter bool) error {
	f.record("type", map[string]any{"text": text, "press_enter": pressEnter})
	return nil
}

func (f *FakeBackend) PressKey(ctx context.Context, keySym string) error {
	f.record("press_key", map[string]any{"key": keySym})
	return nil
}

func (f *FakeBackend) KeyDown(ctx context.Context, keySym string) error {
	f.record("key_down", map[string]any{"key": keySym})
	return nil
}

func (f *FakeBackend) KeyUp(ctx context.Context, keySym string) error {
	f.record("key_up", map[string]any{"key": keySym})
	return nil
}

func (f *FakeBackend) Hotkey(ctx context.Context, keySyms []string) error {
	f.record("hotkey", map[string]any{"keys": keySyms})
	return nil
}

func (f *FakeBackend) Screenshot(ctx context.Context) ([]byte, error) {
	f.record("screenshot", nil)
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]byte, len(f.ScreenshotPN))
	copy(out, f.ScreenshotPN)
	return out, nil
}

func (f *FakeBackend) OpenApp(ctx context.Context, appName string) (string, error) {
	f.record("open_app", map[string]any{"app": appName})
	f.mu.Lock()
	defer f.mu.Unlock()
	if appName == "ambiguous" {
		return "", fmt.Errorf("There are multiple matching apps: org.demo.AppA, org.demo.AppB")
	}
	f.OpenedApps = append(f.OpenedApps, appName)
	return appName, nil
}

func (f *FakeBackend) ReadScreen(ctx context.Context) (string, error) {
	f.record("read_screen", nil)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ScreenTree, nil
}

func (f *FakeBackend) ReadSOM(ctx context.Context) ([]SOMElement, error) {
	f.record("read_som", nil)
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]SOMElement, len(f.SOMElements))
	copy(cp, f.SOMElements)
	return cp, nil
}

func (f *FakeBackend) GetClipboard(ctx context.Context) (string, error) {
	f.record("get_clipboard", nil)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Clipboard, nil
}

func (f *FakeBackend) SetClipboard(ctx context.Context, text string) error {
	f.record("set_clipboard", map[string]any{"text": text})
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Clipboard = text
	return nil
}

func (f *FakeBackend) RunScript(ctx context.Context, script string, reset bool, svc *Service) (ScriptResult, error) {
	f.record("run_script", map[string]any{"script": script, "reset": reset})
	if f.RunScriptFn != nil {
		return f.RunScriptFn(ctx, script, reset, svc)
	}
	f.mu.Lock()
	tree := f.ScreenTree
	f.mu.Unlock()
	return ScriptResult{
		Value:   "ok",
		UIState: tree,
	}, nil
}
