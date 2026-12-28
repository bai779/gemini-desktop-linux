package cua

import (
	"context"
	"fmt"
	"image"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const atspiPerCallTimeout = 150 * time.Millisecond

func atspiCallCtx(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, atspiPerCallTimeout)
}

// AT-SPI2 D-Bus interfaces and constants (verified against libatspi 2.0 headers).
const (
	atspiBusDest      = "org.a11y.Bus"
	atspiBusPath      = dbus.ObjectPath("/org/a11y/bus")
	atspiBusIface     = "org.a11y.Bus"
	atspiRegistryDest = "org.a11y.atspi.Registry"
	atspiRootPath     = dbus.ObjectPath("/org/a11y/atspi/accessible/root")

	atspiIfaceAccessible = "org.a11y.atspi.Accessible"
	atspiIfaceComponent  = "org.a11y.atspi.Component"
	atspiIfaceText       = "org.a11y.atspi.Text"

	atspiCoordScreen uint32 = 0

	// AtspiStateType bit indices.
	atspiStateActive    = 1
	atspiStateDefunct   = 6
	atspiStateEnabled   = 8
	atspiStateSensitive = 24
	atspiStateShowing   = 25
	atspiStateVisible   = 30

	// AtspiRole numeric IDs.
	atspiRoleCheckBox          = 7
	atspiRoleCheckMenuItem     = 8
	atspiRoleComboBox          = 11
	atspiRoleDialog            = 16
	atspiRoleFrame             = 23
	atspiRoleImage             = 27
	atspiRoleLabel             = 29
	atspiRoleListItem          = 32
	atspiRoleMenuItem          = 35
	atspiRolePageTab           = 37
	atspiRolePasswordText      = 40
	atspiRolePushButton        = 43
	atspiRoleRadioButton       = 44
	atspiRoleRadioMenuItem     = 45
	atspiRoleSlider            = 51
	atspiRoleSpinButton        = 52
	atspiRoleTableCell         = 56
	atspiRoleTableColumnHeader = 57
	atspiRoleTableRowHeader    = 58
	atspiRoleText              = 61
	atspiRoleToggleButton      = 62
	atspiRoleToolBar           = 63
	atspiRoleWindow            = 69
	atspiRoleParagraph         = 73
	atspiRoleEntry             = 79
	atspiRoleDocumentFrame     = 82
	atspiRoleLink              = 88
	atspiRoleTreeItem          = 91
	atspiRoleDocumentText      = 94
	atspiRoleDocumentWeb       = 95
	atspiRoleStatic            = 116
)

type atspiRef struct {
	Bus  string
	Path dbus.ObjectPath
}

type atspiRect struct {
	X int32
	Y int32
	W int32
	H int32
}

type linuxA11yClient struct {
	mu   sync.Mutex
	conn *dbus.Conn
}

func (c *linuxA11yClient) ensureConn(ctx context.Context) (*dbus.Conn, error) {
	if err := ctxError(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		return c.conn, nil
	}
	sess, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, &PolicyError{
			Code:    ErrCodeUnsupportedPlatform,
			Message: "UI Automation (AT-SPI2) is not available on this host",
		}
	}
	defer sess.Close()

	var addr string
	if err := sess.Object(atspiBusDest, atspiBusPath).CallWithContext(ctx, atspiBusIface+".GetAddress", 0).Store(&addr); err != nil || strings.TrimSpace(addr) == "" {
		return nil, &PolicyError{
			Code:    ErrCodeUnsupportedPlatform,
			Message: "UI Automation (AT-SPI2) is not available on this host",
		}
	}
	a11yConn, err := dbus.Dial(addr)
	if err != nil {
		return nil, &PolicyError{
			Code:    ErrCodeUnsupportedPlatform,
			Message: fmt.Sprintf("connecting to AT-SPI2 bus: %v", err),
		}
	}
	if err := a11yConn.Auth(nil); err != nil {
		_ = a11yConn.Close()
		return nil, &PolicyError{
			Code:    ErrCodeUnsupportedPlatform,
			Message: fmt.Sprintf("authenticating to AT-SPI2 bus: %v", err),
		}
	}
	if err := a11yConn.Hello(); err != nil {
		_ = a11yConn.Close()
		return nil, &PolicyError{
			Code:    ErrCodeUnsupportedPlatform,
			Message: fmt.Sprintf("AT-SPI2 bus handshake failed: %v", err),
		}
	}
	c.conn = a11yConn
	return c.conn, nil
}

