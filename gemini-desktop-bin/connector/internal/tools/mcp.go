package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	mcpProtocolVersion    = "2025-03-26"
	defaultMcpListTimeout = 30 * time.Second
	defaultMcpCallTimeout = 60 * time.Second
	maxMcpMessageBytes    = 4 << 20
	maxMcpStderrBytes     = 8 << 10
	maxListMcpBytes       = 64 * 1024
	maxMcpOutputBytes     = 256 * 1024
	maxMcpListPages       = 20
	mcpStopGrace          = 500 * time.Millisecond
)

// McpConfig mirrors the standard desktop/Antigravity MCP JSON structure.
type McpConfig struct {
	Servers map[string]McpServerConfig `json:"mcpServers"`
}

// McpServerConfig describes a local stdio or remote Streamable HTTP MCP server.
type McpServerConfig struct {
	Command        string            `json:"command,omitempty"`
	Args           []string          `json:"args,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	Cwd            string            `json:"cwd,omitempty"`
	ServerURL      string            `json:"serverUrl,omitempty"`
	URL            string            `json:"url,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	DisplayName    string            `json:"displayName,omitempty"`
	Description    string            `json:"description,omitempty"`
	Disabled       bool              `json:"disabled,omitempty"`
	TimeoutSeconds int               `json:"timeoutSeconds,omitempty"`
}

func (c McpServerConfig) remoteURL() string {
	if u := os.ExpandEnv(strings.TrimSpace(c.ServerURL)); u != "" {
		return u
	}
	return os.ExpandEnv(strings.TrimSpace(c.URL))
}

// AntigravityMcpConfigPath returns ~/.gemini/config/mcp_config.json.
func AntigravityMcpConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("cannot determine user home directory")
	}
	return filepath.Join(home, ".gemini", "config", "mcp_config.json"), nil
}

// DefaultMcpConfigPath returns $XDG_CONFIG_HOME/gemini-desktop/mcp_config.json
// or ~/.config/gemini-desktop/mcp_config.json.
func DefaultMcpConfigPath() (string, error) {
	if cfgHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); cfgHome != "" {
		return filepath.Join(cfgHome, "gemini-desktop", "mcp_config.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("cannot determine user config directory")
	}
	return filepath.Join(home, ".config", "gemini-desktop", "mcp_config.json"), nil
}

// ResolveMcpConfigPath returns the Antigravity or Gemini Desktop MCP config path.
func ResolveMcpConfigPath(useAntigravity bool) (string, error) {
	if useAntigravity {
		return AntigravityMcpConfigPath()
	}
	return DefaultMcpConfigPath()
}

type mcpClientKey struct {
	chatID string
	server string
}

type mcpClientEntry struct {
	client *mcpClient
	cfgSig string
}

// McpManager manages stdio JSON-RPC 2.0 MCP server connections cached per chat.
type McpManager struct {
	configPath string
	log        *log.Logger

	mu         sync.Mutex
	hasLoaded  bool
	lastExists bool
	lastMod    time.Time
	lastSize   int64
	servers    map[string]McpServerConfig
	clients    map[mcpClientKey]*mcpClientEntry
}

// NewMcpManager creates an McpManager reading configPath (or DefaultMcpConfigPath when empty).
func NewMcpManager(configPath string, logger *log.Logger) *McpManager {
	if strings.TrimSpace(configPath) == "" {
		if p, err := DefaultMcpConfigPath(); err == nil {
			configPath = p
		}
	}
	if logger == nil {
		logger = log.Default()
	}
	return &McpManager{
		configPath: strings.TrimSpace(configPath),
		log:        logger,
		servers:    make(map[string]McpServerConfig),
		clients:    make(map[mcpClientKey]*mcpClientEntry),
	}
}

// SetConfigPath switches the active MCP config file and closes all cached clients.
func (m *McpManager) SetConfigPath(configPath string) {
	configPath = strings.TrimSpace(configPath)
	m.mu.Lock()
	if m.configPath == configPath {
		m.mu.Unlock()
		return
	}
	m.configPath = configPath
	m.hasLoaded = false
	m.lastExists = false
	m.lastMod = time.Time{}
	m.lastSize = 0
	m.servers = make(map[string]McpServerConfig)
	var toClose []*mcpClient
	for k, ent := range m.clients {
		toClose = append(toClose, ent.client)
		delete(m.clients, k)
	}
	m.mu.Unlock()
	m.log.Printf("[McpTools] Switched MCP config path to %s", configPath)
	closeMcpClientsAsync(toClose)
}

func normalizeChatKey(chatID string) string {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return "default"
	}
	return chatID
}

