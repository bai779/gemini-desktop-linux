package connector

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gemini-connector/internal/cua"
	"gemini-connector/internal/ipc"
	"gemini-connector/internal/proto"
	"gemini-connector/internal/rpc"
	"gemini-connector/internal/tools"
)

// Options configures the Gemini Connector daemon.
type Options struct {
	SessionPipe                   string
	ParentPID                     int
	Env                           string
	ServerOverride                string
	Insecure                      bool
	AccessToken                   string
	AccountKey                    string
	DevSignIn                     string
	DeviceID                      string
	DeviceName                    string
	SessionRoutingKeys            []string
	WorkingDirs                   []string
	StateDir                      string
	McpConfigPath                 string
	EnableRemoteCommand           bool
	EnablePythonTool              bool
	EnableBrowserTools            bool
	EnableBrowserScriptTools      bool
	EnableComputerUse             bool
	BrowserCDPURL                 string
	NetworkPolicy                 proto.NetworkAccessPolicy
	EnableNetworkAccessAllowChat  bool
	EnableVMCoexistence           bool
	RegisterOnly                  bool
	ToolLogDetail                 string
	Logger                        *log.Logger
}

// App ties together IPC, Auth, FolderStore, Tools, DeviceRegistrar, and SessionManager.
type App struct {
	opts       Options
	log        *log.Logger
	stateDir   string
	deviceName string

	devMu    sync.Mutex
	deviceID string

	policyMu         sync.Mutex
	lastPolicy       tools.SandboxPolicy
	lastSandboxAvail bool
	localFSEnabled   atomic.Bool
	computerUseFlag  atomic.Bool

	cuaMu            sync.Mutex
	cuaBackend       cua.Backend
	cuaDispatcher    *cua.Dispatcher
	cuaBackendAvail  bool
	cuaBackendProbed bool
	cuaBackendName   string
	cuaActiveCount   int
	cuaActiveChat    string
	cuaNextSeq       uint64
	cuaCancels       map[uint64]context.CancelFunc
	lastCuaEffective bool
	cuaFactory       func(cua.BackendConfig) (cua.Backend, error)
	cuaProbe         func(cua.BackendConfig) (bool, string)

	folders       *tools.FolderStore
	sandbox       *tools.Sandbox
	sandboxPolicy *tools.SandboxPolicyStore
	mcp           *tools.McpManager
	browser       *tools.BrowserManager
	skills        *tools.SkillManager
	attachments   *tools.AttachmentManager
	drive         *tools.DriveManager
	dispatcher    *tools.Dispatcher
	tokens     *TokenSink
	rpcClient  *rpc.Client
	registrar  *DeviceRegistrar
	sessions   *SessionManager
	monitor    *EnvironmentMonitor
	ipcServer  *ipc.Server
}

