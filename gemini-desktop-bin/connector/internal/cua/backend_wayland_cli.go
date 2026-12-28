package cua

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// WaylandCLIBackend provides a lightweight fallback using grim/spectacle for capture
// and ydotool/dotool/wtype for input injection when neither RemoteDesktop portal nor
// wlroots virtual input protocols are available.
type WaylandCLIBackend struct {
	mu         sync.Mutex
	selfPID    map[int]bool
	lastBounds image.Rectangle
	grim       string
	ydotool    string
	dotool     string
	wtype      string
}

// ProbeWaylandCLI reports whether a minimal Wayland CLI input+capture combination is installed.
func ProbeWaylandCLI() bool {
	_, hasGrim := exec.LookPath("grim")
	_, hasSpec := exec.LookPath("spectacle")
	_, hasYdo := exec.LookPath("ydotool")
	_, hasDo := exec.LookPath("dotool")
	_, hasWtype := exec.LookPath("wtype")
	return (hasGrim == nil || hasSpec == nil) && (hasYdo == nil || hasDo == nil || hasWtype == nil)
}

// NewWaylandCLIBackend builds a WaylandCLIBackend from tools available on PATH.
func NewWaylandCLIBackend(cfg BackendConfig) (*WaylandCLIBackend, error) {
	grim, _ := exec.LookPath("grim")
	ydotool, _ := exec.LookPath("ydotool")
	dotool, _ := exec.LookPath("dotool")
	wtype, _ := exec.LookPath("wtype")
	if grim == "" {
		if spec, err := exec.LookPath("spectacle"); err == nil {
			grim = spec
		}
	}
	if grim == "" || (ydotool == "" && dotool == "" && wtype == "") {
		return nil, errors.New("wayland cli: requires grim/spectacle and ydotool/dotool/wtype")
	}
	return &WaylandCLIBackend{
		selfPID: collectSelfPIDs(cfg.ParentPID),
		grim:    grim,
		ydotool: ydotool,
		dotool:  dotool,
		wtype:   wtype,
	}, nil
}

func (b *WaylandCLIBackend) Name() string {
	return "wayland-cli"
}

func (b *WaylandCLIBackend) SelfPIDs() map[int]bool {
	out := make(map[int]bool, len(b.selfPID))
	for k, v := range b.selfPID {
		out[k] = v
	}
	return out
}

func (b *WaylandCLIBackend) Close() error {
	return nil
}

func (b *WaylandCLIBackend) Capture(ctx context.Context) (CaptureData, error) {
	var (
		out []byte
		err error
	)
	if strings.HasSuffix(b.grim, "spectacle") {
		out, err = exec.CommandContext(ctx, b.grim, "-b", "-n", "-o", "/dev/stdout").Output()
	} else {
		out, err = exec.CommandContext(ctx, b.grim, "-t", "png", "-").Output()
	}
	if err != nil {
		return CaptureData{}, fmt.Errorf("wayland cli capture: %w", err)
	}
	img, _, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		return CaptureData{}, err
	}
	rgba := imageToRGBA(img)
	b.mu.Lock()
	b.lastBounds = rgba.Bounds()
	b.mu.Unlock()
	var app, title string
	if win, werr := b.ActiveWindow(ctx); werr == nil {
		app = win.AppName
		title = win.Title
	}
	return CaptureData{
		Image:       rgba,
		Bounds:      rgba.Bounds(),
		ActiveApp:   app,
		ActiveTitle: title,
	}, nil
}

func (b *WaylandCLIBackend) ScreenBounds(_ context.Context) (image.Rectangle, error) {
	b.mu.Lock()
	bounds := b.lastBounds
	b.mu.Unlock()
	if bounds.Dx() > 0 && bounds.Dy() > 0 {
		return bounds, nil
	}
	return image.Rect(0, 0, 1920, 1080), nil
}

func (b *WaylandCLIBackend) ActiveWindow(ctx context.Context) (WindowInfo, error) {
	return queryCompositorActiveWindow(ctx)
}

func (b *WaylandCLIBackend) WindowAt(_ context.Context, _, _ int) (WindowInfo, error) {
	return WindowInfo{}, ErrWindowInfoUnavailable
}

func (b *WaylandCLIBackend) CheckScreenLocked(ctx context.Context) (bool, error) {
	return checkDBusScreenLocked(ctx)
}

func (b *WaylandCLIBackend) runDotool(ctx context.Context, script string) error {
	cmd := exec.CommandContext(ctx, b.dotool)
	cmd.Stdin = strings.NewReader(script + "\n")
	return cmd.Run()
}

