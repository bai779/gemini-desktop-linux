package cua

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gemini-connector/internal/proto"
)

const (
	defaultActionSettleDelay = 120 * time.Millisecond
	defaultWaitSeconds       = 1.0
	maxWaitSeconds           = 25.0
	defaultScrollClicks      = 3
	minScrollClicks          = 1
	maxScrollClicks          = 25
	defaultClickRepeats      = 1
	maxClickRepeats          = 3
)

var knownTools = []string{
	"click",
	"double_click",
	"triple_click",
	"right_click",
	"middle_click",
	"mouse_down",
	"mouse_up",
	"move",
	"drag_and_drop",
	"scroll",
	"type",
	"press_key",
	"key_down",
	"key_up",
	"hotkey",
	"wait",
	"take_screenshot",
	"open_app",
	"open_file",
	"get_clipboard",
	"set_clipboard",
	"read_screen",
	"read_som",
	"click_element",
}

// NormalizeToolName normalizes a raw Gemini function call name matching upstream 1.30.5.
func NormalizeToolName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "client:")
	if strings.HasPrefix(s, "bundled_mcp__") || strings.HasPrefix(s, "custom_local_mcp__") {
		return s
	}
	if idx := strings.LastIndexByte(s, ':'); idx >= 0 {
		s = s[idx+1:]
	}
	return s
}

// IsToolName reports whether raw names one of the 24 CUA tools (1.30.5).
func IsToolName(raw string) bool {
	return slices.Contains(knownTools, NormalizeToolName(raw))
}

// MakeErrorStruct builds the upstream 1.30.5 CUA error payload without screenshot.
func MakeErrorStruct(action, code, msg string) map[string]any {
	return map[string]any{
		"success":    "false",
		"action":     action,
		"error":      msg,
		"error_code": code,
		"platform":   "linux",
	}
}

// Dispatcher serializes CUA tool calls against a Backend, tracks held keys, and enforces safety policy.
type Dispatcher struct {
	backend     Backend
	log         *log.Logger
	settleDelay time.Duration

	mu          sync.Mutex
	heldKeys    []KeySpec
	heldButtons []MouseButton
}

// NewDispatcher creates a CUA Dispatcher backed by backend.
func NewDispatcher(backend Backend, logger *log.Logger) *Dispatcher {
	if logger == nil {
		logger = log.Default()
	}
	return &Dispatcher{
		backend:     backend,
		log:         logger,
		settleDelay: defaultActionSettleDelay,
	}
}

// SetSettleDelay overrides the post-action screenshot settle delay (useful in tests).
func (d *Dispatcher) SetSettleDelay(delay time.Duration) {
	d.mu.Lock()
	d.settleDelay = delay
	d.mu.Unlock()
}

// ReleaseHeldKeys releases any keys currently held via key_down in reverse order.
func (d *Dispatcher) ReleaseHeldKeys(ctx context.Context) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.releaseHeldKeysLocked(ctx)
}

