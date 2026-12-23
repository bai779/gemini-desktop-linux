package connector

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gemini-connector/internal/ipc"
	"gemini-connector/internal/proto"
	"gemini-connector/internal/rpc"
	"gemini-connector/internal/tools"
)

func TestNetworkInterfacesFingerprintDeterministic(t *testing.T) {
	ifacesA := []NetInterface{
		{Name: "lo", Flags: net.FlagUp | net.FlagLoopback, Addrs: []string{"127.0.0.1/8", "::1/128"}},
		{Name: "eth0", Flags: net.FlagUp, Addrs: []string{"192.168.1.20/24", "fe80::1/64", "169.254.1.2/16"}},
		{Name: "wlan0", Flags: 0, Addrs: []string{"10.0.0.5/24"}},                     // down -> ignored
		{Name: "tun0", Flags: net.FlagUp, Addrs: []string{"0.0.0.0/0", "127.0.0.2/8"}}, // only loopback/unspec -> ignored
		{Name: "veth6d09ecc", Flags: net.FlagUp, Addrs: []string{"fe80::1cf5:6dff:feab:5692/64", "172.17.0.2/16"}},
		{Name: "docker0", Flags: net.FlagUp, Addrs: []string{"172.17.0.1/16"}},
		{Name: "br-fa92c58a05c6", Flags: net.FlagUp, Addrs: []string{"172.22.0.1/16"}},
		{Name: "vmnet1", Flags: net.FlagUp, Addrs: []string{"172.16.219.1/24"}},
		{Name: "virbr0", Flags: net.FlagUp, Addrs: []string{"192.168.122.1/24"}},
		{Name: "podman0", Flags: net.FlagUp, Addrs: []string{"10.88.0.1/16"}},
	}
	ifacesB := []NetInterface{
		{Name: "eth0", Flags: net.FlagUp, Addrs: []string{"fe80::99/64", "192.168.1.20/24"}},
	}

	fpA := networkInterfacesFingerprint(ifacesA)
	fpB := networkInterfacesFingerprint(ifacesB)
	if fpA == "" || fpA != fpB {
		t.Fatalf("expected identical non-empty fingerprints ignoring virtual/link-local: A=%q B=%q", fpA, fpB)
	}
	if strings.Contains(fpA, "fe80::") || strings.Contains(fpA, "169.254.") {
		t.Fatalf("fingerprint leaked link-local address: %q", fpA)
	}

	ifacesC := []NetInterface{
		{Name: "eth0", Flags: net.FlagUp, Addrs: []string{"192.168.1.21/24", "fe80::1/64"}},
	}
	if fpC := networkInterfacesFingerprint(ifacesC); fpC == fpA {
		t.Fatalf("expected IP change to change fingerprint: %q", fpC)
	}

	ifacesRealTun := []NetInterface{
		{Name: "eth0", Flags: net.FlagUp, Addrs: []string{"192.168.1.20/24"}},
		{Name: "tun0", Flags: net.FlagUp, Addrs: []string{"10.8.0.2/24"}},
	}
	if fpTun := networkInterfacesFingerprint(ifacesRealTun); fpTun == fpA {
		t.Fatalf("expected real tun0 IP to change fingerprint: %q", fpTun)
	}
}

func TestEnvironmentMonitorSleepAndNetworkTriggers(t *testing.T) {
	var mu sync.Mutex
	curWall := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	curMono := 10 * time.Second
	curIfaces := []NetInterface{
		{Name: "wlan0", Flags: net.FlagUp, Addrs: []string{"192.168.1.50/24"}},
	}
	var ifaceErr error

	var triggers []string
	mon := NewEnvironmentMonitor(MonitorConfig{
		Interval:       5 * time.Second,
		SleepThreshold: 15 * time.Second,
		WallNow: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return curWall
		},
		MonoNow: func() time.Duration {
			mu.Lock()
			defer mu.Unlock()
			return curMono
		},
		ListInterfaces: func() ([]NetInterface, error) {
			mu.Lock()
			defer mu.Unlock()
			if ifaceErr != nil {
				return nil, ifaceErr
			}
			return curIfaces, nil
		},
		OnEnvChange: func(reason string) {
			mu.Lock()
			triggers = append(triggers, reason)
			mu.Unlock()
		},
		Logger: log.New(&bytes.Buffer{}, "", 0),
	})

	// 1. Baseline step must not trigger.
	if changed, _ := mon.Step(); changed {
		t.Fatal("baseline Step should not trigger")
	}

	// 2. Normal 5s tick with unchanged interfaces must not trigger.
	mu.Lock()
	curWall = curWall.Add(5 * time.Second)
	curMono += 5 * time.Second
	mu.Unlock()
	if changed, _ := mon.Step(); changed {
		t.Fatal("normal tick should not trigger")
	}

	// 3. Sleep/wake simulation: wall advances +60s while monotonic advances +5s.
	mu.Lock()
	curWall = curWall.Add(60 * time.Second)
	curMono += 5 * time.Second
	mu.Unlock()
	changed, reason := mon.Step()
	if !changed || !strings.Contains(reason, "clock_skew") {
		t.Fatalf("expected clock_skew trigger, got changed=%v reason=%q", changed, reason)
	}

	// 4. Tick stall / VM pause simulation: both clocks jump +40s in one tick.
	mu.Lock()
	curWall = curWall.Add(40 * time.Second)
	curMono += 40 * time.Second
	mu.Unlock()
	changed, reason = mon.Step()
	if !changed || !strings.Contains(reason, "tick_stall") {
		t.Fatalf("expected tick_stall trigger, got changed=%v reason=%q", changed, reason)
	}

	// 5. Transient interface enumeration error must not trigger.
	mu.Lock()
	curWall = curWall.Add(5 * time.Second)
	curMono += 5 * time.Second
	ifaceErr = errors.New("netlink busy")
	mu.Unlock()
	if changed, _ := mon.Step(); changed {
		t.Fatal("transient interface error should not trigger")
	}

	// 6. Network switch (wlan0 -> eth0) triggers network_change.
	mu.Lock()
	curWall = curWall.Add(5 * time.Second)
	curMono += 5 * time.Second
	ifaceErr = nil
	curIfaces = []NetInterface{
		{Name: "eth0", Flags: net.FlagUp, Addrs: []string{"10.1.2.3/24"}},
	}
	mu.Unlock()
	changed, reason = mon.Step()
	if !changed || !strings.Contains(reason, "network_change") {
		t.Fatalf("expected network_change trigger, got changed=%v reason=%q", changed, reason)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(triggers) != 3 {
		t.Fatalf("expected 3 OnEnvChange callbacks, got %d (%v)", len(triggers), triggers)
	}
}

