package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// SandboxConfig describes isolation parameters for PrepareCommand.
type SandboxConfig struct {
	CommandLine  string
	WorkingDir   string
	WritableDirs []string
	ReadOnlyDirs []string
	AllowNetwork bool
	ScratchTmp   string
	Env          []string
}

// Sandbox probes and invokes bubblewrap (`bwrap`) when functional, falling back to
// controlled directory/environment isolation on systems without user namespaces.
type Sandbox struct {
	mu      sync.Mutex
	probed  bool
	bwrapOK bool
	bwrap   string
}

// NewSandbox constructs a Sandbox runner.
func NewSandbox() *Sandbox {
	return &Sandbox{}
}

// Available reports whether bwrap is installed and functional on this host.
func (s *Sandbox) Available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.probed {
		return s.bwrapOK
	}
	s.probed = true
	path, err := exec.LookPath("bwrap")
	if err != nil {
		s.bwrapOK = false
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	probe := exec.CommandContext(ctx, path, "--ro-bind", "/", "/", "--unshare-user", "--unshare-pid", "true")
	if err := probe.Run(); err != nil {
		// Retry without --unshare-user (some setuid bwrap setups don't allow/need --unshare-user).
		probe2 := exec.CommandContext(ctx, path, "--ro-bind", "/", "/", "--unshare-pid", "true")
		if err2 := probe2.Run(); err2 != nil {
			s.bwrapOK = false
			return false
		}
	}
	s.bwrap = path
	s.bwrapOK = true
	return true
}

// SetForceFallbackForTest disables bwrap usage to test the controlled fallback path.
func (s *Sandbox) SetForceFallbackForTest(disable bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probed = true
	s.bwrapOK = !disable
	if !disable {
		if p, err := exec.LookPath("bwrap"); err == nil {
			s.bwrap = p
		} else {
			s.bwrapOK = false
		}
	}
}

// PrepareCommand constructs an exec.Cmd running `sh -c <CommandLine>` either inside bwrap
// or via controlled working-directory & sanitized-environment isolation.
func (s *Sandbox) PrepareCommand(ctx context.Context, cfg SandboxConfig) (cmd *exec.Cmd, sandboxed bool, err error) {
	wd := cfg.WorkingDir
	if wd == "" {
		if len(cfg.WritableDirs) > 0 {
			wd = cfg.WritableDirs[0]
		} else {
			wd = "/"
		}
	}

	if s.Available() {
		args := BuildBwrapArgs(cfg, wd)
		args = append(args, "--", "/bin/sh", "-c", cfg.CommandLine)
		cmd = exec.CommandContext(ctx, s.bwrap, args...)
		cmd.Env = sanitizedEnv(cfg.Env, "/tmp")
		return cmd, true, nil
	}

	// Controlled fallback without bwrap: enforce working dir, sanitized env, private TMPDIR.
	cmd = exec.CommandContext(ctx, "/bin/sh", "-c", cfg.CommandLine)
	cmd.Dir = wd
	tmpDir := cfg.ScratchTmp
	if tmpDir != "" {
		_ = os.MkdirAll(tmpDir, 0o700)
	}
	cmd.Env = sanitizedEnv(cfg.Env, tmpDir)
	return cmd, false, nil
}

// BuildBwrapArgs constructs bubblewrap CLI arguments for SandboxConfig.
func BuildBwrapArgs(cfg SandboxConfig, wd string) []string {
	args := []string{
		"--die-with-parent",
		"--new-session",
		"--unshare-pid",
		"--unshare-ipc",
		"--unshare-uts",
		"--proc", "/proc",
		"--dev", "/dev",
		"--tmpfs", "/tmp",
	}
	if !cfg.AllowNetwork {
		args = append(args, "--unshare-net")
	}

	roCandidates := []string{
		"/usr", "/bin", "/sbin", "/lib", "/lib64",
		"/etc/ssl", "/etc/ca-certificates", "/etc/alternatives",
		"/etc/ld.so.cache", "/etc/ld.so.conf", "/etc/ld.so.conf.d",
	}
	if cfg.AllowNetwork {
		roCandidates = append(roCandidates, "/etc/resolv.conf", "/etc/hosts", "/etc/nsswitch.conf")
	}
	roSeen := make(map[string]bool)
	for _, p := range roCandidates {
		if roSeen[p] {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			roSeen[p] = true
			args = append(args, "--ro-bind", p, p)
		}
	}
	for _, p := range cfg.ReadOnlyDirs {
		if p == "" || roSeen[p] {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			roSeen[p] = true
			args = append(args, "--ro-bind", p, p)
		}
	}

	rwSeen := make(map[string]bool)
	for _, p := range cfg.WritableDirs {
		if p == "" || rwSeen[p] {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			rwSeen[p] = true
			args = append(args, "--bind", p, p)
		}
	}
	if wd != "" {
		if !rwSeen[wd] && !roSeen[wd] {
			args = append(args, "--ro-bind", wd, wd)
		}
		args = append(args, "--chdir", wd)
	}
	return args
}

func sanitizedEnv(extra []string, tmpDir string) []string {
	envMap := map[string]string{
		"PATH": "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"LANG": "C.UTF-8",
	}
	for _, pass := range []string{"HOME", "USER", "TERM"} {
		if v := os.Getenv(pass); v != "" {
			envMap[pass] = v
		}
	}
	if tmpDir != "" {
		envMap["TMPDIR"] = filepath.Clean(tmpDir)
	}
	for _, kv := range extra {
		if idx := strings.IndexByte(kv, '='); idx > 0 {
			k := kv[:idx]
			if k == "LD_PRELOAD" || k == "LD_LIBRARY_PATH" {
				continue
			}
			envMap[k] = kv[idx+1:]
		}
	}
	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}
