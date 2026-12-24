package cua

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/jpeg"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestWlShmToRGBAAndXKBKeymaps(t *testing.T) {
	// 2x2 XRGB8888 (little-endian B, G, R, X), yInvert=true
	raw := []byte{
		0x11, 0x22, 0x33, 0x00, 0x44, 0x55, 0x66, 0x00, // bottom row after invert
		0xaa, 0xbb, 0xcc, 0x00, 0xdd, 0xee, 0xff, 0x00, // top row after invert
	}
	img, err := wlShmToRGBA(raw, 2, 2, 8, wlShmFormatXRGB8888, true)
	if err != nil {
		t.Fatalf("wlShmToRGBA: %v", err)
	}
	c00 := img.RGBAAt(0, 0)
	if c00.R != 0xcc || c00.G != 0xbb || c00.B != 0xaa || c00.A != 255 {
		t.Fatalf("top-left pixel mismatch: %+v", c00)
	}
	c11 := img.RGBAAt(1, 1)
	if c11.R != 0x66 || c11.G != 0x55 || c11.B != 0x44 || c11.A != 255 {
		t.Fatalf("bottom-right pixel mismatch: %+v", c11)
	}

	km := buildUSXKBKeymap()
	if !strings.Contains(km, "<AD01> = 24;") || !strings.Contains(km, "modifier_map Control") {
		t.Fatalf("unexpected US XKB keymap")
	}
	ukm := buildSingleSymbolXKBKeymap("U4E2D")
	if !strings.Contains(ukm, "[ U4E2D ]") {
		t.Fatalf("unexpected single Unicode XKB keymap: %s", ukm)
	}
}