func (b *WaylandCLIBackend) Move(ctx context.Context, normX, normY int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dotool != "" {
		return b.runDotool(ctx, fmt.Sprintf("mouseto %.4f %.4f", float64(ClampCoord(normX))/1000.0, float64(ClampCoord(normY))/1000.0))
	}
	if b.ydotool != "" {
		capData, err := b.Capture(ctx)
		if err != nil {
			return err
		}
		px, py := Denormalize(normX, normY, capData.Bounds)
		return exec.CommandContext(ctx, b.ydotool, "mousemove", "-a", "-x", strconv.Itoa(px), "-y", strconv.Itoa(py)).Run()
	}
	return errors.New("wayland cli: no pointer tool available (need ydotool or dotool)")
}

func (b *WaylandCLIBackend) Click(ctx context.Context, normX, normY int, btn MouseButton, repeats int) error {
	if err := b.Move(ctx, normX, normY); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if repeats < 1 {
		repeats = 1
	}
	if b.dotool != "" {
		name := "left"
		if btn == ButtonRight {
			name = "right"
		} else if btn == ButtonMiddle {
			name = "middle"
		}
		var sb strings.Builder
		for range repeats {
			fmt.Fprintf(&sb, "click %s\n", name)
		}
		return b.runDotool(ctx, sb.String())
	}
	if b.ydotool != "" {
		code := "0xC0"
		if btn == ButtonRight {
			code = "0xC1"
		} else if btn == ButtonMiddle {
			code = "0xC2"
		}
		args := []string{"click", "--repeat", strconv.Itoa(repeats), code}
		return exec.CommandContext(ctx, b.ydotool, args...).Run()
	}
	return errors.New("wayland cli: no click tool available")
}

func formatDotoolTypeScript(text string) string {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	var out []string
	for i, line := range lines {
		if line != "" {
			out = append(out, "type "+line)
		}
		if i < len(lines)-1 {
			out = append(out, "key enter")
		}
	}
	return strings.Join(out, "\n")
}