func (c *linuxA11yClient) resetConn() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
}

func (c *linuxA11yClient) Close() {
	c.resetConn()
}

func atspiHasState(states []uint32, bit int) bool {
	word := bit / 32
	if word < 0 || word >= len(states) {
		return false
	}
	return (states[word] & (1 << uint(bit%32))) != 0
}

func mapAtspiRole(roleID uint32, roleName string) (canonical string, isPassword bool) {
	if roleID == atspiRolePasswordText || strings.Contains(strings.ToLower(roleName), "password") {
		return "password_field", true
	}
	switch roleID {
	case atspiRolePushButton, atspiRoleToggleButton:
		return "button", false
	case atspiRoleCheckBox:
		return "checkbox", false
	case atspiRoleComboBox:
		return "combobox", false
	case atspiRoleEntry, atspiRoleText:
		return "text_field", false
	case atspiRoleLink:
		return "link", false
	case atspiRoleImage:
		return "image", false
	case atspiRoleListItem:
		return "listitem", false
	case atspiRoleMenuItem, atspiRoleCheckMenuItem, atspiRoleRadioMenuItem:
		return "menuitem", false
	case atspiRoleRadioButton:
		return "radio", false
	case atspiRoleSlider:
		return "slider", false
	case atspiRoleSpinButton:
		return "spinner", false
	case atspiRolePageTab:
		return "tab", false
	case atspiRoleLabel, atspiRoleStatic, atspiRoleParagraph:
		return "label", false
	case atspiRoleToolBar:
		return "toolbar", false
	case atspiRoleTreeItem:
		return "treeitem", false
	case atspiRoleTableCell:
		return "dataitem", false
	case atspiRoleDocumentWeb, atspiRoleDocumentFrame, atspiRoleDocumentText:
		return "document", false
	case atspiRoleTableColumnHeader, atspiRoleTableRowHeader:
		return "headeritem", false
	case atspiRoleFrame, atspiRoleDialog, atspiRoleWindow:
		return "window", false
	default:
		return "control", false
	}
}

func atspiChildCount(ctx context.Context, conn *dbus.Conn, ref atspiRef) int {
	callCtx, cancel := atspiCallCtx(ctx)
	defer cancel()
	var v dbus.Variant
	if err := conn.Object(ref.Bus, ref.Path).CallWithContext(callCtx, "org.freedesktop.DBus.Properties.Get", 0, atspiIfaceAccessible, "ChildCount").Store(&v); err != nil {
		return 0
	}
	switch n := v.Value().(type) {
	case int32:
		return int(n)
	case uint32:
		return int(n)
	default:
		return 0
	}
}

func atspiChildAt(ctx context.Context, conn *dbus.Conn, ref atspiRef, idx int) (atspiRef, bool) {
	callCtx, cancel := atspiCallCtx(ctx)
	defer cancel()
	var child atspiRef
	if err := conn.Object(ref.Bus, ref.Path).CallWithContext(callCtx, atspiIfaceAccessible+".GetChildAtIndex", 0, int32(idx)).Store(&child); err != nil {
		return atspiRef{}, false
	}
	if child.Bus == "" || child.Path == "" || child.Path == "/org/a11y/atspi/null" {
		return atspiRef{}, false
	}
	return child, true
}

func atspiName(ctx context.Context, conn *dbus.Conn, ref atspiRef) string {
	callCtx, cancel := atspiCallCtx(ctx)
	defer cancel()
	var v dbus.Variant
	if err := conn.Object(ref.Bus, ref.Path).CallWithContext(callCtx, "org.freedesktop.DBus.Properties.Get", 0, atspiIfaceAccessible, "Name").Store(&v); err != nil {
		return ""
	}
	s, _ := v.Value().(string)
	return s
}

func atspiRole(ctx context.Context, conn *dbus.Conn, ref atspiRef) (uint32, string) {
	callCtx, cancel := atspiCallCtx(ctx)
	defer cancel()
	var roleID uint32
	_ = conn.Object(ref.Bus, ref.Path).CallWithContext(callCtx, atspiIfaceAccessible+".GetRole", 0).Store(&roleID)
	var roleName string
	if roleID == 0 || roleID == atspiRolePasswordText {
		callCtx2, cancel2 := atspiCallCtx(ctx)
		defer cancel2()
		_ = conn.Object(ref.Bus, ref.Path).CallWithContext(callCtx2, atspiIfaceAccessible+".GetRoleName", 0).Store(&roleName)
	}
	return roleID, roleName
}

