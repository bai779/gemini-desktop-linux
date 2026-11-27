package proto

import (
	"bytes"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestWirePrimitivesAndPacked(t *testing.T) {
	e := NewEncoder()
	e.AppendInt32(1, -42)
	e.AppendInt64(2, -1234567890123)
	e.AppendUint32(3, math.MaxUint32)
	e.AppendUint64(4, math.MaxUint64)
	e.AppendSInt32(5, math.MinInt32)
	e.AppendSInt64(6, math.MinInt64)
	e.AppendBool(7, true)
	e.AppendFixed32(8, 0xdeadbeef)
	e.AppendSFixed32(9, -999)
	e.AppendFloat32(10, 3.25)
	e.AppendFixed64(11, 0x0102030405060708)
	e.AppendSFixed64(12, -8888888888)
	e.AppendFloat64(13, math.Pi)
	e.AppendString(14, "hello-linux")
	e.AppendBytes(15, []byte{0x00, 0xff, 0x42})
	e.AppendPackedInt32(16, []int32{1, -2, 300})
	e.AppendPackedInt64(17, []int64{10, -20, 30000000000})
	e.AppendPackedSInt32(18, []int32{-1, 0, 1, -1000})
	e.AppendPackedSInt64(19, []int64{-500, 0, 500})
	e.AppendPackedFixed32(20, []uint32{1, 2, 3})
	e.AppendPackedFixed64(21, []uint64{10, 20})
	e.AppendPackedBool(22, []bool{true, false, true})
	// Unpacked repeated values for field 23
	e.AppendInt32Always(23, 7)
	e.AppendInt32Always(23, 8)
	// Legacy group (wire type 3/4) for unknown-field skip test at field 99
	e.AppendTag(99, WireStartGroup)
	e.AppendString(1, "inside-group")
	e.AppendTag(99, WireEndGroup)

	d := NewDecoder(e.Bytes())
	var unpacked23 []int32
	seen := map[int32]bool{}
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			t.Fatalf("NextTag: %v", err)
		}
		seen[fn] = true
		switch fn {
		case 1:
			v, err := d.ReadInt32()
			if err != nil || v != -42 {
				t.Fatalf("f1 got (%d, %v)", v, err)
			}
		case 2:
			v, err := d.ReadInt64()
			if err != nil || v != -1234567890123 {
				t.Fatalf("f2 got (%d, %v)", v, err)
			}
		case 3:
			v, err := d.ReadUint32()
			if err != nil || v != math.MaxUint32 {
				t.Fatalf("f3 got (%d, %v)", v, err)
			}
		case 4:
			v, err := d.ReadUint64()
			if err != nil || v != math.MaxUint64 {
				t.Fatalf("f4 got (%d, %v)", v, err)
			}
		case 5:
			v, err := d.ReadSInt32()
			if err != nil || v != math.MinInt32 {
				t.Fatalf("f5 got (%d, %v)", v, err)
			}
		case 6:
			v, err := d.ReadSInt64()
			if err != nil || v != math.MinInt64 {
				t.Fatalf("f6 got (%d, %v)", v, err)
			}
		case 7:
			v, err := d.ReadBool()
			if err != nil || !v {
				t.Fatalf("f7 got (%v, %v)", v, err)
			}
		case 8:
			v, err := d.ReadFixed32()
			if err != nil || v != 0xdeadbeef {
				t.Fatalf("f8 got (%x, %v)", v, err)
			}
		case 9:
			v, err := d.ReadSFixed32()
			if err != nil || v != -999 {
				t.Fatalf("f9 got (%d, %v)", v, err)
			}
		case 10:
			v, err := d.ReadFloat32()
			if err != nil || v != 3.25 {
				t.Fatalf("f10 got (%f, %v)", v, err)
			}
		case 11:
			v, err := d.ReadFixed64()
			if err != nil || v != 0x0102030405060708 {
				t.Fatalf("f11 got (%x, %v)", v, err)
			}
		case 12:
			v, err := d.ReadSFixed64()
			if err != nil || v != -8888888888 {
				t.Fatalf("f12 got (%d, %v)", v, err)
			}
		case 13:
			v, err := d.ReadFloat64()
			if err != nil || v != math.Pi {
				t.Fatalf("f13 got (%f, %v)", v, err)
			}
		case 14:
			v, err := d.ReadString()
			if err != nil || v != "hello-linux" {
				t.Fatalf("f14 got (%q, %v)", v, err)
			}
		case 15:
			v, err := d.ReadBytes()
			if err != nil || !bytes.Equal(v, []byte{0x00, 0xff, 0x42}) {
				t.Fatalf("f15 got (%x, %v)", v, err)
			}
		case 16:
			v, err := d.ReadPackedInt32(wt)
			if err != nil || !reflect.DeepEqual(v, []int32{1, -2, 300}) {
				t.Fatalf("f16 got (%v, %v)", v, err)
			}
		case 17:
			v, err := d.ReadPackedInt64(wt)
			if err != nil || !reflect.DeepEqual(v, []int64{10, -20, 30000000000}) {
				t.Fatalf("f17 got (%v, %v)", v, err)
			}
		case 18:
			v, err := d.ReadPackedSInt32(wt)
			if err != nil || !reflect.DeepEqual(v, []int32{-1, 0, 1, -1000}) {
				t.Fatalf("f18 got (%v, %v)", v, err)
			}
		case 19:
			v, err := d.ReadPackedSInt64(wt)
			if err != nil || !reflect.DeepEqual(v, []int64{-500, 0, 500}) {
				t.Fatalf("f19 got (%v, %v)", v, err)
			}
		case 20:
			v, err := d.ReadPackedFixed32(wt)
			if err != nil || !reflect.DeepEqual(v, []uint32{1, 2, 3}) {
				t.Fatalf("f20 got (%v, %v)", v, err)
			}
		case 21:
			v, err := d.ReadPackedFixed64(wt)
			if err != nil || !reflect.DeepEqual(v, []uint64{10, 20}) {
				t.Fatalf("f21 got (%v, %v)", v, err)
			}
		case 22:
			v, err := d.ReadPackedBool(wt)
			if err != nil || !reflect.DeepEqual(v, []bool{true, false, true}) {
				t.Fatalf("f22 got (%v, %v)", v, err)
			}
		case 23:
			v, err := d.ReadPackedInt32(wt)
			if err != nil {
				t.Fatalf("f23: %v", err)
			}
			unpacked23 = append(unpacked23, v...)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil || len(raw) == 0 {
				t.Fatalf("skip f%d: (%x, %v)", fn, raw, err)
			}
		}
	}
	if !reflect.DeepEqual(unpacked23, []int32{7, 8}) {
		t.Fatalf("f23 unpacked got %v", unpacked23)
	}
	if !seen[99] {
		t.Fatalf("expected unknown group field 99 to be visited and skipped")
	}
}