func TestSessionManagerReconnectAllAndOnSessionEnd(t *testing.T) {
	var streamSeq atomic.Int32
	reconnected := make(chan int32, 4)

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != rpc.MethodExecuteRemote {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, err := rpc.ReadFrame(r.Body)
			if err != nil {
				return
			}
			seq := streamSeq.Add(1)
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			w.WriteHeader(http.StatusOK)
			ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
			})
			_ = rpc.WriteFrame(w, ack)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			reconnected <- seq

			// Block until client closes or cancels stream.
			_, _ = rpc.ReadFrame(r.Body)
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	client, err := rpc.NewClient(rpc.ClientConfig{
		Endpoint:      ln.Addr().String(),
		Insecure:      true,
		TokenProvider: rpc.StaticTokenProvider("tok"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	var endMu sync.Mutex
	var ended []string
	sm := NewSessionManager(SessionManagerConfig{
		Opener:              client.ExecuteRemoteTools,
		DeviceID:            func() string { return "dev-1" },
		AuthState:           func() (string, uint64, bool) { return "acct-1", 1, true },
		DetachedIdleTimeout: -1,
		OnSessionEnd: func(chatID string) {
			endMu.Lock()
			ended = append(ended, chatID)
			endMu.Unlock()
		},
		Logger: log.New(&bytes.Buffer{}, "", 0),
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sm.SetDesired(ctx, []string{"chat-1"})

	select {
	case seq := <-reconnected:
		if seq != 1 {
			t.Fatalf("first stream seq = %d, want 1", seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first stream")
	}

	// ReconnectAll must open a new stream and MUST NOT fire OnSessionEnd.
	client.Close()
	sm.ReconnectAll("env_change")

	select {
	case seq := <-reconnected:
		if seq != 2 {
			t.Fatalf("second stream seq = %d, want 2", seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for reconnected stream")
	}

	endMu.Lock()
	if len(ended) != 0 {
		t.Fatalf("ReconnectAll must not call OnSessionEnd, got %v", ended)
	}
	endMu.Unlock()

	// Removing chat-1 from desired set must fire OnSessionEnd("chat-1") once.
	sm.SetDesired(ctx, nil)
	sm.Wait()

	endMu.Lock()
	defer endMu.Unlock()
	if len(ended) != 1 || ended[0] != "chat-1" {
		t.Fatalf("ended = %v, want [chat-1]", ended)
	}
}

func TestSessionManagerToolLogDetailLevels(t *testing.T) {
	runCase := func(detail string) string {
		t.Helper()
		var logBuf bytes.Buffer
		var mu sync.Mutex
		logger := log.New(&logBuf, "", 0)

		p := new(http.Protocols)
		p.SetUnencryptedHTTP2(true)
		h2cSrv := &http.Server{
			Protocols: p,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := rpc.ReadFrame(r.Body); err != nil {
					return
				}
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)

				ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
				})
				_ = rpc.WriteFrame(w, ack)

				args, _ := proto.StructFromMap(map[string]any{
					"access_token": "ya29.super-secret-oauth-token",
					"query":        strings.Repeat("x", 300),
					"folder":       "/tmp/safe-dir",
				})
				call, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConversationID: "chat-log",
					ToolCall: &proto.ClientFunctionCallArgs{
						FunctionCalls: []*proto.FunctionCall{
							{Name: "ListMcpServers", ID: "id-1", Args: args},
						},
					},
				})
				_ = rpc.WriteFrame(w, call)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				_, _ = rpc.ReadFrame(r.Body)
				done, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					SessionComplete: &proto.RemoteToolSessionComplete{},
				})
				_ = rpc.WriteFrame(w, done)
				w.Header().Set("Grpc-Status", "0")
			}),
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = h2cSrv.Serve(ln) }()
		defer h2cSrv.Close()

		client, err := rpc.NewClient(rpc.ClientConfig{
			Endpoint:      ln.Addr().String(),
			Insecure:      true,
			TokenProvider: rpc.StaticTokenProvider("tok"),
		})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()

		disp := tools.NewDispatcher(tools.Config{Logger: logger})
		sm := NewSessionManager(SessionManagerConfig{
			Opener:        client.ExecuteRemoteTools,
			DeviceID:      func() string { return "dev-1" },
			AuthState:     func() (string, uint64, bool) { return "acct-1", 1, true },
			Dispatcher:    disp,
			ToolLogDetail: detail,
			Logger:        logger,
		})

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		sm.SetDesired(ctx, []string{"chat-log"})
		sm.Wait()

		mu.Lock()
		defer mu.Unlock()
		return logBuf.String()
	}

	offOut := runCase("off")
	if strings.Contains(offOut, "ListMcpServers") || strings.Contains(offOut, "ya29.") {
		t.Fatalf("detail=off leaked tool name or secret: %s", offOut)
	}

	namesOut := runCase("names")
	if !strings.Contains(namesOut, "-> ListMcpServers") {
		t.Fatalf("detail=names missing tool name: %s", namesOut)
	}
	if strings.Contains(namesOut, "/tmp/safe-dir") || strings.Contains(namesOut, "ya29.") {
		t.Fatalf("detail=names leaked args or secret: %s", namesOut)
	}

	fullOut := runCase("full")
	if !strings.Contains(fullOut, "-> ListMcpServers") || !strings.Contains(fullOut, "[REDACTED]") {
		t.Fatalf("detail=full missing name or redaction: %s", fullOut)
	}
	if strings.Contains(fullOut, "ya29.super-secret-oauth-token") {
		t.Fatalf("detail=full leaked secret token: %s", fullOut)
	}
	if strings.Contains(fullOut, strings.Repeat("x", 250)) {
		t.Fatalf("detail=full failed to truncate oversized arg: %s", fullOut)
	}
}

