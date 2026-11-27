package tools

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ConnectedFolder represents a user-granted directory root accessible to tools.
type ConnectedFolder struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Name    string `json:"name"`
	AddedAt int64  `json:"added_at"`
}

type persistedFolderConfig struct {
	AllowFolderSearch bool                         `json:"allow_folder_search"`
	GlobalFolders     []ConnectedFolder            `json:"global_folders"`
	Conversations     map[string][]ConnectedFolder `json:"conversations,omitempty"`
}

// ConnectedFolderStore manages global and per-conversation connected folders with canonical
// symlink validation, path traversal rejection, and prohibited-root enforcement.
type ConnectedFolderStore struct {
	mu                sync.RWMutex
	configPath        string
	userHome          string
	allowFolderSearch bool
	global            []ConnectedFolder
	conversations     map[string][]ConnectedFolder
	deniedExact       []string
	deniedSubtrees    []string
}

// DefaultConnectedFoldersPath returns ~/.config/agy-gemini/connected_folders.json.
func DefaultConnectedFoldersPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".", ".config", "agy-gemini", "connected_folders.json")
	}
	return filepath.Join(home, ".config", "agy-gemini", "connected_folders.json")
}

// NewConnectedFolderStore loads (or initializes) a ConnectedFolderStore at configPath.
// If configPath is empty, DefaultConnectedFoldersPath() is used.
func NewConnectedFolderStore(configPath string) (*ConnectedFolderStore, error) {
	home, _ := os.UserHomeDir()
	return NewConnectedFolderStoreWithHome(configPath, home)
}

// NewConnectedFolderStoreWithHome constructs a store with an explicit userHome (useful for tests).
func NewConnectedFolderStoreWithHome(configPath, userHome string) (*ConnectedFolderStore, error) {
	if configPath == "" {
		configPath = DefaultConnectedFoldersPath()
	}
	if userHome == "" {
		userHome, _ = os.UserHomeDir()
	}
	if userHome != "" {
		if resolved, err := filepath.EvalSymlinks(userHome); err == nil {
			userHome = resolved
		}
		userHome = filepath.Clean(userHome)
	}

	s := &ConnectedFolderStore{
		configPath:    configPath,
		userHome:      userHome,
		conversations: make(map[string][]ConnectedFolder),
	}
	s.initDenylist()
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *ConnectedFolderStore) initDenylist() {
	s.deniedExact = []string{"/"}
	subtrees := []string{
		"/etc",
		"/usr",
		"/var",
		"/proc",
		"/sys",
	}
	if s.userHome != "" {
		subtrees = append(subtrees,
			filepath.Join(s.userHome, ".ssh"),
			filepath.Join(s.userHome, ".gnupg"),
			filepath.Join(s.userHome, ".aws"),
			filepath.Join(s.userHome, ".config", "agy-gemini"),
			filepath.Join(s.userHome, ".gemini", "tasks"),
		)
	}
	seen := make(map[string]struct{}, len(subtrees)*2)
	for _, p := range subtrees {
		clean := filepath.Clean(p)
		if _, ok := seen[clean]; !ok {
			seen[clean] = struct{}{}
			s.deniedSubtrees = append(s.deniedSubtrees, clean)
		}
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			resolved = filepath.Clean(resolved)
			if _, ok := seen[resolved]; !ok {
				seen[resolved] = struct{}{}
				s.deniedSubtrees = append(s.deniedSubtrees, resolved)
			}
		}
	}
}

// UserHome returns the canonical user home directory associated with the store.
func (s *ConnectedFolderStore) UserHome() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.userHome
}

// AllowFolderSearch reports whether find_folders is permitted.
func (s *ConnectedFolderStore) AllowFolderSearch() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.allowFolderSearch
}

// SetAllowFolderSearch updates allowFolderSearch and persists the store.
func (s *ConnectedFolderStore) SetAllowFolderSearch(allow bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.allowFolderSearch = allow
	return s.saveLocked()
}

