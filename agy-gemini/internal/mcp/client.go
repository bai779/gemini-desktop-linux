package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agy-gemini/internal/tools"
)

const (
	maxMCPConfigBytes = 1 << 20 // 1 MiB
	mcpProtocolVer    = "2024-11-05"
)

// MCPToolSpec describes one tool exposed by an MCP server.
type MCPToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

// MCPServer is a local MCP backend (stdio subprocess, loopback HTTP, or bundled Go server).
type MCPServer interface {
	Name() string
	ListTools(ctx context.Context) ([]MCPToolSpec, error)
	CallTool(ctx context.Context, ectx *tools.ExecContext, name string, args map[string]any) tools.ToolResult
	Close() error
}

// BundledServerInfo summarizes a bundled server for DesktopDeviceContext reporting.
type BundledServerInfo struct {
	ServerID        string              `json:"server_id"`
	ManifestVersion string              `json:"manifest_version"`
	Tools           []BundledToolDigest `json:"tools"`
}

// BundledToolDigest holds a tool name and canonical SHA-256 schema hash.
type BundledToolDigest struct {
	Name       string `json:"name"`
	SchemaHash string `json:"schema_hash"`
}

// --- JSON-RPC 2.0 wire structs ---

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      uint64 `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("mcp rpc error %d: %s", e.Code, e.Message)
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// --- StdioMCPClient ---

// StdioServerConfig configures a stdio JSON-RPC 2.0 MCP server process.
type StdioServerConfig struct {
	Name    string
	Command string
	Args    []string
	Env     map[string]string
	Dir     string
}

// StdioMCPClient connects to a local stdio JSON-RPC 2.0 MCP server.
type StdioMCPClient struct {
	cfg StdioServerConfig

	mu          sync.Mutex
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	started     bool
	initialized bool
	closed      bool
	nextID      atomic.Uint64
	pending     map[uint64]chan rpcResponse
	readErr     error
	done        chan struct{}
}

// NewStdioMCPClient creates a lazy stdio MCP client (process starts on first call or Connect).
func NewStdioMCPClient(cfg StdioServerConfig) *StdioMCPClient {
	return &StdioMCPClient{
		cfg:     cfg,
		pending: make(map[uint64]chan rpcResponse),
	}
}

func (c *StdioMCPClient) Name() string { return c.cfg.Name }

// Connect launches the stdio subprocess and performs the MCP initialize handshake.
func (c *StdioMCPClient) Connect(ctx context.Context) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("stdio mcp client is closed")
	}
	if c.initialized {
		c.mu.Unlock()
		return nil
	}
	if !c.started {
		if c.cfg.Command == "" {
			c.mu.Unlock()
			return errors.New("stdio mcp server command is empty")
		}
		cmd := exec.Command(c.cfg.Command, c.cfg.Args...)
		if c.cfg.Dir != "" {
			cmd.Dir = c.cfg.Dir
		}
		env := os.Environ()
		for k, v := range c.cfg.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env

		stdin, err := cmd.StdinPipe()
		if err != nil {
			c.mu.Unlock()
			return fmt.Errorf("mcp stdio stdin pipe: %w", err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			_ = stdin.Close()
			c.mu.Unlock()
			return fmt.Errorf("mcp stdio stdout pipe: %w", err)
		}
		cmd.Stderr = io.Discard

		if err := cmd.Start(); err != nil {
			_ = stdin.Close()
			c.mu.Unlock()
			return fmt.Errorf("start mcp stdio server %s: %w", c.cfg.Name, err)
		}

		c.cmd = cmd
		c.stdin = stdin
		c.started = true
		c.done = make(chan struct{})
		go c.readLoop(stdout)
	}
	c.mu.Unlock()

	_, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": mcpProtocolVer,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "agy-gemini",
			"version": "1.0.0",
		},
	})
	if err != nil {
		return fmt.Errorf("mcp initialize %s: %w", c.cfg.Name, err)
	}
	_ = c.notify("notifications/initialized", map[string]any{})

	c.mu.Lock()
	c.initialized = true
	c.mu.Unlock()
	return nil
}

func (c *StdioMCPClient) readLoop(r io.Reader) {
	defer close(c.done)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var resp rpcResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			continue
		}
		if len(resp.ID) == 0 || string(resp.ID) == "null" {
			continue // server notification
		}
		var id uint64
		if err := json.Unmarshal(resp.ID, &id); err != nil {
			continue
		}
		c.mu.Lock()
		ch, ok := c.pending[id]
		if ok {
			delete(c.pending, id)
		}
		c.mu.Unlock()
		if ok {
			ch <- resp
		}
	}
	readErr := scanner.Err()
	if readErr == nil {
		readErr = io.EOF
	}
	c.mu.Lock()
	c.readErr = readErr
	for id, ch := range c.pending {
		delete(c.pending, id)
		ch <- rpcResponse{Error: &rpcError{Code: -32000, Message: fmt.Sprintf("mcp server closed: %v", readErr)}}
	}
	c.mu.Unlock()
}

func (c *StdioMCPClient) notify(method string, params any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stdin == nil || c.closed {
		return errors.New("stdio mcp client not connected")
	}
	payload, err := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	_, err = c.stdin.Write(payload)
	return err
}

func (c *StdioMCPClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	ch := make(chan rpcResponse, 1)

	payload, err := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return nil, err
	}
	payload = append(payload, '\n')

	c.mu.Lock()
	if c.stdin == nil || c.closed {
		c.mu.Unlock()
		return nil, errors.New("stdio mcp client not connected")
	}
	c.pending[id] = ch
	_, writeErr := c.stdin.Write(payload)
	if writeErr != nil {
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, writeErr
	}
	c.mu.Unlock()

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (c *StdioMCPClient) ListTools(ctx context.Context) ([]MCPToolSpec, error) {
	if err := c.Connect(ctx); err != nil {
		return nil, err
	}
	raw, err := c.call(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var res struct {
		Tools []MCPToolSpec `json:"tools"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("parse mcp tools/list: %w", err)
	}
	return res.Tools, nil
}