func TestWireErrors(t *testing.T) {
	if _, _, err := ConsumeVarint([]byte{0x80}); err != ErrTruncated {
		t.Fatalf("expected ErrTruncated, got %v", err)
	}
	if _, _, err := ConsumeVarint([]byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x02}); err != ErrVarintOverflow {
		t.Fatalf("expected ErrVarintOverflow, got %v", err)
	}
	// Truncated bytes field
	d := NewDecoder([]byte{0x0a, 0x10, 0x01, 0x02})
	fn, wt, err := d.NextTag()
	if err != nil || fn != 1 || wt != WireBytes {
		t.Fatalf("unexpected tag (%d, %d, %v)", fn, wt, err)
	}
	if _, err := d.ReadBytes(); err != ErrInvalidLength {
		t.Fatalf("expected ErrInvalidLength, got %v", err)
	}
}

func TestWellKnownTypesRoundTrip(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 34, 56, 789000123, time.UTC)
	ts := TimestampFromTime(now)
	tsBytes, err := Marshal(ts)
	if err != nil {
		t.Fatalf("marshal ts: %v", err)
	}
	var tsOut Timestamp
	if err := Unmarshal(tsBytes, &tsOut); err != nil {
		t.Fatalf("unmarshal ts: %v", err)
	}
	if !tsOut.AsTime().Equal(now) {
		t.Fatalf("ts mismatch: %v != %v", tsOut.AsTime(), now)
	}

	dur := DurationFrom(5*time.Minute + 250*time.Millisecond)
	durBytes, err := Marshal(dur)
	if err != nil {
		t.Fatalf("marshal dur: %v", err)
	}
	var durOut Duration
	if err := Unmarshal(durBytes, &durOut); err != nil {
		t.Fatalf("unmarshal dur: %v", err)
	}
	if durOut.AsDuration() != 5*time.Minute+250*time.Millisecond {
		t.Fatalf("dur mismatch: %v", durOut.AsDuration())
	}

	// google.protobuf.Struct
	inputMap := map[string]any{
		"null":   nil,
		"bool":   true,
		"false":  false,
		"num":    float64(42.5),
		"str":    "hello",
		"empty":  "",
		"list":   []any{"a", float64(2), false, nil},
		"nested": map[string]any{"k": "v"},
	}
	st, err := StructFromMap(inputMap)
	if err != nil {
		t.Fatalf("StructFromMap: %v", err)
	}
	stBytes, err := Marshal(st)
	if err != nil {
		t.Fatalf("marshal struct: %v", err)
	}
	var stOut Struct
	if err := Unmarshal(stBytes, &stOut); err != nil {
		t.Fatalf("unmarshal struct: %v", err)
	}
	if !reflect.DeepEqual(stOut.AsMap(), inputMap) {
		t.Fatalf("struct round-trip mismatch:\ngot:  %#v\nwant: %#v", stOut.AsMap(), inputMap)
	}

	// google.protobuf.Any
	anyMsg, err := NewAny("type.googleapis.com/google.protobuf.Timestamp", ts)
	if err != nil {
		t.Fatalf("NewAny: %v", err)
	}
	anyBytes, err := Marshal(anyMsg)
	if err != nil {
		t.Fatalf("marshal any: %v", err)
	}
	var anyOut Any
	if err := Unmarshal(anyBytes, &anyOut); err != nil {
		t.Fatalf("unmarshal any: %v", err)
	}
	if anyOut.TypeURL != anyMsg.TypeURL {
		t.Fatalf("any typeURL mismatch: %q", anyOut.TypeURL)
	}
	var innerTS Timestamp
	if err := anyOut.UnmarshalTo(&innerTS); err != nil {
		t.Fatalf("UnmarshalTo: %v", err)
	}
	if !innerTS.AsTime().Equal(now) {
		t.Fatalf("any inner ts mismatch: %v", innerTS.AsTime())
	}

	// ROBINTypesStruct
	rs, err := RobinStructFromMap(map[string]any{
		"stdout": "ok",
		"code":   float64(0),
		"items":  []any{"x", "y"},
	})
	if err != nil {
		t.Fatalf("RobinStructFromMap: %v", err)
	}
	rsBytes, err := Marshal(rs)
	if err != nil {
		t.Fatalf("marshal robin struct: %v", err)
	}
	var rsOut RobinStruct
	if err := Unmarshal(rsBytes, &rsOut); err != nil {
		t.Fatalf("unmarshal robin struct: %v", err)
	}
	if rsOut.AsMap()["stdout"] != "ok" || rsOut.AsMap()["code"] != float64(0) {
		t.Fatalf("robin struct mismatch: %#v", rsOut.AsMap())
	}
}

