package proto

// --- Common Request / Response Metadata ---

// Locale represents ROBINLocale.
type Locale struct {
	LanguageCode string
}

func (m *Locale) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.LanguageCode)
	return e.Bytes(), nil
}

func (m *Locale) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.LanguageCode, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ClientTriggerType represents ROBINClientTriggerType.
type ClientTriggerType struct {
	Type         int32
	IsLockscreen bool
}

func (m *ClientTriggerType) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(1, m.Type)
	e.AppendBool(2, m.IsLockscreen)
	return e.Bytes(), nil
}

func (m *ClientTriggerType) UnmarshalPB(b []byte) error {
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
			m.IsLockscreen, err = d.ReadBool()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ClientCapabilities represents ROBINClientCapabilities.
type ClientCapabilities struct {
	Capabilities []int32
	Unknown      []byte
}

func (m *ClientCapabilities) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendPackedInt32(2, m.Capabilities)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ClientCapabilities) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 2:
			vals, err := d.ReadPackedInt32(wt)
			if err != nil {
				return err
			}
			m.Capabilities = append(m.Capabilities, vals...)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
	}
	return nil
}

// LoggingMetadata represents ROBINRequestMetadata_LoggingMetadata.
type LoggingMetadata struct {
	ClientVersion       string
	IsDemoModeUser      bool
	ClientBuildVariant  string
	AppSessionID        string
	AppSessionCounter   int32
	ExternalExperiments []int32
	DeviceID            string
	Unknown             []byte
}

func (m *LoggingMetadata) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ClientVersion)
	e.AppendBool(5, m.IsDemoModeUser)
	e.AppendString(9, m.ClientBuildVariant)
	e.AppendString(10, m.AppSessionID)
	e.AppendInt32(11, m.AppSessionCounter)
	e.AppendPackedInt32(13, m.ExternalExperiments)
	e.AppendString(17, m.DeviceID)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *LoggingMetadata) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ClientVersion, err = d.ReadString()
		case 5:
			m.IsDemoModeUser, err = d.ReadBool()
		case 9:
			m.ClientBuildVariant, err = d.ReadString()
		case 10:
			m.AppSessionID, err = d.ReadString()
		case 11:
			m.AppSessionCounter, err = d.ReadInt32()
		case 13:
			vals, err := d.ReadPackedInt32(wt)
			if err != nil {
				return err
			}
			m.ExternalExperiments = append(m.ExternalExperiments, vals...)
		case 17:
			m.DeviceID, err = d.ReadString()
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

// RequestMetadata represents ROBINRequestMetadata.
type RequestMetadata struct {
	TriggerType             *ClientTriggerType
	InterfaceLocale         *Locale
	LoggingMetadata         *LoggingMetadata
	ClientType              int32
	UISource                int32
	ClientCapabilities      *ClientCapabilities
	LanguageCode            string
	BardModeID              string
	ClientProvidedUserGroup int32
	TimeZone                *TimeZone
	UserTier                int32
	UserPromo               int32
	ClientInstanceID        string
	AdditionalLanguageCodes []string
	Unknown                 []byte
}

func (m *RequestMetadata) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.TriggerType != nil {
		if err := e.AppendMessage(1, m.TriggerType); err != nil {
			return nil, err
		}
	}
	if m.InterfaceLocale != nil {
		if err := e.AppendMessage(2, m.InterfaceLocale); err != nil {
			return nil, err
		}
	}
	if m.LoggingMetadata != nil {
		if err := e.AppendMessage(3, m.LoggingMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(4, m.ClientType)
	e.AppendInt32(5, m.UISource)
	if m.ClientCapabilities != nil {
		if err := e.AppendMessage(6, m.ClientCapabilities); err != nil {
			return nil, err
		}
	}
	e.AppendString(7, m.LanguageCode)
	e.AppendString(16, m.BardModeID)
	e.AppendInt32(18, m.ClientProvidedUserGroup)
	if m.TimeZone != nil {
		if err := e.AppendMessage(19, m.TimeZone); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(20, m.UserTier)
	e.AppendInt32(21, m.UserPromo)
	e.AppendString(23, m.ClientInstanceID)
	for _, code := range m.AdditionalLanguageCodes {
		e.AppendStringAlways(28, code)
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *RequestMetadata) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.TriggerType = &ClientTriggerType{}
			err = d.ReadMessage(m.TriggerType)
		case 2:
			m.InterfaceLocale = &Locale{}
			err = d.ReadMessage(m.InterfaceLocale)
		case 3:
			m.LoggingMetadata = &LoggingMetadata{}
			err = d.ReadMessage(m.LoggingMetadata)
		case 4:
			m.ClientType, err = d.ReadInt32()
		case 5:
			m.UISource, err = d.ReadInt32()
		case 6:
			m.ClientCapabilities = &ClientCapabilities{}
			err = d.ReadMessage(m.ClientCapabilities)
		case 7:
			m.LanguageCode, err = d.ReadString()
		case 16:
			m.BardModeID, err = d.ReadString()
		case 18:
			m.ClientProvidedUserGroup, err = d.ReadInt32()
		case 19:
			m.TimeZone = &TimeZone{}
			err = d.ReadMessage(m.TimeZone)
		case 20:
			m.UserTier, err = d.ReadInt32()
		case 21:
			m.UserPromo, err = d.ReadInt32()
		case 23:
			m.ClientInstanceID, err = d.ReadString()
		case 28:
			s, err := d.ReadString()
			if err != nil {
				return err
			}
			m.AdditionalLanguageCodes = append(m.AdditionalLanguageCodes, s)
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

// ResponseMetadata represents ROBINResponseMetadata.
type ResponseMetadata struct {
	ServerExperimentIDs []int32
	Unknown             []byte
}

func (m *ResponseMetadata) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendPackedInt32(1, m.ServerExperimentIDs)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ResponseMetadata) UnmarshalPB(b []byte) error {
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
			m.ServerExperimentIDs = append(m.ServerExperimentIDs, vals...)
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			m.Unknown = append(m.Unknown, raw...)
		}
	}
	return nil
}