func atspiStates(ctx context.Context, conn *dbus.Conn, ref atspiRef) []uint32 {
	callCtx, cancel := atspiCallCtx(ctx)
	defer cancel()
	var st []uint32
	if err := conn.Object(ref.Bus, ref.Path).CallWithContext(callCtx, atspiIfaceAccessible+".GetState", 0).Store(&st); err != nil {
		return nil
	}
	return st
}

func atspiExtents(ctx context.Context, conn *dbus.Conn, ref atspiRef) image.Rectangle {
	callCtx, cancel := atspiCallCtx(ctx)
	defer cancel()
	var r atspiRect
	if err := conn.Object(ref.Bus, ref.Path).CallWithContext(callCtx, atspiIfaceComponent+".GetExtents", 0, atspiCoordScreen).Store(&r); err != nil {
		return image.Rectangle{}
	}
	if r.W <= 0 || r.H <= 0 {
		return image.Rectangle{}
	}
	return image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H))
}

func atspiTextSample(ctx context.Context, conn *dbus.Conn, ref atspiRef) string {
	callCtx, cancel := atspiCallCtx(ctx)
	defer cancel()
	var text string
	if err := conn.Object(ref.Bus, ref.Path).CallWithContext(callCtx, atspiIfaceText+".GetText", 0, int32(0), int32(128)).Store(&text); err != nil {
		return ""
	}
	return text
}

func atspiBusPID(ctx context.Context, conn *dbus.Conn, busName string) int {
	callCtx, cancel := atspiCallCtx(ctx)
	defer cancel()
	var pid uint32
	if err := conn.BusObject().CallWithContext(callCtx, "org.freedesktop.DBus.GetConnectionUnixProcessID", 0, busName).Store(&pid); err != nil {
		return 0
	}
	return int(pid)
}

func (c *linuxA11yClient) findTargetWindow(ctx context.Context, conn *dbus.Conn, target WindowInfo) (atspiRef, bool) {
	root := atspiRef{Bus: atspiRegistryDest, Path: atspiRootPath}
	appCount := min(atspiChildCount(ctx, conn, root), maxA11yChildrenPerNode)
	targetTitle := strings.TrimSpace(target.Title)
	targetApp := strings.TrimSpace(target.AppName)

	var fallbackPIDMatch atspiRef
	var fallbackTitleMatch atspiRef
	var fallbackActive atspiRef
	var fallbackEmptyActive atspiRef

	for i := range appCount {
		if ctxError(ctx) != nil {
			break
		}
		appRef, ok := atspiChildAt(ctx, conn, root, i)
		if !ok {
			continue
		}
		winCount := min(atspiChildCount(ctx, conn, appRef), 32)
		if winCount <= 0 {
			continue
		}
		appPID := 0
		if target.PID > 0 {
			appPID = atspiBusPID(ctx, conn, appRef.Bus)
		}
		appName := ""
		if targetApp != "" {
			appName = strings.TrimSpace(atspiName(ctx, conn, appRef))
		}
		pidMatches := target.PID > 0 && appPID == target.PID
		appMatches := targetApp != "" && strings.EqualFold(appName, targetApp)

		for j := range winCount {
			if ctxError(ctx) != nil {
				break
			}
			winRef, ok := atspiChildAt(ctx, conn, appRef, j)
			if !ok {
				continue
			}
			states := atspiStates(ctx, conn, winRef)
			if atspiHasState(states, atspiStateDefunct) {
				continue
			}
			active := atspiHasState(states, atspiStateActive)
			winName := strings.TrimSpace(atspiName(ctx, conn, winRef))
			titleMatches := targetTitle != "" && strings.EqualFold(winName, targetTitle)

			if pidMatches && (active || titleMatches) {
				return winRef, true
			}
			if pidMatches && fallbackPIDMatch.Bus == "" {
				fallbackPIDMatch = winRef
			}
			if titleMatches {
				if active || appMatches {
					return winRef, true
				}
				if fallbackTitleMatch.Bus == "" {
					fallbackTitleMatch = winRef
				}
			}
			if active {
				if winName != "" || atspiChildCount(ctx, conn, winRef) > 0 {
					if fallbackActive.Bus == "" {
						fallbackActive = winRef
					}
				} else if fallbackEmptyActive.Bus == "" {
					fallbackEmptyActive = winRef
				}
			}
		}
	}
	if fallbackPIDMatch.Bus != "" {
		return fallbackPIDMatch, true
	}
	if fallbackTitleMatch.Bus != "" {
		return fallbackTitleMatch, true
	}
	if fallbackActive.Bus != "" {
		return fallbackActive, true
	}
	if fallbackEmptyActive.Bus != "" {
		return fallbackEmptyActive, true
	}
	return atspiRef{}, false
}

