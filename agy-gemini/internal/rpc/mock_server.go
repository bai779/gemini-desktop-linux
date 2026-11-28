package rpc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agy-gemini/internal/proto"
)

// RecordedCall stores metadata for an RPC handled by MockCloudServer.
type RecordedCall struct {
	Path    string
	Headers http.Header
	Time    time.Time
}

// MockRemoteToolSession represents a live ExecuteRemoteTools bidi session connected to MockCloudServer.
type MockRemoteToolSession struct {
	SessionID         string
	SessionRoutingKey string
	DeviceID          string

	w         http.ResponseWriter
	rc        *http.ResponseController
	sendMu    sync.Mutex
	closed    bool
	resultsCh chan *proto.ExecuteRemoteToolsRequest
	doneCh    chan struct{}
	closeOnce sync.Once
}

func (s *MockRemoteToolSession) Send(resp *proto.ExecuteRemoteToolsResponse) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if s.closed {
		return errors.New("rpc: mock remote tool session closed")
	}
	if err := WriteMessage(s.w, resp); err != nil {
		return err
	}
	return s.rc.Flush()
}

func (s *MockRemoteToolSession) close() {
	s.sendMu.Lock()
	s.closed = true
	s.closeOnce.Do(func() {
		close(s.doneCh)
	})
	s.sendMu.Unlock()
}

// MockProcessQueryStream gives custom handlers direct access to a ProcessQuery bidi stream.
type MockProcessQueryStream struct {
	reqBody io.Reader
	w       http.ResponseWriter
	rc      *http.ResponseController
	sendMu  sync.Mutex
}

func (s *MockProcessQueryStream) Recv() (*proto.ProcessQueryRequest, error) {
	req := &proto.ProcessQueryRequest{}
	if err := ReadMessage(s.reqBody, req); err != nil {
		return nil, err
	}
	return req, nil
}

func (s *MockProcessQueryStream) Send(resp *proto.ProcessQueryResponse) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if err := WriteMessage(s.w, resp); err != nil {
		return err
	}
	return s.rc.Flush()
}

// MockCloudServer is an in-process HTTP/2 gRPC server implementing GeminiNotifyService
// and RobinService for 100% offline testing and --mock-cloud connector mode.
type MockCloudServer struct {
	ln        net.Listener
	srv       *http.Server
	url       string
	tlsConfig *tls.Config

	mu             sync.Mutex
	calls          []RecordedCall
	devices        map[string]*proto.RegisteredDevice
	tasks          map[string]*proto.VegaTask
	runs           map[string][]*proto.VegaTaskRun
	schedules      map[string]*proto.ClientRemySchedule
	goals          []*proto.ClientRemyGoal
	skills         []*proto.ClientSkill
	mcpServers     map[string]*proto.ClientCustomMcpServer
	presence       *proto.ReportClientPresenceRequest
	remoteSessions map[string]*MockRemoteToolSession
	sessionWaiters map[string][]chan struct{}

	onProcessQuery     func(ctx context.Context, stream *MockProcessQueryStream) error
	defaultInlineCall  *proto.FunctionCall
	seqCounter         atomic.Int64
	requireAuth        bool
}

// NewMockCloudServer creates and starts a loopback HTTP/2 (h2c) MockCloudServer on 127.0.0.1:0.
func NewMockCloudServer() *MockCloudServer {
	s := newMockCloudCore()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(fmt.Sprintf("rpc: mock cloud server listen: %v", err))
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)

	s.ln = ln
	s.url = "http://" + ln.Addr().String()
	s.srv = &http.Server{
		Handler:   http.HandlerFunc(s.serveHTTP),
		Protocols: protocols,
	}
	go func() {
		_ = s.srv.Serve(ln)
	}()
	return s
}

// NewMockCloudTLSServer creates and starts a loopback HTTP/2 TLS MockCloudServer
// with an ephemeral in-memory self-signed certificate for 127.0.0.1.
func NewMockCloudTLSServer() (*MockCloudServer, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert := tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
	}
	x509Cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	pool.AddCert(x509Cert)

	s := newMockCloudCore()
	s.tlsConfig = &tls.Config{
		RootCAs:    pool,
		NextProtos: []string{"h2"},
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	tlsLn := tls.NewListener(ln, &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"h2"},
	})

	protocols := new(http.Protocols)
	protocols.SetHTTP2(true)

	s.ln = tlsLn
	s.url = "https://" + ln.Addr().String()
	s.srv = &http.Server{
		Handler:   http.HandlerFunc(s.serveHTTP),
		Protocols: protocols,
	}
	go func() {
		_ = s.srv.Serve(tlsLn)
	}()
	return s, nil
}

