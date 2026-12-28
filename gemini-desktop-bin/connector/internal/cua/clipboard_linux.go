package cua

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf8"
)

func readLinuxClipboard(ctx context.Context) (string, error) {
	isWayland := strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != ""
	type tool struct {
		bin  string
		args []string
	}
	var candidates []tool
	if isWayland {
		candidates = append(candidates, tool{"wl-paste", []string{"--no-newline"}})
	}
	if strings.TrimSpace(os.Getenv("DISPLAY")) != "" {
		candidates = append(candidates,
			tool{"xclip", []string{"-o", "-selection", "clipboard"}},
			tool{"xsel", []string{"--clipboard", "--output"}},
		)
	}
	if !isWayland {
		candidates = append(candidates, tool{"wl-paste", []string{"--no-newline"}})
	}

	var lastErr error
	foundAny := false
	for _, cand := range candidates {
		path, err := exec.LookPath(cand.bin)
		if err != nil {
			continue
		}
		foundAny = true
		var stdout, stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, path, cand.args...)
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			// Empty clipboard exits non-zero in wl-paste/xclip; treat empty output with benign message as empty string.
			errMsg := strings.ToLower(stderr.String())
			if strings.Contains(errMsg, "nothing is copied") ||
				strings.Contains(errMsg, "no selection") ||
				strings.Contains(errMsg, "target string not available") ||
				strings.Contains(errMsg, "cannot convert") {
				return "", nil
			}
			lastErr = fmt.Errorf("%s: %w (%s)", cand.bin, err, strings.TrimSpace(stderr.String()))
			continue
		}
		return stdout.String(), nil
	}
	if !foundAny {
		return "", &PolicyError{
			Code:    ErrCodeUnsupportedPlatform,
			Message: "clipboard access requires wl-clipboard (Wayland) or xclip/xsel (X11)",
		}
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", errors.New("clipboard read failed")
}

func writeLinuxClipboard(ctx context.Context, text string) error {
	isWayland := strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != ""
	type tool struct {
		bin  string
		args []string
	}
	var candidates []tool
	if isWayland {
		candidates = append(candidates, tool{"wl-copy", nil})
	}
	if strings.TrimSpace(os.Getenv("DISPLAY")) != "" {
		candidates = append(candidates,
			tool{"xclip", []string{"-i", "-selection", "clipboard"}},
			tool{"xsel", []string{"--clipboard", "--input"}},
		)
	}
	if !isWayland {
		candidates = append(candidates, tool{"wl-copy", nil})
	}

	var lastErr error
	foundAny := false
	for _, cand := range candidates {
		path, err := exec.LookPath(cand.bin)
		if err != nil {
			continue
		}
		foundAny = true
		cmd := exec.CommandContext(ctx, path, cand.args...)
		cmd.Stdin = strings.NewReader(text)
		// Avoid hanging on clipboard owner child keeping stdout/stderr FDs open.
		cmd.Stdout = nil
		cmd.Stderr = nil
		if err := cmd.Run(); err != nil {
			lastErr = fmt.Errorf("%s: %w", cand.bin, err)
			continue
		}
		return nil
	}
	if !foundAny {
		return &PolicyError{
			Code:    ErrCodeUnsupportedPlatform,
			Message: "clipboard access requires wl-clipboard (Wayland) or xclip/xsel (X11)",
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return errors.New("clipboard write failed")
}

func truncateUTF8Bytes(s string, maxBytes int) (string, bool) {
	if len(s) <= maxBytes {
		return s, false
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end], true
}

func openLinuxLocalFile(ctx context.Context, resolvedPath string) error {
	opener, err := exec.LookPath("xdg-open")
	if err != nil {
		return &PolicyError{
			Code:    ErrCodeUnsupportedPlatform,
			Message: "open_file requires xdg-open on Linux",
		}
	}
	if err := ctxError(ctx); err != nil {
		return err
	}
	cmd := exec.Command(opener, resolvedPath)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launching xdg-open: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
