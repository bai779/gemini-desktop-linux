package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// SandboxPolicy controls Linux command isolation, file tool path restrictions,
// opt-in built-in CDP browser automation tools, and Antigravity MCP config sharing.
type SandboxPolicy struct {
	CommandSandbox     bool `json:"commandSandbox"`
	RestrictFileTools  bool `json:"restrictFileTools"`
	BrowserTools       bool `json:"browserTools"`
	BrowserScriptTools bool `json:"browserScriptTools"`
	UseAntigravityMcp  bool `json:"useAntigravityMcp"`
}

// DefaultSandboxPolicy returns the default policy matching upstream Windows 1.24.6 behavior.
func DefaultSandboxPolicy() SandboxPolicy {
	return SandboxPolicy{
		CommandSandbox:     true,
		RestrictFileTools:  true,
		BrowserTools:       false,
		BrowserScriptTools: false,
		UseAntigravityMcp:  true,
	}
}

// DefaultSandboxConfigPath returns $XDG_CONFIG_HOME/gemini-desktop/sandbox.json
// or ~/.config/gemini-desktop/sandbox.json.
func DefaultSandboxConfigPath() (string, error) {
	if cfgHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); cfgHome != "" {
		return filepath.Join(cfgHome, "gemini-desktop", "sandbox.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("cannot determine user config directory")
	}
	return filepath.Join(home, ".config", "gemini-desktop", "sandbox.json"), nil
}

// SandboxPolicyStore persists SandboxPolicy and applies environment overrides.
type SandboxPolicyStore struct {
	mu       sync.Mutex
	filePath string
	policy   SandboxPolicy
}

// NewSandboxPolicyStore loads or initializes a SandboxPolicyStore at filePath.
// When filePath is empty, DefaultSandboxConfigPath() is used.
func NewSandboxPolicyStore(filePath string) (*SandboxPolicyStore, error) {
	if strings.TrimSpace(filePath) == "" {
		var err error
		filePath, err = DefaultSandboxConfigPath()
		if err != nil {
			return nil, err
		}
	}
	s := &SandboxPolicyStore{
		filePath: filePath,
		policy:   DefaultSandboxPolicy(),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// FilePath returns the backing configuration file path.
func (s *SandboxPolicyStore) FilePath() string {
	return s.filePath
}

func (s *SandboxPolicyStore) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read sandbox policy %s: %w", s.filePath, err)
	}
	var loaded struct {
		CommandSandbox     *bool `json:"commandSandbox"`
		RestrictFileTools  *bool `json:"restrictFileTools"`
		BrowserTools       *bool `json:"browserTools"`
		BrowserScriptTools *bool `json:"browserScriptTools"`
		UseAntigravityMcp  *bool `json:"useAntigravityMcp"`
	}
	if err := json.Unmarshal(raw, &loaded); err != nil {
		// Preserve defaults if config is corrupt rather than blocking connector startup.
		return nil
	}
	if loaded.CommandSandbox != nil {
		s.policy.CommandSandbox = *loaded.CommandSandbox
	}
	if loaded.RestrictFileTools != nil {
		s.policy.RestrictFileTools = *loaded.RestrictFileTools
	}
	if loaded.BrowserTools != nil {
		s.policy.BrowserTools = *loaded.BrowserTools
	}
	if loaded.BrowserScriptTools != nil {
		s.policy.BrowserScriptTools = *loaded.BrowserScriptTools
	}
	if loaded.UseAntigravityMcp != nil {
		s.policy.UseAntigravityMcp = *loaded.UseAntigravityMcp
	}
	return nil
}