func configSignature(cfg McpServerConfig) string {
	b, _ := json.Marshal(cfg)
	return string(b)
}

func (m *McpManager) reloadConfig() map[string]McpServerConfig {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.configPath == "" {
		return map[string]McpServerConfig{}
	}
	info, err := os.Stat(m.configPath)
	if err != nil {
		if os.IsNotExist(err) {
			var toClose []*mcpClient
			if !m.hasLoaded || m.lastExists {
				for k, ent := range m.clients {
					toClose = append(toClose, ent.client)
					delete(m.clients, k)
				}
			}
			m.hasLoaded = true
			m.lastExists = false
			m.lastMod = time.Time{}
			m.lastSize = 0
			m.servers = make(map[string]McpServerConfig)
			closeMcpClientsAsync(toClose)
			return map[string]McpServerConfig{}
		}
		m.log.Printf("[McpTools] Failed to stat MCP config %s: %v", m.configPath, err)
		return copyServerMap(m.servers)
	}

	if m.hasLoaded && m.lastExists && info.ModTime().Equal(m.lastMod) && info.Size() == m.lastSize {
		return copyServerMap(m.servers)
	}

	raw, err := os.ReadFile(m.configPath)
	if err != nil {
		m.log.Printf("[McpTools] Failed to read MCP config %s: %v", m.configPath, err)
		return copyServerMap(m.servers)
	}

	var cfg McpConfig
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			m.log.Printf("[McpTools] Failed to parse MCP config %s: %v", m.configPath, err)
			m.hasLoaded = true
			m.lastExists = true
			m.lastMod = info.ModTime()
			m.lastSize = info.Size()
			m.servers = make(map[string]McpServerConfig)
			var toClose []*mcpClient
			for k, ent := range m.clients {
				toClose = append(toClose, ent.client)
				delete(m.clients, k)
			}
			closeMcpClientsAsync(toClose)
			return map[string]McpServerConfig{}
		}
	}

	next := make(map[string]McpServerConfig, len(cfg.Servers))
	for name, srv := range cfg.Servers {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		next[name] = srv
	}

	var toClose []*mcpClient
	for k, ent := range m.clients {
		srv, ok := next[k.server]
		if !ok || srv.Disabled || ent.cfgSig != configSignature(srv) {
			toClose = append(toClose, ent.client)
			delete(m.clients, k)
		}
	}
	closeMcpClientsAsync(toClose)

	m.hasLoaded = true
	m.lastExists = true
	m.lastMod = info.ModTime()
	m.lastSize = info.Size()
	m.servers = next
	return copyServerMap(m.servers)
}

func closeMcpClientsAsync(clients []*mcpClient) {
	if len(clients) == 0 {
		return
	}
	for _, c := range clients {
		if c != nil {
			_ = c.Close()
		}
	}
}

