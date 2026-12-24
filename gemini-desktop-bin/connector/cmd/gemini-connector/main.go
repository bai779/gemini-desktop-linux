// Command gemini-connector runs the Linux Gemini Desktop Connector daemon.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"gemini-connector/internal/connector"
	"gemini-connector/internal/ipc"
	"gemini-connector/internal/proto"
)

// exitCodePipeInUse matches upstream 1.28.7 main.js (pipe-in-use = 64).
// Note: missing bubblewrap degrades gracefully (sandbox_available: false) rather than exiting 65.
const exitCodePipeInUse = 64

func main() {
	opts, logFile, err := parseFlags(os.Args[1:], os.Stderr)
	if logFile != nil {
		defer logFile.Close()
	}
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "gemini-connector: %v\n", err)
		os.Exit(2)
	}

	app, err := connector.NewApp(opts)
	if err != nil {
		if errors.Is(err, ipc.ErrPipeInUse) {
			opts.Logger.Printf("[connector] init failed: %v", err)
			if logFile != nil {
				_ = logFile.Close()
			}
			os.Exit(exitCodePipeInUse)
		}
		opts.Logger.Fatalf("[connector] init failed: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		opts.Logger.Fatalf("[connector] exited with error: %v", err)
	}
}

func parseFlags(args []string, errOut *os.File) (connector.Options, io.Closer, error) {
	fs := flag.NewFlagSet("gemini-connector", flag.ContinueOnError)
	if errOut != nil {
		fs.SetOutput(errOut)
	}

	sessionPipe := fs.String("session_pipe", ipc.DefaultWindowsPipe, "UDS socket path (or Windows pipe name mapped to XDG runtime socket)")
	parentPID := fs.Int("parent_pid", 0, "Parent shell PID to watch; exit when parent exits")
	envName := fs.String("env", "prod", "Target environment: prod, preprod, staging, autopush")
	serverOverride := fs.String("server", "", "Explicit gRPC server host:port override")
	insecure := fs.Bool("insecure", false, "Use unencrypted HTTP/2 (h2c) for local testing")
	accessToken := fs.String("access_token", "", "Static OAuth2 access token override")
	accountKey := fs.String("account_key", "", "Non-PII account key associated with --access_token or --dev_sign_in")
	devSignIn := fs.String("dev_sign_in", "", "Developer sign-in flow (supports 'loopback')")
	deviceID := fs.String("device_id", "", "Desktop device ID override")
	deviceName := fs.String("device_name", "", "Desktop device display name override")
	routingKeys := fs.String("session_routing_key", "", "Comma-separated conversation routing keys for standalone mode")
	workingDir := fs.String("working_dir", "", "Comma-separated default workspace directories")
	stateDir := fs.String("state_dir", "", "Override XDG data/state directory for connector persistence")
	mcpConfig := fs.String("mcp_config", "", "Path to MCP servers JSON config (overrides Antigravity/default ~/.config/gemini-desktop/mcp_config.json)")
	enableRemoteCmd := fs.Bool("enable_remote_command", true, "Allow RunCommand tool execution")
	enablePython := fs.Bool("enable_python_tool", true, "Allow RunPython tool execution and advertise capability 471 when python3 is available")
	enableBrowser := fs.Bool("enable_browser_tools", false, "Force-enable browser_* CDP tools and advertise capability 569 when reachable (default: controlled by Tasks settings)")
	enableBrowserScripts := fs.Bool("enable_browser_script_tools", false, "Force-enable browser_evaluate_script and advertise capability 570 when browser tools are active (default: controlled by Tasks settings)")
	enableComputerUse := fs.Bool("enable_computer_use", false, "Force-enable Linux Computer Use (CUA) tools and advertise capability 492 when a display backend is available")
	browserCDPURL := fs.String("browser_cdp_url", "", "Explicit Chrome/Cromite CDP HTTP or WebSocket URL override (default: auto-discover 9222/9223)")
	networkAccess := fs.String("network_access", "ask", "Command network access policy: ask, always, or never")
	allowNetForChat := fs.Bool("enable_network_access_allow_for_chat", false, "Advertise per-chat network access capability (567)")
	vmCoexistence := fs.Bool("enable_vm_coexistence", false, "Advertise VM coexistence capability (559)")
	registerOnly := fs.Bool("register_only", false, "Register device once and exit")
	toolLogDetail := fs.String("tool_log_detail", "off", "Tool call logging detail: off, names, or full")
	noPause := fs.Bool("no_pause", false, "Compatibility no-op flag")
	verbose := fs.Bool("verbose", false, "Enable verbose logging")
	_ = noPause

	if err := fs.Parse(args); err != nil {
		return connector.Options{}, nil, err
	}

	netPol, err := parseNetworkPolicy(*networkAccess)
	if err != nil {
		return connector.Options{}, nil, err
	}
	explicitToolLogFlag := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "tool_log_detail" {
			explicitToolLogFlag = true
		}
	})
	rawToolLogDetail := *toolLogDetail
	if !explicitToolLogFlag {
		if envDetail := strings.TrimSpace(os.Getenv("GEMINI_CONNECTOR_TOOL_LOG")); envDetail != "" {
			if _, envErr := parseToolLogDetail(envDetail); envErr == nil {
				rawToolLogDetail = envDetail
			}
		}
	}
	logDetail, err := parseToolLogDetail(rawToolLogDetail)
	if err != nil {
		return connector.Options{}, nil, err
	}
	if s := strings.TrimSpace(*devSignIn); s != "" && !strings.EqualFold(s, "loopback") {
		return connector.Options{}, nil, fmt.Errorf("unsupported --dev_sign_in=%q (expected 'loopback')", s)
	}

	var logWriter io.Writer = os.Stderr
	logCloser := openConnectorLogFile(*stateDir)
	if logCloser != nil {
		logWriter = io.MultiWriter(os.Stderr, logCloser)
	}
	logger := log.New(logWriter, "", log.LstdFlags|log.Lmicroseconds)
	_ = *verbose

	return connector.Options{
		SessionPipe:                  *sessionPipe,
		ParentPID:                    *parentPID,
		Env:                          *envName,
		ServerOverride:               *serverOverride,
		Insecure:                     *insecure,
		AccessToken:                  *accessToken,
		AccountKey:                   *accountKey,
		DevSignIn:                    *devSignIn,
		DeviceID:                     *deviceID,
		DeviceName:                   *deviceName,
		SessionRoutingKeys:           splitCSV(*routingKeys),
		WorkingDirs:                  splitCSV(*workingDir),
		StateDir:                     *stateDir,
		McpConfigPath:                *mcpConfig,
		EnableRemoteCommand:          *enableRemoteCmd,
		EnablePythonTool:             *enablePython,
		EnableBrowserTools:           *enableBrowser,
		EnableBrowserScriptTools:     *enableBrowserScripts,
		EnableComputerUse:            *enableComputerUse,
		BrowserCDPURL:                *browserCDPURL,
		NetworkPolicy:                netPol,
		EnableNetworkAccessAllowChat: *allowNetForChat,
		EnableVMCoexistence:          *vmCoexistence,
		RegisterOnly:                 *registerOnly,
		ToolLogDetail:                logDetail,
		Logger:                       logger,
	}, logCloser, nil
}

