package cua

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Wayland SHM pixel formats (little-endian byte order in memory).
const (
	wlShmFormatARGB8888 uint32 = 0
	wlShmFormatXRGB8888 uint32 = 1
	wlShmFormatABGR8888 uint32 = 0x34324241 // 'AB24'
	wlShmFormatXBGR8888 uint32 = 0x34324258 // 'XB24'

	wlPointerButtonReleased uint32 = 0
	wlPointerButtonPressed  uint32 = 1
	wlPointerAxisVertical   uint32 = 0
	wlPointerAxisHorizontal uint32 = 1
	wlPointerAxisSrcWheel   uint32 = 0

	wlKeyReleased uint32 = 0
	wlKeyPressed  uint32 = 1
	wlKeymapXKBV1 uint32 = 1

	wlrScreencopyFlagYInvert  uint32 = 1
	wlrToplevelStateMinimized uint32 = 1
	wlrToplevelStateActive    uint32 = 2
)

type wlGlobal struct {
	name      uint32
	iface     string
	version   uint32
}

type wlMsg struct {
	objID  uint32
	opcode uint16
	body   []byte
	fds    []int
}

type wlOutputInfo struct {
	globalName uint32
	id         uint32
	xdgID      uint32
	x, y       int
	w, h       int
	logX, logY int
	logW, logH int
	scale      int
}

type wlToplevelInfo struct {
	id        uint32
	title     string
	appID     string
	minimized bool
	active    bool
}

// wlWire handles pure-Go Wayland wire framing and SCM_RIGHTS fd passing.
type wlWire struct {
	conn   *net.UnixConn
	nextID uint32
	rmu    sync.Mutex
	wmu    sync.Mutex
	fdBuf  []int
}

func dialWaylandDisplay() (*wlWire, error) {
	sock := waylandSocketPath()
	if sock == "" {
		return nil, errors.New("wayland: WAYLAND_DISPLAY socket not found")
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("wayland dial %s: %w", sock, err)
	}
	return &wlWire{
		conn:   conn,
		nextID: 2, // object 1 is wl_display
	}, nil
}

func waylandSocketPath() string {
	disp := strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY"))
	if disp == "" {
		return ""
	}
	if filepath.IsAbs(disp) {
		return disp
	}
	rt := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR"))
	if rt == "" {
		return ""
	}
	return filepath.Join(rt, disp)
}

func (w *wlWire) allocID() uint32 {
	id := w.nextID
	w.nextID++
	return id
}

func (w *wlWire) Close() error {
	for _, fd := range w.fdBuf {
		_ = unix.Close(fd)
	}
	w.fdBuf = nil
	return w.conn.Close()
}

func (w *wlWire) send(objID uint32, opcode uint16, payload []byte, fds ...int) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	total := 8 + len(payload)
	pkt := make([]byte, total)
	binary.LittleEndian.PutUint32(pkt[0:4], objID)
	binary.LittleEndian.PutUint32(pkt[4:8], uint32(total)<<16|uint32(opcode))
	copy(pkt[8:], payload)
	var oob []byte
	if len(fds) > 0 {
		oob = unix.UnixRights(fds...)
	}
	_, _, err := w.conn.WriteMsgUnix(pkt, oob, nil)
	return err
}

func (w *wlWire) recvFull(n int) ([]byte, error) {
	buf := make([]byte, n)
	got := 0
	oob := make([]byte, unix.CmsgSpace(8*4))
	for got < n {
		rn, oobn, _, _, err := w.conn.ReadMsgUnix(buf[got:], oob)
		if oobn > 0 {
			if scms, perr := unix.ParseSocketControlMessage(oob[:oobn]); perr == nil {
				for _, scm := range scms {
					if fds, ferr := unix.ParseUnixRights(&scm); ferr == nil {
						w.fdBuf = append(w.fdBuf, fds...)
					}
				}
			}
		}
		if rn > 0 {
			got += rn
		}
		if err != nil {
			if got == n {
				break
			}
			return nil, err
		}
	}
	return buf, nil
}

func (w *wlWire) recvMsg() (wlMsg, error) {
	w.rmu.Lock()
	defer w.rmu.Unlock()
	hdr, err := w.recvFull(8)
	if err != nil {
		return wlMsg{}, err
	}
	objID := binary.LittleEndian.Uint32(hdr[0:4])
	sizeOp := binary.LittleEndian.Uint32(hdr[4:8])
	size := int(sizeOp >> 16)
	opcode := uint16(sizeOp & 0xffff)
	if size < 8 || size > 64*1024 {
		return wlMsg{}, fmt.Errorf("wayland invalid message size %d", size)
	}
	var body []byte
	if size > 8 {
		body, err = w.recvFull(size - 8)
		if err != nil {
			return wlMsg{}, err
		}
	}
	var fds []int
	if len(w.fdBuf) > 0 {
		fds = append([]int(nil), w.fdBuf...)
		w.fdBuf = nil
	}
	return wlMsg{objID: objID, opcode: opcode, body: body, fds: fds}, nil
}

// Wayland wire encoding helpers.
func wlPutUint32(b []byte, v uint32) []byte {
	return binary.LittleEndian.AppendUint32(b, v)
}

func wlPutInt32(b []byte, v int32) []byte {
	return binary.LittleEndian.AppendUint32(b, uint32(v))
}

func wlPutFixed(b []byte, v float64) []byte {
	return wlPutInt32(b, int32(v*256.0))
}