func (d *Dispatcher) releaseHeldKeysLocked(ctx context.Context) {
	if d.backend == nil || (len(d.heldKeys) == 0 && len(d.heldButtons) == 0) {
		d.heldKeys = nil
		d.heldButtons = nil
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for i := len(d.heldKeys) - 1; i >= 0; i-- {
		k := d.heldKeys[i]
		if err := d.backend.KeyEvent(rctx, k, false, true); err != nil {
			d.log.Printf("[cua] failed to release held key %q: %v", k.Canonical, err)
		}
	}
	d.heldKeys = nil
	if pb, ok := d.backend.(pointerButtonBackend); ok {
		for i := len(d.heldButtons) - 1; i >= 0; i-- {
			btn := d.heldButtons[i]
			if err := pb.MouseButton(rctx, -1, -1, btn, false); err != nil {
				d.log.Printf("[cua] failed to release held mouse button %q: %v", btn, err)
			}
		}
	}
	d.heldButtons = nil
}

func (d *Dispatcher) trackHeldButtonLocked(btn MouseButton) {
	d.heldButtons = slices.DeleteFunc(d.heldButtons, func(existing MouseButton) bool {
		return existing == btn
	})
	d.heldButtons = append(d.heldButtons, btn)
}

func (d *Dispatcher) untrackHeldButtonLocked(btn MouseButton) {
	d.heldButtons = slices.DeleteFunc(d.heldButtons, func(existing MouseButton) bool {
		return existing == btn
	})
}

func (d *Dispatcher) trackHeldKeyLocked(k KeySpec) {
	tok := k.KeyToken()
	d.heldKeys = slices.DeleteFunc(d.heldKeys, func(existing KeySpec) bool {
		return existing.KeyToken() == tok
	})
	d.heldKeys = append(d.heldKeys, k)
}

func (d *Dispatcher) untrackHeldKeyLocked(k KeySpec) {
	tok := k.KeyToken()
	d.heldKeys = slices.DeleteFunc(d.heldKeys, func(existing KeySpec) bool {
		return existing.KeyToken() == tok
	})
}

func (d *Dispatcher) chordWithHeldLocked(keys []KeySpec) []KeySpec {
	if len(d.heldKeys) == 0 {
		return keys
	}
	out := make([]KeySpec, 0, len(d.heldKeys)+len(keys))
	seen := make(map[string]bool, len(d.heldKeys)+len(keys))
	for _, k := range d.heldKeys {
		tok := k.KeyToken()
		if !seen[tok] {
			seen[tok] = true
			out = append(out, k)
		}
	}
	for _, k := range keys {
		tok := k.KeyToken()
		if !seen[tok] {
			seen[tok] = true
			out = append(out, k)
		}
	}
	return out
}

// Execute validates, runs, and captures a screenshot for one CUA tool call.
func (d *Dispatcher) Execute(ctx context.Context, toolName string, args map[string]any) map[string]any {
	action := NormalizeToolName(toolName)
	if !slices.Contains(knownTools, action) {
		return MakeErrorStruct(action, ErrCodeUnknownOperation, fmt.Sprintf("unknown CUA tool %q", toolName))
	}
	if d.backend == nil {
		return MakeErrorStruct(action, ErrCodeUnsupportedPlatform, "no Linux CUA backend available")
	}
	if args == nil {
		args = map[string]any{}
	}
	if err := ctxError(ctx); err != nil {
		return errResult(action, err)
	}
	if action == "wait" {
		return d.executeWait(ctx, args)
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if err := ctxError(ctx); err != nil {
		return errResult(action, err)
	}
	if err := d.checkPreconditions(ctx); err != nil {
		return errResult(action, err)
	}

	result := map[string]any{
		"success": "true",
		"action":  action,
	}
	mutated, err := d.runOpLocked(ctx, action, args, result)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			d.releaseHeldKeysLocked(context.Background())
		}
		return errResult(action, err)
	}

	if mutated && d.settleDelay > 0 {
		if err := sleepContext(ctx, d.settleDelay); err != nil {
			d.releaseHeldKeysLocked(context.Background())
			return errResult(action, err)
		}
	}
	if err := ctxError(ctx); err != nil {
		d.releaseHeldKeysLocked(context.Background())
		return errResult(action, err)
	}

	return d.captureResult(ctx, action, result)
}