// --- Desktop Device & Context Types ---

// ConnectedFolder represents ASTPConnectedFolder.
type ConnectedFolder struct {
	Name string
}

func (m *ConnectedFolder) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Name)
	return e.Bytes(), nil
}

func (m *ConnectedFolder) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Name, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// BootstrapFile represents ASTPBootstrapFile / DeviceContext.BootstrapFile.
type BootstrapFile struct {
	Filename         string
	LastModifiedTime *Timestamp
	Content          string
}

func (m *BootstrapFile) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Filename)
	if m.LastModifiedTime != nil {
		if err := e.AppendMessage(2, m.LastModifiedTime); err != nil {
			return nil, err
		}
	}
	e.AppendString(3, m.Content)
	return e.Bytes(), nil
}

func (m *BootstrapFile) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Filename, err = d.ReadString()
		case 2:
			m.LastModifiedTime = &Timestamp{}
			err = d.ReadMessage(m.LastModifiedTime)
		case 3:
			m.Content, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Consent represents ASTPConsent / DesktopDeviceContext.Consent.
type Consent struct {
	FindFoldersConsented bool
	NetworkAccessPolicy  int32
}

func (m *Consent) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendBool(1, m.FindFoldersConsented)
	e.AppendInt32(2, m.NetworkAccessPolicy)
	return e.Bytes(), nil
}

func (m *Consent) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.FindFoldersConsented, err = d.ReadBool()
		case 2:
			m.NetworkAccessPolicy, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// BundledMcpTool represents ASTPBundledMcpTool.
type BundledMcpTool struct {
	Name       string
	SchemaHash int32
}

func (m *BundledMcpTool) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Name)
	e.AppendInt32(2, m.SchemaHash)
	return e.Bytes(), nil
}

func (m *BundledMcpTool) UnmarshalPB(b []byte) error {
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
			m.SchemaHash, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// BundledMcpServer represents ASTPBundledMcpServer / DeviceContext.BundledMcpServer.
type BundledMcpServer struct {
	ServerID        string
	ManifestVersion int64
	Tools           []*BundledMcpTool
}

func (m *BundledMcpServer) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ServerID)
	e.AppendInt64(2, m.ManifestVersion)
	for _, t := range m.Tools {
		if t != nil {
			if err := e.AppendMessage(3, t); err != nil {
				return nil, err
			}
		}
	}
	return e.Bytes(), nil
}

func (m *BundledMcpServer) UnmarshalPB(b []byte) error {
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
			m.ManifestVersion, err = d.ReadInt64()
		case 3:
			t := &BundledMcpTool{}
			if err := d.ReadMessage(t); err != nil {
				return err
			}
			m.Tools = append(m.Tools, t)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// SkillDeclaration represents ASTPSkillDeclaration.
type SkillDeclaration struct {
	SkillNamespace string
	Name           string
	Description    string
	Content        string
}

func (m *SkillDeclaration) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.SkillNamespace)
	e.AppendString(2, m.Name)
	e.AppendString(3, m.Description)
	e.AppendString(4, m.Content)
	return e.Bytes(), nil
}

func (m *SkillDeclaration) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.SkillNamespace, err = d.ReadString()
		case 2:
			m.Name, err = d.ReadString()
		case 3:
			m.Description, err = d.ReadString()
		case 4:
			m.Content, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ToolDeclaration represents a function/tool declaration advertised in DesktopDeviceInfo and ClientTools.
type ToolDeclaration struct {
	Name               string
	Description        string
	Parameters         *Struct
	ParametersJSON     string
	ResponseSchemaJSON string
	Unknown            []byte
}

