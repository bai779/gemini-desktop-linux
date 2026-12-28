//go:build x11live

package cua

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/jpeg"
	"os"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"
)

func TestX11BackendLive(t *testing.T) {
	disp := os.Getenv("GEMINI_X11_TEST_DISPLAY")
	if disp == "" {
		t.Skip("GEMINI_X11_TEST_DISPLAY not set")
	}
	b, err := NewX11Backend(BackendConfig{Display: disp})
	if err != nil {
		t.Fatalf("NewX11Backend(%s): %v", disp, err)
	}
	defer b.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	bounds, err := b.ScreenBounds(ctx)
	if err != nil || bounds.Dx() != 1280 || bounds.Dy() != 720 {
		t.Fatalf("ScreenBounds = %v err=%v, want 1280x720", bounds, err)
	}
	shot, err := b.Capture(ctx)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if shot.Bounds.Dx() != 1280 || shot.Bounds.Dy() != 720 {
		t.Fatalf("unexpected Xvfb bounds: %v", shot.Bounds)
	}
	enc, err := EncodeScreenCapture(shot.Image, DefaultMaxScreenshotWidth)
	if err != nil {
		t.Fatalf("EncodeScreenCapture: %v", err)
	}
	if enc.Width != 1024 || enc.Height != 576 {
		t.Fatalf("expected 1024x576, got %dx%d", enc.Width, enc.Height)
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(enc.JPEG)); err != nil {
		t.Fatalf("invalid JPEG: %v", err)
	}

	if err := b.Move(ctx, 500, 500); err != nil {
		t.Fatalf("Move: %v", err)
	}
	if err := b.Click(ctx, 500, 500, ButtonLeft, 2); err != nil {
		t.Fatalf("Click: %v", err)
	}
	if err := b.MouseButton(ctx, 400, 400, ButtonLeft, true); err != nil {
		t.Fatalf("MouseButton down: %v", err)
	}
	if err := b.MouseButton(ctx, 400, 400, ButtonLeft, false); err != nil {
		t.Fatalf("MouseButton up: %v", err)
	}
	area, err := b.CaptureArea(ctx, shot.Bounds.Inset(100))
	if err != nil {
		t.Fatalf("CaptureArea: %v", err)
	}
	if area.Bounds().Dx() != 1080 || area.Bounds().Dy() != 520 {
		t.Fatalf("unexpected CaptureArea size: %v", area.Bounds())
	}
	if err := b.Drag(ctx, 200, 200, 600, 400); err != nil {
		t.Fatalf("Drag: %v", err)
	}
	if err := b.Scroll(ctx, 500, 500, ScrollDown, 3); err != nil {
		t.Fatalf("Scroll: %v", err)
	}
	if err := b.TypeText(ctx, "Hello 世界!"); err != nil {
		t.Fatalf("TypeText: %v", err)
	}
	spec, _, _ := LookupKey("return")
	if err := b.KeyEvent(ctx, spec, true, true); err != nil {
		t.Fatalf("KeyEvent: %v", err)
	}
	hk, _, _ := ParseKeyList([]string{"ctrl", "a"})
	if err := b.Hotkey(ctx, hk); err != nil {
		t.Fatalf("Hotkey: %v", err)
	}
	// Bare Xvfb has no windows; both calls should return ErrWindowInfoUnavailable cleanly.
	_, _ = b.WindowAt(ctx, 10, 10)
	_, _ = b.ActiveWindow(ctx)
	if _, err := b.UserIdle(ctx); err != nil {
		t.Logf("UserIdle returned %v (ok on bare Xvfb)", err)
	}

	t.Run("ListAndActivateWindow", func(t *testing.T) {
		createTestWin := func(title, inst, class string, pid uint32, x, y int16) xproto.Window {
			t.Helper()
			wid, err := xproto.NewWindowId(b.conn)
			if err != nil {
				t.Fatalf("NewWindowId: %v", err)
			}
			err = xproto.CreateWindowChecked(
				b.conn,
				b.screen.RootDepth,
				wid,
				b.root,
				x, y, 300, 200, 0,
				xproto.WindowClassInputOutput,
				b.screen.RootVisual,
				xproto.CwEventMask,
				[]uint32{xproto.EventMaskExposure},
			).Check()
			if err != nil {
				t.Fatalf("CreateWindowChecked(%s): %v", title, err)
			}
			b.mu.Lock()
			utf8Atom, _ := b.atomLocked("UTF8_STRING")
			netNameAtom, _ := b.atomLocked("_NET_WM_NAME")
			netPIDAtom, _ := b.atomLocked("_NET_WM_PID")
			b.mu.Unlock()
			_ = xproto.ChangePropertyChecked(b.conn, xproto.PropModeReplace, wid, xproto.AtomWmName, xproto.AtomString, 8, uint32(len(title)), []byte(title)).Check()
			if utf8Atom != 0 && netNameAtom != 0 {
				_ = xproto.ChangePropertyChecked(b.conn, xproto.PropModeReplace, wid, netNameAtom, utf8Atom, 8, uint32(len(title)), []byte(title)).Check()
			}
			wmClass := append([]byte(inst), 0)
			wmClass = append(wmClass, []byte(class)...)
			wmClass = append(wmClass, 0)
			_ = xproto.ChangePropertyChecked(b.conn, xproto.PropModeReplace, wid, xproto.AtomWmClass, xproto.AtomString, 8, uint32(len(wmClass)), wmClass).Check()
			if netPIDAtom != 0 {
				var pidBuf [4]byte
				binary.LittleEndian.PutUint32(pidBuf[:], pid)
				_ = xproto.ChangePropertyChecked(b.conn, xproto.PropModeReplace, wid, netPIDAtom, xproto.AtomCardinal, 32, 1, pidBuf[:]).Check()
			}
			if err := xproto.MapWindowChecked(b.conn, wid).Check(); err != nil {
				t.Fatalf("MapWindowChecked(%s): %v", title, err)
			}
			return wid
		}

		winThunar := createTestWin("next - Thunar", "thunar", "Thunar", 99991, 20, 20)
		winOther := createTestWin("Other Window", "other", "Other", 99992, 400, 20)
		defer func() {
			_ = xproto.DestroyWindow(b.conn, winThunar)
			_ = xproto.DestroyWindow(b.conn, winOther)
		}()
		_, _ = xproto.GetInputFocus(b.conn).Reply()

		wins, err := b.ListWindows(ctx)
		if err != nil {
			t.Fatalf("ListWindows: %v", err)
		}
		target, found := findBestMatchingWindow("next - Thunar", nil, wins, b.SelfPIDs())
		if !found || target.ID != uint64(winThunar) {
			t.Fatalf("expected to find winThunar=%d in %+v, got found=%v target=%+v", winThunar, wins, found, target)
		}

		if err := b.ActivateWindow(ctx, WindowInfo{ID: uint64(winOther), Title: "Other Window"}); err != nil {
			t.Fatalf("ActivateWindow(winOther): %v", err)
		}
		if err := b.ActivateWindow(ctx, target); err != nil {
			t.Fatalf("ActivateWindow(winThunar): %v", err)
		}
		active, err := b.ActiveWindow(ctx)
		if err != nil {
			t.Fatalf("ActiveWindow: %v", err)
		}
		if active.ID != uint64(winThunar) || active.Title != "next - Thunar" {
			t.Fatalf("expected active winThunar (%d, next - Thunar), got %+v", winThunar, active)
		}

		// Verify _NET_FRAME_EXTENTS titlebar hit-testing in WindowAt.
		winFrame := createTestWin("Framed App", "framed", "Framed", 99993, 600, 50)
		defer func() { _ = xproto.DestroyWindow(b.conn, winFrame) }()
		b.mu.Lock()
		stackAtom, _ := b.atomLocked("_NET_CLIENT_LIST_STACKING")
		extAtom, _ := b.atomLocked("_NET_FRAME_EXTENTS")
		b.mu.Unlock()
		if stackAtom != 0 && extAtom != 0 {
			var extBuf [16]byte
			binary.LittleEndian.PutUint32(extBuf[0:4], 0)  // left
			binary.LittleEndian.PutUint32(extBuf[4:8], 0)  // right
			binary.LittleEndian.PutUint32(extBuf[8:12], 30) // top titlebar
			binary.LittleEndian.PutUint32(extBuf[12:16], 0) // bottom
			_ = xproto.ChangePropertyChecked(b.conn, xproto.PropModeReplace, winFrame, extAtom, xproto.AtomCardinal, 32, 4, extBuf[:]).Check()
			var stackBuf [4]byte
			binary.LittleEndian.PutUint32(stackBuf[:], uint32(winFrame))
			_ = xproto.ChangePropertyChecked(b.conn, xproto.PropModeReplace, b.root, stackAtom, xproto.AtomWindow, 32, 1, stackBuf[:]).Check()
			_, _ = xproto.GetInputFocus(b.conn).Reply()
			hit, herr := b.WindowAt(ctx, 650, 30)
			if herr != nil || hit.ID != uint64(winFrame) {
				t.Fatalf("WindowAt(650, 30) titlebar hit = %+v err=%v, want winFrame=%d", hit, herr, winFrame)
			}
		}
	})
}
