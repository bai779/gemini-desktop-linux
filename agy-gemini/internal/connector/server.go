package connector

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agy-gemini/internal/browser"
	"agy-gemini/internal/cua"
	"agy-gemini/internal/mcp"
	"agy-gemini/internal/proto"
	"agy-gemini/internal/rpc"
	"agy-gemini/internal/tools"
	"agy-gemini/internal/workspace"
)

// Config configures a Connector Server instance.
type Config struct {
	ListenAddr   string // default "127.0.0.1:0"
	BearerToken  string // random 32-byte hex if empty
	DeviceID     string // deterministic machine-id UUIDv5 or random UUID if empty
	DeviceName   string // hostname if empty
	AccountEmail string
	Endpoint     string // default rpc.DefaultEndpoint
	MockCloud    bool
	NoRegister   bool
	FoldersFile  string // default tools.DefaultConnectedFoldersPath()
	MCPConfig    string // default mcp.DefaultMCPConfigPath()
	SkillsDir    string // default tools.DefaultSkillsDir()
	AgentHome    string // default tools.DefaultAgentHome()
	WorkspaceDir string // default tools.DefaultWorkspaceDir()
	UserHome     string // optional override for folder store (testing)

	TokenProvider rpc.TokenProvider
	RPCClient     *rpc.Client          // optional pre-built client (testing)
	MockServer    *rpc.MockCloudServer // optional external mock server (testing)
	Sandbox       *tools.SandboxRunner // optional sandbox runner
	CUABackend    cua.Backend          // optional CUA backend (defaults to Linux backend)
	BrowserConfig *browser.Config      // optional browser CDP config
	WorkspaceCfg  workspace.Config     // optional Drive config
}

// ReadyMessage is the newline-delimited stdout handshake defined in CONTRACT.md.
type ReadyMessage struct {
	Type      string `json:"type"`
	URL       string `json:"url"`
	Token     string `json:"token"`
	DeviceID  string `json:"deviceId"`
	MockCloud bool   `json:"mockCloud"`
}

// StatusResponse matches GET /api/v1/status and SSE status_changed in CONTRACT.md.
type StatusResponse struct {
	Connected         bool   `json:"connected"`
	DeviceID          string `json:"deviceId"`
	AccountEmail      string `json:"accountEmail"`
	MockCloud         bool   `json:"mockCloud"`
	SandboxAvailable  bool   `json:"sandboxAvailable"`
	AllowFolderSearch bool   `json:"allowFolderSearch"`
	ToolCount         int    `json:"toolCount"`
}

// Server is the local loopback HTTP/SSE daemon + cloud gRPC orchestrator + tool runner.
type Server struct {
	cfg          Config
	token        string
	deviceID     string
	deviceName   string
	accountEmail string
	mcpCfgPath   string
	agentHome    string
	workspaceDir string

	ln      net.Listener
	httpSrv *http.Server
	url     string

	rpcClient     *rpc.Client
	mockCloud     *rpc.MockCloudServer
	ownsMockCloud bool

	folders   *tools.ConnectedFolderStore
	sandbox   *tools.SandboxRunner
	registry  *tools.Registry
	coreTools *tools.CoreToolset
	mcpReg    *mcp.Registry
	browserSv *browser.Service
	cuaSv     *cua.Service
	wsSv      *workspace.Service

	sse       *SSEHub
	approvals *ApprovalManager

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// Folder per-chat attachments (in addition to ConnectedFolderStore global/conversation state).
	folderMu       sync.RWMutex
	attachedByChat map[string]map[string]bool

	// Active remote tool sessions keyed by conversationId.
	rtMu           sync.Mutex
	remoteSessions map[string]*remoteToolSession

	// Task & schedule & MCP metadata stores.
	taskSeq   atomic.Uint64
	msgSeq    atomic.Uint64
	eventSeq  atomic.Uint64
	schedSeq  atomic.Uint64
	taskMu    sync.RWMutex
	tasks     map[string]*taskRecord
	taskByConv map[string]string
	deletedTasks map[string]bool
	taskCancels  map[string]context.CancelFunc

	schedMu          sync.RWMutex
	schedules        map[string]*ScheduleItem
	deletedSchedules map[string]bool
	localSchedJobs   map[string]string // scheduleId -> tools.Scheduler job ID

	mcpMetaMu sync.RWMutex
	mcpMeta   map[string]mcpServerConfigMeta

	regMu          sync.RWMutex
	registered     bool
	sandboxAvail   bool
	closeOnce      sync.Once
}