func (m *ToolDeclaration) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Name)
	e.AppendString(2, m.Description)
	if m.Parameters != nil {
		if err := e.AppendMessage(3, m.Parameters); err != nil {
			return nil, err
		}
	}
	e.AppendString(4, m.ParametersJSON)
	e.AppendString(5, m.ResponseSchemaJSON)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ToolDeclaration) UnmarshalPB(b []byte) error {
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
		case 3:
			m.Parameters = &Struct{}
			err = d.ReadMessage(m.Parameters)
		case 4:
			m.ParametersJSON, err = d.ReadString()
		case 5:
			m.ResponseSchemaJSON, err = d.ReadString()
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

// DesktopDeviceInfo represents ASTPDesktopDeviceInfo / notify.DesktopDeviceInfo.
type DesktopDeviceInfo struct {
	DeviceName                  string
	ToolDeclarations            []*ToolDeclaration
	ConnectedFolders            []*ConnectedFolder
	BootstrapFiles              []*BootstrapFile
	LastRegisteredTime          *Timestamp
	DeviceID                    string
	SupportedClientCapabilities []int32
	EnableRemoteCommand         bool
	Consent                     *Consent
	BundledMcpServers           []*BundledMcpServer
	SkillDeclarations           []*SkillDeclaration
	Unknown                     []byte
}

func (m *DesktopDeviceInfo) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.DeviceName)
	for _, td := range m.ToolDeclarations {
		if td != nil {
			if err := e.AppendMessage(2, td); err != nil {
				return nil, err
			}
		}
	}
	for _, cf := range m.ConnectedFolders {
		if cf != nil {
			if err := e.AppendMessage(3, cf); err != nil {
				return nil, err
			}
		}
	}
	for _, bf := range m.BootstrapFiles {
		if bf != nil {
			if err := e.AppendMessage(4, bf); err != nil {
				return nil, err
			}
		}
	}
	if m.LastRegisteredTime != nil {
		if err := e.AppendMessage(5, m.LastRegisteredTime); err != nil {
			return nil, err
		}
	}
	e.AppendString(6, m.DeviceID)
	e.AppendPackedInt32(7, m.SupportedClientCapabilities)
	e.AppendBool(8, m.EnableRemoteCommand)
	if m.Consent != nil {
		if err := e.AppendMessage(9, m.Consent); err != nil {
			return nil, err
		}
	}
	for _, s := range m.BundledMcpServers {
		if s != nil {
			if err := e.AppendMessage(10, s); err != nil {
				return nil, err
			}
		}
	}
	for _, sk := range m.SkillDeclarations {
		if sk != nil {
			if err := e.AppendMessage(11, sk); err != nil {
				return nil, err
			}
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *DesktopDeviceInfo) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.DeviceName, err = d.ReadString()
		case 2:
			td := &ToolDeclaration{}
			if err := d.ReadMessage(td); err != nil {
				return err
			}
			m.ToolDeclarations = append(m.ToolDeclarations, td)
		case 3:
			cf := &ConnectedFolder{}
			if err := d.ReadMessage(cf); err != nil {
				return err
			}
			m.ConnectedFolders = append(m.ConnectedFolders, cf)
		case 4:
			bf := &BootstrapFile{}
			if err := d.ReadMessage(bf); err != nil {
				return err
			}
			m.BootstrapFiles = append(m.BootstrapFiles, bf)
		case 5:
			m.LastRegisteredTime = &Timestamp{}
			err = d.ReadMessage(m.LastRegisteredTime)
		case 6:
			m.DeviceID, err = d.ReadString()
		case 7:
			vals, err := d.ReadPackedInt32(wt)
			if err != nil {
				return err
			}
			m.SupportedClientCapabilities = append(m.SupportedClientCapabilities, vals...)
		case 8:
			m.EnableRemoteCommand, err = d.ReadBool()
		case 9:
			m.Consent = &Consent{}
			err = d.ReadMessage(m.Consent)
		case 10:
			s := &BundledMcpServer{}
			if err := d.ReadMessage(s); err != nil {
				return err
			}
			m.BundledMcpServers = append(m.BundledMcpServers, s)
		case 11:
			sk := &SkillDeclaration{}
			if err := d.ReadMessage(sk); err != nil {
				return err
			}
			m.SkillDeclarations = append(m.SkillDeclarations, sk)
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

// AndroidDeviceInfo represents LAMDAAndroidDeviceInfo.
type AndroidDeviceInfo struct {
	DisplayName                 string
	LastRegisteredTime          *Timestamp
	SupportedClientCapabilities []int32
	EnableRemoteCommand         bool
	DeviceID                    string
}

func (m *AndroidDeviceInfo) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.DisplayName)
	if m.LastRegisteredTime != nil {
		if err := e.AppendMessage(2, m.LastRegisteredTime); err != nil {
			return nil, err
		}
	}
	e.AppendPackedInt32(3, m.SupportedClientCapabilities)
	e.AppendBool(4, m.EnableRemoteCommand)
	e.AppendString(5, m.DeviceID)
	return e.Bytes(), nil
}

