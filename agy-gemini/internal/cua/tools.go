package cua

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agy-gemini/internal/tools"
)

const (
	groupCUA       = "desktop_computer_use_agent"
	maxWaitSeconds = 60.0
)

// Service exposes the Linux-applicable desktop_computer_use_agent operations backed by a Backend.
type Service struct {
	backend Backend

	mu      sync.RWMutex
	lastSOM []SOMElement
}

// NewService constructs a CUA tool Service. If backend is nil, NewLinuxBackend() is used.
func NewService(backend Backend) *Service {
	if backend == nil {
		backend = NewLinuxBackend()
	}
	return &Service{backend: backend}
}

// Backend returns the underlying Backend.
func (s *Service) Backend() Backend {
	return s.backend
}

// Register registers all Linux-applicable desktop_computer_use_agent operations in reg
// (excludes macOS-only run_applescript).
func (s *Service) Register(reg *tools.Registry) {
	if reg == nil {
		return
	}
	coordSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"x":     map[string]any{"type": "integer"},
			"y":     map[string]any{"type": "integer"},
			"phase": map[string]any{"type": "string"},
		},
		"required": []string{"x", "y"},
	}
	keySchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"key":   map[string]any{"type": "string"},
			"phase": map[string]any{"type": "string"},
		},
		"required": []string{"key"},
	}
	phaseOnlySchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"phase": map[string]any{"type": "string"},
		},
	}

	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "click", Description: "Left clicks at the coordinate.", Gate: "cua_granular", InputSchema: coordSchema}, s.makeClickHandler(1, 1))
	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "double_click", Description: "Double clicks at the coordinate.", Gate: "cua_granular", InputSchema: coordSchema}, s.makeClickHandler(1, 2))
	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "triple_click", Description: "Triple clicks at the coordinate.", Gate: "cua_granular", InputSchema: coordSchema}, s.makeClickHandler(1, 3))
	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "right_click", Description: "Right clicks at the coordinate.", Gate: "cua_granular", InputSchema: coordSchema}, s.makeClickHandler(3, 1))
	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "middle_click", Description: "Middle clicks at the coordinate.", Gate: "cua_granular", InputSchema: coordSchema}, s.makeClickHandler(2, 1))

	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "mouse_down", Description: "Presses and holds the mouse button at the coordinate.", Gate: "cua_pointer_primitives", InputSchema: coordSchema}, s.handleMouseDown)
	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "mouse_up", Description: "Releases the mouse button at the coordinate.", Gate: "cua_pointer_primitives", InputSchema: coordSchema}, s.handleMouseUp)

	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "move", Description: "Move the cursor to the specified position.", Gate: "cua_granular", InputSchema: coordSchema}, s.handleMove)

	reg.Register(tools.ToolSpec{
		Group:       groupCUA,
		Name:        "drag_and_drop",
		Description: "Drags item from start_x/start_y to end_x/end_y.",
		Gate:        "cua_granular",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"start_x": map[string]any{"type": "integer"},
				"start_y": map[string]any{"type": "integer"},
				"end_x":   map[string]any{"type": "integer"},
				"end_y":   map[string]any{"type": "integer"},
				"phase":   map[string]any{"type": "string"},
			},
			"required": []string{"start_x", "start_y", "end_x", "end_y"},
		},
	}, s.handleDragAndDrop)

	reg.Register(tools.ToolSpec{
		Group:       groupCUA,
		Name:        "scroll",
		Description: "Scrolls up, down, left, or right at a coordinate.",
		Gate:        "cua_granular",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"x":                         map[string]any{"type": "integer"},
				"y":                         map[string]any{"type": "integer"},
				"direction":                 map[string]any{"type": "string"},
				"magnitude_in_wheel_clicks": map[string]any{"type": "integer"},
				"phase":                     map[string]any{"type": "string"},
			},
			"required": []string{"x", "y", "direction"},
		},
	}, s.handleScroll)

	reg.Register(tools.ToolSpec{
		Group:       groupCUA,
		Name:        "type",
		Description: "Types text.",
		Gate:        "cua_granular",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text":        map[string]any{"type": "string"},
				"press_enter": map[string]any{"type": "boolean"},
				"phase":       map[string]any{"type": "string"},
			},
			"required": []string{"text"},
		},
	}, s.handleType)

	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "press_key", Description: "Press the specified key and release it.", Gate: "cua_granular", InputSchema: keySchema}, s.handlePressKey)
	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "key_down", Description: "Presses and holds the specified key.", Gate: "cua_granular", InputSchema: keySchema}, s.handleKeyDown)
	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "key_up", Description: "Releases the specified key.", Gate: "cua_granular", InputSchema: keySchema}, s.handleKeyUp)

	reg.Register(tools.ToolSpec{
		Group:       groupCUA,
		Name:        "hotkey",
		Description: "Presses a key combination.",
		Gate:        "cua_granular",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"keys":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"phase": map[string]any{"type": "string"},
			},
			"required": []string{"keys"},
		},
	}, s.handleHotkey)

	reg.Register(tools.ToolSpec{
		Group:       groupCUA,
		Name:        "wait",
		Description: "Waits for the specified number of seconds.",
		Gate:        "cua_granular",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"seconds": map[string]any{"type": "number"},
				"phase":   map[string]any{"type": "string"},
			},
		},
	}, s.handleWait)

	reg.Register(tools.ToolSpec{
		Group:       groupCUA,
		Name:        "take_screenshot",
		Description: "Returns a screenshot of the desktop GUI and optionally saves PNG to a connected folder.",
		ReadOnly:    true,
		Gate:        "cua_granular",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"save_path": map[string]any{"type": "string"},
				"phase":     map[string]any{"type": "string"},
			},
		},
	}, s.handleTakeScreenshot)

	reg.Register(tools.ToolSpec{
		Group:       groupCUA,
		Name:        "open_app",
		Description: "Launch a Linux desktop application by display name, desktop ID, or default_web_browser.",
		Gate:        "cua_granular",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"AppName": map[string]any{"type": "string"},
				"phase":   map[string]any{"type": "string"},
			},
			"required": []string{"AppName"},
		},
	}, s.handleOpenApp)

	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "read_screen", Description: "Read the full accessibility tree of the active application.", ReadOnly: true, Gate: "cua_granular", InputSchema: phaseOnlySchema}, s.handleReadScreen)
	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "read_som", Description: "Set-of-Marks element enumeration for the active application.", ReadOnly: true, Gate: "cua_granular", InputSchema: phaseOnlySchema}, s.handleReadSOM)

	reg.Register(tools.ToolSpec{
		Group:       groupCUA,
		Name:        "click_element",
		Description: "Click an element by index from read_som result.",
		Gate:        "cua_granular",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"ElementIndex": map[string]any{"type": "integer"},
				"phase":        map[string]any{"type": "string"},
			},
			"required": []string{"ElementIndex"},
		},
	}, s.handleClickElement)

	reg.Register(tools.ToolSpec{Group: groupCUA, Name: "get_clipboard", Description: "Read the current system clipboard content.", ReadOnly: true, Gate: "cua_granular", InputSchema: phaseOnlySchema}, s.handleGetClipboard)

	reg.Register(tools.ToolSpec{
		Group:       groupCUA,
		Name:        "set_clipboard",
		Description: "Set the system clipboard to the given text.",
		Gate:        "cua_granular",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"Text":  map[string]any{"type": "string"},
				"phase": map[string]any{"type": "string"},
			},
			"required": []string{"Text"},
		},
	}, s.handleSetClipboard)

	reg.Register(tools.ToolSpec{
		Group:       groupCUA,
		Name:        "run_script",
		Description: "Runs a sandboxed CUA script with cua.* desktop automation primitives (requires approval).",
		Destructive: true,
		Gate:        "cua_script",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"Script": map[string]any{"type": "string"},
				"Reset":  map[string]any{"type": "boolean"},
				"phase":  map[string]any{"type": "string"},
			},
			"required": []string{"Script"},
		},
	}, s.handleRunScript)
}