func newMockCloudCore() *MockCloudServer {
	now := proto.TimestampFromTime(time.Now().UTC())
	s := &MockCloudServer{
		devices:        make(map[string]*proto.RegisteredDevice),
		tasks:          make(map[string]*proto.VegaTask),
		runs:           make(map[string][]*proto.VegaTaskRun),
		schedules:      make(map[string]*proto.ClientRemySchedule),
		mcpServers:     make(map[string]*proto.ClientCustomMcpServer),
		remoteSessions: make(map[string]*MockRemoteToolSession),
		sessionWaiters: make(map[string][]chan struct{}),
	}
	s.seqCounter.Store(100)
	// Seed one default sample task and schedule so UIs have data out of the box in --mock-cloud mode.
	defaultTask := &proto.VegaTask{
		TaskID:         "task-mock-1",
		Revision:       1,
		Title:          "Workspace Health Check",
		Description:    "Sample offline mock task ready for Linux Task Mode",
		Status:         1,
		CreatedAt:      now,
		UpdatedAt:      now,
		ConversationID: "conv-mock-1",
		SupportsRunNow: true,
	}
	defaultRun := &proto.VegaTaskRun{
		RunID:          "run-mock-1",
		TaskID:         defaultTask.TaskID,
		Revision:       1,
		Title:          defaultTask.Title,
		State:          3,
		Summary:        "Completed initial workspace inspection (mock cloud).",
		CreatedAt:      now,
		StartedAt:      now,
		EndedAt:        now,
		UpdatedAt:      now,
		ConversationID: defaultTask.ConversationID,
		Steps: []*proto.VegaTrajectoryStep{
			{
				State:     2,
				Timestamp: now,
				Text:      "Initialized mock cloud session",
			},
		},
	}
	s.tasks[defaultTask.TaskID] = defaultTask
	s.runs[defaultTask.TaskID] = []*proto.VegaTaskRun{defaultRun}
	s.schedules["sched-mock-1"] = &proto.ClientRemySchedule{
		ID:              "sched-mock-1",
		Title:           "Daily Summary",
		IsEnabled:       true,
		Timezone:        "UTC",
		OnTriggerPrompt: "Summarize recent changes in connected folders",
		Status:          1,
		ConversationID:  "conv-mock-1",
	}
	s.goals = []*proto.ClientRemyGoal{
		{
			ConversationID: "conv-mock-1",
			Status:         1,
			Title:          "Workspace Health Check",
			Summary:        "Offline mock goal",
			CreatedAt:      now,
			UpdatedAt:      now,
			ScheduleIDs:    []string{"sched-mock-1"},
		},
	}
	return s
}

// URL returns the server's loopback base URL.
func (s *MockCloudServer) URL() string {
	return s.url
}

// TLSConfig returns the client TLS config when started with NewMockCloudTLSServer, or nil for h2c.
func (s *MockCloudServer) TLSConfig() *tls.Config {
	return s.tlsConfig
}

// Client constructs a pre-configured *Client targeting this MockCloudServer.
func (s *MockCloudServer) Client(token string) *Client {
	return NewClient(ClientConfig{
		Endpoint: s.url,
		TokenProvider: func(context.Context) (string, error) {
			return token, nil
		},
		InsecureH2C: s.tlsConfig == nil,
		TLSConfig:   s.tlsConfig,
	})
}

// Close shuts down the mock server and terminates active streams.
func (s *MockCloudServer) Close() error {
	s.mu.Lock()
	for _, sess := range s.remoteSessions {
		sess.close()
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.srv.Shutdown(ctx)
}

// SetRequireAuth toggles whether missing Authorization header returns UNAUTHENTICATED.
func (s *MockCloudServer) SetRequireAuth(require bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requireAuth = require
}

// SetProcessQueryHandler overrides the default ProcessQuery stream handler.
func (s *MockCloudServer) SetProcessQueryHandler(fn func(ctx context.Context, stream *MockProcessQueryStream) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onProcessQuery = fn
}

// SetDefaultInlineToolCall configures the default ProcessQuery handler to emit an inline
// RobinOpRequestStream (ext 1008) carrying call and wait for RobinOpResultStream (ext 1011).
func (s *MockCloudServer) SetDefaultInlineToolCall(call *proto.FunctionCall) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.defaultInlineCall = call
}

// AddTask inserts or replaces a task (and optional initial run) in the mock store.
func (s *MockCloudServer) AddTask(task *proto.VegaTask, run *proto.VegaTaskRun) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if task != nil {
		s.tasks[task.TaskID] = task
	}
	if run != nil {
		s.runs[run.TaskID] = append(s.runs[run.TaskID], run)
	}
}

// RecordedCalls returns a snapshot of all recorded RPC calls.
func (s *MockCloudServer) RecordedCalls() []RecordedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]RecordedCall, len(s.calls))
	copy(out, s.calls)
	return out
}

// LastHeaders returns the HTTP headers of the most recent call matching path (or any call if path == "").
func (s *MockCloudServer) LastHeaders(path string) http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.calls) - 1; i >= 0; i-- {
		if path == "" || s.calls[i].Path == path {
			return s.calls[i].Headers.Clone()
		}
	}
	return nil
}