type mcpServerConfigMeta struct {
	Name    string            `json:"name"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Enabled bool              `json:"enabled"`
	Bundled bool              `json:"bundled"`
	Error   string            `json:"error,omitempty"`
}

// New constructs a Server with all Phase-1 tool packages, MCP servers, and RPC client wired up.
func New(cfg Config) (*Server, error) {
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "127.0.0.1:0"
	}
	if cfg.BearerToken == "" {
		cfg.BearerToken = randomHex(32)
	}
	if cfg.DeviceID == "" {
		cfg.DeviceID = ResolveDeviceID()
	}
	if cfg.DeviceName == "" {
		if host, err := os.Hostname(); err == nil && host != "" {
			cfg.DeviceName = host
		} else {
			cfg.DeviceName = "Linux Desktop"
		}
	}
	if cfg.FoldersFile == "" {
		cfg.FoldersFile = tools.DefaultConnectedFoldersPath()
	}
	if cfg.MCPConfig == "" {
		cfg.MCPConfig = mcp.DefaultMCPConfigPath()
	}
	if cfg.SkillsDir == "" {
		cfg.SkillsDir = tools.DefaultSkillsDir()
	}
	if cfg.AgentHome == "" {
		cfg.AgentHome = tools.DefaultAgentHome()
	}
	if cfg.WorkspaceDir == "" {
		cfg.WorkspaceDir = tools.DefaultWorkspaceDir()
	}

	var folders *tools.ConnectedFolderStore
	var err error
	if cfg.UserHome != "" {
		folders, err = tools.NewConnectedFolderStoreWithHome(cfg.FoldersFile, cfg.UserHome)
	} else {
		folders, err = tools.NewConnectedFolderStore(cfg.FoldersFile)
	}
	if err != nil {
		return nil, fmt.Errorf("init connected folders: %w", err)
	}

	sandbox := cfg.Sandbox
	if sandbox == nil {
		sandbox = tools.NewSandboxRunner()
	}

	ctx, cancel := context.WithCancel(context.Background())

	s := &Server{
		cfg:              cfg,
		token:            cfg.BearerToken,
		deviceID:         cfg.DeviceID,
		deviceName:       cfg.DeviceName,
		accountEmail:     cfg.AccountEmail,
		mcpCfgPath:       cfg.MCPConfig,
		agentHome:        cfg.AgentHome,
		workspaceDir:     cfg.WorkspaceDir,
		folders:          folders,
		sandbox:          sandbox,
		registry:         tools.NewRegistry(),
		mcpReg:           mcp.NewRegistry(),
		sse:              NewSSEHub(),
		ctx:              ctx,
		cancel:           cancel,
		attachedByChat:   make(map[string]map[string]bool),
		remoteSessions:   make(map[string]*remoteToolSession),
		tasks:            make(map[string]*taskRecord),
		taskByConv:       make(map[string]string),
		deletedTasks:     make(map[string]bool),
		taskCancels:      make(map[string]context.CancelFunc),
		schedules:        make(map[string]*ScheduleItem),
		deletedSchedules: make(map[string]bool),
		localSchedJobs:   make(map[string]string),
		mcpMeta:          make(map[string]mcpServerConfigMeta),
	}

	s.approvals = NewApprovalManager(s.sse, s.onTaskPendingApprovalsChanged)

	// 1. Register CoreToolset (13 active device_tools + read_file + manage_task + schedule + 3 skills tools = 19 tools)
	s.coreTools = tools.NewCoreToolset(sandbox, cfg.SkillsDir, s.onScheduledJobTriggered)
	s.coreTools.RegisterAll(s.registry)

	// 2. Register MCP Registry (bundled git/obsidian/blender + user mcp_config.json + list_mcp/execute_mcp = 2 tools)
	s.mcpReg.RegisterServer(mcp.NewGitServer(), true)
	s.mcpReg.RegisterServer(mcp.NewObsidianServer(), true)
	s.mcpReg.RegisterServer(mcp.NewBlenderServer(""), true)
	s.mcpMeta["git"] = mcpServerConfigMeta{Name: "git", Command: "builtin:git", Enabled: true, Bundled: true}
	s.mcpMeta["obsidian"] = mcpServerConfigMeta{Name: "obsidian", Command: "builtin:obsidian", Enabled: true, Bundled: true}
	s.mcpMeta["blender"] = mcpServerConfigMeta{Name: "blender", Command: "builtin:blender", Enabled: true, Bundled: true}
	s.loadMCPConfigMeta(cfg.MCPConfig)
	if err := s.mcpReg.LoadConfigFile(cfg.MCPConfig); err != nil {
		// Record config error without failing startup.
		s.mcpMetaMu.Lock()
		s.mcpMeta["_config_error"] = mcpServerConfigMeta{Name: "_config_error", Enabled: false, Error: err.Error()}
		s.mcpMetaMu.Unlock()
	}
	s.mcpReg.RegisterInto(s.registry)

	// 3. Register Browser CDP tools (13 tools)
	bCfg := browser.DefaultConfig()
	if cfg.BrowserConfig != nil {
		bCfg = *cfg.BrowserConfig
	}
	s.browserSv = browser.NewService(bCfg)
	s.browserSv.Register(s.registry)

	// 4. Register Linux CUA tools (24 tools)
	s.cuaSv = cua.NewService(cfg.CUABackend)
	s.cuaSv.Register(s.registry)

	// 5. Register Google Drive workspace tools (3 tools)
	s.wsSv = workspace.NewService(cfg.WorkspaceCfg)
	s.wsSv.Register(s.registry)

	// 6. Wire RPC client (in-process MockCloudServer when --mock-cloud is enabled)
	if cfg.RPCClient != nil {
		s.rpcClient = cfg.RPCClient
		s.mockCloud = cfg.MockServer
	} else if cfg.MockCloud {
		if cfg.MockServer != nil {
			s.mockCloud = cfg.MockServer
		} else {
			s.mockCloud = rpc.NewMockCloudServer()
			s.ownsMockCloud = true
		}
		if s.accountEmail == "" {
			s.accountEmail = "offline@mock.local"
		}
		s.rpcClient = s.mockCloud.Client("mock-offline-token")
	} else {
		ep := cfg.Endpoint
		if ep == "" {
			ep = rpc.DefaultEndpoint
		}
		s.rpcClient = rpc.NewClient(rpc.ClientConfig{
			Endpoint:      ep,
			TokenProvider: cfg.TokenProvider,
		})
	}

	probeCtx, probeCancel := context.WithTimeout(ctx, 2*time.Second)
	s.sandboxAvail = sandbox.BwrapAvailable(probeCtx)
	probeCancel()

	return s, nil
}

// Start binds the loopback HTTP listener, performs initial RegisterDevice (unless --no-register),
// and starts serving HTTP/SSE requests.
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.cfg.ListenAddr, err)
	}
	s.ln = ln
	s.url = "http://" + ln.Addr().String()

	s.httpSrv = &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		_ = s.httpSrv.Serve(ln)
	}()

	if !s.cfg.NoRegister && s.rpcClient != nil {
		regCtx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
		if err := s.registerDevice(regCtx); err == nil {
			s.regMu.Lock()
			s.registered = true
			s.regMu.Unlock()
		}
		cancel()
	} else {
		s.regMu.Lock()
		s.registered = true
		s.regMu.Unlock()
	}

	return nil
}

// Ready returns the ReadyMessage payload for stdout readiness notification.
func (s *Server) Ready() ReadyMessage {
	return ReadyMessage{
		Type:      "ready",
		URL:       s.url,
		Token:     s.token,
		DeviceID:  s.deviceID,
		MockCloud: s.cfg.MockCloud,
	}
}

// URL returns the bound base URL (e.g., "http://127.0.0.1:43210").
func (s *Server) URL() string { return s.url }

// Token returns the active bearer token.
func (s *Server) Token() string { return s.token }

// DeviceID returns the connector's device UUID.
func (s *Server) DeviceID() string { return s.deviceID }

// MockCloudServer returns the in-process mock cloud server when running in mock mode (or nil).
func (s *Server) MockCloudServer() *rpc.MockCloudServer { return s.mockCloud }

// ToolRegistry returns the populated tools.Registry.
func (s *Server) ToolRegistry() *tools.Registry { return s.registry }

// Folders returns the ConnectedFolderStore.
func (s *Server) Folders() *tools.ConnectedFolderStore { return s.folders }

// Status constructs the current StatusResponse.
func (s *Server) Status() StatusResponse {
	s.regMu.RLock()
	reg := s.registered
	s.regMu.RUnlock()
	return StatusResponse{
		Connected:         reg || s.cfg.MockCloud || s.cfg.NoRegister,
		DeviceID:          s.deviceID,
		AccountEmail:      s.accountEmail,
		MockCloud:         s.cfg.MockCloud,
		SandboxAvailable:  s.sandboxAvail,
		AllowFolderSearch: s.folders.AllowFolderSearch(),
		ToolCount:         len(s.registry.Declarations()),
	}
}

// Close shuts down the HTTP server, SSE hub, active streams, approvals, tools, MCP, browser, and mock cloud.
func (s *Server) Close() error {
	var retErr error
	s.closeOnce.Do(func() {
		s.cancel()
		s.approvals.Close()
		s.sse.Close()
		s.closeAllRemoteSessions()
		s.cancelAllTasks()

		if s.httpSrv != nil {
			shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if err := s.httpSrv.Shutdown(shutCtx); err != nil {
				retErr = err
			}
			cancel()
		}

		s.wg.Wait()

		if s.coreTools != nil {
			s.coreTools.Close()
		}
		if s.browserSv != nil {
			s.browserSv.Close()
		}
		if s.mcpReg != nil {
			_ = s.mcpReg.Close()
		}
		if s.rpcClient != nil {
			s.rpcClient.CloseIdleConnections()
		}
		if s.ownsMockCloud && s.mockCloud != nil {
			_ = s.mockCloud.Close()
		}
	})
	return retErr
}

// buildToolDeclarations converts registered tools into proto.ToolDeclaration entries.
func (s *Server) buildToolDeclarations() []*proto.ToolDeclaration {
	specs := s.registry.Declarations()
	out := make([]*proto.ToolDeclaration, 0, len(specs))
	for _, spec := range specs {
		td := &proto.ToolDeclaration{
			Name:        spec.Name,
			Description: spec.Description,
		}
		if len(spec.InputSchema) > 0 {
			if b, err := json.Marshal(spec.InputSchema); err == nil {
				td.ParametersJSON = string(b)
			}
			if st, err := toProtoStruct(spec.InputSchema); err == nil {
				td.Parameters = st
			}
		}
		out = append(out, td)
	}
	return out
}

func (s *Server) buildDesktopDeviceContext(ctx context.Context, convID string) *proto.DesktopDeviceContext {
	folders := s.folders.List(convID)
	pbFolders := make([]*proto.ConnectedFolder, 0, len(folders))
	for _, f := range folders {
		pbFolders = append(pbFolders, &proto.ConnectedFolder{Name: f.Path})
	}
	bundled := s.mcpReg.BundledMetadata(ctx)
	pbBundled := make([]*proto.BundledMcpServer, 0, len(bundled))
	for _, b := range bundled {
		pbTools := make([]*proto.BundledMcpTool, 0, len(b.Tools))
		for _, t := range b.Tools {
			h := fnv.New32a()
			_, _ = h.Write([]byte(t.SchemaHash))
			pbTools = append(pbTools, &proto.BundledMcpTool{
				Name:       t.Name,
				SchemaHash: int32(h.Sum32()),
			})
		}
		pbBundled = append(pbBundled, &proto.BundledMcpServer{
			ServerID:        b.ServerID,
			ManifestVersion: 1,
			Tools:           pbTools,
		})
	}
	return &proto.DesktopDeviceContext{
		ConnectedFolders: pbFolders,
		Consent: &proto.Consent{
			FindFoldersConsented: s.folders.AllowFolderSearch(),
		},
		BundledMcpServers: pbBundled,
	}
}

func (s *Server) buildDesktopDeviceInfo(ctx context.Context) *proto.DesktopDeviceInfo {
	dctx := s.buildDesktopDeviceContext(ctx, "")
	var skillsPB []*proto.SkillDeclaration
	if s.coreTools != nil && s.coreTools.Skills != nil {
		if list, err := s.coreTools.Skills.List(); err == nil {
			for _, sk := range list {
				skillsPB = append(skillsPB, &proto.SkillDeclaration{
					SkillNamespace: "local",
					Name:           sk.Name,
					Description:    sk.Description,
				})
			}
		}
	}
	return &proto.DesktopDeviceInfo{
		DeviceName:          s.deviceName,
		DeviceID:            s.deviceID,
		ToolDeclarations:    s.buildToolDeclarations(),
		ConnectedFolders:    dctx.ConnectedFolders,
		EnableRemoteCommand: true,
		Consent:             dctx.Consent,
		BundledMcpServers:   dctx.BundledMcpServers,
		SkillDeclarations:   skillsPB,
		LastRegisteredTime:  proto.TimestampFromTime(time.Now().UTC()),
	}
}

func (s *Server) registerDevice(ctx context.Context) error {
	if s.rpcClient == nil || s.cfg.NoRegister {
		return nil
	}
	req := &proto.RegisterDeviceRequest{
		RequestMetadata: &proto.RequestMetadata{
			LanguageCode: "en",
			LoggingMetadata: &proto.LoggingMetadata{
				DeviceID: s.deviceID,
			},
		},
		DesktopDeviceInfo: s.buildDesktopDeviceInfo(ctx),
		TargetSurface:     3,
	}
	_, err := s.rpcClient.RegisterDevice(ctx, req)
	return err
}

func (s *Server) registerDeviceAsync() {
	if s.rpcClient == nil || s.cfg.NoRegister {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		regCtx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
		defer cancel()
		if err := s.registerDevice(regCtx); err == nil {
			s.regMu.Lock()
			s.registered = true
			s.regMu.Unlock()
		}
	}()
}

// loadMCPConfigMeta loads metadata for configured MCP servers so GET /api/v1/mcp/servers can report them.
func (s *Server) loadMCPConfigMeta(configPath string) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return
	}
	var parsed struct {
		MCPServers map[string]struct {
			Command  string            `json:"command,omitempty"`
			Args     []string          `json:"args,omitempty"`
			Env      map[string]string `json:"env,omitempty"`
			URL      string            `json:"url,omitempty"`
			Disabled bool              `json:"disabled,omitempty"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return
	}
	s.mcpMetaMu.Lock()
	defer s.mcpMetaMu.Unlock()
	for name, entry := range parsed.MCPServers {
		if name == "" {
			continue
		}
		s.mcpMeta[name] = mcpServerConfigMeta{
			Name:    name,
			Command: entry.Command,
			Args:    entry.Args,
			Env:     entry.Env,
			URL:     entry.URL,
			Enabled: !entry.Disabled,
			Bundled: false,
		}
	}
}