func TestAppHandleEnvChangeTriggersRecovery(t *testing.T) {
	var mu sync.Mutex
	var registerCount int
	var streamCount int
	remoteAddrs := make(map[string]bool)
	streamOpened := make(chan int, 4)

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			remoteAddrs[r.RemoteAddr] = true
			mu.Unlock()

			switch r.URL.Path {
			case rpc.MethodRegister:
				_, _ = rpc.ReadFrame(r.Body)
				mu.Lock()
				registerCount++
				mu.Unlock()
				rb, _ := proto.Marshal(&proto.RegisterDeviceResponse{FCMToken: "dev-env"})
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				_ = rpc.WriteFrame(w, rb)
				w.Header().Set("Grpc-Status", "0")
			case rpc.MethodExecuteRemote:
				if _, err := rpc.ReadFrame(r.Body); err != nil {
					return
				}
				mu.Lock()
				streamCount++
				n := streamCount
				mu.Unlock()
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
				})
				_ = rpc.WriteFrame(w, ack)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				streamOpened <- n
				_, _ = rpc.ReadFrame(r.Body)
			}
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	app, err := NewApp(Options{
		SessionPipe:        filepath.Join(t.TempDir(), "conn.sock"),
		StateDir:           t.TempDir(),
		ServerOverride:     ln.Addr().String(),
		Insecure:           true,
		DeviceID:           "dev-env",
		AccessToken:        "tok-env",
		AccountKey:         "acct-env",
		SessionRoutingKeys: []string{"chat-env"},
		Logger:             log.New(&bytes.Buffer{}, "", 0),
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	app.registrar.debounce = 30 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- app.Run(ctx) }()

	select {
	case n := <-streamOpened:
		if n != 1 {
			t.Fatalf("expected initial stream 1, got %d", n)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial stream")
	}

	app.handleEnvChange("clock_skew")

	select {
	case n := <-streamOpened:
		if n != 2 {
			t.Fatalf("expected rebuilt stream 2, got %d", n)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for rebuilt stream after env change")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		rc := registerCount
		ac := len(remoteAddrs)
		mu.Unlock()
		if rc >= 1 && ac >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	mu.Lock()
	rc := registerCount
	ac := len(remoteAddrs)
	mu.Unlock()
	if rc < 1 {
		t.Fatalf("expected RegisterDevice triggered on env_change, got %d", rc)
	}
	if ac < 2 {
		t.Fatalf("expected fresh TCP connection after rpcClient.Close(), got %d", ac)
	}

	cancel()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("App.Run exited with error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("App.Run did not exit")
	}
}

func TestAppRunTerminatesCommandsAndSweepsOnStartup(t *testing.T) {
	stateDir := t.TempDir()
	workDir := t.TempDir()

	// Seed an expired unused task directory to confirm StartPeriodicSweep runs on startup.
	expiredDir := filepath.Join(stateDir, "tasks", "acct-sweep", "old-chat")
	if err := os.MkdirAll(expiredDir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-35 * 24 * time.Hour)
	if err := os.Chtimes(expiredDir, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	app, err := NewApp(Options{
		SessionPipe:         filepath.Join(t.TempDir(), "conn.sock"),
		StateDir:            stateDir,
		ServerOverride:      "127.0.0.1:1",
		Insecure:            true,
		EnableRemoteCommand: true,
		Logger:              log.New(&bytes.Buffer{}, "", 0),
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}

	// Start a background sleep command under chat-bg.
	out, err := app.dispatcher.Commands.Start("chat-bg", "sleep 30", workDir, []string{workDir}, "", false, 100)
	if err != nil {
		t.Fatalf("Commands.Start: %v", err)
	}
	cmdID, _ := out["command_id"].(string)
	if out["status"] != "background" || cmdID == "" {
		t.Fatalf("expected background command, got %#v", out)
	}

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- app.Run(ctx) }()

	// Wait briefly for startup sweep inside StartPeriodicSweep to remove expiredDir.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(expiredDir); os.IsNotExist(err) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(expiredDir); !os.IsNotExist(err) {
		cancel()
		<-runDone
		t.Fatalf("expected startup StartPeriodicSweep to delete %s", expiredDir)
	}

	cancel()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("App.Run returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("App.Run did not exit")
	}

	// TerminateAll should have removed chat-bg from CommandManager tracking.
	if _, err := app.dispatcher.Commands.Status("chat-bg", cmdID, 0, 0); err == nil {
		t.Fatalf("expected command %s to be terminated and untracked on App.Run exit", cmdID)
	}
}

func TestAppHandleEnvChangeNetworkPreservesActiveStream(t *testing.T) {
	var mu sync.Mutex
	var registerCount int
	var streamCount int
	remoteAddrs := make(map[string]bool)
	streamOpened := make(chan int, 4)

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			remoteAddrs[r.RemoteAddr] = true
			mu.Unlock()

			switch r.URL.Path {
			case rpc.MethodRegister:
				_, _ = rpc.ReadFrame(r.Body)
				mu.Lock()
				registerCount++
				mu.Unlock()
				rb, _ := proto.Marshal(&proto.RegisterDeviceResponse{FCMToken: "dev-net"})
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				_ = rpc.WriteFrame(w, rb)
				w.Header().Set("Grpc-Status", "0")
			case rpc.MethodExecuteRemote:
				if _, err := rpc.ReadFrame(r.Body); err != nil {
					return
				}
				mu.Lock()
				streamCount++
				n := streamCount
				mu.Unlock()
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
				})
				_ = rpc.WriteFrame(w, ack)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				streamOpened <- n
				_, _ = rpc.ReadFrame(r.Body)
			}
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	app, err := NewApp(Options{
		SessionPipe:        filepath.Join(t.TempDir(), "conn.sock"),
		StateDir:           t.TempDir(),
		ServerOverride:     ln.Addr().String(),
		Insecure:           true,
		DeviceID:           "dev-net",
		AccessToken:        "tok-net",
		AccountKey:         "acct-net",
		SessionRoutingKeys: []string{"chat-net"},
		Logger:             log.New(&bytes.Buffer{}, "", 0),
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	app.registrar.debounce = 30 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- app.Run(ctx) }()

	select {
	case n := <-streamOpened:
		if n != 1 {
			t.Fatalf("expected initial stream 1, got %d", n)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial stream")
	}

	app.handleEnvChange("network_change")

	select {
	case n := <-streamOpened:
		t.Fatalf("network_change must preserve healthy stream without reopening, got stream %d", n)
	case <-time.After(250 * time.Millisecond):
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		rc := registerCount
		ac := len(remoteAddrs)
		mu.Unlock()
		if rc >= 1 && ac >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	mu.Lock()
	rc := registerCount
	ac := len(remoteAddrs)
	sc := streamCount
	mu.Unlock()
	if rc < 1 {
		t.Fatalf("expected RegisterDevice triggered on network_change, got %d", rc)
	}
	if ac < 2 {
		t.Fatalf("expected fresh TCP connection for new unary RPC after network_change, got %d", ac)
	}
	if sc != 1 {
		t.Fatalf("expected streamCount == 1, got %d", sc)
	}

	cancel()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("App.Run exited with error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("App.Run did not exit")
	}
}

func TestSessionManagerReconcileKeepsActiveStreamWhileTokenRefreshing(t *testing.T) {
	var streamSeq atomic.Int32
	streamOpened := make(chan int32, 4)

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := rpc.ReadFrame(r.Body); err != nil {
				return
			}
			seq := streamSeq.Add(1)
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			w.WriteHeader(http.StatusOK)
			ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
			})
			_ = rpc.WriteFrame(w, ack)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			streamOpened <- seq
			_, _ = rpc.ReadFrame(r.Body)
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	client, err := rpc.NewClient(rpc.ClientConfig{
		Endpoint:      ln.Addr().String(),
		Insecure:      true,
		TokenProvider: rpc.StaticTokenProvider("tok"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	var authMu sync.Mutex
	acctKey := "acct-1"
	acctSeq := uint64(1)
	tokenValid := true

	var needTokCount atomic.Int32
	var endedMu sync.Mutex
	var ended []string

	sm := NewSessionManager(SessionManagerConfig{
		Opener:   client.ExecuteRemoteTools,
		DeviceID: func() string { return "dev-1" },
		AuthState: func() (string, uint64, bool) {
			authMu.Lock()
			defer authMu.Unlock()
			return acctKey, acctSeq, tokenValid
		},
		OnNeedToken: func() {
			needTokCount.Add(1)
		},
		OnSessionEnd: func(chatID string) {
			endedMu.Lock()
			ended = append(ended, chatID)
			endedMu.Unlock()
		},
		Logger: log.New(&bytes.Buffer{}, "", 0),
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sm.SetDesired(ctx, []string{"chat-tok"})

	select {
	case seq := <-streamOpened:
		if seq != 1 {
			t.Fatalf("expected stream 1, got %d", seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stream")
	}

	// Simulate cached token entering 15s expiry margin for the same signed-in account.
	authMu.Lock()
	tokenValid = false
	authMu.Unlock()

	sm.Reconcile(ctx)
	if needTokCount.Load() < 1 {
		t.Fatalf("expected OnNeedToken called when !tokenValid")
	}
	endedMu.Lock()
	if len(ended) != 0 {
		endedMu.Unlock()
		t.Fatalf("active stream must NOT be cancelled during token refresh window, got ended=%v", ended)
	}
	endedMu.Unlock()

	// Explicit sign-out clears acctKey -> active stream must be cancelled and OnSessionEnd called.
	authMu.Lock()
	acctKey = ""
	acctSeq++
	authMu.Unlock()

	sm.Reconcile(ctx)
	sm.Wait()

	endedMu.Lock()
	defer endedMu.Unlock()
	if len(ended) != 1 || ended[0] != "chat-tok" {
		t.Fatalf("expected OnSessionEnd([chat-tok]) on sign-out, got %v", ended)
	}
}

func TestAppSetSessionsRepublishClearsFailedAndOpensImmediately(t *testing.T) {
	var streamSeq atomic.Int32
	streamOpened := make(chan int32, 4)

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != rpc.MethodExecuteRemote {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if _, err := rpc.ReadFrame(r.Body); err != nil {
				return
			}
			seq := streamSeq.Add(1)
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			w.WriteHeader(http.StatusOK)
			ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
			})
			_ = rpc.WriteFrame(w, ack)
			done, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				SessionComplete: &proto.RemoteToolSessionComplete{},
			})
			_ = rpc.WriteFrame(w, done)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			streamOpened <- seq
			w.Header().Set("Grpc-Status", "0")
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	sockPath := filepath.Join(t.TempDir(), "conn.sock")
	app, err := NewApp(Options{
		SessionPipe:    sockPath,
		StateDir:       t.TempDir(),
		ServerOverride: ln.Addr().String(),
		Insecure:       true,
		DeviceID:       "dev-repub",
		AccessToken:    "tok-repub",
		AccountKey:     "acct-repub",
		Logger:         log.New(&bytes.Buffer{}, "", 0),
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- app.Run(ctx) }()

	var conn net.Conn
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, err = net.Dial("unix", sockPath)
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("dial unix: %v", err)
	}
	defer conn.Close()

	r := bufio.NewReader(conn)
	send := func(m any) ipc.Reply {
		b, _ := json.Marshal(m)
		_, _ = conn.Write(append(b, '\n'))
		for {
			line, rerr := r.ReadBytes('\n')
			if rerr != nil {
				t.Fatalf("read reply: %v", rerr)
			}
			var probe map[string]any
			_ = json.Unmarshal(line, &probe)
			if probe["cmd"] == "REPLY" {
				var rep ipc.Reply
				_ = json.Unmarshal(line, &rep)
				return rep
			}
		}
	}

	if rep := send(map[string]any{"id": "1", "cmd": "SET_SESSIONS", "keys": []string{"c_followup"}}); !rep.OK {
		t.Fatalf("SET_SESSIONS 1 failed: %#v", rep)
	}
	select {
	case seq := <-streamOpened:
		if seq != 1 {
			t.Fatalf("expected stream 1, got %d", seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first stream")
	}

	// Wait briefly until SessionComplete latches c_followup into sm.failed.
	waitLatched := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitLatched) {
		app.sessions.mu.Lock()
		_, latched := app.sessions.failed["c_followup"]
		app.sessions.mu.Unlock()
		if latched {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Re-publishing the exact same key (as happens on "继续") must clear sm.failed and open a new stream immediately.
	start := time.Now()
	if rep := send(map[string]any{"id": "2", "cmd": "SET_SESSIONS", "keys": []string{"c_followup"}}); !rep.OK {
		t.Fatalf("SET_SESSIONS 2 failed: %#v", rep)
	}
	select {
	case seq := <-streamOpened:
		if seq != 2 {
			t.Fatalf("expected stream 2, got %d", seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for republished follow-up stream")
	}
	if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
		t.Fatalf("republished SET_SESSIONS took too long (%v); expected immediate Reconcile", elapsed)
	}

	cancel()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("App.Run exited with error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("App.Run did not exit")
	}
}

func TestSessionManagerPerKeyGracePreservesAdjacentTurnsAndIsolatesConcurrentChats(t *testing.T) {
	var streamOpens atomic.Int32
	openedKeys := make(chan string, 16)

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != rpc.MethodExecuteRemote {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f1, err := rpc.ReadFrame(r.Body)
			if err != nil {
				return
			}
			var cReq proto.ExecuteRemoteToolsRequest
			_ = proto.Unmarshal(f1, &cReq)
			key := ""
			if cReq.Connect != nil {
				key = cReq.Connect.SessionRoutingKey
			}
			streamOpens.Add(1)
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			w.WriteHeader(http.StatusOK)
			ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
			})
			_ = rpc.WriteFrame(w, ack)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			openedKeys <- key
			<-r.Context().Done()
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	client, err := rpc.NewClient(rpc.ClientConfig{
		Endpoint:      ln.Addr().String(),
		Insecure:      true,
		TokenProvider: rpc.StaticTokenProvider("tok"),
	})
	if err != nil {
		t.Fatal(err)
	}

	var endMu sync.Mutex
	ended := make(map[string]int)
	endCh := make(chan string, 16)
	sm := NewSessionManager(SessionManagerConfig{
		Opener:              client.ExecuteRemoteTools,
		DeviceID:            func() string { return "dev-grace" },
		AuthState:           func() (string, uint64, bool) { return "acct-1", 1, true },
		RemoveGrace:         80 * time.Millisecond,
		DetachedIdleTimeout: -1,
		OnSessionEnd: func(chatID string) {
			endMu.Lock()
			ended[chatID]++
			endMu.Unlock()
			endCh <- chatID
		},
		Logger: log.New(&bytes.Buffer{}, "", 0),
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start A and B concurrently.
	sm.SetDesired(ctx, []string{"chat-A", "chat-B"})
	for range 2 {
		select {
		case <-openedKeys:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for initial streams")
		}
	}

	// Remove A at t=0, add C at t=15ms (must NOT truncate A's grace), return A at t=30ms.
	sm.SetDesired(ctx, []string{"chat-B"})
	time.Sleep(15 * time.Millisecond)
	sm.SetDesired(ctx, []string{"chat-B", "chat-C"})
	select {
	case k := <-openedKeys:
		if k != "chat-C" {
			t.Fatalf("expected chat-C stream open, got %q", k)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for chat-C stream")
	}
	time.Sleep(15 * time.Millisecond)
	sm.SetDesired(ctx, []string{"chat-A", "chat-B", "chat-C"})

	// Wait well past 80ms: chat-A must still have only 1 stream open and 0 OnSessionEnd calls.
	time.Sleep(110 * time.Millisecond)
	if got := streamOpens.Load(); got != 3 {
		t.Fatalf("streamOpens = %d, want 3 (chat-A must reuse its stream)", got)
	}
	endMu.Lock()
	if len(ended) != 0 {
		endMu.Unlock()
		t.Fatalf("expected no OnSessionEnd calls yet, got %v", ended)
	}
	endMu.Unlock()

	// Remove B at t=0, then remove C at t=40ms: when B expires at ~80ms, C must NOT be cleaned up early.
	sm.SetDesired(ctx, []string{"chat-A", "chat-C"})
	time.Sleep(40 * time.Millisecond)
	sm.SetDesired(ctx, []string{"chat-A"})

	select {
	case id := <-endCh:
		if id != "chat-B" {
			t.Fatalf("expected chat-B to expire first, got %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for chat-B expiration")
	}

	// Immediately after B expired (~80ms total, ~40ms since C removed), C should not have ended yet.
	endMu.Lock()
	cCount := ended["chat-C"]
	endMu.Unlock()
	if cCount != 0 {
		t.Fatalf("chat-C expired prematurely with chat-B")
	}

	select {
	case id := <-endCh:
		if id != "chat-C" {
			t.Fatalf("expected chat-C to expire second, got %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for chat-C expiration")
	}

	// Finally remove A and wait for clean shutdown.
	sm.SetDesired(ctx, nil)
	sm.Wait()

	endMu.Lock()
	defer endMu.Unlock()
	if ended["chat-A"] != 1 || ended["chat-B"] != 1 || ended["chat-C"] != 1 {
		t.Fatalf("unexpected end counts: %v", ended)
	}
}

func TestSessionManagerSessionCompleteHandsOffWithoutEndingOnFollowUp(t *testing.T) {
	var seq atomic.Int32
	streamStarted := make(chan int32, 8)
	sendComplete1 := make(chan struct{})
	sendComplete2 := make(chan struct{})
	sendCompleteB := make(chan struct{})

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != rpc.MethodExecuteRemote {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f1, err := rpc.ReadFrame(r.Body)
			if err != nil {
				return
			}
			var cReq proto.ExecuteRemoteToolsRequest
			_ = proto.Unmarshal(f1, &cReq)
			key := ""
			if cReq.Connect != nil {
				key = cReq.Connect.SessionRoutingKey
			}
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			w.WriteHeader(http.StatusOK)
			ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
			})
			_ = rpc.WriteFrame(w, ack)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			if key == "chat-A" {
				cur := seq.Add(1)
				streamStarted <- cur
				if cur == 1 {
					<-sendComplete1
				} else if cur == 2 {
					<-sendComplete2
				}
			} else if key == "chat-B" {
				<-sendCompleteB
			}
			done, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				SessionComplete: &proto.RemoteToolSessionComplete{},
			})
			_ = rpc.WriteFrame(w, done)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			w.Header().Set("Grpc-Status", "0")
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	client, err := rpc.NewClient(rpc.ClientConfig{
		Endpoint:      ln.Addr().String(),
		Insecure:      true,
		TokenProvider: rpc.StaticTokenProvider("tok"),
	})
	if err != nil {
		t.Fatal(err)
	}

	var endMu sync.Mutex
	var ended []string
	endCh := make(chan string, 8)
	sm := NewSessionManager(SessionManagerConfig{
		Opener:      client.ExecuteRemoteTools,
		DeviceID:    func() string { return "dev-handoff" },
		AuthState:   func() (string, uint64, bool) { return "acct-1", 1, true },
		RemoveGrace: 80 * time.Millisecond,
		OnSessionEnd: func(chatID string) {
			endMu.Lock()
			ended = append(ended, chatID)
			endMu.Unlock()
			endCh <- chatID
		},
		Logger: log.New(&bytes.Buffer{}, "", 0),
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start A on stream 1, then simulate adjacent complete -> start within grace.
	sm.SetDesired(ctx, []string{"chat-A"})
	if got := <-streamStarted; got != 1 {
		t.Fatalf("expected stream 1, got %d", got)
	}
	sm.SetDesired(ctx, nil)
	time.Sleep(10 * time.Millisecond)
	sm.SetDesired(ctx, []string{"chat-A"})

	// Old stream 1 gets SessionComplete -> must NOT fire OnSessionEnd, must open stream 2 immediately.
	handoffStart := time.Now()
	close(sendComplete1)
	select {
	case got := <-streamStarted:
		if got != 2 {
			t.Fatalf("expected handoff stream 2, got %d", got)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("timed out waiting for immediate handoff to stream 2")
	}
	if elapsed := time.Since(handoffStart); elapsed > 200*time.Millisecond {
		t.Fatalf("handoff took %v, expected <200ms", elapsed)
	}
	endMu.Lock()
	if len(ended) != 0 {
		endMu.Unlock()
		t.Fatalf("handoff must NOT call OnSessionEnd, got %v", ended)
	}
	endMu.Unlock()

	// Concurrent chat-B starting ([chat-A] -> [chat-A, chat-B]) must NOT mark chat-A as handoffPending.
	sm.SetDesired(ctx, []string{"chat-A", "chat-B"})
	close(sendComplete2)
	select {
	case id := <-endCh:
		if id != "chat-A" {
			t.Fatalf("expected chat-A to end on non-handoff SessionComplete, got %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for chat-A normal end")
	}

	// Ensure chat-A does NOT reopen infinitely (even when Reconcile runs while chat-B is active).
	sm.Reconcile(ctx)
	time.Sleep(80 * time.Millisecond)
	if got := seq.Load(); got != 2 {
		t.Fatalf("chat-A reopened unexpectedly (%d times)", got)
	}

	close(sendCompleteB)
	select {
	case id := <-endCh:
		if id != "chat-B" {
			t.Fatalf("expected chat-B to end, got %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for chat-B normal end")
	}
}

func TestSessionManagerConnectAckFalseRetriesThenSucceedsAndExhausts(t *testing.T) {
	runCase := func(falseCount int) (attempts int32, gotCall bool, endedCount int) {
		t.Helper()
		var seq atomic.Int32
		toolDone := make(chan struct{}, 1)

		p := new(http.Protocols)
		p.SetUnencryptedHTTP2(true)
		h2cSrv := &http.Server{
			Protocols: p,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != rpc.MethodExecuteRemote {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if _, err := rpc.ReadFrame(r.Body); err != nil {
					return
				}
				cur := seq.Add(1)
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				if int(cur) <= falseCount {
					ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
						ConnectAck: &proto.RemoteToolConnectResponse{Connected: false},
					})
					_ = rpc.WriteFrame(w, ack)
					w.Header().Set("Grpc-Status", "0")
					return
				}
				ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
				})
				_ = rpc.WriteFrame(w, ack)
				call, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConversationID: "chat-ack",
					ToolCall: &proto.ClientFunctionCallArgs{
						FunctionCalls: []*proto.FunctionCall{{Name: "ListDir", ID: "c1"}},
					},
				})
				_ = rpc.WriteFrame(w, call)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				_, _ = rpc.ReadFrame(r.Body)
				select {
				case toolDone <- struct{}{}:
				default:
				}
				done, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					SessionComplete: &proto.RemoteToolSessionComplete{},
				})
				_ = rpc.WriteFrame(w, done)
				w.Header().Set("Grpc-Status", "0")
			}),
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = h2cSrv.Serve(ln) }()
		defer h2cSrv.Close()

		client, err := rpc.NewClient(rpc.ClientConfig{
			Endpoint:      ln.Addr().String(),
			Insecure:      true,
			TokenProvider: rpc.StaticTokenProvider("tok"),
		})
		if err != nil {
			t.Fatal(err)
		}

		disp := tools.NewDispatcher(tools.Config{Logger: log.New(&bytes.Buffer{}, "", 0)})
		var endCount atomic.Int32
		sm := NewSessionManager(SessionManagerConfig{
			Opener:             client.ExecuteRemoteTools,
			DeviceID:           func() string { return "dev-ack" },
			AuthState:          func() (string, uint64, bool) { return "acct-1", 1, true },
			Dispatcher:         disp,
			RemoveGrace:        -1,
			NoActiveRetries:    2,
			NoActiveRetryDelay: 20 * time.Millisecond,
			OnSessionEnd:       func(string) { endCount.Add(1) },
			Logger:             log.New(&bytes.Buffer{}, "", 0),
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		sm.SetDesired(ctx, []string{"chat-ack"})

		if falseCount <= 2 {
			select {
			case <-toolDone:
				gotCall = true
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for tool call after ConnectAck(false) retry")
			}
		}
		sm.Wait()
		return seq.Load(), gotCall, int(endCount.Load())
	}

	// 1 transient false -> retries and succeeds on 2nd attempt.
	attempts, gotCall, endCount := runCase(1)
	if attempts != 2 || !gotCall || endCount != 1 {
		t.Fatalf("transient case: attempts=%d gotCall=%v endCount=%d, want 2/true/1", attempts, gotCall, endCount)
	}

	// Exhausting retries (3 falses > max 2 retries) -> stops at 3 attempts and latches failed.
	attempts, gotCall, endCount = runCase(3)
	if attempts != 3 || gotCall || endCount != 1 {
		t.Fatalf("exhausted case: attempts=%d gotCall=%v endCount=%d, want 3/false/1", attempts, gotCall, endCount)
	}
}

func TestAppEndToEndAdjacentTurnPreservesBackgroundCommand(t *testing.T) {
	stateDir := t.TempDir()
	workDir := t.TempDir()
	sockPath := filepath.Join(t.TempDir(), "conn.sock")

	var streamCount atomic.Int32
	cmdIDCh := make(chan string, 1)
	sendTurn2 := make(chan struct{})
	turn2StatusCh := make(chan map[string]any, 1)

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == rpc.MethodRegister {
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				w.Header().Set("Grpc-Status", "0")
				return
			}
			if r.URL.Path != rpc.MethodExecuteRemote {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if _, err := rpc.ReadFrame(r.Body); err != nil {
				return
			}
			streamCount.Add(1)
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			w.WriteHeader(http.StatusOK)

			ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
			})
			_ = rpc.WriteFrame(w, ack)

			// Turn 1: launch a long-running background command that emits output immediately.
			args1, _ := proto.StructFromMap(map[string]any{
				"CommandLine":       "echo bg-alive && sleep 30",
				"WaitMsBeforeAsync": 100,
			})
			call1, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConversationID: "chat-bg",
				ToolCall: &proto.ClientFunctionCallArgs{
					FunctionCalls: []*proto.FunctionCall{{Name: "RunCommand", ID: "rc-1", Args: args1}},
				},
			})
			_ = rpc.WriteFrame(w, call1)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}

			f2, err := rpc.ReadFrame(r.Body)
			if err != nil {
				return
			}
			var res1 proto.ExecuteRemoteToolsRequest
			_ = proto.Unmarshal(f2, &res1)
			cmdID, _ := res1.ToolResult.FunctionResponses[0].Response.AsMap()["command_id"].(string)
			cmdIDCh <- cmdID

			// Wait until IPC simulates adjacent complete -> start.
			<-sendTurn2

			// Turn 2 on the preserved stream: check command_status of the background command.
			args2, _ := proto.StructFromMap(map[string]any{
				"CommandId":           cmdID,
				"WaitDurationSeconds": 0,
			})
			call2, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConversationID: "chat-bg",
				ToolCall: &proto.ClientFunctionCallArgs{
					FunctionCalls: []*proto.FunctionCall{{Name: "CommandStatus", ID: "cs-1", Args: args2}},
				},
			})
			_ = rpc.WriteFrame(w, call2)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}

			f3, err := rpc.ReadFrame(r.Body)
			if err != nil {
				return
			}
			var res2 proto.ExecuteRemoteToolsRequest
			_ = proto.Unmarshal(f3, &res2)
			turn2StatusCh <- res2.ToolResult.FunctionResponses[0].Response.AsMap()

			<-r.Context().Done()
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	app, err := NewApp(Options{
		SessionPipe:         sockPath,
		ServerOverride:      ln.Addr().String(),
		Insecure:            true,
		StateDir:            stateDir,
		DeviceID:            "dev-bg",
		AccessToken:         "tok-bg",
		AccountKey:          "acct-bg",
		WorkingDirs:         []string{workDir},
		EnableRemoteCommand: true,
		NetworkPolicy:       proto.NetworkAccessNever,
		Logger:              log.New(&bytes.Buffer{}, "", 0),
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	// Disable bwrap requirement if unavailable or ensure fast grace for test.
	app.sessions.removeGrace = 100 * time.Millisecond
	app.sessions.detachedIdleTimeout = 100 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- app.Run(ctx) }()

	var conn net.Conn
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, err = net.Dial("unix", sockPath)
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("dial unix: %v", err)
	}
	defer conn.Close()

	r := bufio.NewReader(conn)
	send := func(m any) ipc.Reply {
		b, _ := json.Marshal(m)
		_, _ = conn.Write(append(b, '\n'))
		for {
			line, rerr := r.ReadBytes('\n')
			if rerr != nil {
				t.Fatalf("read reply: %v", rerr)
			}
			var probe map[string]any
			_ = json.Unmarshal(line, &probe)
			if probe["cmd"] == "REPLY" {
				var rep ipc.Reply
				_ = json.Unmarshal(line, &rep)
				return rep
			}
		}
	}

	if rep := send(map[string]any{"id": "1", "cmd": "ATTACH_FOLDER", "chat": "chat-bg", "path": workDir}); !rep.OK {
		t.Fatalf("ATTACH_FOLDER failed: %#v", rep)
	}
	if rep := send(map[string]any{"id": "2", "cmd": "SET_SESSIONS", "keys": []string{"chat-bg"}}); !rep.OK {
		t.Fatalf("SET_SESSIONS 1 failed: %#v", rep)
	}

	var cmdID string
	select {
	case cmdID = <-cmdIDCh:
		if cmdID == "" {
			t.Fatal("expected non-empty command_id")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for background RunCommand")
	}

	// Simulate rapid adjacent complete -> start over real UDS IPC.
	if rep := send(map[string]any{"id": "3", "cmd": "SET_SESSIONS", "keys": []string{}}); !rep.OK {
		t.Fatalf("SET_SESSIONS empty failed: %#v", rep)
	}
	time.Sleep(15 * time.Millisecond)
	if rep := send(map[string]any{"id": "4", "cmd": "SET_SESSIONS", "keys": []string{"chat-bg"}}); !rep.OK {
		t.Fatalf("SET_SESSIONS restore failed: %#v", rep)
	}

	close(sendTurn2)
	select {
	case status := <-turn2StatusCh:
		if errMsg, _ := status["error"].(string); errMsg != "" {
			t.Fatalf("expected running background command, got error: %s", errMsg)
		}
		if st, _ := status["status"].(string); st != "background" && st != "running" {
			t.Fatalf("expected background command status=background|running, got %#v", status)
		}
		if out, _ := status["stdout_snapshot"].(string); !strings.Contains(out, "bg-alive") {
			t.Fatalf("expected stdout_snapshot to contain bg-alive, got %#v", status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Turn 2 CommandStatus")
	}

	if got := streamCount.Load(); got != 1 {
		t.Fatalf("expected streamCount=1 (stream preserved), got %d", got)
	}

	// Genuine completion: clear sessions and wait past grace; background command must terminate.
	if rep := send(map[string]any{"id": "5", "cmd": "SET_SESSIONS", "keys": []string{}}); !rep.OK {
		t.Fatalf("SET_SESSIONS clear failed: %#v", rep)
	}
	termDeadline := time.Now().Add(2 * time.Second)
	terminated := false
	for time.Now().Before(termDeadline) {
		_, serr := app.dispatcher.Commands.Status("chat-bg", cmdID, 0, 0)
		if serr != nil {
			terminated = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !terminated {
		t.Fatal("expected background command to terminate and be removed after grace expiration")
	}

	cancel()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("App.Run exited with error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("App.Run did not exit")
	}
}

func TestSessionManagerParallelSafeBatchAndSerialBarrier(t *testing.T) {
	workDir := t.TempDir()
	fs, err := tools.NewFolderStore(t.TempDir(), []string{workDir}, nil, nil)
	if err != nil {
		t.Fatalf("NewFolderStore: %v", err)
	}
	fs.SetActiveAccount("acct-batch", "")
	if _, _, err := fs.AttachFolder("chat-batch", workDir); err != nil {
		t.Fatalf("AttachFolder: %v", err)
	}
	disp := tools.NewDispatcher(tools.Config{
		Folders:             fs,
		EnableRemoteCommand: true,
		NetworkPolicy:       proto.NetworkAccessNever,
		Logger:              log.New(&bytes.Buffer{}, "", 0),
	})
	defer disp.Commands.TerminateAll()

	sm := NewSessionManager(SessionManagerConfig{
		Dispatcher: disp,
		Folders:    fs,
		Logger:     log.New(&bytes.Buffer{}, "", 0),
	})
	execCtx := tools.ExecContext{ChatID: "chat-batch", AccountKey: "acct-batch"}

	// 1. Start a background command so 3 CommandStatus calls with WaitDurationSeconds=1 test parallel execution.
	startRes := disp.Dispatch(context.Background(), execCtx, "RunCommand", map[string]any{
		"CommandLine":       "sleep 10",
		"WaitMsBeforeAsync": 50,
	})
	cmdID, _ := startRes.Data["command_id"].(string)
	if cmdID == "" {
		t.Fatalf("expected command_id, got %#v", startRes.Data)
	}

	statusArgs, _ := proto.StructFromMap(map[string]any{
		"CommandId":           cmdID,
		"WaitDurationSeconds": 1,
	})
	start := time.Now()
	parResp := sm.executeFunctionCalls(context.Background(), execCtx, []*proto.FunctionCall{
		{Name: "CommandStatus", ID: "cs-1", Args: statusArgs},
		{Name: "CommandStatus", ID: "cs-2", Args: statusArgs},
		{Name: "CommandStatus", ID: "cs-3", Args: statusArgs},
	})
	elapsed := time.Since(start)
	if len(parResp) != 3 {
		t.Fatalf("expected 3 responses, got %d", len(parResp))
	}
	for i, wantID := range []string{"cs-1", "cs-2", "cs-3"} {
		if parResp[i].ID != wantID {
			t.Fatalf("response[%d].ID = %q, want %q", i, parResp[i].ID, wantID)
		}
		if st, _ := parResp[i].Response.AsMap()["status"].(string); st != "background" && st != "running" {
			t.Fatalf("response[%d] status = %#v, want background|running", i, parResp[i].Response.AsMap())
		}
	}
	if elapsed >= 2200*time.Millisecond {
		t.Fatalf("parallel CommandStatus batch took %v, expected <2.2s (vs >=3.0s serial)", elapsed)
	}

	// 2. Mixed batch: [ListDir, WriteToFile, ViewFile] must treat WriteToFile as a serial barrier before ViewFile.
	targetPath := filepath.Join(workDir, "barrier.txt")
	listArgs, _ := proto.StructFromMap(map[string]any{"directory_path": workDir})
	writeArgs, _ := proto.StructFromMap(map[string]any{
		"TargetFile":  targetPath,
		"CodeContent": "barrier-ok\n",
		"Overwrite":   true,
	})
	viewArgs, _ := proto.StructFromMap(map[string]any{"AbsolutePath": targetPath})

	mixResp := sm.executeFunctionCalls(context.Background(), execCtx, []*proto.FunctionCall{
		{Name: "list_dir", ID: "m-1", Args: listArgs},
		{Name: "write_to_file", ID: "m-2", Args: writeArgs},
		{Name: "view_file", ID: "m-3", Args: viewArgs},
	})
	if len(mixResp) != 3 {
		t.Fatalf("expected 3 mixed responses, got %d", len(mixResp))
	}
	if mixResp[0].ID != "m-1" || mixResp[1].ID != "m-2" || mixResp[2].ID != "m-3" {
		t.Fatalf("mixed response order mismatch: %v %v %v", mixResp[0].ID, mixResp[1].ID, mixResp[2].ID)
	}
	if content, _ := mixResp[2].Response.AsMap()["content"].(string); !strings.Contains(content, "barrier-ok") {
		t.Fatalf("expected trailing view_file to see written content, got %#v", mixResp[2].Response.AsMap())
	}
}

func TestSessionManagerConcurrentDesiredUpdatesDoNotReopenCompletedSession(t *testing.T) {
	var mu sync.Mutex
	opens := make(map[string]int)
	openCh := make(chan string, 16)
	completeA := make(chan struct{})
	var completeOnce sync.Once

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != rpc.MethodExecuteRemote {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f1, err := rpc.ReadFrame(r.Body)
			if err != nil {
				return
			}
			var cReq proto.ExecuteRemoteToolsRequest
			_ = proto.Unmarshal(f1, &cReq)
			key := ""
			if cReq.Connect != nil {
				key = cReq.Connect.SessionRoutingKey
			}
			mu.Lock()
			opens[key]++
			count := opens[key]
			mu.Unlock()

			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			w.WriteHeader(http.StatusOK)
			ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
			})
			_ = rpc.WriteFrame(w, ack)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			openCh <- fmt.Sprintf("%s#%d", key, count)

			if key == "chat-A" && count == 1 {
				select {
				case <-completeA:
					done, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
						SessionComplete: &proto.RemoteToolSessionComplete{},
					})
					_ = rpc.WriteFrame(w, done)
					if fl, ok := w.(http.Flusher); ok {
						fl.Flush()
					}
					w.Header().Set("Grpc-Status", "0")
					return
				case <-r.Context().Done():
					return
				}
			}
			<-r.Context().Done()
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	client, err := rpc.NewClient(rpc.ClientConfig{
		Endpoint:      ln.Addr().String(),
		Insecure:      true,
		TokenProvider: rpc.StaticTokenProvider("tok"),
	})
	if err != nil {
		t.Fatal(err)
	}

	endCh := make(chan string, 16)
	sm := NewSessionManager(SessionManagerConfig{
		Opener:              client.ExecuteRemoteTools,
		DeviceID:            func() string { return "dev-gen" },
		AuthState:           func() (string, uint64, bool) { return "acct-1", 1, true },
		RemoveGrace:         20 * time.Millisecond,
		DetachedIdleTimeout: -1,
		OnSessionEnd: func(chatID string) {
			endCh <- chatID
		},
		Logger: log.New(&bytes.Buffer{}, "", 0),
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		sm.Wait()
	}()

	waitOpen := func(want string) {
		t.Helper()
		select {
		case got := <-openCh:
			if got != want {
				t.Fatalf("opened %q, want %q", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for %q", want)
		}
	}
	waitEnd := func(want string) {
		t.Helper()
		select {
		case got := <-endCh:
			if got != want {
				t.Fatalf("ended %q, want %q", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for end of %q", want)
		}
	}

	// Case 1: [A] -> [A, B] -> [A], then A receives SessionComplete -> must NOT reopen.
	sm.SetDesired(ctx, []string{"chat-A"})
	waitOpen("chat-A#1")
	sm.SetDesired(ctx, []string{"chat-A", "chat-B"})
	waitOpen("chat-B#1")
	sm.SetDesired(ctx, []string{"chat-A"})
	waitEnd("chat-B")

	completeOnce.Do(func() { close(completeA) })
	waitEnd("chat-A")
	sm.Reconcile(ctx)
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	aOpens := opens["chat-A"]
	mu.Unlock()
	if aOpens != 1 {
		t.Fatalf("chat-A reopened after SessionComplete following concurrent SetDesired (opens=%d, want 1)", aOpens)
	}

	// Case 2: B joins while completed A remains in desired -> B opens, A still stays closed.
	sm.SetDesired(ctx, []string{"chat-A", "chat-B"})
	waitOpen("chat-B#2")
	sm.Reconcile(ctx)
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	aOpens = opens["chat-A"]
	bOpens := opens["chat-B"]
	mu.Unlock()
	if aOpens != 1 || bOpens != 2 {
		t.Fatalf("unexpected opens after B joined: chat-A=%d (want 1), chat-B=%d (want 2)", aOpens, bOpens)
	}

	// Case 3: A leaves desired and later returns -> opens fresh stream.
	sm.SetDesired(ctx, []string{"chat-B"})
	sm.SetDesired(ctx, []string{"chat-A", "chat-B"})
	waitOpen("chat-A#2")
}

func TestSessionManagerDetachedKeepAliveSurvivesWebCompleteUntilSessionComplete(t *testing.T) {
	stream1Ready := make(chan struct{})
	sendCall1 := make(chan struct{})
	sendCall2 := make(chan struct{})
	sendComplete := make(chan struct{})
	gotResp1 := make(chan string, 1)
	gotResp2 := make(chan string, 1)
	var opens atomic.Int32

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != rpc.MethodExecuteRemote {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if _, err := rpc.ReadFrame(r.Body); err != nil {
				return
			}
			opens.Add(1)
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			w.WriteHeader(http.StatusOK)

			ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
			})
			_ = rpc.WriteFrame(w, ack)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			close(stream1Ready)

			<-sendCall1
			call1, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConversationID: "chat-long",
				ToolCall: &proto.ClientFunctionCallArgs{
					FunctionCalls: []*proto.FunctionCall{{Name: "ListMcpServers", ID: "tc-1"}},
				},
			})
			_ = rpc.WriteFrame(w, call1)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			f2, err := rpc.ReadFrame(r.Body)
			if err != nil {
				return
			}
			var res1 proto.ExecuteRemoteToolsRequest
			_ = proto.Unmarshal(f2, &res1)
			if res1.ToolResult != nil && len(res1.ToolResult.FunctionResponses) == 1 {
				gotResp1 <- res1.ToolResult.FunctionResponses[0].ID
			}

			<-sendCall2
			call2, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConversationID: "chat-long",
				ToolCall: &proto.ClientFunctionCallArgs{
					FunctionCalls: []*proto.FunctionCall{{Name: "ListMcpServers", ID: "tc-2"}},
				},
			})
			_ = rpc.WriteFrame(w, call2)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			f3, err := rpc.ReadFrame(r.Body)
			if err != nil {
				return
			}
			var res2 proto.ExecuteRemoteToolsRequest
			_ = proto.Unmarshal(f3, &res2)
			if res2.ToolResult != nil && len(res2.ToolResult.FunctionResponses) == 1 {
				gotResp2 <- res2.ToolResult.FunctionResponses[0].ID
			}

			<-sendComplete
			done, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				SessionComplete: &proto.RemoteToolSessionComplete{},
			})
			_ = rpc.WriteFrame(w, done)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			w.Header().Set("Grpc-Status", "0")
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	client, err := rpc.NewClient(rpc.ClientConfig{
		Endpoint:      ln.Addr().String(),
		Insecure:      true,
		TokenProvider: rpc.StaticTokenProvider("tok"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	disp := tools.NewDispatcher(tools.Config{Logger: log.New(&bytes.Buffer{}, "", 0)})
	endCh := make(chan string, 4)
	sm := NewSessionManager(SessionManagerConfig{
		Opener:              client.ExecuteRemoteTools,
		DeviceID:            func() string { return "dev-long" },
		AuthState:           func() (string, uint64, bool) { return "acct-1", 1, true },
		Dispatcher:          disp,
		RemoveGrace:         40 * time.Millisecond,
		DetachedIdleTimeout: 250 * time.Millisecond,
		OnSessionEnd:        func(chatID string) { endCh <- chatID },
		Logger:              log.New(&bytes.Buffer{}, "", 0),
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sm.SetDesired(ctx, []string{"chat-long"})
	select {
	case <-stream1Ready:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stream connect")
	}

	// Simulate premature web turn_lifecycle: complete after 880s.
	sm.SetDesired(ctx, nil)
	time.Sleep(100 * time.Millisecond)
	select {
	case id := <-endCh:
		t.Fatalf("session %q ended prematurely after RemoveGrace", id)
	default:
	}

	close(sendCall1)
	select {
	case id := <-gotResp1:
		if id != "tc-1" {
			t.Fatalf("got tool response %q, want tc-1", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for tool call 1 response on detached stream")
	}

	// Wait 180ms (cumulative > 250ms since detach) to prove tool call 1 refreshed idle timeout.
	time.Sleep(180 * time.Millisecond)
	close(sendCall2)
	select {
	case id := <-gotResp2:
		if id != "tc-2" {
			t.Fatalf("got tool response %q, want tc-2", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for tool call 2 response on refreshed detached stream")
	}

	close(sendComplete)
	select {
	case id := <-endCh:
		if id != "chat-long" {
			t.Fatalf("ended %q, want chat-long", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnSessionEnd after SessionComplete")
	}
	sm.Wait()
	if got := opens.Load(); got != 1 {
		t.Fatalf("expected single stream reused across detached tool calls, got %d opens", got)
	}
}

func TestSessionManagerDetachedKeepAliveRolloverAndImmediateCloseOnNoActive(t *testing.T) {
	var opens atomic.Int32
	stream1Ready := make(chan struct{})
	dropStream1 := make(chan struct{})
	gotResp := make(chan string, 1)

	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	h2cSrv := &http.Server{
		Protocols: p,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != rpc.MethodExecuteRemote {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if _, err := rpc.ReadFrame(r.Body); err != nil {
				return
			}
			cur := opens.Add(1)
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			w.WriteHeader(http.StatusOK)

			if cur == 3 {
				ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConnectAck: &proto.RemoteToolConnectResponse{Connected: false},
				})
				_ = rpc.WriteFrame(w, ack)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				w.Header().Set("Grpc-Status", "0")
				return
			}

			ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
			})
			_ = rpc.WriteFrame(w, ack)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}

			if cur == 1 {
				close(stream1Ready)
				<-dropStream1
				w.Header().Set("Grpc-Status", "13")
				return
			}

			call, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
				ConversationID: "chat-roll",
				ToolCall: &proto.ClientFunctionCallArgs{
					FunctionCalls: []*proto.FunctionCall{{Name: "ListMcpServers", ID: "roll-1"}},
				},
			})
			_ = rpc.WriteFrame(w, call)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			f2, err := rpc.ReadFrame(r.Body)
			if err == nil {
				var res proto.ExecuteRemoteToolsRequest
				_ = proto.Unmarshal(f2, &res)
				if res.ToolResult != nil && len(res.ToolResult.FunctionResponses) == 1 {
					gotResp <- res.ToolResult.FunctionResponses[0].ID
				}
			}
			w.Header().Set("Grpc-Status", "14")
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h2cSrv.Serve(ln) }()
	defer h2cSrv.Close()

	client, err := rpc.NewClient(rpc.ClientConfig{
		Endpoint:      ln.Addr().String(),
		Insecure:      true,
		TokenProvider: rpc.StaticTokenProvider("tok"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	disp := tools.NewDispatcher(tools.Config{Logger: log.New(&bytes.Buffer{}, "", 0)})
	endCh := make(chan string, 4)
	sm := NewSessionManager(SessionManagerConfig{
		Opener:              client.ExecuteRemoteTools,
		DeviceID:            func() string { return "dev-roll" },
		AuthState:           func() (string, uint64, bool) { return "acct-1", 1, true },
		Dispatcher:          disp,
		RemoveGrace:         30 * time.Millisecond,
		DetachedIdleTimeout: 5 * time.Second,
		NoActiveRetries:     2,
		NoActiveRetryDelay:  200 * time.Millisecond,
		OnSessionEnd:        func(chatID string) { endCh <- chatID },
		Logger:              log.New(&bytes.Buffer{}, "", 0),
	})
	sm.retryBase = 20 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sm.SetDesired(ctx, []string{"chat-roll"})
	select {
	case <-stream1Ready:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stream 1")
	}

	sm.SetDesired(ctx, nil)
	time.Sleep(60 * time.Millisecond)
	close(dropStream1)

	select {
	case id := <-gotResp:
		if id != "roll-1" {
			t.Fatalf("got %q, want roll-1", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for tool call response after rollover")
	}

	closeStart := time.Now()
	select {
	case id := <-endCh:
		if id != "chat-roll" {
			t.Fatalf("ended %q, want chat-roll", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnSessionEnd on ConnectAck(false)")
	}
	sm.Wait()
	if elapsed := time.Since(closeStart); elapsed >= 180*time.Millisecond {
		t.Fatalf("detached ConnectAck(false) took %v; expected immediate close without retry delay", elapsed)
	}
	if got := opens.Load(); got != 3 {
		t.Fatalf("opens = %d, want 3 (no retry on detached ConnectAck(false))", got)
	}
}

func TestSessionManagerDetachedKeepAliveIdleExpiryReopenInFlightAndHardDrop(t *testing.T) {
	t.Run("IdleExpiry", func(t *testing.T) {
		ready := make(chan struct{})
		p := new(http.Protocols)
		p.SetUnencryptedHTTP2(true)
		h2cSrv := &http.Server{
			Protocols: p,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := rpc.ReadFrame(r.Body); err != nil {
					return
				}
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
				})
				_ = rpc.WriteFrame(w, ack)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				close(ready)
				<-r.Context().Done()
			}),
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = h2cSrv.Serve(ln) }()
		defer h2cSrv.Close()

		client, err := rpc.NewClient(rpc.ClientConfig{
			Endpoint:      ln.Addr().String(),
			Insecure:      true,
			TokenProvider: rpc.StaticTokenProvider("tok"),
		})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()

		endCh := make(chan string, 2)
		sm := NewSessionManager(SessionManagerConfig{
			Opener:              client.ExecuteRemoteTools,
			DeviceID:            func() string { return "dev-idle" },
			AuthState:           func() (string, uint64, bool) { return "acct-1", 1, true },
			RemoveGrace:         20 * time.Millisecond,
			DetachedIdleTimeout: 120 * time.Millisecond,
			OnSessionEnd:        func(chatID string) { endCh <- chatID },
			Logger:              log.New(&bytes.Buffer{}, "", 0),
		})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		sm.SetDesired(ctx, []string{"chat-idle"})
		<-ready

		detachedAt := time.Now()
		sm.SetDesired(ctx, nil)
		select {
		case id := <-endCh:
			if id != "chat-idle" {
				t.Fatalf("ended %q, want chat-idle", id)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for idle expiry")
		}
		if elapsed := time.Since(detachedAt); elapsed < 90*time.Millisecond {
			t.Fatalf("detached idle expired too early (%v, want >=90ms)", elapsed)
		}
		sm.Wait()
	})

	t.Run("ReDesiredAfterRemoveGraceOpensFreshStream", func(t *testing.T) {
		var opens atomic.Int32
		openCh := make(chan int32, 4)
		stream1Cancelled := make(chan struct{})

		p := new(http.Protocols)
		p.SetUnencryptedHTTP2(true)
		h2cSrv := &http.Server{
			Protocols: p,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := rpc.ReadFrame(r.Body); err != nil {
					return
				}
				cur := opens.Add(1)
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
				})
				_ = rpc.WriteFrame(w, ack)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				openCh <- cur
				<-r.Context().Done()
				if cur == 1 {
					close(stream1Cancelled)
				}
			}),
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = h2cSrv.Serve(ln) }()
		defer h2cSrv.Close()

		client, err := rpc.NewClient(rpc.ClientConfig{
			Endpoint:      ln.Addr().String(),
			Insecure:      true,
			TokenProvider: rpc.StaticTokenProvider("tok"),
		})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()

		var endCount atomic.Int32
		sm := NewSessionManager(SessionManagerConfig{
			Opener:              client.ExecuteRemoteTools,
			DeviceID:            func() string { return "dev-reopen" },
			AuthState:           func() (string, uint64, bool) { return "acct-1", 1, true },
			RemoveGrace:         30 * time.Millisecond,
			DetachedIdleTimeout: 2 * time.Second,
			OnSessionEnd:        func(string) { endCount.Add(1) },
			Logger:              log.New(&bytes.Buffer{}, "", 0),
		})
		ctx, cancel := context.WithCancel(context.Background())
		defer func() {
			cancel()
			sm.Wait()
		}()

		sm.SetDesired(ctx, []string{"chat-reopen"})
		if got := <-openCh; got != 1 {
			t.Fatalf("opened %d, want 1", got)
		}

		sm.SetDesired(ctx, nil)
		time.Sleep(60 * time.Millisecond)
		sm.SetDesired(ctx, []string{"chat-reopen"})

		select {
		case got := <-openCh:
			if got != 2 {
				t.Fatalf("opened %d, want 2", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for fresh stream 2")
		}
		select {
		case <-stream1Cancelled:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for detached stream 1 cancellation")
		}
		if got := endCount.Load(); got != 0 {
			t.Fatalf("OnSessionEnd count = %d, want 0 when reopening detached session", got)
		}
	})

	t.Run("InFlightToolProtection", func(t *testing.T) {
		workDir := t.TempDir()
		fs, err := tools.NewFolderStore(t.TempDir(), []string{workDir}, nil, nil)
		if err != nil {
			t.Fatalf("NewFolderStore: %v", err)
		}
		fs.SetActiveAccount("acct-1", "")
		if _, _, err := fs.AttachFolder("chat-flight", workDir); err != nil {
			t.Fatalf("AttachFolder: %v", err)
		}
		disp := tools.NewDispatcher(tools.Config{
			Folders:             fs,
			EnableRemoteCommand: true,
			NetworkPolicy:       proto.NetworkAccessNever,
			Logger:              log.New(&bytes.Buffer{}, "", 0),
		})
		defer disp.Commands.TerminateAll()

		callSent := make(chan struct{})
		gotResult := make(chan map[string]any, 1)
		var resultTime atomic.Int64

		p := new(http.Protocols)
		p.SetUnencryptedHTTP2(true)
		h2cSrv := &http.Server{
			Protocols: p,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := rpc.ReadFrame(r.Body); err != nil {
					return
				}
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
				})
				_ = rpc.WriteFrame(w, ack)
				args, _ := proto.StructFromMap(map[string]any{
					"CommandLine":       "sleep 0.18 && echo slow-done",
					"WaitMsBeforeAsync": 1000,
				})
				call, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConversationID: "chat-flight",
					ToolCall: &proto.ClientFunctionCallArgs{
						FunctionCalls: []*proto.FunctionCall{{Name: "RunCommand", ID: "slow-1", Args: args}},
					},
				})
				_ = rpc.WriteFrame(w, call)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				close(callSent)

				f2, err := rpc.ReadFrame(r.Body)
				if err == nil {
					var res proto.ExecuteRemoteToolsRequest
					_ = proto.Unmarshal(f2, &res)
					if res.ToolResult != nil && len(res.ToolResult.FunctionResponses) == 1 {
						resultTime.Store(time.Now().UnixNano())
						gotResult <- res.ToolResult.FunctionResponses[0].Response.AsMap()
					}
				}
				<-r.Context().Done()
			}),
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = h2cSrv.Serve(ln) }()
		defer h2cSrv.Close()

		client, err := rpc.NewClient(rpc.ClientConfig{
			Endpoint:      ln.Addr().String(),
			Insecure:      true,
			TokenProvider: rpc.StaticTokenProvider("tok"),
		})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()

		endTimeCh := make(chan time.Time, 2)
		sm := NewSessionManager(SessionManagerConfig{
			Opener:              client.ExecuteRemoteTools,
			DeviceID:            func() string { return "dev-flight" },
			AuthState:           func() (string, uint64, bool) { return "acct-1", 1, true },
			Dispatcher:          disp,
			RemoveGrace:         20 * time.Millisecond,
			DetachedIdleTimeout: 40 * time.Millisecond,
			OnSessionEnd:        func(string) { endTimeCh <- time.Now() },
			Logger:              log.New(&bytes.Buffer{}, "", 0),
		})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		sm.SetDesired(ctx, []string{"chat-flight"})
		<-callSent
		time.Sleep(30 * time.Millisecond)
		// Leave desired while slow RunCommand is still executing.
		sm.SetDesired(ctx, nil)

		select {
		case res := <-gotResult:
			if out, _ := res["stdout"].(string); !strings.Contains(out, "slow-done") {
				t.Fatalf("expected slow-done stdout, got %#v", res)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for in-flight tool result")
		}

		select {
		case endedAt := <-endTimeCh:
			rt := time.Unix(0, resultTime.Load())
			if endedAt.Before(rt) {
				t.Fatalf("session ended (%v) before tool result arrived (%v)", endedAt, rt)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for session end after in-flight tool completed")
		}
		sm.Wait()
	})

	t.Run("HardDropAndReconnectAllEndDetached", func(t *testing.T) {
		newServer := func(ready chan struct{}) (*httptest.Server, *rpc.Client) {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := rpc.ReadFrame(r.Body); err != nil {
					return
				}
				w.Header().Set("Content-Type", "application/grpc")
				w.Header().Set("Trailer", "Grpc-Status")
				w.WriteHeader(http.StatusOK)
				ack, _ := proto.Marshal(&proto.ExecuteRemoteToolsResponse{
					ConnectAck: &proto.RemoteToolConnectResponse{Connected: true},
				})
				_ = rpc.WriteFrame(w, ack)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				select {
				case ready <- struct{}{}:
				default:
				}
				<-r.Context().Done()
			}))
			srv.Config.Protocols = new(http.Protocols)
			srv.Config.Protocols.SetUnencryptedHTTP2(true)
			srv.Start()
			cli, err := rpc.NewClient(rpc.ClientConfig{
				Endpoint:      strings.TrimPrefix(srv.URL, "http://"),
				Insecure:      true,
				TokenProvider: rpc.StaticTokenProvider("tok"),
			})
			if err != nil {
				srv.Close()
				t.Fatal(err)
			}
			return srv, cli
		}

		// Sign-out hard drop ends detached session immediately.
		ready1 := make(chan struct{}, 2)
		srv1, cli1 := newServer(ready1)
		defer srv1.Close()
		defer cli1.Close()

		var authMu sync.Mutex
		acctKey := "acct-1"
		acctSeq := uint64(1)
		endCh1 := make(chan string, 2)
		sm1 := NewSessionManager(SessionManagerConfig{
			Opener:   cli1.ExecuteRemoteTools,
			DeviceID: func() string { return "dev-drop" },
			AuthState: func() (string, uint64, bool) {
				authMu.Lock()
				defer authMu.Unlock()
				return acctKey, acctSeq, acctKey != ""
			},
			RemoveGrace:         20 * time.Millisecond,
			DetachedIdleTimeout: 5 * time.Second,
			OnSessionEnd:        func(chatID string) { endCh1 <- chatID },
			Logger:              log.New(&bytes.Buffer{}, "", 0),
		})
		ctx1, cancel1 := context.WithCancel(context.Background())
		defer cancel1()
		sm1.SetDesired(ctx1, []string{"chat-signout"})
		<-ready1
		sm1.SetDesired(ctx1, nil)
		time.Sleep(40 * time.Millisecond)

		authMu.Lock()
		acctKey = ""
		acctSeq++
		authMu.Unlock()
		sm1.Reconcile(ctx1)
		select {
		case id := <-endCh1:
			if id != "chat-signout" {
				t.Fatalf("signout ended %q, want chat-signout", id)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("detached session did not end immediately on sign-out")
		}
		sm1.Wait()

		// ReconnectAll ends detached session cleanly instead of leaking skipEnd.
		ready2 := make(chan struct{}, 2)
		srv2, cli2 := newServer(ready2)
		defer srv2.Close()
		defer cli2.Close()

		endCh2 := make(chan string, 2)
		sm2 := NewSessionManager(SessionManagerConfig{
			Opener:              cli2.ExecuteRemoteTools,
			DeviceID:            func() string { return "dev-reconn" },
			AuthState:           func() (string, uint64, bool) { return "acct-1", 1, true },
			RemoveGrace:         20 * time.Millisecond,
			DetachedIdleTimeout: 5 * time.Second,
			OnSessionEnd:        func(chatID string) { endCh2 <- chatID },
			Logger:              log.New(&bytes.Buffer{}, "", 0),
		})
		ctx2, cancel2 := context.WithCancel(context.Background())
		defer cancel2()
		sm2.SetDesired(ctx2, []string{"chat-detached"})
		<-ready2
		sm2.SetDesired(ctx2, nil)
		time.Sleep(40 * time.Millisecond)
		sm2.ReconnectAll("clock_skew")
		select {
		case id := <-endCh2:
			if id != "chat-detached" {
				t.Fatalf("ReconnectAll ended %q, want chat-detached", id)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("detached session did not end immediately on ReconnectAll")
		}
		sm2.Wait()
	})
}
