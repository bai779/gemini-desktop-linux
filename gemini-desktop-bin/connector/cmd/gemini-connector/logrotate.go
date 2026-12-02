package main

import (
	"os"
	"path/filepath"
	"sync"
)

const defaultMaxLogBytes int64 = 10 * 1024 * 1024 // 10 MiB

// rotatingFileWriter is a thread-safe io.WriteCloser that rotates path -> path.1
// when the active log file exceeds maxBytes and reopens path with mode 0600.
type rotatingFileWriter struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	file     *os.File
	size     int64
	closed   bool
}

func newRotatingFileWriter(path string, maxBytes int64) (*rotatingFileWriter, error) {
	if maxBytes <= 0 {
		maxBytes = defaultMaxLogBytes
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	w := &rotatingFileWriter{
		path:     path,
		maxBytes: maxBytes,
	}
	if err := w.openLocked(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *rotatingFileWriter) openLocked() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	var size int64
	if info, serr := f.Stat(); serr == nil {
		size = info.Size()
	}
	w.file = f
	w.size = size
	return nil
}

func (w *rotatingFileWriter) rotateLocked() error {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	backupPath := w.path + ".1"
	if err := os.Rename(w.path, backupPath); err != nil && !os.IsNotExist(err) {
		_ = os.Remove(backupPath)
		if rerr := os.Rename(w.path, backupPath); rerr != nil && !os.IsNotExist(rerr) {
			// Best-effort fallback: truncate active file if rename failed.
			f, oerr := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if oerr != nil {
				return err
			}
			w.file = f
			w.size = 0
			return nil
		}
	}
	w.size = 0
	return w.openLocked()
}

// Write writes p to the log file, rotating before or after write if maxBytes is exceeded.
func (w *rotatingFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return 0, os.ErrClosed
	}
	if w.file == nil {
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	if w.size > 0 && w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	if err == nil && w.size > w.maxBytes {
		_ = w.rotateLocked()
	}
	return n, err
}

// Close closes the underlying log file.
func (w *rotatingFileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return nil
	}
	w.closed = true
	if w.file != nil {
		err := w.file.Close()
		w.file = nil
		return err
	}
	return nil
}