func (s *ConnectedFolderStore) load() error {
	data, err := os.ReadFile(s.configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var cfg persistedFolderConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("parse connected folders %s: %w", s.configPath, err)
	}
	s.allowFolderSearch = cfg.AllowFolderSearch
	for _, f := range cfg.GlobalFolders {
		if valid, ok := s.validateExistingDir(f.Path); ok {
			f.Path = valid
			if f.Name == "" {
				f.Name = filepath.Base(valid)
			}
			if f.ID == "" {
				f.ID = folderID(valid)
			}
			s.global = append(s.global, f)
		}
	}
	for convID, list := range cfg.Conversations {
		var validList []ConnectedFolder
		for _, f := range list {
			if valid, ok := s.validateExistingDir(f.Path); ok {
				f.Path = valid
				if f.Name == "" {
					f.Name = filepath.Base(valid)
				}
				if f.ID == "" {
					f.ID = folderID(valid)
				}
				validList = append(validList, f)
			}
		}
		if len(validList) > 0 {
			s.conversations[convID] = validList
		}
	}
	return nil
}

func (s *ConnectedFolderStore) validateExistingDir(p string) (string, bool) {
	if p == "" || HasTraversal(p) {
		return "", false
	}
	if !filepath.IsAbs(p) {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false
	}
	resolved = filepath.Clean(resolved)
	if s.isProhibitedLocked(resolved) {
		return "", false
	}
	fi, err := os.Stat(resolved)
	if err != nil || !fi.IsDir() {
		return "", false
	}
	return resolved, true
}

func (s *ConnectedFolderStore) saveLocked() error {
	if s.configPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.configPath), 0o700); err != nil {
		return err
	}
	cfg := persistedFolderConfig{
		AllowFolderSearch: s.allowFolderSearch,
		GlobalFolders:     s.global,
		Conversations:     s.conversations,
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", s.configPath, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.configPath)
}

// HasTraversal reports whether a raw path contains any ".." path segment.
func HasTraversal(raw string) bool {
	if raw == "" {
		return false
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '/' || r == '\\'
	})
	for _, p := range parts {
		if p == ".." {
			return true
		}
	}
	return false
}

// ExpandPath substitutes $HOME, ${HOME}, $GEMINI_WORKSPACE_DIR, ${GEMINI_WORKSPACE_DIR}, and leading ~/.
func ExpandPath(raw, agentHome, workspaceDir string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	home := agentHome
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if p == "~" && home != "" {
		return home
	}
	if strings.HasPrefix(p, "~/") && home != "" {
		p = filepath.Join(home, p[2:])
	}
	if home != "" {
		p = strings.ReplaceAll(p, "${HOME}", home)
		p = strings.ReplaceAll(p, "$HOME", home)
	}
	if workspaceDir != "" {
		p = strings.ReplaceAll(p, "${GEMINI_WORKSPACE_DIR}", workspaceDir)
		p = strings.ReplaceAll(p, "$GEMINI_WORKSPACE_DIR", workspaceDir)
	}
	return p
}

// ResolveCanonical resolves symlinks for an absolute path. If the leaf does not yet exist,
// it resolves the deepest existing ancestor via filepath.EvalSymlinks and appends the rest.
func ResolveCanonical(absPath string) (string, error) {
	if absPath == "" {
		return "", errors.New("empty path")
	}
	if HasTraversal(absPath) {
		return "", fmt.Errorf("path traversal '..' is not allowed: %s", absPath)
	}
	if !filepath.IsAbs(absPath) {
		return "", fmt.Errorf("path must be absolute: %s", absPath)
	}
	cleaned := filepath.Clean(absPath)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved), nil
	}
	// Walk upward to find the deepest existing ancestor.
	var tail []string
	cur := cleaned
	for {
		parent := filepath.Dir(cur)
		tail = append(tail, filepath.Base(cur))
		if parent == cur {
			return "", fmt.Errorf("cannot resolve path: %s", absPath)
		}
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, filepath.Clean(resolved))
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Join(parts...), nil
		}
	}
}