// NewApp constructs and initializes an App according to opts.
func NewApp(opts Options) (*App, error) {
	logger := opts.Logger
	if logger == nil {
		logger = log.Default()
	}

	stateDir := strings.TrimSpace(opts.StateDir)
	if stateDir == "" {
		var err error
		stateDir, err = tools.DefaultStateBaseDir()
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create state dir: %w", err)
	}

	devName := strings.TrimSpace(opts.DeviceName)
	if devName == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			devName = h
		} else {
			devName = "linux-desktop"
		}
	}

	policyPath := ""
	if strings.TrimSpace(opts.StateDir) != "" {
		policyPath = filepath.Join(stateDir, "sandbox.json")
	}
	policyStore, err := tools.NewSandboxPolicyStore(policyPath)
	if err != nil {
		return nil, err
	}

	app := &App{
		opts:          opts,
		log:           logger,
		stateDir:      stateDir,
		deviceName:    devName,
		deviceID:      strings.TrimSpace(opts.DeviceID),
		sandbox:       tools.NewSandbox(),
		sandboxPolicy: policyStore,
		tokens:        NewTokenSink(logger),
	}
	app.sandbox.SetPolicy(policyStore)
	app.lastPolicy = policyStore.Policy()
	app.lastSandboxAvail = app.sandbox.EffectiveAvailable()
	app.localFSEnabled.Store(true)
	app.cuaFactory = cua.NewLinuxBackend
	app.cuaProbe = cua.ProbeBackendAvailability
	if opts.EnableComputerUse {
		app.computerUseFlag.Store(true)
	}
	app.lastCuaEffective = app.cuaEffectiveEnabled()

	var ipcSrv *ipc.Server
	var reg *DeviceRegistrar
	var sessMgr *SessionManager

	folders, err := tools.NewFolderStore(stateDir, opts.WorkingDirs, func(affectedChats []string) {
		if ipcSrv != nil {
			if len(affectedChats) == 0 {
				ipcSrv.NotifyFoldersChanged("")
			} else {
				for _, ch := range affectedChats {
					ipcSrv.NotifyFoldersChanged(ch)
				}
			}
		}
		if reg != nil {
			reg.Trigger("folders_changed")
		}
	}, app.sandbox.EffectiveAvailable)
	if err != nil {
		return nil, err
	}
	folders.SetPolicy(policyStore)
	app.folders = folders

	backupMgr := &tools.BackupManager{
		Folders: folders,
		Policy:  policyStore,
		Logger:  logger,
		OnOutcome: func(tool, outcome string, size int64) {
			if ipcSrv != nil {
				ipcSrv.NotifyBackupOutcome(tool, outcome, size)
			}
		},
	}

	app.attachments = tools.NewAttachmentManager(app.tokens, logger)

	app.mcp = tools.NewMcpManager(resolveMcpConfigPath(opts, stateDir, policyStore.UseAntigravityMcp()), logger)
	app.mcp.SetAttachments(app.attachments)

	browserCfgPath := ""
	if strings.TrimSpace(opts.StateDir) != "" {
		browserCfgPath = filepath.Join(stateDir, "browser.json")
	}
	app.browser = tools.NewBrowserManager(opts.BrowserCDPURL, opts.EnableBrowserScriptTools, browserCfgPath, logger)
	app.browser.SetPolicy(policyStore)
	app.browser.SetForceFlags(opts.EnableBrowserTools, opts.EnableBrowserScriptTools)

	skillsCacheDir := ""
	if strings.TrimSpace(opts.StateDir) != "" {
		skillsCacheDir = filepath.Join(stateDir, "skills-cache")
	}
	app.skills = tools.NewSkillManager(skillsCacheDir, app.tokens, logger)
	app.drive = tools.NewDriveManager(app.tokens, folders, backupMgr, logger)

	app.dispatcher = tools.NewDispatcher(tools.Config{
		Folders:             folders,
		Backup:              backupMgr,
		Commands:            tools.NewCommandManager(app.sandbox),
		MCP:                 app.mcp,
		Browser:             app.browser,
		Skills:              app.skills,
		Attachments:         app.attachments,
		Drive:               app.drive,
		CUA:                 appCUAExecutor{app: app},
		EnableRemoteCommand: opts.EnableRemoteCommand,
		EnablePythonTool:    opts.EnablePythonTool,
		NetworkPolicy:       opts.NetworkPolicy,
		Logger:              logger,
	})

	endpoint, err := rpc.ResolveEndpoint(opts.Env, opts.ServerOverride)
	if err != nil {
		return nil, err
	}
	rpcClient, err := rpc.NewClient(rpc.ClientConfig{
		Endpoint:      endpoint,
		Insecure:      opts.Insecure,
		TokenProvider: app.tokens,
	})
	if err != nil {
		return nil, err
	}
	app.rpcClient = rpcClient

	app.sessions = NewSessionManager(SessionManagerConfig{
		Opener:      rpcClient.ExecuteRemoteTools,
		DeviceID:    app.getDeviceID,
		AuthState:   app.tokens.State,
		OnAuthError: app.tokens.MarkInvalid,
		OnNeedToken: app.tokens.RequestRefreshIfExpired,
		OnSessionEnd: func(chatID string) {
			if app.dispatcher != nil && app.dispatcher.Commands != nil {
				app.dispatcher.Commands.TerminateChat(chatID)
			}
			if app.mcp != nil {
				app.mcp.ScheduleStopChat(chatID)
			}
			if app.browser != nil {
				app.browser.StopChat(chatID)
			}
			app.stopCUAChat(chatID)
		},
		Dispatcher:    app.dispatcher,
		Folders:       app.folders,
		ToolLogDetail: opts.ToolLogDetail,
		Logger:        logger,
	})
	sessMgr = app.sessions

	app.registrar = NewDeviceRegistrar(RegistrarConfig{
		HasDeviceID:   func() bool { return app.getDeviceID() != "" },
		HasValidToken: app.tokens.HasValidToken,
		RegisterFn:    app.registerDeviceOnce,
		OnRegistered: func(reason string) {
			if reason == "capabilities_changed" && sessMgr != nil {
				sessMgr.ReconnectAll(reason)
			}
		},
		OnAuthError:   app.tokens.MarkInvalid,
		OnNeedToken:   app.tokens.RequestRefreshIfExpired,
		Logger:        logger,
	})
	reg = app.registrar

	app.monitor = NewEnvironmentMonitor(MonitorConfig{
		OnEnvChange: app.handleEnvChange,
		Logger:      logger,
	})

	// Wire token sink callbacks after registrar/sessions exist.
	app.tokens.SetCallbacks(
		func() {
			if ipcSrv != nil {
				ipcSrv.NotifyTokenRequest()
			}
		},
		func(accountKey string, _ uint64) {
			app.stopCUA()
			app.folders.SetActiveAccount(accountKey, "")
			if app.mcp != nil {
				app.mcp.CloseAll()
			}
			app.reconcileCUA("account_switch")
			if reg != nil {
				reg.Trigger("account_switch")
			}
		},
		func(reason string) {
			if reg != nil {
				reg.Trigger(reason)
			}
		},
	)

	if opts.RegisterOnly && app.deviceID == "" {
		id, err := loadOrCreateDeviceID(filepath.Join(stateDir, "device_id"))
		if err != nil {
			return nil, err
		}
		app.deviceID = id
	}

	if !opts.RegisterOnly {
		srv, err := ipc.Listen(opts.SessionPipe, ipc.Hooks{
			Folders:      app.folders,
			SandboxAvail: app.sandbox.EffectiveAvailable,
			SandboxPolicy: func() (bool, bool) {
				p := app.sandboxPolicy.Policy()
				return p.CommandSandbox, p.RestrictFileTools
			},
			OnSetSandboxPolicy: func(commandSandbox, restrictFileTools *bool) (bool, bool, bool, error) {
				next, err := app.sandboxPolicy.Update(commandSandbox, restrictFileTools)
				if err != nil {
					return false, false, false, err
				}
				avail := app.sandbox.EffectiveAvailable()
				app.policyMu.Lock()
				restrictChanged := app.lastPolicy.RestrictFileTools != next.RestrictFileTools
				cmdChanged := app.lastPolicy.CommandSandbox != next.CommandSandbox
				availChanged := app.lastSandboxAvail != avail
				app.lastPolicy.CommandSandbox = next.CommandSandbox
				app.lastPolicy.RestrictFileTools = next.RestrictFileTools
				app.lastSandboxAvail = avail
				app.policyMu.Unlock()

				if ipcSrv != nil && (restrictChanged || cmdChanged || availChanged) {
					ipcSrv.NotifyFoldersChanged("")
				}
				if reg != nil {
					if restrictChanged {
						reg.TriggerImmediate("capabilities_changed")
					} else if cmdChanged || availChanged {
						reg.TriggerImmediate("sandbox_policy_changed")
					}
				}
				return next.CommandSandbox, next.RestrictFileTools, avail, nil
			},
			BrowserPolicy: func() (bool, bool) {
				p := app.sandboxPolicy.Policy()
				return p.BrowserTools, p.BrowserScriptTools
			},
			OnSetBrowserPolicy: func(browserTools, browserScriptTools *bool) (bool, bool, error) {
				next, err := app.sandboxPolicy.UpdateAll(nil, nil, browserTools, browserScriptTools)
				if err != nil {
					return false, false, err
				}
				app.policyMu.Lock()
				browserChanged := app.lastPolicy.BrowserTools != next.BrowserTools
				scriptsChanged := app.lastPolicy.BrowserScriptTools != next.BrowserScriptTools
				app.lastPolicy.BrowserTools = next.BrowserTools
				app.lastPolicy.BrowserScriptTools = next.BrowserScriptTools
				app.policyMu.Unlock()

				if !next.BrowserTools && app.browser != nil {
					app.browser.CloseAll()
				}
				if (browserChanged || scriptsChanged) && next.BrowserTools && app.browser != nil {
					app.browser.InvalidateProbeCache()
				}
				if (browserChanged || scriptsChanged) && reg != nil {
					reg.TriggerImmediate("capabilities_changed")
				}
				return next.BrowserTools, next.BrowserScriptTools, nil
			},
			McpPolicy: func() bool {
				return app.sandboxPolicy.UseAntigravityMcp()
			},
			OnSetMcpPolicy: func(useAntigravityMcp *bool) (bool, error) {
				next, err := app.sandboxPolicy.UpdateMcp(useAntigravityMcp)
				if err != nil {
					return false, err
				}
				app.policyMu.Lock()
				app.lastPolicy.UseAntigravityMcp = next.UseAntigravityMcp
				app.policyMu.Unlock()
				if app.mcp != nil && strings.TrimSpace(opts.McpConfigPath) == "" && strings.TrimSpace(opts.StateDir) == "" {
					app.mcp.SetConfigPath(resolveMcpConfigPath(opts, stateDir, next.UseAntigravityMcp))
				}
				return next.UseAntigravityMcp, nil
			},
			BackupPolicy: func() bool {
				return app.sandboxPolicy.FileBackupsEnabled()
			},
			OnSetBackupPolicy: func(fileBackups *bool) (bool, error) {
				next, err := app.sandboxPolicy.UpdateFileBackups(fileBackups)
				if err != nil {
					return false, err
				}
				app.policyMu.Lock()
				app.lastPolicy.FileBackups = next.FileBackups
				app.policyMu.Unlock()
				return next.FileBackups, nil
			},
			LocalFileSystemEnabled: app.localFSEnabled.Load,
			OnSetLocalFileSystemFlag: func(enabled bool) {
				prev := app.localFSEnabled.Swap(enabled)
				if prev != enabled {
					app.log.Printf("[connector] Session pipe: local_file_system_flag updated: %v -> %v", prev, enabled)
					if reg != nil {
						reg.TriggerImmediate("capabilities_changed")
					}
				}
			},
			OnSetComputerUseFlag: func(enabled bool) {
				prev := app.computerUseFlag.Swap(enabled)
				if prev != enabled {
					app.log.Printf("[connector] Session pipe: computer_use_flag updated: %v -> %v", prev, enabled)
					if !enabled && !app.opts.EnableComputerUse {
						app.stopCUA()
					}
					app.reconcileCUA("computer_use_flag")
				}
			},
			ComputerUseEnabled: func() bool {
				acct := app.folders.ActiveAccountKey()
				return app.opts.EnableComputerUse || (acct != "" && app.folders.ComputerUseEnabled(acct))
			},
			OnSetComputerUseEnabled: func(accountKey string, enabled bool) (bool, string, error) {
				if !tools.IsValidAccountKey(accountKey) || accountKey == "default" {
					return false, tools.StatusFailedAccessDenied, errors.New("missing or invalid account_key")
				}
				if enabled {
					if avail, backendName := app.probeCUABackend(); !avail {
						return false, "FAILED_UNSUPPORTED", errors.New("no Linux CUA display backend is available in this session")
					} else {
						app.log.Printf("[connector] Computer use enabled for account using backend=%s", backendName)
					}
				}
				prev := app.folders.ComputerUseEnabled(accountKey)
				status, err := app.folders.SetComputerUseEnabled(accountKey, enabled)
				if err != nil {
					return false, status, err
				}
				if !enabled {
					app.stopCUA()
				}
				app.reconcileCUA("computer_use_toggle")
				if prev != enabled && ipcSrv != nil {
					ipcSrv.NotifyFoldersChanged("")
				}
				return enabled, status, nil
			},
			CuaStatus: func() (bool, bool) {
				app.cuaMu.Lock()
				active := app.cuaActiveCount > 0
				app.cuaMu.Unlock()
				return active, app.cuaEffectiveEnabled()
			},
			OnCuaStop: func() (string, error) {
				app.stopCUA()
				return "STOPPED", nil
			},
			Logger:       logger,
			OnHello: func(deviceID string) {
				if strings.TrimSpace(deviceID) != "" {
					app.setDeviceID(deviceID)
				} else if app.getDeviceID() == "" {
					if id, err := loadOrCreateDeviceID(filepath.Join(stateDir, "device_id")); err == nil {
						app.setDeviceID(id)
					}
				}
				reg.Trigger("hello")
			},
			OnToken: func(accessToken string, expiresAtMs int64, accountKey string) {
				app.tokens.Set(accessToken, expiresAtMs, accountKey)
			},
			OnClearAccount: func(accountKey string) bool {
				activeBefore := app.folders.ActiveAccount()
				if activeBefore == accountKey {
					app.stopCUA()
				}
				app.tokens.ClearAccount(accountKey)
				sessMgr.AbortAccountAndWait(accountKey)
				if app.mcp != nil && activeBefore == accountKey {
					app.mcp.CloseAll()
				}
				ok := app.folders.ClearAccount(accountKey)
				app.reconcileCUA("clear_account")
				return ok
			},
			OnSetSessions: func(keys []string) {
				sessMgr.SetDesired(nil, keys)
			},
		})
		if err != nil {
			rpcClient.Close()
			return nil, err
		}
		ipcSrv = srv
		app.ipcServer = srv
	}

	return app, nil
}