// RegisteredDevices returns a snapshot of all registered devices.
func (s *MockCloudServer) RegisteredDevices() []*proto.RegisteredDevice {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*proto.RegisteredDevice, 0, len(s.devices))
	for _, d := range s.devices {
		out = append(out, d)
	}
	return out
}

// WaitForRemoteToolSession waits until an ExecuteRemoteTools session connects for routingKey.
func (s *MockCloudServer) WaitForRemoteToolSession(ctx context.Context, routingKey string) error {
	s.mu.Lock()
	if _, ok := s.remoteSessions[routingKey]; ok {
		s.mu.Unlock()
		return nil
	}
	ch := make(chan struct{})
	s.sessionWaiters[routingKey] = append(s.sessionWaiters[routingKey], ch)
	s.mu.Unlock()

	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// DispatchRemoteToolCall pushes a FunctionCall down an open ExecuteRemoteTools stream
// identified by routingKey and waits for the client's ToolResult or ToolFailure response.
func (s *MockCloudServer) DispatchRemoteToolCall(ctx context.Context, routingKey string, call *proto.FunctionCall) (*proto.ExecuteRemoteToolsRequest, error) {
	s.mu.Lock()
	sess, ok := s.remoteSessions[routingKey]
	s.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("rpc: no active remote tool session for routing key %q", routingKey)
	}

	err := sess.Send(&proto.ExecuteRemoteToolsResponse{
		ToolCall: &proto.ClientFunctionCallArgs{
			FunctionCalls: []*proto.FunctionCall{call},
		},
		ConversationID:   routingKey,
		IsLocalExecution: true,
	})
	if err != nil {
		return nil, err
	}

	select {
	case res := <-sess.resultsCh:
		return res, nil
	case <-sess.doneCh:
		return nil, errors.New("rpc: remote tool session closed while awaiting tool result")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// CompleteRemoteToolSession sends RemoteToolSessionComplete to the connected client for routingKey.
func (s *MockCloudServer) CompleteRemoteToolSession(routingKey string) error {
	s.mu.Lock()
	sess, ok := s.remoteSessions[routingKey]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("rpc: no active remote tool session for routing key %q", routingKey)
	}
	return sess.Send(&proto.ExecuteRemoteToolsResponse{
		SessionComplete: &proto.RemoteToolSessionComplete{},
		ConversationID:  routingKey,
	})
}

func writeGRPCTrailers(w http.ResponseWriter, code int, msg string) {
	w.Header().Set(http.TrailerPrefix+"Grpc-Status", strconv.Itoa(code))
	if msg != "" {
		w.Header().Set(http.TrailerPrefix+"Grpc-Message", url.PathEscape(msg))
	}
}

func writeGRPCError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/grpc")
	w.Header().Set("Grpc-Status", strconv.Itoa(code))
	if msg != "" {
		w.Header().Set("Grpc-Message", url.PathEscape(msg))
	}
	w.WriteHeader(http.StatusOK)
}

