// Command gemini-connector runs the Linux Gemini Desktop Connector daemon.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"gemini-connector/internal/connector"
	"gemini-connector/internal/ipc"
	"gemini-connector/internal/proto"
)

func main() {
	opts, err := parseFlags(os.Args[1:], os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "gemini-connector: %v\n", err)
		os.Exit(2)
	}

	app, err := connector.NewApp(opts)
	if err != nil {
		log.Fatalf("[connector] init failed: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatalf("[connector] exited with error: %v", err)
	}
}

func parseFlags(args []string, errOut *os.File) (connector.Options, error) {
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
	enableRemoteCmd := fs.Bool("enable_remote_command", true, "Allow RunCommand tool execution")
	networkAccess := fs.String("network_access", "ask", "Command network access policy: ask, always, or never")
	allowNetForChat := fs.Bool("enable_network_access_allow_for_chat", false, "Advertise per-chat network access capability (567)")
	vmCoexistence := fs.Bool("enable_vm_coexistence", false, "Advertise VM coexistence capability (559)")
	registerOnly := fs.Bool("register_only", false, "Register device once and exit")
	noPause := fs.Bool("no_pause", false, "Compatibility no-op flag")
	verbose := fs.Bool("verbose", false, "Enable verbose logging")
	_ = noPause

	if err := fs.Parse(args); err != nil {
		return connector.Options{}, err
	}

	netPol, err := parseNetworkPolicy(*networkAccess)
	if err != nil {
		return connector.Options{}, err
	}
	if s := strings.TrimSpace(*devSignIn); s != "" && !strings.EqualFold(s, "loopback") {
		return connector.Options{}, fmt.Errorf("unsupported --dev_sign_in=%q (expected 'loopback')", s)
	}

	logger := log.New(os.Stderr, "", log.LstdFlags)
	if *verbose {
		logger.SetFlags(log.LstdFlags | log.Lmicroseconds)
	}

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
		EnableRemoteCommand:          *enableRemoteCmd,
		NetworkPolicy:                netPol,
		EnableNetworkAccessAllowChat: *allowNetForChat,
		EnableVMCoexistence:          *vmCoexistence,
		RegisterOnly:                 *registerOnly,
		Logger:                       logger,
	}, nil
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
