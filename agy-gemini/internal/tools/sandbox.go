package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// SandboxConfig defines isolation boundaries for a single sandboxed process.
type SandboxConfig struct {
	AgentHome        string
	WorkspaceDir     string
	ConnectedFolders []string
	ReadOnlyBinds    []string
	Cwd              string
	AllowNetwork     bool
	Env              []string
}

// SandboxRunner prepares and runs commands inside bubblewrap (bwrap) with automatic
// detection and graceful fallback when user namespaces are unavailable.
type SandboxRunner struct {
	BwrapPath    string
	DisableBwrap bool

	probeOnce sync.Once
	bwrapOK   bool
}

// NewSandboxRunner constructs a SandboxRunner auto-detecting bwrap in PATH.
func NewSandboxRunner() *SandboxRunner {
	p, _ := exec.LookPath("bwrap")
	return &SandboxRunner{BwrapPath: p}
}

// BwrapAvailable probes whether bubblewrap can execute in the current environment.
func (s *SandboxRunner) BwrapAvailable(ctx context.Context) bool {
	if s == nil || s.DisableBwrap {
		return false
	}
	s.probeOnce.Do(func() {
		bin := s.BwrapPath
		if bin == "" {
			var err error
			bin, err = exec.LookPath("bwrap")
			if err != nil {
				s.bwrapOK = false
				return
			}
			s.BwrapPath = bin
		}
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		cmd := exec.CommandContext(probeCtx, bin,
			"--ro-bind", "/", "/",
			"--dev", "/dev",
			"--proc", "/proc",
			"--", "/bin/true",
		)
		s.bwrapOK = cmd.Run() == nil
	})
	return s.bwrapOK
}

// DefaultAgentHome returns ~/.local/state/agy-gemini/agent_home.
func DefaultAgentHome() string {
	if state := os.Getenv("XDG_STATE_HOME"); state != "" {
		return filepath.Join(state, "agy-gemini", "agent_home")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".", ".agy-agent-home")
	}
	return filepath.Join(home, ".local", "state", "agy-gemini", "agent_home")
}

// DefaultWorkspaceDir returns ~/.local/state/agy-gemini/workspace.
func DefaultWorkspaceDir() string {
	if state := os.Getenv("XDG_STATE_HOME"); state != "" {
		return filepath.Join(state, "agy-gemini", "workspace")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".", ".agy-workspace")
	}
	return filepath.Join(home, ".local", "state", "agy-gemini", "workspace")
}