// Run executes the connector lifecycle until ctx cancels, BYE arrives, or parent exits.
func (a *App) Run(ctx context.Context) error {
	defer a.rpcClient.Close()
	defer func() {
		if a.dispatcher != nil && a.dispatcher.Commands != nil {
			a.dispatcher.Commands.TerminateAll()
		}
		if a.mcp != nil {
			a.mcp.CloseAll()
		}
		if a.browser != nil {
			a.browser.CloseAll()
		}
		a.closeCUA()
	}()

	// Seed auth if CLI flags provided --access_token or --dev_sign_in=loopback.
	if err := a.seedCLIAuth(ctx); err != nil {
		return err
	}

	if a.opts.RegisterOnly {
		a.folders.RetryPendingPurges()
		go tools.SweepTasks(
			a.folders.TasksBaseDir(),
			time.Now(),
			tools.DefaultBackupRetention,
			tools.DefaultUnusedTaskRetention,
			a.log,
		)
		return a.registerDeviceOnce(ctx)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Run startup pending-purge retries and retention sweep immediately and repeat every 6 hours until shutdown.
	go tools.StartPeriodicSweepWithHook(
		runCtx,
		a.folders.TasksBaseDir(),
		tools.DefaultSweepInterval,
		tools.DefaultBackupRetention,
		tools.DefaultUnusedTaskRetention,
		a.log,
		a.folders.RetryPendingPurges,
	)

	if a.opts.ParentPID > 1 {
		go ipc.WatchParent(runCtx, a.opts.ParentPID, 500*time.Millisecond, func() {
			a.log.Printf("[connector] Parent process %d exited; shutting down.", a.opts.ParentPID)
			cancel()
		})
	}

	if len(a.opts.SessionRoutingKeys) > 0 {
		if a.getDeviceID() == "" {
			if id, err := loadOrCreateDeviceID(filepath.Join(a.stateDir, "device_id")); err == nil {
				a.setDeviceID(id)
			}
		}
		a.sessions.SetDesired(runCtx, a.opts.SessionRoutingKeys)
	}

	// Periodically reconcile desired sessions whenever auth/deviceID/desired set updates.
	reconcileStop := make(chan struct{})
	go func() {
		defer close(reconcileStop)
		ticker := time.NewTicker(300 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				a.sessions.Reconcile(runCtx)
			}
		}
	}()

	registrarStop := make(chan struct{})
	go func() {
		defer close(registrarStop)
		a.registrar.Run(runCtx)
	}()
	go a.monitor.Run(runCtx)

	if a.ipcServer != nil {
		a.log.Printf("[connector] Listening on UDS %s", a.ipcServer.SocketPath())
		err := a.ipcServer.Serve(runCtx)
		cancel()
		<-reconcileStop
		<-registrarStop
		a.sessions.Wait()
		return err
	}

	<-runCtx.Done()
	<-reconcileStop
	<-registrarStop
	a.sessions.Wait()
	return nil
}

