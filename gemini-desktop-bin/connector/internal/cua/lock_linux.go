package cua

import (
	"context"
	"os"
	"time"

	"github.com/godbus/dbus/v5"
)

// checkDBusScreenLocked queries standard freedesktop/GNOME/logind D-Bus lock state.
// Fails open when no lock service is present (e.g., headless Xvfb or minimal WM).
func checkDBusScreenLocked(ctx context.Context) (bool, error) {
	cctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()

	// Session bus screensaver checks.
	if sessConn, err := dbus.SessionBus(); err == nil {
		targets := []struct {
			dest   string
			path   dbus.ObjectPath
			method string
		}{
			{"org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver", "org.freedesktop.ScreenSaver.GetActive"},
			{"org.freedesktop.ScreenSaver", "/ScreenSaver", "org.freedesktop.ScreenSaver.GetActive"},
			{"org.gnome.ScreenSaver", "/org/gnome/ScreenSaver", "org.gnome.ScreenSaver.GetActive"},
		}
		for _, tgt := range targets {
			var active bool
			call := sessConn.Object(tgt.dest, tgt.path).CallWithContext(cctx, tgt.method, 0)
			if call.Err == nil && call.Store(&active) == nil && active {
				return true, nil
			}
		}
	}

	// System bus logind LockedHint check for the current session.
	if sysConn, err := dbus.SystemBus(); err == nil {
		var paths []dbus.ObjectPath
		if sid := os.Getenv("XDG_SESSION_ID"); sid != "" {
			var p dbus.ObjectPath
			call := sysConn.Object("org.freedesktop.login1", "/org/freedesktop/login1").
				CallWithContext(cctx, "org.freedesktop.login1.Manager.GetSession", 0, sid)
			if call.Err == nil && call.Store(&p) == nil && p != "" {
				paths = append(paths, p)
			}
		}
		if len(paths) == 0 {
			var p dbus.ObjectPath
			call := sysConn.Object("org.freedesktop.login1", "/org/freedesktop/login1").
				CallWithContext(cctx, "org.freedesktop.login1.Manager.GetSession", 0, "auto")
			if call.Err == nil && call.Store(&p) == nil && p != "" {
				paths = append(paths, p)
			}
		}
		for _, p := range paths {
			v, err := sysConn.Object("org.freedesktop.login1", p).GetProperty("org.freedesktop.login1.Session.LockedHint")
			if err == nil {
				if locked, ok := v.Value().(bool); ok && locked {
					return true, nil
				}
			}
		}
	}

	return false, nil
}