func (c *StdioMCPClient) CallTool(ctx context.Context, _ *tools.ExecContext, name string, args map[string]any) tools.ToolResult {
	if err := c.Connect(ctx); err != nil {
		return tools.ErrorResult(err.Error())
	}
	if args == nil {
		args = map[string]any{}
	}
	raw, err := c.call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	return decodeMCPCallResult(raw)
}

func (c *StdioMCPClient) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	stdin := c.stdin
	cmd := c.cmd
	done := c.done
	c.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd != nil && cmd.Process != nil {
		waitCh := make(chan error, 1)
		go func() {
			waitCh <- cmd.Wait()
		}()
		select {
		case <-waitCh:
		case <-time.After(500 * time.Millisecond):
			_ = cmd.Process.Kill()
			<-waitCh
		}
	}
	if done != nil {
		<-done
	}
	return nil
}

// --- Loopback HTTPMCPClient ---

// HTTPServerConfig configures a loopback-only JSON-RPC 2.0 HTTP MCP server.
type HTTPServerConfig struct {
	Name    string
	URL     string
	Headers map[string]string
}

// HTTPMCPClient speaks JSON-RPC 2.0 to a loopback-only HTTP MCP server.
type HTTPMCPClient struct {
	cfg    HTTPServerConfig
	client *http.Client
	nextID atomic.Uint64
}

// IsLoopbackURL validates that rawURL uses http(s) and targets localhost / 127.0.0.1 / ::1.
func IsLoopbackURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid url %q: %w", rawURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("unsupported mcp url scheme %q", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("mcp url host is empty")
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("non-loopback mcp http endpoint rejected: %s", host)
}

// NewHTTPMCPClient creates a loopback-only HTTP MCP client.
func NewHTTPMCPClient(cfg HTTPServerConfig) (*HTTPMCPClient, error) {
	if err := IsLoopbackURL(cfg.URL); err != nil {
		return nil, err
	}
	return &HTTPMCPClient{
		cfg:    cfg,
		client: &http.Client{Timeout: 30 * time.Second},
	}, nil
}

func (c *HTTPMCPClient) Name() string { return c.cfg.Name }