func TestGeminiNotifyMessagesRoundTrip(t *testing.T) {
	argsStruct, err := StructFromMap(map[string]any{
		"DirectoryPath": "/home/user/project",
		"Recursive":     true,
	})
	if err != nil {
		t.Fatalf("StructFromMap: %v", err)
	}

	regReq := &RegisterDeviceRequest{
		RequestMetadata: &RequestMetadata{
			LanguageCode:     "en-US",
			ClientType:       4,
			ClientInstanceID: "inst-1",
			LoggingMetadata: &LoggingMetadata{
				ClientVersion: "1.150.3.1601",
				DeviceID:      "dev-linux-1",
			},
			TimeZone: &TimeZone{ID: "Asia/Shanghai"},
		},
		FCMToken: "fcm-tok-123",
		DeviceInfo: &DeviceInfo{
			AppVersion: "1.150.3.1601",
		},
		DesktopDeviceInfo: &DesktopDeviceInfo{
			DeviceName: "Arch Linux Workstation",
			ToolDeclarations: []*ToolDeclaration{
				{
					Name:        "list_dir",
					Description: "List directory entries",
					Parameters:  argsStruct,
				},
			},
			ConnectedFolders: []*ConnectedFolder{{Name: "/home/user/project"}},
			BootstrapFiles: []*BootstrapFile{
				{
					Filename:         "GEMINI.md",
					LastModifiedTime: &Timestamp{Seconds: 1700000000},
					Content:          "# Project Instructions",
				},
			},
			DeviceID:                    "dev-linux-1",
			SupportedClientCapabilities: []int32{1, 2, 5},
			EnableRemoteCommand:         true,
			Consent:                     &Consent{FindFoldersConsented: true, NetworkAccessPolicy: 1},
			BundledMcpServers: []*BundledMcpServer{
				{
					ServerID:        "blender",
					ManifestVersion: 3,
					Tools:           []*BundledMcpTool{{Name: "render_scene", SchemaHash: 12345}},
				},
			},
			SkillDeclarations: []*SkillDeclaration{
				{SkillNamespace: "local", Name: "audit", Description: "Audit code", Content: "steps"},
			},
		},
		TargetSurface: 3,
	}

	b, err := Marshal(regReq)
	if err != nil {
		t.Fatalf("marshal RegisterDeviceRequest: %v", err)
	}
	// Append an unknown field to verify unknown-field tolerance & preservation.
	unkEnc := NewEncoder()
	unkEnc.AppendString(777, "future-server-field")
	b = append(b, unkEnc.Bytes()...)

	var regOut RegisterDeviceRequest
	if err := Unmarshal(b, &regOut); err != nil {
		t.Fatalf("unmarshal RegisterDeviceRequest: %v", err)
	}
	if regOut.DesktopDeviceInfo == nil || regOut.DesktopDeviceInfo.DeviceID != "dev-linux-1" {
		t.Fatalf("unexpected DesktopDeviceInfo: %+v", regOut.DesktopDeviceInfo)
	}
	if !regOut.DesktopDeviceInfo.EnableRemoteCommand || len(regOut.DesktopDeviceInfo.ConnectedFolders) != 1 {
		t.Fatalf("unexpected folders/remote flag: %+v", regOut.DesktopDeviceInfo)
	}
	if len(regOut.DesktopDeviceInfo.BundledMcpServers) != 1 || regOut.DesktopDeviceInfo.BundledMcpServers[0].ServerID != "blender" {
		t.Fatalf("unexpected bundled mcp servers: %+v", regOut.DesktopDeviceInfo.BundledMcpServers)
	}
	if !bytes.Equal(regOut.Unknown, unkEnc.Bytes()) {
		t.Fatalf("unknown field not preserved: got %x want %x", regOut.Unknown, unkEnc.Bytes())
	}

	// ExecuteRemoteToolsResponse -> ExecuteRemoteToolsRequest round-trip
	rtResp := &ExecuteRemoteToolsResponse{
		ToolCall: &ClientFunctionCallArgs{
			FunctionCalls: []*FunctionCall{
				{Name: "list_dir", ID: "call-1", Args: argsStruct},
			},
		},
		ConversationID:   "conv-abc",
		IsLocalExecution: true,
	}
	rb, err := Marshal(rtResp)
	if err != nil {
		t.Fatalf("marshal ExecuteRemoteToolsResponse: %v", err)
	}
	var rtRespOut ExecuteRemoteToolsResponse
	if err := Unmarshal(rb, &rtRespOut); err != nil {
		t.Fatalf("unmarshal ExecuteRemoteToolsResponse: %v", err)
	}
	if rtRespOut.ConversationID != "conv-abc" || !rtRespOut.IsLocalExecution {
		t.Fatalf("unexpected rtRespOut: %+v", rtRespOut)
	}
	if len(rtRespOut.ToolCall.FunctionCalls) != 1 || rtRespOut.ToolCall.FunctionCalls[0].Args.AsMap()["DirectoryPath"] != "/home/user/project" {
		t.Fatalf("unexpected function call args: %+v", rtRespOut.ToolCall)
	}
}