func copyServerMap(src map[string]McpServerConfig) map[string]McpServerConfig {
	out := make(map[string]McpServerConfig, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (m *McpManager) getOrStartClient(ctx context.Context, chatID, serverName string, srv McpServerConfig) (*mcpClient, error) {
	key := mcpClientKey{chatID: normalizeChatKey(chatID), server: serverName}
	sig := configSignature(srv)

	m.mu.Lock()
	ent, ok := m.clients[key]
	if ok && ent.client != nil && ent.cfgSig == sig && !ent.client.isClosed() {
		client := ent.client
		m.mu.Unlock()
		return client, nil
	}
	var stale *mcpClient
	if ok && ent.client != nil {
		stale = ent.client
		delete(m.clients, key)
		m.log.Printf("[McpTools] Cached client for '%s' in chat '%s' disconnected, restarting", serverName, key.chatID)
	}
	m.mu.Unlock()

	if stale != nil {
		_ = stale.Close()
	}

	client, err := startMcpClient(ctx, serverName, srv)
	if err != nil {
		m.log.Printf("[McpTools] Failed to start MCP server '%s': %v", serverName, err)
		return nil, err
	}

	m.mu.Lock()
	// Another caller might have started one concurrently.
	if prev, exists := m.clients[key]; exists && prev.client != nil && !prev.client.isClosed() && prev.cfgSig == sig {
		existing := prev.client
		m.mu.Unlock()
		_ = client.Close()
		return existing, nil
	}
	m.clients[key] = &mcpClientEntry{client: client, cfgSig: sig}
	m.log.Printf("[McpTools] Started and cached MCP client for '%s' in chat '%s'", serverName, key.chatID)
	m.mu.Unlock()
	return client, nil
}

func (m *McpManager) evictClient(chatID, serverName string, target *mcpClient) {
	key := mcpClientKey{chatID: normalizeChatKey(chatID), server: serverName}
	m.mu.Lock()
	ent, ok := m.clients[key]
	var toClose *mcpClient
	if ok && (target == nil || ent.client == target) {
		toClose = ent.client
		delete(m.clients, key)
	}
	m.mu.Unlock()
	if toClose != nil {
		_ = toClose.Close()
	}
}

// StopChat closes and removes all cached MCP clients belonging to chatID.
func (m *McpManager) StopChat(chatID string) {
	chatKey := normalizeChatKey(chatID)
	m.mu.Lock()
	var toClose []*mcpClient
	for k, ent := range m.clients {
		if k.chatID == chatKey {
			toClose = append(toClose, ent.client)
			delete(m.clients, k)
		}
	}
	if len(toClose) > 0 {
		m.log.Printf("[McpTools] Stopping %d MCP client(s) for chat '%s'", len(toClose), chatKey)
	}
	m.mu.Unlock()
	closeMcpClientsAsync(toClose)
}

// CloseAll closes all cached MCP clients.
func (m *McpManager) CloseAll() {
	m.mu.Lock()
	var toClose []*mcpClient
	for k, ent := range m.clients {
		toClose = append(toClose, ent.client)
		delete(m.clients, k)
	}
	m.mu.Unlock()
	closeMcpClientsAsync(toClose)
}

// ListServers implements upstream ListMcpTool: returns {"servers": [...]}.
func (m *McpManager) ListServers(ctx context.Context, chatID, serverFilter string) map[string]any {
	serversCfg := m.reloadConfig()
	serverFilter = strings.TrimSpace(serverFilter)

	names := make([]string, 0, len(serversCfg))
	for name, srv := range serversCfg {
		if srv.Disabled {
			continue
		}
		if serverFilter != "" && name != serverFilter {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	if len(names) == 0 {
		return map[string]any{"servers": []any{}}
	}

	entries := make([]map[string]any, 0, len(names))
	for _, name := range names {
		srv := serversCfg[name]
		entry := map[string]any{
			"name":  name,
			"tools": []map[string]any{},
		}
		if dn := strings.TrimSpace(srv.DisplayName); dn != "" {
			entry["displayName"] = dn
		}
		desc := strings.TrimSpace(srv.Description)

		listCtx, cancel := context.WithTimeout(ctx, mcpListTimeout(srv))
		client, err := m.getOrStartClient(listCtx, chatID, name, srv)
		var listed []mcpToolDef
		if err == nil {
			listed, err = client.listTools(listCtx)
			if err != nil {
				m.evictClient(chatID, name, client)
			}
		}
		cancel()

		if err != nil {
			m.log.Printf("[McpTools] Failed to list tools for '%s': %v", name, err)
			errSuffix := fmt.Sprintf(" (Failed to load tools: %v)", err)
			if desc != "" {
				entry["description"] = desc + errSuffix
			} else {
				entry["description"] = strings.TrimPrefix(errSuffix, " ")
			}
			entries = append(entries, entry)
			continue
		}
		if desc != "" {
			entry["description"] = desc
		}

		toolMaps := make([]map[string]any, 0, len(listed))
		for _, td := range listed {
			if td.Name == "" {
				continue
			}
			tm := map[string]any{
				"name": td.Name,
				"toolAnnotations": map[string]any{
					"destructiveHint": td.DestructiveHint,
				},
			}
			if td.Description != "" {
				tm["description"] = td.Description
			}
			if len(td.InputSchema) > 0 {
				tm["inputSchema"] = td.InputSchema
			}
			toolMaps = append(toolMaps, tm)
		}
		entry["tools"] = toolMaps
		entries = append(entries, entry)
	}

	enforceListMcpBudget(entries, maxListMcpBytes)
	out := make([]any, len(entries))
	for i, e := range entries {
		out[i] = e
	}
	return map[string]any{"servers": out}
}

func enforceListMcpBudget(entries []map[string]any, maxBytes int) {
	payloadSize := func() int {
		b, err := json.Marshal(map[string]any{"servers": entries})
		if err != nil {
			return 0
		}
		return len(b)
	}
	if payloadSize() <= maxBytes {
		return
	}
	// First drop verbose inputSchema fields while keeping descriptions.
	for _, srv := range entries {
		toolsList, _ := srv["tools"].([]map[string]any)
		for _, tm := range toolsList {
			delete(tm, "inputSchema")
		}
	}
	if payloadSize() <= maxBytes {
		return
	}
	// Next strip tool descriptions and note omission on server description, matching macOS McpTools.swift.
	const omittedNotice = " (Tool descriptions omitted to fit the output limit.)"
	for _, srv := range entries {
		toolsList, _ := srv["tools"].([]map[string]any)
		if len(toolsList) == 0 {
			continue
		}
		for _, tm := range toolsList {
			delete(tm, "description")
		}
		if desc, _ := srv["description"].(string); desc != "" {
			if !strings.Contains(desc, omittedNotice) {
				srv["description"] = desc + omittedNotice
			}
		} else {
			srv["description"] = strings.TrimSpace(omittedNotice)
		}
	}
}

// ExecuteTool implements upstream ExecuteMcpTool: returns {"server", "tool", "output"} or SoftError.
func (m *McpManager) ExecuteTool(ctx context.Context, chatID, serverName, toolName string, args map[string]any, destructiveHint bool) ToolResult {
	serversCfg := m.reloadConfig()
	srv, ok := serversCfg[serverName]
	if !ok || srv.Disabled {
		return SoftError("Unknown MCP server: '%s'. Use list_mcp to see available servers.", serverName)
	}

	m.log.Printf("[McpTools] Calling '%s' on server '%s' (destructiveHint: %v)", toolName, serverName, destructiveHint)

	callCtx, cancel := context.WithTimeout(ctx, mcpCallTimeout(srv))
	defer cancel()

	client, err := m.getOrStartClient(callCtx, chatID, serverName, srv)
	if err != nil {
		return SoftError("Failed to start MCP server '%s': %v", serverName, err)
	}

	output, isErr, err := client.callTool(callCtx, toolName, args)
	if err != nil {
		m.evictClient(chatID, serverName, client)
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			m.log.Printf("[McpTools] Timed out calling '%s' on server '%s'", toolName, serverName)
			return SoftError("Tool execution timed out on client: '%s' on server '%s'", toolName, serverName)
		}
		return SoftError("MCP tool '%s' on server '%s' failed: %v", toolName, serverName, err)
	}
	if isErr {
		return SoftError("MCP tool '%s' on server '%s' returned error: %s", toolName, serverName, output)
	}

	return ToolResult{Data: map[string]any{
		"server": serverName,
		"tool":   toolName,
		"output": truncateMcpOutput(output, maxMcpOutputBytes),
	}}
}

func mcpListTimeout(srv McpServerConfig) time.Duration {
	if srv.TimeoutSeconds > 0 {
		d := time.Duration(srv.TimeoutSeconds) * time.Second
		if d < defaultMcpListTimeout {
			return d
		}
	}
	return defaultMcpListTimeout
}

func mcpCallTimeout(srv McpServerConfig) time.Duration {
	if srv.TimeoutSeconds > 0 {
		return time.Duration(srv.TimeoutSeconds) * time.Second
	}
	return defaultMcpCallTimeout
}

func truncateMcpOutput(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf("\n[...output truncated at %d bytes]", maxBytes)
}

type mcpToolDef struct {
	Name            string
	Description     string
	InputSchema     map[string]any
	DestructiveHint bool
}

type jsonRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      *int64 `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *jsonRPCError   `json:"error"`
}

type ringStderr struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (r *ringStderr) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.max <= 0 {
		return len(p), nil
	}
	if len(p) >= r.max {
		r.buf = append(r.buf[:0], p[len(p)-r.max:]...)
		return len(p), nil
	}
	if len(r.buf)+len(p) > r.max {
		drop := len(r.buf) + len(p) - r.max
		r.buf = append([]byte(nil), r.buf[drop:]...)
	}
	r.buf = append(r.buf, p...)
	return len(p), nil
}

func (r *ringStderr) Tail() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.TrimSpace(string(r.buf))
}

type mcpTransport interface {
	call(ctx context.Context, method string, params any, resultOut any) error
	notify(ctx context.Context, method string, params any) error
	isClosed() bool
	Close() error
}

type mcpProtocolVersionSetter interface {
	setProtocolVersion(version string)
}

type mcpClient struct {
	name      string
	transport mcpTransport
}

func (c *mcpClient) isClosed() bool {
	if c == nil || c.transport == nil {
		return true
	}
	return c.transport.isClosed()
}

func (c *mcpClient) Close() error {
	if c == nil || c.transport == nil {
		return nil
	}
	return c.transport.Close()
}

func (c *mcpClient) initialize(ctx context.Context) error {
	params := map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "gemini-desktop-linux",
			"version": "1.24.6",
		},
	}
	var res map[string]any
	if err := c.transport.call(ctx, "initialize", params, &res); err != nil {
		return fmt.Errorf("initialize: %w", err)
	}
	if setter, ok := c.transport.(mcpProtocolVersionSetter); ok {
		ver := mcpProtocolVersion
		if v, ok := res["protocolVersion"].(string); ok && strings.TrimSpace(v) != "" {
			ver = strings.TrimSpace(v)
		}
		setter.setProtocolVersion(ver)
	}
	if err := c.transport.notify(ctx, "notifications/initialized", map[string]any{}); err != nil {
		return fmt.Errorf("notifications/initialized: %w", err)
	}
	return nil
}

func (c *mcpClient) listTools(ctx context.Context) ([]mcpToolDef, error) {
	var all []mcpToolDef
	cursor := ""
	for page := 0; page < maxMcpListPages; page++ {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		} else {
			params = map[string]any{}
		}
		var res struct {
			Tools []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
				Annotations *struct {
					DestructiveHint *bool `json:"destructiveHint"`
				} `json:"annotations"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := c.transport.call(ctx, "tools/list", params, &res); err != nil {
			return nil, err
		}
		for _, item := range res.Tools {
			td := mcpToolDef{
				Name:        item.Name,
				Description: item.Description,
				InputSchema: item.InputSchema,
			}
			if item.Annotations != nil && item.Annotations.DestructiveHint != nil {
				td.DestructiveHint = *item.Annotations.DestructiveHint
			}
			all = append(all, td)
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	return all, nil
}

func (c *mcpClient) callTool(ctx context.Context, toolName string, args map[string]any) (string, bool, error) {
	if args == nil {
		args = map[string]any{}
	}
	var res struct {
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			MimeType string `json:"mimeType"`
			Data     string `json:"data"`
			URI      string `json:"uri"`
			Name     string `json:"name"`
			Resource *struct {
				URI      string `json:"uri"`
				MimeType string `json:"mimeType"`
				Text     string `json:"text"`
				Blob     string `json:"blob"`
			} `json:"resource"`
		} `json:"content"`
		StructuredContent any  `json:"structuredContent"`
		IsError           bool `json:"isError"`
	}
	if err := c.transport.call(ctx, "tools/call", map[string]any{
		"name":      toolName,
		"arguments": args,
	}, &res); err != nil {
		return "", false, err
	}

	var parts []string
	for _, block := range res.Content {
		switch block.Type {
		case "text":
			parts = append(parts, block.Text)
		case "resource":
			if block.Resource != nil {
				if block.Resource.Text != "" {
					parts = append(parts, block.Resource.Text)
				} else if block.Resource.URI != "" {
					parts = append(parts, fmt.Sprintf("[resource: %s (%s)]", block.Resource.URI, block.Resource.MimeType))
				}
			}
		case "resource_link":
			if block.URI != "" {
				parts = append(parts, fmt.Sprintf("[resource_link: %s (%s)]", block.URI, block.Name))
			}
		case "image", "audio":
			parts = append(parts, fmt.Sprintf("[%s: %s, %d base64 chars]", block.Type, block.MimeType, len(block.Data)))
		default:
			if block.Text != "" {
				parts = append(parts, block.Text)
			} else {
				b, _ := json.Marshal(block)
				parts = append(parts, string(b))
			}
		}
	}
	if len(parts) == 0 && res.StructuredContent != nil {
		if b, err := json.MarshalIndent(res.StructuredContent, "", "  "); err == nil {
			parts = append(parts, string(b))
		}
	}
	return strings.Join(parts, "\n"), res.IsError, nil
}

type stdioTransport struct {
	cmd    *exec.Cmd
	pgid   int
	stdin  io.WriteCloser
	stderr *ringStderr

	writeMu sync.Mutex
	nextID  atomic.Int64

	pendMu  sync.Mutex
	pending map[int64]chan jsonRPCResponse
	closed  bool
	readErr error

	waitOnce sync.Once
	done     chan struct{}
}

func expandMcpPath(raw string) string {
	s := os.ExpandEnv(strings.TrimSpace(raw))
	if s == "~" || strings.HasPrefix(s, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if s == "~" {
				return home
			}
			return filepath.Join(home, s[2:])
		}
	}
	return s
}

func startMcpClient(ctx context.Context, name string, cfg McpServerConfig) (*mcpClient, error) {
	if expandMcpPath(cfg.Command) != "" {
		return startStdioMcpClient(ctx, name, cfg)
	}
	if cfg.remoteURL() != "" {
		return startHTTPMcpClient(ctx, name, cfg)
	}
	return nil, errors.New("MCP server config must specify command or serverUrl/url")
}

func startStdioMcpClient(ctx context.Context, name string, cfg McpServerConfig) (*mcpClient, error) {
	cmdPath := expandMcpPath(cfg.Command)
	if cmdPath == "" {
		return nil, errors.New("empty command in MCP server config")
	}
	args := make([]string, len(cfg.Args))
	for i, a := range cfg.Args {
		args[i] = os.ExpandEnv(a)
	}

	cmd := exec.Command(cmdPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if cwd := expandMcpPath(cfg.Cwd); cwd != "" {
		cmd.Dir = cwd
	}
	if len(cfg.Env) > 0 {
		env := os.Environ()
		for k, v := range cfg.Env {
			env = append(env, k+"="+os.ExpandEnv(v))
		}
		cmd.Env = env
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderrBuf := &ringStderr{max: maxMcpStderrBytes}
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("spawn %s: %w", cmdPath, err)
	}
	pgid := 0
	if cmd.Process != nil {
		pgid = cmd.Process.Pid
	}

	tr := &stdioTransport{
		cmd:     cmd,
		pgid:    pgid,
		stdin:   stdin,
		stderr:  stderrBuf,
		pending: make(map[int64]chan jsonRPCResponse),
		done:    make(chan struct{}),
	}

	go tr.waitLoop()
	go tr.readLoop(stdout)

	c := &mcpClient{name: name, transport: tr}
	if err := c.initialize(ctx); err != nil {
		tail := stderrBuf.Tail()
		_ = c.Close()
		if tail != "" {
			return nil, fmt.Errorf("%w (stderr: %s)", err, tail)
		}
		return nil, err
	}
	return c, nil
}

func (c *stdioTransport) waitLoop() {
	_ = c.cmd.Wait()
	close(c.done)
}

func (c *stdioTransport) readLoop(stdout io.Reader) {
	reader := bufio.NewReaderSize(stdout, 64*1024)
	var readErr error
	for {
		line, err := readBoundedLine(reader, maxMcpMessageBytes)
		if err != nil {
			readErr = err
			break
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			continue
		}
		var resp jsonRPCResponse
		if err := json.Unmarshal(trimmed, &resp); err != nil {
			continue
		}
		idRaw := bytes.TrimSpace(resp.ID)
		if len(idRaw) == 0 || bytes.Equal(idRaw, []byte("null")) {
			// Ignore server notifications.
			continue
		}
		var id int64
		if err := json.Unmarshal(idRaw, &id); err != nil {
			continue
		}
		c.pendMu.Lock()
		ch, ok := c.pending[id]
		if ok {
			delete(c.pending, id)
		}
		c.pendMu.Unlock()
		if ok {
			ch <- resp
		}
	}

	if readErr == nil || errors.Is(readErr, io.EOF) {
		readErr = errors.New("MCP server closed stdout")
	}
	c.pendMu.Lock()
	c.closed = true
	c.readErr = readErr
	for id, ch := range c.pending {
		delete(c.pending, id)
		close(ch)
	}
	c.pendMu.Unlock()
}

func readBoundedLine(r *bufio.Reader, limit int) ([]byte, error) {
	var out []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(frag) > 0 {
			if len(out)+len(frag) > limit {
				return nil, fmt.Errorf("MCP message exceeded %d bytes", limit)
			}
			out = append(out, frag...)
		}
		if err == nil {
			return out, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			if len(out) > 0 && errors.Is(err, io.EOF) {
				return out, nil
			}
			return nil, err
		}
	}
}

func (c *stdioTransport) isClosed() bool {
	c.pendMu.Lock()
	defer c.pendMu.Unlock()
	if c.closed {
		return true
	}
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func (c *stdioTransport) sendRaw(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(b)
	return err
}

func (c *stdioTransport) notify(_ context.Context, method string, params any) error {
	return c.sendRaw(jsonRPCRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
}

func (c *stdioTransport) call(ctx context.Context, method string, params any, resultOut any) error {
	id := c.nextID.Add(1)
	ch := make(chan jsonRPCResponse, 1)

	c.pendMu.Lock()
	if c.closed {
		err := c.readErr
		c.pendMu.Unlock()
		if err == nil {
			err = errors.New("MCP client closed")
		}
		return err
	}
	c.pending[id] = ch
	c.pendMu.Unlock()

	if err := c.sendRaw(jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      &id,
		Method:  method,
		Params:  params,
	}); err != nil {
		c.pendMu.Lock()
		delete(c.pending, id)
		c.pendMu.Unlock()
		return err
	}

	select {
	case <-ctx.Done():
		c.pendMu.Lock()
		delete(c.pending, id)
		c.pendMu.Unlock()
		return ctx.Err()
	case resp, ok := <-ch:
		if !ok {
			c.pendMu.Lock()
			err := c.readErr
			c.pendMu.Unlock()
			if err == nil {
				err = errors.New("MCP connection closed")
			}
			return err
		}
		return decodeJSONRPCResult(method, resp, resultOut)
	}
}

func (c *stdioTransport) Close() error {
	c.pendMu.Lock()
	c.closed = true
	for id, ch := range c.pending {
		delete(c.pending, id)
		close(ch)
	}
	c.pendMu.Unlock()

	c.waitOnce.Do(func() {
		_ = c.stdin.Close()
		if c.pgid > 0 {
			_ = syscall.Kill(-c.pgid, syscall.SIGTERM)
		} else if c.cmd.Process != nil {
			_ = c.cmd.Process.Signal(syscall.SIGTERM)
		}
		select {
		case <-c.done:
		case <-time.After(mcpStopGrace):
			if c.pgid > 0 {
				_ = syscall.Kill(-c.pgid, syscall.SIGKILL)
			} else if c.cmd.Process != nil {
				_ = c.cmd.Process.Kill()
			}
			<-c.done
		}
	})
	return nil
}

func decodeJSONRPCResult(method string, resp jsonRPCResponse, resultOut any) error {
	if resp.Error != nil {
		return fmt.Errorf("JSON-RPC error %d: %s", resp.Error.Code, resp.Error.Message)
	}
	if resultOut != nil && len(bytes.TrimSpace(resp.Result)) > 0 {
		if err := json.Unmarshal(resp.Result, resultOut); err != nil {
			return fmt.Errorf("decode %s result: %w", method, err)
		}
	}
	return nil
}

type httpTransport struct {
	endpoint   string
	headers    map[string]string
	httpClient *http.Client
	nextID     atomic.Int64

	mu              sync.Mutex
	sessionID       string
	protocolVersion string
	closed          bool
}

func startHTTPMcpClient(ctx context.Context, name string, cfg McpServerConfig) (*mcpClient, error) {
	endpoint := cfg.remoteURL()
	if endpoint == "" {
		return nil, errors.New("empty serverUrl in MCP server config")
	}
	headers := make(map[string]string, len(cfg.Headers))
	for k, v := range cfg.Headers {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		headers[k] = os.ExpandEnv(v)
	}

	var baseTransport *http.Transport
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		baseTransport = dt.Clone()
	} else {
		baseTransport = &http.Transport{}
	}
	baseTransport.Proxy = http.ProxyFromEnvironment

	tr := &httpTransport{
		endpoint:   endpoint,
		headers:    headers,
		httpClient: &http.Client{Transport: baseTransport},
	}
	c := &mcpClient{name: name, transport: tr}
	if err := c.initialize(ctx); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (h *httpTransport) setProtocolVersion(version string) {
	h.mu.Lock()
	h.protocolVersion = version
	h.mu.Unlock()
}

func (h *httpTransport) isClosed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.closed
}

func (h *httpTransport) newRequest(ctx context.Context, method string, body io.Reader, includeContentHeaders bool) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, h.endpoint, body)
	if err != nil {
		return nil, err
	}
	for k, v := range h.headers {
		req.Header.Set(k, v)
	}
	if includeContentHeaders {
		if req.Header.Get("Content-Type") == "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if req.Header.Get("Accept") == "" {
			req.Header.Set("Accept", "application/json, text/event-stream")
		}
	}
	h.mu.Lock()
	sid := h.sessionID
	protoVer := h.protocolVersion
	h.mu.Unlock()
	if sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}
	if protoVer != "" {
		req.Header.Set("MCP-Protocol-Version", protoVer)
	}
	return req, nil
}