func (m *AndroidDeviceInfo) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.DisplayName, err = d.ReadString()
		case 2:
			m.LastRegisteredTime = &Timestamp{}
			err = d.ReadMessage(m.LastRegisteredTime)
		case 3:
			vals, err := d.ReadPackedInt32(wt)
			if err != nil {
				return err
			}
			m.SupportedClientCapabilities = append(m.SupportedClientCapabilities, vals...)
		case 4:
			m.EnableRemoteCommand, err = d.ReadBool()
		case 5:
			m.DeviceID, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// IosDeviceInfo represents LAMDAIosDeviceInfo.
type IosDeviceInfo struct {
	DisplayName                 string
	SupportedClientCapabilities []int32
	DeviceID                    string
}

func (m *IosDeviceInfo) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.DisplayName)
	e.AppendPackedInt32(2, m.SupportedClientCapabilities)
	e.AppendString(3, m.DeviceID)
	return e.Bytes(), nil
}

func (m *IosDeviceInfo) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.DisplayName, err = d.ReadString()
		case 2:
			vals, err := d.ReadPackedInt32(wt)
			if err != nil {
				return err
			}
			m.SupportedClientCapabilities = append(m.SupportedClientCapabilities, vals...)
		case 3:
			m.DeviceID, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RemoteDeviceTarget represents LAMDARemoteDeviceTarget.
type RemoteDeviceTarget struct {
	DeviceID          string
	DeviceName        string
	DesktopDeviceInfo *DesktopDeviceInfo
	DeliveryToken     string
	IsLocalSession    bool
	AndroidDeviceInfo *AndroidDeviceInfo
	DeviceType        int32
	IosDeviceInfo     *IosDeviceInfo
}

func (m *RemoteDeviceTarget) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.DeviceID)
	e.AppendString(2, m.DeviceName)
	if m.DesktopDeviceInfo != nil {
		if err := e.AppendMessage(3, m.DesktopDeviceInfo); err != nil {
			return nil, err
		}
	}
	e.AppendString(4, m.DeliveryToken)
	e.AppendBool(5, m.IsLocalSession)
	if m.AndroidDeviceInfo != nil {
		if err := e.AppendMessage(6, m.AndroidDeviceInfo); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(7, m.DeviceType)
	if m.IosDeviceInfo != nil {
		if err := e.AppendMessage(8, m.IosDeviceInfo); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *RemoteDeviceTarget) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.DeviceID, err = d.ReadString()
		case 2:
			m.DeviceName, err = d.ReadString()
		case 3:
			m.DesktopDeviceInfo = &DesktopDeviceInfo{}
			err = d.ReadMessage(m.DesktopDeviceInfo)
		case 4:
			m.DeliveryToken, err = d.ReadString()
		case 5:
			m.IsLocalSession, err = d.ReadBool()
		case 6:
			m.AndroidDeviceInfo = &AndroidDeviceInfo{}
			err = d.ReadMessage(m.AndroidDeviceInfo)
		case 7:
			m.DeviceType, err = d.ReadInt32()
		case 8:
			m.IosDeviceInfo = &IosDeviceInfo{}
			err = d.ReadMessage(m.IosDeviceInfo)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// --- GeminiNotifyService RPC Messages ---

// ApnsEnvironment enum values for ApnsTokenInfo.
const (
	ApnsEnvironmentUnspecified int32 = 0
	ApnsEnvironmentProd        int32 = 1
	ApnsEnvironmentSandbox     int32 = 2
)

// ApnsTokenInfo represents assistant.mobile.robin.notify.ApnsTokenInfo.
type ApnsTokenInfo struct {
	ApnsToken       string
	ApnsEnvironment int32
	AppVersion      string
}

func (m *ApnsTokenInfo) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ApnsToken)
	e.AppendInt32(2, m.ApnsEnvironment)
	e.AppendString(3, m.AppVersion)
	return e.Bytes(), nil
}

func (m *ApnsTokenInfo) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ApnsToken, err = d.ReadString()
		case 2:
			m.ApnsEnvironment, err = d.ReadInt32()
		case 3:
			m.AppVersion, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// DeviceInfo represents assistant.mobile.robin.notify.DeviceInfo.
type DeviceInfo struct {
	AppVersion string
	Unknown    []byte
}

func (m *DeviceInfo) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.AppVersion)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *DeviceInfo) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.AppVersion, err = d.ReadString()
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

// DeviceRegistration represents assistant.mobile.robin.notify.DeviceRegistration.
type DeviceRegistration struct {
	DeviceID      string
	DeliveryToken string
	Unknown       []byte
}

func (m *DeviceRegistration) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.DeviceID)
	e.AppendString(2, m.DeliveryToken)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *DeviceRegistration) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.DeviceID, err = d.ReadString()
		case 2:
			m.DeliveryToken, err = d.ReadString()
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