func TestWaylandWlrWireHandshakeAndScreencopy(t *testing.T) {
	rtDir := t.TempDir()
	sockName := "wl-test-0"
	sockPath := filepath.Join(rtDir, sockName)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	// Mock minimal wlroots compositor answering registry, bind, keymap, screencopy, pointer, keyboard.
	srvErr := make(chan error, 1)
	go func() {
		defer close(srvErr)
		conn, err := ln.AcceptUnix()
		if err != nil {
			srvErr <- err
			return
		}
		defer conn.Close()

		var (
			regID     uint32
			shmID     uint32
			scMgrID   uint32
			topMgrID  uint32
			vpMgrID   uint32
			vpID      uint32
			vkMgrID   uint32
			vkID      uint32
			outID     uint32
			frameID   uint32
			poolFD    = -1
			sawKeymap bool
			sawMotion bool
			sawKey    bool
		)
		defer func() {
			if poolFD >= 0 {
				_ = unix.Close(poolFD)
			}
		}()

		w := &wlWire{conn: conn}
		sendGlobal := func(name uint32, iface string, ver uint32) {
			var p []byte
			p = wlPutUint32(p, name)
			p = wlPutString(p, iface)
			p = wlPutUint32(p, ver)
			_ = w.send(regID, 0, p)
		}
		sendDone := func(cbID uint32) {
			var p []byte
			p = wlPutUint32(p, 1)
			_ = w.send(cbID, 0, p)
		}

		for {
			msg, err := w.recvMsg()
			if err != nil {
				if !sawKeymap || !sawMotion || !sawKey {
					t.Errorf("missing expected wire events: keymap=%v motion=%v key=%v", sawKeymap, sawMotion, sawKey)
				}
				return
			}
			for _, fd := range msg.fds {
				if msg.objID == vkID && msg.opcode == 0 {
					sawKeymap = true
					_ = unix.Close(fd)
				} else if msg.objID == shmID && msg.opcode == 0 {
					if poolFD >= 0 {
						_ = unix.Close(poolFD)
					}
					poolFD = fd
				} else {
					_ = unix.Close(fd)
				}
			}

			switch {
			case msg.objID == 1 && msg.opcode == 1: // get_registry
				regID = binary.LittleEndian.Uint32(msg.body[0:4])
				sendGlobal(1, "wl_seat", 7)
				sendGlobal(2, "wl_shm", 1)
				sendGlobal(3, "wl_output", 3)
				sendGlobal(4, "zwlr_screencopy_manager_v1", 3)
				sendGlobal(5, "zwlr_virtual_pointer_manager_v1", 2)
				sendGlobal(6, "zwp_virtual_keyboard_manager_v1", 1)
				sendGlobal(7, "zwlr_foreign_toplevel_manager_v1", 3)
			case msg.objID == 1 && msg.opcode == 0: // sync
				cbID := binary.LittleEndian.Uint32(msg.body[0:4])
				sendDone(cbID)
			case msg.objID == regID && msg.opcode == 0: // bind
				gname := binary.LittleEndian.Uint32(msg.body[0:4])
				_, off, _ := wlReadString(msg.body, 4)
				newID := binary.LittleEndian.Uint32(msg.body[off+4 : off+8])
				switch gname {
				case 2:
					shmID = newID
				case 3:
					outID = newID
					var m []byte
					m = wlPutUint32(m, 1) // current
					m = wlPutInt32(m, 16)
					m = wlPutInt32(m, 16)
					m = wlPutInt32(m, 60000)
					_ = w.send(outID, 1, m)
				case 4:
					scMgrID = newID
				case 5:
					vpMgrID = newID
				case 6:
					vkMgrID = newID
				case 7:
					topMgrID = newID
					var tp []byte
					tp = wlPutUint32(tp, 999)
					_ = w.send(topMgrID, 0, tp)
					_ = w.send(999, 0, wlPutString(nil, "Mock App Window"))
					_ = w.send(999, 1, wlPutString(nil, "mock-app"))
					var st []byte
					st = wlPutUint32(st, 4)
					st = wlPutUint32(st, wlrToplevelStateActive)
					_ = w.send(999, 4, st)
				}
			case msg.objID == vpMgrID && msg.opcode == 0:
				vpID = binary.LittleEndian.Uint32(msg.body[4:8])
			case msg.objID == vkMgrID && msg.opcode == 0:
				vkID = binary.LittleEndian.Uint32(msg.body[4:8])
			case msg.objID == vpID && msg.opcode == 1:
				sawMotion = true
			case msg.objID == vkID && msg.opcode == 1:
				sawKey = true
			case msg.objID == scMgrID && msg.opcode == 0:
				frameID = binary.LittleEndian.Uint32(msg.body[0:4])
				var bp []byte
				bp = wlPutUint32(bp, wlShmFormatXRGB8888)
				bp = wlPutUint32(bp, 16)
				bp = wlPutUint32(bp, 16)
				bp = wlPutUint32(bp, 64)
				_ = w.send(frameID, 0, bp) // buffer
				_ = w.send(frameID, 6, nil) // buffer_done
			case msg.objID == frameID && msg.opcode == 0: // copy
				if poolFD >= 0 {
					pixels := make([]byte, 16*64)
					for i := 0; i < len(pixels); i += 4 {
						pixels[i] = 0x10   // B
						pixels[i+1] = 0x80 // G
						pixels[i+2] = 0xf0 // R
					}
					_, _ = unix.Pwrite(poolFD, pixels, 0)
				}
				var rp []byte
				rp = wlPutUint32(rp, 0)
				rp = wlPutUint32(rp, 0)
				rp = wlPutUint32(rp, 0)
				_ = w.send(frameID, 2, rp) // ready
			}
		}
	}()

	t.Setenv("XDG_RUNTIME_DIR", rtDir)
	t.Setenv("WAYLAND_DISPLAY", sockName)
	b, err := NewWaylandWlrBackend(BackendConfig{})
	if err != nil {
		t.Fatalf("NewWaylandWlrBackend: %v", err)
	}
	defer b.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	shot, err := b.Capture(ctx)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if shot.Image.Bounds().Dx() != 16 || shot.Image.Bounds().Dy() != 16 {
		t.Fatalf("unexpected shot size: %v", shot.Image.Bounds())
	}
	c := shot.Image.RGBAAt(0, 0)
	if c.R != 0xf0 || c.G != 0x80 || c.B != 0x10 {
		t.Fatalf("pixel mismatch: %+v", c)
	}
	if shot.ActiveApp != "mock-app" || shot.ActiveTitle != "Mock App Window" {
		t.Fatalf("unexpected active window: app=%q title=%q", shot.ActiveApp, shot.ActiveTitle)
	}
	enc, err := EncodeScreenCapture(shot.Image, 1024)
	if err != nil {
		t.Fatalf("EncodeScreenCapture: %v", err)
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(enc.JPEG)); err != nil {
		t.Fatalf("invalid JPEG: %v", err)
	}
	if err := b.Move(ctx, 500, 500); err != nil {
		t.Fatalf("Move: %v", err)
	}
	spec, _, _ := LookupKey("a")
	if err := b.KeyEvent(ctx, spec, true, true); err != nil {
		t.Fatalf("KeyEvent: %v", err)
	}
}