func (s *MockCloudServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/$rpc")

	s.mu.Lock()
	s.calls = append(s.calls, RecordedCall{
		Path:    path,
		Headers: r.Header.Clone(),
		Time:    time.Now(),
	})
	requireAuth := s.requireAuth
	s.mu.Unlock()

	if r.Method != http.MethodPost {
		writeGRPCError(w, CodeInvalidArgument, "method must be POST")
		return
	}
	if requireAuth && !strings.HasPrefix(r.Header.Get(HeaderAuthorization), "Bearer ") {
		writeGRPCError(w, CodeUnauthenticated, "missing bearer authorization header")
		return
	}

	switch path {
	case GeminiNotifyServicePrefix + "RegisterDevice":
		s.handleUnary(w, r, &proto.RegisterDeviceRequest{}, s.handleRegisterDevice)
	case GeminiNotifyServicePrefix + "ListDevices":
		s.handleUnary(w, r, &proto.ListDevicesRequest{}, s.handleListDevices)
	case GeminiNotifyServicePrefix + "ExecuteRemoteTools":
		s.handleExecuteRemoteTools(w, r)

	case RobinServicePrefix + "ProcessQuery":
		s.handleProcessQuery(w, r)
	case RobinServicePrefix + "ProcessSession":
		s.handleProcessSession(w, r)
	case RobinServicePrefix + "ListVegaTasks":
		s.handleUnary(w, r, &proto.ListVegaTasksRequest{}, s.handleListVegaTasks)
	case RobinServicePrefix + "GetVegaTask":
		s.handleUnary(w, r, &proto.GetVegaTaskRequest{}, s.handleGetVegaTask)
	case RobinServicePrefix + "ListVegaTaskRuns":
		s.handleUnary(w, r, &proto.ListVegaTaskRunsRequest{}, s.handleListVegaTaskRuns)
	case RobinServicePrefix + "GetVegaTaskRun":
		s.handleUnary(w, r, &proto.GetVegaTaskRunRequest{}, s.handleGetVegaTaskRun)
	case RobinServicePrefix + "ApplyVegaTaskAction":
		s.handleUnary(w, r, &proto.ApplyVegaTaskActionRequest{}, s.handleApplyVegaTaskAction)
	case RobinServicePrefix + "PauseTask":
		s.handleUnary(w, r, &proto.PauseTaskRequest{}, s.handlePauseTask)
	case RobinServicePrefix + "ResumeTask":
		s.handleUnary(w, r, &proto.ResumeTaskRequest{}, s.handleResumeTask)
	case RobinServicePrefix + "StopInProgressWork":
		s.handleUnary(w, r, &proto.StopInProgressWorkRequest{}, s.handleStopInProgressWork)
	case RobinServicePrefix + "CreateRemySchedule":
		s.handleUnary(w, r, &proto.CreateRemyScheduleRequest{}, s.handleCreateRemySchedule)
	case RobinServicePrefix + "ListRemySchedules":
		s.handleUnary(w, r, &proto.ListRemySchedulesRequest{}, s.handleListRemySchedules)
	case RobinServicePrefix + "ExecuteRemySchedule":
		s.handleUnary(w, r, &proto.ExecuteRemyScheduleRequest{}, s.handleExecuteRemySchedule)
	case RobinServicePrefix + "ListRemyGoals":
		s.handleUnary(w, r, &proto.ListRemyGoalsRequest{}, s.handleListRemyGoals)
	case RobinServicePrefix + "ListSkills":
		s.handleUnary(w, r, &proto.ListSkillsRequest{}, s.handleListSkills)
	case RobinServicePrefix + "ListCustomMcpServers":
		s.handleUnary(w, r, &proto.ListCustomMcpServersRequest{}, s.handleListCustomMcpServers)
	case RobinServicePrefix + "CreateCustomMcpServer":
		s.handleUnary(w, r, &proto.CreateCustomMcpServerRequest{}, s.handleCreateCustomMcpServer)
	case RobinServicePrefix + "ReportClientPresence":
		s.handleUnary(w, r, &proto.ReportClientPresenceRequest{}, s.handleReportClientPresence)
	default:
		writeGRPCError(w, CodeUnimplemented, "unknown method "+path)
	}
}

func (s *MockCloudServer) handleUnary(
	w http.ResponseWriter,
	r *http.Request,
	req proto.Message,
	fn func(proto.Message) (proto.Message, int, string),
) {
	if err := ReadMessage(r.Body, req); err != nil && !errors.Is(err, io.EOF) {
		writeGRPCError(w, CodeInvalidArgument, err.Error())
		return
	}
	resp, code, msg := fn(req)
	if code != CodeOK {
		writeGRPCError(w, code, msg)
		return
	}
	w.Header().Set("Content-Type", "application/grpc")
	w.Header().Set("Trailer", "Grpc-Status, Grpc-Message")
	w.WriteHeader(http.StatusOK)
	if err := WriteMessage(w, resp); err != nil {
		writeGRPCTrailers(w, CodeInternal, err.Error())
		return
	}
	writeGRPCTrailers(w, CodeOK, "")
}

func (s *MockCloudServer) handleRegisterDevice(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.RegisterDeviceRequest)
	s.mu.Lock()
	defer s.mu.Unlock()

	devID := "mock-device-1"
	if req.DesktopDeviceInfo != nil && req.DesktopDeviceInfo.DeviceID != "" {
		devID = req.DesktopDeviceInfo.DeviceID
	}
	token := req.FCMToken
	if token == "" {
		token = "mock-delivery-" + devID
	}
	if req.DesktopDeviceInfo != nil {
		req.DesktopDeviceInfo.LastRegisteredTime = proto.TimestampFromTime(time.Now().UTC())
	}
	s.devices[devID] = &proto.RegisteredDevice{
		DeliveryToken:     token,
		DesktopDeviceInfo: req.DesktopDeviceInfo,
	}
	fcmEnc := proto.NewEncoder()
	fcmEnc.AppendString(1, token)
	addrEnc := proto.NewEncoder()
	addrEnc.AppendBytes(1, fcmEnc.Bytes())

	targetSurface := req.TargetSurface
	if targetSurface == 0 {
		targetSurface = proto.DeviceTargetSurfaceLinux
	}
	appVersion := ""
	if req.DeviceInfo != nil {
		appVersion = req.DeviceInfo.AppVersion
	}

	return &proto.RegisterDeviceResponse{
		ResponseMetadata: &proto.ResponseMetadata{},
		FCMToken:         token,
		DeviceRegistration: &proto.DeviceRegistration{
			TargetSurface: targetSurface,
			DeviceID: &proto.CoreDeviceId{
				ClientInstanceID:  devID,
				CanonicalDeviceID: devID,
			},
			DeliveryAddress: addrEnc.Bytes(),
			AppVersion:      appVersion,
			GeminiMacosInfo: req.DesktopDeviceInfo,
		},
	}, CodeOK, ""
}

