package proto

import (
	"sort"
	"strings"
)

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

// GenAISchemaType enum values for .learning.genai.beyond.Schema.Type (OpenAPI 3.0).
const (
	GenAISchemaTypeUnspecified int32 = 0
	GenAISchemaTypeString      int32 = 1
	GenAISchemaTypeNumber      int32 = 2
	GenAISchemaTypeInteger     int32 = 3
	GenAISchemaTypeBoolean     int32 = 4
	GenAISchemaTypeArray       int32 = 5
	GenAISchemaTypeObject      int32 = 6
	GenAISchemaTypeNull        int32 = 7
)

// GenAISchema represents .learning.genai.beyond.Schema (OpenAPI schema used by .beyond.FunctionDeclaration).
type GenAISchema struct {
	Type                       int32                   // 1: enum Type
	Format                     string                  // 2
	Description                string                  // 3
	Nullable                   bool                    // 4
	Enum                       []string                // 5
	Items                      *GenAISchema            // 6
	Properties                 map[string]*GenAISchema // 7: map<string, Schema> (entry 1: key, 2: value)
	Required                   []string                // 8
	MaxItems                   int64                   // 9
	PropertyOrdering           []string                // 10
	MinItems                   int64                   // 11
	Minimum                    *float64                // 12
	Maximum                    *float64                // 13
	AnyOf                      []*GenAISchema          // 14
	Title                      string                  // 15
	AdditionalPropertiesSchema *GenAISchema            // 16
	MinLength                  int64                   // 21
	MaxLength                  int64                   // 22
	Pattern                    string                  // 23
	Unknown                    []byte
}