func isSleepOrStallEnvChange(reason string) bool {
	return strings.Contains(reason, "clock_skew") || strings.Contains(reason, "tick_stall")
}

func (a *App) handleEnvChange(reason string) {
	a.rpcClient.Close()
	a.registrar.Trigger("env_change")
	if isSleepOrStallEnvChange(reason) {
		a.sessions.ReconnectAll("env_change")
	} else {
		a.sessions.RetryFailed("env_change")
	}
}

func (a *App) seedCLIAuth(ctx context.Context) error {
	acct := strings.TrimSpace(a.opts.AccountKey)
	if acct == "" {
		acct = "dev-account"
	}
	if tok := strings.TrimSpace(a.opts.AccessToken); tok != "" {
		a.tokens.Set(tok, time.Now().Add(time.Hour).UnixMilli(), acct)
		return nil
	}
	if strings.EqualFold(strings.TrimSpace(a.opts.DevSignIn), "loopback") {
		tok, err := RunLoopbackSignIn(ctx, a.stateDir, a.log)
		if err != nil {
			return fmt.Errorf("dev_sign_in=loopback failed: %w", err)
		}
		var expMs int64
		if !tok.Expiry.IsZero() {
			expMs = tok.Expiry.UnixMilli()
		}
		a.tokens.Set(tok.AccessToken, expMs, acct)
	}
	return nil
}