func (c *HTTPMCPClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := IsLoopbackURL(c.cfg.URL); err != nil {
		return nil, err
	}
	reqBody, err := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      c.nextID.Add(1),
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range c.cfg.Headers {
		req.Header.Set(k, v)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp http %s returned status %d: %s", c.cfg.Name, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	jsonPayload := bytes.TrimSpace(body)
	if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		// Extract the last SSE data: line.
		for _, line := range bytes.Split(body, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if bytes.HasPrefix(line, []byte("data:")) {
				jsonPayload = bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
			}
		}
	}

	var rpcResp rpcResponse
	if err := json.Unmarshal(jsonPayload, &rpcResp); err != nil {
		return nil, fmt.Errorf("parse mcp http response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, rpcResp.Error
	}
	return rpcResp.Result, nil
}

func (c *HTTPMCPClient) ListTools(ctx context.Context) ([]MCPToolSpec, error) {
	raw, err := c.call(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var res struct {
		Tools []MCPToolSpec `json:"tools"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Tools, nil
}

func (c *HTTPMCPClient) CallTool(ctx context.Context, _ *tools.ExecContext, name string, args map[string]any) tools.ToolResult {
	if args == nil {
		args = map[string]any{}
	}
	raw, err := c.call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	return decodeMCPCallResult(raw)
}

func (c *HTTPMCPClient) Close() error { return nil }

func decodeMCPCallResult(raw json.RawMessage) tools.ToolResult {
	var payload struct {
		Content           []map[string]any `json:"content"`
		StructuredContent map[string]any   `json:"structuredContent"`
		IsError           bool             `json:"isError"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return tools.OKResult(map[string]any{"raw": string(raw)})
	}

	var texts []string
	for _, block := range payload.Content {
		if t, ok := block["text"].(string); ok {
			texts = append(texts, t)
		}
	}

	if payload.IsError {
		msg := strings.Join(texts, "\n")
		if msg == "" {
			msg = string(raw)
		}
		return tools.ErrorResult(msg)
	}

	out := map[string]any{}
	if len(payload.StructuredContent) > 0 {
		for k, v := range payload.StructuredContent {
			out[k] = v
		}
	}
	if len(texts) == 1 {
		// If single text block is JSON object, unpack into output while keeping text.
		var parsed map[string]any
		if err := json.Unmarshal([]byte(texts[0]), &parsed); err == nil {
			for k, v := range parsed {
				if _, exists := out[k]; !exists {
					out[k] = v
				}
			}
		} else {
			out["text"] = texts[0]
		}
	} else if len(texts) > 1 {
		out["text"] = strings.Join(texts, "\n")
	}
	if len(payload.Content) > 0 {
		out["content"] = payload.Content
	}
	return tools.OKResult(out)
}

// --- MCP Config & Registry ---

type mcpConfigFile struct {
	MCPServers map[string]mcpConfigEntry `json:"mcpServers"`
}

type mcpConfigEntry struct {
	Command  string            `json:"command,omitempty"`
	Args     []string          `json:"args,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	Dir      string            `json:"cwd,omitempty"`
	URL      string            `json:"url,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Disabled bool              `json:"disabled,omitempty"`
}

// DefaultMCPConfigPath returns ~/.gemini/config/mcp_config.json.
func DefaultMCPConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".", ".gemini", "config", "mcp_config.json")
	}
	return filepath.Join(home, ".gemini", "config", "mcp_config.json")
}

// Registry manages bundled and user-configured MCP servers and exposes list_mcp/execute_mcp.
type Registry struct {
	mu      sync.RWMutex
	servers map[string]MCPServer
	bundled map[string]bool
}

// NewRegistry creates an empty MCP Registry.
func NewRegistry() *Registry {
	return &Registry{
		servers: make(map[string]MCPServer),
		bundled: make(map[string]bool),
	}
}

// RegisterServer adds an MCPServer to the registry.
func (r *Registry) RegisterServer(srv MCPServer, isBundled bool) {
	if srv == nil || srv.Name() == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.servers[srv.Name()] = srv
	if isBundled {
		r.bundled[srv.Name()] = true
	}
}

// LoadConfigFile loads user MCP servers from configPath (enforcing <= 1 MiB size cap and loopback-only HTTP).
func (r *Registry) LoadConfigFile(configPath string) error {
	if configPath == "" {
		configPath = DefaultMCPConfigPath()
	}
	fi, err := os.Stat(configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if fi.Size() > maxMCPConfigBytes {
		return fmt.Errorf("mcp config %s exceeds 1 MiB limit (%d bytes)", configPath, fi.Size())
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	var cfg mcpConfigFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("parse mcp config %s: %w", configPath, err)
	}
	for name, entry := range cfg.MCPServers {
		if entry.Disabled || name == "" {
			continue
		}
		if entry.URL != "" {
			client, err := NewHTTPMCPClient(HTTPServerConfig{
				Name:    name,
				URL:     entry.URL,
				Headers: entry.Headers,
			})
			if err != nil {
				return fmt.Errorf("mcp server %q: %w", name, err)
			}
			r.RegisterServer(client, false)
		} else if entry.Command != "" {
			client := NewStdioMCPClient(StdioServerConfig{
				Name:    name,
				Command: entry.Command,
				Args:    entry.Args,
				Env:     entry.Env,
				Dir:     entry.Dir,
			})
			r.RegisterServer(client, false)
		}
	}
	return nil
}

// Server returns a registered MCPServer by name.
func (r *Registry) Server(name string) (MCPServer, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.servers[name]
	return s, ok
}

// ServerNames returns all registered server names sorted alphabetically.
func (r *Registry) ServerNames() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.servers))
	for name := range r.servers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Close closes all registered MCP servers.
