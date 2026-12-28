package cua

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"math/bits"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/screensaver"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

const (
	x11KeyPressEvent     byte = 2
	x11KeyReleaseEvent   byte = 3
	x11ButtonPressEvent  byte = 4
	x11ButtonReleaseEvt  byte = 5
	x11MotionNotifyEvent byte = 6

	x11ButtonLeft      byte = 1
	x11ButtonMiddle    byte = 2
	x11ButtonRight     byte = 3
	x11ButtonWheelUp   byte = 4
	x11ButtonWheelDown byte = 5
	x11ButtonWheelLeft byte = 6
	x11ButtonWheelRt   byte = 7

	x11ClickHoldDelay = 25 * time.Millisecond
	x11DragSteps      = 12
	x11DragStepDelay  = 12 * time.Millisecond
)

// X11Backend implements Backend using pure-Go X11/XTEST via github.com/jezek/xgb.
type X11Backend struct {
	mu      sync.Mutex
	cfg     BackendConfig
	conn    *xgb.Conn
	screen  *xproto.ScreenInfo
	root    xproto.Window
	visual  xproto.VisualInfo
	atoms   map[string]xproto.Atom
	selfPID map[int]bool
	closed  bool
	hasSS   bool
}

func dialX11(cfg BackendConfig) (*xgb.Conn, *xproto.ScreenInfo, xproto.VisualInfo, bool, error) {
	var (
		conn *xgb.Conn
		err  error
	)
	if disp := strings.TrimSpace(cfg.Display); disp != "" {
		conn, err = xgb.NewConnDisplay(disp)
	} else {
		conn, err = xgb.NewConn()
	}
	if err != nil {
		return nil, nil, xproto.VisualInfo{}, false, fmt.Errorf("x11 connect: %w", err)
	}
	if err := xtest.Init(conn); err != nil {
		conn.Close()
		return nil, nil, xproto.VisualInfo{}, false, fmt.Errorf("x11 xtest init: %w", err)
	}
	if _, err := xtest.GetVersion(conn, 2, 2).Reply(); err != nil {
		conn.Close()
		return nil, nil, xproto.VisualInfo{}, false, fmt.Errorf("x11 xtest unavailable: %w", err)
	}
	hasSS := false
	if err := screensaver.Init(conn); err == nil {
		if _, err := screensaver.QueryVersion(conn, 1, 1).Reply(); err == nil {
			hasSS = true
		}
	}
	setup := xproto.Setup(conn)
	screen := setup.DefaultScreen(conn)
	if screen == nil {
		conn.Close()
		return nil, nil, xproto.VisualInfo{}, false, errors.New("x11: no default screen")
	}
	vis := findVisualInfo(screen, screen.RootVisual)
	return conn, screen, vis, hasSS, nil
}

// NewX11Backend connects to the X11 display (defaults to $DISPLAY) and verifies XTEST.
func NewX11Backend(cfg BackendConfig) (*X11Backend, error) {
	conn, screen, vis, hasSS, err := dialX11(cfg)
	if err != nil {
		return nil, err
	}
	self := collectSelfPIDs(cfg.ParentPID)
	return &X11Backend{
		cfg:     cfg,
		conn:    conn,
		screen:  screen,
		root:    screen.Root,
		visual:  vis,
		atoms:   make(map[string]xproto.Atom),
		selfPID: self,
		hasSS:   hasSS,
	}, nil
}

func isBrokenX11Conn(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection is closed") || strings.Contains(msg, "broken pipe") || strings.Contains(msg, "eof")
}

func (b *X11Backend) reconnectLocked() error {
	if b.conn != nil {
		b.conn.Close()
	}
	conn, screen, vis, hasSS, err := dialX11(b.cfg)
	if err != nil {
		return err
	}
	b.conn = conn
	b.screen = screen
	b.root = screen.Root
	b.visual = vis
	b.hasSS = hasSS
	b.atoms = make(map[string]xproto.Atom)
	return nil
}

func findVisualInfo(screen *xproto.ScreenInfo, vid xproto.Visualid) xproto.VisualInfo {
	for _, depth := range screen.AllowedDepths {
		for _, v := range depth.Visuals {
			if v.VisualId == vid {
				return v
			}
		}
	}
	return xproto.VisualInfo{
		RedMask:   0x00ff0000,
		GreenMask: 0x0000ff00,
		BlueMask:  0x000000ff,
	}
}

func readProcExe(pid int) string {
	if pid <= 1 {
		return ""
	}
	exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(exe, " (deleted)")
}

func collectSelfPIDs(parentPID int) map[int]bool {
	self := map[int]bool{os.Getpid(): true}
	if parentPID > 1 {
		self[parentPID] = true
		addSameExeChildPIDs(parentPID, self)
	}
	return self
}

func addSameExeChildPIDs(parentPID int, out map[int]bool) {
	parentExe := readProcExe(parentPID)
	if parentExe == "" {
		return
	}
	queue := []int{parentPID}
	visited := map[int]bool{parentPID: true}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		entries, err := os.ReadDir(fmt.Sprintf("/proc/%d/task", pid))
		if err != nil {
			continue
		}
		for _, e := range entries {
			raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%s/children", pid, e.Name()))
			if err != nil {
				continue
			}
			for _, tok := range strings.Fields(string(raw)) {
				cpid, err := strconv.Atoi(tok)
				if err != nil || cpid <= 1 || visited[cpid] {
					continue
				}
				visited[cpid] = true
				if readProcExe(cpid) == parentExe {
					out[cpid] = true
					queue = append(queue, cpid)
				}
			}
		}
	}
}

func (b *X11Backend) Name() string {
	return "x11"
}