func (a *App) getDeviceID() string {
	a.devMu.Lock()
	defer a.devMu.Unlock()
	return a.deviceID
}

func (a *App) setDeviceID(id string) {
	a.devMu.Lock()
	changed := a.deviceID != id
	a.deviceID = id
	a.devMu.Unlock()
	if changed {
		a.registrar.Trigger("device_id_changed")
	}
}

func (a *App) registerDeviceOnce(ctx context.Context) error {
	devID := a.getDeviceID()
	if devID == "" {
		return fmt.Errorf("cannot register device: device_id is empty")
	}
	localFS := a.localFSEnabled.Load()
	fullFS := localFS && a.sandboxPolicy != nil && !a.sandboxPolicy.RestrictFileTools()
	pythonTool := localFS && a.opts.EnableRemoteCommand && a.opts.EnablePythonTool && tools.PythonAvailable()
	browserEnabled := a.browser != nil && a.browser.ToolsEnabled()
	browserTools := browserEnabled && a.browser.Available()
	browserScripts := browserTools && a.browser.ScriptsEnabled()
	computerUse := a.cuaEffectiveEnabled()
	caps := BuildCapabilities(a.opts.NetworkPolicy, a.opts.EnableNetworkAccessAllowChat, a.opts.EnableVMCoexistence, fullFS, pythonTool, browserTools, browserScripts, computerUse)
	if !localFS {
		caps = withoutLocalFSCapabilities(caps)
	}
	req := BuildRegisterDeviceRequest(
		devID,
		a.deviceName,
		a.folders.MountedPaths(),
		localFS && a.folders.AllowFolderSearch(),
		localFS && a.opts.EnableRemoteCommand,
		a.opts.NetworkPolicy,
		caps,
		time.Now(),
	)
	_, err := a.rpcClient.RegisterDevice(ctx, req)
	if err == nil {
		a.log.Printf("[connector] RegisterDevice capabilities: count=%d cua=%v browser=%v full_fs=%v local_fs=%v", len(caps), computerUse, browserTools, fullFS, localFS)
	}
	return err
}

