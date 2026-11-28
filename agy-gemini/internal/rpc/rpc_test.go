package rpc

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"agy-gemini/internal/proto"
)

func TestGRPCFraming(t *testing.T) {
	payload := []byte("hello-grpc-frame")
	frame := EncodeFrame(payload)
	if len(frame) != 5+len(payload) || frame[0] != 0 {
		t.Fatalf("unexpected frame header: %x", frame[:5])
	}
	got, err := ReadFrame(bytes.NewReader(frame))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("ReadFrame got (%q, %v)", got, err)
	}

	// Empty frame round-trip
	emptyFrame := EncodeFrame(nil)
	gotEmpty, err := ReadFrame(bytes.NewReader(emptyFrame))
	if err != nil || len(gotEmpty) != 0 {
		t.Fatalf("empty frame got (%x, %v)", gotEmpty, err)
	}

	// Gzip-compressed incoming frame
	var gzBuf bytes.Buffer
	zw := gzip.NewWriter(&gzBuf)
	_, _ = zw.Write(payload)
	_ = zw.Close()
	gzFrame := make([]byte, 5+gzBuf.Len())
	gzFrame[0] = 1
	binary.BigEndian.PutUint32(gzFrame[1:5], uint32(gzBuf.Len()))
	copy(gzFrame[5:], gzBuf.Bytes())

	gotGZ, err := ReadFrame(bytes.NewReader(gzFrame))
	if err != nil || !bytes.Equal(gotGZ, payload) {
		t.Fatalf("gzip ReadFrame got (%q, %v)", gotGZ, err)
	}

	// Clean EOF at boundary
	if _, err := ReadFrame(bytes.NewReader(nil)); !errors.Is(err, io.EOF) {
		t.Fatalf("expected io.EOF, got %v", err)
	}

	// Truncated header
	if _, err := ReadFrame(bytes.NewReader([]byte{0x00, 0x01})); err == nil {
		t.Fatalf("expected error on truncated header")
	}
}