func TestProcessQueryProto2ExtensionTags(t *testing.T) {
	req := &ProcessQueryRequest{
		TurnSequenceNumber: 1,
		Initial: &ProcessQueryInitialRequest{
			Metadata:                &RequestMetadata{LanguageCode: "en"},
			TurnToken:               &TurnToken{TurnID: "turn-1"},
			ContinuationIdentifiers: &ContinuationIdentifiers{ConversationID: "conv-1"},
			EnableLongRunningAgency: true,
		},
		PrefetchInput: &PrefetchInputRequest{
			Prompt: "Inspect workspace",
			DeviceContext: &DesktopDeviceContext{
				ConnectedFolders: []*ConnectedFolder{{Name: "/work"}},
				Consent:          &Consent{FindFoldersConsented: true},
			},
			Commit: true,
		},
		ExecutionResult: &RobinOpResultStream{
			RobinOpResult: &RobinOpResult{
				ID: &RobinOpRequestID{Value: []byte("op-1")},
				Success: &RobinOpResultSuccess{
					ExecutionSuccessArgs: &RobinOpExecutionSuccessArgs{
						FunctionCallResult: &ClientFunctionCallExecutionResult{
							FunctionResponses: []*ExecutionFunctionResponse{
								{Name: "list_dir", ID: "call-1"},
							},
						},
					},
				},
			},
		},
		ClientToolsUpdate: &ClientToolsUpdateRequest{
			ID: "tools-1",
			ClientTools: &ClientTools{
				ToolDeclarations: []*ToolDeclaration{{Name: "list_dir"}},
			},
		},
	}

	raw, err := Marshal(req)
	if err != nil {
		t.Fatalf("marshal ProcessQueryRequest: %v", err)
	}

	// Verify exact wire extension tag numbers on the wire!
	seenTags := map[int32]bool{}
	d := NewDecoder(raw)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			t.Fatalf("NextTag: %v", err)
		}
		seenTags[fn] = true
		if _, err := d.Skip(fn, wt); err != nil {
			t.Fatalf("Skip: %v", err)
		}
	}
	for _, wantTag := range []int32{1, 1000, 1007, 1011, 1013} {
		if !seenTags[wantTag] {
			t.Fatalf("missing expected wire tag %d on ProcessQueryRequest (seen=%v)", wantTag, seenTags)
		}
	}

	var reqOut ProcessQueryRequest
	if err := Unmarshal(raw, &reqOut); err != nil {
		t.Fatalf("unmarshal ProcessQueryRequest: %v", err)
	}
	if reqOut.Initial.ContinuationIdentifiers.ConversationID != "conv-1" || !reqOut.Initial.EnableLongRunningAgency {
		t.Fatalf("unexpected Initial: %+v", reqOut.Initial)
	}
	if reqOut.ClientToolsUpdate.ID != "tools-1" || len(reqOut.ClientToolsUpdate.ClientTools.ToolDeclarations) != 1 {
		t.Fatalf("unexpected ClientToolsUpdate: %+v", reqOut.ClientToolsUpdate)
	}

	// Verify ProcessQueryResponse extension tags (1000, 1003, 1008, 1009, 1013, 1014).
	resp := &ProcessQueryResponse{
		TurnSequenceNumber: 1,
		Initial:            &ProcessQueryInitialResponse{ResponseMetadata: &ResponseMetadata{ServerExperimentIDs: []int32{42}}},
		ClientGenerate: &ClientGenerateResponseStream{
			Response: &ClientGenerateResponse{
				ModelResponses: []*ModelResponse{
					{ResponseID: "r1", TextResponse: &DisplayText{Text: "Done!"}},
				},
				IsMessageTreeCompleted: true,
			},
		},
		Execution: &RobinOpRequestStream{
			RobinOpRequest: &RobinOpRequest{
				ID:      &RobinOpRequestID{Value: []byte("op-1")},
				RobinOp: &RobinOp{RobinOpName: 7, ExpectsResult: true},
			},
		},
		HalfClose:                 &Empty{},
		ClientToolsUpdateResponse: &ClientToolsUpdateResponse{ID: "tools-1"},
		ContinuationIdentifiers: &ContinuationIdentifiersResponse{
			ConversationID:           "conv-999",
			SessionContinuationToken: []byte{1, 2, 3},
		},
	}
	respRaw, err := Marshal(resp)
	if err != nil {
		t.Fatalf("marshal ProcessQueryResponse: %v", err)
	}
	seenRespTags := map[int32]bool{}
	rd := NewDecoder(respRaw)
	for rd.More() {
		fn, wt, err := rd.NextTag()
		if err != nil {
			t.Fatalf("NextTag resp: %v", err)
		}
		seenRespTags[fn] = true
		if _, err := rd.Skip(fn, wt); err != nil {
			t.Fatalf("Skip resp: %v", err)
		}
	}
	for _, wantTag := range []int32{1, 1000, 1003, 1008, 1009, 1013, 1014} {
		if !seenRespTags[wantTag] {
			t.Fatalf("missing expected wire tag %d on ProcessQueryResponse (seen=%v)", wantTag, seenRespTags)
		}
	}
	var respOut ProcessQueryResponse
	if err := Unmarshal(respRaw, &respOut); err != nil {
		t.Fatalf("unmarshal ProcessQueryResponse: %v", err)
	}
	if respOut.ContinuationIdentifiers.EffectiveConversationID() != "conv-999" {
		t.Fatalf("unexpected conversation id: %q", respOut.ContinuationIdentifiers.EffectiveConversationID())
	}
	if respOut.ClientGenerate.Response.ModelResponses[0].TextResponse.Text != "Done!" {
		t.Fatalf("unexpected model response text")
	}
}

