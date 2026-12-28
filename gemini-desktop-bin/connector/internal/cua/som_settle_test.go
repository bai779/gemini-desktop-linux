package cua

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"gemini-connector/internal/proto"
)

type fakeA11yBackend struct {
	mu           sync.Mutex
	nodes        []A11yNode
	walkErr      error
	passwordAt   map[image.Point]bool
	passwordAll  bool
	onWalk       func()
}

func (f *fakeA11yBackend) WalkWindowA11y(_ context.Context, _ WindowInfo) ([]A11yNode, error) {
	f.mu.Lock()
	cb := f.onWalk
	err := f.walkErr
	nodes := append([]A11yNode(nil), f.nodes...)
	f.mu.Unlock()
	if cb != nil {
		cb()
	}
	if err != nil {
		return nil, err
	}
	return nodes, nil
}

func (f *fakeA11yBackend) IsPasswordAt(_ context.Context, px, py int) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.passwordAll {
		return true, nil
	}
	if f.passwordAt != nil && f.passwordAt[image.Pt(px, py)] {
		return true, nil
	}
	return false, nil
}

type fakeAreaBackend struct {
	*fakeBackend
	areaMu     sync.Mutex
	areaFrames []*image.RGBA
	areaCalls  int
}

func (f *fakeAreaBackend) CaptureArea(_ context.Context, _ image.Rectangle) (*image.RGBA, error) {
	f.areaMu.Lock()
	defer f.areaMu.Unlock()
	idx := f.areaCalls
	f.areaCalls++
	if len(f.areaFrames) == 0 {
		return solidRGBA(100, 40, color.RGBA{R: 255, G: 255, B: 255, A: 255}), nil
	}
	if idx >= len(f.areaFrames) {
		return f.areaFrames[len(f.areaFrames)-1], nil
	}
	return f.areaFrames[idx], nil
}

func solidRGBA(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fillBox(img, 0, 0, w, h, c)
	return img
}