func (d *Dispatcher) executeWait(ctx context.Context, args map[string]any) map[string]any {
	d.mu.Lock()
	if err := ctxError(ctx); err != nil {
		d.releaseHeldKeysLocked(context.Background())
		d.mu.Unlock()
		return errResult("wait", err)
	}
	if err := d.checkPreconditions(ctx); err != nil {
		d.releaseHeldKeysLocked(context.Background())
		d.mu.Unlock()
		return errResult("wait", err)
	}
	dur, secs, err := parseWaitDuration(args)
	if err != nil {
		d.mu.Unlock()
		return errResult("wait", err)
	}
	d.mu.Unlock()

	if dur > 0 {
		if err := sleepContext(ctx, dur); err != nil {
			d.mu.Lock()
			d.releaseHeldKeysLocked(context.Background())
			d.mu.Unlock()
			return errResult("wait", err)
		}
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if err := ctxError(ctx); err != nil {
		d.releaseHeldKeysLocked(context.Background())
		return errResult("wait", err)
	}
	result := map[string]any{
		"success": "true",
		"action":  "wait",
		"seconds": fmt.Sprintf("%.2f", secs),
	}
	return d.captureResult(ctx, "wait", result)
}

func parseWaitDuration(args map[string]any) (time.Duration, float64, error) {
	raw, exists := args["seconds"]
	if !exists || raw == nil {
		return time.Duration(defaultWaitSeconds * float64(time.Second)), defaultWaitSeconds, nil
	}
	secs, ok := floatArg(args, "seconds")
	if !ok {
		return 0, 0, &PolicyError{Code: ErrCodeInvalidParams, Message: "seconds must be a finite number"}
	}
	if secs < 0 {
		return 0, 0, &PolicyError{Code: ErrCodeInvalidParams, Message: "seconds must be non-negative"}
	}
	if secs > maxWaitSeconds {
		secs = maxWaitSeconds
	}
	return time.Duration(secs * float64(time.Second)), secs, nil
}

func (d *Dispatcher) checkPreconditions(ctx context.Context) error {
	if err := CheckNotRoot(); err != nil {
		return err
	}
	locked, err := d.backend.CheckScreenLocked(ctx)
	if err != nil {
		d.log.Printf("[cua] screen lock probe warning: %v", err)
		return nil
	}
	if locked {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: "screen is locked; computer control is paused until unlocked",
		}
	}
	return nil
}

func (d *Dispatcher) checkPointerTarget(ctx context.Context, normX, normY int) error {
	capBounds, err := d.desktopBounds(ctx)
	if err != nil {
		// If we cannot even determine screen bounds, proceed only after active window check.
		return d.checkKeyboardTarget(ctx)
	}
	px, py := Denormalize(normX, normY, capBounds)
	win, err := d.backend.WindowAt(ctx, px, py)
	if err != nil {
		if errors.Is(err, ErrWindowInfoUnavailable) {
			return nil
		}
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: fmt.Sprintf("verifying target window at (%d, %d): %v", px, py, err),
		}
	}
	if err := CheckWindowAllowed(win, d.backend.SelfPIDs()); err != nil {
		d.log.Printf("[cua] blocked pointer target window app=%q class=%q title=%q pid=%d: %v", win.AppName, win.Class, win.Title, win.PID, err)
		return err
	}
	return nil
}

func (d *Dispatcher) checkKeyboardTarget(ctx context.Context) error {
	win, err := d.backend.ActiveWindow(ctx)
	if err != nil {
		if errors.Is(err, ErrWindowInfoUnavailable) {
			return nil
		}
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: fmt.Sprintf("verifying active window for keyboard input: %v", err),
		}
	}
	if err := CheckWindowAllowed(win, d.backend.SelfPIDs()); err != nil {
		d.log.Printf("[cua] blocked keyboard target window app=%q class=%q title=%q pid=%d: %v", win.AppName, win.Class, win.Title, win.PID, err)
		return err
	}
	return nil
}

func (d *Dispatcher) desktopBounds(ctx context.Context) (image.Rectangle, error) {
	if bp, ok := d.backend.(boundsProvider); ok {
		bounds, err := bp.ScreenBounds(ctx)
		if err == nil && bounds.Dx() > 0 && bounds.Dy() > 0 {
			return bounds, nil
		}
		if err != nil {
			return image.Rectangle{}, err
		}
	}
	capData, err := d.backend.Capture(ctx)
	if err != nil {
		return image.Rectangle{}, err
	}
	if capData.Bounds.Dx() > 0 && capData.Bounds.Dy() > 0 {
		return capData.Bounds, nil
	}
	if capData.Image != nil {
		return capData.Image.Bounds(), nil
	}
	return image.Rectangle{}, errors.New("invalid capture bounds")
}