// RegisterDeviceRequest represents assistant.mobile.robin.notify.RegisterDeviceRequest.
type RegisterDeviceRequest struct {
	RequestMetadata   *RequestMetadata
	FCMToken          string
	ApnsInfo          *ApnsTokenInfo
	DeviceInfo        *DeviceInfo
	DesktopDeviceInfo *DesktopDeviceInfo
	TargetSurface     int32
	Unknown           []byte
}

func (m *RegisterDeviceRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.RequestMetadata != nil {
		if err := e.AppendMessage(1, m.RequestMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendString(2, m.FCMToken)
	if m.ApnsInfo != nil {
		if err := e.AppendMessage(3, m.ApnsInfo); err != nil {
			return nil, err
		}
	}
	if m.DeviceInfo != nil {
		if err := e.AppendMessage(4, m.DeviceInfo); err != nil {
			return nil, err
		}
	}
	if m.DesktopDeviceInfo != nil {
		if err := e.AppendMessage(5, m.DesktopDeviceInfo); err != nil {
			return nil, err
		}
	}
	e.AppendInt32(6, m.TargetSurface)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *RegisterDeviceRequest) UnmarshalPB(b []byte) error {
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
			m.FCMToken, err = d.ReadString()
		case 3:
			m.ApnsInfo = &ApnsTokenInfo{}
			err = d.ReadMessage(m.ApnsInfo)
		case 4:
			m.DeviceInfo = &DeviceInfo{}
			err = d.ReadMessage(m.DeviceInfo)
		case 5:
			m.DesktopDeviceInfo = &DesktopDeviceInfo{}
			err = d.ReadMessage(m.DesktopDeviceInfo)
		case 6:
			m.TargetSurface, err = d.ReadInt32()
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

// RegisterDeviceResponse represents assistant.mobile.robin.notify.RegisterDeviceResponse.
type RegisterDeviceResponse struct {
	ResponseMetadata   *ResponseMetadata
	FCMToken           string
	DeviceRegistration *DeviceRegistration
	Unknown            []byte
}

func (m *RegisterDeviceResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(1, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendString(2, m.FCMToken)
	if m.DeviceRegistration != nil {
		if err := e.AppendMessage(3, m.DeviceRegistration); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *RegisterDeviceResponse) UnmarshalPB(b []byte) error {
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
			m.FCMToken, err = d.ReadString()
		case 3:
			m.DeviceRegistration = &DeviceRegistration{}
			err = d.ReadMessage(m.DeviceRegistration)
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

// RequestContext represents assistant.mobile.robin.notify.RequestContext.
type RequestContext struct {
	DeviceID string
	Unknown  []byte
}

func (m *RequestContext) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.DeviceID)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *RequestContext) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.DeviceID, err = d.ReadString()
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

// ListDevicesRequest represents assistant.mobile.robin.notify.ListDevicesRequest.
type ListDevicesRequest struct {
	GaiaID         int64
	RequestContext *RequestContext
	TargetSurfaces []int32
	Unknown        []byte
}

func (m *ListDevicesRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt64(1, m.GaiaID)
	if m.RequestContext != nil {
		if err := e.AppendMessage(2, m.RequestContext); err != nil {
			return nil, err
		}
	}
	e.AppendPackedInt32(3, m.TargetSurfaces)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ListDevicesRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.GaiaID, err = d.ReadInt64()
		case 2:
			m.RequestContext = &RequestContext{}
			err = d.ReadMessage(m.RequestContext)
		case 3:
			vals, err := d.ReadPackedInt32(wt)
			if err != nil {
				return err
			}
			m.TargetSurfaces = append(m.TargetSurfaces, vals...)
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

// RegisteredDevice represents assistant.mobile.robin.notify.RegisteredDevice.
type RegisteredDevice struct {
	DeliveryToken     string
	DesktopDeviceInfo *DesktopDeviceInfo
	AndroidDeviceInfo *AndroidDeviceInfo
	Unknown           []byte
}

func (m *RegisteredDevice) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.DeliveryToken)
	if m.DesktopDeviceInfo != nil {
		if err := e.AppendMessage(2, m.DesktopDeviceInfo); err != nil {
			return nil, err
		}
	}
	if m.AndroidDeviceInfo != nil {
		if err := e.AppendMessage(3, m.AndroidDeviceInfo); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *RegisteredDevice) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.DeliveryToken, err = d.ReadString()
		case 2:
			m.DesktopDeviceInfo = &DesktopDeviceInfo{}
			err = d.ReadMessage(m.DesktopDeviceInfo)
		case 3:
			m.AndroidDeviceInfo = &AndroidDeviceInfo{}
			err = d.ReadMessage(m.AndroidDeviceInfo)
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

// ListDevicesResponse represents assistant.mobile.robin.notify.ListDevicesResponse.
type ListDevicesResponse struct {
	Devices          []*RegisteredDevice
	ResponseMetadata *ResponseMetadata
	Unknown          []byte
}

func (m *ListDevicesResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, dev := range m.Devices {
		if dev != nil {
			if err := e.AppendMessage(1, dev); err != nil {
				return nil, err
			}
		}
	}
	if m.ResponseMetadata != nil {
		if err := e.AppendMessage(2, m.ResponseMetadata); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ListDevicesResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			dev := &RegisteredDevice{}
			if err := d.ReadMessage(dev); err != nil {
				return err
			}
			m.Devices = append(m.Devices, dev)
		case 2:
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

// --- Attachments & Function Call Wire Messages ---

// AttachmentBlob represents ROBINUserQueryAttachment_Blob.
type AttachmentBlob struct {
	BlobID     string
	FileType   int32
	MimeType   string
	FileSource int32
	CacheKey   string
}

func (m *AttachmentBlob) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.BlobID)
	e.AppendInt32(2, m.FileType)
	e.AppendString(3, m.MimeType)
	e.AppendInt32(4, m.FileSource)
	e.AppendString(5, m.CacheKey)
	return e.Bytes(), nil
}

func (m *AttachmentBlob) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.BlobID, err = d.ReadString()
		case 2:
			m.FileType, err = d.ReadInt32()
		case 3:
			m.MimeType, err = d.ReadString()
		case 4:
			m.FileSource, err = d.ReadInt32()
		case 5:
			m.CacheKey, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// FileRawContents represents ROBINFileRawContents.
type FileRawContents struct {
	FileBytes  []byte
	MimeType   string
	FileSource int32
}

func (m *FileRawContents) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder(len(m.FileBytes) + len(m.MimeType) + 16)
	e.AppendBytes(1, m.FileBytes)
	e.AppendString(2, m.MimeType)
	e.AppendInt32(3, m.FileSource)
	return e.Bytes(), nil
}

func (m *FileRawContents) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.FileBytes, err = d.ReadBytes()
		case 2:
			m.MimeType, err = d.ReadString()
		case 3:
			m.FileSource, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// UserQueryAttachment represents ROBINUserQueryAttachment.
type UserQueryAttachment struct {
	Blob            *AttachmentBlob
	Name            string
	ReferenceID     string
	FileRawContents *FileRawContents
	IsScreenContext bool
	IsIscAttachment bool
	Unknown         []byte
}

func (m *UserQueryAttachment) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.Blob != nil {
		if err := e.AppendMessage(1, m.Blob); err != nil {
			return nil, err
		}
	}
	e.AppendString(2, m.Name)
	e.AppendString(3, m.ReferenceID)
	if m.FileRawContents != nil {
		if err := e.AppendMessage(11, m.FileRawContents); err != nil {
			return nil, err
		}
	}
	e.AppendBool(1000, m.IsScreenContext)
	e.AppendBool(1001, m.IsIscAttachment)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *UserQueryAttachment) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Blob = &AttachmentBlob{}
			err = d.ReadMessage(m.Blob)
		case 2:
			m.Name, err = d.ReadString()
		case 3:
			m.ReferenceID, err = d.ReadString()
		case 11:
			m.FileRawContents = &FileRawContents{}
			err = d.ReadMessage(m.FileRawContents)
		case 1000:
			m.IsScreenContext, err = d.ReadBool()
		case 1001:
			m.IsIscAttachment, err = d.ReadBool()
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

// FunctionCall represents ROBINClientFunctionCallArgs_FunctionCall.
type FunctionCall struct {
	Name string
	ID   string
	Args *Struct
}

func (m *FunctionCall) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Name)
	e.AppendString(2, m.ID)
	if m.Args != nil {
		if err := e.AppendMessage(3, m.Args); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (m *FunctionCall) UnmarshalPB(b []byte) error {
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
			m.ID, err = d.ReadString()
		case 3:
			m.Args = &Struct{}
			err = d.ReadMessage(m.Args)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ClientFunctionCallArgs represents ROBINClientFunctionCallArgs.
type ClientFunctionCallArgs struct {
	FunctionCalls []*FunctionCall
}

func (m *ClientFunctionCallArgs) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, fc := range m.FunctionCalls {
		if fc != nil {
			if err := e.AppendMessage(1, fc); err != nil {
				return nil, err
			}
		}
	}
	return e.Bytes(), nil
}

func (m *ClientFunctionCallArgs) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			fc := &FunctionCall{}
			if err := d.ReadMessage(fc); err != nil {
				return err
			}
			m.FunctionCalls = append(m.FunctionCalls, fc)
		default:
			if _, err := d.Skip(fn, wt); err != nil {
				return err
			}
		}
	}
	return nil
}