func (h *httpTransport) captureSessionID(resp *http.Response) {
	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		h.mu.Lock()
		h.sessionID = sid
		h.mu.Unlock()
	}
}

func (h *httpTransport) notify(ctx context.Context, method string, params any) error {
	if h.isClosed() {
		return errors.New("MCP client closed")
	}
	payload, err := json.Marshal(jsonRPCRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return err
	}
	req, err := h.newRequest(ctx, http.MethodPost, bytes.NewReader(payload), true)
	if err != nil {
		return err
	}
	resp, err := h.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	h.captureSessionID(resp)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		msg := strings.TrimSpace(string(snippet))
		if msg != "" {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	return nil
}

func (h *httpTransport) call(ctx context.Context, method string, params any, resultOut any) error {
	if h.isClosed() {
		return errors.New("MCP client closed")
	}
	id := h.nextID.Add(1)
	payload, err := json.Marshal(jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      &id,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return err
	}
	req, err := h.newRequest(ctx, http.MethodPost, bytes.NewReader(payload), true)
	if err != nil {
		return err
	}
	resp, err := h.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	h.captureSessionID(resp)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		msg := strings.TrimSpace(string(snippet))
		if msg != "" {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if strings.EqualFold(mediaType, "text/event-stream") {
		rpcResp, err := readSSEJSONRPCResponse(resp.Body, id, maxMcpMessageBytes)
		if err != nil {
			return err
		}
		return decodeJSONRPCResult(method, rpcResp, resultOut)
	}

	raw, err := readBoundedBody(resp.Body, maxMcpMessageBytes)
	if err != nil {
		return err
	}
	rpcResp, ok, err := matchJSONRPCResponse(raw, id)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("missing JSON-RPC response for id %d", id)
	}
	return decodeJSONRPCResult(method, rpcResp, resultOut)
}

func (h *httpTransport) Close() error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	sid := h.sessionID
	h.mu.Unlock()

	if sid != "" {
		ctx, cancel := context.WithTimeout(context.Background(), mcpStopGrace)
		if req, err := h.newRequest(ctx, http.MethodDelete, nil, false); err == nil {
			if resp, err := h.httpClient.Do(req); err == nil {
				_ = resp.Body.Close()
			}
		}
		cancel()
	}
	h.httpClient.CloseIdleConnections()
	return nil
}