func (s *Server) persistMCPConfigEntry(meta mcpServerConfigMeta) error {
	if s.mcpCfgPath == "" {
		return nil
	}
	cfg := map[string]any{
		"mcpServers": map[string]any{},
	}
	if data, err := os.ReadFile(s.mcpCfgPath); err == nil {
		var existing map[string]any
		if json.Unmarshal(data, &existing) == nil && existing != nil {
			cfg = existing
		}
	}
	serversMap, ok := cfg["mcpServers"].(map[string]any)
	if !ok || serversMap == nil {
		serversMap = map[string]any{}
		cfg["mcpServers"] = serversMap
	}
	entry := map[string]any{}
	if meta.Command != "" {
		entry["command"] = meta.Command
	}
	if len(meta.Args) > 0 {
		entry["args"] = meta.Args
	}
	if len(meta.Env) > 0 {
		entry["env"] = meta.Env
	}
	if meta.URL != "" {
		entry["url"] = meta.URL
	}
	if !meta.Enabled {
		entry["disabled"] = true
	}
	serversMap[meta.Name] = entry

	if err := os.MkdirAll(filepath.Dir(s.mcpCfgPath), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", s.mcpCfgPath, os.Getpid())
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.mcpCfgPath)
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ResolveDeviceID derives the same deterministic UUIDv5 from /etc/machine-id as
// linux-desktop/gemini-desktop-linux (or falls back to a random UUIDv4).
func ResolveDeviceID() string {
	for _, p := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if data, err := os.ReadFile(p); err == nil {
			mid := strings.TrimSpace(string(data))
			if mid != "" {
				sum := sha256.Sum256([]byte("8b4e2f1a-6c3d-4a9e-9f2b-1d7c5e8a3b40:" + mid))
				var b [16]byte
				copy(b[:], sum[:16])
				b[6] = (b[6] & 0x0f) | 0x50
				b[8] = (b[8] & 0x3f) | 0x80
				return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
					b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
			}
		}
	}
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// toProtoStruct normalizes any Go map[string]any through JSON so nested slices/structs
// become standard JSON-compatible types supported by proto.StructFromMap.
func toProtoStruct(m map[string]any) (*proto.Struct, error) {
	if m == nil {
		return proto.StructFromMap(map[string]any{})
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	var norm map[string]any
	if err := json.Unmarshal(b, &norm); err != nil {
		return nil, err
	}
	return proto.StructFromMap(norm)
}

// toRobinStruct normalizes any Go map[string]any through JSON before converting to proto.RobinStruct.
func toRobinStruct(m map[string]any) (*proto.RobinStruct, error) {
	if m == nil {
		return proto.RobinStructFromMap(map[string]any{})
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	var norm map[string]any
	if err := json.Unmarshal(b, &norm); err != nil {
		return nil, err
	}
	return proto.RobinStructFromMap(norm)
}

func sortedStrings(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		if v {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func isAccessDeniedErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "prohibited") ||
		strings.Contains(msg, "traversal") ||
		strings.Contains(msg, "permission") ||
		strings.Contains(msg, "denied") ||
		errors.Is(err, os.ErrPermission)
}