// Policy returns the effective SandboxPolicy including GEMINI_DISABLE_SANDBOX,
// GEMINI_UNRESTRICTED_FILES, GEMINI_ENABLE_BROWSER_TOOLS, and GEMINI_ENABLE_BROWSER_SCRIPT_TOOLS overrides.
func (s *SandboxPolicyStore) Policy() SandboxPolicy {
	s.mu.Lock()
	p := s.policy
	s.mu.Unlock()
	if isTruthyEnv("GEMINI_DISABLE_SANDBOX") {
		p.CommandSandbox = false
	}
	if isTruthyEnv("GEMINI_UNRESTRICTED_FILES") {
		p.RestrictFileTools = false
	}
	if isTruthyEnv("GEMINI_ENABLE_BROWSER_TOOLS") {
		p.BrowserTools = true
	}
	if isTruthyEnv("GEMINI_ENABLE_BROWSER_SCRIPT_TOOLS") {
		p.BrowserScriptTools = true
	}
	return p
}

// CommandSandboxEnabled reports whether bubblewrap command isolation is active.
func (s *SandboxPolicyStore) CommandSandboxEnabled() bool {
	return s.Policy().CommandSandbox
}

// RestrictFileTools reports whether file tools are restricted to connected folders.
func (s *SandboxPolicyStore) RestrictFileTools() bool {
	return s.Policy().RestrictFileTools
}

// BrowserToolsEnabled reports whether built-in CDP browser tools (569) are enabled.
func (s *SandboxPolicyStore) BrowserToolsEnabled() bool {
	return s.Policy().BrowserTools
}

// BrowserScriptToolsEnabled reports whether page script evaluation (570) is enabled
// (only active while built-in browser tools are enabled).
func (s *SandboxPolicyStore) BrowserScriptToolsEnabled() bool {
	p := s.Policy()
	return p.BrowserTools && p.BrowserScriptTools
}

// UseAntigravityMcp reports whether Antigravity's MCP config path should be used.
func (s *SandboxPolicyStore) UseAntigravityMcp() bool {
	return s.Policy().UseAntigravityMcp
}

// UpdateMcp updates UseAntigravityMcp, persists sandbox.json atomically, and returns
// the resulting effective policy.
func (s *SandboxPolicyStore) UpdateMcp(useAntigravityMcp *bool) (SandboxPolicy, error) {
	if useAntigravityMcp == nil {
		return s.Policy(), nil
	}
	s.mu.Lock()
	next := s.policy
	next.UseAntigravityMcp = *useAntigravityMcp
	if err := s.saveLocked(next); err != nil {
		s.mu.Unlock()
		return SandboxPolicy{}, err
	}
	s.policy = next
	s.mu.Unlock()
	return s.Policy(), nil
}

// Update modifies non-nil sandbox/file fields, persists sandbox.json atomically, and returns
// the resulting effective policy.
func (s *SandboxPolicyStore) Update(commandSandbox, restrictFileTools *bool) (SandboxPolicy, error) {
	return s.UpdateAll(commandSandbox, restrictFileTools, nil, nil)
}

// UpdateAll modifies any non-nil policy fields, persists sandbox.json atomically, and returns
// the resulting effective policy.
func (s *SandboxPolicyStore) UpdateAll(commandSandbox, restrictFileTools, browserTools, browserScriptTools *bool) (SandboxPolicy, error) {
	if commandSandbox == nil && restrictFileTools == nil && browserTools == nil && browserScriptTools == nil {
		return s.Policy(), nil
	}
	s.mu.Lock()
	next := s.policy
	if commandSandbox != nil {
		next.CommandSandbox = *commandSandbox
	}
	if restrictFileTools != nil {
		next.RestrictFileTools = *restrictFileTools
	}
	if browserTools != nil {
		next.BrowserTools = *browserTools
	}
	if browserScriptTools != nil {
		next.BrowserScriptTools = *browserScriptTools
	}
	if err := s.saveLocked(next); err != nil {
		s.mu.Unlock()
		return SandboxPolicy{}, err
	}
	s.policy = next
	s.mu.Unlock()
	return s.Policy(), nil
}

func (s *SandboxPolicyStore) saveLocked(p SandboxPolicy) error {
	dir := filepath.Dir(s.filePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := fmt.Sprintf("%s.%d.tmp", s.filePath, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.filePath)
}

func isTruthyEnv(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
