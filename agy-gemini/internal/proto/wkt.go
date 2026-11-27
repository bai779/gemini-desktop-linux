package proto

import (
	"fmt"
	"sort"
	"time"
)

// Empty represents google.protobuf.Empty.
type Empty struct{}

func (m *Empty) MarshalPB() ([]byte, error) { return nil, nil }
func (m *Empty) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		if _, err := d.Skip(fn, wt); err != nil {
			return err
		}
	}
	return nil
}

// Timestamp represents google.protobuf.Timestamp.
type Timestamp struct {
	Seconds int64
	Nanos   int32
}

// TimestampFromTime converts a Go time.Time into a protobuf Timestamp.
func TimestampFromTime(t time.Time) *Timestamp {
	if t.IsZero() {
		return nil
	}
	return &Timestamp{
		Seconds: t.Unix(),
		Nanos:   int32(t.Nanosecond()),
	}
}

// AsTime converts a protobuf Timestamp into a UTC time.Time.
func (t *Timestamp) AsTime() time.Time {
	if t == nil {
		return time.Time{}
	}
	return time.Unix(t.Seconds, int64(t.Nanos)).UTC()
}

func (t *Timestamp) MarshalPB() ([]byte, error) {
	if t == nil {
		return nil, nil
	}
	e := NewEncoder(16)
	e.AppendInt64(1, t.Seconds)
	e.AppendInt32(2, t.Nanos)
	return e.Bytes(), nil
}

func (t *Timestamp) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			if wt != WireVarint {
				return ErrInvalidWireType
			}
			t.Seconds, err = d.ReadInt64()
		case 2:
			if wt != WireVarint {
				return ErrInvalidWireType
			}
			t.Nanos, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Duration represents google.protobuf.Duration.
type Duration struct {
	Seconds int64
	Nanos   int32
}

// DurationFrom converts a time.Duration into a protobuf Duration.
func DurationFrom(d time.Duration) *Duration {
	secs := int64(d / time.Second)
	nanos := int32(d % time.Second)
	return &Duration{Seconds: secs, Nanos: nanos}
}

// AsDuration converts a protobuf Duration into time.Duration.
func (d *Duration) AsDuration() time.Duration {
	if d == nil {
		return 0
	}
	return time.Duration(d.Seconds)*time.Second + time.Duration(d.Nanos)
}

func (d *Duration) MarshalPB() ([]byte, error) {
	if d == nil {
		return nil, nil
	}
	e := NewEncoder(16)
	e.AppendInt64(1, d.Seconds)
	e.AppendInt32(2, d.Nanos)
	return e.Bytes(), nil
}

func (d *Duration) UnmarshalPB(b []byte) error {
	dec := NewDecoder(b)
	for dec.More() {
		fn, wt, err := dec.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			d.Seconds, err = dec.ReadInt64()
		case 2:
			d.Nanos, err = dec.ReadInt32()
		default:
			_, err = dec.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// FieldMask represents google.protobuf.FieldMask.
type FieldMask struct {
	Paths []string
}

func (m *FieldMask) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, p := range m.Paths {
		e.AppendStringAlways(1, p)
	}
	return e.Bytes(), nil
}

func (m *FieldMask) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			s, err := d.ReadString()
			if err != nil {
				return err
			}
			m.Paths = append(m.Paths, s)
		default:
			if _, err := d.Skip(fn, wt); err != nil {
				return err
			}
		}
	}
	return nil
}

// Any represents google.protobuf.Any.
type Any struct {
	TypeURL string
	Value   []byte
}

// NewAny marshals msg into a google.protobuf.Any with the given type URL.
func NewAny(typeURL string, msg Message) (*Any, error) {
	b, err := Marshal(msg)
	if err != nil {
		return nil, err
	}
	return &Any{TypeURL: typeURL, Value: b}, nil
}

// UnmarshalTo decodes the Any payload into msg.
func (a *Any) UnmarshalTo(msg Message) error {
	if a == nil {
		return nil
	}
	return Unmarshal(a.Value, msg)
}

func (a *Any) MarshalPB() ([]byte, error) {
	if a == nil {
		return nil, nil
	}
	e := NewEncoder(len(a.TypeURL) + len(a.Value) + 8)
	e.AppendString(1, a.TypeURL)
	e.AppendBytes(2, a.Value)
	return e.Bytes(), nil
}

func (a *Any) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			a.TypeURL, err = d.ReadString()
		case 2:
			a.Value, err = d.ReadBytes()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Struct represents google.protobuf.Struct (map<string, google.protobuf.Value> fields = 1).