func wlPutString(b []byte, s string) []byte {
	n := len(s) + 1 // trailing NUL
	b = wlPutUint32(b, uint32(n))
	b = append(b, s...)
	b = append(b, 0)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func wlReadString(b []byte, off int) (string, int, bool) {
	if off+4 > len(b) {
		return "", off, false
	}
	n := int(binary.LittleEndian.Uint32(b[off : off+4]))
	off += 4
	if n == 0 {
		return "", off, true
	}
	padded := (n + 3) &^ 3
	if off+padded > len(b) {
		return "", off, false
	}
	raw := b[off : off+n]
	if len(raw) > 0 && raw[len(raw)-1] == 0 {
		raw = raw[:len(raw)-1]
	}
	return string(raw), off + padded, true
}

func wlReadArray(b []byte, off int) ([]byte, int, bool) {
	if off+4 > len(b) {
		return nil, off, false
	}
	n := int(binary.LittleEndian.Uint32(b[off : off+4]))
	off += 4
	padded := (n + 3) &^ 3
	if off+padded > len(b) {
		return nil, off, false
	}
	return b[off : off+n], off + padded, true
}

// WaylandWlrBackend implements Backend using pure-Go wlroots Wayland protocols
// (zwlr_screencopy_manager_v1, zwlr_virtual_pointer_manager_v1, zwp_virtual_keyboard_manager_v1,
// zwlr_foreign_toplevel_manager_v1).
type WaylandWlrBackend struct {
	mu      sync.Mutex
	wire    *wlWire
	regID   uint32
	globals map[string]wlGlobal
	outputs map[uint32]*wlOutputInfo
	outByG  map[uint32]*wlOutputInfo
	topMgr  uint32
	topLvls map[uint32]*wlToplevelInfo

	shmID     uint32
	seatID    uint32
	xdgOutMgr uint32
	scMgrID   uint32
	scMgrVer  uint32
	vpMgrID   uint32
	vkMgrID   uint32

	vpID       uint32
	vkID       uint32
	modMask    uint32
	selfPID    map[int]bool
	closed     bool
	hasBaseMap bool
}

// ProbeWaylandWlr checks whether the active Wayland compositor exposes wlroots virtual input protocols.
func ProbeWaylandWlr() bool {
	if waylandSocketPath() == "" {
		return false
	}
	b, err := NewWaylandWlrBackend(BackendConfig{})
	if err != nil {
		return false
	}
	_ = b.Close()
	return true
}

// NewWaylandWlrBackend connects to $WAYLAND_DISPLAY and binds available wlroots protocols.
func NewWaylandWlrBackend(cfg BackendConfig) (*WaylandWlrBackend, error) {
	w, err := dialWaylandDisplay()
	if err != nil {
		return nil, err
	}
	b := &WaylandWlrBackend{
		wire:    w,
		globals: make(map[string]wlGlobal),
		outputs: make(map[uint32]*wlOutputInfo),
		outByG:  make(map[uint32]*wlOutputInfo),
		topLvls: make(map[uint32]*wlToplevelInfo),
		selfPID: collectSelfPIDs(cfg.ParentPID),
	}
	if err := b.initLocked(); err != nil {
		_ = w.Close()
		return nil, err
	}
	return b, nil
}

func (b *WaylandWlrBackend) Name() string {
	return "wayland-wlr"
}

func (b *WaylandWlrBackend) SelfPIDs() map[int]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[int]bool, len(b.selfPID))
	for k, v := range b.selfPID {
		out[k] = v
	}
	return out
}

func (b *WaylandWlrBackend) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	if b.vpID != 0 {
		_ = b.wire.send(b.vpID, 8, nil) // destroy
	}
	if b.vkID != 0 {
		_ = b.wire.send(b.vkID, 3, nil) // destroy
	}
	return b.wire.Close()
}

func (b *WaylandWlrBackend) bindLocked(g wlGlobal, maxVer uint32) (uint32, error) {
	ver := g.version
	if ver > maxVer {
		ver = maxVer
	}
	id := b.wire.allocID()
	var p []byte
	p = wlPutUint32(p, g.name)
	p = wlPutString(p, g.iface)
	p = wlPutUint32(p, ver)
	p = wlPutUint32(p, id)
	if err := b.wire.send(b.regID, 0, p); err != nil {
		return 0, err
	}
	return id, nil
}

func (b *WaylandWlrBackend) roundtripLocked(onEvent func(wlMsg) bool) error {
	cbID := b.wire.allocID()
	var p []byte
	p = wlPutUint32(p, cbID)
	if err := b.wire.send(1, 0, p); err != nil { // wl_display.sync
		return err
	}
	for {
		msg, err := b.wire.recvMsg()
		if err != nil {
			return err
		}
		if msg.objID == 1 && msg.opcode == 0 { // wl_display.error
			closeFDs(msg.fds)
			code := uint32(0)
			if len(msg.body) >= 8 {
				code = binary.LittleEndian.Uint32(msg.body[4:8])
			}
			emsg, _, _ := wlReadString(msg.body, 8)
			return fmt.Errorf("wayland protocol error %d: %s", code, emsg)
		}
		if msg.objID == cbID && msg.opcode == 0 { // wl_callback.done
			closeFDs(msg.fds)
			return nil
		}
		b.handleCommonEventLocked(msg)
		stop := false
		if onEvent != nil {
			stop = onEvent(msg)
		}
		closeFDs(msg.fds)
		if stop {
			// Still drain until cbID done? No, caller can exit early only if no sync expected.
		}
	}
}

func closeFDs(fds []int) {
	for _, fd := range fds {
		_ = unix.Close(fd)
	}
}

func (b *WaylandWlrBackend) handleCommonEventLocked(msg wlMsg) {
	if msg.objID == b.regID && msg.opcode == 0 { // wl_registry.global
		if len(msg.body) < 12 {
			return
		}
		name := binary.LittleEndian.Uint32(msg.body[0:4])
		iface, off, ok := wlReadString(msg.body, 4)
		if !ok || off+4 > len(msg.body) {
			return
		}
		ver := binary.LittleEndian.Uint32(msg.body[off : off+4])
		g := wlGlobal{name: name, iface: iface, version: ver}
		b.globals[iface] = g
		if iface == "wl_output" {
			b.outByG[name] = &wlOutputInfo{globalName: name, scale: 1}
		}
		return
	}

	if out, ok := b.outputs[msg.objID]; ok {
		switch msg.opcode {
		case 0: // geometry
			if len(msg.body) >= 8 {
				out.x = int(int32(binary.LittleEndian.Uint32(msg.body[0:4])))
				out.y = int(int32(binary.LittleEndian.Uint32(msg.body[4:8])))
			}
		case 1: // mode
			if len(msg.body) >= 12 {
				flags := binary.LittleEndian.Uint32(msg.body[0:4])
				if flags&1 != 0 || out.w == 0 { // current
					out.w = int(int32(binary.LittleEndian.Uint32(msg.body[4:8])))
					out.h = int(int32(binary.LittleEndian.Uint32(msg.body[8:12])))
				}
			}
		case 3: // scale
			if len(msg.body) >= 4 {
				sc := int(int32(binary.LittleEndian.Uint32(msg.body[0:4])))
				if sc > 0 {
					out.scale = sc
				}
			}
		}
		return
	}

	for _, out := range b.outputs {
		if out.xdgID != 0 && msg.objID == out.xdgID {
			switch msg.opcode {
			case 0: // logical_position
				if len(msg.body) >= 8 {
					out.logX = int(int32(binary.LittleEndian.Uint32(msg.body[0:4])))
					out.logY = int(int32(binary.LittleEndian.Uint32(msg.body[4:8])))
				}
			case 1: // logical_size
				if len(msg.body) >= 8 {
					out.logW = int(int32(binary.LittleEndian.Uint32(msg.body[0:4])))
					out.logH = int(int32(binary.LittleEndian.Uint32(msg.body[4:8])))
				}
			}
			return
		}
	}

	if b.topMgr != 0 && msg.objID == b.topMgr && msg.opcode == 0 { // toplevel
		if len(msg.body) >= 4 {
			tid := binary.LittleEndian.Uint32(msg.body[0:4])
			b.topLvls[tid] = &wlToplevelInfo{id: tid}
		}
		return
	}
	if tl, ok := b.topLvls[msg.objID]; ok {
		switch msg.opcode {
		case 0: // title
			if s, _, ok := wlReadString(msg.body, 0); ok {
				tl.title = s
			}
		case 1: // app_id
			if s, _, ok := wlReadString(msg.body, 0); ok {
				tl.appID = s
			}
		case 4: // state
			if arr, _, ok := wlReadArray(msg.body, 0); ok {
				minimized := false
				active := false
				for i := 0; i+4 <= len(arr); i += 4 {
					switch binary.LittleEndian.Uint32(arr[i : i+4]) {
					case wlrToplevelStateMinimized:
						minimized = true
					case wlrToplevelStateActive:
						active = true
					}
				}
				tl.minimized = minimized
				tl.active = active
			}
		case 6: // closed
			delete(b.topLvls, msg.objID)
		}
	}
}