func (s *MockCloudServer) handleListDevices(m proto.Message) (proto.Message, int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	devs := make([]*proto.RegisteredDevice, 0, len(s.devices))
	for _, d := range s.devices {
		devs = append(devs, d)
	}
	return &proto.ListDevicesResponse{
		Devices:          devs,
		ResponseMetadata: &proto.ResponseMetadata{},
	}, CodeOK, ""
}

func (s *MockCloudServer) handleExecuteRemoteTools(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/grpc")
	w.Header().Set("Trailer", "Grpc-Status, Grpc-Message")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	var sess *MockRemoteToolSession
	trailerCode := CodeOK
	trailerMsg := ""
	defer func() {
		if sess != nil {
			sess.close()
			s.mu.Lock()
			if cur, ok := s.remoteSessions[sess.SessionRoutingKey]; ok && cur == sess {
				delete(s.remoteSessions, sess.SessionRoutingKey)
			}
			s.mu.Unlock()
		}
		writeGRPCTrailers(w, trailerCode, trailerMsg)
	}()

	for {
		req := &proto.ExecuteRemoteToolsRequest{}
		err := ReadMessage(r.Body, req)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
				return
			}
			trailerCode = CodeInternal
			trailerMsg = err.Error()
			return
		}

		if req.Connect != nil {
			sessID := fmt.Sprintf("mock-rt-sess-%d", s.seqCounter.Add(1))
			rk := req.Connect.SessionRoutingKey
			sess = &MockRemoteToolSession{
				SessionID:         sessID,
				SessionRoutingKey: rk,
				DeviceID:          req.Connect.DeviceID,
				w:                 w,
				rc:                rc,
				resultsCh:         make(chan *proto.ExecuteRemoteToolsRequest, 16),
				doneCh:            make(chan struct{}),
			}
			s.mu.Lock()
			s.remoteSessions[rk] = sess
			waiters := s.sessionWaiters[rk]
			delete(s.sessionWaiters, rk)
			s.mu.Unlock()
			for _, ch := range waiters {
				close(ch)
			}

			if err := sess.Send(&proto.ExecuteRemoteToolsResponse{
				ConnectAck: &proto.RemoteToolConnectResponse{
					Connected: true,
					SessionID: sessID,
				},
				ConversationID:   rk,
				IsLocalExecution: true,
			}); err != nil {
				trailerCode = CodeInternal
				trailerMsg = err.Error()
				return
			}
			continue
		}

		if sess != nil && (req.ToolResult != nil || req.ToolFailure != nil) {
			select {
			case sess.resultsCh <- req:
			case <-r.Context().Done():
				trailerCode = CodeCancelled
				trailerMsg = "cancelled"
				return
			}
		}
	}
}