func (b *X11Backend) SelfPIDs() map[int]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[int]bool, len(b.selfPID))
	for k, v := range b.selfPID {
		out[k] = v
	}
	return out
}

func (b *X11Backend) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	b.conn.Close()
	return nil
}

func (b *X11Backend) atomLocked(name string) (xproto.Atom, error) {
	if a, ok := b.atoms[name]; ok {
		return a, nil
	}
	rep, err := xproto.InternAtom(b.conn, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0, err
	}
	b.atoms[name] = rep.Atom
	return rep.Atom, nil
}

func (b *X11Backend) propLocked(win xproto.Window, name string) (*xproto.GetPropertyReply, error) {
	atom, err := b.atomLocked(name)
	if err != nil {
		return nil, err
	}
	return xproto.GetProperty(b.conn, false, win, atom, xproto.GetPropertyTypeAny, 0, 4096).Reply()
}

func (b *X11Backend) rootBoundsLocked() (image.Rectangle, error) {
	geom, err := xproto.GetGeometry(b.conn, xproto.Drawable(b.root)).Reply()
	if err == nil && geom.Width > 0 && geom.Height > 0 {
		return image.Rect(0, 0, int(geom.Width), int(geom.Height)), nil
	}
	if b.screen.WidthInPixels > 0 && b.screen.HeightInPixels > 0 {
		return image.Rect(0, 0, int(b.screen.WidthInPixels), int(b.screen.HeightInPixels)), nil
	}
	return image.Rectangle{}, errors.New("x11: cannot determine root geometry")
}

func (b *X11Backend) ScreenBounds(_ context.Context) (image.Rectangle, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return image.Rectangle{}, errors.New("x11 backend closed")
	}
	bounds, err := b.rootBoundsLocked()
	if err != nil && isBrokenX11Conn(err) {
		if rerr := b.reconnectLocked(); rerr == nil {
			bounds, err = b.rootBoundsLocked()
		}
	}
	return bounds, err
}

func (b *X11Backend) Capture(_ context.Context) (CaptureData, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return CaptureData{}, errors.New("x11 backend closed")
	}
	captureOnce := func() (image.Rectangle, *xproto.GetImageReply, error) {
		bounds, err := b.rootBoundsLocked()
		if err != nil {
			return image.Rectangle{}, nil, err
		}
		w, h := uint16(bounds.Dx()), uint16(bounds.Dy())
		rep, err := xproto.GetImage(b.conn, xproto.ImageFormatZPixmap, xproto.Drawable(b.root), 0, 0, w, h, 0xffffffff).Reply()
		if err != nil {
			return image.Rectangle{}, nil, err
		}
		return bounds, rep, nil
	}
	bounds, rep, err := captureOnce()
	if err != nil && isBrokenX11Conn(err) {
		if rerr := b.reconnectLocked(); rerr == nil {
			bounds, rep, err = captureOnce()
		}
	}
	if err != nil {
		return CaptureData{}, fmt.Errorf("x11 GetImage: %w", err)
	}
	w, h := uint16(bounds.Dx()), uint16(bounds.Dy())
	img := x11ZPixmapToRGBA(rep.Data, int(w), int(h), int(rep.Depth), b.visual.RedMask, b.visual.GreenMask, b.visual.BlueMask, xproto.Setup(b.conn).ImageByteOrder)
	var activeTitle, activeApp string
	if win, werr := b.activeWindowLocked(); werr == nil {
		activeTitle = win.Title
		activeApp = win.AppName
	}
	return CaptureData{
		Image:       img,
		Bounds:      bounds,
		ActiveTitle: activeTitle,
		ActiveApp:   activeApp,
	}, nil
}

// CaptureArea captures a sub-rectangle of the X11 root window for post-type settle checks.
func (b *X11Backend) CaptureArea(ctx context.Context, rect image.Rectangle) (*image.RGBA, error) {
	if err := ctxError(ctx); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, errors.New("x11 backend closed")
	}
	captureOnce := func() (image.Rectangle, *xproto.GetImageReply, error) {
		bounds, err := b.rootBoundsLocked()
		if err != nil {
			return image.Rectangle{}, nil, err
		}
		clipped := rect.Intersect(bounds)
		if clipped.Empty() {
			return image.Rectangle{}, nil, errors.New("capture area outside screen bounds")
		}
		rep, err := xproto.GetImage(
			b.conn,
			xproto.ImageFormatZPixmap,
			xproto.Drawable(b.root),
			int16(clipped.Min.X),
			int16(clipped.Min.Y),
			uint16(clipped.Dx()),
			uint16(clipped.Dy()),
			0xffffffff,
		).Reply()
		if err != nil {
			return image.Rectangle{}, nil, err
		}
		return clipped, rep, nil
	}
	clipped, rep, err := captureOnce()
	if err != nil && isBrokenX11Conn(err) {
		if rerr := b.reconnectLocked(); rerr == nil {
			clipped, rep, err = captureOnce()
		}
	}
	if err != nil {
		return nil, fmt.Errorf("x11 GetImage area failed: %w", err)
	}
	return x11ZPixmapToRGBA(
		rep.Data,
		clipped.Dx(),
		clipped.Dy(),
		int(rep.Depth),
		b.visual.RedMask,
		b.visual.GreenMask,
		b.visual.BlueMask,
		xproto.Setup(b.conn).ImageByteOrder,
	), nil
}

