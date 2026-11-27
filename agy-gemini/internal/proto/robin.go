package proto

import "sort"

// Exact Proto2 extension field numbers on ProcessQueryRequest & ProcessQueryResponse
// extracted from macOS Gemini.app v1.150.3.1601 SwiftProtobuf MessageExtension xrefs.
const (
	ExtProcessQueryInitialRequest      int32 = 1000
	ExtProcessQueryInitialResponse     int32 = 1000
	ExtClientGenerateResponseStream    int32 = 1003
	ExtPrefetchInputFeature            int32 = 1004
	ExtUpdateQueryParamsResponse       int32 = 1006
	ExtPrefetchInputRequest            int32 = 1007
	ExtUpdateQueryParamsRequest        int32 = 1008
	ExtRobinOpRequestStream            int32 = 1008
	ExtCancelRequest                   int32 = 1009
	ExtHalfCloseResponse               int32 = 1009
	ExtHalfCloseFeature                int32 = 1010
	ExtRobinOpResultStream             int32 = 1011
	ExtClientToolsUpdateRequest        int32 = 1013
	ExtClientToolsUpdateResponse       int32 = 1013
	ExtContinuationIdentifiersResponse int32 = 1014
)

// --- ProcessQuery Messages & Extensions ---

// TurnToken represents ROBINStreamingTurnToken.
type TurnToken struct {
	TurnID string
}

func (m *TurnToken) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.TurnID)
	return e.Bytes(), nil
}

func (m *TurnToken) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.TurnID, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ContinuationIdentifiers represents ROBINStreamingContinuationIdentifiers.
type ContinuationIdentifiers struct {
	ConversationID           string
	SessionContinuationToken []byte
}

func (m *ContinuationIdentifiers) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ConversationID)
	e.AppendBytes(2, m.SessionContinuationToken)
	return e.Bytes(), nil
}

func (m *ContinuationIdentifiers) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ConversationID, err = d.ReadString()
		case 2:
			m.SessionContinuationToken, err = d.ReadBytes()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ContinuationIdentifiersResponse represents assistant.mobile.robin.streaming.ContinuationIdentifiersResponse (ext 1014).
type ContinuationIdentifiersResponse struct {
	ConversationID           string
	SessionContinuationToken []byte
	Identifiers              *ContinuationIdentifiers
	Unknown                  []byte
}

func (m *ContinuationIdentifiersResponse) EffectiveConversationID() string {
	if m == nil {
		return ""
	}
	if m.ConversationID != "" {
		return m.ConversationID
	}
	if m.Identifiers != nil {
		return m.Identifiers.ConversationID
	}
	return ""
}

func (m *ContinuationIdentifiersResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ConversationID)
	e.AppendBytes(2, m.SessionContinuationToken)
	if m.Identifiers != nil {
		if err := e.AppendMessage(3, m.Identifiers); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ContinuationIdentifiersResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			if wt == WireBytes {
				s, err := d.ReadBytesSlice()
				if err != nil {
					return err
				}
				m.ConversationID = string(s)
			} else {
				_, err = d.Skip(fn, wt)
			}
		case 2:
			m.SessionContinuationToken, err = d.ReadBytes()
		case 3:
			m.Identifiers = &ContinuationIdentifiers{}
			err = d.ReadMessage(m.Identifiers)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// QueryTriggerType represents ROBINQueryTriggerType.
type QueryTriggerType struct {
	Type                  int32
	TriggeredOnLockscreen bool
}

func (m *QueryTriggerType) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(1, m.Type)
	e.AppendBool(2, m.TriggeredOnLockscreen)
	return e.Bytes(), nil
}

func (m *QueryTriggerType) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Type, err = d.ReadInt32()
		case 2:
			m.TriggeredOnLockscreen, err = d.ReadBool()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// VisibilityOption represents ROBINVisibilityOption.
type VisibilityOption struct {
	HideRequestFromUser   bool
	HideResponseFromUser  bool
	HideRequestFromModel  bool
	HideResponseFromModel bool
	HideRequestOnClient   bool
	HideResponseOnClient  bool
}

func (m *VisibilityOption) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendBool(1, m.HideRequestFromUser)
	e.AppendBool(2, m.HideResponseFromUser)
	e.AppendBool(3, m.HideRequestFromModel)
	e.AppendBool(4, m.HideResponseFromModel)
	e.AppendBool(5, m.HideRequestOnClient)
	e.AppendBool(6, m.HideResponseOnClient)
	return e.Bytes(), nil
}

func (m *VisibilityOption) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.HideRequestFromUser, err = d.ReadBool()
		case 2:
			m.HideResponseFromUser, err = d.ReadBool()
		case 3:
			m.HideRequestFromModel, err = d.ReadBool()
		case 4:
			m.HideResponseFromModel, err = d.ReadBool()
		case 5:
			m.HideRequestOnClient, err = d.ReadBool()
		case 6:
			m.HideResponseOnClient, err = d.ReadBool()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RequestRouting represents ROBINRequestRouting.
type RequestRouting struct {
	GSessionID string
}

func (m *RequestRouting) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.GSessionID)
	return e.Bytes(), nil
}

func (m *RequestRouting) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.GSessionID, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ProcessQueryInitialRequest represents ROBINStreamingProcessQueryInitialRequest (ext 1000).
type ProcessQueryInitialRequest struct {
	Metadata                   *RequestMetadata
	TurnToken                  *TurnToken
	AwaitSetRequestIdentifiers bool
	QueryTriggerType           *QueryTriggerType
	ContinuationIdentifiers    *ContinuationIdentifiers
	EnableLongRunningAgency    bool
	ReconnectType              int32
	ReconnectAttemptIndex      int32
	VisibilityOption           *VisibilityOption
	RequestRouting             *RequestRouting
	ForceEmptyAnswer           bool
	Unknown                    []byte
}