type Struct struct {
	Fields map[string]*Value
}

// ValueKind identifies which oneof branch is active in Value.
type ValueKind int

const (
	ValueKindNone ValueKind = iota
	ValueKindNull
	ValueKindNumber
	ValueKindString
	ValueKindBool
	ValueKindStruct
	ValueKindList
)

// Value represents google.protobuf.Value.
type Value struct {
	Kind        ValueKind
	NumberValue float64
	StringValue string
	BoolValue   bool
	StructValue *Struct
	ListValue   *ListValue
}

// ListValue represents google.protobuf.ListValue.
type ListValue struct {
	Values []*Value
}

// NewNullValue returns a null Value.
func NewNullValue() *Value { return &Value{Kind: ValueKindNull} }

// NewNumberValue returns a numeric Value.
func NewNumberValue(n float64) *Value { return &Value{Kind: ValueKindNumber, NumberValue: n} }

// NewStringValue returns a string Value.
func NewStringValue(s string) *Value { return &Value{Kind: ValueKindString, StringValue: s} }

// NewBoolValue returns a boolean Value.
func NewBoolValue(b bool) *Value { return &Value{Kind: ValueKindBool, BoolValue: b} }

// NewStructValue returns a struct Value.
func NewStructValue(s *Struct) *Value { return &Value{Kind: ValueKindStruct, StructValue: s} }

// NewListValue returns a list Value.
func NewListValue(l *ListValue) *Value { return &Value{Kind: ValueKindList, ListValue: l} }

// StructFromMap converts a Go map[string]any into a google.protobuf.Struct.
func StructFromMap(m map[string]any) (*Struct, error) {
	if m == nil {
		return nil, nil
	}
	s := &Struct{Fields: make(map[string]*Value, len(m))}
	for k, v := range m {
		val, err := ValueFromAny(v)
		if err != nil {
			return nil, fmt.Errorf("struct field %q: %w", k, err)
		}
		s.Fields[k] = val
	}
	return s, nil
}

// ValueFromAny converts a standard Go value (JSON-compatible) into a Value.
func ValueFromAny(v any) (*Value, error) {
	switch x := v.(type) {
	case nil:
		return NewNullValue(), nil
	case bool:
		return NewBoolValue(x), nil
	case int:
		return NewNumberValue(float64(x)), nil
	case int32:
		return NewNumberValue(float64(x)), nil
	case int64:
		return NewNumberValue(float64(x)), nil
	case uint:
		return NewNumberValue(float64(x)), nil
	case uint32:
		return NewNumberValue(float64(x)), nil
	case uint64:
		return NewNumberValue(float64(x)), nil
	case float32:
		return NewNumberValue(float64(x)), nil
	case float64:
		return NewNumberValue(x), nil
	case string:
		return NewStringValue(x), nil
	case []byte:
		return NewStringValue(string(x)), nil
	case *Struct:
		return NewStructValue(x), nil
	case *Value:
		return x, nil
	case *ListValue:
		return NewListValue(x), nil
	case map[string]any:
		st, err := StructFromMap(x)
		if err != nil {
			return nil, err
		}
		return NewStructValue(st), nil
	case []any:
		lv := &ListValue{Values: make([]*Value, len(x))}
		for i, elem := range x {
			val, err := ValueFromAny(elem)
			if err != nil {
				return nil, fmt.Errorf("list[%d]: %w", i, err)
			}
			lv.Values[i] = val
		}
		return NewListValue(lv), nil
	case []string:
		lv := &ListValue{Values: make([]*Value, len(x))}
		for i, elem := range x {
			lv.Values[i] = NewStringValue(elem)
		}
		return NewListValue(lv), nil
	default:
		return nil, fmt.Errorf("unsupported value type %T", v)
	}
}

// AsMap converts a Struct into a Go map[string]any.
func (s *Struct) AsMap() map[string]any {
	if s == nil {
		return nil
	}
	out := make(map[string]any, len(s.Fields))
	for k, v := range s.Fields {
		out[k] = v.AsAny()
	}
	return out
}

// AsAny converts a Value into a Go any value.
func (v *Value) AsAny() any {
	if v == nil {
		return nil
	}
	switch v.Kind {
	case ValueKindNull, ValueKindNone:
		return nil
	case ValueKindNumber:
		return v.NumberValue
	case ValueKindString:
		return v.StringValue
	case ValueKindBool:
		return v.BoolValue
	case ValueKindStruct:
		return v.StructValue.AsMap()
	case ValueKindList:
		if v.ListValue == nil {
			return []any{}
		}
		out := make([]any, len(v.ListValue.Values))
		for i, elem := range v.ListValue.Values {
			out[i] = elem.AsAny()
		}
		return out
	default:
		return nil
	}
}