func (d *Dispatcher) runOpLocked(ctx context.Context, action string, args map[string]any, result map[string]any) (bool, error) {
	switch action {
	case "click", "double_click", "triple_click", "right_click", "middle_click":
		x, y, ok := coordArgs(args, "x", "y")
		if !ok {
			return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "missing required coordinates x and y (0-999)"}
		}
		btn := ButtonLeft
		repeats := defaultClickRepeats
		switch action {
		case "double_click":
			repeats = 2
		case "triple_click":
			repeats = 3
		case "right_click":
			btn = ButtonRight
		case "middle_click":
			btn = ButtonMiddle
		}
		if action != "click" {
			if hasNonNullArg(args, "button") {
				return false, &PolicyError{Code: ErrCodeInvalidParams, Message: fmt.Sprintf("%s does not accept a button override", action)}
			}
			if hasNonNullArg(args, "repeats") {
				return false, &PolicyError{Code: ErrCodeInvalidParams, Message: fmt.Sprintf("%s does not accept a repeats override", action)}
			}
		} else {
			if rawBtn, ok := firstStringArg(args, "button"); ok && strings.TrimSpace(rawBtn) != "" {
				switch strings.ToLower(strings.TrimSpace(rawBtn)) {
				case "left":
					btn = ButtonLeft
				case "right":
					btn = ButtonRight
				case "middle":
					btn = ButtonMiddle
				default:
					return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "invalid mouse button"}
				}
			}
			if hasNonNullArg(args, "repeats") {
				rv, ok := floatArg(args, "repeats")
				if !ok {
					return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "invalid repeats value"}
				}
				repeats = int(rv)
				if repeats < 1 {
					repeats = 1
				}
				if repeats > maxClickRepeats {
					repeats = maxClickRepeats
				}
			}
		}
		if err := d.checkPointerTarget(ctx, x, y); err != nil {
			return false, err
		}
		if err := d.backend.Click(ctx, x, y, btn, repeats); err != nil {
			return false, err
		}
		result["x"] = strconv.Itoa(ClampCoord(x))
		result["y"] = strconv.Itoa(ClampCoord(y))
		return true, nil

	case "mouse_down", "mouse_up":
		x, y, ok := coordArgs(args, "x", "y")
		if !ok {
			return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "missing required coordinates x and y (0-999)"}
		}
		btn := ButtonLeft
		if rawBtn, ok := firstStringArg(args, "button"); ok && strings.TrimSpace(rawBtn) != "" {
			switch strings.ToLower(strings.TrimSpace(rawBtn)) {
			case "left":
				btn = ButtonLeft
			case "right":
				btn = ButtonRight
			case "middle":
				btn = ButtonMiddle
			default:
				return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "invalid mouse button"}
			}
		}
		pb, ok := d.backend.(pointerButtonBackend)
		if !ok {
			return false, &PolicyError{Code: ErrCodeUnsupportedPlatform, Message: fmt.Sprintf("%s is not supported by backend %s", action, d.backend.Name())}
		}
		if err := d.checkPointerTarget(ctx, x, y); err != nil {
			return false, err
		}
		down := action == "mouse_down"
		if err := pb.MouseButton(ctx, x, y, btn, down); err != nil {
			return false, err
		}
		if down {
			d.trackHeldButtonLocked(btn)
		} else {
			d.untrackHeldButtonLocked(btn)
		}
		result["x"] = strconv.Itoa(ClampCoord(x))
		result["y"] = strconv.Itoa(ClampCoord(y))
		result["button"] = string(btn)
		return true, nil

	case "move":
		x, y, ok := coordArgs(args, "x", "y")
		if !ok {
			return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "missing required coordinates x and y (0-999)"}
		}
		if err := d.checkPointerTarget(ctx, x, y); err != nil {
			return false, err
		}
		if err := d.backend.Move(ctx, x, y); err != nil {
			return false, err
		}
		result["x"] = strconv.Itoa(ClampCoord(x))
		result["y"] = strconv.Itoa(ClampCoord(y))
		return true, nil

	case "drag_and_drop":
		sx, sy, ok1 := coordArgs(args, "start_x", "start_y")
		ex, ey, ok2 := coordArgs(args, "end_x", "end_y")
		if !ok1 || !ok2 {
			return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "missing required start_x/start_y/end_x/end_y coordinates"}
		}
		if err := d.checkPointerTarget(ctx, sx, sy); err != nil {
			return false, err
		}
		if err := d.checkPointerTarget(ctx, ex, ey); err != nil {
			return false, err
		}
		if err := d.backend.Drag(ctx, sx, sy, ex, ey); err != nil {
			return false, err
		}
		return true, nil

	case "scroll":
		x, y, ok := coordArgs(args, "x", "y")
		if !ok {
			return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "missing required scroll coordinates x and y"}
		}
		rawDir, _ := firstStringArg(args, "direction")
		dir := ScrollDirection(strings.ToLower(strings.TrimSpace(rawDir)))
		switch dir {
		case ScrollUp, ScrollDown, ScrollLeft, ScrollRight:
		default:
			return false, &PolicyError{Code: ErrCodeInvalidParams, Message: fmt.Sprintf("invalid scroll direction %q", rawDir)}
		}
		clicks := defaultScrollClicks
		if hasNonNullArg(args, "magnitude_in_wheel_clicks") {
			mag, ok := floatArg(args, "magnitude_in_wheel_clicks")
			if !ok {
				return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "magnitude_in_wheel_clicks must be a finite number"}
			}
			if mag < minScrollClicks {
				mag = minScrollClicks
			}
			if mag > maxScrollClicks {
				mag = maxScrollClicks
			}
			clicks = int(mag)
		}
		if err := d.checkPointerTarget(ctx, x, y); err != nil {
			return false, err
		}
		if err := d.backend.Scroll(ctx, x, y, dir, clicks); err != nil {
			return false, err
		}
		result["direction"] = string(dir)
		return true, nil

	case "type":
		text, ok := firstStringArg(args, "text")
		if !ok || text == "" {
			return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "missing required argument text"}
		}
		text = strings.ReplaceAll(text, "\r\n", "\n")
		if err := CheckTypedTextAllowed(text); err != nil {
			return false, err
		}
		if err := d.checkKeyboardTarget(ctx); err != nil {
			return false, err
		}
		if err := d.backend.TypeText(ctx, text); err != nil {
			return false, err
		}
		if boolArg(args, "press_enter") {
			enterSpec, _, _ := LookupKey("return")
			if err := d.backend.KeyEvent(ctx, enterSpec, true, true); err != nil {
				return false, err
			}
		}
		result["length"] = strconv.Itoa(len([]rune(text)))
		return true, nil

	case "press_key", "key_down", "key_up":
		rawKey, ok := firstStringArg(args, "key")
		if !ok || strings.TrimSpace(rawKey) == "" {
			return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "missing required argument key"}
		}
		spec, mappedCmd, err := LookupKey(rawKey)
		if err != nil {
			return false, err
		}
		if err := d.checkKeyboardTarget(ctx); err != nil {
			return false, err
		}
		if mappedCmd {
			result["key_mapping_note"] = "mapped macOS cmd key to Linux ctrl"
		}
		if action == "key_down" {
			if err := CheckHotkeyAllowed(d.chordWithHeldLocked([]KeySpec{spec})); err != nil {
				return false, err
			}
			if err := d.backend.KeyEvent(ctx, spec, true, false); err != nil {
				return false, err
			}
			d.trackHeldKeyLocked(spec)
		} else if action == "key_up" {
			if err := d.backend.KeyEvent(ctx, spec, false, true); err != nil {
				return false, err
			}
			d.untrackHeldKeyLocked(spec)
		} else {
			if err := CheckHotkeyAllowed(d.chordWithHeldLocked([]KeySpec{spec})); err != nil {
				return false, err
			}
			if err := d.backend.KeyEvent(ctx, spec, true, true); err != nil {
				return false, err
			}
		}
		result["key"] = spec.Canonical
		return true, nil

	case "hotkey":
		names := stringListArg(args, "keys")
		specs, mappedCmd, err := ParseKeyList(names)
		if err != nil {
			return false, err
		}
		if err := CheckHotkeyAllowed(d.chordWithHeldLocked(specs)); err != nil {
			return false, err
		}
		if err := d.checkKeyboardTarget(ctx); err != nil {
			return false, err
		}
		if err := d.backend.Hotkey(ctx, specs); err != nil {
			return false, err
		}
		for _, spec := range specs {
			d.untrackHeldKeyLocked(spec)
		}
		canonNames := make([]string, len(specs))
		for i, s := range specs {
			canonNames[i] = s.Canonical
		}
		result["keys"] = strings.Join(canonNames, "+")
		if mappedCmd {
			result["key_mapping_note"] = "mapped macOS cmd modifier to Linux ctrl"
		}
		return true, nil

	case "take_screenshot":
		if savePath, ok := firstStringArg(args, "save_path"); ok && strings.TrimSpace(savePath) != "" {
			return false, &PolicyError{
				Code:    ErrCodeUnknownOperation,
				Message: "take_screenshot save_path is not yet supported on Linux",
			}
		}
		if boolArg(args, "deliverable") {
			result["deliverable"] = "true"
		}
		return false, nil

	case "open_app":
		appName, ok := firstStringArg(args, "app_name", "AppName")
		if !ok || strings.TrimSpace(appName) == "" {
			return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "missing required argument AppName"}
		}
		if err := CheckWindowQueryAllowed(appName); err != nil {
			return false, err
		}
		win, err := d.backend.LaunchApp(ctx, strings.TrimSpace(appName))
		if err != nil {
			return false, err
		}
		result["app_name"] = strings.TrimSpace(appName)
		if win.AppName != "" {
			result["app_name"] = win.AppName
		}
		if win.Title != "" {
			result["window_title"] = win.Title
		}
		return true, nil

	case "open_file":
		rawPath, ok := firstStringArg(args, "path", "Path")
		if !ok || strings.TrimSpace(rawPath) == "" {
			return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "missing required argument path"}
		}
		resolvedPath, err := CheckOpenFilePathAllowed(rawPath)
		if err != nil {
			return false, err
		}
		if opener, ok := d.backend.(fileOpenerBackend); ok {
			if err := opener.OpenFile(ctx, resolvedPath); err != nil {
				return false, err
			}
		} else if err := openLinuxLocalFile(ctx, resolvedPath); err != nil {
			return false, err
		}
		result["path"] = resolvedPath
		return true, nil

	case "get_clipboard":
		var text string
		var err error
		if cb, ok := d.backend.(clipboardBackend); ok {
			text, err = cb.GetClipboard(ctx)
		} else {
			text, err = readLinuxClipboard(ctx)
		}
		if err != nil {
			return false, err
		}
		text, truncated := truncateUTF8Bytes(text, MaxClipboardBytes)
		result["text"] = text
		result["length"] = strconv.Itoa(len([]rune(text)))
		result["truncated"] = strconv.FormatBool(truncated)
		return false, nil

	case "set_clipboard":
		text, ok := firstStringArg(args, "text")
		if !ok {
			return false, &PolicyError{Code: ErrCodeInvalidParams, Message: "missing required argument text"}
		}
		if err := CheckClipboardWriteAllowed(text); err != nil {
			return false, err
		}
		if cb, ok := d.backend.(clipboardBackend); ok {
			if err := cb.SetClipboard(ctx, text); err != nil {
				return false, err
			}
		} else if err := writeLinuxClipboard(ctx, text); err != nil {
			return false, err
		}
		result["characters_set"] = strconv.Itoa(len([]rune(text)))
		return false, nil

	case "read_screen", "read_som", "click_element":
		// shortcut: AT-SPI2 accessibility tree / Set-of-Mark indexing not yet ported to Go connector; upgrade when adding Linux a11y CUA backend.
		return false, &PolicyError{Code: ErrCodeUnsupportedPlatform, Message: fmt.Sprintf("%s is not yet supported on Linux", action)}

	default:
		return false, &PolicyError{Code: ErrCodeUnknownOperation, Message: fmt.Sprintf("%s is not yet supported on Linux", action)}
	}
}

