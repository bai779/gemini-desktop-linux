package cua

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

func isWaylandSession() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("XDG_SESSION_TYPE")), "wayland") {
		return true
	}
	return strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != ""
}

func hasX11Display(cfg BackendConfig) bool {
	if strings.TrimSpace(cfg.Display) != "" {
		return true
	}
	return strings.TrimSpace(os.Getenv("DISPLAY")) != ""
}

// ProbeBackendAvailability reports whether at least one Linux CUA backend is usable
// in the current desktop session (respecting GEMINI_CUA_BACKEND override).
func ProbeBackendAvailability(cfg BackendConfig) (bool, string) {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("GEMINI_CUA_BACKEND")))
	switch mode {
	case "x11":
		if hasX11Display(cfg) {
			return true, "x11"
		}
		return false, ""
	case "portal":
		if ProbeWaylandPortal(context.Background()) {
			return true, "wayland-portal"
		}
		return false, ""
	case "wlr":
		if ProbeWaylandWlr() {
			return true, "wayland-wlr"
		}
		return false, ""
	case "cli":
		if ProbeWaylandCLI() {
			return true, "wayland-cli"
		}
		return false, ""
	case "wayland":
		if ProbeWaylandPortal(context.Background()) {
			return true, "wayland-portal"
		}
		if ProbeWaylandWlr() {
			return true, "wayland-wlr"
		}
		if ProbeWaylandCLI() {
			return true, "wayland-cli"
		}
		return false, ""
	case "none", "off", "disabled":
		return false, ""
	}

	if isWaylandSession() {
		if ProbeWaylandPortal(context.Background()) {
			return true, "wayland-portal"
		}
		if ProbeWaylandWlr() {
			return true, "wayland-wlr"
		}
		if ProbeWaylandCLI() {
			return true, "wayland-cli"
		}
		// Fallback to XWayland if DISPLAY is present and reachable? Only prefer native Wayland first.
		if hasX11Display(cfg) {
			return true, "x11"
		}
		return false, ""
	}
	if hasX11Display(cfg) {
		return true, "x11"
	}
	return false, ""
}

// NewLinuxBackend constructs the best available Linux CUA Backend for the current session.
func NewLinuxBackend(cfg BackendConfig) (Backend, error) {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("GEMINI_CUA_BACKEND")))
	switch mode {
	case "x11":
		return NewX11Backend(cfg)
	case "portal":
		return NewWaylandPortalBackend(cfg)
	case "wlr":
		return NewWaylandWlrBackend(cfg)
	case "cli":
		return NewWaylandCLIBackend(cfg)
	case "wayland":
		return newWaylandAutoBackend(cfg)
	case "none", "off", "disabled":
		return nil, errors.New("cua disabled by GEMINI_CUA_BACKEND")
	}

	if isWaylandSession() {
		if b, err := newWaylandAutoBackend(cfg); err == nil {
			return b, nil
		}
		if hasX11Display(cfg) {
			return NewX11Backend(cfg)
		}
		return nil, errors.New("no Wayland or X11 CUA backend available")
	}
	if hasX11Display(cfg) {
		return NewX11Backend(cfg)
	}
	return nil, errors.New("no display server detected (DISPLAY and WAYLAND_DISPLAY unset)")
}

func newWaylandAutoBackend(cfg BackendConfig) (Backend, error) {
	var errs []string
	if ProbeWaylandPortal(context.Background()) {
		if b, err := NewWaylandPortalBackend(cfg); err == nil {
			return b, nil
		} else {
			errs = append(errs, "portal: "+err.Error())
		}
	}
	if waylandSocketPath() != "" {
		if b, err := NewWaylandWlrBackend(cfg); err == nil {
			return b, nil
		} else {
			errs = append(errs, "wlr: "+err.Error())
		}
	}
	if ProbeWaylandCLI() {
		if b, err := NewWaylandCLIBackend(cfg); err == nil {
			return b, nil
		} else {
			errs = append(errs, "cli: "+err.Error())
		}
	}
	if len(errs) == 0 {
		return nil, errors.New("no Wayland CUA backend available (install xdg-desktop-portal backend, wlroots compositor, or grim+ydotool/dotool/wtype)")
	}
	return nil, fmt.Errorf("wayland backends failed: %s", strings.Join(errs, "; "))
}