func x11ZPixmapToRGBA(data []byte, width, height, depth int, rMask, gMask, bMask uint32, byteOrder byte) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	if width <= 0 || height <= 0 {
		return img
	}
	if rMask == 0 || gMask == 0 || bMask == 0 {
		rMask, gMask, bMask = 0x00ff0000, 0x0000ff00, 0x000000ff
	}
	rShift, rBits := maskShiftBits(rMask)
	gShift, gBits := maskShiftBits(gMask)
	bShift, bBits := maskShiftBits(bMask)

	bpp := 4
	if depth <= 16 && len(data) < width*height*4 && len(data) >= width*height*2 {
		bpp = 2
	}
	stride := len(data) / height
	if stride < width*bpp {
		stride = width * bpp
	}
	bigEndian := byteOrder == xproto.ImageOrderMSBFirst

	for y := range height {
		srcRow := y * stride
		dstRow := y * img.Stride
		if srcRow >= len(data) {
			break
		}
		for x := range width {
			si := srcRow + x*bpp
			if si+bpp > len(data) {
				break
			}
			var pix uint32
			if bpp == 4 {
				if bigEndian {
					pix = uint32(data[si])<<24 | uint32(data[si+1])<<16 | uint32(data[si+2])<<8 | uint32(data[si+3])
				} else {
					pix = uint32(data[si]) | uint32(data[si+1])<<8 | uint32(data[si+2])<<16 | uint32(data[si+3])<<24
				}
			} else {
				if bigEndian {
					pix = uint32(data[si])<<8 | uint32(data[si+1])
				} else {
					pix = uint32(data[si]) | uint32(data[si+1])<<8
				}
			}
			di := dstRow + x*4
			img.Pix[di] = scaleChannel((pix&rMask)>>rShift, rBits)
			img.Pix[di+1] = scaleChannel((pix&gMask)>>gShift, gBits)
			img.Pix[di+2] = scaleChannel((pix&bMask)>>bShift, bBits)
			img.Pix[di+3] = 255
		}
	}
	return img
}

func maskShiftBits(mask uint32) (shift uint, nbits uint) {
	if mask == 0 {
		return 0, 8
	}
	s := uint(bits.TrailingZeros32(mask))
	n := uint(bits.OnesCount32(mask))
	return s, n
}

func scaleChannel(val uint32, nbits uint) uint8 {
	if nbits == 8 {
		return uint8(val)
	}
	if nbits == 0 {
		return 0
	}
	maxVal := uint32((1 << nbits) - 1)
	return uint8((val*255 + maxVal/2) / maxVal)
}

func (b *X11Backend) ActiveWindow(_ context.Context) (WindowInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return WindowInfo{}, errors.New("x11 backend closed")
	}
	return b.activeWindowLocked()
}

func (b *X11Backend) hasIdentityPropsLocked(w xproto.Window) bool {
	for _, name := range []string{"WM_CLASS", "_NET_WM_PID", "_NET_WM_NAME", "WM_NAME"} {
		if prop, err := b.propLocked(w, name); err == nil && len(prop.Value) > 0 {
			return true
		}
	}
	return false
}

func (b *X11Backend) resolveClientWindowLocked(w xproto.Window) xproto.Window {
	cur := w
	lastValid := w
	for range 16 {
		if cur <= 1 || cur == b.root {
			break
		}
		if b.hasIdentityPropsLocked(cur) {
			return cur
		}
		lastValid = cur
		tree, err := xproto.QueryTree(b.conn, cur).Reply()
		if err != nil || tree.Parent <= 1 || tree.Parent == b.root {
			break
		}
		cur = tree.Parent
	}
	return lastValid
}

func (b *X11Backend) findChildClientWindowLocked(w xproto.Window, depth int) xproto.Window {
	if depth <= 0 {
		return w
	}
	tree, err := xproto.QueryTree(b.conn, w).Reply()
	if err != nil {
		return w
	}
	for _, ch := range tree.Children {
		if b.hasIdentityPropsLocked(ch) {
			return ch
		}
	}
	if depth > 1 {
		for _, ch := range tree.Children {
			found := b.findChildClientWindowLocked(ch, depth-1)
			if found != ch && b.hasIdentityPropsLocked(found) {
				return found
			}
		}
	}
	return w
}

func (b *X11Backend) activeWindowLocked() (WindowInfo, error) {
	var win xproto.Window
	if prop, err := b.propLocked(b.root, "_NET_ACTIVE_WINDOW"); err == nil && len(prop.Value) >= 4 {
		cand := xproto.Window(xgb.Get32(prop.Value))
		if cand > 1 && cand != b.root {
			win = cand
		}
	}
	if win == 0 {
		if rep, err := xproto.GetInputFocus(b.conn).Reply(); err == nil {
			if rep.Focus > 1 && rep.Focus != b.root {
				win = b.resolveClientWindowLocked(rep.Focus)
			}
		}
	}
	if win == 0 {
		return WindowInfo{}, ErrWindowInfoUnavailable
	}
	return b.windowInfoLocked(win)
}