func (b *WaylandWlrBackend) initLocked() error {
	b.regID = b.wire.allocID()
	var p []byte
	p = wlPutUint32(p, b.regID)
	if err := b.wire.send(1, 1, p); err != nil { // wl_display.get_registry
		return err
	}
	if err := b.roundtripLocked(nil); err != nil {
		return err
	}

	vpG, hasVP := b.globals["zwlr_virtual_pointer_manager_v1"]
	vkG, hasVK := b.globals["zwp_virtual_keyboard_manager_v1"]
	seatG, hasSeat := b.globals["wl_seat"]
	if !hasVP || !hasVK || !hasSeat {
		return errors.New("wayland wlr: compositor missing zwlr_virtual_pointer/zwp_virtual_keyboard/wl_seat")
	}

	var err error
	if b.seatID, err = b.bindLocked(seatG, 7); err != nil {
		return err
	}
	if b.vpMgrID, err = b.bindLocked(vpG, 2); err != nil {
		return err
	}
	if b.vkMgrID, err = b.bindLocked(vkG, 1); err != nil {
		return err
	}
	if shmG, ok := b.globals["wl_shm"]; ok {
		b.shmID, _ = b.bindLocked(shmG, 1)
	}
	if scG, ok := b.globals["zwlr_screencopy_manager_v1"]; ok {
		ver := scG.version
		if ver > 3 {
			ver = 3
		}
		b.scMgrVer = ver
		b.scMgrID, _ = b.bindLocked(scG, 3)
	}
	if xdgG, ok := b.globals["zxdg_output_manager_v1"]; ok {
		b.xdgOutMgr, _ = b.bindLocked(xdgG, 3)
	}
	if topG, ok := b.globals["zwlr_foreign_toplevel_manager_v1"]; ok {
		b.topMgr, _ = b.bindLocked(topG, 3)
	}

	for gname, out := range b.outByG {
		id, berr := b.bindLocked(wlGlobal{name: gname, iface: "wl_output", version: 3}, 3)
		if berr != nil {
			continue
		}
		out.id = id
		b.outputs[id] = out
		if b.xdgOutMgr != 0 {
			xdgID := b.wire.allocID()
			var xp []byte
			xp = wlPutUint32(xp, xdgID)
			xp = wlPutUint32(xp, id)
			if b.wire.send(b.xdgOutMgr, 1, xp) == nil {
				out.xdgID = xdgID
			}
		}
	}

	// Create virtual pointer & keyboard.
	b.vpID = b.wire.allocID()
	var vpp []byte
	vpp = wlPutUint32(vpp, b.seatID)
	vpp = wlPutUint32(vpp, b.vpID)
	if err := b.wire.send(b.vpMgrID, 0, vpp); err != nil {
		return err
	}
	b.vkID = b.wire.allocID()
	var vkp []byte
	vkp = wlPutUint32(vkp, b.seatID)
	vkp = wlPutUint32(vkp, b.vkID)
	if err := b.wire.send(b.vkMgrID, 0, vkp); err != nil {
		return err
	}
	if err := b.uploadBaseKeymapLocked(); err != nil {
		return err
	}
	return b.roundtripLocked(nil)
}

func (b *WaylandWlrBackend) virtualBoundsLocked() image.Rectangle {
	var union image.Rectangle
	first := true
	for _, out := range b.outputs {
		x, y, w, h := out.logX, out.logY, out.logW, out.logH
		if w <= 0 || h <= 0 {
			x, y, w, h = out.x, out.y, out.w, out.h
		}
		if w <= 0 || h <= 0 {
			continue
		}
		r := image.Rect(x, y, x+w, y+h)
		if first {
			union = r
			first = false
		} else {
			union = union.Union(r)
		}
	}
	if first || union.Dx() <= 0 || union.Dy() <= 0 {
		return image.Rect(0, 0, 1920, 1080)
	}
	return union
}

func (b *WaylandWlrBackend) ScreenBounds(_ context.Context) (image.Rectangle, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return image.Rectangle{}, errors.New("wayland wlr backend closed")
	}
	return b.virtualBoundsLocked(), nil
}

func (b *WaylandWlrBackend) Capture(ctx context.Context) (CaptureData, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return CaptureData{}, errors.New("wayland wlr backend closed")
	}
	// Refresh output/toplevel state.
	_ = b.roundtripLocked(nil)
	bounds := b.virtualBoundsLocked()

	if b.scMgrID != 0 && b.shmID != 0 && len(b.outputs) > 0 {
		if img, err := b.captureOutputsLocked(); err == nil {
			var app, title string
			if win, werr := b.activeWindowLocked(ctx); werr == nil {
				app = win.AppName
				title = win.Title
			}
			return CaptureData{Image: img, Bounds: bounds, ActiveApp: app, ActiveTitle: title}, nil
		}
	}

	// Fallback to grim CLI if present.
	if grimPath, err := exec.LookPath("grim"); err == nil {
		out, rerr := exec.CommandContext(ctx, grimPath, "-t", "png", "-").Output()
		if rerr == nil {
			if dec, _, derr := image.Decode(bytes.NewReader(out)); derr == nil {
				var app, title string
				if win, werr := b.activeWindowLocked(ctx); werr == nil {
					app = win.AppName
					title = win.Title
				}
				return CaptureData{Image: imageToRGBA(dec), Bounds: bounds, ActiveApp: app, ActiveTitle: title}, nil
			}
		}
	}
	return CaptureData{}, errors.New("wayland wlr: screencopy failed and grim unavailable")
}