func (s *Service) resolveCoords(ctx context.Context, args map[string]any, xKey, yKey string) (int, int, int, int, error) {
	if _, ok := args[xKey]; !ok {
		return 0, 0, 0, 0, fmt.Errorf("%s is required", xKey)
	}
	if _, ok := args[yKey]; !ok {
		return 0, 0, 0, 0, fmt.Errorf("%s is required", yKey)
	}
	nx := tools.ArgInt(args, xKey, 0)
	ny := tools.ArgInt(args, yKey, 0)
	if nx < 0 || nx > 999 || ny < 0 || ny > 999 {
		return 0, 0, 0, 0, fmt.Errorf("coordinates (%d, %d) out of normalized 0..999 range", nx, ny)
	}
	geo, err := s.backend.ScreenSize(ctx)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	px, py := CoordToPixel(nx, ny, geo)
	return nx, ny, px, py, nil
}

func (s *Service) makeClickHandler(button, count int) tools.ToolHandler {
	return func(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
		nx, ny, px, py, err := s.resolveCoords(ctx, args, "x", "y")
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		if err := s.backend.Click(ctx, px, py, button, count); err != nil {
			return tools.ErrorResult(err.Error())
		}
		return tools.OKResult(map[string]any{
			"x":       nx,
			"y":       ny,
			"pixel_x": px,
			"pixel_y": py,
			"button":  button,
			"count":   count,
		})
	}
}