func withoutLocalFSCapabilities(caps []int32) []int32 {
	out := make([]int32, 0, len(caps))
	for _, c := range caps {
		switch c {
		case proto.CapabilityCoreA, proto.CapabilityCoreB, proto.CapabilityCoreE, proto.CapabilityCoreG:
			continue
		default:
			out = append(out, c)
		}
	}
	return out
}

func resolveMcpConfigPath(opts Options, stateDir string, useAntigravity bool) string {
	if p := strings.TrimSpace(opts.McpConfigPath); p != "" {
		return p
	}
	if strings.TrimSpace(opts.StateDir) != "" {
		return filepath.Join(stateDir, "mcp_config.json")
	}
	p, err := tools.ResolveMcpConfigPath(useAntigravity)
	if err != nil {
		return ""
	}
	return p
}

func loadOrCreateDeviceID(path string) (string, error) {
	if raw, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(raw)); id != "" {
			return id, nil
		}
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	id := fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(b[0:4]),
		hex.EncodeToString(b[4:6]),
		hex.EncodeToString(b[6:8]),
		hex.EncodeToString(b[8:10]),
		hex.EncodeToString(b[10:16]),
	)
	_ = os.WriteFile(path, []byte(id+"\n"), 0o600)
	return id, nil
}

type appCUAExecutor struct {
	app *App
}