// BuildBwrapArgs constructs the bubblewrap CLI arguments for cfg and cmdArgs.
func BuildBwrapArgs(cfg SandboxConfig, cmdArgs []string) ([]string, error) {
	if len(cmdArgs) == 0 {
		return nil, errors.New("sandbox command cannot be empty")
	}
	agentHome := cfg.AgentHome
	if agentHome == "" {
		agentHome = DefaultAgentHome()
	}
	agentHome = filepath.Clean(agentHome)
	if err := os.MkdirAll(agentHome, 0o700); err != nil {
		return nil, fmt.Errorf("prepare agent home %s: %w", agentHome, err)
	}
	if resolved, err := filepath.EvalSymlinks(agentHome); err == nil {
		agentHome = resolved
	}

	wsDir := cfg.WorkspaceDir
	if wsDir == "" {
		wsDir = DefaultWorkspaceDir()
	}
	wsDir = filepath.Clean(wsDir)
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		return nil, fmt.Errorf("prepare workspace dir %s: %w", wsDir, err)
	}
	if resolved, err := filepath.EvalSymlinks(wsDir); err == nil {
		wsDir = resolved
	}

	cwd := cfg.Cwd
	if cwd == "" {
		cwd = agentHome
	} else {
		cwd = filepath.Clean(cwd)
		if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
			cwd = resolved
		}
	}

	args := make([]string, 0, 64)

	// Read-only system trees; preserve merged-/usr symlinks.
	sysPaths := []string{"/usr", "/bin", "/sbin", "/lib", "/lib64", "/lib32", "/etc", "/opt"}
	for _, p := range sysPaths {
		fi, err := os.Lstat(p)
		if err != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			if target, err := os.Readlink(p); err == nil {
				args = append(args, "--symlink", target, p)
			}
			continue
		}
		if fi.IsDir() {
			args = append(args, "--ro-bind", p, p)
		}
	}

	// If network is enabled and /etc/resolv.conf symlinks into /run, bind its target RO.
	if cfg.AllowNetwork {
		if resolved, err := filepath.EvalSymlinks("/etc/resolv.conf"); err == nil && strings.HasPrefix(resolved, "/run/") {
			parent := filepath.Dir(resolved)
			args = append(args, "--dir", parent, "--ro-bind-try", resolved, resolved)
		}
	}

	args = append(args,
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
		"--die-with-parent",
	)

	if !cfg.AllowNetwork {
		args = append(args, "--unshare-net")
	}

	// Extra read-only binds (e.g., user-local tool binaries like uv if needed).
	roSeen := map[string]struct{}{}
	for _, ro := range cfg.ReadOnlyBinds {
		if ro == "" {
			continue
		}
		clean := filepath.Clean(ro)
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			clean = resolved
		}
		if _, ok := roSeen[clean]; ok {
			continue
		}
		if _, err := os.Stat(clean); err != nil {
			continue
		}
		roSeen[clean] = struct{}{}
		args = append(args, "--ro-bind", clean, clean)
	}

	// Writable binds: agentHome, workspaceDir, and connected folders (sorted + deduplicated).
	rwSet := map[string]struct{}{
		agentHome: {},
		wsDir:     {},
	}
	for _, f := range cfg.ConnectedFolders {
		if f == "" {
			continue
		}
		clean := filepath.Clean(f)
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			clean = resolved
		}
		if fi, err := os.Stat(clean); err == nil && fi.IsDir() {
			rwSet[clean] = struct{}{}
		}
	}
	rwList := make([]string, 0, len(rwSet))
	for p := range rwSet {
		rwList = append(rwList, p)
	}
	sort.Strings(rwList)
	for _, p := range rwList {
		args = append(args, "--dir", p, "--bind", p, p)
	}

	args = append(args, "--chdir", cwd)
	args = append(args, "--clearenv")

	envMap := map[string]string{
		"PATH":                 "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME":                 agentHome,
		"GEMINI_WORKSPACE_DIR": wsDir,
		"TERM":                 "xterm-256color",
		"LANG":                 "C.UTF-8",
	}
	for _, kv := range cfg.Env {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			envMap[k] = v
		}
	}
	envKeys := make([]string, 0, len(envMap))
	for k := range envMap {
		envKeys = append(envKeys, k)
	}
	sort.Strings(envKeys)
	for _, k := range envKeys {
		args = append(args, "--setenv", k, envMap[k])
	}

	args = append(args, "--")
	args = append(args, cmdArgs...)
	return args, nil
}

// PrepareCommand builds an *exec.Cmd wrapped in bwrap when available, or a clean
// fallback command with isolated HOME/GEMINI_WORKSPACE_DIR when bwrap is unavailable.
// The bool return indicates whether bwrap isolation is active.
func (s *SandboxRunner) PrepareCommand(ctx context.Context, cfg SandboxConfig, cmdArgs []string) (*exec.Cmd, bool, error) {
	if len(cmdArgs) == 0 {
		return nil, false, errors.New("sandbox command cannot be empty")
	}
	agentHome := cfg.AgentHome
	if agentHome == "" {
		agentHome = DefaultAgentHome()
	}
	if err := os.MkdirAll(agentHome, 0o700); err != nil {
		return nil, false, err
	}
	wsDir := cfg.WorkspaceDir
	if wsDir == "" {
		wsDir = DefaultWorkspaceDir()
	}
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		return nil, false, err
	}
	cfg.AgentHome = agentHome
	cfg.WorkspaceDir = wsDir
	if cfg.Cwd == "" {
		cfg.Cwd = agentHome
	}

	if s != nil && s.BwrapAvailable(ctx) {
		bwrapArgs, err := BuildBwrapArgs(cfg, cmdArgs)
		if err != nil {
			return nil, false, err
		}
		bin := s.BwrapPath
		if bin == "" {
			bin = "bwrap"
		}
		cmd := exec.CommandContext(ctx, bin, bwrapArgs...)
		return cmd, true, nil
	}

	// Non-bwrap fallback for restricted test/container environments.
	cmd := exec.CommandContext(ctx, cmdArgs[0], cmdArgs[1:]...)
	cmd.Dir = cfg.Cwd
	envMap := map[string]string{
		"PATH":                 os.Getenv("PATH"),
		"HOME":                 agentHome,
		"GEMINI_WORKSPACE_DIR": wsDir,
		"TERM":                 "xterm-256color",
		"LANG":                 "C.UTF-8",
	}
	if envMap["PATH"] == "" {
		envMap["PATH"] = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	for _, kv := range cfg.Env {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			envMap[k] = v
		}
	}
	env := make([]string, 0, len(envMap))
	for k, v := range envMap {
		env = append(env, k+"="+v)
	}
	sort.Strings(env)
	cmd.Env = env
	return cmd, false, nil
}