func (b *X11Backend) WindowAt(_ context.Context, px, py int) (WindowInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return WindowInfo{}, errors.New("x11 backend closed")
	}

	// Prefer EWMH stacking order (reverse = top-most first).
	if prop, err := b.propLocked(b.root, "_NET_CLIENT_LIST_STACKING"); err == nil && len(prop.Value) >= 4 {
		hiddenAtom, _ := b.atomLocked("_NET_WM_STATE_HIDDEN")
		shadedAtom, _ := b.atomLocked("_NET_WM_STATE_SHADED")
		hasCurDesk := false
		var curDesk uint32
		if dprop, derr := b.propLocked(b.root, "_NET_CURRENT_DESKTOP"); derr == nil && len(dprop.Value) >= 4 {
			curDesk = xgb.Get32(dprop.Value[0:4])
			hasCurDesk = true
		}
		for i := len(prop.Value) - 4; i >= 0; i -= 4 {
			w := xproto.Window(xgb.Get32(prop.Value[i : i+4]))
			if w <= 1 || w == b.root {
				continue
			}
			if !b.isWindowViewableLocked(w) {
				continue
			}
			if hiddenAtom != 0 && b.hasWMStateLocked(w, hiddenAtom) {
				continue
			}
			if hasCurDesk {
				if wdeskProp, werr := b.propLocked(w, "_NET_WM_DESKTOP"); werr == nil && len(wdeskProp.Value) >= 4 {
					winDesk := xgb.Get32(wdeskProp.Value[0:4])
					if winDesk != 0xffffffff && winDesk != curDesk {
						continue
					}
				}
			}
			rect, rerr := b.windowRectLocked(w)
			if rerr != nil {
				continue
			}
			if shadedAtom != 0 && b.hasWMStateLocked(w, shadedAtom) {
				_, _, top, _ := b.frameExtentsLocked(w)
				if top <= 0 {
					continue
				}
				rect.Max.Y = rect.Min.Y + top
			}
			if image.Pt(px, py).In(rect) {
				return b.windowInfoLocked(w)
			}
		}
	}

	// Fallback for bare X servers without EWMH WM (e.g., Xvfb).
	tree, err := xproto.QueryTree(b.conn, b.root).Reply()
	if err != nil {
		return WindowInfo{}, ErrWindowInfoUnavailable
	}
	for i := len(tree.Children) - 1; i >= 0; i-- {
		w := tree.Children[i]
		if !b.isWindowViewableLocked(w) {
			continue
		}
		rect, rerr := b.windowRectLocked(w)
		if rerr != nil {
			continue
		}
		if image.Pt(px, py).In(rect) {
			target := w
			if !b.hasIdentityPropsLocked(target) {
				target = b.findChildClientWindowLocked(target, 2)
			}
			return b.windowInfoLocked(target)
		}
	}
	return WindowInfo{}, ErrWindowInfoUnavailable
}

func (b *X11Backend) isWindowViewableLocked(w xproto.Window) bool {
	attrs, err := xproto.GetWindowAttributes(b.conn, w).Reply()
	if err != nil {
		return false
	}
	return attrs.MapState == xproto.MapStateViewable && !attrs.OverrideRedirect
}

func (b *X11Backend) hasWMStateLocked(w xproto.Window, target xproto.Atom) bool {
	prop, err := b.propLocked(w, "_NET_WM_STATE")
	if err != nil || len(prop.Value) < 4 {
		return false
	}
	for i := 0; i+4 <= len(prop.Value); i += 4 {
		if xproto.Atom(xgb.Get32(prop.Value[i:i+4])) == target {
			return true
		}
	}
	return false
}

func (b *X11Backend) hasWindowTypeLocked(w xproto.Window, typeName string) bool {
	target, err := b.atomLocked(typeName)
	if err != nil || target == 0 {
		return false
	}
	prop, err := b.propLocked(w, "_NET_WM_WINDOW_TYPE")
	if err != nil || len(prop.Value) < 4 {
		return false
	}
	for i := 0; i+4 <= len(prop.Value); i += 4 {
		if xproto.Atom(xgb.Get32(prop.Value[i:i+4])) == target {
			return true
		}
	}
	return false
}

func (b *X11Backend) frameExtentsLocked(w xproto.Window) (left, right, top, bottom int) {
	prop, err := b.propLocked(w, "_NET_FRAME_EXTENTS")
	if err != nil || len(prop.Value) < 16 {
		return 0, 0, 0, 0
	}
	l := xgb.Get32(prop.Value[0:4])
	r := xgb.Get32(prop.Value[4:8])
	t := xgb.Get32(prop.Value[8:12])
	bt := xgb.Get32(prop.Value[12:16])
	if l <= 256 && r <= 256 && t <= 256 && bt <= 256 {
		return int(l), int(r), int(t), int(bt)
	}
	return 0, 0, 0, 0
}

func (b *X11Backend) windowRectLocked(w xproto.Window) (image.Rectangle, error) {
	geom, err := xproto.GetGeometry(b.conn, xproto.Drawable(w)).Reply()
	if err != nil {
		return image.Rectangle{}, err
	}
	trans, err := xproto.TranslateCoordinates(b.conn, w, b.root, 0, 0).Reply()
	if err != nil {
		return image.Rectangle{}, err
	}
	x0 := int(trans.DstX)
	y0 := int(trans.DstY)
	x1 := x0 + int(geom.Width)
	y1 := y0 + int(geom.Height)
	l, r, t, bt := b.frameExtentsLocked(w)
	return image.Rect(x0-l, y0-t, x1+r, y1+bt), nil
}

func (b *X11Backend) windowInfoLocked(w xproto.Window) (WindowInfo, error) {
	info := WindowInfo{
		ID:     uint64(w),
		IsDock: b.hasWindowTypeLocked(w, "_NET_WM_WINDOW_TYPE_DOCK"),
	}
	if prop, err := b.propLocked(w, "_NET_WM_NAME"); err == nil && len(prop.Value) > 0 {
		info.Title = string(prop.Value)
	} else if prop, err := b.propLocked(w, "WM_NAME"); err == nil && len(prop.Value) > 0 {
		info.Title = string(prop.Value)
	}
	if prop, err := b.propLocked(w, "WM_CLASS"); err == nil && len(prop.Value) > 0 {
		parts := bytes.Split(prop.Value, []byte{0})
		for i := len(parts) - 1; i >= 0; i-- {
			if len(parts[i]) > 0 {
				info.Class = string(parts[i])
				break
			}
		}
	}
	if prop, err := b.propLocked(w, "_NET_WM_PID"); err == nil && len(prop.Value) >= 4 {
		info.PID = int(xgb.Get32(prop.Value))
	}
	if info.PID > 0 {
		if exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", info.PID)); err == nil {
			info.ExePath = exe
		}
		if comm, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", info.PID)); err == nil {
			info.AppName = strings.TrimSpace(string(comm))
		}
	}
	if info.AppName == "" {
		if info.Class != "" {
			info.AppName = info.Class
		} else if info.ExePath != "" {
			info.AppName = filepath.Base(info.ExePath)
		}
	}
	if rect, err := b.windowRectLocked(w); err == nil {
		info.Rect = rect
	}
	return info, nil
}