func (m *GenAISchema) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(1, m.Type)
	e.AppendString(2, m.Format)
	e.AppendString(3, m.Description)
	e.AppendBool(4, m.Nullable)
	for _, ev := range m.Enum {
		e.AppendStringAlways(5, ev)
	}
	if m.Items != nil {
		if err := e.AppendMessage(6, m.Items); err != nil {
			return nil, err
		}
	}
	if len(m.Properties) > 0 {
		keys := make([]string, 0, len(m.Properties))
		for k := range m.Properties {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			entry := NewEncoder()
			entry.AppendStringAlways(1, k)
			if v := m.Properties[k]; v != nil {
				if err := entry.AppendMessage(2, v); err != nil {
					return nil, err
				}
			}
			e.AppendBytesAlways(7, entry.Bytes())
		}
	}
	for _, req := range m.Required {
		e.AppendStringAlways(8, req)
	}
	e.AppendInt64(9, m.MaxItems)
	for _, po := range m.PropertyOrdering {
		e.AppendStringAlways(10, po)
	}
	e.AppendInt64(11, m.MinItems)
	if m.Minimum != nil {
		e.AppendFloat64Always(12, *m.Minimum)
	}
	if m.Maximum != nil {
		e.AppendFloat64Always(13, *m.Maximum)
	}
	for _, ao := range m.AnyOf {
		if ao != nil {
			if err := e.AppendMessage(14, ao); err != nil {
				return nil, err
			}
		}
	}
	e.AppendString(15, m.Title)
	if m.AdditionalPropertiesSchema != nil {
		if err := e.AppendMessage(16, m.AdditionalPropertiesSchema); err != nil {
			return nil, err
		}
	}
	e.AppendInt64(21, m.MinLength)
	e.AppendInt64(22, m.MaxLength)
	e.AppendString(23, m.Pattern)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *GenAISchema) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			if wt == WireVarint {
				m.Type, err = d.ReadInt32()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 2:
			if wt == WireBytes {
				m.Format, err = d.ReadString()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 3:
			if wt == WireBytes {
				m.Description, err = d.ReadString()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 4:
			if wt == WireVarint {
				m.Nullable, err = d.ReadBool()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 5:
			if wt == WireBytes {
				var s string
				s, err = d.ReadString()
				if err == nil {
					m.Enum = append(m.Enum, s)
				}
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 6:
			if wt == WireBytes {
				m.Items = &GenAISchema{}
				err = d.ReadMessage(m.Items)
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 7:
			if wt == WireBytes {
				var entryBytes []byte
				entryBytes, err = d.ReadBytesSlice()
				if err == nil {
					k, v, entryErr := unmarshalGenAISchemaMapEntry(entryBytes)
					if entryErr != nil {
						return entryErr
					}
					if m.Properties == nil {
						m.Properties = make(map[string]*GenAISchema)
					}
					m.Properties[k] = v
				}
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 8:
			if wt == WireBytes {
				var s string
				s, err = d.ReadString()
				if err == nil {
					m.Required = append(m.Required, s)
				}
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 9:
			if wt == WireVarint {
				m.MaxItems, err = d.ReadInt64()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 10:
			if wt == WireBytes {
				var s string
				s, err = d.ReadString()
				if err == nil {
					m.PropertyOrdering = append(m.PropertyOrdering, s)
				}
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 11:
			if wt == WireVarint {
				m.MinItems, err = d.ReadInt64()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 12:
			if wt == WireFixed64 {
				var v float64
				v, err = d.ReadFloat64()
				if err == nil {
					m.Minimum = &v
				}
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 13:
			if wt == WireFixed64 {
				var v float64
				v, err = d.ReadFloat64()
				if err == nil {
					m.Maximum = &v
				}
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 14:
			if wt == WireBytes {
				sub := &GenAISchema{}
				err = d.ReadMessage(sub)
				if err == nil {
					m.AnyOf = append(m.AnyOf, sub)
				}
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 15:
			if wt == WireBytes {
				m.Title, err = d.ReadString()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 16:
			if wt == WireBytes {
				m.AdditionalPropertiesSchema = &GenAISchema{}
				err = d.ReadMessage(m.AdditionalPropertiesSchema)
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 21:
			if wt == WireVarint {
				m.MinLength, err = d.ReadInt64()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 22:
			if wt == WireVarint {
				m.MaxLength, err = d.ReadInt64()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 23:
			if wt == WireBytes {
				m.Pattern, err = d.ReadString()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		default:
			var raw []byte
			raw, err = d.Skip(fn, wt)
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func unmarshalGenAISchemaMapEntry(b []byte) (string, *GenAISchema, error) {
	d := NewDecoder(b)
	var key string
	var val *GenAISchema
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return "", nil, err
		}
		switch fn {
		case 1:
			if wt == WireBytes {
				key, err = d.ReadString()
			} else {
				_, err = d.Skip(fn, wt)
			}
		case 2:
			if wt == WireBytes {
				val = &GenAISchema{}
				err = d.ReadMessage(val)
			} else {
				_, err = d.Skip(fn, wt)
			}
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return "", nil, err
		}
	}
	return key, val, nil
}

func parseGenAISchemaTypeName(s string) int32 {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "string":
		return GenAISchemaTypeString
	case "number":
		return GenAISchemaTypeNumber
	case "integer":
		return GenAISchemaTypeInteger
	case "boolean":
		return GenAISchemaTypeBoolean
	case "array":
		return GenAISchemaTypeArray
	case "object":
		return GenAISchemaTypeObject
	case "null":
		return GenAISchemaTypeNull
	default:
		return GenAISchemaTypeUnspecified
	}
}

func toInt64Field(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		return int64(x), true
	case float32:
		return int64(x), true
	default:
		return 0, false
	}
}

func toFloat64Field(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	default:
		return 0, false
	}
}

func toStringSliceField(v any) []string {
	switch xs := v.(type) {
	case []string:
		if len(xs) == 0 {
			return nil
		}
		out := make([]string, len(xs))
		copy(out, xs)
		return out
	case []any:
		if len(xs) == 0 {
			return nil
		}
		out := make([]string, 0, len(xs))
		for _, item := range xs {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// GenAISchemaFromJSONSchema converts a JSON Schema map (as produced by tool definitions)
// into a .learning.genai.beyond.Schema protobuf message.
func GenAISchemaFromJSONSchema(m map[string]any) *GenAISchema {
	if m == nil {
		return nil
	}
	s := &GenAISchema{}

	if rawType, ok := m["type"]; ok {
		switch t := rawType.(type) {
		case string:
			s.Type = parseGenAISchemaTypeName(t)
		case []any:
			for _, elem := range t {
				if ts, ok := elem.(string); ok {
					if strings.EqualFold(ts, "null") {
						s.Nullable = true
					} else if s.Type == GenAISchemaTypeUnspecified {
						s.Type = parseGenAISchemaTypeName(ts)
					}
				}
			}
		case []string:
			for _, ts := range t {
				if strings.EqualFold(ts, "null") {
					s.Nullable = true
				} else if s.Type == GenAISchemaTypeUnspecified {
					s.Type = parseGenAISchemaTypeName(ts)
				}
			}
		}
	}

	if v, ok := m["format"].(string); ok {
		s.Format = v
	}
	if v, ok := m["description"].(string); ok {
		s.Description = v
	}
	if v, ok := m["title"].(string); ok {
		s.Title = v
	}
	if v, ok := m["nullable"].(bool); ok && v {
		s.Nullable = true
	}
	if v, ok := m["pattern"].(string); ok {
		s.Pattern = v
	}
	if rawEnum, ok := m["enum"]; ok {
		s.Enum = toStringSliceField(rawEnum)
	}
	if rawItems, ok := m["items"].(map[string]any); ok {
		s.Items = GenAISchemaFromJSONSchema(rawItems)
	}
	if rawProps, ok := m["properties"].(map[string]any); ok && len(rawProps) > 0 {
		s.Properties = make(map[string]*GenAISchema, len(rawProps))
		for k, pv := range rawProps {
			if pm, ok := pv.(map[string]any); ok {
				s.Properties[k] = GenAISchemaFromJSONSchema(pm)
			}
		}
		if s.Type == GenAISchemaTypeUnspecified {
			s.Type = GenAISchemaTypeObject
		}
	}
	if rawReq, ok := m["required"]; ok {
		s.Required = toStringSliceField(rawReq)
	}
	if rawOrder, ok := m["propertyOrdering"]; ok {
		s.PropertyOrdering = toStringSliceField(rawOrder)
	}
	if v, ok := toInt64Field(m["minItems"]); ok {
		s.MinItems = v
	}
	if v, ok := toInt64Field(m["maxItems"]); ok {
		s.MaxItems = v
	}
	if v, ok := toInt64Field(m["minLength"]); ok {
		s.MinLength = v
	}
	if v, ok := toInt64Field(m["maxLength"]); ok {
		s.MaxLength = v
	}
	if v, ok := toFloat64Field(m["minimum"]); ok {
		val := v
		s.Minimum = &val
	}
	if v, ok := toFloat64Field(m["maximum"]); ok {
		val := v
		s.Maximum = &val
	}
	if rawAnyOf, ok := m["anyOf"].([]any); ok && len(rawAnyOf) > 0 {
		for _, elem := range rawAnyOf {
			if em, ok := elem.(map[string]any); ok {
				if sub := GenAISchemaFromJSONSchema(em); sub != nil {
					s.AnyOf = append(s.AnyOf, sub)
				}
			}
		}
	}
	if rawAddProps, ok := m["additionalProperties"].(map[string]any); ok {
		s.AdditionalPropertiesSchema = GenAISchemaFromJSONSchema(rawAddProps)
	}

	return s
}

// ToolDeclaration represents .beyond.FunctionDeclaration advertised in DesktopDeviceInfo and ClientTools.
type ToolDeclaration struct {
	Name                     string       // 1
	Description              string       // 2
	Parameters               *GenAISchema // 3: .learning.genai.beyond.Schema
	Response                 *GenAISchema // 4: .learning.genai.beyond.Schema
	ToolAnnotations          []byte       // 5: .beyond.ToolAnnotations
	ToolMetadata             []byte       // 6: .beyond.ToolMetadata
	DeferLoading             bool         // 7
	ShortDescription         string       // 8
	PromptMetadataCategories []string     // 9
	Unknown                  []byte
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
	if m.Response != nil {
		if err := e.AppendMessage(4, m.Response); err != nil {
			return nil, err
		}
	}
	e.AppendBytes(5, m.ToolAnnotations)
	e.AppendBytes(6, m.ToolMetadata)
	e.AppendBool(7, m.DeferLoading)
	e.AppendString(8, m.ShortDescription)
	for _, cat := range m.PromptMetadataCategories {
		e.AppendStringAlways(9, cat)
	}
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
			if wt == WireBytes {
				m.Name, err = d.ReadString()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 2:
			if wt == WireBytes {
				m.Description, err = d.ReadString()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 3:
			if wt == WireBytes {
				m.Parameters = &GenAISchema{}
				err = d.ReadMessage(m.Parameters)
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 4:
			if wt == WireBytes {
				m.Response = &GenAISchema{}
				err = d.ReadMessage(m.Response)
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 5:
			if wt == WireBytes {
				m.ToolAnnotations, err = d.ReadBytes()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 6:
			if wt == WireBytes {
				m.ToolMetadata, err = d.ReadBytes()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 7:
			if wt == WireVarint {
				m.DeferLoading, err = d.ReadBool()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 8:
			if wt == WireBytes {
				m.ShortDescription, err = d.ReadString()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 9:
			if wt == WireBytes {
				var s string
				s, err = d.ReadString()
				if err == nil {
					m.PromptMetadataCategories = append(m.PromptMetadataCategories, s)
				}
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		default:
			var raw []byte
			raw, err = d.Skip(fn, wt)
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

// DeviceTargetSurface enum values for .assistant.proactive.DeviceRegistration.TargetSurface.Type.
const (
	DeviceTargetSurfaceUnspecified  int32 = 0
	DeviceTargetSurfaceAGSA         int32 = 1
	DeviceTargetSurfaceIOPA         int32 = 2
	DeviceTargetSurfaceAssistantGo  int32 = 3
	DeviceTargetSurfaceLibassistant int32 = 4
	DeviceTargetSurfaceKaiOS        int32 = 5
	DeviceTargetSurfaceWear         int32 = 6
	DeviceTargetSurfaceAutoEmbedded int32 = 7
	DeviceTargetSurfaceSearchLite   int32 = 8
	DeviceTargetSurfaceGeminiMacos  int32 = 9
	DeviceTargetSurfaceLinux        int32 = 10
	DeviceTargetSurfaceWindows      int32 = 11
)

// LibassistantDeviceType enum values for .assistant.proactive.DeviceRegistration.LibassistantDeviceType.Type.
const (
	LibassistantDeviceTypeUnspecified  int32 = 0
	LibassistantDeviceTypeSmartDisplay int32 = 1
	LibassistantDeviceTypeSmartSpeaker int32 = 2
)

// CoreDeviceId represents .assistant.api.core_types.DeviceId.
type CoreDeviceId struct {
	CastDeviceID              string // 1
	ClientInstanceID          string // 2
	DeviceType                string // 3
	AlloDeviceID              string // 4
	MultiHotwordArbitrationID string // 5
	DeviceConfig              []byte // 6
	QuartzDeviceID            string // 7
	AgsaClientInstanceID      string // 8
	LibassistantDeviceID      string // 9
	OpaIosDeviceID            string // 10
	HomeGraphDeviceID         string // 11
	ConnectedDockID           string // 12
	CanonicalDeviceID         string // 13
	Unknown                   []byte
}

// EffectiveID returns the first populated identifier string on CoreDeviceId.
func (m *CoreDeviceId) EffectiveID() string {
	if m == nil {
		return ""
	}
	for _, id := range []string{
		m.ClientInstanceID,
		m.CanonicalDeviceID,
		m.LibassistantDeviceID,
		m.CastDeviceID,
		m.OpaIosDeviceID,
		m.AgsaClientInstanceID,
	} {
		if id != "" {
			return id
		}
	}
	return ""
}

func (m *CoreDeviceId) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.CastDeviceID)
	e.AppendString(2, m.ClientInstanceID)
	e.AppendString(3, m.DeviceType)
	e.AppendString(4, m.AlloDeviceID)
	e.AppendString(5, m.MultiHotwordArbitrationID)
	e.AppendBytes(6, m.DeviceConfig)
	e.AppendString(7, m.QuartzDeviceID)
	e.AppendString(8, m.AgsaClientInstanceID)
	e.AppendString(9, m.LibassistantDeviceID)
	e.AppendString(10, m.OpaIosDeviceID)
	e.AppendString(11, m.HomeGraphDeviceID)
	e.AppendString(12, m.ConnectedDockID)
	e.AppendString(13, m.CanonicalDeviceID)
	e.AppendRaw(m.Unknown)
	return e.Bytes(), nil
}

func (m *CoreDeviceId) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		if wt != WireBytes {
			raw, skipErr := d.Skip(fn, wt)
			if skipErr != nil {
				return skipErr
			}
			m.Unknown = append(m.Unknown, raw...)
			continue
		}
		switch fn {
		case 1:
			m.CastDeviceID, err = d.ReadString()
		case 2:
			m.ClientInstanceID, err = d.ReadString()
		case 3:
			m.DeviceType, err = d.ReadString()
		case 4:
			m.AlloDeviceID, err = d.ReadString()
		case 5:
			m.MultiHotwordArbitrationID, err = d.ReadString()
		case 6:
			m.DeviceConfig, err = d.ReadBytes()
		case 7:
			m.QuartzDeviceID, err = d.ReadString()
		case 8:
			m.AgsaClientInstanceID, err = d.ReadString()
		case 9:
			m.LibassistantDeviceID, err = d.ReadString()
		case 10:
			m.OpaIosDeviceID, err = d.ReadString()
		case 11:
			m.HomeGraphDeviceID, err = d.ReadString()
		case 12:
			m.ConnectedDockID, err = d.ReadString()
		case 13:
			m.CanonicalDeviceID, err = d.ReadString()
		default:
			var raw []byte
			raw, err = d.Skip(fn, wt)
			m.Unknown = append(m.Unknown, raw...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// DeviceRegistration represents .assistant.proactive.DeviceRegistration (RegisterDeviceResponse field 3).
type DeviceRegistration struct {
	TargetSurface          int32              // 1: TargetSurface.Type enum (varint)
	DeviceID               *CoreDeviceId      // 2: .assistant.api.core_types.DeviceId
	DeliveryAddress        []byte             // 3: DeliveryAddress submessage
	AppVersion             string             // 4
	LibassistantDeviceType int32              // 5: LibassistantDeviceType.Type enum (varint)
	SmartspaceEnabled      bool               // 6
	GeminiMacosInfo        *DesktopDeviceInfo // 7: .assistant.proactive.DesktopDeviceInfo
	AndroidDeviceInfo      []byte             // 8: .assistant.lamda.AndroidDeviceInfo submessage
	Unknown                []byte
}

func (m *DeviceRegistration) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendInt32(1, m.TargetSurface)
	if m.DeviceID != nil {
		if err := e.AppendMessage(2, m.DeviceID); err != nil {
			return nil, err
		}
	}
	e.AppendBytes(3, m.DeliveryAddress)
	e.AppendString(4, m.AppVersion)
	e.AppendInt32(5, m.LibassistantDeviceType)
	e.AppendBool(6, m.SmartspaceEnabled)
	if m.GeminiMacosInfo != nil {
		if err := e.AppendMessage(7, m.GeminiMacosInfo); err != nil {
			return nil, err
		}
	}
	e.AppendBytes(8, m.AndroidDeviceInfo)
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
			if wt == WireVarint {
				m.TargetSurface, err = d.ReadInt32()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 2:
			if wt == WireBytes {
				m.DeviceID = &CoreDeviceId{}
				err = d.ReadMessage(m.DeviceID)
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 3:
			if wt == WireBytes {
				m.DeliveryAddress, err = d.ReadBytes()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 4:
			if wt == WireBytes {
				m.AppVersion, err = d.ReadString()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 5:
			if wt == WireVarint {
				m.LibassistantDeviceType, err = d.ReadInt32()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 6:
			if wt == WireVarint {
				m.SmartspaceEnabled, err = d.ReadBool()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 7:
			if wt == WireBytes {
				m.GeminiMacosInfo = &DesktopDeviceInfo{}
				err = d.ReadMessage(m.GeminiMacosInfo)
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		case 8:
			if wt == WireBytes {
				m.AndroidDeviceInfo, err = d.ReadBytes()
			} else {
				var raw []byte
				raw, err = d.Skip(fn, wt)
				m.Unknown = append(m.Unknown, raw...)
			}
		default:
			var raw []byte
			raw, err = d.Skip(fn, wt)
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