func (b *WaylandWlrBackend) captureOutputsLocked() (*image.RGBA, error) {
	// Single-output fast path or multi-output bounding-box stitch.
	type captured struct {
		out *wlOutputInfo
		img *image.RGBA
	}
	var shots []captured
	var union image.Rectangle
	first := true
	for _, out := range b.outputs {
		img, err := b.captureOneOutputLocked(out)
		if err != nil {
			return nil, err
		}
		ox, oy := out.logX, out.logY
		if out.logW <= 0 {
			ox, oy = out.x, out.y
		}
		r := image.Rect(ox, oy, ox+img.Bounds().Dx(), oy+img.Bounds().Dy())
		shots = append(shots, captured{out: out, img: img})
		if first {
			union = r
			first = false
		} else {
			union = union.Union(r)
		}
	}
	if len(shots) == 0 {
		return nil, errors.New("no outputs captured")
	}
	if len(shots) == 1 {
		return shots[0].img, nil
	}
	// Stitch outputs proportionally in logical coordinate space so mixed-DPI monitors align with motion_absolute.
	logUnion := b.virtualBoundsLocked()
	maxScale := 1.0
	for _, s := range shots {
		lw, lh := s.out.logW, s.out.logH
		if lw <= 0 || lh <= 0 {
			lw, lh = s.out.w, s.out.h
		}
		if lw > 0 {
			if sx := float64(s.img.Bounds().Dx()) / float64(lw); sx > maxScale {
				maxScale = sx
			}
		}
		if lh > 0 {
			if sy := float64(s.img.Bounds().Dy()) / float64(lh); sy > maxScale {
				maxScale = sy
			}
		}
	}
	canvasW := int(float64(logUnion.Dx())*maxScale + 0.5)
	canvasH := int(float64(logUnion.Dy())*maxScale + 0.5)
	if canvasW <= 0 || canvasH <= 0 {
		canvasW, canvasH = union.Dx(), union.Dy()
	}
	canvas := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
	for _, s := range shots {
		ox, oy, lw, lh := s.out.logX, s.out.logY, s.out.logW, s.out.logH
		if lw <= 0 || lh <= 0 {
			ox, oy, lw, lh = s.out.x, s.out.y, s.img.Bounds().Dx(), s.img.Bounds().Dy()
		}
		dx0 := int(float64(ox-logUnion.Min.X)*maxScale + 0.5)
		dy0 := int(float64(oy-logUnion.Min.Y)*maxScale + 0.5)
		dw := int(float64(lw)*maxScale + 0.5)
		dh := int(float64(lh)*maxScale + 0.5)
		if dw <= 0 || dh <= 0 {
			continue
		}
		src := s.img
		if src.Bounds().Dx() != dw || src.Bounds().Dy() != dh {
			src = resampleRGBA(src, dw, dh)
		}
		for y := range dh {
			ty := dy0 + y
			if ty < 0 || ty >= canvasH {
				continue
			}
			for x := range dw {
				tx := dx0 + x
				if tx < 0 || tx >= canvasW {
					continue
				}
				si := y*src.Stride + x*4
				di := ty*canvas.Stride + tx*4
				copy(canvas.Pix[di:di+4], src.Pix[si:si+4])
			}
		}
	}
	return canvas, nil
}

func resampleRGBA(src *image.RGBA, dstW, dstH int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	sw := src.Bounds().Dx()
	sh := src.Bounds().Dy()
	if sw <= 0 || sh <= 0 || dstW <= 0 || dstH <= 0 {
		return dst
	}
	for dy := range dstH {
		sy := dy * sh / dstH
		srcRow := src.Pix[sy*src.Stride:]
		dstRow := dst.Pix[dy*dst.Stride:]
		for dx := range dstW {
			sx := dx * sw / dstW
			copy(dstRow[dx*4:dx*4+4], srcRow[sx*4:sx*4+4])
		}
	}
	return dst
}

func (b *WaylandWlrBackend) captureOneOutputLocked(out *wlOutputInfo) (*image.RGBA, error) {
	frameID := b.wire.allocID()
	var p []byte
	p = wlPutUint32(p, frameID)
	p = wlPutInt32(p, 1) // overlay_cursor = 1
	p = wlPutUint32(p, out.id)
	if err := b.wire.send(b.scMgrID, 0, p); err != nil {
		return nil, err
	}

	var (
		format, width, height, stride, flags uint32
		hasBuf, ready, failed                bool
		shmFD                                = -1
		poolID, bufID                        uint32
		shmData                              []byte
		copySent                             bool
	)
	defer func() {
		if bufID != 0 {
			_ = b.wire.send(bufID, 0, nil)
		}
		if poolID != 0 {
			_ = b.wire.send(poolID, 1, nil)
		}
		_ = b.wire.send(frameID, 1, nil) // frame.destroy
		if shmData != nil {
			_ = unix.Munmap(shmData)
		}
		if shmFD >= 0 {
			_ = unix.Close(shmFD)
		}
	}()

	sendCopy := func() error {
		if copySent || !hasBuf {
			return nil
		}
		copySent = true
		size := int(stride * height)
		fd, err := unix.MemfdCreate("cua-wl-shm", unix.MFD_CLOEXEC)
		if err != nil {
			return err
		}
		shmFD = fd
		if err := unix.Ftruncate(fd, int64(size)); err != nil {
			return err
		}
		shmData, err = unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
		if err != nil {
			return err
		}
		poolID = b.wire.allocID()
		var pp []byte
		pp = wlPutUint32(pp, poolID)
		pp = wlPutInt32(pp, int32(size))
		if err := b.wire.send(b.shmID, 0, pp, fd); err != nil {
			return err
		}
		bufID = b.wire.allocID()
		var bp []byte
		bp = wlPutUint32(bp, bufID)
		bp = wlPutInt32(bp, 0)
		bp = wlPutInt32(bp, int32(width))
		bp = wlPutInt32(bp, int32(height))
		bp = wlPutInt32(bp, int32(stride))
		bp = wlPutUint32(bp, format)
		if err := b.wire.send(poolID, 0, bp); err != nil {
			return err
		}
		var cp []byte
		cp = wlPutUint32(cp, bufID)
		return b.wire.send(frameID, 0, cp) // copy
	}

	for !ready && !failed {
		msg, err := b.wire.recvMsg()
		if err != nil {
			return nil, err
		}
		if msg.objID == 1 && msg.opcode == 0 {
			closeFDs(msg.fds)
			emsg, _, _ := wlReadString(msg.body, 8)
			return nil, fmt.Errorf("wayland screencopy error: %s", emsg)
		}
		if msg.objID == frameID {
			switch msg.opcode {
			case 0: // buffer
				if len(msg.body) >= 16 {
					format = binary.LittleEndian.Uint32(msg.body[0:4])
					width = binary.LittleEndian.Uint32(msg.body[4:8])
					height = binary.LittleEndian.Uint32(msg.body[8:12])
					stride = binary.LittleEndian.Uint32(msg.body[12:16])
					hasBuf = true
					if b.scMgrVer < 3 {
						if err := sendCopy(); err != nil {
							closeFDs(msg.fds)
							return nil, err
						}
					}
				}
			case 1: // flags
				if len(msg.body) >= 4 {
					flags = binary.LittleEndian.Uint32(msg.body[0:4])
				}
			case 2: // ready
				ready = true
			case 3: // failed
				failed = true
			case 6: // buffer_done (v3)
				if err := sendCopy(); err != nil {
					closeFDs(msg.fds)
					return nil, err
				}
			}
		} else {
			b.handleCommonEventLocked(msg)
		}
		closeFDs(msg.fds)
	}
	if failed {
		return nil, errors.New("wayland screencopy frame failed")
	}
	return wlShmToRGBA(shmData, int(width), int(height), int(stride), format, flags&wlrScreencopyFlagYInvert != 0)
}