func (r *Registry) Close() error {
	r.mu.RLock()
	list := make([]MCPServer, 0, len(r.servers))
	for _, s := range r.servers {
		list = append(list, s)
	}
	r.mu.RUnlock()
	var firstErr error
	for _, s := range list {
		if err := s.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// BundledMetadata computes DesktopDeviceContext metadata (with SHA-256 schema hashes) for bundled servers.
func (r *Registry) BundledMetadata(ctx context.Context) []BundledServerInfo {
	r.mu.RLock()
	var names []string
	for name, isBundled := range r.bundled {
		if isBundled {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	servers := make([]MCPServer, 0, len(names))
	for _, n := range names {
		if s, ok := r.servers[n]; ok {
			servers = append(servers, s)
		}
	}
	r.mu.RUnlock()

	out := make([]BundledServerInfo, 0, len(servers))
	for _, s := range servers {
		toolSpecs, err := s.ListTools(ctx)
		if err != nil {
			continue
		}
		digests := make([]BundledToolDigest, 0, len(toolSpecs))
		for _, ts := range toolSpecs {
			b, _ := json.Marshal(ts.InputSchema)
			sum := sha256.Sum256(b)
			digests = append(digests, BundledToolDigest{
				Name:       ts.Name,
				SchemaHash: hex.EncodeToString(sum[:]),
			})
		}
		out = append(out, BundledServerInfo{
			ServerID:        s.Name(),
			ManifestVersion: "1.0",
			Tools:           digests,
		})
	}
	return out
}

// RegisterInto exposes list_mcp and execute_mcp into a tools.Registry.
func (r *Registry) RegisterInto(reg *tools.Registry) {
	if reg == nil {
		return
	}
	reg.Register(tools.ToolSpec{
		Group:       "device_tools_agent",
		Name:        "list_mcp",
		Description: "List all available local and bundled MCP servers and their tools.",
		ReadOnly:    true,
		Gate:        "always",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"server": map[string]any{
					"type":        "string",
					"description": "Optional MCP server name filter.",
				},
			},
		},
	}, r.handleListMCP)

	reg.Register(tools.ToolSpec{
		Group:       "device_tools_agent",
		Name:        "execute_mcp",
		Description: "Execute a tool on a local or bundled MCP server.",
		ReadOnly:    false,
		Gate:        "always",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"server": map[string]any{
					"type":        "string",
					"description": "MCP server name (e.g. git, obsidian, blender, or configured server name).",
				},
				"tool": map[string]any{
					"type":        "string",
					"description": "Tool name exposed by the MCP server.",
				},
				"arguments": map[string]any{
					"type":        "object",
					"description": "JSON object of arguments for the MCP tool.",
				},
			},
			"required": []any{"server", "tool"},
		},
	}, r.handleExecuteMCP)
}

func (r *Registry) handleListMCP(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	filter := strings.TrimSpace(tools.ArgString(args, "server", ""))
	if filter == "" {
		filter = strings.TrimSpace(tools.ArgString(args, "server_name", ""))
	}

	names := r.ServerNames()
	serversOut := make([]map[string]any, 0, len(names))
	for _, name := range names {
		if filter != "" && name != filter {
			continue
		}
		srv, ok := r.Server(name)
		if !ok {
			continue
		}
		specs, err := srv.ListTools(ctx)
		entry := map[string]any{
			"server": name,
		}
		if err != nil {
			entry["error"] = err.Error()
			entry["tools"] = []MCPToolSpec{}
		} else {
			entry["tools"] = specs
			entry["tool_count"] = len(specs)
		}
		serversOut = append(serversOut, entry)
	}
	return tools.OKResult(map[string]any{
		"servers": serversOut,
		"count":   len(serversOut),
	})
}

func (r *Registry) handleExecuteMCP(ctx context.Context, ectx *tools.ExecContext, args map[string]any) tools.ToolResult {
	serverName := strings.TrimSpace(tools.ArgString(args, "server", ""))
	if serverName == "" {
		serverName = strings.TrimSpace(tools.ArgString(args, "server_name", ""))
	}
	toolName := strings.TrimSpace(tools.ArgString(args, "tool", ""))
	if toolName == "" {
		toolName = strings.TrimSpace(tools.ArgString(args, "tool_name", ""))
	}
	if serverName == "" || toolName == "" {
		return tools.ErrorResult("server and tool are required")
	}

	srv, ok := r.Server(serverName)
	if !ok {
		return tools.ErrorfResult("unknown mcp server: %s", serverName)
	}

	var toolArgs map[string]any
	if raw, exists := args["arguments"]; exists && raw != nil {
		if m, ok := raw.(map[string]any); ok {
			toolArgs = m
		} else if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
			_ = json.Unmarshal([]byte(s), &toolArgs)
		}
	} else if raw, exists := args["args"]; exists && raw != nil {
		if m, ok := raw.(map[string]any); ok {
			toolArgs = m
		}
	}
	if toolArgs == nil {
		toolArgs = map[string]any{}
	}

	return srv.CallTool(ctx, ectx, toolName, toolArgs)
}