func (d *Dispatcher) captureResult(ctx context.Context, action string, result map[string]any) map[string]any {
	capData, err := d.backend.Capture(ctx)
	if err != nil {
		return errResult(action, err)
	}
	encoded, err := EncodeScreenCapture(capData.Image, DefaultMaxScreenshotWidth)
	if err != nil {
		return errResult(action, err)
	}
	result["platform"] = "linux"
	result["screen_width"] = strconv.Itoa(encoded.Width)
	result["screen_height"] = strconv.Itoa(encoded.Height)
	result["screenshot"] = &proto.RobinImage{
		WidthPx:  int32(encoded.Width),
		HeightPx: int32(encoded.Height),
		Value: &proto.RobinBlob{
			Content: encoded.JPEG,
		},
	}

	if _, hasApp := result["app_name"]; !hasApp {
		if capData.ActiveApp != "" {
			result["app_name"] = capData.ActiveApp
		} else if win, werr := d.backend.ActiveWindow(ctx); werr == nil {
			if win.AppName != "" {
				result["app_name"] = win.AppName
			}
			if _, hasTitle := result["window_title"]; !hasTitle && win.Title != "" {
				result["window_title"] = win.Title
			}
		}
	}
	if _, hasTitle := result["window_title"]; !hasTitle && capData.ActiveTitle != "" {
		result["window_title"] = capData.ActiveTitle
	}
	return result
}