func TestMacOSHeadersAndUnaryRPCs(t *testing.T) {
	srv := NewMockCloudServer()
	defer srv.Close()
	srv.SetRequireAuth(true)

	extBin := []byte{0x08, 0x01, 0x12, 0x03, 'a', 'b', 'c'}
	client := NewClient(ClientConfig{
		Endpoint: srv.URL(),
		TokenProvider: func(context.Context) (string, error) {
			return "test-offline-token-xyz", nil
		},
		ServerToken:  "mendel-srv-token",
		ClientPCtx:   "pctx-123",
		Ext525004135: extBin,
		InsecureH2C:  true,
	})
	defer client.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. RegisterDevice
	regResp, err := client.RegisterDevice(ctx, &proto.RegisterDeviceRequest{
		FCMToken: "fake-fcm",
		DeviceInfo: &proto.DeviceInfo{
			AppVersion: "1.24.3",
		},
		DesktopDeviceInfo: &proto.DesktopDeviceInfo{
			DeviceID:            "linux-dev-01",
			DeviceName:          "Linux Test Box",
			EnableRemoteCommand: true,
			ConnectedFolders:    []*proto.ConnectedFolder{{Name: "/home/test/repo"}},
			ToolDeclarations: []*proto.ToolDeclaration{
				{
					Name:        "list_dir",
					Description: "List directory",
					Parameters: proto.GenAISchemaFromJSONSchema(map[string]any{
						"type": "object",
						"properties": map[string]any{
							"DirectoryPath": map[string]any{"type": "string"},
						},
						"required": []any{"DirectoryPath"},
					}),
				},
			},
		},
		TargetSurface: proto.DeviceTargetSurfaceLinux,
	})
	if err != nil {
		t.Fatalf("RegisterDevice: %v", err)
	}
	if regResp.DeviceRegistration == nil ||
		regResp.DeviceRegistration.TargetSurface != proto.DeviceTargetSurfaceLinux ||
		regResp.DeviceRegistration.DeviceID == nil ||
		regResp.DeviceRegistration.DeviceID.ClientInstanceID != "linux-dev-01" ||
		regResp.DeviceRegistration.AppVersion != "1.24.3" ||
		len(regResp.DeviceRegistration.DeliveryAddress) == 0 {
		t.Fatalf("unexpected RegisterDeviceResponse: %+v", regResp)
	}
	// Verify wire tag 1 on DeviceRegistration is varint (matching .assistant.proactive.DeviceRegistration)
	regRaw, err := proto.Marshal(regResp.DeviceRegistration)
	if err != nil {
		t.Fatalf("marshal DeviceRegistration: %v", err)
	}
	rd := proto.NewDecoder(regRaw)
	if fn, wt, err := rd.NextTag(); err != nil || fn != 1 || wt != proto.WireVarint {
		t.Fatalf("DeviceRegistration first tag = (%d, %v, %v), want (1, WireVarint, nil)", fn, wt, err)
	}

	// Verify exact macOS headers received by server
	hdr := srv.LastHeaders(GeminiNotifyServicePrefix + "RegisterDevice")
	if hdr == nil {
		t.Fatalf("no recorded headers for RegisterDevice")
	}
	wantHeaders := map[string]string{
		"Content-Type":       "application/grpc",
		HeaderAuthorization:  "Bearer test-offline-token-xyz",
		HeaderAPIKey:         DefaultAPIKey,
		HeaderBundleID:       DefaultBundleID,
		HeaderUserAgent:      DefaultUserAgent,
		HeaderServerToken:    "mendel-srv-token",
		HeaderClientPCtx:     "pctx-123",
		HeaderExt525004135:   base64.RawStdEncoding.EncodeToString(extBin),
	}
	for k, want := range wantHeaders {
		if got := hdr.Get(k); got != want {
			t.Errorf("header %s = %q, want %q", k, got, want)
		}
	}

	// 2. ListDevices
	listDevResp, err := client.ListDevices(ctx, &proto.ListDevicesRequest{GaiaID: 12345})
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	if len(listDevResp.Devices) != 1 || listDevResp.Devices[0].DesktopDeviceInfo.DeviceName != "Linux Test Box" {
		t.Fatalf("unexpected ListDevicesResponse: %+v", listDevResp)
	}

	// 3. Vega Tasks unary suite
	tasksResp, err := client.ListVegaTasks(ctx, &proto.ListVegaTasksRequest{})
	if err != nil || len(tasksResp.Tasks) == 0 {
		t.Fatalf("ListVegaTasks: (%+v, %v)", tasksResp, err)
	}
	taskID := tasksResp.Tasks[0].TaskID

	getTaskResp, err := client.GetVegaTask(ctx, &proto.GetVegaTaskRequest{TaskID: taskID})
	if err != nil || getTaskResp.Task.TaskID != taskID {
		t.Fatalf("GetVegaTask: (%+v, %v)", getTaskResp, err)
	}

	runsResp, err := client.ListVegaTaskRuns(ctx, &proto.ListVegaTaskRunsRequest{TaskID: taskID})
	if err != nil || len(runsResp.Runs) == 0 {
		t.Fatalf("ListVegaTaskRuns: (%+v, %v)", runsResp, err)
	}
	runResp, err := client.GetVegaTaskRun(ctx, &proto.GetVegaTaskRunRequest{RunID: runsResp.Runs[0].RunID})
	if err != nil || runResp.Run.RunID != runsResp.Runs[0].RunID {
		t.Fatalf("GetVegaTaskRun: (%+v, %v)", runResp, err)
	}

	actResp, err := client.ApplyVegaTaskAction(ctx, &proto.ApplyVegaTaskActionRequest{
		Action: &proto.VegaTaskAction{
			ClientActionID: "act-99",
			TaskID:         taskID,
			Edit: &proto.VegaEditTask{
				Task: &proto.VegaTask{Title: "Updated Task Title"},
			},
		},
	})
	if err != nil || actResp.Current.Task.Title != "Updated Task Title" {
		t.Fatalf("ApplyVegaTaskAction: (%+v, %v)", actResp, err)
	}

	if _, err := client.PauseTask(ctx, &proto.PauseTaskRequest{TaskID: taskID}); err != nil {
		t.Fatalf("PauseTask: %v", err)
	}
	if _, err := client.ResumeTask(ctx, &proto.ResumeTaskRequest{TaskID: taskID}); err != nil {
		t.Fatalf("ResumeTask: %v", err)
	}
	if _, err := client.StopInProgressWork(ctx, &proto.StopInProgressWorkRequest{}); err != nil {
		t.Fatalf("StopInProgressWork: %v", err)
	}

	// 4. Remy Schedules, Goals, Skills, Custom MCP, Presence
	createdSched, err := client.CreateRemySchedule(ctx, &proto.CreateRemyScheduleRequest{
		Schedule: &proto.ClientRemySchedule{
			Title:           "Hourly Lint",
			IsEnabled:       true,
			OnTriggerPrompt: "Run go vet",
		},
	})
	if err != nil || createdSched.Schedule.ID == "" {
		t.Fatalf("CreateRemySchedule: (%+v, %v)", createdSched, err)
	}
	scheds, err := client.ListRemySchedules(ctx, &proto.ListRemySchedulesRequest{OnlyEnabled: true})
	if err != nil || len(scheds.Schedules) < 2 {
		t.Fatalf("ListRemySchedules: (%+v, %v)", scheds, err)
	}
	if _, err := client.ExecuteRemySchedule(ctx, &proto.ExecuteRemyScheduleRequest{ScheduleID: createdSched.Schedule.ID}); err != nil {
		t.Fatalf("ExecuteRemySchedule: %v", err)
	}
	goals, err := client.ListRemyGoals(ctx, &proto.ListRemyGoalsRequest{})
	if err != nil || len(goals.Goals) == 0 {
		t.Fatalf("ListRemyGoals: (%+v, %v)", goals, err)
	}
	if _, err := client.ListSkills(ctx, &proto.ListSkillsRequest{IncludeContent: true}); err != nil {
		t.Fatalf("ListSkills: %v", err)
	}
	mcpCreated, err := client.CreateCustomMcpServer(ctx, &proto.CreateCustomMcpServerRequest{
		CustomMcpServer: &proto.ClientCustomMcpServer{
			DisplayName: "Local Git MCP",
			URL:         "http://127.0.0.1:9999/mcp",
		},
	})
	if err != nil || mcpCreated.CustomMcpServer.ServerID == "" {
		t.Fatalf("CreateCustomMcpServer: (%+v, %v)", mcpCreated, err)
	}
	mcpList, err := client.ListCustomMcpServers(ctx, &proto.ListCustomMcpServersRequest{})
	if err != nil || len(mcpList.Servers) != 1 {
		t.Fatalf("ListCustomMcpServers: (%+v, %v)", mcpList, err)
	}
	if _, err := client.ReportClientPresence(ctx, &proto.ReportClientPresenceRequest{
		FocusedConversationID: "conv-mock-1",
		IsVisible:             true,
	}); err != nil {
		t.Fatalf("ReportClientPresence: %v", err)
	}

	// 5. gRPC Status Error (NotFound)
	_, err = client.GetVegaTask(ctx, &proto.GetVegaTaskRequest{TaskID: "does-not-exist"})
	var se *StatusError
	if !errors.As(err, &se) || se.Code != CodeNotFound {
		t.Fatalf("expected StatusError(CodeNotFound), got %v", err)
	}

	// 6. Unauthorized error when token missing
	unauthClient := NewClient(ClientConfig{
		Endpoint:    srv.URL(),
		InsecureH2C: true,
	})
	defer unauthClient.CloseIdleConnections()
	_, err = unauthClient.ListVegaTasks(ctx, &proto.ListVegaTasksRequest{})
	if !errors.As(err, &se) || se.Code != CodeUnauthenticated {
		t.Fatalf("expected StatusError(CodeUnauthenticated), got %v", err)
	}
}