func openConnectorLogFile(stateDirOverride string) io.WriteCloser {
	var base string
	if s := strings.TrimSpace(stateDirOverride); s != "" {
		base = s
	} else if xdg := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); xdg != "" {
		base = filepath.Join(xdg, "gemini-desktop")
	} else if home, err := os.UserHomeDir(); err == nil && home != "" {
		base = filepath.Join(home, ".local", "state", "gemini-desktop")
	}
	if base == "" {
		return nil
	}
	w, err := newRotatingFileWriter(filepath.Join(base, "connector.log"), defaultMaxLogBytes)
	if err != nil {
		return nil
	}
	return w
}

func parseToolLogDetail(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "off":
		return "off", nil
	case "names":
		return "names", nil
	case "full":
		return "full", nil
	default:
		return "", fmt.Errorf("invalid --tool_log_detail=%q (expected off, names, or full)", raw)
	}
}

func parseNetworkPolicy(raw string) (proto.NetworkAccessPolicy, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "ask":
		return proto.NetworkAccessAsk, nil
	case "always":
		return proto.NetworkAccessAlways, nil
	case "never":
		return proto.NetworkAccessNever, nil
	default:
		return 0, fmt.Errorf("invalid --network_access=%q (expected ask, always, or never)", raw)
	}
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}