func ctxError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return &PolicyError{Code: ErrCodeClientTimeout, Message: "computer use action timed out"}
		}
		return &PolicyError{Code: ErrCodeUserStopped, Message: "computer use was stopped"}
	}
	return nil
}

func errResult(action string, err error) map[string]any {
	var pe *PolicyError
	if errors.As(err, &pe) && pe != nil {
		code := pe.Code
		if code == "" {
			code = ErrCodeExecutionFailed
		}
		return MakeErrorStruct(action, code, pe.Message)
	}
	if errors.Is(err, context.Canceled) {
		return MakeErrorStruct(action, ErrCodeUserStopped, "computer use was stopped")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return MakeErrorStruct(action, ErrCodeClientTimeout, "computer use action timed out")
	}
	return MakeErrorStruct(action, ErrCodeExecutionFailed, err.Error())
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctxError(ctx)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctxError(ctx)
	case <-t.C:
		return nil
	}
}

func hasNonNullArg(args map[string]any, key string) bool {
	v, ok := args[key]
	return ok && v != nil
}

func firstStringArg(args map[string]any, keys ...string) (string, bool) {
	for _, k := range keys {
		v, ok := args[k]
		if !ok || v == nil {
			continue
		}
		if s, ok := v.(string); ok {
			return s, true
		}
	}
	return "", false
}