func TestHTTP2TLSLoopbackAndOnePlatformPrefix(t *testing.T) {
	srv, err := NewMockCloudTLSServer()
	if err != nil {
		t.Fatalf("NewMockCloudTLSServer: %v", err)
	}
	defer srv.Close()

	client := NewClient(ClientConfig{
		Endpoint:             srv.URL(),
		TokenProvider:        func(context.Context) (string, error) { return "tls-token", nil },
		TLSConfig:            srv.TLSConfig(),
		UseOnePlatformPrefix: true,
	})
	defer client.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := client.ListVegaTasks(ctx, &proto.ListVegaTasksRequest{})
	if err != nil || len(resp.Tasks) == 0 {
		t.Fatalf("TLS ListVegaTasks failed: (%+v, %v)", resp, err)
	}
}

func TestExecuteRemoteToolsBidiLoop(t *testing.T) {
	srv := NewMockCloudServer()
	defer srv.Close()

	client := srv.Client("bidi-token")
	defer client.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stream, err := client.ExecuteRemoteTools(ctx)
	if err != nil {
		t.Fatalf("ExecuteRemoteTools: %v", err)
	}
	defer stream.Close()

	const routingKey = "conv-bidi-42"
	if err := stream.Send(&proto.ExecuteRemoteToolsRequest{
		Connect: &proto.RemoteToolConnectRequest{
			SessionRoutingKey: routingKey,
			DeviceID:          "dev-linux-42",
			RoutingToken:      []byte("rt-tok"),
		},
	}); err != nil {
		t.Fatalf("Send Connect: %v", err)
	}

	ack, err := stream.Recv()
	if err != nil {
		t.Fatalf("Recv ConnectAck: %v", err)
	}
	if ack.ConnectAck == nil || !ack.ConnectAck.Connected || ack.ConnectAck.SessionID == "" {
		t.Fatalf("unexpected ConnectAck: %+v", ack)
	}

	// Simulate cloud backend dispatching two remote tool calls over the open bidi stream.
	callArgs, _ := proto.StructFromMap(map[string]any{"DirectoryPath": "/workspace"})
	dispatchErrCh := make(chan error, 1)
	go func() {
		// Call 1: succeeds
		res1, err := srv.DispatchRemoteToolCall(ctx, routingKey, &proto.FunctionCall{
			Name: "list_dir",
			ID:   "call-101",
			Args: callArgs,
		})
		if err != nil {
			dispatchErrCh <- err
			return
		}
		if res1.ToolResult == nil || len(res1.ToolResult.FunctionResponses) != 1 || res1.ToolResult.FunctionResponses[0].ID != "call-101" {
			dispatchErrCh <- errors.New("unexpected tool result 1")
			return
		}
		if res1.ToolResult.FunctionResponses[0].Response.AsMap()["status"] != "ok" {
			dispatchErrCh <- errors.New("unexpected tool result 1 payload")
			return
		}

		// Call 2: client returns ToolFailure
		res2, err := srv.DispatchRemoteToolCall(ctx, routingKey, &proto.FunctionCall{
			Name: "run_command",
			ID:   "call-102",
		})
		if err != nil {
			dispatchErrCh <- err
			return
		}
		if res2.ToolFailure == nil || res2.ToolFailure.CallID != "call-102" {
			dispatchErrCh <- errors.New("expected ToolFailure for call-102")
			return
		}

		dispatchErrCh <- srv.CompleteRemoteToolSession(routingKey)
	}()

	// Client loop handling incoming calls from cloud
	for {
		msg, err := stream.Recv()
		if err != nil {
			t.Fatalf("stream.Recv: %v", err)
		}
		if msg.SessionComplete != nil {
			break
		}
		if msg.ToolCall != nil {
			for _, fc := range msg.ToolCall.FunctionCalls {
				if fc.Name == "list_dir" {
					respSt, _ := proto.StructFromMap(map[string]any{
						"status":  "ok",
						"entries": []any{"main.go", "go.mod"},
					})
					if err := stream.Send(&proto.ExecuteRemoteToolsRequest{
						ToolResult: &proto.ClientFunctionCallResult{
							FunctionResponses: []*proto.FunctionResponse{
								{Name: fc.Name, ID: fc.ID, Response: respSt},
							},
						},
					}); err != nil {
						t.Fatalf("Send ToolResult: %v", err)
					}
				} else {
					if err := stream.Send(&proto.ExecuteRemoteToolsRequest{
						ToolFailure: &proto.RemoteToolFailure{
							CallID:       fc.ID,
							ErrorMessage: "denied by user",
							ErrorCode:    7,
						},
					}); err != nil {
						t.Fatalf("Send ToolFailure: %v", err)
					}
				}
			}
		}
	}

	if err := stream.CloseSend(); err != nil {
		t.Fatalf("CloseSend: %v", err)
	}
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected io.EOF after CloseSend, got %v", err)
	}
	if err := <-dispatchErrCh; err != nil {
		t.Fatalf("cloud dispatch goroutine error: %v", err)
	}
}

