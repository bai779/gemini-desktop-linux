package tools

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	defaultMaxBackupBytes = 50 << 20        // 50 MiB
	minFreeDiskBytes      = 1 << 30         // 1 GiB
	defaultBackupTimeout  = 10 * time.Second
)

// BackupOutcomes matching 1.24.6.
const (
	BackupSaved        = "saved"
	BackupAlreadySaved = "already_saved"
	BackupSkipped      = "skipped"
	BackupFailed       = "failed"
	BackupTooLarge     = "too_large"
	BackupNoSpace      = "no_space"
	BackupTooSlow      = "too_slow"
)

// BackupError represents a failed pre-edit backup.
type BackupError struct {
	Reason  string
	Outcome string
	Cause   error
}

func (e *BackupError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Reason, e.Cause)
	}
	return e.Reason
}

func (e *BackupError) Unwrap() error { return e.Cause }

// BackupManager saves original copies of files before editing.
type BackupManager struct {
	Folders      *FolderStore
	OnOutcome    func(tool, outcome string, size int64)
	MaxBytes     int64
	MinFreeBytes uint64
	Timeout      time.Duration
	Logger       *log.Logger
	// StatfsFn can be overridden in tests.
	StatfsFn func(path string) (uint64, error)
}

func (b *BackupManager) emit(tool, outcome string, size int64) {
	if b != nil && b.OnOutcome != nil {
		b.OnOutcome(tool, outcome, size)
	}
}

func (b *BackupManager) logger() *log.Logger {
	if b != nil && b.Logger != nil {
		return b.Logger
	}
	return log.Default()
}

// SaveOriginal backs up targetPath once per chat before any edit tool mutates it.
func (b *BackupManager) SaveOriginal(toolName, acct, chat, targetPath string, ignoreFailure bool) error {
	if b == nil || b.Folders == nil {
		return nil
	}
	info, err := os.Stat(targetPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return b.handleFailure(toolName, 0, BackupFailed, ignoreFailure, fmt.Errorf("stat %s: %w", targetPath, err), err)
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	size := info.Size()

	taskDir, err := b.Folders.ChatTaskDir(acct, chat)
	if err != nil {
		return b.handleFailure(toolName, size, BackupFailed, ignoreFailure, err, err)
	}
	backupsDir := filepath.Join(taskDir, "backups")
	if err := os.MkdirAll(backupsDir, 0o700); err != nil {
		return b.handleFailure(toolName, size, BackupFailed, ignoreFailure, err, err)
	}

	sum := sha256.Sum256([]byte(targetPath))
	backupPath := filepath.Join(backupsDir, hex.EncodeToString(sum[:16])+".orig")
	if _, err := os.Stat(backupPath); err == nil {
		b.emit(toolName, BackupAlreadySaved, size)
		return nil
	}

	maxBytes := b.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxBackupBytes
	}
	if size > maxBytes {
		err := fmt.Errorf("%s is too large to back up (%d bytes > %d bytes)", filepath.Base(targetPath), size, maxBytes)
		return b.handleFailure(toolName, size, BackupTooLarge, ignoreFailure, err, nil)
	}

	minFree := b.MinFreeBytes
	if minFree == 0 {
		minFree = minFreeDiskBytes
	}
	statfsFn := b.StatfsFn
	if statfsFn == nil {
		statfsFn = availableDiskBytes
	}
	if free, statErr := statfsFn(backupsDir); statErr == nil {
		if free < minFree+uint64(size) {
			err := fmt.Errorf("backing up %s would leave less than %d GB of free disk space", filepath.Base(targetPath), minFree/(1<<30))
			return b.handleFailure(toolName, size, BackupNoSpace, ignoreFailure, err, nil)
		}
	}

	timeout := b.Timeout
	if timeout <= 0 {
		timeout = defaultBackupTimeout
	}
	if err := copyFileWithTimeout(targetPath, backupPath, timeout); err != nil {
		outcome := BackupFailed
		if errors.Is(err, errBackupTimeout) {
			outcome = BackupTooSlow
		}
		return b.handleFailure(toolName, size, outcome, ignoreFailure, fmt.Errorf("could not copy %s: %w", targetPath, err), err)
	}

	b.emit(toolName, BackupSaved, size)
	return nil
}

func (b *BackupManager) handleFailure(toolName string, size int64, outcome string, ignoreFailure bool, msgErr, cause error) error {
	if ignoreFailure {
		if outcome == BackupTooLarge {
			b.logger().Printf("[connector] Backup: continuing without the backup of a large file, as the user confirmed.")
		} else {
			b.logger().Printf("[connector] Backup: continuing without a backup, as the user confirmed: %v", msgErr)
		}
		b.emit(toolName, BackupSkipped, size)
		return nil
	}
	b.emit(toolName, outcome, size)
	return &BackupError{Reason: msgErr.Error(), Outcome: outcome, Cause: cause}
}

var errBackupTimeout = errors.New("backup copy timed out")

func copyFileWithTimeout(srcPath, dstPath string, timeout time.Duration) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	tmpPath := dstPath + ".tmp"
	dst, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		_ = dst.Close()
		_ = os.Remove(tmpPath)
	}()

	deadline := time.Now().Add(timeout)
	buf := make([]byte, 64*1024)
	for {
		if time.Now().After(deadline) {
			return fmt.Errorf("%s %w", filepath.Base(srcPath), errBackupTimeout)
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if err := dst.Sync(); err != nil {
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, dstPath)
}

func availableDiskBytes(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}