// FunctionResponse represents ROBINClientFunctionCallResult_FunctionResponse.
type FunctionResponse struct {
	Name        string
	ID          string
	Response    *Struct
	Attachments []*UserQueryAttachment
	Unknown     []byte
}

func (m *FunctionResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Name)
	e.AppendString(2, m.ID)
	if m.Response != nil {
		if err := e.AppendMessage(3, m.Response); err != nil {
			return nil, err
		}
	}
	for _, att := range m.Attachments {
		if att != nil {
			if err := e.AppendMessage(4, att); err != nil {
				return nil, err
			}
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *FunctionResponse) UnmarshalPB(b []byte) error {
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
			m.ID, err = d.ReadString()
		case 3:
			m.Response = &Struct{}
			err = d.ReadMessage(m.Response)
		case 4:
			att := &UserQueryAttachment{}
			if err := d.ReadMessage(att); err != nil {
				return err
			}
			m.Attachments = append(m.Attachments, att)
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

// ClientFunctionCallResult represents ROBINClientFunctionCallResult.
type ClientFunctionCallResult struct {
	FunctionResponses []*FunctionResponse
}

func (m *ClientFunctionCallResult) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, fr := range m.FunctionResponses {
		if fr != nil {
			if err := e.AppendMessage(1, fr); err != nil {
				return nil, err
			}
		}
	}
	return e.Bytes(), nil
}

func (m *ClientFunctionCallResult) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			fr := &FunctionResponse{}
			if err := d.ReadMessage(fr); err != nil {
				return err
			}
			m.FunctionResponses = append(m.FunctionResponses, fr)
		default:
			if _, err := d.Skip(fn, wt); err != nil {
				return err
			}
		}
	}
	return nil
}