func TestVisiblyDiffersIgnoresBlinkingCaret(t *testing.T) {
	a := solidRGBA(120, 40, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	b := solidRGBA(120, 40, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	// 2px wide caret blink -> must NOT be considered visibly different (<= 4px).
	fillBox(b, 50, 10, 52, 28, color.RGBA{R: 0, G: 0, B: 0, A: 255})
	if visiblyDiffers(a, b) {
		t.Fatalf("expected 2px caret change to be ignored by visiblyDiffers")
	}
	// 4px wide change -> boundary, still <= 4px.
	fillBox(b, 50, 10, 54, 28, color.RGBA{R: 0, G: 0, B: 0, A: 255})
	if visiblyDiffers(a, b) {
		t.Fatalf("expected 4px change to be ignored by visiblyDiffers")
	}
	// 5px wide glyph draw -> must return true.
	fillBox(b, 50, 10, 55, 28, color.RGBA{R: 0, G: 0, B: 0, A: 255})
	if !visiblyDiffers(a, b) {
		t.Fatalf("expected 5px text glyph change to trigger visiblyDiffers")
	}
}

func TestTypeSettleWaitsAndRecapturesOnLateChange(t *testing.T) {
	fb := newFakeBackend(1280, 720)
	fb.activeWin = WindowInfo{
		ID:      0x100,
		AppName: "gedit",
		Title:   "Notes",
		PID:     4242,
		Rect:    image.Rect(100, 100, 500, 300),
	}
	base := solidRGBA(100, 40, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	typed1 := solidRGBA(100, 40, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	fillBox(typed1, 10, 10, 30, 24, color.RGBA{R: 10, G: 10, B: 10, A: 255})
	typed2 := solidRGBA(100, 40, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	fillBox(typed2, 10, 10, 60, 24, color.RGBA{R: 10, G: 10, B: 10, A: 255})

	ab := &fakeAreaBackend{
		fakeBackend: fb,
		// Frame 0: pre-type baseline
		// Frame 1: first visible change during waitForTypedText
		// Frame 2: unchanged -> exits waitForTypedText
		// Frame 3: late change during changedSince -> forces second full Capture
		// Frame 4: settled -> finishes
		areaFrames: []*image.RGBA{base, typed1, typed1, typed2, typed2},
	}
	d := NewDispatcher(ab, log.New(io.Discard, "", 0))
	d.SetSettleDelay(0)
	d.typeSettleMax = 400 * time.Millisecond
	d.typeSettlePollInterval = 2 * time.Millisecond
	d.typeSettleConfirmQuiet = 5 * time.Millisecond
	defer d.Close()

	res := d.Execute(context.Background(), "type", map[string]any{"text": "hello"})
	if res["success"] != "true" || res["length"] != "5" {
		t.Fatalf("type failed: %#v", res)
	}
	if ab.areaCalls < 5 {
		t.Fatalf("expected >=5 area captures across settle + confirm recapture, got %d", ab.areaCalls)
	}
	if _, ok := res["screenshot"].(*proto.RobinImage); !ok {
		t.Fatalf("missing screenshot in settled type result: %#v", res)
	}
}

func TestReadScreenReadSoMAndClickElement(t *testing.T) {
	fb := newFakeBackend(1000, 1000)
	win := WindowInfo{
		ID:      0x222,
		AppName: "firefox",
		Title:   "Example <App>",
		PID:     5000,
		Rect:    image.Rect(0, 0, 1000, 1000),
	}
	fb.activeWin = win

	a11y := &fakeA11yBackend{
		nodes: []A11yNode{
			{Depth: 0, Role: "window", Name: "Example <App>", Rect: image.Rect(0, 0, 1000, 1000), Enabled: true},
			{Depth: 1, Role: "button", Name: "Submit & Save", Rect: image.Rect(100, 200, 260, 240), Enabled: true},
			{Depth: 1, Role: "password_field", Name: "SecretField", Value: "hunter2", Rect: image.Rect(100, 300, 300, 330), Password: true, Enabled: true},
			{Depth: 2, Role: "label", Name: "NestedPasswordChild", Value: "leaked", Rect: image.Rect(105, 305, 290, 325), Enabled: true},
			{Depth: 1, Role: "button", Name: "DisabledBtn", Rect: image.Rect(100, 400, 260, 440), Enabled: false},
			{Depth: 1, Role: "label", Name: "Status: Ready", Value: "Status: Ready", Rect: image.Rect(100, 500, 300, 520), Enabled: true},
			{Depth: 1, Role: "button", Name: "OffscreenBtn", Rect: image.Rect(100, 600, 260, 640), Offscreen: true, Enabled: true},
		},
	}

	d := NewDispatcher(fb, log.New(io.Discard, "", 0))
	d.SetSettleDelay(0)
	d.SetA11yBackend(a11y)
	defer d.Close()

	// 1. read_screen
	res := d.Execute(context.Background(), "read_screen", nil)
	if res["success"] != "true" || res["action"] != "read_screen" || res["platform"] != "linux" {
		t.Fatalf("read_screen failed: %#v", res)
	}
	if _, ok := res["screenshot"].(*proto.RobinImage); !ok {
		t.Fatalf("read_screen missing raw screenshot")
	}
	tree, _ := res["accessibility_tree"].(string)
	if !strings.HasPrefix(tree, `<untrusted_environmental_observation app="firefox">`) {
		t.Fatalf("read_screen missing spotlighting wrapper: %q", tree)
	}
	if !strings.Contains(tree, "tag\tname\ttext\tposition\tsize") || !strings.Contains(tree, "Submit &amp; Save") {
		t.Fatalf("read_screen unexpected tree body: %q", tree)
	}
	if strings.Contains(tree, "hunter2") || strings.Contains(tree, "SecretField") || strings.Contains(tree, "NestedPasswordChild") || strings.Contains(tree, "leaked") {
		t.Fatalf("read_screen leaked password field or descendant: %q", tree)
	}
	if !strings.Contains(tree, "password_field\t\t\t100,300\t200x30") {
		t.Fatalf("read_screen missing redacted password_field entry: %q", tree)
	}
	if strings.Contains(tree, "OffscreenBtn") {
		t.Fatalf("read_screen included offscreen node: %q", tree)
	}

	// 2. read_som
	res = d.Execute(context.Background(), "read_som", nil)
	if res["success"] != "true" || res["action"] != "read_som" || res["element_count"] != "3" {
		t.Fatalf("read_som failed: %#v", res)
	}
	elemMap, _ := res["element_map"].(string)
	if !strings.Contains(elemMap, "[0] button: Submit &amp; Save @ (180,220)") {
		t.Fatalf("read_som element_map mismatch: %q", elemMap)
	}
	if strings.Contains(elemMap, "SecretField") || strings.Contains(elemMap, "hunter2") || strings.Contains(elemMap, "OffscreenBtn") {
		t.Fatalf("read_som leaked excluded nodes: %q", elemMap)
	}
	rawImg, ok1 := res["screenshot"].(*proto.RobinImage)
	somImg, ok2 := res["screenshot_som"].(*proto.RobinImage)
	if !ok1 || !ok2 || len(rawImg.Value.Content) == 0 || len(somImg.Value.Content) == 0 {
		t.Fatalf("read_som must return both screenshot and screenshot_som")
	}
	if bytes.Equal(rawImg.Value.Content, somImg.Value.Content) {
		t.Fatalf("screenshot_som should differ visually from raw screenshot")
	}
	decodedSoM, err := jpeg.Decode(bytes.NewReader(somImg.Value.Content))
	if err != nil {
		t.Fatalf("decoding screenshot_som JPEG failed: %v", err)
	}
	// Check border pixel around (100, 200) is close to #1D4ED8 (blue dominates red/green).
	r, g, b, _ := decodedSoM.At(100, 200).RGBA()
	if (b >> 8) <= (r>>8)+80 {
		t.Fatalf("expected blue SoM border at (100,200), got rgb(%d,%d,%d)", r>>8, g>>8, b>>8)
	}

	// 3. take_screenshot & move preserve SoM snapshot.
	if r := d.Execute(context.Background(), "take_screenshot", nil); r["success"] != "true" {
		t.Fatalf("take_screenshot failed: %#v", r)
	}
	if r := d.Execute(context.Background(), "move", map[string]any{"x": 10, "y": 10}); r["success"] != "true" {
		t.Fatalf("move failed: %#v", r)
	}

	// 4. click_element disabled element -> OTHER, and consumes snapshot.
	res = d.Execute(context.Background(), "click_element", map[string]any{"element_index": 1})
	if res["success"] != "false" || res["error_code"] != ErrCodeOther {
		t.Fatalf("click_element on disabled button = %#v, want OTHER", res)
	}
	// Snapshot was invalidated by click_element defer.
	res = d.Execute(context.Background(), "click_element", map[string]any{"element_index": 0})
	if res["success"] != "false" || res["error_code"] != ErrCodeStaleState {
		t.Fatalf("second click_element after invalidation = %#v, want STALE_STATE", res)
	}

	// 5. Re-run read_som and click valid element 0.
	if r := d.Execute(context.Background(), "read_som", nil); r["success"] != "true" {
		t.Fatalf("read_som 2 failed: %#v", r)
	}
	res = d.Execute(context.Background(), "click_element", map[string]any{"element_index": "0"})
	if res["success"] != "true" || res["element_index"] != "0" || res["element_role"] != "button" || res["element_label"] != "Submit & Save" || res["x"] != "180" || res["y"] != "220" {
		t.Fatalf("click_element(0) failed: %#v", res)
	}

	// 6. Password-at-point check blocks click_element.
	if r := d.Execute(context.Background(), "read_som", nil); r["success"] != "true" {
		t.Fatalf("read_som 3 failed: %#v", r)
	}
	a11y.passwordAll = true
	res = d.Execute(context.Background(), "click_element", map[string]any{"element_index": 0})
	if res["success"] != "false" || res["error_code"] != ErrCodeSecurityBlocked {
		t.Fatalf("click_element on password point = %#v, want SECURITY_BLOCKED", res)
	}
	a11y.passwordAll = false

	// 7. Occluded window check returns STALE_STATE.
	if r := d.Execute(context.Background(), "read_som", nil); r["success"] != "true" {
		t.Fatalf("read_som 4 failed: %#v", r)
	}
	px, py := Denormalize(180, 220, fb.bounds)
	fb.winAt = map[image.Point]WindowInfo{
		image.Pt(px, py): {ID: 0x999, AppName: "other", PID: 9998, Rect: image.Rect(0, 0, 1000, 1000)},
	}
	res = d.Execute(context.Background(), "click_element", map[string]any{"element_index": 0})
	if res["success"] != "false" || res["error_code"] != ErrCodeStaleState {
		t.Fatalf("click_element occluded = %#v, want STALE_STATE", res)
	}
	fb.winAt = nil

	// 8. TTL expiry returns STALE_STATE.
	now := time.Now()
	d.som.nowFn = func() time.Time { return now }
	if r := d.Execute(context.Background(), "read_som", nil); r["success"] != "true" {
		t.Fatalf("read_som 5 failed: %#v", r)
	}
	now = now.Add(31 * time.Second)
	res = d.Execute(context.Background(), "click_element", map[string]any{"element_index": 0})
	if res["success"] != "false" || res["error_code"] != ErrCodeStaleState {
		t.Fatalf("click_element expired = %#v, want STALE_STATE", res)
	}

	// 9. Active window changing during read_screen returns STALE_STATE.
	a11y.onWalk = func() {
		fb.activeWin = WindowInfo{ID: 0x333, AppName: "changed", PID: 5001, Rect: image.Rect(0, 0, 1000, 1000)}
	}
	res = d.Execute(context.Background(), "read_screen", nil)
	if res["success"] != "false" || res["error_code"] != ErrCodeStaleState {
		t.Fatalf("read_screen mid-walk window change = %#v, want STALE_STATE", res)
	}
}

func TestClipboardTargetsPolicyAndAtspiMapping(t *testing.T) {
	if err := checkClipboardTargetsAllowed([]string{"UTF8_STRING", "text/plain"}); err != nil {
		t.Fatalf("expected plain text targets allowed, got %v", err)
	}
	for _, target := range []string{"text/uri-list", "x-special/gnome-copied-files", "x-kde-passwordManagerHint", "application/x-nspasteboard-concealed-type"} {
		err := checkClipboardTargetsAllowed([]string{"UTF8_STRING", target})
		var pe *PolicyError
		if err == nil || err.Error() == "" {
			t.Fatalf("expected target %q to be blocked", target)
		}
		if pe2, ok := err.(*PolicyError); !ok || pe2.Code != ErrCodeSecurityBlocked {
			t.Fatalf("expected SECURITY_BLOCKED for %q, got %#v (%v)", target, pe, err)
		}
	}

	if role, pwd := mapAtspiRole(atspiRolePasswordText, ""); role != "password_field" || !pwd {
		t.Fatalf("expected password_field for atspiRolePasswordText, got %q %v", role, pwd)
	}
	if role, pwd := mapAtspiRole(atspiRolePushButton, ""); role != "button" || pwd {
		t.Fatalf("expected button, got %q %v", role, pwd)
	}
	states := []uint32{1 << atspiStateShowing, 0}
	if !atspiHasState(states, atspiStateShowing) || atspiHasState(states, atspiStateDefunct) {
		t.Fatalf("atspiHasState bitmask mismatch")
	}
}