func (m *ProcessQueryInitialRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.Metadata != nil {
		if err := e.AppendMessage(1, m.Metadata); err != nil {
			return nil, err
		}
	}
	if m.TurnToken != nil {
		if err := e.AppendMessage(2, m.TurnToken); err != nil {
			return nil, err
		}
	}
	e.AppendBool(3, m.AwaitSetRequestIdentifiers)
	if m.QueryTriggerType != nil {
		if err := e.AppendMessage(4, m.QueryTriggerType); err != nil {
			return nil, err
		}
	}
	if m.ContinuationIdentifiers != nil {
		if err := e.AppendMessage(6, m.ContinuationIdentifiers); err != nil {
			return nil, err
		}
	}
	e.AppendBool(7, m.EnableLongRunningAgency)
	e.AppendInt32(8, m.ReconnectType)
	e.AppendInt32(9, m.ReconnectAttemptIndex)
	if m.VisibilityOption != nil {
		if err := e.AppendMessage(10, m.VisibilityOption); err != nil {
			return nil, err
		}
	}
	if m.RequestRouting != nil {
		if err := e.AppendMessage(11, m.RequestRouting); err != nil {
			return nil, err
		}
	}
	e.AppendBool(12, m.ForceEmptyAnswer)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ProcessQueryInitialRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Metadata = &RequestMetadata{}
			err = d.ReadMessage(m.Metadata)
		case 2:
			m.TurnToken = &TurnToken{}
			err = d.ReadMessage(m.TurnToken)
		case 3:
			m.AwaitSetRequestIdentifiers, err = d.ReadBool()
		case 4:
			m.QueryTriggerType = &QueryTriggerType{}
			err = d.ReadMessage(m.QueryTriggerType)
		case 6:
			m.ContinuationIdentifiers = &ContinuationIdentifiers{}
			err = d.ReadMessage(m.ContinuationIdentifiers)
		case 7:
			m.EnableLongRunningAgency, err = d.ReadBool()
		case 8:
			m.ReconnectType, err = d.ReadInt32()
		case 9:
			m.ReconnectAttemptIndex, err = d.ReadInt32()
		case 10:
			m.VisibilityOption = &VisibilityOption{}
			err = d.ReadMessage(m.VisibilityOption)
		case 11:
			m.RequestRouting = &RequestRouting{}
			err = d.ReadMessage(m.RequestRouting)
		case 12:
			m.ForceEmptyAnswer, err = d.ReadBool()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ProcessQueryInitialResponse represents ROBINStreamingProcessQueryInitialResponse (ext 1000).
type ProcessQueryInitialResponse struct {
	ResponseMetadata *ResponseMetadata
	ReconnectStatus  int32
	Unknown          []byte
}

func (m *ProcessQueryInitialResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(1, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(2, m.ReconnectStatus)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ProcessQueryInitialResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		case 2:
			m.ReconnectStatus, err = d.ReadInt32()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// DesktopDeviceContext represents assistant.mobile.robin.device_context.DesktopDeviceContext.
type DesktopDeviceContext struct {
	ConnectedFolders  []*ConnectedFolder
	BootstrapFiles    []*BootstrapFile
	Consent           *Consent
	BundledMcpServers []*BundledMcpServer
	Unknown           []byte
}

func (m *DesktopDeviceContext) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, f := range m.ConnectedFolders {
		if f != nil {
			if err := e.AppendMessage(1, f); err != nil {
				return nil, err
			}
		}
	}
	for _, bf := range m.BootstrapFiles {
		if bf != nil {
			if err := e.AppendMessage(2, bf); err != nil {
				return nil, err
			}
		}
	}
	if m.Consent != nil {
		if err := e.AppendMessage(3, m.Consent); err != nil {
			return nil, err
		}
	}
	for _, s := range m.BundledMcpServers {
		if s != nil {
			if err := e.AppendMessage(4, s); err != nil {
				return nil, err
			}
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *DesktopDeviceContext) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			f := &ConnectedFolder{}
			if err := d.ReadMessage(f); err != nil {
				return err
			}
			m.ConnectedFolders = append(m.ConnectedFolders, f)
		case 2:
			bf := &BootstrapFile{}
			if err := d.ReadMessage(bf); err != nil {
				return err
			}
			m.BootstrapFiles = append(m.BootstrapFiles, bf)
		case 3:
			m.Consent = &Consent{}
			err = d.ReadMessage(m.Consent)
		case 4:
			s := &BundledMcpServer{}
			if err := d.ReadMessage(s); err != nil {
				return err
			}
			m.BundledMcpServers = append(m.BundledMcpServers, s)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ClientTools carries tool declarations and desktop context inside ClientToolsUpdateRequest.
type ClientTools struct {
	ToolDeclarations     []*ToolDeclaration
	DesktopDeviceContext *DesktopDeviceContext
	Unknown              []byte
}

func (m *ClientTools) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, td := range m.ToolDeclarations {
		if td != nil {
			if err := e.AppendMessage(1, td); err != nil {
				return nil, err
			}
		}
	}
	if m.DesktopDeviceContext != nil {
		if err := e.AppendMessage(2, m.DesktopDeviceContext); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ClientTools) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			td := &ToolDeclaration{}
			if err := d.ReadMessage(td); err != nil {
				return err
			}
			m.ToolDeclarations = append(m.ToolDeclarations, td)
		case 2:
			m.DesktopDeviceContext = &DesktopDeviceContext{}
			err = d.ReadMessage(m.DesktopDeviceContext)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ClientToolsUpdateRequest represents assistant.mobile.robin.streaming.ClientToolsUpdateRequest (ext 1013).
type ClientToolsUpdateRequest struct {
	ID          string
	ClientTools *ClientTools
	EndOfData   bool
	Unknown     []byte
}

func (m *ClientToolsUpdateRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ID)
	if m.ClientTools != nil {
		if err := e.AppendMessage(2, m.ClientTools); err != nil {
			return nil, err
		}
	}
	e.AppendBool(3, m.EndOfData)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ClientToolsUpdateRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ID, err = d.ReadString()
		case 2:
			m.ClientTools = &ClientTools{}
			err = d.ReadMessage(m.ClientTools)
		case 3:
			m.EndOfData, err = d.ReadBool()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ClientToolsUpdateResponse represents assistant.mobile.robin.streaming.ClientToolsUpdateResponse (ext 1013).
type ClientToolsUpdateResponse struct {
	ID      string
	Unknown []byte
}

func (m *ClientToolsUpdateResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ID)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ClientToolsUpdateResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ID, err = d.ReadString()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RobinOpRequestID represents ROBINStreamingRobinOpRequest_Id.
type RobinOpRequestID struct {
	Value []byte
}

func (m *RobinOpRequestID) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendBytes(1, m.Value)
	return e.Bytes(), nil
}

func (m *RobinOpRequestID) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Value, err = d.ReadBytes()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RobinOp represents ROBINRobinOp.
type RobinOp struct {
	RobinOpName       int32
	MutatingOpPayload []byte
	IsNonMutatingOp   bool
	ExpectsResult     bool
	Unknown           []byte
}

func (m *RobinOp) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(2, m.RobinOpName)
	e.AppendBytes(3, m.MutatingOpPayload)
	e.AppendBool(4, m.IsNonMutatingOp)
	e.AppendBool(5, m.ExpectsResult)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *RobinOp) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 2:
			m.RobinOpName, err = d.ReadInt32()
		case 3:
			m.MutatingOpPayload, err = d.ReadBytes()
		case 4:
			m.IsNonMutatingOp, err = d.ReadBool()
		case 5:
			m.ExpectsResult, err = d.ReadBool()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RobinOpRequest represents ROBINStreamingRobinOpRequest.
type RobinOpRequest struct {
	ID                 *RobinOpRequestID
	Dependencies       []*RobinOpRequestID
	RobinOp            *RobinOp
	SkipSendingResults bool
	Unknown            []byte
}

func (m *RobinOpRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.ID != nil {
		if err := e.AppendMessage(1, m.ID); err != nil {
			return nil, err
		}
	}
	for _, dep := range m.Dependencies {
		if dep != nil {
			if err := e.AppendMessage(2, dep); err != nil {
				return nil, err
			}
		}
	}
	if m.RobinOp != nil {
		if err := e.AppendMessage(3, m.RobinOp); err != nil {
			return nil, err
		}
	}
	e.AppendBool(4, m.SkipSendingResults)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *RobinOpRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ID = &RobinOpRequestID{}
			err = d.ReadMessage(m.ID)
		case 2:
			dep := &RobinOpRequestID{}
			if err := d.ReadMessage(dep); err != nil {
				return err
			}
			m.Dependencies = append(m.Dependencies, dep)
		case 3:
			m.RobinOp = &RobinOp{}
			err = d.ReadMessage(m.RobinOp)
		case 4:
			m.SkipSendingResults, err = d.ReadBool()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RobinOpRequestStream represents ROBINStreamingRobinOpRequestStream (ext 1008 on ProcessQueryResponse).
type RobinOpRequestStream struct {
	RobinOpRequest *RobinOpRequest
	EndOfData      *Empty
}

func (m *RobinOpRequestStream) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.RobinOpRequest != nil {
		if err := e.AppendMessage(1, m.RobinOpRequest); err != nil {
			return nil, err
		}
	}
	if m.EndOfData != nil {
		if err := e.AppendMessage(2, m.EndOfData); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *RobinOpRequestStream) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.RobinOpRequest = &RobinOpRequest{}
			err = d.ReadMessage(m.RobinOpRequest)
		case 2:
			m.EndOfData = &Empty{}
			err = d.ReadMessage(m.EndOfData)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RobinOpExecutionSuccessArgs represents ROBINRobinOpExecutionSuccessArgs (extensible payload carrying ClientFunctionCallExecutionResult).
type RobinOpExecutionSuccessArgs struct {
	FunctionCallResult *ClientFunctionCallExecutionResult
	RawExtensions      map[int32][]byte
	Unknown            []byte
}

func (m *RobinOpExecutionSuccessArgs) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.FunctionCallResult != nil {
		if err := e.AppendMessage(1, m.FunctionCallResult); err != nil {
			return nil, err
		}
	}
	if len(m.RawExtensions) > 0 {
		keys := sortedInt32Keys(m.RawExtensions)
		for _, k := range keys {
			e.AppendBytesAlways(k, m.RawExtensions[k])
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *RobinOpExecutionSuccessArgs) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.FunctionCallResult = &ClientFunctionCallExecutionResult{}
			err = d.ReadMessage(m.FunctionCallResult)
		default:
			if wt == WireBytes && fn >= 100 {
				raw, err := d.ReadBytes()
				if err != nil {
					return err
				}
				if m.RawExtensions == nil {
					m.RawExtensions = make(map[int32][]byte)
				}
				m.RawExtensions[fn] = raw
			} else {
				raw, err := d.Skip(fn, wt)
				if err != nil {
					return err
				}
				m.Unknown = append(m.Unknown, raw...)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RobinOpResultSuccess represents ROBINStreamingRobinOpResult_Success.
type RobinOpResultSuccess struct {
	ExecutionSuccessArgs *RobinOpExecutionSuccessArgs
}

func (m *RobinOpResultSuccess) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.ExecutionSuccessArgs != nil {
		if err := e.AppendMessage(1, m.ExecutionSuccessArgs); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *RobinOpResultSuccess) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ExecutionSuccessArgs = &RobinOpExecutionSuccessArgs{}
			err = d.ReadMessage(m.ExecutionSuccessArgs)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RobinOpExecutionFailureDetails represents ROBINRobinOpExecutionFailureArgs_ExecutionFailureDetails.
type RobinOpExecutionFailureDetails struct {
	RecoveryAction int32
	ErrorMessage   string
}

func (m *RobinOpExecutionFailureDetails) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(1, m.RecoveryAction)
	e.AppendString(2, m.ErrorMessage)
	return e.Bytes(), nil
}

func (m *RobinOpExecutionFailureDetails) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.RecoveryAction, err = d.ReadInt32()
		case 2:
			m.ErrorMessage, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RobinOpExecutionFailureArgs represents ROBINRobinOpExecutionFailureArgs.
type RobinOpExecutionFailureArgs struct {
	FailureDetails *RobinOpExecutionFailureDetails
}

func (m *RobinOpExecutionFailureArgs) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.FailureDetails != nil {
		if err := e.AppendMessage(1, m.FailureDetails); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *RobinOpExecutionFailureArgs) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.FailureDetails = &RobinOpExecutionFailureDetails{}
			err = d.ReadMessage(m.FailureDetails)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RobinOpResultFailure represents ROBINStreamingRobinOpResult_Failure.
type RobinOpResultFailure struct {
	ExecutionFailureArgs *RobinOpExecutionFailureArgs
	Unknown              []byte
}

func (m *RobinOpResultFailure) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.ExecutionFailureArgs != nil {
		if err := e.AppendMessage(2, m.ExecutionFailureArgs); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *RobinOpResultFailure) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 2:
			m.ExecutionFailureArgs = &RobinOpExecutionFailureArgs{}
			err = d.ReadMessage(m.ExecutionFailureArgs)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RobinOpResult represents ROBINStreamingRobinOpResult.
type RobinOpResult struct {
	ID      *RobinOpRequestID
	Success *RobinOpResultSuccess
	Failure *RobinOpResultFailure
}

func (m *RobinOpResult) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.ID != nil {
		if err := e.AppendMessage(1, m.ID); err != nil {
			return nil, err
		}
	}
	if m.Success != nil {
		if err := e.AppendMessage(2, m.Success); err != nil {
			return nil, err
		}
	}
	if m.Failure != nil {
		if err := e.AppendMessage(3, m.Failure); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *RobinOpResult) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ID = &RobinOpRequestID{}
			err = d.ReadMessage(m.ID)
		case 2:
			m.Success = &RobinOpResultSuccess{}
			err = d.ReadMessage(m.Success)
		case 3:
			m.Failure = &RobinOpResultFailure{}
			err = d.ReadMessage(m.Failure)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RobinOpResultStream represents ROBINStreamingRobinOpResultStream (ext 1011 on ProcessQueryRequest).
type RobinOpResultStream struct {
	RobinOpResult *RobinOpResult
	EndOfData     *Empty
}

func (m *RobinOpResultStream) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.RobinOpResult != nil {
		if err := e.AppendMessage(1, m.RobinOpResult); err != nil {
			return nil, err
		}
	}
	if m.EndOfData != nil {
		if err := e.AppendMessage(2, m.EndOfData); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *RobinOpResultStream) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.RobinOpResult = &RobinOpResult{}
			err = d.ReadMessage(m.RobinOpResult)
		case 2:
			m.EndOfData = &Empty{}
			err = d.ReadMessage(m.EndOfData)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// DisplayText represents ROBINDisplayText.
type DisplayText struct {
	Text string
}

func (m *DisplayText) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Text)
	return e.Bytes(), nil
}

func (m *DisplayText) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Text, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ModelResponse represents ROBINModelResponse.
type ModelResponse struct {
	ResponseID            string
	TextResponse          *DisplayText
	ShareableTextResponse string
	CompletenessState     int32
	ParsedResponseJSON    string
	Unknown               []byte
}

func (m *ModelResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ResponseID)
	if m.TextResponse != nil {
		if err := e.AppendMessage(2, m.TextResponse); err != nil {
			return nil, err
		}
	}
	e.AppendString(7, m.ShareableTextResponse)
	e.AppendInt32(19, m.CompletenessState)
	e.AppendString(27, m.ParsedResponseJSON)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ModelResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ResponseID, err = d.ReadString()
		case 2:
			m.TextResponse = &DisplayText{}
			err = d.ReadMessage(m.TextResponse)
		case 7:
			m.ShareableTextResponse, err = d.ReadString()
		case 19:
			m.CompletenessState, err = d.ReadInt32()
		case 27:
			m.ParsedResponseJSON, err = d.ReadString()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ResponseIdentifiers represents ROBINResponseIdentifiers.
type ResponseIdentifiers struct {
	ConversationID string
	RequestID      string
}

func (m *ResponseIdentifiers) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ConversationID)
	e.AppendString(2, m.RequestID)
	return e.Bytes(), nil
}

func (m *ResponseIdentifiers) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ConversationID, err = d.ReadString()
		case 2:
			m.RequestID, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// TitleUpdate represents ROBINClientGenerateResponse_TitleUpdate.
type TitleUpdate struct {
	NewTitle string
}

func (m *TitleUpdate) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.NewTitle)
	return e.Bytes(), nil
}

func (m *TitleUpdate) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.NewTitle, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ClientGenerateResponse represents ROBINClientGenerateResponse.
type ClientGenerateResponse struct {
	ModelResponses         []*ModelResponse
	Identifiers            *ResponseIdentifiers
	TitleUpdate            *TitleUpdate
	RobinOps               []*RobinOp
	IsMessageTreeCompleted bool
	RequestRouting         *RequestRouting
	ResponseMetadata       *ResponseMetadata
	Unknown                []byte
}