func TestProcessQueryBidiAndInlineTools(t *testing.T) {
	srv := NewMockCloudServer()
	defer srv.Close()

	inlineArgs, _ := proto.StructFromMap(map[string]any{"Path": "README.md"})
	srv.SetDefaultInlineToolCall(&proto.FunctionCall{
		Name: "view_file",
		ID:   "inline-call-1",
		Args: inlineArgs,
	})

	client := srv.Client("pq-token")
	defer client.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stream, err := client.ProcessQuery(ctx)
	if err != nil {
		t.Fatalf("ProcessQuery: %v", err)
	}
	defer stream.Close()

	// Send initial + client tools + prompt
	if err := stream.Send(&proto.ProcessQueryRequest{
		TurnSequenceNumber: 1,
		Initial: &proto.ProcessQueryInitialRequest{
			Metadata:                &proto.RequestMetadata{LanguageCode: "en"},
			EnableLongRunningAgency: true,
		},
	}); err != nil {
		t.Fatalf("Send Initial: %v", err)
	}
	if err := stream.Send(&proto.ProcessQueryRequest{
		TurnSequenceNumber: 1,
		ClientToolsUpdate: &proto.ClientToolsUpdateRequest{
			ID: "ct-1",
			ClientTools: &proto.ClientTools{
				ToolDeclarations: []*proto.ToolDeclaration{{Name: "view_file"}},
				DesktopDeviceContext: &proto.DesktopDeviceContext{
					ConnectedFolders: []*proto.ConnectedFolder{{Name: "/repo"}},
				},
			},
		},
	}); err != nil {
		t.Fatalf("Send ClientToolsUpdate: %v", err)
	}
	if err := stream.Send(&proto.ProcessQueryRequest{
		TurnSequenceNumber: 1,
		PrefetchInput: &proto.PrefetchInputRequest{
			Prompt: "Summarize README.md",
			Commit: true,
		},
	}); err != nil {
		t.Fatalf("Send PrefetchInput: %v", err)
	}

	var gotConvID string
	var gotToolsAck bool
	var gotInlineOp bool
	var gotReply string
	var gotHalfClose bool

	for {
		resp, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("ProcessQuery Recv: %v", err)
		}
		if resp.ContinuationIdentifiers != nil {
			gotConvID = resp.ContinuationIdentifiers.EffectiveConversationID()
		}
		if resp.ClientToolsUpdateResponse != nil && resp.ClientToolsUpdateResponse.ID == "ct-1" {
			gotToolsAck = true
		}
		if resp.Execution != nil && resp.Execution.RobinOpRequest != nil {
			gotInlineOp = true
			var fcArgs proto.ClientFunctionCallArgs
			if err := proto.Unmarshal(resp.Execution.RobinOpRequest.RobinOp.MutatingOpPayload, &fcArgs); err != nil {
				t.Fatalf("unmarshal inline MutatingOpPayload: %v", err)
			}
			if len(fcArgs.FunctionCalls) != 1 || fcArgs.FunctionCalls[0].Name != "view_file" {
				t.Fatalf("unexpected inline tool call: %+v", fcArgs)
			}
			resStruct, _ := proto.RobinStructFromMap(map[string]any{"content": "# Gemini Linux"})
			if err := stream.Send(&proto.ProcessQueryRequest{
				TurnSequenceNumber: 1,
				ExecutionResult: &proto.RobinOpResultStream{
					RobinOpResult: &proto.RobinOpResult{
						ID: resp.Execution.RobinOpRequest.ID,
						Success: &proto.RobinOpResultSuccess{
							ExecutionSuccessArgs: &proto.RobinOpExecutionSuccessArgs{
								FunctionCallResult: &proto.ClientFunctionCallExecutionResult{
									FunctionResponses: []*proto.ExecutionFunctionResponse{
										{
											Name:     "view_file",
											ID:       fcArgs.FunctionCalls[0].ID,
											Response: resStruct,
										},
									},
								},
							},
						},
					},
				},
			}); err != nil {
				t.Fatalf("Send ExecutionResult: %v", err)
			}
			_ = stream.CloseSend()
		}
		if resp.ClientGenerate != nil && resp.ClientGenerate.Response != nil && len(resp.ClientGenerate.Response.ModelResponses) > 0 {
			gotReply = resp.ClientGenerate.Response.ModelResponses[0].TextResponse.Text
		}
		if resp.HalfClose != nil {
			gotHalfClose = true
		}
	}

	if gotConvID == "" || !gotToolsAck || !gotInlineOp || gotReply == "" || !gotHalfClose {
		t.Fatalf("incomplete ProcessQuery flow: convID=%q toolsAck=%v inlineOp=%v reply=%q halfClose=%v",
			gotConvID, gotToolsAck, gotInlineOp, gotReply, gotHalfClose)
	}
}