func (s *Service) handleMouseDown(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	nx, ny, px, py, err := s.resolveCoords(ctx, args, "x", "y")
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if err := s.backend.MouseDown(ctx, px, py, 1); err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{"x": nx, "y": ny, "pixel_x": px, "pixel_y": py})
}

func (s *Service) handleMouseUp(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	nx, ny, px, py, err := s.resolveCoords(ctx, args, "x", "y")
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if err := s.backend.MouseUp(ctx, px, py, 1); err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{"x": nx, "y": ny, "pixel_x": px, "pixel_y": py})
}

func (s *Service) handleMove(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	nx, ny, px, py, err := s.resolveCoords(ctx, args, "x", "y")
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if err := s.backend.Move(ctx, px, py); err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{"x": nx, "y": ny, "pixel_x": px, "pixel_y": py})
}

func (s *Service) handleDragAndDrop(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	snx, sny, spx, spy, err := s.resolveCoords(ctx, args, "start_x", "start_y")
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	enx, eny, epx, epy, err := s.resolveCoords(ctx, args, "end_x", "end_y")
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if err := s.backend.DragAndDrop(ctx, spx, spy, epx, epy); err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{
		"start_x": snx, "start_y": sny,
		"end_x": enx, "end_y": eny,
		"start_pixel_x": spx, "start_pixel_y": spy,
		"end_pixel_x": epx, "end_pixel_y": epy,
	})
}

func (s *Service) handleScroll(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	nx, ny, px, py, err := s.resolveCoords(ctx, args, "x", "y")
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	direction := strings.ToLower(strings.TrimSpace(tools.ArgString(args, "direction", "")))
	if direction != "up" && direction != "down" && direction != "left" && direction != "right" {
		return tools.ErrorfResult("invalid direction %q: must be up, down, left, or right", direction)
	}
	clicks := tools.ArgInt(args, "magnitude_in_wheel_clicks", 3)
	if clicks <= 0 {
		clicks = 3
	}
	if err := s.backend.Scroll(ctx, px, py, direction, clicks); err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{
		"x":                         nx,
		"y":                         ny,
		"direction":                 direction,
		"magnitude_in_wheel_clicks": clicks,
	})
}

func (s *Service) handleType(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	if _, ok := args["text"]; !ok {
		return tools.ErrorResult("text is required")
	}
	text := tools.ArgString(args, "text", "")
	pressEnter := tools.ArgBool(args, "press_enter", false)
	if err := s.backend.Type(ctx, text, pressEnter); err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{
		"typed":       len(text),
		"press_enter": pressEnter,
	})
}

func (s *Service) handlePressKey(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	rawKey := tools.ArgString(args, "key", "")
	ks := NormalizeKeySym(rawKey)
	if ks == "" {
		return tools.ErrorResult("key is required")
	}
	if err := s.backend.PressKey(ctx, ks); err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{"key": ks})
}

func (s *Service) handleKeyDown(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	rawKey := tools.ArgString(args, "key", "")
	ks := NormalizeKeySym(rawKey)
	if ks == "" {
		return tools.ErrorResult("key is required")
	}
	if err := s.backend.KeyDown(ctx, ks); err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{"key": ks})
}

func (s *Service) handleKeyUp(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	rawKey := tools.ArgString(args, "key", "")
	ks := NormalizeKeySym(rawKey)
	if ks == "" {
		return tools.ErrorResult("key is required")
	}
	if err := s.backend.KeyUp(ctx, ks); err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{"key": ks})
}

