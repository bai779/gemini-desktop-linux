package ipc

import (
	"context"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
)

// WatchParent polls parentPID and invokes onExit once the parent process exits.
// If parentPID <= 1, WatchParent returns immediately.
func WatchParent(ctx context.Context, parentPID int, interval time.Duration, onExit func()) {
	if parentPID <= 1 || onExit == nil {
		return
	}
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}

	initialPPID := os.Getppid()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !isProcessAlive(parentPID, initialPPID) {
				onExit()
				return
			}
		}
	}
}

func isProcessAlive(pid, initialPPID int) bool {
	// If we started as a direct child of parentPID and got reparented, parent died.
	if initialPPID == pid && os.Getppid() != pid {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		if err == syscall.ESRCH {
			return false
		}
	}
	// On Linux, treat zombie ('Z') or dead ('X') parent as exited.
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		if os.IsNotExist(err) {
			return false
		}
		return true
	}
	// Format: "<pid> (<comm>) <state> ..." - comm can contain spaces/parens, find last ')'.
	s := string(data)
	idx := strings.LastIndexByte(s, ')')
	if idx == -1 || idx+2 >= len(s) {
		return true
	}
	state := s[idx+2]
	return state != 'Z' && state != 'X'
}