func (c *linuxA11yClient) WalkWindowA11y(ctx context.Context, win WindowInfo) ([]A11yNode, error) {
	conn, err := c.ensureConn(ctx)
	if err != nil {
		return nil, err
	}
	winRef, found := c.findTargetWindow(ctx, conn, win)
	if !found {
		return nil, nil
	}

	nodes := make([]A11yNode, 0, 64)
	var walk func(ref atspiRef, depth int)
	walk = func(ref atspiRef, depth int) {
		if len(nodes) >= maxA11yWalkNodes || depth > maxA11yWalkDepth || ctxError(ctx) != nil {
			return
		}
		states := atspiStates(ctx, conn, ref)
		if atspiHasState(states, atspiStateDefunct) {
			return
		}
		roleID, roleName := atspiRole(ctx, conn, ref)
		canonical, isPassword := mapAtspiRole(roleID, roleName)
		rect := atspiExtents(ctx, conn, ref)
		showing := atspiHasState(states, atspiStateShowing)
		visible := atspiHasState(states, atspiStateVisible)
		offscreen := !showing && !visible
		enabled := atspiHasState(states, atspiStateEnabled) || atspiHasState(states, atspiStateSensitive)
		if len(states) == 0 {
			enabled = true
		}

		var name, value string
		if !isPassword {
			name = atspiName(ctx, conn, ref)
			if canonical == "text_field" || canonical == "label" || canonical == "combobox" || canonical == "document" {
				value = atspiTextSample(ctx, conn, ref)
			}
		}

		nodes = append(nodes, A11yNode{
			Depth:     depth,
			Role:      canonical,
			Name:      name,
			Value:     value,
			Rect:      rect,
			Offscreen: offscreen,
			Password:  isPassword,
			Enabled:   enabled,
		})
		if isPassword || depth >= maxA11yWalkDepth {
			return
		}

		childCount := min(atspiChildCount(ctx, conn, ref), maxA11yChildrenPerNode)
		for i := range childCount {
			if len(nodes) >= maxA11yWalkNodes || ctxError(ctx) != nil {
				break
			}
			child, ok := atspiChildAt(ctx, conn, ref, i)
			if !ok {
				continue
			}
			walk(child, depth+1)
		}
	}

	walk(winRef, 0)
	return nodes, nil
}

func (c *linuxA11yClient) IsPasswordAt(ctx context.Context, px, py int) (bool, error) {
	conn, err := c.ensureConn(ctx)
	if err != nil {
		return false, err
	}
	winRef, found := c.findTargetWindow(ctx, conn, WindowInfo{})
	if !found {
		return false, nil
	}
	cur := winRef
	for range maxA11yWalkDepth {
		if ctxError(ctx) != nil {
			return false, ctxError(ctx)
		}
		roleID, roleName := atspiRole(ctx, conn, cur)
		if _, isPassword := mapAtspiRole(roleID, roleName); isPassword {
			return true, nil
		}
		var next atspiRef
		callCtx, cancel := atspiCallCtx(ctx)
		err := conn.Object(cur.Bus, cur.Path).CallWithContext(
			callCtx,
			atspiIfaceComponent+".GetAccessibleAtPoint",
			0,
			int32(px),
			int32(py),
			atspiCoordScreen,
		).Store(&next)
		cancel()
		if err != nil {
			break
		}
		if next.Bus == "" || next.Path == "" || next.Path == "/org/a11y/atspi/null" || (next.Bus == cur.Bus && next.Path == cur.Path) {
			break
		}
		cur = next
	}
	return false, nil
}