func (s *Service) handleHotkey(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	rawKeys, ok := tools.ArgStringSlice(args, "keys")
	if !ok || len(rawKeys) == 0 {
		return tools.ErrorResult("keys is required and must be non-empty")
	}
	norm := make([]string, 0, len(rawKeys))
	for _, k := range rawKeys {
		ks := NormalizeKeySym(k)
		if ks != "" {
			norm = append(norm, ks)
		}
	}
	if len(norm) == 0 {
		return tools.ErrorResult("keys must contain at least one valid key")
	}
	if err := s.backend.Hotkey(ctx, norm); err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{"keys": norm})
}

func (s *Service) handleWait(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	secs := tools.ArgFloat(args, "seconds", 1.0)
	if secs < 0 {
		secs = 0
	}
	if secs > maxWaitSeconds {
		secs = maxWaitSeconds
	}
	dur := time.Duration(secs * float64(time.Second))
	if dur > 0 {
		select {
		case <-ctx.Done():
			return tools.ErrorResult(ctx.Err().Error())
		case <-time.After(dur):
		}
	}
	return tools.OKResult(map[string]any{"waited_seconds": secs})
}

func (s *Service) handleTakeScreenshot(ctx context.Context, ectx *tools.ExecContext, args map[string]any) tools.ToolResult {
	savePath := strings.TrimSpace(tools.ArgString(args, "save_path", ""))
	var authorizedPath string
	if savePath != "" {
		if ectx == nil || ectx.Folders == nil {
			return tools.ErrorResult("save_path requires an active ConnectedFolderStore")
		}
		var err error
		authorizedPath, err = ectx.Folders.AuthorizePath(ectx.ConversationID, savePath, ectx.AgentHome, ectx.WorkspaceDir)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
	}

	pngBytes, err := s.backend.Screenshot(ctx)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if len(pngBytes) == 0 {
		return tools.ErrorResult("screenshot returned empty image")
	}

	out := map[string]any{
		"mime_type":  "image/png",
		"size_bytes": len(pngBytes),
	}
	if authorizedPath != "" {
		if err := os.MkdirAll(filepath.Dir(authorizedPath), 0o755); err != nil {
			return tools.ErrorfResult("create screenshot directory: %v", err)
		}
		if err := os.WriteFile(authorizedPath, pngBytes, 0o644); err != nil {
			return tools.ErrorfResult("save screenshot: %v", err)
		}
		out["saved_path"] = authorizedPath
	}

	return tools.OKResult(out, tools.ImageBlob{
		MimeType: "image/png",
		Data:     pngBytes,
		Name:     "screenshot.png",
	})
}

func (s *Service) handleOpenApp(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	appName := strings.TrimSpace(tools.ArgString(args, "AppName", ""))
	if appName == "" {
		return tools.ErrorResult("AppName is required")
	}
	launched, err := s.backend.OpenApp(ctx, appName)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{
		"app":                   launched,
		"applescript_supported": "false",
	})
}

func (s *Service) handleReadScreen(ctx context.Context, _ *tools.ExecContext, _ map[string]any) tools.ToolResult {
	tree, err := s.backend.ReadScreen(ctx)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{
		"ui_state": tree,
	})
}

func (s *Service) handleReadSOM(ctx context.Context, _ *tools.ExecContext, _ map[string]any) tools.ToolResult {
	elems, err := s.backend.ReadSOM(ctx)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	s.mu.Lock()
	s.lastSOM = make([]SOMElement, len(elems))
	copy(s.lastSOM, elems)
	s.mu.Unlock()

	return tools.OKResult(map[string]any{
		"elements": elems,
		"count":    len(elems),
		"text":     FormatSOMList(elems),
	})
}

func (s *Service) handleClickElement(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	if _, ok := args["ElementIndex"]; !ok {
		return tools.ErrorResult("ElementIndex is required")
	}
	idx := tools.ArgInt(args, "ElementIndex", -1)
	if idx <= 0 {
		return tools.ErrorfResult("invalid ElementIndex %d", idx)
	}

	s.mu.RLock()
	elems := s.lastSOM
	s.mu.RUnlock()

	if len(elems) == 0 {
		// Automatically refresh SOM if not yet cached.
		var err error
		elems, err = s.backend.ReadSOM(ctx)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		s.mu.Lock()
		s.lastSOM = elems
		s.mu.Unlock()
	}

	var target *SOMElement
	for i := range elems {
		if elems[i].Index == idx {
			target = &elems[i]
			break
		}
	}
	if target == nil {
		return tools.ErrorfResult("element index %d not found in read_som results", idx)
	}

	geo, err := s.backend.ScreenSize(ctx)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	px, py := CoordToPixel(target.X, target.Y, geo)
	if err := s.backend.Click(ctx, px, py, 1, 1); err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{
		"element_index": target.Index,
		"role":          target.Role,
		"name":          target.Name,
		"x":             target.X,
		"y":             target.Y,
		"pixel_x":       px,
		"pixel_y":       py,
	})
}