func TestVegaAndRemyMessagesRoundTrip(t *testing.T) {
	confirmed := true
	actionReq := &ApplyVegaTaskActionRequest{
		Action: &VegaTaskAction{
			ClientActionID:   "act-1",
			TaskID:           "task-1",
			RunID:            "run-1",
			ExpectedRevision: 3,
			RespondToInput: &VegaInputAnswer{
				InputID:   "in-1",
				Confirmed: &confirmed,
			},
		},
		RequestMetadata: &RequestMetadata{LanguageCode: "en"},
	}
	b, err := Marshal(actionReq)
	if err != nil {
		t.Fatalf("marshal ApplyVegaTaskActionRequest: %v", err)
	}
	var actionOut ApplyVegaTaskActionRequest
	if err := Unmarshal(b, &actionOut); err != nil {
		t.Fatalf("unmarshal ApplyVegaTaskActionRequest: %v", err)
	}
	if actionOut.Action.RespondToInput.Confirmed == nil || !*actionOut.Action.RespondToInput.Confirmed {
		t.Fatalf("expected Confirmed=true")
	}

	sched := &ClientRemySchedule{
		ID:              "sched-1",
		Title:           "Nightly Check",
		IsEnabled:       true,
		Timezone:        "UTC",
		OnTriggerPrompt: "Run checks",
		WeeklySchedule: &RemyWeeklySchedule{
			DaysOfWeek: []int32{1, 3, 5},
			TimeOfDay:  &TimeOfDay{Hours: 9, Minutes: 30},
		},
		RemoteDeviceTarget: &RemoteDeviceTarget{
			DeviceID:   "dev-1",
			DeviceName: "Linux Box",
		},
	}
	sb, err := Marshal(sched)
	if err != nil {
		t.Fatalf("marshal ClientRemySchedule: %v", err)
	}
	var schedOut ClientRemySchedule
	if err := Unmarshal(sb, &schedOut); err != nil {
		t.Fatalf("unmarshal ClientRemySchedule: %v", err)
	}
	if schedOut.Title != "Nightly Check" || !reflect.DeepEqual(schedOut.WeeklySchedule.DaysOfWeek, []int32{1, 3, 5}) {
		t.Fatalf("unexpected schedule round-trip: %+v", schedOut)
	}
}