func wlShmToRGBA(raw []byte, width, height, stride int, format uint32, yInvert bool) (*image.RGBA, error) {
	if width <= 0 || height <= 0 || stride < width*4 || len(raw) < stride*height {
		return nil, fmt.Errorf("invalid wl_shm buffer %dx%d stride=%d len=%d", width, height, stride, len(raw))
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		sy := y
		if yInvert {
			sy = height - 1 - y
		}
		srcRow := raw[sy*stride:]
		dstRow := img.Pix[y*img.Stride:]
		for x := range width {
			si := x * 4
			di := x * 4
			switch format {
			case wlShmFormatXRGB8888, wlShmFormatARGB8888:
				// Little-endian BGRA
				dstRow[di] = srcRow[si+2]
				dstRow[di+1] = srcRow[si+1]
				dstRow[di+2] = srcRow[si]
				dstRow[di+3] = 255
			case wlShmFormatXBGR8888, wlShmFormatABGR8888:
				// Little-endian RGBA
				dstRow[di] = srcRow[si]
				dstRow[di+1] = srcRow[si+1]
				dstRow[di+2] = srcRow[si+2]
				dstRow[di+3] = 255
			default:
				return nil, fmt.Errorf("unsupported wl_shm format %#x", format)
			}
		}
	}
	return img, nil
}

func (b *WaylandWlrBackend) ActiveWindow(ctx context.Context) (WindowInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_ = b.roundtripLocked(nil)
	return b.activeWindowLocked(ctx)
}

func (b *WaylandWlrBackend) activeWindowLocked(ctx context.Context) (WindowInfo, error) {
	for _, tl := range b.topLvls {
		if tl.active {
			info := WindowInfo{ID: uint64(tl.id), AppName: tl.appID, Class: tl.appID, Title: tl.title}
			if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" || os.Getenv("SWAYSOCK") != "" {
				if comp, err := queryCompositorActiveWindow(ctx); err == nil {
					if comp.Title == tl.title || strings.EqualFold(comp.AppName, tl.appID) || strings.EqualFold(comp.Class, tl.appID) {
						info.PID = comp.PID
						info.ExePath = comp.ExePath
						info.NativeRef = comp.NativeRef
					}
				}
			}
			return info, nil
		}
	}
	return queryCompositorActiveWindow(ctx)
}

func (b *WaylandWlrBackend) ListWindows(ctx context.Context) ([]WindowInfo, error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, errors.New("wayland wlr backend closed")
	}
	_ = b.roundtripLocked(nil)
	var wins []WindowInfo
	for _, tl := range b.topLvls {
		info := WindowInfo{
			ID:      uint64(tl.id),
			AppName: tl.appID,
			Class:   tl.appID,
			Title:   tl.title,
		}
		if tl.active {
			wins = append([]WindowInfo{info}, wins...)
		} else {
			wins = append(wins, info)
		}
	}
	b.mu.Unlock()
	if len(wins) == 0 {
		return listCompositorWindows(ctx)
	}
	return wins, nil
}

func (b *WaylandWlrBackend) ActivateWindow(ctx context.Context, win WindowInfo) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return errors.New("wayland wlr backend closed")
	}
	if b.topMgr != 0 && b.seatID != 0 && win.ID != 0 {
		if tl, ok := b.topLvls[uint32(win.ID)]; ok {
			if tl.minimized {
				// zwlr_foreign_toplevel_handle_v1.unset_minimized = opcode 3
				_ = b.wire.send(tl.id, 3, nil)
			}
			// zwlr_foreign_toplevel_handle_v1.activate = opcode 4 (opcode 5 is close!)
			_ = b.wire.send(tl.id, 4, wlPutUint32(nil, b.seatID))
			_ = b.roundtripLocked(nil)
			b.mu.Unlock()

			deadline := time.Now().Add(600 * time.Millisecond)
			for time.Now().Before(deadline) {
				b.mu.Lock()
				if b.closed {
					b.mu.Unlock()
					return errors.New("wayland wlr backend closed")
				}
				_ = b.roundtripLocked(nil)
				cur, exists := b.topLvls[uint32(win.ID)]
				active := exists && cur.active
				b.mu.Unlock()
				if active {
					return nil
				}
				if err := sleepContext(ctx, 50*time.Millisecond); err != nil {
					return err
				}
			}
			return &PolicyError{
				Code:    ErrCodeExecutionFailed,
				Message: fmt.Sprintf("failed to activate Wayland window (%s)", describeWindow(win)),
			}
		}
	}
	b.mu.Unlock()
	return activateCompositorWindow(ctx, win)
}

func (b *WaylandWlrBackend) WindowAt(_ context.Context, _, _ int) (WindowInfo, error) {
	return WindowInfo{}, ErrWindowInfoUnavailable
}

func (b *WaylandWlrBackend) CheckScreenLocked(ctx context.Context) (bool, error) {
	return checkDBusScreenLocked(ctx)
}

func (b *WaylandWlrBackend) pointerFrameLocked() error {
	return b.wire.send(b.vpID, 4, nil)
}

func (b *WaylandWlrBackend) moveAbsLocked(normX, normY int) error {
	cx := ClampCoord(normX)
	cy := ClampCoord(normY)
	var p []byte
	p = wlPutUint32(p, uint32(time.Now().UnixMilli()))
	p = wlPutUint32(p, uint32(cx))
	p = wlPutUint32(p, uint32(cy))
	p = wlPutUint32(p, 1000)
	p = wlPutUint32(p, 1000)
	if err := b.wire.send(b.vpID, 1, p); err != nil {
		return err
	}
	return b.pointerFrameLocked()
}

func (b *WaylandWlrBackend) Move(_ context.Context, normX, normY int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.moveAbsLocked(normX, normY); err != nil {
		return err
	}
	return b.roundtripLocked(nil)
}