func (b *X11Backend) CheckScreenLocked(ctx context.Context) (bool, error) {
	return checkDBusScreenLocked(ctx)
}

func (b *X11Backend) fakeMotionLocked(px, py int) error {
	if err := xtest.FakeInputChecked(b.conn, x11MotionNotifyEvent, 0, 0, b.root, int16(px), int16(py), 0).Check(); err != nil {
		return fmt.Errorf("x11 motion: %w", err)
	}
	return nil
}

func (b *X11Backend) fakeButtonLocked(button byte, down bool) error {
	evt := x11ButtonReleaseEvt
	if down {
		evt = x11ButtonPressEvent
	}
	if err := xtest.FakeInputChecked(b.conn, evt, button, 0, b.root, 0, 0, 0).Check(); err != nil {
		return fmt.Errorf("x11 button %d down=%v: %w", button, down, err)
	}
	return nil
}

func (b *X11Backend) fakeKeyLocked(keycode xproto.Keycode, down bool) error {
	evt := x11KeyReleaseEvent
	if down {
		evt = x11KeyPressEvent
	}
	if err := xtest.FakeInputChecked(b.conn, evt, byte(keycode), 0, b.root, 0, 0, 0).Check(); err != nil {
		return fmt.Errorf("x11 key %d down=%v: %w", keycode, down, err)
	}
	return nil
}

func x11ButtonCode(btn MouseButton) byte {
	switch btn {
	case ButtonRight:
		return x11ButtonRight
	case ButtonMiddle:
		return x11ButtonMiddle
	default:
		return x11ButtonLeft
	}
}

func (b *X11Backend) Move(_ context.Context, normX, normY int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	bounds, err := b.rootBoundsLocked()
	if err != nil {
		return err
	}
	px, py := Denormalize(normX, normY, bounds)
	return b.fakeMotionLocked(px, py)
}