func (s *Service) handleGetClipboard(ctx context.Context, _ *tools.ExecContext, _ map[string]any) tools.ToolResult {
	text, err := s.backend.GetClipboard(ctx)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{"text": text})
}

func (s *Service) handleSetClipboard(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	if _, ok := args["Text"]; !ok {
		return tools.ErrorResult("Text is required")
	}
	text := tools.ArgString(args, "Text", "")
	if err := s.backend.SetClipboard(ctx, text); err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{"length": len(text)})
}

func (s *Service) handleRunScript(ctx context.Context, ectx *tools.ExecContext, args map[string]any) tools.ToolResult {
	script := strings.TrimSpace(tools.ArgString(args, "Script", ""))
	if script == "" {
		return tools.ErrorResult("Script is required")
	}
	reset := tools.ArgBool(args, "Reset", false)

	if ectx == nil || ectx.Approve == nil {
		return tools.ErrorResult("run_script requires user approval")
	}
	approved, err := ectx.Approve(ctx, tools.ApprovalRequest{
		ToolName: "run_script",
		Kind:     "cua_script",
		Intent:   tools.ArgString(args, "phase", "Run CUA desktop automation script"),
		Summary:  "Execute Computer Use automation script",
		Details: map[string]any{
			"script": script,
			"reset":  reset,
		},
	})
	if err != nil {
		return tools.ErrorfResult("approval check failed: %v", err)
	}
	if !approved {
		return tools.ErrorResult("user denied permission to execute run_script")
	}

	res, err := s.backend.RunScript(ctx, script, reset, s)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	out := map[string]any{
		"result":   res.Value,
		"ui_state": res.UIState,
	}
	if res.Stdout != "" {
		out["stdout"] = res.Stdout
	}
	return tools.OKResult(out)
}

// dispatchBridgeOp dispatches JSON-RPC ops originating from a run_script sandboxed worker.
func (s *Service) dispatchBridgeOp(ctx context.Context, op string, params map[string]any) (map[string]any, error) {
	var res tools.ToolResult
	switch op {
	case "click":
		res = s.makeClickHandler(1, 1)(ctx, nil, params)
	case "double_click":
		res = s.makeClickHandler(1, 2)(ctx, nil, params)
	case "triple_click":
		res = s.makeClickHandler(1, 3)(ctx, nil, params)
	case "right_click":
		res = s.makeClickHandler(3, 1)(ctx, nil, params)
	case "middle_click":
		res = s.makeClickHandler(2, 1)(ctx, nil, params)
	case "move":
		res = s.handleMove(ctx, nil, params)
	case "drag_and_drop":
		res = s.handleDragAndDrop(ctx, nil, params)
	case "scroll":
		res = s.handleScroll(ctx, nil, params)
	case "type":
		res = s.handleType(ctx, nil, params)
	case "press_key":
		res = s.handlePressKey(ctx, nil, params)
	case "hotkey":
		res = s.handleHotkey(ctx, nil, params)
	case "wait":
		res = s.handleWait(ctx, nil, params)
	case "open_app":
		res = s.handleOpenApp(ctx, nil, params)
	case "read_screen":
		res = s.handleReadScreen(ctx, nil, params)
	case "read_som":
		res = s.handleReadSOM(ctx, nil, params)
	case "get_clipboard":
		res = s.handleGetClipboard(ctx, nil, params)
	case "set_clipboard":
		res = s.handleSetClipboard(ctx, nil, params)
	case "take_screenshot":
		// Inside script bridge without ExecContext, disallow arbitrary disk save_path.
		if tools.ArgString(params, "save_path", "") != "" {
			return nil, fmt.Errorf("save_path inside run_script requires connected folder authorization")
		}
		res = s.handleTakeScreenshot(ctx, nil, params)
	default:
		return nil, fmt.Errorf("unsupported CUA bridge op %q", op)
	}
	if res.IsError {
		return nil, fmt.Errorf("%s", res.Error)
	}
	return res.Output, nil
}