func (e appCUAExecutor) Execute(ctx context.Context, execCtx tools.ExecContext, toolName string, args map[string]any) tools.ToolResult {
	return e.app.handleHostCUAToolCall(ctx, execCtx, toolName, args)
}

func (a *App) cuaBackendConfig() cua.BackendConfig {
	return cua.BackendConfig{
		StateDir:  a.stateDir,
		ParentPID: a.opts.ParentPID,
	}
}

func (a *App) probeCUABackend() (bool, string) {
	a.cuaMu.Lock()
	if a.cuaBackend != nil {
		name := a.cuaBackendName
		a.cuaMu.Unlock()
		return true, name
	}
	if a.cuaBackendProbed {
		avail, name := a.cuaBackendAvail, a.cuaBackendName
		a.cuaMu.Unlock()
		return avail, name
	}
	probeFn := a.cuaProbe
	a.cuaMu.Unlock()

	if probeFn == nil {
		return false, ""
	}
	avail, name := probeFn(a.cuaBackendConfig())
	a.cuaMu.Lock()
	// Never permanently cache a failed probe so late-starting portals or displays recover when toggled again.
	if avail {
		a.cuaBackendProbed = true
	}
	a.cuaBackendAvail = avail
	a.cuaBackendName = name
	a.cuaMu.Unlock()
	return avail, name
}

func (a *App) cuaEffectiveEnabled() bool {
	if !a.opts.EnableComputerUse {
		if !a.computerUseFlag.Load() {
			return false
		}
		if a.folders == nil {
			return false
		}
		acct := a.folders.ActiveAccountKey()
		if acct == "" || !a.folders.ComputerUseEnabled(acct) {
			return false
		}
	}
	avail, _ := a.probeCUABackend()
	return avail
}

func (a *App) reconcileCUA(reason string) {
	eff := a.cuaEffectiveEnabled()
	a.cuaMu.Lock()
	changed := a.lastCuaEffective != eff
	a.lastCuaEffective = eff
	a.cuaMu.Unlock()
	if !eff && changed {
		a.stopCUA()
	}
	if changed && a.registrar != nil {
		a.log.Printf("[connector] CUA effective state changed (%s): %v", reason, eff)
		a.registrar.TriggerImmediate("capabilities_changed")
	}
}