func (b *X11Backend) Click(ctx context.Context, normX, normY int, btn MouseButton, repeats int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	bounds, err := b.rootBoundsLocked()
	if err != nil {
		return err
	}
	px, py := Denormalize(normX, normY, bounds)
	if err := b.fakeMotionLocked(px, py); err != nil {
		return err
	}
	code := x11ButtonCode(btn)
	if repeats < 1 {
		repeats = 1
	}
	for i := range repeats {
		if err := ctxError(ctx); err != nil {
			return err
		}
		if err := b.fakeButtonLocked(code, true); err != nil {
			return err
		}
		sleepErr := sleepContext(ctx, x11ClickHoldDelay)
		relErr := b.fakeButtonLocked(code, false)
		if sleepErr != nil {
			return sleepErr
		}
		if relErr != nil {
			return relErr
		}
		if i+1 < repeats {
			if err := sleepContext(ctx, x11ClickHoldDelay); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *X11Backend) MouseButton(_ context.Context, normX, normY int, btn MouseButton, down bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if normX >= 0 && normY >= 0 {
		bounds, err := b.rootBoundsLocked()
		if err != nil {
			return err
		}
		px, py := Denormalize(normX, normY, bounds)
		if err := b.fakeMotionLocked(px, py); err != nil {
			return err
		}
	}
	return b.fakeButtonLocked(x11ButtonCode(btn), down)
}

func (b *X11Backend) Drag(ctx context.Context, startX, startY, endX, endY int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	bounds, err := b.rootBoundsLocked()
	if err != nil {
		return err
	}
	sx, sy := Denormalize(startX, startY, bounds)
	ex, ey := Denormalize(endX, endY, bounds)
	if err := b.fakeMotionLocked(sx, sy); err != nil {
		return err
	}
	if err := b.fakeButtonLocked(x11ButtonLeft, true); err != nil {
		return err
	}
	defer func() { _ = b.fakeButtonLocked(x11ButtonLeft, false) }()

	for i := 1; i <= x11DragSteps; i++ {
		if err := ctxError(ctx); err != nil {
			return err
		}
		nx := sx + (ex-sx)*i/x11DragSteps
		ny := sy + (ey-sy)*i/x11DragSteps
		if err := b.fakeMotionLocked(nx, ny); err != nil {
			return err
		}
		if err := sleepContext(ctx, x11DragStepDelay); err != nil {
			return err
		}
	}
	return nil
}

func (b *X11Backend) Scroll(ctx context.Context, normX, normY int, dir ScrollDirection, clicks int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	bounds, err := b.rootBoundsLocked()
	if err != nil {
		return err
	}
	px, py := Denormalize(normX, normY, bounds)
	if err := b.fakeMotionLocked(px, py); err != nil {
		return err
	}
	var btn byte
	switch dir {
	case ScrollUp:
		btn = x11ButtonWheelUp
	case ScrollDown:
		btn = x11ButtonWheelDown
	case ScrollLeft:
		btn = x11ButtonWheelLeft
	case ScrollRight:
		btn = x11ButtonWheelRt
	default:
		return &PolicyError{Code: ErrCodeInvalidParams, Message: fmt.Sprintf("invalid scroll direction %q", dir)}
	}
	for range clicks {
		if err := ctxError(ctx); err != nil {
			return err
		}
		if err := b.fakeButtonLocked(btn, true); err != nil {
			return err
		}
		if err := b.fakeButtonLocked(btn, false); err != nil {
			return err
		}
		if err := sleepContext(ctx, 10*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func (b *X11Backend) keymapLocked() (first xproto.Keycode, perCode int, syms []xproto.Keysym, err error) {
	setup := xproto.Setup(b.conn)
	first = setup.MinKeycode
	count := byte(setup.MaxKeycode - setup.MinKeycode + 1)
	rep, err := xproto.GetKeyboardMapping(b.conn, first, count).Reply()
	if err != nil {
		return 0, 0, nil, fmt.Errorf("x11 GetKeyboardMapping: %w", err)
	}
	return first, int(rep.KeysymsPerKeycode), rep.Keysyms, nil
}

func lookupKeycodeInMap(first xproto.Keycode, perCode int, syms []xproto.Keysym, target xproto.Keysym) (kc xproto.Keycode, needShift bool, ok bool) {
	if perCode <= 0 || target == 0 {
		return 0, false, false
	}
	count := len(syms) / perCode
	for i := range count {
		row := syms[i*perCode : (i+1)*perCode]
		if row[0] == target {
			return first + xproto.Keycode(i), false, true
		}
	}
	for i := range count {
		row := syms[i*perCode : (i+1)*perCode]
		if perCode > 1 && row[1] == target {
			return first + xproto.Keycode(i), true, true
		}
	}
	return 0, false, false
}

func findFreeKeycode(first xproto.Keycode, perCode int, syms []xproto.Keysym) (xproto.Keycode, []xproto.Keysym, bool) {
	if perCode <= 0 {
		return 0, nil, false
	}
	count := len(syms) / perCode
	// Search from the high end so we don't touch standard alphanumeric keycodes.
	for i := count - 1; i >= 0; i-- {
		row := syms[i*perCode : (i+1)*perCode]
		empty := true
		for _, s := range row {
			if s != 0 {
				empty = false
				break
			}
		}
		if empty {
			orig := append([]xproto.Keysym(nil), row...)
			return first + xproto.Keycode(i), orig, true
		}
	}
	// Fallback: temporarily reuse the highest keycode and restore it afterwards.
	if count > 0 {
		idx := count - 1
		orig := append([]xproto.Keysym(nil), syms[idx*perCode:(idx+1)*perCode]...)
		return first + xproto.Keycode(idx), orig, true
	}
	return 0, nil, false
}

func (b *X11Backend) typeRuneWithTempKeymapLocked(kc xproto.Keycode, perCode int, origRow []xproto.Keysym, sym xproto.Keysym) error {
	row := make([]xproto.Keysym, perCode)
	row[0] = sym
	if perCode > 1 {
		row[1] = sym
	}
	if err := xproto.ChangeKeyboardMappingChecked(b.conn, 1, kc, byte(perCode), row).Check(); err != nil {
		return fmt.Errorf("x11 ChangeKeyboardMapping: %w", err)
	}
	// Round-trip sync + short delay so clients process MappingNotify before FakeInput.
	_, _ = xproto.GetInputFocus(b.conn).Reply()
	time.Sleep(15 * time.Millisecond)
	errPress := b.fakeKeyLocked(kc, true)
	errRel := b.fakeKeyLocked(kc, false)
	_, _ = xproto.GetInputFocus(b.conn).Reply()
	time.Sleep(20 * time.Millisecond)
	_ = xproto.ChangeKeyboardMappingChecked(b.conn, 1, kc, byte(perCode), origRow).Check()
	_, _ = xproto.GetInputFocus(b.conn).Reply()
	if errPress != nil {
		return errPress
	}
	return errRel
}

func (b *X11Backend) TypeText(ctx context.Context, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	first, perCode, syms, err := b.keymapLocked()
	if err != nil {
		return err
	}
	shiftKC, _, hasShift := lookupKeycodeInMap(first, perCode, syms, 0xffe1)
	tempKC, origTempRow, hasTemp := findFreeKeycode(first, perCode, syms)
	usedTemp := false
	var lastTempSym xproto.Keysym
	defer func() {
		if usedTemp {
			_, _ = xproto.GetInputFocus(b.conn).Reply()
			time.Sleep(25 * time.Millisecond)
			_ = xproto.ChangeKeyboardMappingChecked(b.conn, 1, tempKC, byte(perCode), origTempRow).Check()
			_, _ = xproto.GetInputFocus(b.conn).Reply()
		}
	}()

	for _, r := range text {
		if err := ctxError(ctx); err != nil {
			return err
		}
		sym := xproto.Keysym(RuneToXKBKeysym(r))
		if sym == 0 {
			continue
		}
		kc, needShift, found := lookupKeycodeInMap(first, perCode, syms, sym)
		if found {
			if needShift && hasShift {
				if err := b.fakeKeyLocked(shiftKC, true); err != nil {
					return err
				}
			}
			errP := b.fakeKeyLocked(kc, true)
			errR := b.fakeKeyLocked(kc, false)
			if needShift && hasShift {
				_ = b.fakeKeyLocked(shiftKC, false)
			}
			if errP != nil {
				return errP
			}
			if errR != nil {
				return errR
			}
			continue
		}
		if !hasTemp {
			return fmt.Errorf("x11: no free keycode to type rune %q", r)
		}
		if !usedTemp || lastTempSym != sym {
			row := make([]xproto.Keysym, perCode)
			row[0] = sym
			if perCode > 1 {
				row[1] = sym
			}
			if err := xproto.ChangeKeyboardMappingChecked(b.conn, 1, tempKC, byte(perCode), row).Check(); err != nil {
				return fmt.Errorf("x11 ChangeKeyboardMapping: %w", err)
			}
			usedTemp = true
			lastTempSym = sym
			_, _ = xproto.GetInputFocus(b.conn).Reply()
			if err := sleepContext(ctx, 15*time.Millisecond); err != nil {
				return err
			}
		}
		if err := b.fakeKeyLocked(tempKC, true); err != nil {
			return err
		}
		if err := b.fakeKeyLocked(tempKC, false); err != nil {
			return err
		}
		if err := sleepContext(ctx, 5*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func (b *X11Backend) KeyEvent(_ context.Context, key KeySpec, down bool, up bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	first, perCode, syms, err := b.keymapLocked()
	if err != nil {
		return err
	}
	shiftKC, _, hasShift := lookupKeycodeInMap(first, perCode, syms, 0xffe1)
	kc, needShift, found := lookupKeycodeInMap(first, perCode, syms, xproto.Keysym(key.XKBKeysym))
	if !found {
		tempKC, origRow, hasTemp := findFreeKeycode(first, perCode, syms)
		if !hasTemp || key.XKBKeysym == 0 {
			return fmt.Errorf("x11: key %q not present in keymap", key.Canonical)
		}
		if down && up {
			return b.typeRuneWithTempKeymapLocked(tempKC, perCode, origRow, xproto.Keysym(key.XKBKeysym))
		}
		return fmt.Errorf("x11: unmapped key %q cannot be held separately", key.Canonical)
	}
	wrapShift := (needShift || key.NeedsShift) && !key.IsModifier && down && up && hasShift
	if wrapShift {
		if err := b.fakeKeyLocked(shiftKC, true); err != nil {
			return err
		}
		defer func() { _ = b.fakeKeyLocked(shiftKC, false) }()
	}
	if down {
		if err := b.fakeKeyLocked(kc, true); err != nil {
			return err
		}
	}
	if up {
		if err := b.fakeKeyLocked(kc, false); err != nil {
			return err
		}
	}
	return nil
}

func (b *X11Backend) Hotkey(ctx context.Context, keys []KeySpec) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	first, perCode, syms, err := b.keymapLocked()
	if err != nil {
		return err
	}
	shiftKC, _, hasShift := lookupKeycodeInMap(first, perCode, syms, 0xffe1)
	hasShiftKey := false
	needAutoShift := false
	codes := make([]xproto.Keycode, 0, len(keys)+1)
	for _, k := range keys {
		if k.Canonical == "shift" || k.Canonical == "shift_r" {
			hasShiftKey = true
		}
		kc, needShift, found := lookupKeycodeInMap(first, perCode, syms, xproto.Keysym(k.XKBKeysym))
		if !found {
			return fmt.Errorf("x11: key %q not present in keymap", k.Canonical)
		}
		if !k.IsModifier && (needShift || k.NeedsShift) {
			needAutoShift = true
		}
		codes = append(codes, kc)
	}
	if needAutoShift && !hasShiftKey && hasShift {
		codes = append([]xproto.Keycode{shiftKC}, codes...)
	}
	pressed := make([]xproto.Keycode, 0, len(codes))
	defer func() {
		for i := len(pressed) - 1; i >= 0; i-- {
			_ = b.fakeKeyLocked(pressed[i], false)
		}
	}()
	for _, kc := range codes {
		if err := ctxError(ctx); err != nil {
			return err
		}
		if err := b.fakeKeyLocked(kc, true); err != nil {
			return err
		}
		pressed = append(pressed, kc)
	}
	return sleepContext(ctx, x11ClickHoldDelay)
}

func (b *X11Backend) isNormalClientWindowLocked(w xproto.Window) bool {
	prop, err := b.propLocked(w, "_NET_WM_WINDOW_TYPE")
	if err != nil || len(prop.Value) < 4 {
		return true
	}
	blockedNames := []string{
		"_NET_WM_WINDOW_TYPE_DOCK",
		"_NET_WM_WINDOW_TYPE_DESKTOP",
		"_NET_WM_WINDOW_TYPE_SPLASH",
		"_NET_WM_WINDOW_TYPE_NOTIFICATION",
		"_NET_WM_WINDOW_TYPE_TOOLTIP",
	}
	blockedAtoms := make(map[xproto.Atom]bool, len(blockedNames))
	for _, name := range blockedNames {
		if a, aerr := b.atomLocked(name); aerr == nil && a != 0 {
			blockedAtoms[a] = true
		}
	}
	for i := 0; i+4 <= len(prop.Value); i += 4 {
		a := xproto.Atom(xgb.Get32(prop.Value[i : i+4]))
		if blockedAtoms[a] {
			return false
		}
	}
	return true
}

func (b *X11Backend) ListWindows(_ context.Context) ([]WindowInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, errors.New("x11 backend closed")
	}

	var candidates []xproto.Window
	if prop, err := b.propLocked(b.root, "_NET_CLIENT_LIST_STACKING"); err == nil && len(prop.Value) >= 4 {
		for i := len(prop.Value) - 4; i >= 0; i -= 4 {
			candidates = append(candidates, xproto.Window(xgb.Get32(prop.Value[i:i+4])))
		}
	}
	if len(candidates) == 0 {
		if prop, err := b.propLocked(b.root, "_NET_CLIENT_LIST"); err == nil && len(prop.Value) >= 4 {
			for i := len(prop.Value) - 4; i >= 0; i -= 4 {
				candidates = append(candidates, xproto.Window(xgb.Get32(prop.Value[i:i+4])))
			}
		}
	}
	if len(candidates) == 0 {
		tree, err := xproto.QueryTree(b.conn, b.root).Reply()
		if err != nil {
			return nil, ErrWindowInfoUnavailable
		}
		for i := len(tree.Children) - 1; i >= 0; i-- {
			w := tree.Children[i]
			if !b.isWindowViewableLocked(w) {
				continue
			}
			candidates = append(candidates, w)
		}
	}

	seen := make(map[xproto.Window]bool, len(candidates))
	wins := make([]WindowInfo, 0, len(candidates))
	for _, w := range candidates {
		if w <= 1 || w == b.root || seen[w] {
			continue
		}
		seen[w] = true
		if !b.isNormalClientWindowLocked(w) {
			continue
		}
		info, err := b.windowInfoLocked(w)
		if err != nil {
			continue
		}
		if info.Title == "" && info.AppName == "" && info.Class == "" {
			continue
		}
		wins = append(wins, info)
	}
	return wins, nil
}

func (b *X11Backend) sendEWMHClientMessageLocked(target xproto.Window, atomName string, data [5]uint32) error {
	atom, err := b.atomLocked(atomName)
	if err != nil || atom == 0 {
		return fmt.Errorf("x11 intern %s: %w", atomName, err)
	}
	ev := xproto.ClientMessageEvent{
		Format: 32,
		Window: target,
		Type:   atom,
		Data:   xproto.ClientMessageDataUnionData32New(data[:]),
	}
	mask := uint32(xproto.EventMaskSubstructureRedirect | xproto.EventMaskSubstructureNotify)
	return xproto.SendEventChecked(b.conn, false, b.root, mask, string(ev.Bytes())).Check()
}

func (b *X11Backend) activateWindowOnceLocked(w xproto.Window) error {
	// Switch workspace if the target window lives on a different virtual desktop.
	if wDeskProp, err := b.propLocked(w, "_NET_WM_DESKTOP"); err == nil && len(wDeskProp.Value) >= 4 {
		winDesk := xgb.Get32(wDeskProp.Value[0:4])
		if curDeskProp, derr := b.propLocked(b.root, "_NET_CURRENT_DESKTOP"); derr == nil && len(curDeskProp.Value) >= 4 {
			curDesk := xgb.Get32(curDeskProp.Value[0:4])
			if winDesk != 0xffffffff && winDesk != curDesk {
				_ = b.sendEWMHClientMessageLocked(b.root, "_NET_CURRENT_DESKTOP", [5]uint32{winDesk, 0, 0, 0, 0})
			}
		}
	}

	// Unminimize if _NET_WM_STATE_HIDDEN is set.
	if hiddenAtom, err := b.atomLocked("_NET_WM_STATE_HIDDEN"); err == nil && hiddenAtom != 0 {
		if b.hasWMStateLocked(w, hiddenAtom) {
			_ = b.sendEWMHClientMessageLocked(w, "_NET_WM_STATE", [5]uint32{0, uint32(hiddenAtom), 0, 2, 0})
			_ = xproto.MapWindow(b.conn, w)
		}
	}

	// Source indication 2 (pager/user) prevents xfwm4 focus-stealing suppression.
	_ = b.sendEWMHClientMessageLocked(w, "_NET_ACTIVE_WINDOW", [5]uint32{2, 0, 0, 0, 0})
	_ = xproto.ConfigureWindow(b.conn, w, xproto.ConfigWindowStackMode, []uint32{xproto.StackModeAbove})
	_ = xproto.SetInputFocus(b.conn, xproto.InputFocusPointerRoot, w, xproto.TimeCurrentTime)
	_, _ = xproto.GetInputFocus(b.conn).Reply()
	return nil
}

func (b *X11Backend) ActivateWindow(ctx context.Context, win WindowInfo) error {
	if win.ID == 0 {
		return errors.New("x11: cannot activate window without ID")
	}
	w := xproto.Window(win.ID)
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return errors.New("x11 backend closed")
	}
	if err := b.activateWindowOnceLocked(w); err != nil {
		b.mu.Unlock()
		return err
	}
	b.mu.Unlock()

	start := time.Now()
	deadline := start.Add(800 * time.Millisecond)
	retried := false
	var lastActive WindowInfo
	for time.Now().Before(deadline) {
		cur, err := b.ActiveWindow(ctx)
		if err != nil {
			if errors.Is(err, ErrWindowInfoUnavailable) {
				return nil
			}
		} else {
			lastActive = cur
			if cur.ID == win.ID {
				return nil
			}
		}
		if !retried && time.Since(start) >= 350*time.Millisecond {
			retried = true
			b.mu.Lock()
			if !b.closed {
				_ = b.activateWindowOnceLocked(w)
			}
			b.mu.Unlock()
		}
		if err := sleepContext(ctx, 50*time.Millisecond); err != nil {
			return err
		}
	}
	return &PolicyError{
		Code:    ErrCodeExecutionFailed,
		Message: fmt.Sprintf("failed to activate window (%s); active window remained (%s)", describeWindow(win), describeWindow(lastActive)),
	}
}

func (b *X11Backend) LaunchApp(ctx context.Context, appName string) (WindowInfo, error) {
	return launchLinuxApp(ctx, appName, b.ActiveWindow, b)
}

func (b *X11Backend) UserIdle(_ context.Context) (time.Duration, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.hasSS || b.closed {
		return 0, errors.New("x11 screensaver extension unavailable")
	}
	rep, err := screensaver.QueryInfo(b.conn, xproto.Drawable(b.root)).Reply()
	if err != nil {
		return 0, err
	}
	return time.Duration(rep.MsSinceUserInput) * time.Millisecond, nil
}