func readBoundedBody(r io.Reader, limit int) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("MCP HTTP response exceeded %d bytes", limit)
	}
	return data, nil
}

func matchJSONRPCResponse(raw []byte, targetID int64) (jsonRPCResponse, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return jsonRPCResponse{}, false, nil
	}
	if trimmed[0] == '[' {
		var batch []jsonRPCResponse
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			return jsonRPCResponse{}, false, fmt.Errorf("decode JSON-RPC batch: %w", err)
		}
		for _, item := range batch {
			if responseMatchesID(item, targetID) {
				return item, true, nil
			}
		}
		return jsonRPCResponse{}, false, nil
	}
	var resp jsonRPCResponse
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return jsonRPCResponse{}, false, fmt.Errorf("decode JSON-RPC response: %w", err)
	}
	if !responseMatchesID(resp, targetID) {
		return jsonRPCResponse{}, false, nil
	}
	return resp, true, nil
}

func responseMatchesID(resp jsonRPCResponse, targetID int64) bool {
	idRaw := bytes.TrimSpace(resp.ID)
	if len(idRaw) == 0 || bytes.Equal(idRaw, []byte("null")) {
		return false
	}
	var id int64
	if err := json.Unmarshal(idRaw, &id); err != nil {
		return false
	}
	return id == targetID
}

