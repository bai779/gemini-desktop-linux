//go:build x11live

package cua

import (
	"bytes"
	"context"
	"image/jpeg"
	"os"
	"testing"
	"time"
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
}