func (s *Struct) MarshalPB() ([]byte, error) {
	if s == nil || len(s.Fields) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(s.Fields))
	for k := range s.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	e := NewEncoder()
	for _, k := range keys {
		entry := NewEncoder()
		entry.AppendStringAlways(1, k)
		if v := s.Fields[k]; v != nil {
			if err := entry.AppendMessage(2, v); err != nil {
				return nil, err
			}
		}
		e.AppendBytesAlways(1, entry.Bytes())
	}
	return e.Bytes(), nil
}

func (s *Struct) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			if wt != WireBytes {
				return ErrInvalidWireType
			}
			entryBytes, err := d.ReadBytesSlice()
			if err != nil {
				return err
			}
			var k string
			var v *Value
			ed := NewDecoder(entryBytes)
			for ed.More() {
				efn, ewt, err := ed.NextTag()
				if err != nil {
					return err
				}
				switch efn {
				case 1:
					k, err = ed.ReadString()
				case 2:
					v = &Value{}
					err = ed.ReadMessage(v)
				default:
					_, err = ed.Skip(efn, ewt)
				}
				if err != nil {
					return err
				}
			}
			if s.Fields == nil {
				s.Fields = make(map[string]*Value)
			}
			if v == nil {
				v = NewNullValue()
			}
			s.Fields[k] = v
		default:
			if _, err := d.Skip(fn, wt); err != nil {
				return err
			}
		}
	}
	return nil
}

func (v *Value) MarshalPB() ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	e := NewEncoder()
	switch v.Kind {
	case ValueKindNull:
		e.AppendInt32Always(1, 0)
	case ValueKindNumber:
		e.AppendFloat64Always(2, v.NumberValue)
	case ValueKindString:
		e.AppendStringAlways(3, v.StringValue)
	case ValueKindBool:
		e.AppendBoolAlways(4, v.BoolValue)
	case ValueKindStruct:
		st := v.StructValue
		if st == nil {
			st = &Struct{}
		}
		if err := e.AppendMessage(5, st); err != nil {
			return nil, err
		}
	case ValueKindList:
		lv := v.ListValue
		if lv == nil {
			lv = &ListValue{}
		}
		if err := e.AppendMessage(6, lv); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (v *Value) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			if _, err := d.ReadInt32(); err != nil {
				return err
			}
			v.Kind = ValueKindNull
		case 2:
			n, err := d.ReadFloat64()
			if err != nil {
				return err
			}
			v.Kind = ValueKindNumber
			v.NumberValue = n
		case 3:
			s, err := d.ReadString()
			if err != nil {
				return err
			}
			v.Kind = ValueKindString
			v.StringValue = s
		case 4:
			bv, err := d.ReadBool()
			if err != nil {
				return err
			}
			v.Kind = ValueKindBool
			v.BoolValue = bv
		case 5:
			st := &Struct{}
			if err := d.ReadMessage(st); err != nil {
				return err
			}
			v.Kind = ValueKindStruct
			v.StructValue = st
		case 6:
			lv := &ListValue{}
			if err := d.ReadMessage(lv); err != nil {
				return err
			}
			v.Kind = ValueKindList
			v.ListValue = lv
		default:
			if _, err := d.Skip(fn, wt); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l *ListValue) MarshalPB() ([]byte, error) {
	if l == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, v := range l.Values {
		if v == nil {
			v = NewNullValue()
		}
		if err := e.AppendMessage(1, v); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (l *ListValue) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			v := &Value{}
			if err := d.ReadMessage(v); err != nil {
				return err
			}
			l.Values = append(l.Values, v)
		default:
			if _, err := d.Skip(fn, wt); err != nil {
				return err
			}
		}
	}
	return nil
}

// RobinStruct represents ROBINTypesStruct (repeated ROBINTypesField fields = 1).
type RobinStruct struct {
	Fields []*RobinField
}

// RobinField represents ROBINTypesField (name = 1, value = 2).
type RobinField struct {
	Name  string
	Value *RobinValue
}

// RobinListValue represents ROBINTypesListValue (repeated ROBINTypesValue values = 1).
type RobinListValue struct {
	Values []*RobinValue
}

// RobinValue represents ROBINTypesValue.
type RobinValue struct {
	Kind         ValueKind
	NumberValue  float64
	StringValue  string
	BoolValue    bool
	StructValue  *RobinStruct
	ListValue    *RobinListValue
	WillContinue bool
	Unknown      []byte
}