func (m *ClientGenerateResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, mr := range m.ModelResponses {
		if mr != nil {
			if err := e.AppendMessage(1, mr); err != nil {
				return nil, err
			}
		}
	}
	if m.Identifiers != nil {
		if err := e.AppendMessage(2, m.Identifiers); err != nil {
			return nil, err
		}
	}
	if m.TitleUpdate != nil {
		if err := e.AppendMessage(4, m.TitleUpdate); err != nil {
			return nil, err
		}
	}
	for _, op := range m.RobinOps {
		if op != nil {
			if err := e.AppendMessage(7, op); err != nil {
				return nil, err
			}
		}
	}
	e.AppendBool(9, m.IsMessageTreeCompleted)
	if m.RequestRouting != nil {
		if err := e.AppendMessage(12, m.RequestRouting); err != nil {
			return nil, err
		}
	}
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(24, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ClientGenerateResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			mr := &ModelResponse{}
			if err := d.ReadMessage(mr); err != nil {
				return err
			}
			m.ModelResponses = append(m.ModelResponses, mr)
		case 2:
			m.Identifiers = &ResponseIdentifiers{}
			err = d.ReadMessage(m.Identifiers)
		case 4:
			m.TitleUpdate = &TitleUpdate{}
			err = d.ReadMessage(m.TitleUpdate)
		case 7:
			op := &RobinOp{}
			if err := d.ReadMessage(op); err != nil {
				return err
			}
			m.RobinOps = append(m.RobinOps, op)
		case 9:
			m.IsMessageTreeCompleted, err = d.ReadBool()
		case 12:
			m.RequestRouting = &RequestRouting{}
			err = d.ReadMessage(m.RequestRouting)
		case 24:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ClientGenerateResponseStream represents ClientGenerateResponseStream (ext 1003 on ProcessQueryResponse).
type ClientGenerateResponseStream struct {
	Response  *ClientGenerateResponse
	EndOfData *Empty
	Unknown   []byte
}

func (m *ClientGenerateResponseStream) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.Response != nil {
		if err := e.AppendMessage(1, m.Response); err != nil {
			return nil, err
		}
	}
	if m.EndOfData != nil {
		if err := e.AppendMessage(2, m.EndOfData); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ClientGenerateResponseStream) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Response = &ClientGenerateResponse{}
			err = d.ReadMessage(m.Response)
		case 2:
			m.EndOfData = &Empty{}
			err = d.ReadMessage(m.EndOfData)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// PrefetchInputRequest carries prompt text, attachments, and desktop context on ext 1007.
type PrefetchInputRequest struct {
	Prompt        string
	DeviceContext *DesktopDeviceContext
	Attachments   []*UserQueryAttachment
	Commit        bool
	Unknown       []byte
}

func (m *PrefetchInputRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Prompt)
	if m.DeviceContext != nil {
		if err := e.AppendMessage(2, m.DeviceContext); err != nil {
			return nil, err
		}
	}
	for _, att := range m.Attachments {
		if att != nil {
			if err := e.AppendMessage(3, att); err != nil {
				return nil, err
			}
		}
	}
	e.AppendBool(4, m.Commit)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *PrefetchInputRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Prompt, err = d.ReadString()
		case 2:
			m.DeviceContext = &DesktopDeviceContext{}
			err = d.ReadMessage(m.DeviceContext)
		case 3:
			att := &UserQueryAttachment{}
			if err := d.ReadMessage(att); err != nil {
				return err
			}
			m.Attachments = append(m.Attachments, att)
		case 4:
			m.Commit, err = d.ReadBool()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ProcessQueryRequest represents ROBINStreamingProcessQueryRequest with exact Proto2 extensions.
type ProcessQueryRequest struct {
	TurnSequenceNumber   int32
	Initial              *ProcessQueryInitialRequest // ext 1000
	PrefetchInputFeature *Empty                      // ext 1004
	PrefetchInput        *PrefetchInputRequest       // ext 1007
	UpdateQueryParams    []byte                      // ext 1008
	CancelRequest        *Empty                      // ext 1009
	HalfCloseFeature     *Empty                      // ext 1010
	ExecutionResult      *RobinOpResultStream        // ext 1011
	ClientToolsUpdate    *ClientToolsUpdateRequest   // ext 1013
	RawExtensions        map[int32][]byte
	Unknown              []byte
}

func (m *ProcessQueryRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(1, m.TurnSequenceNumber)
	if m.Initial != nil {
		if err := e.AppendMessage(ExtProcessQueryInitialRequest, m.Initial); err != nil {
			return nil, err
		}
	}
	if m.PrefetchInputFeature != nil {
		if err := e.AppendMessage(ExtPrefetchInputFeature, m.PrefetchInputFeature); err != nil {
			return nil, err
		}
	}
	if m.PrefetchInput != nil {
		if err := e.AppendMessage(ExtPrefetchInputRequest, m.PrefetchInput); err != nil {
			return nil, err
		}
	}
	e.AppendBytes(ExtUpdateQueryParamsRequest, m.UpdateQueryParams)
	if m.CancelRequest != nil {
		if err := e.AppendMessage(ExtCancelRequest, m.CancelRequest); err != nil {
			return nil, err
		}
	}
	if m.HalfCloseFeature != nil {
		if err := e.AppendMessage(ExtHalfCloseFeature, m.HalfCloseFeature); err != nil {
			return nil, err
		}
	}
	if m.ExecutionResult != nil {
		if err := e.AppendMessage(ExtRobinOpResultStream, m.ExecutionResult); err != nil {
			return nil, err
		}
	}
	if m.ClientToolsUpdate != nil {
		if err := e.AppendMessage(ExtClientToolsUpdateRequest, m.ClientToolsUpdate); err != nil {
			return nil, err
		}
	}
	if len(m.RawExtensions) > 0 {
		for _, k := range sortedInt32Keys(m.RawExtensions) {
			e.AppendBytesAlways(k, m.RawExtensions[k])
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ProcessQueryRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.TurnSequenceNumber, err = d.ReadInt32()
		case ExtProcessQueryInitialRequest:
			m.Initial = &ProcessQueryInitialRequest{}
			err = d.ReadMessage(m.Initial)
		case ExtPrefetchInputFeature:
			m.PrefetchInputFeature = &Empty{}
			err = d.ReadMessage(m.PrefetchInputFeature)
		case ExtPrefetchInputRequest:
			m.PrefetchInput = &PrefetchInputRequest{}
			err = d.ReadMessage(m.PrefetchInput)
		case ExtUpdateQueryParamsRequest:
			m.UpdateQueryParams, err = d.ReadBytes()
		case ExtCancelRequest:
			m.CancelRequest = &Empty{}
			err = d.ReadMessage(m.CancelRequest)
		case ExtHalfCloseFeature:
			m.HalfCloseFeature = &Empty{}
			err = d.ReadMessage(m.HalfCloseFeature)
		case ExtRobinOpResultStream:
			m.ExecutionResult = &RobinOpResultStream{}
			err = d.ReadMessage(m.ExecutionResult)
		case ExtClientToolsUpdateRequest:
			m.ClientToolsUpdate = &ClientToolsUpdateRequest{}
			err = d.ReadMessage(m.ClientToolsUpdate)
		default:
			if wt == WireBytes && fn >= 1000 {
				raw, err := d.ReadBytes()
				if err != nil {
					return err
				}
				if m.RawExtensions == nil {
					m.RawExtensions = make(map[int32][]byte)
				}
				m.RawExtensions[fn] = raw
			} else {
				raw, err := d.Skip(fn, wt)
				if err != nil {
					return err
				}
				m.Unknown = append(m.Unknown, raw...)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ProcessQueryResponse represents ROBINStreamingProcessQueryResponse with exact Proto2 extensions.
type ProcessQueryResponse struct {
	TurnSequenceNumber        int32
	Initial                   *ProcessQueryInitialResponse     // ext 1000
	ClientGenerate            *ClientGenerateResponseStream    // ext 1003
	UpdateQueryParamsResponse []byte                           // ext 1006
	Execution                 *RobinOpRequestStream            // ext 1008
	HalfClose                 *Empty                           // ext 1009
	ClientToolsUpdateResponse *ClientToolsUpdateResponse       // ext 1013
	ContinuationIdentifiers   *ContinuationIdentifiersResponse // ext 1014
	RawExtensions             map[int32][]byte
	Unknown                   []byte
}

func (m *ProcessQueryResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(1, m.TurnSequenceNumber)
	if m.Initial != nil {
		if err := e.AppendMessage(ExtProcessQueryInitialResponse, m.Initial); err != nil {
			return nil, err
		}
	}
	if m.ClientGenerate != nil {
		if err := e.AppendMessage(ExtClientGenerateResponseStream, m.ClientGenerate); err != nil {
			return nil, err
		}
	}
	e.AppendBytes(ExtUpdateQueryParamsResponse, m.UpdateQueryParamsResponse)
	if m.Execution != nil {
		if err := e.AppendMessage(ExtRobinOpRequestStream, m.Execution); err != nil {
			return nil, err
		}
	}
	if m.HalfClose != nil {
		if err := e.AppendMessage(ExtHalfCloseResponse, m.HalfClose); err != nil {
			return nil, err
		}
	}
	if m.ClientToolsUpdateResponse != nil {
		if err := e.AppendMessage(ExtClientToolsUpdateResponse, m.ClientToolsUpdateResponse); err != nil {
			return nil, err
		}
	}
	if m.ContinuationIdentifiers != nil {
		if err := e.AppendMessage(ExtContinuationIdentifiersResponse, m.ContinuationIdentifiers); err != nil {
			return nil, err
		}
	}
	if len(m.RawExtensions) > 0 {
		for _, k := range sortedInt32Keys(m.RawExtensions) {
			e.AppendBytesAlways(k, m.RawExtensions[k])
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ProcessQueryResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.TurnSequenceNumber, err = d.ReadInt32()
		case ExtProcessQueryInitialResponse:
			m.Initial = &ProcessQueryInitialResponse{}
			err = d.ReadMessage(m.Initial)
		case ExtClientGenerateResponseStream:
			m.ClientGenerate = &ClientGenerateResponseStream{}
			err = d.ReadMessage(m.ClientGenerate)
		case ExtUpdateQueryParamsResponse:
			m.UpdateQueryParamsResponse, err = d.ReadBytes()
		case ExtRobinOpRequestStream:
			m.Execution = &RobinOpRequestStream{}
			err = d.ReadMessage(m.Execution)
		case ExtHalfCloseResponse:
			m.HalfClose = &Empty{}
			err = d.ReadMessage(m.HalfClose)
		case ExtClientToolsUpdateResponse:
			m.ClientToolsUpdateResponse = &ClientToolsUpdateResponse{}
			err = d.ReadMessage(m.ClientToolsUpdateResponse)
		case ExtContinuationIdentifiersResponse:
			m.ContinuationIdentifiers = &ContinuationIdentifiersResponse{}
			err = d.ReadMessage(m.ContinuationIdentifiers)
		default:
			if wt == WireBytes && fn >= 1000 {
				raw, err := d.ReadBytes()
				if err != nil {
					return err
				}
				if m.RawExtensions == nil {
					m.RawExtensions = make(map[int32][]byte)
				}
				m.RawExtensions[fn] = raw
			} else {
				raw, err := d.Skip(fn, wt)
				if err != nil {
					return err
				}
				m.Unknown = append(m.Unknown, raw...)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// --- ProcessSession Messages ---

type SessionContinuation struct {
	Token []byte
}

func (m *SessionContinuation) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendBytes(1, m.Token)
	return e.Bytes(), nil
}

func (m *SessionContinuation) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Token, err = d.ReadBytes()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type SessionRecovery struct {
	Token                          []byte
	LastReceivedOutputSequenceNum  int64
}

func (m *SessionRecovery) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendBytes(1, m.Token)
	e.AppendInt64(2, m.LastReceivedOutputSequenceNum)
	return e.Bytes(), nil
}

func (m *SessionRecovery) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Token, err = d.ReadBytes()
		case 2:
			m.LastReceivedOutputSequenceNum, err = d.ReadInt64()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type SessionMetadata struct {
	ConversationID     string
	RobinMode          int32
	RequestedBardMode  int32
	FeatureMode        int32
	RemoteDeviceTarget *RemoteDeviceTarget
	AssistantDeviceID  string
	Unknown            []byte
}

func (m *SessionMetadata) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ConversationID)
	e.AppendInt32(2, m.RobinMode)
	e.AppendInt32(3, m.RequestedBardMode)
	e.AppendInt32(8, m.FeatureMode)
	if m.RemoteDeviceTarget != nil {
		if err := e.AppendMessage(9, m.RemoteDeviceTarget); err != nil {
			return nil, err
		}
	}
	e.AppendString(16, m.AssistantDeviceID)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *SessionMetadata) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ConversationID, err = d.ReadString()
		case 2:
			m.RobinMode, err = d.ReadInt32()
		case 3:
			m.RequestedBardMode, err = d.ReadInt32()
		case 8:
			m.FeatureMode, err = d.ReadInt32()
		case 9:
			m.RemoteDeviceTarget = &RemoteDeviceTarget{}
			err = d.ReadMessage(m.RemoteDeviceTarget)
		case 16:
			m.AssistantDeviceID, err = d.ReadString()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type SessionStart struct {
	SessionMetadata *SessionMetadata
	Unknown         []byte
}

func (m *SessionStart) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.SessionMetadata != nil {
		if err := e.AppendMessage(1, m.SessionMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *SessionStart) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.SessionMetadata = &SessionMetadata{}
			err = d.ReadMessage(m.SessionMetadata)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ProcessSessionInitialRequest struct {
	RequestMetadata       *RequestMetadata
	ClientSessionTimeUsec int64
	SessionContinuation   *SessionContinuation
	SessionStart          *SessionStart
	SessionRecovery       *SessionRecovery
}

func (m *ProcessSessionInitialRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.RequestMetadata != nil {
		if err := e.AppendMessage(1, m.RequestMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendInt64(2, m.ClientSessionTimeUsec)
	if m.SessionContinuation != nil {
		if err := e.AppendMessage(6, m.SessionContinuation); err != nil {
			return nil, err
		}
	}
	if m.SessionStart != nil {
		if err := e.AppendMessage(8, m.SessionStart); err != nil {
			return nil, err
		}
	}
	if m.SessionRecovery != nil {
		if err := e.AppendMessage(10, m.SessionRecovery); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ProcessSessionInitialRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.RequestMetadata = &RequestMetadata{}
			err = d.ReadMessage(m.RequestMetadata)
		case 2:
			m.ClientSessionTimeUsec, err = d.ReadInt64()
		case 6:
			m.SessionContinuation = &SessionContinuation{}
			err = d.ReadMessage(m.SessionContinuation)
		case 8:
			m.SessionStart = &SessionStart{}
			err = d.ReadMessage(m.SessionStart)
		case 10:
			m.SessionRecovery = &SessionRecovery{}
			err = d.ReadMessage(m.SessionRecovery)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ProcessSessionInitialResponse struct {
	ResponseMetadata         *ResponseMetadata
	SessionRecoveryDataToken []byte
	Unknown                  []byte
}

func (m *ProcessSessionInitialResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(1, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendBytes(4, m.SessionRecoveryDataToken)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ProcessSessionInitialResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		case 4:
			m.SessionRecoveryDataToken, err = d.ReadBytes()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type SessionTextInput struct {
	Text            string
	ClientMessageID string
}

func (m *SessionTextInput) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Text)
	e.AppendString(2, m.ClientMessageID)
	return e.Bytes(), nil
}

func (m *SessionTextInput) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Text, err = d.ReadString()
		case 2:
			m.ClientMessageID, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type SessionInput struct {
	SequenceNumber int64
	RobinOpResult  *RobinOpResult
	TextInput      *SessionTextInput
	Unknown        []byte
}

func (m *SessionInput) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt64(1, m.SequenceNumber)
	if m.RobinOpResult != nil {
		if err := e.AppendMessage(8, m.RobinOpResult); err != nil {
			return nil, err
		}
	}
	if m.TextInput != nil {
		if err := e.AppendMessage(10, m.TextInput); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *SessionInput) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.SequenceNumber, err = d.ReadInt64()
		case 8:
			m.RobinOpResult = &RobinOpResult{}
			err = d.ReadMessage(m.RobinOpResult)
		case 10:
			m.TextInput = &SessionTextInput{}
			err = d.ReadMessage(m.TextInput)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type SessionOutput struct {
	SequenceNumber int64
	RobinOpRequest *RobinOpRequest
	Unknown        []byte
}

func (m *SessionOutput) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt64(1, m.SequenceNumber)
	if m.RobinOpRequest != nil {
		if err := e.AppendMessage(6, m.RobinOpRequest); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *SessionOutput) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.SequenceNumber, err = d.ReadInt64()
		case 6:
			m.RobinOpRequest = &RobinOpRequest{}
			err = d.ReadMessage(m.RobinOpRequest)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type SessionPing struct{ ID int32 }

func (m *SessionPing) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	e.AppendInt32(1, m.ID)
	return e.Bytes(), nil
}

func (m *SessionPing) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		if fn == 1 {
			m.ID, err = d.ReadInt32()
		} else {
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type SessionPong struct{ ID int32 }

func (m *SessionPong) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	e.AppendInt32(1, m.ID)
	return e.Bytes(), nil
}

func (m *SessionPong) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		if fn == 1 {
			m.ID, err = d.ReadInt32()
		} else {
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type SessionDisconnect struct{ Reason int32 }

func (m *SessionDisconnect) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	e.AppendInt32(1, m.Reason)
	return e.Bytes(), nil
}

func (m *SessionDisconnect) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		if fn == 1 {
			m.Reason, err = d.ReadInt32()
		} else {
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type SessionOutputAck struct{ LastReceivedSequenceNumber int64 }

func (m *SessionOutputAck) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	e.AppendInt64(1, m.LastReceivedSequenceNumber)
	return e.Bytes(), nil
}

func (m *SessionOutputAck) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		if fn == 1 {
			m.LastReceivedSequenceNumber, err = d.ReadInt64()
		} else {
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type SessionReconnect struct {
	ContinuationToken []byte
	Reason            int32
}

func (m *SessionReconnect) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	e.AppendBytes(2, m.ContinuationToken)
	e.AppendInt32(3, m.Reason)
	return e.Bytes(), nil
}

func (m *SessionReconnect) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 2:
			m.ContinuationToken, err = d.ReadBytes()
		case 3:
			m.Reason, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ProcessSessionRequest represents ROBINSessionProcessSessionRequest.
type ProcessSessionRequest struct {
	InitialRequest *ProcessSessionInitialRequest
	Input          *SessionInput
	Ping           *SessionPing
	Disconnect     *SessionDisconnect
	OutputAck      *SessionOutputAck
	Pong           *SessionPong
	Unknown        []byte
}

func (m *ProcessSessionRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.InitialRequest != nil {
		if err := e.AppendMessage(1, m.InitialRequest); err != nil {
			return nil, err
		}
	}
	if m.Input != nil {
		if err := e.AppendMessage(2, m.Input); err != nil {
			return nil, err
		}
	}
	if m.Ping != nil {
		if err := e.AppendMessage(3, m.Ping); err != nil {
			return nil, err
		}
	}
	if m.Disconnect != nil {
		if err := e.AppendMessage(4, m.Disconnect); err != nil {
			return nil, err
		}
	}
	if m.OutputAck != nil {
		if err := e.AppendMessage(5, m.OutputAck); err != nil {
			return nil, err
		}
	}
	if m.Pong != nil {
		if err := e.AppendMessage(6, m.Pong); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ProcessSessionRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.InitialRequest = &ProcessSessionInitialRequest{}
			err = d.ReadMessage(m.InitialRequest)
		case 2:
			m.Input = &SessionInput{}
			err = d.ReadMessage(m.Input)
		case 3:
			m.Ping = &SessionPing{}
			err = d.ReadMessage(m.Ping)
		case 4:
			m.Disconnect = &SessionDisconnect{}
			err = d.ReadMessage(m.Disconnect)
		case 5:
			m.OutputAck = &SessionOutputAck{}
			err = d.ReadMessage(m.OutputAck)
		case 6:
			m.Pong = &SessionPong{}
			err = d.ReadMessage(m.Pong)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ProcessSessionResponse represents ROBINSessionProcessSessionResponse.
type ProcessSessionResponse struct {
	InitialResponse     *ProcessSessionInitialResponse
	Output              *SessionOutput
	Pong                *SessionPong
	DisconnectConfirmed *Empty
	Reconnect           *SessionReconnect
	Ping                *SessionPing
	Unknown             []byte
}

func (m *ProcessSessionResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.InitialResponse != nil {
		if err := e.AppendMessage(1, m.InitialResponse); err != nil {
			return nil, err
		}
	}
	if m.Output != nil {
		if err := e.AppendMessage(2, m.Output); err != nil {
			return nil, err
		}
	}
	if m.Pong != nil {
		if err := e.AppendMessage(3, m.Pong); err != nil {
			return nil, err
		}
	}
	if m.DisconnectConfirmed != nil {
		if err := e.AppendMessage(4, m.DisconnectConfirmed); err != nil {
			return nil, err
		}
	}
	if m.Reconnect != nil {
		if err := e.AppendMessage(5, m.Reconnect); err != nil {
			return nil, err
		}
	}
	if m.Ping != nil {
		if err := e.AppendMessage(7, m.Ping); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ProcessSessionResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.InitialResponse = &ProcessSessionInitialResponse{}
			err = d.ReadMessage(m.InitialResponse)
		case 2:
			m.Output = &SessionOutput{}
			err = d.ReadMessage(m.Output)
		case 3:
			m.Pong = &SessionPong{}
			err = d.ReadMessage(m.Pong)
		case 4:
			m.DisconnectConfirmed = &Empty{}
			err = d.ReadMessage(m.DisconnectConfirmed)
		case 5:
			m.Reconnect = &SessionReconnect{}
			err = d.ReadMessage(m.Reconnect)
		case 7:
			m.Ping = &SessionPing{}
			err = d.ReadMessage(m.Ping)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// --- Vega Tasks Messages ---

type VegaTaskSchedule struct {
	Kind         int32
	RunAt        *Timestamp
	Every        *Duration
	Time         *TimeOfDay
	DaysOfWeek   []int32
	DayOfMonth   int32
	Month        int32
	TimeZone     string
	FlexibleTime bool
	EndsOn       *Date
	Summary      string
}

func (m *VegaTaskSchedule) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(1, m.Kind)
	if m.RunAt != nil {
		if err := e.AppendMessage(2, m.RunAt); err != nil {
			return nil, err
		}
	}
	if m.Every != nil {
		if err := e.AppendMessage(3, m.Every); err != nil {
			return nil, err
		}
	}
	if m.Time != nil {
		if err := e.AppendMessage(4, m.Time); err != nil {
			return nil, err
		}
	}
	e.AppendPackedInt32(5, m.DaysOfWeek)
	e.AppendInt32(6, m.DayOfMonth)
	e.AppendInt32(7, m.Month)
	e.AppendString(8, m.TimeZone)
	e.AppendBool(9, m.FlexibleTime)
	if m.EndsOn != nil {
		if err := e.AppendMessage(10, m.EndsOn); err != nil {
			return nil, err
		}
	}
	e.AppendString(11, m.Summary)
	return e.Bytes(), nil
}

func (m *VegaTaskSchedule) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Kind, err = d.ReadInt32()
		case 2:
			m.RunAt = &Timestamp{}
			err = d.ReadMessage(m.RunAt)
		case 3:
			m.Every = &Duration{}
			err = d.ReadMessage(m.Every)
		case 4:
			m.Time = &TimeOfDay{}
			err = d.ReadMessage(m.Time)
		case 5:
			vals, err := d.ReadPackedInt32(wt)
			if err != nil {
				return err
			}
			m.DaysOfWeek = append(m.DaysOfWeek, vals...)
		case 6:
			m.DayOfMonth, err = d.ReadInt32()
		case 7:
			m.Month, err = d.ReadInt32()
		case 8:
			m.TimeZone, err = d.ReadString()
		case 9:
			m.FlexibleTime, err = d.ReadBool()
		case 10:
			m.EndsOn = &Date{}
			err = d.ReadMessage(m.EndsOn)
		case 11:
			m.Summary, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// VegaTask represents ROBINVegaTask.
type VegaTask struct {
	TaskID         string
	Revision       int64
	Title          string
	Description    string
	Status         int32
	Schedule       *VegaTaskSchedule
	NextRunAt      *Timestamp
	CreatedAt      *Timestamp
	UpdatedAt      *Timestamp
	ConversationID string
	SupportsRunNow bool
	Unknown        []byte
}

func (m *VegaTask) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.TaskID)
	e.AppendInt64(2, m.Revision)
	e.AppendString(3, m.Title)
	e.AppendString(4, m.Description)
	e.AppendInt32(5, m.Status)
	if m.Schedule != nil {
		if err := e.AppendMessage(6, m.Schedule); err != nil {
			return nil, err
		}
	}
	if m.NextRunAt != nil {
		if err := e.AppendMessage(7, m.NextRunAt); err != nil {
			return nil, err
		}
	}
	if m.CreatedAt != nil {
		if err := e.AppendMessage(8, m.CreatedAt); err != nil {
			return nil, err
		}
	}
	if m.UpdatedAt != nil {
		if err := e.AppendMessage(9, m.UpdatedAt); err != nil {
			return nil, err
		}
	}
	e.AppendString(101, m.ConversationID)
	e.AppendBool(102, m.SupportsRunNow)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *VegaTask) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.TaskID, err = d.ReadString()
		case 2:
			m.Revision, err = d.ReadInt64()
		case 3:
			m.Title, err = d.ReadString()
		case 4:
			m.Description, err = d.ReadString()
		case 5:
			m.Status, err = d.ReadInt32()
		case 6:
			m.Schedule = &VegaTaskSchedule{}
			err = d.ReadMessage(m.Schedule)
		case 7:
			m.NextRunAt = &Timestamp{}
			err = d.ReadMessage(m.NextRunAt)
		case 8:
			m.CreatedAt = &Timestamp{}
			err = d.ReadMessage(m.CreatedAt)
		case 9:
			m.UpdatedAt = &Timestamp{}
			err = d.ReadMessage(m.UpdatedAt)
		case 101:
			m.ConversationID, err = d.ReadString()
		case 102:
			m.SupportsRunNow, err = d.ReadBool()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type VegaActivityStatus struct {
	Kind int32
	Text string
}

func (m *VegaActivityStatus) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(1, m.Kind)
	e.AppendString(2, m.Text)
	return e.Bytes(), nil
}

func (m *VegaActivityStatus) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Kind, err = d.ReadInt32()
		case 2:
			m.Text, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type VegaChoiceInputOption struct {
	OptionID string
	Label    string
	Subtitle string
}

func (m *VegaChoiceInputOption) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.OptionID)
	e.AppendString(2, m.Label)
	e.AppendString(3, m.Subtitle)
	return e.Bytes(), nil
}

func (m *VegaChoiceInputOption) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.OptionID, err = d.ReadString()
		case 2:
			m.Label, err = d.ReadString()
		case 3:
			m.Subtitle, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type VegaChoiceInput struct {
	Style         int32
	Prompt        string
	Options       []*VegaChoiceInputOption
	AllowFreeText bool
}

func (m *VegaChoiceInput) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(1, m.Style)
	e.AppendString(2, m.Prompt)
	for _, opt := range m.Options {
		if opt != nil {
			if err := e.AppendMessage(3, opt); err != nil {
				return nil, err
			}
		}
	}
	e.AppendBool(4, m.AllowFreeText)
	return e.Bytes(), nil
}

func (m *VegaChoiceInput) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Style, err = d.ReadInt32()
		case 2:
			m.Prompt, err = d.ReadString()
		case 3:
			opt := &VegaChoiceInputOption{}
			if err := d.ReadMessage(opt); err != nil {
				return err
			}
			m.Options = append(m.Options, opt)
		case 4:
			m.AllowFreeText, err = d.ReadBool()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type VegaReviewInputDetailRow struct {
	Label string
	Value string
}

func (m *VegaReviewInputDetailRow) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Label)
	e.AppendString(2, m.Value)
	return e.Bytes(), nil
}

func (m *VegaReviewInputDetailRow) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Label, err = d.ReadString()
		case 2:
			m.Value, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type VegaReviewInput struct {
	Heading      string
	Rows         []*VegaReviewInputDetailRow
	ConfirmLabel string
}

func (m *VegaReviewInput) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Heading)
	for _, r := range m.Rows {
		if r != nil {
			if err := e.AppendMessage(2, r); err != nil {
				return nil, err
			}
		}
	}
	e.AppendString(3, m.ConfirmLabel)
	return e.Bytes(), nil
}

func (m *VegaReviewInput) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Heading, err = d.ReadString()
		case 2:
			r := &VegaReviewInputDetailRow{}
			if err := d.ReadMessage(r); err != nil {
				return err
			}
			m.Rows = append(m.Rows, r)
		case 3:
			m.ConfirmLabel, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type VegaPendingInput struct {
	InputID         string
	ActionChipLabel string
	Choice          *VegaChoiceInput
	Review          *VegaReviewInput
	PendingHash     string
	ExpiresAt       *Timestamp
}

func (m *VegaPendingInput) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.InputID)
	e.AppendString(2, m.ActionChipLabel)
	if m.Choice != nil {
		if err := e.AppendMessage(3, m.Choice); err != nil {
			return nil, err
		}
	}
	if m.Review != nil {
		if err := e.AppendMessage(4, m.Review); err != nil {
			return nil, err
		}
	}
	e.AppendString(5, m.PendingHash)
	if m.ExpiresAt != nil {
		if err := e.AppendMessage(6, m.ExpiresAt); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *VegaPendingInput) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.InputID, err = d.ReadString()
		case 2:
			m.ActionChipLabel, err = d.ReadString()
		case 3:
			m.Choice = &VegaChoiceInput{}
			err = d.ReadMessage(m.Choice)
		case 4:
			m.Review = &VegaReviewInput{}
			err = d.ReadMessage(m.Review)
		case 5:
			m.PendingHash, err = d.ReadString()
		case 6:
			m.ExpiresAt = &Timestamp{}
			err = d.ReadMessage(m.ExpiresAt)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type VegaTrajectoryStep struct {
	State             int32
	Timestamp         *Timestamp
	Text              string
	Kind              int32
	Detail            string
	NarrationMarkdown string
}

func (m *VegaTrajectoryStep) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(1, m.State)
	if m.Timestamp != nil {
		if err := e.AppendMessage(2, m.Timestamp); err != nil {
			return nil, err
		}
	}
	e.AppendString(3, m.Text)
	e.AppendInt32(101, m.Kind)
	e.AppendString(102, m.Detail)
	e.AppendString(103, m.NarrationMarkdown)
	return e.Bytes(), nil
}

func (m *VegaTrajectoryStep) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.State, err = d.ReadInt32()
		case 2:
			m.Timestamp = &Timestamp{}
			err = d.ReadMessage(m.Timestamp)
		case 3:
			m.Text, err = d.ReadString()
		case 101:
			m.Kind, err = d.ReadInt32()
		case 102:
			m.Detail, err = d.ReadString()
		case 103:
			m.NarrationMarkdown, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type VegaBrowserScreenshot struct {
	URL       string
	Timestamp *Timestamp
}

func (m *VegaBrowserScreenshot) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.URL)
	if m.Timestamp != nil {
		if err := e.AppendMessage(2, m.Timestamp); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *VegaBrowserScreenshot) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.URL, err = d.ReadString()
		case 2:
			m.Timestamp = &Timestamp{}
			err = d.ReadMessage(m.Timestamp)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// VegaTaskRun represents ROBINVegaTaskRun.