func readSSEJSONRPCResponse(body io.Reader, targetID int64, limit int) (jsonRPCResponse, error) {
	reader := bufio.NewReaderSize(body, 64*1024)
	totalBytes := 0
	var dataLines []string

	flushEvent := func() (jsonRPCResponse, bool, error) {
		if len(dataLines) == 0 {
			return jsonRPCResponse{}, false, nil
		}
		payload := strings.Join(dataLines, "\n")
		dataLines = dataLines[:0]
		return matchJSONRPCResponse([]byte(payload), targetID)
	}

	for {
		lineBytes, err := readBoundedLine(reader, limit-totalBytes)
		if err != nil && !errors.Is(err, io.EOF) {
			return jsonRPCResponse{}, err
		}
		totalBytes += len(lineBytes)
		if totalBytes > limit {
			return jsonRPCResponse{}, fmt.Errorf("MCP SSE stream exceeded %d bytes", limit)
		}

		if len(lineBytes) > 0 {
			line := strings.TrimRight(string(lineBytes), "\r\n")
			if line == "" {
				resp, ok, matchErr := flushEvent()
				if matchErr != nil {
					return jsonRPCResponse{}, matchErr
				}
				if ok {
					return resp, nil
				}
			} else if !strings.HasPrefix(line, ":") {
				field, value, hasColon := strings.Cut(line, ":")
				if hasColon && strings.HasPrefix(value, " ") {
					value = value[1:]
				}
				if field == "data" {
					dataLines = append(dataLines, value)
				}
			}
		}

		if errors.Is(err, io.EOF) {
			resp, ok, matchErr := flushEvent()
			if matchErr != nil {
				return jsonRPCResponse{}, matchErr
			}
			if ok {
				return resp, nil
			}
			return jsonRPCResponse{}, fmt.Errorf("SSE stream ended without response for id %d", targetID)
		}
	}
}