func TestProcessSessionPingPong(t *testing.T) {
	srv := NewMockCloudServer()
	defer srv.Close()

	client := srv.Client("sess-token")
	defer client.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stream, err := client.ProcessSession(ctx)
	if err != nil {
		t.Fatalf("ProcessSession: %v", err)
	}
	defer stream.Close()

	if err := stream.Send(&proto.ProcessSessionRequest{
		InitialRequest: &proto.ProcessSessionInitialRequest{
			SessionStart: &proto.SessionStart{
				SessionMetadata: &proto.SessionMetadata{ConversationID: "conv-s1"},
			},
		},
	}); err != nil {
		t.Fatalf("Send InitialRequest: %v", err)
	}
	initResp, err := stream.Recv()
	if err != nil || initResp.InitialResponse == nil {
		t.Fatalf("Recv InitialResponse: (%+v, %v)", initResp, err)
	}

	if err := stream.Send(&proto.ProcessSessionRequest{Ping: &proto.SessionPing{ID: 7}}); err != nil {
		t.Fatalf("Send Ping: %v", err)
	}
	pong, err := stream.Recv()
	if err != nil || pong.Pong == nil || pong.Pong.ID != 7 {
		t.Fatalf("Recv Pong: (%+v, %v)", pong, err)
	}

	if err := stream.Send(&proto.ProcessSessionRequest{Disconnect: &proto.SessionDisconnect{Reason: 1}}); err != nil {
		t.Fatalf("Send Disconnect: %v", err)
	}
	disc, err := stream.Recv()
	if err != nil || disc.DisconnectConfirmed == nil {
		t.Fatalf("Recv DisconnectConfirmed: (%+v, %v)", disc, err)
	}
	_ = stream.CloseSend()
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}

	// Ensure response header helper works without race
	hdr, err := stream.ResponseHeader()
	if err != nil || hdr.Get("Content-Type") != "application/grpc" {
		t.Fatalf("unexpected ResponseHeader: (%v, %v)", hdr, err)
	}
	_ = http.StatusOK
}