func (b *WaylandCLIBackend) MouseButton(ctx context.Context, normX, normY int, btn MouseButton, down bool) error {
	if normX >= 0 && normY >= 0 {
		if err := b.Move(ctx, normX, normY); err != nil {
			return err
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dotool != "" {
		name := "left"
		if btn == ButtonRight {
			name = "right"
		} else if btn == ButtonMiddle {
			name = "middle"
		}
		verb := "buttonup"
		if down {
			verb = "buttondown"
		}
		return b.runDotool(ctx, fmt.Sprintf("%s %s", verb, name))
	}
	if b.ydotool != "" {
		base := 0x80
		if down {
			base = 0x40
		}
		offset := 0
		if btn == ButtonRight {
			offset = 1
		} else if btn == ButtonMiddle {
			offset = 2
		}
		return exec.CommandContext(ctx, b.ydotool, "click", fmt.Sprintf("0x%X", base+offset)).Run()
	}
	return errors.New("wayland cli: mouse button requires dotool or ydotool")
}

func (b *WaylandCLIBackend) Drag(ctx context.Context, startX, startY, endX, endY int) error {
	if err := b.Move(ctx, startX, startY); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dotool != "" {
		return b.runDotool(ctx, fmt.Sprintf("buttondown left\nmouseto %.4f %.4f\nbuttonup left", float64(ClampCoord(endX))/1000.0, float64(ClampCoord(endY))/1000.0))
	}
	if b.ydotool != "" {
		bounds := b.lastBounds
		if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
			bounds = image.Rect(0, 0, 1920, 1080)
		}
		sx, sy := Denormalize(startX, startY, bounds)
		ex, ey := Denormalize(endX, endY, bounds)
		if err := exec.CommandContext(ctx, b.ydotool, "click", "0x40").Run(); err != nil {
			return err
		}
		defer func() { _ = exec.CommandContext(ctx, b.ydotool, "click", "0x80").Run() }()
		for i := 1; i <= x11DragSteps; i++ {
			if err := ctxError(ctx); err != nil {
				return err
			}
			nx := sx + (ex-sx)*i/x11DragSteps
			ny := sy + (ey-sy)*i/x11DragSteps
			if err := exec.CommandContext(ctx, b.ydotool, "mousemove", "-a", "-x", strconv.Itoa(nx), "-y", strconv.Itoa(ny)).Run(); err != nil {
				return err
			}
			if err := sleepContext(ctx, x11DragStepDelay); err != nil {
				return err
			}
		}
		return nil
	}
	return errors.New("wayland cli: drag requires dotool or ydotool")
}

func (b *WaylandCLIBackend) Scroll(ctx context.Context, normX, normY int, dir ScrollDirection, clicks int) error {
	if err := b.Move(ctx, normX, normY); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dotool != "" {
		switch dir {
		case ScrollUp:
			return b.runDotool(ctx, fmt.Sprintf("wheel %d", clicks))
		case ScrollDown:
			return b.runDotool(ctx, fmt.Sprintf("wheel %d", -clicks))
		case ScrollLeft:
			return b.runDotool(ctx, fmt.Sprintf("hwheel %d", -clicks))
		case ScrollRight:
			return b.runDotool(ctx, fmt.Sprintf("hwheel %d", clicks))
		}
	}
	if b.ydotool != "" {
		var dx, dy int
		switch dir {
		case ScrollUp:
			dy = clicks
		case ScrollDown:
			dy = -clicks
		case ScrollLeft:
			dx = -clicks
		case ScrollRight:
			dx = clicks
		}
		return exec.CommandContext(ctx, b.ydotool, "mousemove", "-w", "-x", strconv.Itoa(dx), "-y", strconv.Itoa(dy)).Run()
	}
	return errors.New("wayland cli: scroll requires dotool or ydotool")
}

func (b *WaylandCLIBackend) TypeText(ctx context.Context, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.wtype != "" {
		return exec.CommandContext(ctx, b.wtype, "--", text).Run()
	}
	if b.ydotool != "" {
		return exec.CommandContext(ctx, b.ydotool, "type", "--", text).Run()
	}
	if b.dotool != "" {
		script := formatDotoolTypeScript(text)
		if script == "" {
			return nil
		}
		return b.runDotool(ctx, script)
	}
	return errors.New("wayland cli: no typing tool available")
}

func (b *WaylandCLIBackend) KeyEvent(ctx context.Context, key KeySpec, down bool, up bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ydotool != "" && key.EvdevCode > 0 {
		args := []string{"key"}
		wrapShift := key.NeedsShift && !key.IsModifier && down && up
		if wrapShift {
			args = append(args, fmt.Sprintf("%d:1", evdevKeyLeftShift))
		}
		if down {
			args = append(args, fmt.Sprintf("%d:1", key.EvdevCode))
		}
		if up {
			args = append(args, fmt.Sprintf("%d:0", key.EvdevCode))
		}
		if wrapShift {
			args = append(args, fmt.Sprintf("%d:0", evdevKeyLeftShift))
		}
		return exec.CommandContext(ctx, b.ydotool, args...).Run()
	}
	if b.wtype != "" && down && up {
		return exec.CommandContext(ctx, b.wtype, "-k", key.Canonical).Run()
	}
	return errors.New("wayland cli: key event unavailable")
}

func (b *WaylandCLIBackend) Hotkey(ctx context.Context, keys []KeySpec) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	hasShiftKey := false
	needAutoShift := false
	for _, k := range keys {
		if k.Canonical == "shift" || k.Canonical == "shift_r" {
			hasShiftKey = true
		}
		if !k.IsModifier && k.NeedsShift {
			needAutoShift = true
		}
	}
	if b.ydotool != "" {
		args := []string{"key"}
		if needAutoShift && !hasShiftKey {
			args = append(args, fmt.Sprintf("%d:1", evdevKeyLeftShift))
		}
		for _, k := range keys {
			if k.EvdevCode > 0 {
				args = append(args, fmt.Sprintf("%d:1", k.EvdevCode))
			}
		}
		for i := len(keys) - 1; i >= 0; i-- {
			if keys[i].EvdevCode > 0 {
				args = append(args, fmt.Sprintf("%d:0", keys[i].EvdevCode))
			}
		}
		if needAutoShift && !hasShiftKey {
			args = append(args, fmt.Sprintf("%d:0", evdevKeyLeftShift))
		}
		return exec.CommandContext(ctx, b.ydotool, args...).Run()
	}
	if b.dotool != "" {
		parts := make([]string, 0, len(keys)+1)
		if needAutoShift && !hasShiftKey {
			parts = append(parts, "shift")
		}
		for _, k := range keys {
			parts = append(parts, k.Canonical)
		}
		return b.runDotool(ctx, "key "+strings.Join(parts, "+"))
	}
	if b.wtype != "" {
		var mods []string
		var normals []string
		if needAutoShift && !hasShiftKey {
			mods = append(mods, "shift")
		}
		for _, k := range keys {
			if k.IsModifier {
				mods = append(mods, k.Canonical)
			} else {
				normals = append(normals, k.Canonical)
			}
		}
		var args []string
		for _, m := range mods {
			args = append(args, "-M", m)
		}
		for _, n := range normals {
			args = append(args, "-k", n)
		}
		for i := len(mods) - 1; i >= 0; i-- {
			args = append(args, "-m", mods[i])
		}
		return exec.CommandContext(ctx, b.wtype, args...).Run()
	}
	return errors.New("wayland cli: hotkey requires ydotool, dotool, or wtype")
}

func (b *WaylandCLIBackend) ListWindows(ctx context.Context) ([]WindowInfo, error) {
	return listCompositorWindows(ctx)
}

func (b *WaylandCLIBackend) ActivateWindow(ctx context.Context, win WindowInfo) error {
	return activateCompositorWindow(ctx, win)
}

func (b *WaylandCLIBackend) LaunchApp(ctx context.Context, appName string) (WindowInfo, error) {
	return launchLinuxApp(ctx, appName, b.ActiveWindow, b)
}

func (b *WaylandCLIBackend) UserIdle(_ context.Context) (time.Duration, error) {
	return 0, errors.New("wayland cli idle probe unavailable")
}