// RobinStructFromMap converts a map[string]any into a ROBINTypesStruct.
func RobinStructFromMap(m map[string]any) (*RobinStruct, error) {
	if m == nil {
		return nil, nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	rs := &RobinStruct{Fields: make([]*RobinField, 0, len(keys))}
	for _, k := range keys {
		val, err := RobinValueFromAny(m[k])
		if err != nil {
			return nil, fmt.Errorf("robin struct field %q: %w", k, err)
		}
		rs.Fields = append(rs.Fields, &RobinField{Name: k, Value: val})
	}
	return rs, nil
}

// RobinValueFromAny converts a Go value into a ROBINTypesValue.
func RobinValueFromAny(v any) (*RobinValue, error) {
	switch x := v.(type) {
	case nil:
		return &RobinValue{Kind: ValueKindNull}, nil
	case bool:
		return &RobinValue{Kind: ValueKindBool, BoolValue: x}, nil
	case int:
		return &RobinValue{Kind: ValueKindNumber, NumberValue: float64(x)}, nil
	case int32:
		return &RobinValue{Kind: ValueKindNumber, NumberValue: float64(x)}, nil
	case int64:
		return &RobinValue{Kind: ValueKindNumber, NumberValue: float64(x)}, nil
	case float32:
		return &RobinValue{Kind: ValueKindNumber, NumberValue: float64(x)}, nil
	case float64:
		return &RobinValue{Kind: ValueKindNumber, NumberValue: x}, nil
	case string:
		return &RobinValue{Kind: ValueKindString, StringValue: x}, nil
	case map[string]any:
		st, err := RobinStructFromMap(x)
		if err != nil {
			return nil, err
		}
		return &RobinValue{Kind: ValueKindStruct, StructValue: st}, nil
	case []any:
		lv := &RobinListValue{Values: make([]*RobinValue, len(x))}
		for i, elem := range x {
			val, err := RobinValueFromAny(elem)
			if err != nil {
				return nil, err
			}
			lv.Values[i] = val
		}
		return &RobinValue{Kind: ValueKindList, ListValue: lv}, nil
	case []string:
		lv := &RobinListValue{Values: make([]*RobinValue, len(x))}
		for i, elem := range x {
			lv.Values[i] = &RobinValue{Kind: ValueKindString, StringValue: elem}
		}
		return &RobinValue{Kind: ValueKindList, ListValue: lv}, nil
	default:
		return nil, fmt.Errorf("unsupported robin value type %T", v)
	}
}

// AsMap converts a RobinStruct into map[string]any.
func (s *RobinStruct) AsMap() map[string]any {
	if s == nil {
		return nil
	}
	out := make(map[string]any, len(s.Fields))
	for _, f := range s.Fields {
		if f != nil {
			out[f.Name] = f.Value.AsAny()
		}
	}
	return out
}

// AsAny converts a RobinValue into a Go any value.
func (v *RobinValue) AsAny() any {
	if v == nil {
		return nil
	}
	switch v.Kind {
	case ValueKindNull, ValueKindNone:
		return nil
	case ValueKindNumber:
		return v.NumberValue
	case ValueKindString:
		return v.StringValue
	case ValueKindBool:
		return v.BoolValue
	case ValueKindStruct:
		return v.StructValue.AsMap()
	case ValueKindList:
		if v.ListValue == nil {
			return []any{}
		}
		out := make([]any, len(v.ListValue.Values))
		for i, elem := range v.ListValue.Values {
			out[i] = elem.AsAny()
		}
		return out
	default:
		return nil
	}
}

func (s *RobinStruct) MarshalPB() ([]byte, error) {
	if s == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, f := range s.Fields {
		if f != nil {
			if err := e.AppendMessage(1, f); err != nil {
				return nil, err
			}
		}
	}
	return e.Bytes(), nil
}

func (s *RobinStruct) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			f := &RobinField{}
			if err := d.ReadMessage(f); err != nil {
				return err
			}
			s.Fields = append(s.Fields, f)
		default:
			if _, err := d.Skip(fn, wt); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *RobinField) MarshalPB() ([]byte, error) {
	if f == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, f.Name)
	if f.Value != nil {
		if err := e.AppendMessage(2, f.Value); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

func (f *RobinField) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			f.Name, err = d.ReadString()
		case 2:
			f.Value = &RobinValue{}
			err = d.ReadMessage(f.Value)
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (l *RobinListValue) MarshalPB() ([]byte, error) {
	if l == nil {
		return nil, nil
	}
	e := NewEncoder()
	for _, v := range l.Values {
		if v != nil {
			if err := e.AppendMessage(1, v); err != nil {
				return nil, err
			}
		}
	}
	return e.Bytes(), nil
}

func (l *RobinListValue) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			v := &RobinValue{}
			if err := d.ReadMessage(v); err != nil {
				return err
			}
			l.Values = append(l.Values, v)
		default:
			if _, err := d.Skip(fn, wt); err != nil {
				return err
			}
		}
	}
	return nil
}