func (s *MockCloudServer) handleProcessQuery(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/grpc")
	w.Header().Set("Trailer", "Grpc-Status, Grpc-Message")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	stream := &MockProcessQueryStream{
		reqBody: r.Body,
		w:       w,
		rc:      rc,
	}

	s.mu.Lock()
	custom := s.onProcessQuery
	inlineCall := s.defaultInlineCall
	s.mu.Unlock()

	if custom != nil {
		if err := custom(r.Context(), stream); err != nil {
			var se *StatusError
			if errors.As(err, &se) {
				writeGRPCTrailers(w, se.Code, se.Message)
			} else {
				writeGRPCTrailers(w, CodeInternal, err.Error())
			}
			return
		}
		writeGRPCTrailers(w, CodeOK, "")
		return
	}

	// Default offline ProcessQuery lifecycle:
	// 1. Read Initial (ext 1000), ClientToolsUpdate (ext 1013), PrefetchInput (ext 1007).
	// 2. Emit InitialResponse (ext 1000), ClientToolsUpdateResponse (ext 1013), ContinuationIdentifiersResponse (ext 1014).
	// 3. Optionally execute inline tool call (ext 1008 -> wait ext 1011).
	// 4. Stream ClientGenerateResponseStream (ext 1003) and HalfCloseResponse (ext 1009).
	var convID string
	var prompt string
	var turnSeq int32
	sentInitial := false

	for {
		req, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			writeGRPCTrailers(w, CodeInternal, err.Error())
			return
		}
		if req.TurnSequenceNumber > 0 {
			turnSeq = req.TurnSequenceNumber
		}
		if req.Initial != nil {
			if req.Initial.ContinuationIdentifiers != nil && req.Initial.ContinuationIdentifiers.ConversationID != "" {
				convID = req.Initial.ContinuationIdentifiers.ConversationID
			}
			if convID == "" {
				convID = fmt.Sprintf("conv-mock-%d", s.seqCounter.Add(1))
			}
			if !sentInitial {
				sentInitial = true
				_ = stream.Send(&proto.ProcessQueryResponse{
					TurnSequenceNumber: turnSeq,
					Initial: &proto.ProcessQueryInitialResponse{
						ResponseMetadata: &proto.ResponseMetadata{},
					},
				})
				_ = stream.Send(&proto.ProcessQueryResponse{
					TurnSequenceNumber: turnSeq,
					ContinuationIdentifiers: &proto.ContinuationIdentifiersResponse{
						ConversationID:           convID,
						SessionContinuationToken: []byte("mock-cont-token"),
					},
				})
			}
		}
		if req.ClientToolsUpdate != nil {
			_ = stream.Send(&proto.ProcessQueryResponse{
				TurnSequenceNumber: turnSeq,
				ClientToolsUpdateResponse: &proto.ClientToolsUpdateResponse{
					ID: req.ClientToolsUpdate.ID,
				},
			})
		}
		if req.PrefetchInput != nil {
			if req.PrefetchInput.Prompt != "" {
				prompt = req.PrefetchInput.Prompt
			}
			if req.PrefetchInput.Commit {
				break
			}
		}
		if req.CancelRequest != nil {
			writeGRPCTrailers(w, CodeCancelled, "cancelled by client")
			return
		}
	}

	if convID == "" {
		convID = fmt.Sprintf("conv-mock-%d", s.seqCounter.Add(1))
	}

	var toolSummary string
	if inlineCall != nil {
		payload, _ := (&proto.ClientFunctionCallArgs{
			FunctionCalls: []*proto.FunctionCall{inlineCall},
		}).MarshalPB()
		_ = stream.Send(&proto.ProcessQueryResponse{
			TurnSequenceNumber: turnSeq,
			Execution: &proto.RobinOpRequestStream{
				RobinOpRequest: &proto.RobinOpRequest{
					ID: &proto.RobinOpRequestID{Value: []byte(inlineCall.ID)},
					RobinOp: &proto.RobinOp{
						RobinOpName:       1,
						MutatingOpPayload: payload,
						ExpectsResult:     true,
					},
				},
			},
		})
		// Wait for ext 1011 RobinOpResultStream from client.
		for {
			resReq, err := stream.Recv()
			if err != nil {
				break
			}
			if resReq.ExecutionResult != nil && resReq.ExecutionResult.RobinOpResult != nil {
				res := resReq.ExecutionResult.RobinOpResult
				if res.Success != nil && res.Success.ExecutionSuccessArgs != nil && res.Success.ExecutionSuccessArgs.FunctionCallResult != nil {
					frs := res.Success.ExecutionSuccessArgs.FunctionCallResult.FunctionResponses
					if len(frs) > 0 {
						toolSummary = fmt.Sprintf(" (inline tool %s returned %v)", frs[0].Name, frs[0].Response.AsMap())
					}
				}
				break
			}
		}
	}

	// Record/update a VegaTask for this turn so ListVegaTasks sees it.
	now := proto.TimestampFromTime(time.Now().UTC())
	taskID := "task-" + convID
	title := prompt
	if title == "" {
		title = "Mock Task " + convID
	}
	if len(title) > 64 {
		title = title[:64]
	}
	replyText := fmt.Sprintf("[mock-cloud] Completed task for prompt: %q%s", prompt, toolSummary)

	s.mu.Lock()
	s.tasks[taskID] = &proto.VegaTask{
		TaskID:         taskID,
		Revision:       1,
		Title:          title,
		Description:    prompt,
		Status:         2,
		CreatedAt:      now,
		UpdatedAt:      now,
		ConversationID: convID,
		SupportsRunNow: true,
	}
	runID := fmt.Sprintf("run-%d", s.seqCounter.Add(1))
	s.runs[taskID] = append(s.runs[taskID], &proto.VegaTaskRun{
		RunID:          runID,
		TaskID:         taskID,
		Revision:       1,
		Title:          title,
		State:          3,
		Summary:        replyText,
		CreatedAt:      now,
		StartedAt:      now,
		EndedAt:        now,
		UpdatedAt:      now,
		ConversationID: convID,
	})
	s.mu.Unlock()

	_ = stream.Send(&proto.ProcessQueryResponse{
		TurnSequenceNumber: turnSeq,
		ClientGenerate: &proto.ClientGenerateResponseStream{
			Response: &proto.ClientGenerateResponse{
				ModelResponses: []*proto.ModelResponse{
					{
						ResponseID:            "resp-" + convID,
						TextResponse:          &proto.DisplayText{Text: replyText},
						ShareableTextResponse: replyText,
						CompletenessState:     1,
					},
				},
				Identifiers: &proto.ResponseIdentifiers{
					ConversationID: convID,
					RequestID:      runID,
				},
				TitleUpdate:            &proto.TitleUpdate{NewTitle: title},
				IsMessageTreeCompleted: true,
				ResponseMetadata:       &proto.ResponseMetadata{},
			},
		},
	})
	_ = stream.Send(&proto.ProcessQueryResponse{
		TurnSequenceNumber: turnSeq,
		ClientGenerate: &proto.ClientGenerateResponseStream{
			EndOfData: &proto.Empty{},
		},
	})
	_ = stream.Send(&proto.ProcessQueryResponse{
		TurnSequenceNumber: turnSeq,
		HalfClose:          &proto.Empty{},
	})
	writeGRPCTrailers(w, CodeOK, "")
}