type VegaTaskRun struct {
	RunID              string
	TaskID             string
	Revision           int64
	Title              string
	Recurring          bool
	State              int32
	Activity           *VegaActivityStatus
	Summary            string
	PendingInput       *VegaPendingInput
	CreatedAt          *Timestamp
	StartedAt          *Timestamp
	EndedAt            *Timestamp
	UpdatedAt          *Timestamp
	Steps              []*VegaTrajectoryStep
	ConversationID     string
	BrowserScreenshots []*VegaBrowserScreenshot
	Unknown            []byte
}

func (m *VegaTaskRun) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.RunID)
	e.AppendString(2, m.TaskID)
	e.AppendInt64(3, m.Revision)
	e.AppendString(4, m.Title)
	e.AppendBool(5, m.Recurring)
	e.AppendInt32(6, m.State)
	if m.Activity != nil {
		if err := e.AppendMessage(7, m.Activity); err != nil {
			return nil, err
		}
	}
	e.AppendString(8, m.Summary)
	if m.PendingInput != nil {
		if err := e.AppendMessage(9, m.PendingInput); err != nil {
			return nil, err
		}
	}
	if m.CreatedAt != nil {
		if err := e.AppendMessage(11, m.CreatedAt); err != nil {
			return nil, err
		}
	}
	if m.StartedAt != nil {
		if err := e.AppendMessage(12, m.StartedAt); err != nil {
			return nil, err
		}
	}
	if m.EndedAt != nil {
		if err := e.AppendMessage(13, m.EndedAt); err != nil {
			return nil, err
		}
	}
	if m.UpdatedAt != nil {
		if err := e.AppendMessage(14, m.UpdatedAt); err != nil {
			return nil, err
		}
	}
	for _, st := range m.Steps {
		if st != nil {
			if err := e.AppendMessage(15, st); err != nil {
				return nil, err
			}
		}
	}
	e.AppendString(101, m.ConversationID)
	for _, bs := range m.BrowserScreenshots {
		if bs != nil {
			if err := e.AppendMessage(102, bs); err != nil {
				return nil, err
			}
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *VegaTaskRun) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.RunID, err = d.ReadString()
		case 2:
			m.TaskID, err = d.ReadString()
		case 3:
			m.Revision, err = d.ReadInt64()
		case 4:
			m.Title, err = d.ReadString()
		case 5:
			m.Recurring, err = d.ReadBool()
		case 6:
			m.State, err = d.ReadInt32()
		case 7:
			m.Activity = &VegaActivityStatus{}
			err = d.ReadMessage(m.Activity)
		case 8:
			m.Summary, err = d.ReadString()
		case 9:
			m.PendingInput = &VegaPendingInput{}
			err = d.ReadMessage(m.PendingInput)
		case 11:
			m.CreatedAt = &Timestamp{}
			err = d.ReadMessage(m.CreatedAt)
		case 12:
			m.StartedAt = &Timestamp{}
			err = d.ReadMessage(m.StartedAt)
		case 13:
			m.EndedAt = &Timestamp{}
			err = d.ReadMessage(m.EndedAt)
		case 14:
			m.UpdatedAt = &Timestamp{}
			err = d.ReadMessage(m.UpdatedAt)
		case 15:
			st := &VegaTrajectoryStep{}
			if err := d.ReadMessage(st); err != nil {
				return err
			}
			m.Steps = append(m.Steps, st)
		case 101:
			m.ConversationID, err = d.ReadString()
		case 102:
			bs := &VegaBrowserScreenshot{}
			if err := d.ReadMessage(bs); err != nil {
				return err
			}
			m.BrowserScreenshots = append(m.BrowserScreenshots, bs)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ListVegaTasksRequest struct {
	ScheduledOnly   bool
	PageSize        int32
	PageToken       string
	RequestMetadata *RequestMetadata
}

func (m *ListVegaTasksRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendBool(1, m.ScheduledOnly)
	e.AppendInt32(2, m.PageSize)
	e.AppendString(3, m.PageToken)
	if m.RequestMetadata != nil {
		if err := e.AppendMessage(100, m.RequestMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ListVegaTasksRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ScheduledOnly, err = d.ReadBool()
		case 2:
			m.PageSize, err = d.ReadInt32()
		case 3:
			m.PageToken, err = d.ReadString()
		case 100:
			m.RequestMetadata = &RequestMetadata{}
			err = d.ReadMessage(m.RequestMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ListVegaTasksResponse struct {
	Tasks            []*VegaTask
	NextPageToken    string
	TotalSize        int32
	ResponseMetadata *ResponseMetadata
}

func (m *ListVegaTasksResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, t := range m.Tasks {
		if t != nil {
			if err := e.AppendMessage(1, t); err != nil {
				return nil, err
			}
		}
	}
	e.AppendString(2, m.NextPageToken)
	e.AppendInt32(3, m.TotalSize)
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(100, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ListVegaTasksResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			t := &VegaTask{}
			if err := d.ReadMessage(t); err != nil {
				return err
			}
			m.Tasks = append(m.Tasks, t)
		case 2:
			m.NextPageToken, err = d.ReadString()
		case 3:
			m.TotalSize, err = d.ReadInt32()
		case 100:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type GetVegaTaskRequest struct {
	TaskID          string
	RequestMetadata *RequestMetadata
}

func (m *GetVegaTaskRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.TaskID)
	if m.RequestMetadata != nil {
		if err := e.AppendMessage(100, m.RequestMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *GetVegaTaskRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.TaskID, err = d.ReadString()
		case 100:
			m.RequestMetadata = &RequestMetadata{}
			err = d.ReadMessage(m.RequestMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type GetVegaTaskResponse struct {
	Task             *VegaTask
	ResponseMetadata *ResponseMetadata
}

func (m *GetVegaTaskResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.Task != nil {
		if err := e.AppendMessage(1, m.Task); err != nil {
			return nil, err
		}
	}
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(100, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *GetVegaTaskResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Task = &VegaTask{}
			err = d.ReadMessage(m.Task)
		case 100:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ListVegaTaskRunsRequest struct {
	TaskID          string
	States          []int32
	PageSize        int32
	PageToken       string
	RequestMetadata *RequestMetadata
}

func (m *ListVegaTaskRunsRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.TaskID)
	e.AppendPackedInt32(2, m.States)
	e.AppendInt32(3, m.PageSize)
	e.AppendString(4, m.PageToken)
	if m.RequestMetadata != nil {
		if err := e.AppendMessage(100, m.RequestMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ListVegaTaskRunsRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.TaskID, err = d.ReadString()
		case 2:
			vals, err := d.ReadPackedInt32(wt)
			if err != nil {
				return err
			}
			m.States = append(m.States, vals...)
		case 3:
			m.PageSize, err = d.ReadInt32()
		case 4:
			m.PageToken, err = d.ReadString()
		case 100:
			m.RequestMetadata = &RequestMetadata{}
			err = d.ReadMessage(m.RequestMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ListVegaTaskRunsResponse struct {
	Runs             []*VegaTaskRun
	NextPageToken    string
	ResponseMetadata *ResponseMetadata
}

func (m *ListVegaTaskRunsResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, r := range m.Runs {
		if r != nil {
			if err := e.AppendMessage(1, r); err != nil {
				return nil, err
			}
		}
	}
	e.AppendString(2, m.NextPageToken)
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(100, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ListVegaTaskRunsResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			r := &VegaTaskRun{}
			if err := d.ReadMessage(r); err != nil {
				return err
			}
			m.Runs = append(m.Runs, r)
		case 2:
			m.NextPageToken, err = d.ReadString()
		case 100:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type GetVegaTaskRunRequest struct {
	RunID           string
	RequestMetadata *RequestMetadata
}

func (m *GetVegaTaskRunRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.RunID)
	if m.RequestMetadata != nil {
		if err := e.AppendMessage(100, m.RequestMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *GetVegaTaskRunRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.RunID, err = d.ReadString()
		case 100:
			m.RequestMetadata = &RequestMetadata{}
			err = d.ReadMessage(m.RequestMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type GetVegaTaskRunResponse struct {
	Run              *VegaTaskRun
	ResponseMetadata *ResponseMetadata
}

func (m *GetVegaTaskRunResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.Run != nil {
		if err := e.AppendMessage(1, m.Run); err != nil {
			return nil, err
		}
	}
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(100, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *GetVegaTaskRunResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Run = &VegaTaskRun{}
			err = d.ReadMessage(m.Run)
		case 100:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type VegaEditTask struct {
	Task       *VegaTask
	UpdateMask *FieldMask
}

func (m *VegaEditTask) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.Task != nil {
		if err := e.AppendMessage(1, m.Task); err != nil {
			return nil, err
		}
	}
	if m.UpdateMask != nil {
		if err := e.AppendMessage(2, m.UpdateMask); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *VegaEditTask) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Task = &VegaTask{}
			err = d.ReadMessage(m.Task)
		case 2:
			m.UpdateMask = &FieldMask{}
			err = d.ReadMessage(m.UpdateMask)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type VegaInputAnswer struct {
	InputID          string
	SelectedOptionID string
	FreeText         string
	Confirmed        *bool
	PendingHash      string
}

func (m *VegaInputAnswer) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.InputID)
	e.AppendString(2, m.SelectedOptionID)
	e.AppendString(3, m.FreeText)
	if m.Confirmed != nil {
		e.AppendBoolAlways(4, *m.Confirmed)
	}
	e.AppendString(5, m.PendingHash)
	return e.Bytes(), nil
}

func (m *VegaInputAnswer) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.InputID, err = d.ReadString()
		case 2:
			m.SelectedOptionID, err = d.ReadString()
		case 3:
			m.FreeText, err = d.ReadString()
		case 4:
			v, err := d.ReadBool()
			if err != nil {
				return err
			}
			m.Confirmed = &v
		case 5:
			m.PendingHash, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type VegaSteerRun struct {
	Text string
}

func (m *VegaSteerRun) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Text)
	return e.Bytes(), nil
}

func (m *VegaSteerRun) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Text, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// VegaTaskAction represents ROBINVegaTaskAction.
type VegaTaskAction struct {
	ClientActionID   string
	TaskID           string
	RunID            string
	ExpectedRevision int64
	Edit             *VegaEditTask
	Control          int32
	RunControl       int32
	RespondToInput   *VegaInputAnswer
	SteerRun         *VegaSteerRun
}

func (m *VegaTaskAction) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ClientActionID)
	e.AppendString(2, m.TaskID)
	e.AppendString(3, m.RunID)
	e.AppendInt64(4, m.ExpectedRevision)
	if m.Edit != nil {
		if err := e.AppendMessage(5, m.Edit); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(6, m.Control)
	e.AppendInt32(7, m.RunControl)
	if m.RespondToInput != nil {
		if err := e.AppendMessage(8, m.RespondToInput); err != nil {
			return nil, err
		}
	}
	if m.SteerRun != nil {
		if err := e.AppendMessage(9, m.SteerRun); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *VegaTaskAction) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ClientActionID, err = d.ReadString()
		case 2:
			m.TaskID, err = d.ReadString()
		case 3:
			m.RunID, err = d.ReadString()
		case 4:
			m.ExpectedRevision, err = d.ReadInt64()
		case 5:
			m.Edit = &VegaEditTask{}
			err = d.ReadMessage(m.Edit)
		case 6:
			m.Control, err = d.ReadInt32()
		case 7:
			m.RunControl, err = d.ReadInt32()
		case 8:
			m.RespondToInput = &VegaInputAnswer{}
			err = d.ReadMessage(m.RespondToInput)
		case 9:
			m.SteerRun = &VegaSteerRun{}
			err = d.ReadMessage(m.SteerRun)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type VegaTaskUpdate struct {
	Task *VegaTask
	Run  *VegaTaskRun
}

func (m *VegaTaskUpdate) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.Task != nil {
		if err := e.AppendMessage(1, m.Task); err != nil {
			return nil, err
		}
	}
	if m.Run != nil {
		if err := e.AppendMessage(2, m.Run); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *VegaTaskUpdate) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Task = &VegaTask{}
			err = d.ReadMessage(m.Task)
		case 2:
			m.Run = &VegaTaskRun{}
			err = d.ReadMessage(m.Run)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ApplyVegaTaskActionRequest struct {
	Action          *VegaTaskAction
	RequestMetadata *RequestMetadata
}

func (m *ApplyVegaTaskActionRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.Action != nil {
		if err := e.AppendMessage(1, m.Action); err != nil {
			return nil, err
		}
	}
	if m.RequestMetadata != nil {
		if err := e.AppendMessage(100, m.RequestMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ApplyVegaTaskActionRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Action = &VegaTaskAction{}
			err = d.ReadMessage(m.Action)
		case 100:
			m.RequestMetadata = &RequestMetadata{}
			err = d.ReadMessage(m.RequestMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ApplyVegaTaskActionResponse struct {
	ClientActionID   string
	Code             int32
	Message          string
	Current          *VegaTaskUpdate
	ResponseMetadata *ResponseMetadata
}

func (m *ApplyVegaTaskActionResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ClientActionID)
	e.AppendInt32(2, m.Code)
	e.AppendString(3, m.Message)
	if m.Current != nil {
		if err := e.AppendMessage(4, m.Current); err != nil {
			return nil, err
		}
	}
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(100, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ApplyVegaTaskActionResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ClientActionID, err = d.ReadString()
		case 2:
			m.Code, err = d.ReadInt32()
		case 3:
			m.Message, err = d.ReadString()
		case 4:
			m.Current = &VegaTaskUpdate{}
			err = d.ReadMessage(m.Current)
		case 100:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// --- PauseTask / ResumeTask / StopInProgressWork ---

type PauseTaskRequest struct {
	TaskID   string
	Metadata *RequestMetadata
}

func (m *PauseTaskRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.TaskID)
	if m.Metadata != nil {
		if err := e.AppendMessage(2, m.Metadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *PauseTaskRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.TaskID, err = d.ReadString()
		case 2:
			m.Metadata = &RequestMetadata{}
			err = d.ReadMessage(m.Metadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type PauseTaskResponse struct {
	ResponseMetadata *ResponseMetadata
}

func (m *PauseTaskResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(1, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *PauseTaskResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ResumeTaskRequest struct {
	TaskID   string
	Metadata *RequestMetadata
}

func (m *ResumeTaskRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.TaskID)
	if m.Metadata != nil {
		if err := e.AppendMessage(2, m.Metadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ResumeTaskRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.TaskID, err = d.ReadString()
		case 2:
			m.Metadata = &RequestMetadata{}
			err = d.ReadMessage(m.Metadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ResumeTaskResponse struct {
	TaskContent      []byte
	ValidationFinding []byte
	ResponseMetadata *ResponseMetadata
	Unknown          []byte
}

func (m *ResumeTaskResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendBytes(1, m.TaskContent)
	e.AppendBytes(2, m.ValidationFinding)
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(3, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ResumeTaskResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.TaskContent, err = d.ReadBytes()
		case 2:
			m.ValidationFinding, err = d.ReadBytes()
		case 3:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type LastTurnStateInProgress struct {
	Type    int32
	Unknown []byte
}

func (m *LastTurnStateInProgress) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(1, m.Type)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *LastTurnStateInProgress) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Type, err = d.ReadInt32()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type StopInProgressWorkRequest struct {
	InProgress *LastTurnStateInProgress
	Metadata   *RequestMetadata
}

func (m *StopInProgressWorkRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.InProgress != nil {
		if err := e.AppendMessage(1, m.InProgress); err != nil {
			return nil, err
		}
	}
	if m.Metadata != nil {
		if err := e.AppendMessage(2, m.Metadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *StopInProgressWorkRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.InProgress = &LastTurnStateInProgress{}
			err = d.ReadMessage(m.InProgress)
		case 2:
			m.Metadata = &RequestMetadata{}
			err = d.ReadMessage(m.Metadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type StopInProgressWorkResponse struct {
	ResponseMetadata *ResponseMetadata
}

func (m *StopInProgressWorkResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(1, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *StopInProgressWorkResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// --- Remy Schedules & Goals ---

type RemyDailySchedule struct {
	TimeOfDay   *TimeOfDay
	DailyWindow int32
}

func (m *RemyDailySchedule) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.TimeOfDay != nil {
		if err := e.AppendMessage(1, m.TimeOfDay); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(2, m.DailyWindow)
	return e.Bytes(), nil
}

func (m *RemyDailySchedule) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.TimeOfDay = &TimeOfDay{}
			err = d.ReadMessage(m.TimeOfDay)
		case 2:
			m.DailyWindow, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type RemyWeeklySchedule struct {
	DaysOfWeek  []int32
	TimeOfDay   *TimeOfDay
	DailyWindow int32
}

func (m *RemyWeeklySchedule) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendPackedInt32(1, m.DaysOfWeek)
	if m.TimeOfDay != nil {
		if err := e.AppendMessage(2, m.TimeOfDay); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(3, m.DailyWindow)
	return e.Bytes(), nil
}

func (m *RemyWeeklySchedule) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			vals, err := d.ReadPackedInt32(wt)
			if err != nil {
				return err
			}
			m.DaysOfWeek = append(m.DaysOfWeek, vals...)
		case 2:
			m.TimeOfDay = &TimeOfDay{}
			err = d.ReadMessage(m.TimeOfDay)
		case 3:
			m.DailyWindow, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type RemyHourlySchedule struct {
	MinuteOfHour int32
}

func (m *RemyHourlySchedule) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	e.AppendInt32(1, m.MinuteOfHour)
	return e.Bytes(), nil
}

func (m *RemyHourlySchedule) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		if fn == 1 {
			m.MinuteOfHour, err = d.ReadInt32()
		} else {
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type RemyMonthlySchedule struct {
	DaysOfMonth []int32
	TimeOfDay   *TimeOfDay
	DailyWindow int32
}

func (m *RemyMonthlySchedule) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	e.AppendPackedInt32(1, m.DaysOfMonth)
	if m.TimeOfDay != nil {
		if err := e.AppendMessage(2, m.TimeOfDay); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(3, m.DailyWindow)
	return e.Bytes(), nil
}

func (m *RemyMonthlySchedule) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			vals, err := d.ReadPackedInt32(wt)
			if err != nil {
				return err
			}
			m.DaysOfMonth = append(m.DaysOfMonth, vals...)
		case 2:
			m.TimeOfDay = &TimeOfDay{}
			err = d.ReadMessage(m.TimeOfDay)
		case 3:
			m.DailyWindow, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type RemyYearlySchedule struct {
	Date        *Date
	TimeOfDay   *TimeOfDay
	DailyWindow int32
}

func (m *RemyYearlySchedule) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	if m.Date != nil {
		if err := e.AppendMessage(1, m.Date); err != nil {
			return nil, err
		}
	}
	if m.TimeOfDay != nil {
		if err := e.AppendMessage(2, m.TimeOfDay); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(3, m.DailyWindow)
	return e.Bytes(), nil
}

func (m *RemyYearlySchedule) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Date = &Date{}
			err = d.ReadMessage(m.Date)
		case 2:
			m.TimeOfDay = &TimeOfDay{}
			err = d.ReadMessage(m.TimeOfDay)
		case 3:
			m.DailyWindow, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type RemyOneOffSchedule struct {
	RunAt       *Timestamp
	DailyWindow int32
}

func (m *RemyOneOffSchedule) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	if m.RunAt != nil {
		if err := e.AppendMessage(1, m.RunAt); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(2, m.DailyWindow)
	return e.Bytes(), nil
}

func (m *RemyOneOffSchedule) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.RunAt = &Timestamp{}
			err = d.ReadMessage(m.RunAt)
		case 2:
			m.DailyWindow, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type RemyEventTrigger struct {
	NaturalLanguageTriggerCondition string
}

func (m *RemyEventTrigger) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	e.AppendString(1, m.NaturalLanguageTriggerCondition)
	return e.Bytes(), nil
}

func (m *RemyEventTrigger) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		if fn == 1 {
			m.NaturalLanguageTriggerCondition, err = d.ReadString()
		} else {
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type RemyDeviceTrigger struct {
	TargetDevice  *RemoteDeviceTarget
	EventCriteria []byte
}

func (m *RemyDeviceTrigger) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	if m.TargetDevice != nil {
		if err := e.AppendMessage(1, m.TargetDevice); err != nil {
			return nil, err
		}
	}
	e.AppendBytes(2, m.EventCriteria)
	return e.Bytes(), nil
}

func (m *RemyDeviceTrigger) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.TargetDevice = &RemoteDeviceTarget{}
			err = d.ReadMessage(m.TargetDevice)
		case 2:
			m.EventCriteria, err = d.ReadBytes()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ClientRemySchedule represents ROBINClientRemySchedule.
type ClientRemySchedule struct {
	ID                              string
	Title                           string
	IsEnabled                       bool
	DailySchedule                   *RemyDailySchedule
	WeeklySchedule                  *RemyWeeklySchedule
	EventTrigger                    *RemyEventTrigger
	Timezone                        string
	OnTriggerPrompt                 string
	Notes                           string
	Status                          int32
	ConversationID                  string
	StartTime                       *Timestamp
	EndTime                         *Timestamp
	HourlySchedule                  *RemyHourlySchedule
	MonthlySchedule                 *RemyMonthlySchedule
	YearlySchedule                  *RemyYearlySchedule
	OneOffSchedule                  *RemyOneOffSchedule
	LastRunAt                       *Timestamp
	NaturalLanguageTriggerCondition string
	TriggerDescription              string
	RemoteDeviceTarget              *RemoteDeviceTarget
	DeviceTrigger                   *RemyDeviceTrigger
	ScheduleMode                    int32
	PauseReason                     int32
	ProjectID                       string
	OpenMandateID                   string
	Unknown                         []byte
}

func (m *ClientRemySchedule) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ID)
	e.AppendString(2, m.Title)
	e.AppendBool(3, m.IsEnabled)
	if m.DailySchedule != nil {
		if err := e.AppendMessage(4, m.DailySchedule); err != nil {
			return nil, err
		}
	}
	if m.WeeklySchedule != nil {
		if err := e.AppendMessage(5, m.WeeklySchedule); err != nil {
			return nil, err
		}
	}
	if m.EventTrigger != nil {
		if err := e.AppendMessage(6, m.EventTrigger); err != nil {
			return nil, err
		}
	}
	e.AppendString(9, m.Timezone)
	e.AppendString(10, m.OnTriggerPrompt)
	e.AppendString(11, m.Notes)
	e.AppendInt32(12, m.Status)
	e.AppendString(13, m.ConversationID)
	if m.StartTime != nil {
		if err := e.AppendMessage(15, m.StartTime); err != nil {
			return nil, err
		}
	}
	if m.EndTime != nil {
		if err := e.AppendMessage(16, m.EndTime); err != nil {
			return nil, err
		}
	}
	if m.HourlySchedule != nil {
		if err := e.AppendMessage(19, m.HourlySchedule); err != nil {
			return nil, err
		}
	}
	if m.MonthlySchedule != nil {
		if err := e.AppendMessage(20, m.MonthlySchedule); err != nil {
			return nil, err
		}
	}
	if m.YearlySchedule != nil {
		if err := e.AppendMessage(21, m.YearlySchedule); err != nil {
			return nil, err
		}
	}
	if m.OneOffSchedule != nil {
		if err := e.AppendMessage(22, m.OneOffSchedule); err != nil {
			return nil, err
		}
	}
	if m.LastRunAt != nil {
		if err := e.AppendMessage(23, m.LastRunAt); err != nil {
			return nil, err
		}
	}
	e.AppendString(24, m.NaturalLanguageTriggerCondition)
	e.AppendString(25, m.TriggerDescription)
	if m.RemoteDeviceTarget != nil {
		if err := e.AppendMessage(26, m.RemoteDeviceTarget); err != nil {
			return nil, err
		}
	}
	if m.DeviceTrigger != nil {
		if err := e.AppendMessage(27, m.DeviceTrigger); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(28, m.ScheduleMode)
	e.AppendInt32(29, m.PauseReason)
	e.AppendString(30, m.ProjectID)
	e.AppendString(31, m.OpenMandateID)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ClientRemySchedule) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ID, err = d.ReadString()
		case 2:
			m.Title, err = d.ReadString()
		case 3:
			m.IsEnabled, err = d.ReadBool()
		case 4:
			m.DailySchedule = &RemyDailySchedule{}
			err = d.ReadMessage(m.DailySchedule)
		case 5:
			m.WeeklySchedule = &RemyWeeklySchedule{}
			err = d.ReadMessage(m.WeeklySchedule)
		case 6:
			m.EventTrigger = &RemyEventTrigger{}
			err = d.ReadMessage(m.EventTrigger)
		case 9:
			m.Timezone, err = d.ReadString()
		case 10:
			m.OnTriggerPrompt, err = d.ReadString()
		case 11:
			m.Notes, err = d.ReadString()
		case 12:
			m.Status, err = d.ReadInt32()
		case 13:
			m.ConversationID, err = d.ReadString()
		case 15:
			m.StartTime = &Timestamp{}
			err = d.ReadMessage(m.StartTime)
		case 16:
			m.EndTime = &Timestamp{}
			err = d.ReadMessage(m.EndTime)
		case 19:
			m.HourlySchedule = &RemyHourlySchedule{}
			err = d.ReadMessage(m.HourlySchedule)
		case 20:
			m.MonthlySchedule = &RemyMonthlySchedule{}
			err = d.ReadMessage(m.MonthlySchedule)
		case 21:
			m.YearlySchedule = &RemyYearlySchedule{}
			err = d.ReadMessage(m.YearlySchedule)
		case 22:
			m.OneOffSchedule = &RemyOneOffSchedule{}
			err = d.ReadMessage(m.OneOffSchedule)
		case 23:
			m.LastRunAt = &Timestamp{}
			err = d.ReadMessage(m.LastRunAt)
		case 24:
			m.NaturalLanguageTriggerCondition, err = d.ReadString()
		case 25:
			m.TriggerDescription, err = d.ReadString()
		case 26:
			m.RemoteDeviceTarget = &RemoteDeviceTarget{}
			err = d.ReadMessage(m.RemoteDeviceTarget)
		case 27:
			m.DeviceTrigger = &RemyDeviceTrigger{}
			err = d.ReadMessage(m.DeviceTrigger)
		case 28:
			m.ScheduleMode, err = d.ReadInt32()
		case 29:
			m.PauseReason, err = d.ReadInt32()
		case 30:
			m.ProjectID, err = d.ReadString()
		case 31:
			m.OpenMandateID, err = d.ReadString()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type CreateRemyScheduleRequest struct {
	Schedule *ClientRemySchedule
	Metadata *RequestMetadata
}

func (m *CreateRemyScheduleRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.Schedule != nil {
		if err := e.AppendMessage(1, m.Schedule); err != nil {
			return nil, err
		}
	}
	if m.Metadata != nil {
		if err := e.AppendMessage(2, m.Metadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *CreateRemyScheduleRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Schedule = &ClientRemySchedule{}
			err = d.ReadMessage(m.Schedule)
		case 2:
			m.Metadata = &RequestMetadata{}
			err = d.ReadMessage(m.Metadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type CreateRemyScheduleResponse struct {
	Schedule         *ClientRemySchedule
	ResponseMetadata *ResponseMetadata
}

func (m *CreateRemyScheduleResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.Schedule != nil {
		if err := e.AppendMessage(1, m.Schedule); err != nil {
			return nil, err
		}
	}
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(2, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *CreateRemyScheduleResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Schedule = &ClientRemySchedule{}
			err = d.ReadMessage(m.Schedule)
		case 2:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ListRemySchedulesRequest struct {
	OnlyEnabled bool
	Metadata    *RequestMetadata
}

func (m *ListRemySchedulesRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendBool(1, m.OnlyEnabled)
	if m.Metadata != nil {
		if err := e.AppendMessage(2, m.Metadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ListRemySchedulesRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.OnlyEnabled, err = d.ReadBool()
		case 2:
			m.Metadata = &RequestMetadata{}
			err = d.ReadMessage(m.Metadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ListRemySchedulesResponse struct {
	Schedules         []*ClientRemySchedule
	ResponseMetadata  *ResponseMetadata
	IsLimitReached    bool
	TimeSelectionMode int32
}

func (m *ListRemySchedulesResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, sc := range m.Schedules {
		if sc != nil {
			if err := e.AppendMessage(1, sc); err != nil {
				return nil, err
			}
		}
	}
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(2, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendBool(3, m.IsLimitReached)
	e.AppendInt32(4, m.TimeSelectionMode)
	return e.Bytes(), nil
}

func (m *ListRemySchedulesResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			sc := &ClientRemySchedule{}
			if err := d.ReadMessage(sc); err != nil {
				return err
			}
			m.Schedules = append(m.Schedules, sc)
		case 2:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		case 3:
			m.IsLimitReached, err = d.ReadBool()
		case 4:
			m.TimeSelectionMode, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type DeviceTriggerPayload struct {
	DeviceEventDescription string
	DeviceEventTime        *Timestamp
	Attachments            []*UserQueryAttachment
	EventID                string
}

func (m *DeviceTriggerPayload) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.DeviceEventDescription)
	if m.DeviceEventTime != nil {
		if err := e.AppendMessage(2, m.DeviceEventTime); err != nil {
			return nil, err
		}
	}
	for _, att := range m.Attachments {
		if att != nil {
			if err := e.AppendMessage(3, att); err != nil {
				return nil, err
			}
		}
	}
	e.AppendString(4, m.EventID)
	return e.Bytes(), nil
}

func (m *DeviceTriggerPayload) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.DeviceEventDescription, err = d.ReadString()
		case 2:
			m.DeviceEventTime = &Timestamp{}
			err = d.ReadMessage(m.DeviceEventTime)
		case 3:
			att := &UserQueryAttachment{}
			if err := d.ReadMessage(att); err != nil {
				return err
			}
			m.Attachments = append(m.Attachments, att)
		case 4:
			m.EventID, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ExecuteRemyScheduleRequest struct {
	ScheduleID           string
	DeviceTriggerPayload *DeviceTriggerPayload
	Metadata             *RequestMetadata
}

func (m *ExecuteRemyScheduleRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ScheduleID)
	if m.DeviceTriggerPayload != nil {
		if err := e.AppendMessage(2, m.DeviceTriggerPayload); err != nil {
			return nil, err
		}
	}
	if m.Metadata != nil {
		if err := e.AppendMessage(3, m.Metadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ExecuteRemyScheduleRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ScheduleID, err = d.ReadString()
		case 2:
			m.DeviceTriggerPayload = &DeviceTriggerPayload{}
			err = d.ReadMessage(m.DeviceTriggerPayload)
		case 3:
			m.Metadata = &RequestMetadata{}
			err = d.ReadMessage(m.Metadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ExecuteRemyScheduleResponse struct {
	ResponseMetadata *ResponseMetadata
}

func (m *ExecuteRemyScheduleResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(1, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ExecuteRemyScheduleResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ClientChannelIdentifier struct {
	Channel               int32
	ChannelConversationID string
}

func (m *ClientChannelIdentifier) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	e.AppendInt32(1, m.Channel)
	e.AppendString(2, m.ChannelConversationID)
	return e.Bytes(), nil
}

func (m *ClientChannelIdentifier) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Channel, err = d.ReadInt32()
		case 2:
			m.ChannelConversationID, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ClientRemyGoal struct {
	ConversationID     string
	Status             int32
	Title              string
	Summary            string
	PlanText           string
	CreatedAt          *Timestamp
	UpdatedAt          *Timestamp
	ChannelIdentifiers []*ClientChannelIdentifier
	ProgressUpdate     string
	LastSeenAt         *Timestamp
	Pinned             bool
	LastUserInputTime  *Timestamp
	ScheduleIDs        []string
}

func (m *ClientRemyGoal) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ConversationID)
	e.AppendInt32(2, m.Status)
	e.AppendString(3, m.Title)
	e.AppendString(4, m.Summary)
	e.AppendString(5, m.PlanText)
	if m.CreatedAt != nil {
		if err := e.AppendMessage(6, m.CreatedAt); err != nil {
			return nil, err
		}
	}
	if m.UpdatedAt != nil {
		if err := e.AppendMessage(7, m.UpdatedAt); err != nil {
			return nil, err
		}
	}
	for _, ch := range m.ChannelIdentifiers {
		if ch != nil {
			if err := e.AppendMessage(8, ch); err != nil {
				return nil, err
			}
		}
	}
	e.AppendString(9, m.ProgressUpdate)
	if m.LastSeenAt != nil {
		if err := e.AppendMessage(10, m.LastSeenAt); err != nil {
			return nil, err
		}
	}
	e.AppendBool(11, m.Pinned)
	if m.LastUserInputTime != nil {
		if err := e.AppendMessage(12, m.LastUserInputTime); err != nil {
			return nil, err
		}
	}
	for _, sid := range m.ScheduleIDs {
		e.AppendStringAlways(13, sid)
	}
	return e.Bytes(), nil
}

func (m *ClientRemyGoal) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ConversationID, err = d.ReadString()
		case 2:
			m.Status, err = d.ReadInt32()
		case 3:
			m.Title, err = d.ReadString()
		case 4:
			m.Summary, err = d.ReadString()
		case 5:
			m.PlanText, err = d.ReadString()
		case 6:
			m.CreatedAt = &Timestamp{}
			err = d.ReadMessage(m.CreatedAt)
		case 7:
			m.UpdatedAt = &Timestamp{}
			err = d.ReadMessage(m.UpdatedAt)
		case 8:
			ch := &ClientChannelIdentifier{}
			if err := d.ReadMessage(ch); err != nil {
				return err
			}
			m.ChannelIdentifiers = append(m.ChannelIdentifiers, ch)
		case 9:
			m.ProgressUpdate, err = d.ReadString()
		case 10:
			m.LastSeenAt = &Timestamp{}
			err = d.ReadMessage(m.LastSeenAt)
		case 11:
			m.Pinned, err = d.ReadBool()
		case 12:
			m.LastUserInputTime = &Timestamp{}
			err = d.ReadMessage(m.LastUserInputTime)
		case 13:
			s, err := d.ReadString()
			if err != nil {
				return err
			}
			m.ScheduleIDs = append(m.ScheduleIDs, s)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ListRemyGoalsRequest struct {
	RequestMetadata      *RequestMetadata
	PageSize             int32
	PageToken            string
	StatusFilter         int32
	ScheduledOnly        bool
	ParentConversationID string
}

func (m *ListRemyGoalsRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.RequestMetadata != nil {
		if err := e.AppendMessage(1, m.RequestMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(2, m.PageSize)
	e.AppendString(3, m.PageToken)
	e.AppendInt32(4, m.StatusFilter)
	e.AppendBool(5, m.ScheduledOnly)
	e.AppendString(6, m.ParentConversationID)
	return e.Bytes(), nil
}

func (m *ListRemyGoalsRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.RequestMetadata = &RequestMetadata{}
			err = d.ReadMessage(m.RequestMetadata)
		case 2:
			m.PageSize, err = d.ReadInt32()
		case 3:
			m.PageToken, err = d.ReadString()
		case 4:
			m.StatusFilter, err = d.ReadInt32()
		case 5:
			m.ScheduledOnly, err = d.ReadBool()
		case 6:
			m.ParentConversationID, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ListRemyGoalsResponse struct {
	Goals            []*ClientRemyGoal
	ResponseMetadata *ResponseMetadata
	NextPageToken    string
}

func (m *ListRemyGoalsResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, g := range m.Goals {
		if g != nil {
			if err := e.AppendMessage(1, g); err != nil {
				return nil, err
			}
		}
	}
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(2, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendString(3, m.NextPageToken)
	return e.Bytes(), nil
}

func (m *ListRemyGoalsResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			g := &ClientRemyGoal{}
			if err := d.ReadMessage(g); err != nil {
				return err
			}
			m.Goals = append(m.Goals, g)
		case 2:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		case 3:
			m.NextPageToken, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// --- Skills, Custom MCP Servers & Presence ---

type ClientSkillFile struct {
	Path     string
	Content  string
	MimeType string
}

func (m *ClientSkillFile) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	e.AppendString(1, m.Path)
	e.AppendString(2, m.Content)
	e.AppendString(3, m.MimeType)
	return e.Bytes(), nil
}

func (m *ClientSkillFile) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Path, err = d.ReadString()
		case 2:
			m.Content, err = d.ReadString()
		case 3:
			m.MimeType, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ClientSkillStructure struct {
	Files []*ClientSkillFile
}

func (m *ClientSkillStructure) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	for _, f := range m.Files {
		if f != nil {
			if err := e.AppendMessage(1, f); err != nil {
				return nil, err
			}
		}
	}
	return e.Bytes(), nil
}

func (m *ClientSkillStructure) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			f := &ClientSkillFile{}
			if err := d.ReadMessage(f); err != nil {
				return err
			}
			m.Files = append(m.Files, f)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ClientSkill struct {
	SkillID         string
	DisplayName     string
	Description     string
	Instructions    string
	Enabled         bool
	BlobID          string
	SkillStructure  *ClientSkillStructure
	SkillFileMd     string
	FileDownloadURL string
	UpdateTime      *Timestamp
	IsDraft         bool
	IsShared        bool
	VersionID       string
	AccessStatus    int32
	Origin          int32
	Unknown         []byte
}

func (m *ClientSkill) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.SkillID)
	e.AppendString(2, m.DisplayName)
	e.AppendString(3, m.Description)
	e.AppendString(4, m.Instructions)
	e.AppendBool(5, m.Enabled)
	e.AppendString(6, m.BlobID)
	if m.SkillStructure != nil {
		if err := e.AppendMessage(7, m.SkillStructure); err != nil {
			return nil, err
		}
	}
	e.AppendString(8, m.SkillFileMd)
	e.AppendString(9, m.FileDownloadURL)
	if m.UpdateTime != nil {
		if err := e.AppendMessage(10, m.UpdateTime); err != nil {
			return nil, err
		}
	}
	e.AppendBool(11, m.IsDraft)
	e.AppendBool(13, m.IsShared)
	e.AppendString(14, m.VersionID)
	e.AppendInt32(15, m.AccessStatus)
	e.AppendInt32(16, m.Origin)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ClientSkill) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.SkillID, err = d.ReadString()
		case 2:
			m.DisplayName, err = d.ReadString()
		case 3:
			m.Description, err = d.ReadString()
		case 4:
			m.Instructions, err = d.ReadString()
		case 5:
			m.Enabled, err = d.ReadBool()
		case 6:
			m.BlobID, err = d.ReadString()
		case 7:
			m.SkillStructure = &ClientSkillStructure{}
			err = d.ReadMessage(m.SkillStructure)
		case 8:
			m.SkillFileMd, err = d.ReadString()
		case 9:
			m.FileDownloadURL, err = d.ReadString()
		case 10:
			m.UpdateTime = &Timestamp{}
			err = d.ReadMessage(m.UpdateTime)
		case 11:
			m.IsDraft, err = d.ReadBool()
		case 13:
			m.IsShared, err = d.ReadBool()
		case 14:
			m.VersionID, err = d.ReadString()
		case 15:
			m.AccessStatus, err = d.ReadInt32()
		case 16:
			m.Origin, err = d.ReadInt32()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ListSkillsRequest struct {
	RequestMetadata *RequestMetadata
	IncludeContent  bool
	PageSize        int32
	PageToken       string
}

func (m *ListSkillsRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.RequestMetadata != nil {
		if err := e.AppendMessage(1, m.RequestMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendBool(2, m.IncludeContent)
	e.AppendInt32(3, m.PageSize)
	e.AppendString(4, m.PageToken)
	return e.Bytes(), nil
}

func (m *ListSkillsRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.RequestMetadata = &RequestMetadata{}
			err = d.ReadMessage(m.RequestMetadata)
		case 2:
			m.IncludeContent, err = d.ReadBool()
		case 3:
			m.PageSize, err = d.ReadInt32()
		case 4:
			m.PageToken, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ListSkillsResponse struct {
	Skills           []*ClientSkill
	ResponseMetadata *ResponseMetadata
	NextPageToken    string
}

func (m *ListSkillsResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, s := range m.Skills {
		if s != nil {
			if err := e.AppendMessage(1, s); err != nil {
				return nil, err
			}
		}
	}
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(2, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendString(3, m.NextPageToken)
	return e.Bytes(), nil
}

func (m *ListSkillsResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			s := &ClientSkill{}
			if err := d.ReadMessage(s); err != nil {
				return err
			}
			m.Skills = append(m.Skills, s)
		case 2:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		case 3:
			m.NextPageToken, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ClientCustomMcpOperation struct {
	Name        string
	Description string
}

func (m *ClientCustomMcpOperation) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	e.AppendString(1, m.Name)
	e.AppendString(2, m.Description)
	return e.Bytes(), nil
}

func (m *ClientCustomMcpOperation) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Name, err = d.ReadString()
		case 2:
			m.Description, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ClientCustomMcpServerState struct {
	State  int32
	Reason int32
}

func (m *ClientCustomMcpServerState) MarshalPB() ([]byte, error) {
	e := NewEncoder()
	e.AppendInt32(1, m.State)
	e.AppendInt32(2, m.Reason)
	return e.Bytes(), nil
}

func (m *ClientCustomMcpServerState) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.State, err = d.ReadInt32()
		case 2:
			m.Reason, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ClientCustomMcpServer struct {
	ServerID             string
	URL                  string
	DisplayName          string
	ServerDescription    string
	LogoURL              string
	Operations           []*ClientCustomMcpOperation
	State                *ClientCustomMcpServerState
	UpdateTime           *Timestamp
	ConnectedEmail       string
	ConnectedAvatarURL   string
	GalServiceID         string
	GalCapabilityIDs     []string
	CanonicalResourceURI string
	Unknown              []byte
}

func (m *ClientCustomMcpServer) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ServerID)
	e.AppendString(2, m.URL)
	e.AppendString(3, m.DisplayName)
	e.AppendString(4, m.ServerDescription)
	e.AppendString(5, m.LogoURL)
	for _, op := range m.Operations {
		if op != nil {
			if err := e.AppendMessage(6, op); err != nil {
				return nil, err
			}
		}
	}
	if m.State != nil {
		if err := e.AppendMessage(7, m.State); err != nil {
			return nil, err
		}
	}
	if m.UpdateTime != nil {
		if err := e.AppendMessage(8, m.UpdateTime); err != nil {
			return nil, err
		}
	}
	e.AppendString(9, m.ConnectedEmail)
	e.AppendString(10, m.ConnectedAvatarURL)
	e.AppendString(11, m.GalServiceID)
	for _, cid := range m.GalCapabilityIDs {
		e.AppendStringAlways(12, cid)
	}
	e.AppendString(13, m.CanonicalResourceURI)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ClientCustomMcpServer) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ServerID, err = d.ReadString()
		case 2:
			m.URL, err = d.ReadString()
		case 3:
			m.DisplayName, err = d.ReadString()
		case 4:
			m.ServerDescription, err = d.ReadString()
		case 5:
			m.LogoURL, err = d.ReadString()
		case 6:
			op := &ClientCustomMcpOperation{}
			if err := d.ReadMessage(op); err != nil {
				return err
			}
			m.Operations = append(m.Operations, op)
		case 7:
			m.State = &ClientCustomMcpServerState{}
			err = d.ReadMessage(m.State)
		case 8:
			m.UpdateTime = &Timestamp{}
			err = d.ReadMessage(m.UpdateTime)
		case 9:
			m.ConnectedEmail, err = d.ReadString()
		case 10:
			m.ConnectedAvatarURL, err = d.ReadString()
		case 11:
			m.GalServiceID, err = d.ReadString()
		case 12:
			s, err := d.ReadString()
			if err != nil {
				return err
			}
			m.GalCapabilityIDs = append(m.GalCapabilityIDs, s)
		case 13:
			m.CanonicalResourceURI, err = d.ReadString()
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ListCustomMcpServersRequest struct {
	RequestMetadata  *RequestMetadata
	PageSize         int32
	PageToken        string
	IncludeMcpSchema bool
}

func (m *ListCustomMcpServersRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.RequestMetadata != nil {
		if err := e.AppendMessage(1, m.RequestMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(2, m.PageSize)
	e.AppendString(3, m.PageToken)
	e.AppendBool(4, m.IncludeMcpSchema)
	return e.Bytes(), nil
}

func (m *ListCustomMcpServersRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.RequestMetadata = &RequestMetadata{}
			err = d.ReadMessage(m.RequestMetadata)
		case 2:
			m.PageSize, err = d.ReadInt32()
		case 3:
			m.PageToken, err = d.ReadString()
		case 4:
			m.IncludeMcpSchema, err = d.ReadBool()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ListCustomMcpServersResponse struct {
	Servers          []*ClientCustomMcpServer
	NextPageToken    string
	ResponseMetadata *ResponseMetadata
}

func (m *ListCustomMcpServersResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, s := range m.Servers {
		if s != nil {
			if err := e.AppendMessage(1, s); err != nil {
				return nil, err
			}
		}
	}
	e.AppendString(2, m.NextPageToken)
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(3, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ListCustomMcpServersResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			s := &ClientCustomMcpServer{}
			if err := d.ReadMessage(s); err != nil {
				return err
			}
			m.Servers = append(m.Servers, s)
		case 2:
			m.NextPageToken, err = d.ReadString()
		case 3:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type CreateCustomMcpServerRequest struct {
	RequestMetadata *RequestMetadata
	CustomMcpServer *ClientCustomMcpServer
}

func (m *CreateCustomMcpServerRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.RequestMetadata != nil {
		if err := e.AppendMessage(1, m.RequestMetadata); err != nil {
			return nil, err
		}
	}
	if m.CustomMcpServer != nil {
		if err := e.AppendMessage(2, m.CustomMcpServer); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *CreateCustomMcpServerRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.RequestMetadata = &RequestMetadata{}
			err = d.ReadMessage(m.RequestMetadata)
		case 2:
			m.CustomMcpServer = &ClientCustomMcpServer{}
			err = d.ReadMessage(m.CustomMcpServer)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type CreateCustomMcpServerResponse struct {
	CustomMcpServer  *ClientCustomMcpServer
	ResponseMetadata *ResponseMetadata
}

func (m *CreateCustomMcpServerResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.CustomMcpServer != nil {
		if err := e.AppendMessage(1, m.CustomMcpServer); err != nil {
			return nil, err
		}
	}
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(2, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *CreateCustomMcpServerResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.CustomMcpServer = &ClientCustomMcpServer{}
			err = d.ReadMessage(m.CustomMcpServer)
		case 2:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ReportClientPresenceRequest struct {
	FocusedConversationID string
	IsVisible             bool
	RequestMetadata       *RequestMetadata
}

func (m *ReportClientPresenceRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.FocusedConversationID)
	e.AppendBool(2, m.IsVisible)
	if m.RequestMetadata != nil {
		if err := e.AppendMessage(3, m.RequestMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ReportClientPresenceRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.FocusedConversationID, err = d.ReadString()
		case 2:
			m.IsVisible, err = d.ReadBool()
		case 3:
			m.RequestMetadata = &RequestMetadata{}
			err = d.ReadMessage(m.RequestMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ReportClientPresenceResponse struct {
	ResponseMetadata *ResponseMetadata
}

func (m *ReportClientPresenceResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(1, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *ReportClientPresenceResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ResponseMetadata = &ResponseMetadata{}
			err = d.ReadMessage(m.ResponseMetadata)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func sortedInt32Keys(m map[int32][]byte) []int32 {
	keys := make([]int32, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}