func boolArg(args map[string]any, key string) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(x))
		return err == nil && b
	case float64:
		return x != 0
	case int:
		return x != 0
	default:
		return false
	}
}

func floatArg(args map[string]any, key string) (float64, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false
	}
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case float32:
		f = float64(x)
	case int:
		f = float64(x)
	case int32:
		f = float64(x)
	case int64:
		f = float64(x)
	case uint:
		f = float64(x)
	case uint64:
		f = float64(x)
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0, false
		}
		f = parsed
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func coordArgs(args map[string]any, xKey, yKey string) (int, int, bool) {
	fx, okX := floatArg(args, xKey)
	fy, okY := floatArg(args, yKey)
	if !okX || !okY {
		return 0, 0, false
	}
	return int(math.Round(fx)), int(math.Round(fy)), true
}

func stringListArg(args map[string]any, key string) []string {
	v, ok := args[key]
	if !ok || v == nil {
		return nil
	}
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return nil
		}
		if s == "+" {
			return []string{"+"}
		}
		parts := strings.Split(s, "+")
		out := make([]string, 0, len(parts))
		for i := 0; i < len(parts); i++ {
			t := strings.TrimSpace(parts[i])
			if t != "" {
				out = append(out, t)
				continue
			}
			// Preserve literal "+" keys when written as "++" (e.g. "ctrl++", "ctrl+shift++").
			if i+1 < len(parts) && strings.TrimSpace(parts[i+1]) == "" {
				out = append(out, "+")
				i++
			}
		}
		return out
	default:
		return nil
	}
}