func (s *MockCloudServer) handleProcessSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/grpc")
	w.Header().Set("Trailer", "Grpc-Status, Grpc-Message")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	for {
		req := &proto.ProcessSessionRequest{}
		err := ReadMessage(r.Body, req)
		if err != nil {
			if errors.Is(err, io.EOF) {
				writeGRPCTrailers(w, CodeOK, "")
				return
			}
			writeGRPCTrailers(w, CodeInternal, err.Error())
			return
		}
		if req.InitialRequest != nil {
			_ = WriteMessage(w, &proto.ProcessSessionResponse{
				InitialResponse: &proto.ProcessSessionInitialResponse{
					ResponseMetadata:         &proto.ResponseMetadata{},
					SessionRecoveryDataToken: []byte("mock-recovery-token"),
				},
			})
			_ = rc.Flush()
		}
		if req.Ping != nil {
			_ = WriteMessage(w, &proto.ProcessSessionResponse{
				Pong: &proto.SessionPong{ID: req.Ping.ID},
			})
			_ = rc.Flush()
		}
		if req.Disconnect != nil {
			_ = WriteMessage(w, &proto.ProcessSessionResponse{
				DisconnectConfirmed: &proto.Empty{},
			})
			_ = rc.Flush()
			writeGRPCTrailers(w, CodeOK, "")
			return
		}
	}
}

func (s *MockCloudServer) handleListVegaTasks(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.ListVegaTasksRequest)
	s.mu.Lock()
	defer s.mu.Unlock()
	var tasks []*proto.VegaTask
	for _, t := range s.tasks {
		if req.ScheduledOnly && t.Schedule == nil {
			continue
		}
		tasks = append(tasks, t)
	}
	return &proto.ListVegaTasksResponse{
		Tasks:            tasks,
		TotalSize:        int32(len(tasks)),
		ResponseMetadata: &proto.ResponseMetadata{},
	}, CodeOK, ""
}

func (s *MockCloudServer) handleGetVegaTask(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.GetVegaTaskRequest)
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[req.TaskID]
	if !ok {
		return nil, CodeNotFound, "task not found: " + req.TaskID
	}
	return &proto.GetVegaTaskResponse{
		Task:             t,
		ResponseMetadata: &proto.ResponseMetadata{},
	}, CodeOK, ""
}

func (s *MockCloudServer) handleListVegaTaskRuns(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.ListVegaTaskRunsRequest)
	s.mu.Lock()
	defer s.mu.Unlock()
	return &proto.ListVegaTaskRunsResponse{
		Runs:             append([]*proto.VegaTaskRun(nil), s.runs[req.TaskID]...),
		ResponseMetadata: &proto.ResponseMetadata{},
	}, CodeOK, ""
}

func (s *MockCloudServer) handleGetVegaTaskRun(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.GetVegaTaskRunRequest)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, list := range s.runs {
		for _, r := range list {
			if r.RunID == req.RunID {
				return &proto.GetVegaTaskRunResponse{
					Run:              r,
					ResponseMetadata: &proto.ResponseMetadata{},
				}, CodeOK, ""
			}
		}
	}
	return nil, CodeNotFound, "task run not found: " + req.RunID
}

func (s *MockCloudServer) handleApplyVegaTaskAction(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.ApplyVegaTaskActionRequest)
	if req.Action == nil {
		return nil, CodeInvalidArgument, "missing action"
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	t, ok := s.tasks[req.Action.TaskID]
	if !ok {
		return nil, CodeNotFound, "task not found: " + req.Action.TaskID
	}
	t.Revision++
	t.UpdatedAt = proto.TimestampFromTime(time.Now().UTC())
	if req.Action.Edit != nil && req.Action.Edit.Task != nil {
		if req.Action.Edit.Task.Title != "" {
			t.Title = req.Action.Edit.Task.Title
		}
		if req.Action.Edit.Task.Description != "" {
			t.Description = req.Action.Edit.Task.Description
		}
	}
	if req.Action.Control != 0 {
		t.Status = req.Action.Control
	}
	return &proto.ApplyVegaTaskActionResponse{
		ClientActionID:   req.Action.ClientActionID,
		Code:             0,
		Message:          "ok",
		Current:          &proto.VegaTaskUpdate{Task: t},
		ResponseMetadata: &proto.ResponseMetadata{},
	}, CodeOK, ""
}