func (b *WaylandWlrBackend) Click(ctx context.Context, normX, normY int, btn MouseButton, repeats int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.moveAbsLocked(normX, normY); err != nil {
		return err
	}
	code := uint32(evdevMouseButton(btn))
	if repeats < 1 {
		repeats = 1
	}
	for i := range repeats {
		if err := ctxError(ctx); err != nil {
			return err
		}
		var down []byte
		down = wlPutUint32(down, uint32(time.Now().UnixMilli()))
		down = wlPutUint32(down, code)
		down = wlPutUint32(down, wlPointerButtonPressed)
		if err := b.wire.send(b.vpID, 2, down); err != nil {
			return err
		}
		_ = b.pointerFrameLocked()
		_ = b.roundtripLocked(nil)

		sleepErr := sleepContext(ctx, x11ClickHoldDelay)
		var up []byte
		up = wlPutUint32(up, uint32(time.Now().UnixMilli()))
		up = wlPutUint32(up, code)
		up = wlPutUint32(up, wlPointerButtonReleased)
		relErr := b.wire.send(b.vpID, 2, up)
		_ = b.pointerFrameLocked()
		_ = b.roundtripLocked(nil)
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

func (b *WaylandWlrBackend) MouseButton(_ context.Context, normX, normY int, btn MouseButton, down bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if normX >= 0 && normY >= 0 {
		if err := b.moveAbsLocked(normX, normY); err != nil {
			return err
		}
	}
	state := uint32(wlPointerButtonReleased)
	if down {
		state = wlPointerButtonPressed
	}
	var payload []byte
	payload = wlPutUint32(payload, uint32(time.Now().UnixMilli()))
	payload = wlPutUint32(payload, uint32(evdevMouseButton(btn)))
	payload = wlPutUint32(payload, state)
	if err := b.wire.send(b.vpID, 2, payload); err != nil {
		return err
	}
	if err := b.pointerFrameLocked(); err != nil {
		return err
	}
	return b.roundtripLocked(nil)
}

func (b *WaylandWlrBackend) Drag(ctx context.Context, startX, startY, endX, endY int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.moveAbsLocked(startX, startY); err != nil {
		return err
	}
	var down []byte
	down = wlPutUint32(down, uint32(time.Now().UnixMilli()))
	down = wlPutUint32(down, uint32(evdevButtonLeft))
	down = wlPutUint32(down, wlPointerButtonPressed)
	if err := b.wire.send(b.vpID, 2, down); err != nil {
		return err
	}
	_ = b.pointerFrameLocked()
	defer func() {
		var up []byte
		up = wlPutUint32(up, uint32(time.Now().UnixMilli()))
		up = wlPutUint32(up, uint32(evdevButtonLeft))
		up = wlPutUint32(up, wlPointerButtonReleased)
		_ = b.wire.send(b.vpID, 2, up)
		_ = b.pointerFrameLocked()
		_ = b.roundtripLocked(nil)
	}()

	for i := 1; i <= x11DragSteps; i++ {
		if err := ctxError(ctx); err != nil {
			return err
		}
		nx := startX + (endX-startX)*i/x11DragSteps
		ny := startY + (endY-startY)*i/x11DragSteps
		if err := b.moveAbsLocked(nx, ny); err != nil {
			return err
		}
		if err := sleepContext(ctx, x11DragStepDelay); err != nil {
			return err
		}
	}
	return nil
}

func (b *WaylandWlrBackend) Scroll(ctx context.Context, normX, normY int, dir ScrollDirection, clicks int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.moveAbsLocked(normX, normY); err != nil {
		return err
	}
	axis := wlPointerAxisVertical
	disc := int32(1)
	switch dir {
	case ScrollUp:
		axis, disc = wlPointerAxisVertical, -1
	case ScrollDown:
		axis, disc = wlPointerAxisVertical, 1
	case ScrollLeft:
		axis, disc = wlPointerAxisHorizontal, -1
	case ScrollRight:
		axis, disc = wlPointerAxisHorizontal, 1
	default:
		return &PolicyError{Code: ErrCodeInvalidParams, Message: fmt.Sprintf("invalid scroll direction %q", dir)}
	}
	for range clicks {
		if err := ctxError(ctx); err != nil {
			return err
		}
		var src []byte
		src = wlPutUint32(src, wlPointerAxisSrcWheel)
		_ = b.wire.send(b.vpID, 5, src)
		var ad []byte
		ad = wlPutUint32(ad, uint32(time.Now().UnixMilli()))
		ad = wlPutUint32(ad, axis)
		ad = wlPutFixed(ad, float64(disc)*15.0)
		ad = wlPutInt32(ad, disc)
		if err := b.wire.send(b.vpID, 7, ad); err != nil {
			return err
		}
		_ = b.pointerFrameLocked()
		_ = b.roundtripLocked(nil)
		if err := sleepContext(ctx, 10*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func (b *WaylandWlrBackend) uploadKeymapLocked(keymap string) error {
	raw := append([]byte(keymap), 0)
	fd, err := unix.MemfdCreate("cua-xkb", unix.MFD_CLOEXEC)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if _, err := unix.Write(fd, raw); err != nil {
		return err
	}
	var p []byte
	p = wlPutUint32(p, wlKeymapXKBV1)
	p = wlPutUint32(p, uint32(len(raw)))
	return b.wire.send(b.vkID, 0, p, fd)
}

func (b *WaylandWlrBackend) uploadBaseKeymapLocked() error {
	if err := b.uploadKeymapLocked(buildUSXKBKeymap()); err != nil {
		return err
	}
	b.hasBaseMap = true
	return nil
}

func (b *WaylandWlrBackend) vkKeyLocked(evdev uint16, pressed bool) error {
	state := wlKeyReleased
	if pressed {
		state = wlKeyPressed
	}
	var p []byte
	p = wlPutUint32(p, uint32(time.Now().UnixMilli()))
	p = wlPutUint32(p, uint32(evdev))
	p = wlPutUint32(p, state)
	if err := b.wire.send(b.vkID, 1, p); err != nil {
		return err
	}
	// Update XKB modifier bitmask when modifier keys change.
	bit := modifierBitForEvdev(evdev)
	if bit != 0 {
		if pressed {
			b.modMask |= bit
		} else {
			b.modMask &^= bit
		}
		var mp []byte
		mp = wlPutUint32(mp, b.modMask)
		mp = wlPutUint32(mp, 0)
		mp = wlPutUint32(mp, 0)
		mp = wlPutUint32(mp, 0)
		_ = b.wire.send(b.vkID, 2, mp)
	}
	return nil
}

func modifierBitForEvdev(evdev uint16) uint32 {
	switch evdev {
	case evdevKeyLeftShift, evdevKeyRightShift:
		return 1 // Shift
	case evdevKeyLeftCtrl, evdevKeyRightCtrl:
		return 4 // Control
	case evdevKeyLeftAlt, evdevKeyRightAlt:
		return 8 // Mod1 (Alt)
	case evdevKeyLeftMeta, evdevKeyRightMeta:
		return 64 // Mod4 (Super)
	default:
		return 0
	}
}

func (b *WaylandWlrBackend) KeyEvent(_ context.Context, key KeySpec, down bool, up bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.hasBaseMap {
		if err := b.uploadBaseKeymapLocked(); err != nil {
			return err
		}
	}
	if key.EvdevCode == 0 {
		if down && up && (key.XKBKeysym >= 0x01000000 || (key.XKBKeysym >= 0x20 && key.XKBKeysym <= 0xff)) {
			return b.typeSingleUnicodeLocked(rune(key.XKBKeysym & 0x00ffffff))
		}
		return fmt.Errorf("wayland wlr: key %q has no evdev code", key.Canonical)
	}
	wrapShift := key.NeedsShift && !key.IsModifier && down && up
	if wrapShift {
		if err := b.vkKeyLocked(evdevKeyLeftShift, true); err != nil {
			return err
		}
		defer func() {
			_ = b.vkKeyLocked(evdevKeyLeftShift, false)
			_ = b.roundtripLocked(nil)
		}()
	}
	if down {
		if err := b.vkKeyLocked(key.EvdevCode, true); err != nil {
			return err
		}
	}
	if up {
		if err := b.vkKeyLocked(key.EvdevCode, false); err != nil {
			return err
		}
	}
	return b.roundtripLocked(nil)
}

func (b *WaylandWlrBackend) Hotkey(ctx context.Context, keys []KeySpec) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.hasBaseMap {
		if err := b.uploadBaseKeymapLocked(); err != nil {
			return err
		}
	}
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
	pressed := make([]uint16, 0, len(keys)+1)
	defer func() {
		for i := len(pressed) - 1; i >= 0; i-- {
			_ = b.vkKeyLocked(pressed[i], false)
		}
		_ = b.roundtripLocked(nil)
	}()
	if needAutoShift && !hasShiftKey {
		if err := b.vkKeyLocked(evdevKeyLeftShift, true); err != nil {
			return err
		}
		pressed = append(pressed, evdevKeyLeftShift)
	}
	for _, k := range keys {
		if err := ctxError(ctx); err != nil {
			return err
		}
		if k.EvdevCode == 0 {
			return fmt.Errorf("wayland wlr: hotkey key %q has no evdev code", k.Canonical)
		}
		if err := b.vkKeyLocked(k.EvdevCode, true); err != nil {
			return err
		}
		pressed = append(pressed, k.EvdevCode)
	}
	_ = b.roundtripLocked(nil)
	return sleepContext(ctx, x11ClickHoldDelay)
}

func (b *WaylandWlrBackend) typeSingleUnicodeLocked(r rune) error {
	sym := fmt.Sprintf("U%04X", r)
	b.hasBaseMap = false
	if err := b.uploadKeymapLocked(buildSingleSymbolXKBKeymap(sym)); err != nil {
		return err
	}
	// Evdev keycode 1 (XKB <K01> = 9) carries the Unicode symbol.
	if err := b.vkKeyLocked(1, true); err != nil {
		return err
	}
	if err := b.vkKeyLocked(1, false); err != nil {
		return err
	}
	_ = b.roundtripLocked(nil)
	return b.uploadBaseKeymapLocked()
}

func (b *WaylandWlrBackend) TypeText(ctx context.Context, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.hasBaseMap {
		if err := b.uploadBaseKeymapLocked(); err != nil {
			return err
		}
	}
	for _, r := range text {
		if err := ctxError(ctx); err != nil {
			return err
		}
		if code, shift, ok := usASCIIEvdev(r); ok {
			if shift {
				_ = b.vkKeyLocked(evdevKeyLeftShift, true)
			}
			_ = b.vkKeyLocked(code, true)
			_ = b.vkKeyLocked(code, false)
			if shift {
				_ = b.vkKeyLocked(evdevKeyLeftShift, false)
			}
			_ = b.roundtripLocked(nil)
			continue
		}
		if err := b.typeSingleUnicodeLocked(r); err != nil {
			return err
		}
	}
	return nil
}

func (b *WaylandWlrBackend) LaunchApp(ctx context.Context, appName string) (WindowInfo, error) {
	return launchLinuxApp(ctx, appName, b.ActiveWindow, b)
}

func (b *WaylandWlrBackend) UserIdle(_ context.Context) (time.Duration, error) {
	return 0, errors.New("wayland wlr idle probe unavailable")
}

// usASCIIEvdev maps printable ASCII, \n, and \t to US QWERTY evdev keycode + shift flag.
func usASCIIEvdev(r rune) (uint16, bool, bool) {
	if r >= 'a' && r <= 'z' {
		if spec, ok := keyTable[string(r)]; ok {
			return spec.EvdevCode, false, true
		}
	}
	if r >= 'A' && r <= 'Z' {
		if spec, ok := keyTable[string(r+('a'-'A'))]; ok {
			return spec.EvdevCode, true, true
		}
	}
	switch r {
	case '\n', '\r':
		return evdevKeyEnter, false, true
	case '\t':
		return evdevKeyTab, false, true
	case ' ':
		return evdevKeySpace, false, true
	case '0':
		return evdevKey0, false, true
	case ')':
		return evdevKey0, true, true
	case '1':
		return evdevKey1, false, true
	case '!':
		return evdevKey1, true, true
	case '2':
		return evdevKey2, false, true
	case '@':
		return evdevKey2, true, true
	case '3':
		return evdevKey3, false, true
	case '#':
		return evdevKey3, true, true
	case '4':
		return evdevKey4, false, true
	case '$':
		return evdevKey4, true, true
	case '5':
		return evdevKey5, false, true
	case '%':
		return evdevKey5, true, true
	case '6':
		return evdevKey6, false, true
	case '^':
		return evdevKey6, true, true
	case '7':
		return evdevKey7, false, true
	case '&':
		return evdevKey7, true, true
	case '8':
		return evdevKey8, false, true
	case '*':
		return evdevKey8, true, true
	case '9':
		return evdevKey9, false, true
	case '(':
		return evdevKey9, true, true
	case '-':
		return evdevKeyMinus, false, true
	case '_':
		return evdevKeyMinus, true, true
	case '=':
		return evdevKeyEqual, false, true
	case '+':
		return evdevKeyEqual, true, true
	case '[':
		return evdevKeyLeftBrace, false, true
	case '{':
		return evdevKeyLeftBrace, true, true
	case ']':
		return evdevKeyRightBrace, false, true
	case '}':
		return evdevKeyRightBrace, true, true
	case '\\':
		return evdevKeyBackslash, false, true
	case '|':
		return evdevKeyBackslash, true, true
	case ';':
		return evdevKeySemicolon, false, true
	case ':':
		return evdevKeySemicolon, true, true
	case '\'':
		return evdevKeyApostrophe, false, true
	case '"':
		return evdevKeyApostrophe, true, true
	case '`':
		return evdevKeyGrave, false, true
	case '~':
		return evdevKeyGrave, true, true
	case ',':
		return evdevKeyComma, false, true
	case '<':
		return evdevKeyComma, true, true
	case '.':
		return evdevKeyDot, false, true
	case '>':
		return evdevKeyDot, true, true
	case '/':
		return evdevKeySlash, false, true
	case '?':
		return evdevKeySlash, true, true
	}
	return 0, false, false
}

func buildSingleSymbolXKBKeymap(sym string) string {
	return fmt.Sprintf(`xkb_keymap {
xkb_keycodes "single" {
  minimum = 8;
  maximum = 255;
  <K01> = 9;
};
xkb_types "minimal" {
  virtual_modifiers NumLock;
  type "ONE_LEVEL" {
    modifiers = None;
    map[None] = Level1;
  };
};
xkb_compatibility "minimal" {
  interpret Any+AnyOf(all) { action = SetMods(modifiers=modMapMods); };
};
xkb_symbols "single" {
  key <K01> { [ %s ] };
};
};
`, sym)
}

func buildUSXKBKeymap() string {
	return `xkb_keymap {
xkb_keycodes "evdev_minimal" {
  minimum = 8;
  maximum = 255;
  <ESC>  = 9;   <AE01> = 10;  <AE02> = 11;  <AE03> = 12;  <AE04> = 13;
  <AE05> = 14;  <AE06> = 15;  <AE07> = 16;  <AE08> = 17;  <AE09> = 18;
  <AE10> = 19;  <AE11> = 20;  <AE12> = 21;  <BKSP> = 22;  <TAB>  = 23;
  <AD01> = 24;  <AD02> = 25;  <AD03> = 26;  <AD04> = 27;  <AD05> = 28;
  <AD06> = 29;  <AD07> = 30;  <AD08> = 31;  <AD09> = 32;  <AD10> = 33;
  <AD11> = 34;  <AD12> = 35;  <RTRN> = 36;  <LCTL> = 37;
  <AC01> = 38;  <AC02> = 39;  <AC03> = 40;  <AC04> = 41;  <AC05> = 42;
  <AC06> = 43;  <AC07> = 44;  <AC08> = 45;  <AC09> = 46;  <AC10> = 47;
  <AC11> = 48;  <TLDE> = 49;  <LFSH> = 50;  <BKSL> = 51;
  <AB01> = 52;  <AB02> = 53;  <AB03> = 54;  <AB04> = 55;  <AB05> = 56;
  <AB06> = 57;  <AB07> = 58;  <AB08> = 59;  <AB09> = 60;  <AB10> = 61;
  <RTSH> = 62;  <LALT> = 64;  <SPCE> = 65;  <CAPS> = 66;
  <FK01> = 67;  <FK02> = 68;  <FK03> = 69;  <FK04> = 70;  <FK05> = 71;
  <FK06> = 72;  <FK07> = 73;  <FK08> = 74;  <FK09> = 75;  <FK10> = 76;
  <FK11> = 95;  <FK12> = 96;  <RCTL> = 105; <PRSC> = 107; <RALT> = 108;
  <HOME> = 110; <UP>   = 111; <PGUP> = 112; <LEFT> = 113; <RGHT> = 114;
  <END>  = 115; <DOWN> = 116; <PGDN> = 117; <INS>  = 118; <DELE> = 119;
  <PAUS> = 127; <LWIN> = 133; <RWIN> = 134;
  <FK13> = 191; <FK14> = 192; <FK15> = 193; <FK16> = 194; <FK17> = 195;
  <FK18> = 196; <FK19> = 197; <FK20> = 198; <FK21> = 199; <FK22> = 200;
  <FK23> = 201; <FK24> = 202;
};
xkb_types "minimal" {
  type "ONE_LEVEL" { modifiers = None; map[None] = Level1; };
  type "TWO_LEVEL" { modifiers = Shift; map[Shift] = Level2; };
  type "ALPHABETIC" { modifiers = Shift; map[Shift] = Level2; };
};
xkb_compatibility "minimal" {
  interpret Shift_L+AnyOf(all) { action = SetMods(modifiers=Shift); };
  interpret Shift_R+AnyOf(all) { action = SetMods(modifiers=Shift); };
  interpret Control_L+AnyOf(all) { action = SetMods(modifiers=Control); };
  interpret Control_R+AnyOf(all) { action = SetMods(modifiers=Control); };
  interpret Alt_L+AnyOf(all) { action = SetMods(modifiers=Mod1); };
  interpret Alt_R+AnyOf(all) { action = SetMods(modifiers=Mod1); };
  interpret Super_L+AnyOf(all) { action = SetMods(modifiers=Mod4); };
  interpret Super_R+AnyOf(all) { action = SetMods(modifiers=Mod4); };
  interpret Any+AnyOf(all) { action = SetMods(modifiers=modMapMods); };
};
xkb_symbols "us_minimal" {
  key <ESC>  { [ Escape ] };
  key <AE01> { [ 1, exclam ] };
  key <AE02> { [ 2, at ] };
  key <AE03> { [ 3, numbersign ] };
  key <AE04> { [ 4, dollar ] };
  key <AE05> { [ 5, percent ] };
  key <AE06> { [ 6, asciicircum ] };
  key <AE07> { [ 7, ampersand ] };
  key <AE08> { [ 8, asterisk ] };
  key <AE09> { [ 9, parenleft ] };
  key <AE10> { [ 0, parenright ] };
  key <AE11> { [ minus, underscore ] };
  key <AE12> { [ equal, plus ] };
  key <BKSP> { [ BackSpace ] };
  key <TAB>  { [ Tab ] };
  key <AD01> { [ q, Q ] }; key <AD02> { [ w, W ] }; key <AD03> { [ e, E ] };
  key <AD04> { [ r, R ] }; key <AD05> { [ t, T ] }; key <AD06> { [ y, Y ] };
  key <AD07> { [ u, U ] }; key <AD08> { [ i, I ] }; key <AD09> { [ o, O ] };
  key <AD10> { [ p, P ] }; key <AD11> { [ bracketleft, braceleft ] };
  key <AD12> { [ bracketright, braceright ] };
  key <RTRN> { [ Return ] };
  key <LCTL> { [ Control_L ] };
  key <AC01> { [ a, A ] }; key <AC02> { [ s, S ] }; key <AC03> { [ d, D ] };
  key <AC04> { [ f, F ] }; key <AC05> { [ g, G ] }; key <AC06> { [ h, H ] };
  key <AC07> { [ j, J ] }; key <AC08> { [ k, K ] }; key <AC09> { [ l, L ] };
  key <AC10> { [ semicolon, colon ] }; key <AC11> { [ apostrophe, quotedbl ] };
  key <TLDE> { [ grave, asciitilde ] };
  key <LFSH> { [ Shift_L ] };
  key <BKSL> { [ backslash, bar ] };
  key <AB01> { [ z, Z ] }; key <AB02> { [ x, X ] }; key <AB03> { [ c, C ] };
  key <AB04> { [ v, V ] }; key <AB05> { [ b, B ] }; key <AB06> { [ n, N ] };
  key <AB07> { [ m, M ] }; key <AB08> { [ comma, less ] };
  key <AB09> { [ period, greater ] }; key <AB10> { [ slash, question ] };
  key <RTSH> { [ Shift_R ] };
  key <LALT> { [ Alt_L ] };
  key <SPCE> { [ space ] };
  key <CAPS> { [ Caps_Lock ] };
  key <FK01> { [ F1 ] }; key <FK02> { [ F2 ] }; key <FK03> { [ F3 ] };
  key <FK04> { [ F4 ] }; key <FK05> { [ F5 ] }; key <FK06> { [ F6 ] };
  key <FK07> { [ F7 ] }; key <FK08> { [ F8 ] }; key <FK09> { [ F9 ] };
  key <FK10> { [ F10 ] }; key <FK11> { [ F11 ] }; key <FK12> { [ F12 ] };
  key <FK13> { [ F13 ] }; key <FK14> { [ F14 ] }; key <FK15> { [ F15 ] };
  key <FK16> { [ F16 ] }; key <FK17> { [ F17 ] }; key <FK18> { [ F18 ] };
  key <FK19> { [ F19 ] }; key <FK20> { [ F20 ] }; key <FK21> { [ F21 ] };
  key <FK22> { [ F22 ] }; key <FK23> { [ F23 ] }; key <FK24> { [ F24 ] };
  key <RCTL> { [ Control_R ] };
  key <PRSC> { [ Print ] };
  key <RALT> { [ Alt_R ] };
  key <HOME> { [ Home ] };
  key <UP>   { [ Up ] };
  key <PGUP> { [ Page_Up ] };
  key <LEFT> { [ Left ] };
  key <RGHT> { [ Right ] };
  key <END>  { [ End ] };
  key <DOWN> { [ Down ] };
  key <PGDN> { [ Page_Down ] };
  key <INS>  { [ Insert ] };
  key <DELE> { [ Delete ] };
  key <PAUS> { [ Pause ] };
  key <LWIN> { [ Super_L ] };
  key <RWIN> { [ Super_R ] };
  modifier_map Shift { <LFSH>, <RTSH> };
  modifier_map Control { <LCTL>, <RCTL> };
  modifier_map Mod1 { <LALT>, <RALT> };
  modifier_map Mod4 { <LWIN>, <RWIN> };
};
};
`
}