func (v *RobinValue) MarshalPB() ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	e := NewEncoder()
	switch v.Kind {
	case ValueKindNull:
		e.AppendInt32Always(1, 0)
	case ValueKindNumber:
		e.AppendFloat64Always(2, v.NumberValue)
	case ValueKindString:
		e.AppendStringAlways(3, v.StringValue)
	case ValueKindBool:
		e.AppendBoolAlways(4, v.BoolValue)
	case ValueKindStruct:
		st := v.StructValue
		if st == nil {
			st = &RobinStruct{}
		}
		if err := e.AppendMessage(5, st); err != nil {
			return nil, err
		}
	case ValueKindList:
		lv := v.ListValue
		if lv == nil {
			lv = &RobinListValue{}
		}
		if err := e.AppendMessage(6, lv); err != nil {
			return nil, err
		}
	}
	e.AppendBool(10, v.WillContinue)
	e.AppendRaw(v.Unknown)
	return e.Bytes(), nil
}

func (v *RobinValue) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			if _, err := d.ReadInt32(); err != nil {
				return err
			}
			v.Kind = ValueKindNull
		case 2:
			n, err := d.ReadFloat64()
			if err != nil {
				return err
			}
			v.Kind = ValueKindNumber
			v.NumberValue = n
		case 3:
			s, err := d.ReadString()
			if err != nil {
				return err
			}
			v.Kind = ValueKindString
			v.StringValue = s
		case 4:
			bv, err := d.ReadBool()
			if err != nil {
				return err
			}
			v.Kind = ValueKindBool
			v.BoolValue = bv
		case 5:
			st := &RobinStruct{}
			if err := d.ReadMessage(st); err != nil {
				return err
			}
			v.Kind = ValueKindStruct
			v.StructValue = st
		case 6:
			lv := &RobinListValue{}
			if err := d.ReadMessage(lv); err != nil {
				return err
			}
			v.Kind = ValueKindList
			v.ListValue = lv
		case 10:
			v.WillContinue, err = d.ReadBool()
			if err != nil {
				return err
			}
		default:
			raw, err := d.Skip(fn, wt)
			if err != nil {
				return err
			}
			v.Unknown = append(v.Unknown, raw...)
		}
	}
	return nil
}

// Date represents google.type.Date (GTPDate).
type Date struct {
	Year  int32
	Month int32
	Day   int32
}

func (m *Date) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder(12)
	e.AppendInt32(1, m.Year)
	e.AppendInt32(2, m.Month)
	e.AppendInt32(3, m.Day)
	return e.Bytes(), nil
}

func (m *Date) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Year, err = d.ReadInt32()
		case 2:
			m.Month, err = d.ReadInt32()
		case 3:
			m.Day, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// TimeOfDay represents google.type.TimeOfDay (GTPTimeOfDay).
type TimeOfDay struct {
	Hours   int32
	Minutes int32
	Seconds int32
	Nanos   int32
}

func (m *TimeOfDay) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder(16)
	e.AppendInt32(1, m.Hours)
	e.AppendInt32(2, m.Minutes)
	e.AppendInt32(3, m.Seconds)
	e.AppendInt32(4, m.Nanos)
	return e.Bytes(), nil
}

func (m *TimeOfDay) UnmarshalPB(b []byte) error {
	d := NewDecoder(b)
	for d.More() {
		fn, wt, err := d.NextTag()
		if err != nil {
			return err
		}
		switch fn {
		case 1:
			m.Hours, err = d.ReadInt32()
		case 2:
			m.Minutes, err = d.ReadInt32()
		case 3:
			m.Seconds, err = d.ReadInt32()
		case 4:
			m.Nanos, err = d.ReadInt32()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// TimeZone represents google.type.TimeZone (GTPTimeZone).
type TimeZone struct {
	ID      string
	Version string
}

func (m *TimeZone) MarshalPB() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	e := NewEncoder()
	e.AppendString(1, m.ID)
	e.AppendString(2, m.Version)
	return e.Bytes(), nil
}

func (m *TimeZone) UnmarshalPB(b []byte) error {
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
			m.Version, err = d.ReadString()
		default:
			_, err = d.Skip(fn, wt)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