// ExecutionFunctionResponse represents ROBINClientFunctionCallExecutionResult_FunctionResponse.
type ExecutionFunctionResponse struct {
	Name        string
	ID          string
	Response    *RobinStruct
	Attachments []*UserQueryAttachment
}

func (m *ExecutionFunctionResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.Name)
	e.AppendString(2, m.ID)
	if m.Response != nil {
		if err := e.AppendMessage(3, m.Response); err != nil {
			return nil, err
		}
	}
	for _, att := range m.Attachments {
		if att != nil {
			if err := e.AppendMessage(4, att); err != nil {
				return nil, err
			}
		}
	}
	return e.Bytes(), nil
}

func (m *ExecutionFunctionResponse) UnmarshalPB(b []byte) error {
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
			m.ID, err = d.ReadString()
		case 3:
			m.Response = &RobinStruct{}
			err = d.ReadMessage(m.Response)
		case 4:
			att := &UserQueryAttachment{}
			if err := d.ReadMessage(att); err != nil {
				return err
			}
			m.Attachments = append(m.Attachments, att)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ClientFunctionCallExecutionResult represents ROBINClientFunctionCallExecutionResult.
type ClientFunctionCallExecutionResult struct {
	FunctionResponses []*ExecutionFunctionResponse
}

func (m *ClientFunctionCallExecutionResult) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, fr := range m.FunctionResponses {
		if fr != nil {
			if err := e.AppendMessage(1, fr); err != nil {
				return nil, err
			}
		}
	}
	return e.Bytes(), nil
}

func (m *ClientFunctionCallExecutionResult) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			fr := &ExecutionFunctionResponse{}
			if err := d.ReadMessage(fr); err != nil {
				return err
			}
			m.FunctionResponses = append(m.FunctionResponses, fr)
		default:
			if _, err := d.Skip(fn, wt); err != nil {
				return err
			}
		}
	}
	return nil
}

// --- ExecuteRemoteTools Stream Messages ---

// RemoteToolConnectRequest represents ROBINRemoteToolConnectRequest.
type RemoteToolConnectRequest struct {
	SessionRoutingKey string
	DeviceID          string
	RoutingToken      []byte
}

func (m *RemoteToolConnectRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.SessionRoutingKey)
	e.AppendString(2, m.DeviceID)
	e.AppendBytes(3, m.RoutingToken)
	return e.Bytes(), nil
}

func (m *RemoteToolConnectRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.SessionRoutingKey, err = d.ReadString()
		case 2:
			m.DeviceID, err = d.ReadString()
		case 3:
			m.RoutingToken, err = d.ReadBytes()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RemoteToolConnectResponse represents ROBINRemoteToolConnectResponse.
type RemoteToolConnectResponse struct {
	Connected bool
	SessionID string
}

func (m *RemoteToolConnectResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendBool(1, m.Connected)
	e.AppendString(2, m.SessionID)
	return e.Bytes(), nil
}

func (m *RemoteToolConnectResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Connected, err = d.ReadBool()
		case 2:
			m.SessionID, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RemoteToolFailure represents ROBINRemoteToolFailure.
type RemoteToolFailure struct {
	CallID       string
	ErrorMessage string
	ErrorCode    int32
}

func (m *RemoteToolFailure) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.CallID)
	e.AppendString(2, m.ErrorMessage)
	e.AppendInt32(3, m.ErrorCode)
	return e.Bytes(), nil
}