func (s *MockCloudServer) handlePauseTask(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.PauseTaskRequest)
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tasks[req.TaskID]; ok {
		t.Status = 3 // paused
		t.Revision++
	}
	return &proto.PauseTaskResponse{ResponseMetadata: &proto.ResponseMetadata{}}, CodeOK, ""
}

func (s *MockCloudServer) handleResumeTask(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.ResumeTaskRequest)
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tasks[req.TaskID]; ok {
		t.Status = 1 // active
		t.Revision++
	}
	return &proto.ResumeTaskResponse{ResponseMetadata: &proto.ResponseMetadata{}}, CodeOK, ""
}

func (s *MockCloudServer) handleStopInProgressWork(m proto.Message) (proto.Message, int, string) {
	return &proto.StopInProgressWorkResponse{ResponseMetadata: &proto.ResponseMetadata{}}, CodeOK, ""
}

func (s *MockCloudServer) handleCreateRemySchedule(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.CreateRemyScheduleRequest)
	s.mu.Lock()
	defer s.mu.Unlock()
	sc := req.Schedule
	if sc == nil {
		sc = &proto.ClientRemySchedule{}
	}
	if sc.ID == "" {
		sc.ID = fmt.Sprintf("sched-mock-%d", s.seqCounter.Add(1))
	}
	s.schedules[sc.ID] = sc
	return &proto.CreateRemyScheduleResponse{
		Schedule:         sc,
		ResponseMetadata: &proto.ResponseMetadata{},
	}, CodeOK, ""
}

func (s *MockCloudServer) handleListRemySchedules(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.ListRemySchedulesRequest)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*proto.ClientRemySchedule, 0, len(s.schedules))
	for _, sc := range s.schedules {
		if req.OnlyEnabled && !sc.IsEnabled {
			continue
		}
		out = append(out, sc)
	}
	return &proto.ListRemySchedulesResponse{
		Schedules:        out,
		ResponseMetadata: &proto.ResponseMetadata{},
	}, CodeOK, ""
}

func (s *MockCloudServer) handleExecuteRemySchedule(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.ExecuteRemyScheduleRequest)
	s.mu.Lock()
	defer s.mu.Unlock()
	sc, ok := s.schedules[req.ScheduleID]
	if !ok {
		return nil, CodeNotFound, "schedule not found: " + req.ScheduleID
	}
	sc.LastRunAt = proto.TimestampFromTime(time.Now().UTC())
	return &proto.ExecuteRemyScheduleResponse{ResponseMetadata: &proto.ResponseMetadata{}}, CodeOK, ""
}

func (s *MockCloudServer) handleListRemyGoals(m proto.Message) (proto.Message, int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &proto.ListRemyGoalsResponse{
		Goals:            append([]*proto.ClientRemyGoal(nil), s.goals...),
		ResponseMetadata: &proto.ResponseMetadata{},
	}, CodeOK, ""
}

func (s *MockCloudServer) handleListSkills(m proto.Message) (proto.Message, int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &proto.ListSkillsResponse{
		Skills:           append([]*proto.ClientSkill(nil), s.skills...),
		ResponseMetadata: &proto.ResponseMetadata{},
	}, CodeOK, ""
}

func (s *MockCloudServer) handleListCustomMcpServers(m proto.Message) (proto.Message, int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*proto.ClientCustomMcpServer, 0, len(s.mcpServers))
	for _, srv := range s.mcpServers {
		out = append(out, srv)
	}
	return &proto.ListCustomMcpServersResponse{
		Servers:          out,
		ResponseMetadata: &proto.ResponseMetadata{},
	}, CodeOK, ""
}

func (s *MockCloudServer) handleCreateCustomMcpServer(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.CreateCustomMcpServerRequest)
	s.mu.Lock()
	defer s.mu.Unlock()
	srv := req.CustomMcpServer
	if srv == nil {
		srv = &proto.ClientCustomMcpServer{}
	}
	if srv.ServerID == "" {
		srv.ServerID = fmt.Sprintf("mcp-mock-%d", s.seqCounter.Add(1))
	}
	srv.UpdateTime = proto.TimestampFromTime(time.Now().UTC())
	s.mcpServers[srv.ServerID] = srv
	return &proto.CreateCustomMcpServerResponse{
		CustomMcpServer:  srv,
		ResponseMetadata: &proto.ResponseMetadata{},
	}, CodeOK, ""
}

func (s *MockCloudServer) handleReportClientPresence(m proto.Message) (proto.Message, int, string) {
	req := m.(*proto.ReportClientPresenceRequest)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presence = req
	return &proto.ReportClientPresenceResponse{ResponseMetadata: &proto.ResponseMetadata{}}, CodeOK, ""
}