func (a *App) ensureCUADispatcher() (*cua.Dispatcher, error) {
	a.cuaMu.Lock()
	if a.cuaDispatcher != nil {
		d := a.cuaDispatcher
		a.cuaMu.Unlock()
		return d, nil
	}
	factory := a.cuaFactory
	a.cuaMu.Unlock()
	if factory == nil {
		return nil, errors.New("no CUA backend factory configured")
	}
	backend, err := factory(a.cuaBackendConfig())
	if err != nil {
		return nil, err
	}
	disp := cua.NewDispatcher(backend, a.log)

	a.cuaMu.Lock()
	if a.cuaDispatcher != nil {
		existing := a.cuaDispatcher
		a.cuaMu.Unlock()
		_ = backend.Close()
		return existing, nil
	}
	a.cuaBackend = backend
	a.cuaBackendName = backend.Name()
	a.cuaBackendAvail = true
	a.cuaBackendProbed = true
	a.cuaDispatcher = disp
	a.cuaMu.Unlock()
	a.log.Printf("[connector] Initialized CUA backend=%s", backend.Name())
	return disp, nil
}

func (a *App) stopCUA() {
	a.cuaMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(a.cuaCancels))
	for seq, fn := range a.cuaCancels {
		if fn != nil {
			cancels = append(cancels, fn)
		}
		delete(a.cuaCancels, seq)
	}
	disp := a.cuaDispatcher
	wasActive := a.cuaActiveCount > 0
	a.cuaMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	if disp != nil {
		disp.ReleaseHeldKeys(context.Background())
	}
	if wasActive && a.ipcServer != nil {
		a.ipcServer.NotifyCuaStatus(false, "")
	}
}

func (a *App) stopCUAChat(chatID string) {
	a.cuaMu.Lock()
	match := chatID != "" && a.cuaActiveChat == chatID
	a.cuaMu.Unlock()
	if match {
		a.stopCUA()
	}
}

func (a *App) closeCUA() {
	a.stopCUA()
	a.cuaMu.Lock()
	backend := a.cuaBackend
	a.cuaBackend = nil
	a.cuaDispatcher = nil
	a.cuaMu.Unlock()
	if backend != nil {
		_ = backend.Close()
	}
}

func (a *App) handleHostCUAToolCall(ctx context.Context, execCtx tools.ExecContext, toolName string, args map[string]any) tools.ToolResult {
	action := cua.NormalizeToolName(toolName)
	if !a.cuaEffectiveEnabled() {
		return tools.ToolResult{Data: cua.MakeErrorStruct(action, cua.ErrCodeUnsupportedPlatform, "computer use is disabled on this device")}
	}
	activeAcct := a.folders.ActiveAccountKey()
	if execCtx.AccountKey != "" && activeAcct != "" && execCtx.AccountKey != activeAcct {
		return tools.ToolResult{Data: cua.MakeErrorStruct(action, cua.ErrCodeSecurityBlocked, "account changed during computer use call")}
	}
	disp, err := a.ensureCUADispatcher()
	if err != nil {
		return tools.ToolResult{Data: cua.MakeErrorStruct(action, cua.ErrCodeUnsupportedPlatform, err.Error())}
	}

	callCtx, cancel := context.WithCancel(ctx)
	a.cuaMu.Lock()
	a.cuaNextSeq++
	seq := a.cuaNextSeq
	if a.cuaCancels == nil {
		a.cuaCancels = make(map[uint64]context.CancelFunc)
	}
	a.cuaCancels[seq] = cancel
	a.cuaActiveCount++
	a.cuaActiveChat = execCtx.ChatID
	a.cuaMu.Unlock()
	if a.ipcServer != nil {
		a.ipcServer.NotifyCuaStatus(true, execCtx.ChatID)
	}

	defer func() {
		cancel()
		var notifyIdle bool
		a.cuaMu.Lock()
		delete(a.cuaCancels, seq)
		a.cuaActiveCount--
		if a.cuaActiveCount <= 0 {
			a.cuaActiveCount = 0
			a.cuaActiveChat = ""
			notifyIdle = true
		}
		a.cuaMu.Unlock()
		if notifyIdle && a.ipcServer != nil {
			a.ipcServer.NotifyCuaStatus(false, "")
		}
	}()

	data := disp.Execute(callCtx, toolName, args)
	return tools.ToolResult{Data: data}
}