// IsWithin reports whether path is equal to root or a descendant of root.
func IsWithin(path, root string) bool {
	if path == "" || root == "" {
		return false
	}
	p := filepath.Clean(path)
	r := filepath.Clean(root)
	if p == r {
		return true
	}
	if r == "/" {
		return strings.HasPrefix(p, "/")
	}
	return strings.HasPrefix(p, r+string(filepath.Separator))
}

// IsProhibited reports whether a canonical path hits the prohibited-root denylist.
func (s *ConnectedFolderStore) IsProhibited(path string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.isProhibitedLocked(filepath.Clean(path))
}

func (s *ConnectedFolderStore) isProhibitedLocked(cleanPath string) bool {
	for _, ex := range s.deniedExact {
		if cleanPath == ex {
			return true
		}
	}
	for _, sub := range s.deniedSubtrees {
		if IsWithin(cleanPath, sub) {
			return true
		}
	}
	return false
}

// ConnectGlobal validates and mounts a folder globally.
func (s *ConnectedFolderStore) ConnectGlobal(rawPath string) (ConnectedFolder, error) {
	canonical, err := s.validateFolderToConnect(rawPath)
	if err != nil {
		return ConnectedFolder{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.global {
		if existing.Path == canonical {
			return existing, nil
		}
	}
	cf := ConnectedFolder{
		ID:      folderID(canonical),
		Path:    canonical,
		Name:    filepath.Base(canonical),
		AddedAt: time.Now().Unix(),
	}
	s.global = append(s.global, cf)
	if err := s.saveLocked(); err != nil {
		return ConnectedFolder{}, err
	}
	return cf, nil
}

// DisconnectGlobal removes a global connected folder by path or ID.
func (s *ConnectedFolderStore) DisconnectGlobal(pathOrID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	clean := filepath.Clean(pathOrID)
	resolved, _ := filepath.EvalSymlinks(clean)
	filtered := s.global[:0]
	for _, f := range s.global {
		if f.ID == pathOrID || f.Path == clean || (resolved != "" && f.Path == resolved) {
			continue
		}
		filtered = append(filtered, f)
	}
	s.global = filtered
	return s.saveLocked()
}

// ConnectConversation validates and attaches a folder to a specific conversation.
func (s *ConnectedFolderStore) ConnectConversation(convID, rawPath string) (ConnectedFolder, error) {
	if convID == "" {
		return s.ConnectGlobal(rawPath)
	}
	canonical, err := s.validateFolderToConnect(rawPath)
	if err != nil {
		return ConnectedFolder{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.global {
		if existing.Path == canonical {
			return existing, nil
		}
	}
	for _, existing := range s.conversations[convID] {
		if existing.Path == canonical {
			return existing, nil
		}
	}
	cf := ConnectedFolder{
		ID:      folderID(canonical),
		Path:    canonical,
		Name:    filepath.Base(canonical),
		AddedAt: time.Now().Unix(),
	}
	s.conversations[convID] = append(s.conversations[convID], cf)
	if err := s.saveLocked(); err != nil {
		return ConnectedFolder{}, err
	}
	return cf, nil
}

// DisconnectConversation removes a folder attached to a conversation.
func (s *ConnectedFolderStore) DisconnectConversation(convID, pathOrID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.conversations[convID]
	clean := filepath.Clean(pathOrID)
	resolved, _ := filepath.EvalSymlinks(clean)
	filtered := list[:0]
	for _, f := range list {
		if f.ID == pathOrID || f.Path == clean || (resolved != "" && f.Path == resolved) {
			continue
		}
		filtered = append(filtered, f)
	}
	if len(filtered) == 0 {
		delete(s.conversations, convID)
	} else {
		s.conversations[convID] = filtered
	}
	return s.saveLocked()
}

func (s *ConnectedFolderStore) validateFolderToConnect(rawPath string) (string, error) {
	if rawPath == "" {
		return "", errors.New("folder path is required")
	}
	if HasTraversal(rawPath) {
		return "", fmt.Errorf("path traversal '..' is not allowed: %s", rawPath)
	}
	expanded := ExpandPath(rawPath, s.UserHome(), "")
	if !filepath.IsAbs(expanded) {
		return "", fmt.Errorf("folder path must be absolute: %s", rawPath)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(expanded))
	if err != nil {
		return "", fmt.Errorf("cannot resolve folder %s: %w", rawPath, err)
	}
	resolved = filepath.Clean(resolved)
	fi, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("folder does not exist: %s", rawPath)
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("path is not a directory: %s", rawPath)
	}
	if s.IsProhibited(resolved) {
		return "", fmt.Errorf("connecting prohibited path is not allowed: %s", resolved)
	}
	return resolved, nil
}

// List returns all connected folders visible to convID (global + conversation-scoped, deduplicated).
func (s *ConnectedFolderStore) List(convID string) []ConnectedFolder {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := make(map[string]struct{})
	out := make([]ConnectedFolder, 0, len(s.global)+len(s.conversations[convID]))
	for _, f := range s.global {
		if _, ok := seen[f.Path]; !ok {
			seen[f.Path] = struct{}{}
			out = append(out, f)
		}
	}
	if convID != "" {
		for _, f := range s.conversations[convID] {
			if _, ok := seen[f.Path]; !ok {
				seen[f.Path] = struct{}{}
				out = append(out, f)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Path < out[j].Path
	})
	return out
}

// ListGlobal returns globally mounted connected folders.
func (s *ConnectedFolderStore) ListGlobal() []ConnectedFolder {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ConnectedFolder, len(s.global))
	copy(out, s.global)
	return out
}

// ListConversation returns folders explicitly attached to convID (excluding global folders).
func (s *ConnectedFolderStore) ListConversation(convID string) []ConnectedFolder {
	if convID == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.conversations[convID]
	out := make([]ConnectedFolder, len(src))
	copy(out, src)
	return out
}

// AllowedRoots returns all canonical directory paths accessible in convID.
func (s *ConnectedFolderStore) AllowedRoots(convID string) []string {
	folders := s.List(convID)
	roots := make([]string, 0, len(folders))
	for _, f := range folders {
		roots = append(roots, f.Path)
	}
	return roots
}

// AuthorizePath expands, canonicalizes, checks denylist, and verifies that rawPath lies
// within a connected folder, agentHome, or workspaceDir.
func (s *ConnectedFolderStore) AuthorizePath(convID, rawPath, agentHome, workspaceDir string) (string, error) {
	if rawPath == "" {
		return "", errors.New("path is required")
	}
	if HasTraversal(rawPath) {
		return "", fmt.Errorf("path traversal '..' is not allowed: %s", rawPath)
	}
	expanded := ExpandPath(rawPath, agentHome, workspaceDir)
	canonical, err := ResolveCanonical(expanded)
	if err != nil {
		return "", err
	}
	if s.IsProhibited(canonical) {
		return "", fmt.Errorf("access denied to prohibited path: %s", canonical)
	}
	if agentHome != "" {
		if resolvedHome, err := ResolveCanonical(agentHome); err == nil && IsWithin(canonical, resolvedHome) {
			return canonical, nil
		}
	}
	if workspaceDir != "" {
		if resolvedWS, err := ResolveCanonical(workspaceDir); err == nil && IsWithin(canonical, resolvedWS) {
			return canonical, nil
		}
	}
	for _, f := range s.List(convID) {
		if IsWithin(canonical, f.Path) {
			return canonical, nil
		}
	}
	return "", fmt.Errorf("Operation not permitted: path %s is not inside any connected folder", canonical)
}

func folderID(canonicalPath string) string {
	sum := sha256.Sum256([]byte(canonicalPath))
	return hex.EncodeToString(sum[:8])
}