func (m *RemoteToolFailure) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.CallID, err = d.ReadString()
		case 2:
			m.ErrorMessage, err = d.ReadString()
		case 3:
			m.ErrorCode, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RemoteToolSessionComplete represents ROBINRemoteToolSessionComplete.
type RemoteToolSessionComplete struct{}

func (m *RemoteToolSessionComplete) MarshalPB() ([]byte, error) { return nil, nil }
func (m *RemoteToolSessionComplete) UnmarshalPB(b []byte) error {
	return (&Empty{}).UnmarshalPB(b)
}

// ExecuteRemoteToolsRequest represents ROBINExecuteRemoteToolsRequest.
type ExecuteRemoteToolsRequest struct {
	Connect     *RemoteToolConnectRequest
	ToolResult  *ClientFunctionCallResult
	ToolFailure *RemoteToolFailure
	Metadata    *RequestMetadata
	Unknown     []byte
}

func (m *ExecuteRemoteToolsRequest) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.Connect != nil {
		if err := e.AppendMessage(1, m.Connect); err != nil {
			return nil, err
		}
	}
	if m.ToolResult != nil {
		if err := e.AppendMessage(2, m.ToolResult); err != nil {
			return nil, err
		}
	}
	if m.ToolFailure != nil {
		if err := e.AppendMessage(3, m.ToolFailure); err != nil {
			return nil, err
		}
	}
	if m.Metadata != nil {
		if err := e.AppendMessage(4, m.Metadata); err != nil {
			return nil, err
		}
	}
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ExecuteRemoteToolsRequest) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Connect = &RemoteToolConnectRequest{}
			err = d.ReadMessage(m.Connect)
		case 2:
			m.ToolResult = &ClientFunctionCallResult{}
			err = d.ReadMessage(m.ToolResult)
		case 3:
			m.ToolFailure = &RemoteToolFailure{}
			err = d.ReadMessage(m.ToolFailure)
		case 4:
			m.Metadata = &RequestMetadata{}
			err = d.ReadMessage(m.Metadata)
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

// ExecuteRemoteToolsResponse represents ROBINExecuteRemoteToolsResponse.
type ExecuteRemoteToolsResponse struct {
	ConnectAck       *RemoteToolConnectResponse
	ToolCall         *ClientFunctionCallArgs
	SessionComplete  *RemoteToolSessionComplete
	Metadata         *ResponseMetadata
	ConversationID   string
	IsLocalExecution bool
	Unknown          []byte
}

func (m *ExecuteRemoteToolsResponse) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	if m.ConnectAck != nil {
		if err := e.AppendMessage(1, m.ConnectAck); err != nil {
			return nil, err
		}
	}
	if m.ToolCall != nil {
		if err := e.AppendMessage(2, m.ToolCall); err != nil {
			return nil, err
		}
	}
	if m.SessionComplete != nil {
		if err := e.AppendMessage(3, m.SessionComplete); err != nil {
			return nil, err
		}
	}
	if m.Metadata != nil {
		if err := e.AppendMessage(4, m.Metadata); err != nil {
			return nil, err
		}
	}
	e.AppendString(5, m.ConversationID)
	e.AppendBool(6, m.IsLocalExecution)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *ExecuteRemoteToolsResponse) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.ConnectAck = &RemoteToolConnectResponse{}
			err = d.ReadMessage(m.ConnectAck)
		case 2:
			m.ToolCall = &ClientFunctionCallArgs{}
			err = d.ReadMessage(m.ToolCall)
		case 3:
			m.SessionComplete = &RemoteToolSessionComplete{}
			err = d.ReadMessage(m.SessionComplete)
		case 4:
			m.Metadata = &ResponseMetadata{}
			err = d.ReadMessage(m.Metadata)
		case 5:
			m.ConversationID, err = d.ReadString()
		case 6:
			m.IsLocalExecution, err = d.ReadBool()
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

// WakeUpForRemoteTool represents Assistant_Boq_Bard_Application_Clientsync_WakeUpForRemoteTool.
type WakeUpForRemoteTool struct {
	SessionRoutingKey string
	RoutingToken      []byte
	Environment       int32
	TargetDeviceID    string
}

func (m *WakeUpForRemoteTool) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.SessionRoutingKey)
	e.AppendBytes(2, m.RoutingToken)
	e.AppendInt32(3, m.Environment)
	e.AppendString(4, m.TargetDeviceID)
	return e.Bytes(), nil
}

func (m *WakeUpForRemoteTool) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.SessionRoutingKey, err = d.ReadString()
		case 2:
			m.RoutingToken, err = d.ReadBytes()
		case 3:
			m.Environment, err = d.ReadInt32()
		case 4:
			m.TargetDeviceID, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
