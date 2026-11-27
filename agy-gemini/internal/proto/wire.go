package proto

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// WireType represents a protobuf wire encoding type.
type WireType uint8

const (
	WireVarint     WireType = 0
	WireFixed64    WireType = 1
	WireBytes      WireType = 2
	WireStartGroup WireType = 3
	WireEndGroup   WireType = 4
	WireFixed32    WireType = 5
)

var (
	ErrTruncated       = errors.New("proto: truncated input")
	ErrVarintOverflow  = errors.New("proto: varint overflow")
	ErrInvalidWireType = errors.New("proto: invalid wire type")
	ErrInvalidFieldNum = errors.New("proto: invalid field number")
	ErrInvalidLength   = errors.New("proto: invalid length-delimited size")
	ErrGroupDepth      = errors.New("proto: group nesting depth exceeded")
	ErrUnexpectedEOF   = errors.New("proto: unexpected end of group")
)

const maxGroupDepth = 64

// Message is implemented by all protobuf message types in this package.
type Message interface {
	MarshalPB() ([]byte, error)
	UnmarshalPB([]byte) error
}

// Marshal encodes msg into protobuf wire bytes.
func Marshal(msg Message) ([]byte, error) {
	if msg == nil {
		return nil, nil
	}
	return msg.MarshalPB()
}

// Unmarshal decodes protobuf wire bytes into msg.
func Unmarshal(b []byte, msg Message) error {
	if msg == nil {
		return errors.New("proto: cannot unmarshal into nil message")
	}
	return msg.UnmarshalPB(b)
}

// EncodeZigZag32 encodes a signed 32-bit integer using protobuf zig-zag encoding.
func EncodeZigZag32(v int32) uint32 {
	return uint32((v << 1) ^ (v >> 31))
}

// DecodeZigZag32 decodes a zig-zag encoded unsigned 32-bit integer.
func DecodeZigZag32(v uint32) int32 {
	return int32((v >> 1) ^ uint32(-int32(v&1)))
}

// EncodeZigZag64 encodes a signed 64-bit integer using protobuf zig-zag encoding.
func EncodeZigZag64(v int64) uint64 {
	return uint64((v << 1) ^ (v >> 63))
}

// DecodeZigZag64 decodes a zig-zag encoded unsigned 64-bit integer.
func DecodeZigZag64(v uint64) int64 {
	return int64((v >> 1) ^ uint64(-int64(v&1)))
}

// AppendRawVarint appends an unsigned base-128 varint to b.
func AppendRawVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

// ConsumeVarint decodes a varint from b, returning the value and bytes consumed.
func ConsumeVarint(b []byte) (uint64, int, error) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		c := b[i]
		if i == 9 && c > 1 {
			return 0, 0, ErrVarintOverflow
		}
		v |= uint64(c&0x7f) << (7 * uint(i))
		if c < 0x80 {
			return v, i + 1, nil
		}
	}
	if len(b) >= 10 {
		return 0, 0, ErrVarintOverflow
	}
	return 0, 0, ErrTruncated
}

// Encoder incrementally builds a protobuf wire message.
type Encoder struct {
	buf []byte
}

// NewEncoder returns an Encoder with optional initial capacity.
func NewEncoder(capHint ...int) *Encoder {
	if len(capHint) > 0 && capHint[0] > 0 {
		return &Encoder{buf: make([]byte, 0, capHint[0])}
	}
	return &Encoder{}
}

// Bytes returns the encoded protobuf wire bytes.
func (e *Encoder) Bytes() []byte {
	return e.buf
}

// Reset clears the internal buffer while retaining capacity.
func (e *Encoder) Reset() {
	e.buf = e.buf[:0]
}

// AppendTag appends a field number + wire type tag.
func (e *Encoder) AppendTag(fieldNum int32, wt WireType) {
	e.buf = AppendRawVarint(e.buf, (uint64(fieldNum)<<3)|uint64(wt))
}

// AppendVarintAlways appends a varint field regardless of whether v == 0.
func (e *Encoder) AppendVarintAlways(fieldNum int32, v uint64) {
	e.AppendTag(fieldNum, WireVarint)
	e.buf = AppendRawVarint(e.buf, v)
}

// AppendVarint appends a non-zero varint field.
func (e *Encoder) AppendVarint(fieldNum int32, v uint64) {
	if v == 0 {
		return
	}
	e.AppendVarintAlways(fieldNum, v)
}

// AppendBool appends a boolean field when true.
func (e *Encoder) AppendBool(fieldNum int32, v bool) {
	if !v {
		return
	}
	e.AppendVarintAlways(fieldNum, 1)
}

// AppendBoolAlways appends a boolean field even when false (for oneofs/explicit presence).
func (e *Encoder) AppendBoolAlways(fieldNum int32, v bool) {
	if v {
		e.AppendVarintAlways(fieldNum, 1)
	} else {
		e.AppendVarintAlways(fieldNum, 0)
	}
}

// AppendInt32 appends a non-zero int32 field (sign-extended to 64-bit varint per protobuf spec).
func (e *Encoder) AppendInt32(fieldNum int32, v int32) {
	if v == 0 {
		return
	}
	e.AppendVarintAlways(fieldNum, uint64(int64(v)))
}

// AppendInt32Always appends an int32 field even when 0.
func (e *Encoder) AppendInt32Always(fieldNum int32, v int32) {
	e.AppendVarintAlways(fieldNum, uint64(int64(v)))
}

// AppendInt64 appends a non-zero int64 field.
func (e *Encoder) AppendInt64(fieldNum int32, v int64) {
	if v == 0 {
		return
	}
	e.AppendVarintAlways(fieldNum, uint64(v))
}

// AppendInt64Always appends an int64 field even when 0.
func (e *Encoder) AppendInt64Always(fieldNum int32, v int64) {
	e.AppendVarintAlways(fieldNum, uint64(v))
}

// AppendUint32 appends a non-zero uint32 field.
func (e *Encoder) AppendUint32(fieldNum int32, v uint32) {
	if v == 0 {
		return
	}
	e.AppendVarintAlways(fieldNum, uint64(v))
}

// AppendUint64 appends a non-zero uint64 field.
func (e *Encoder) AppendUint64(fieldNum int32, v uint64) {
	if v == 0 {
		return
	}
	e.AppendVarintAlways(fieldNum, v)
}

// AppendSInt32 appends a non-zero zig-zag sint32 field.
func (e *Encoder) AppendSInt32(fieldNum int32, v int32) {
	if v == 0 {
		return
	}
	e.AppendVarintAlways(fieldNum, uint64(EncodeZigZag32(v)))
}

// AppendSInt64 appends a non-zero zig-zag sint64 field.
func (e *Encoder) AppendSInt64(fieldNum int32, v int64) {
	if v == 0 {
		return
	}
	e.AppendVarintAlways(fieldNum, EncodeZigZag64(v))
}

// AppendFixed32Always appends a 32-bit little-endian fixed field.
func (e *Encoder) AppendFixed32Always(fieldNum int32, v uint32) {
	e.AppendTag(fieldNum, WireFixed32)
	e.buf = binary.LittleEndian.AppendUint32(e.buf, v)
}

// AppendFixed32 appends a non-zero fixed32 field.
func (e *Encoder) AppendFixed32(fieldNum int32, v uint32) {
	if v == 0 {
		return
	}
	e.AppendFixed32Always(fieldNum, v)
}

// AppendSFixed32 appends a non-zero sfixed32 field.
func (e *Encoder) AppendSFixed32(fieldNum int32, v int32) {
	if v == 0 {
		return
	}
	e.AppendFixed32Always(fieldNum, uint32(v))
}

// AppendFloat32 appends a non-zero float32 field.
func (e *Encoder) AppendFloat32(fieldNum int32, v float32) {
	if v == 0 {
		return
	}
	e.AppendFixed32Always(fieldNum, math.Float32bits(v))
}

// AppendFloat32Always appends a float32 field even when 0.
func (e *Encoder) AppendFloat32Always(fieldNum int32, v float32) {
	e.AppendFixed32Always(fieldNum, math.Float32bits(v))
}

// AppendFixed64Always appends a 64-bit little-endian fixed field.
func (e *Encoder) AppendFixed64Always(fieldNum int32, v uint64) {
	e.AppendTag(fieldNum, WireFixed64)
	e.buf = binary.LittleEndian.AppendUint64(e.buf, v)
}

// AppendFixed64 appends a non-zero fixed64 field.
func (e *Encoder) AppendFixed64(fieldNum int32, v uint64) {
	if v == 0 {
		return
	}
	e.AppendFixed64Always(fieldNum, v)
}

// AppendSFixed64 appends a non-zero sfixed64 field.
func (e *Encoder) AppendSFixed64(fieldNum int32, v int64) {
	if v == 0 {
		return
	}
	e.AppendFixed64Always(fieldNum, uint64(v))
}

// AppendFloat64 appends a non-zero float64 field.
func (e *Encoder) AppendFloat64(fieldNum int32, v float64) {
	if v == 0 {
		return
	}
	e.AppendFixed64Always(fieldNum, math.Float64bits(v))
}

// AppendFloat64Always appends a float64 field even when 0.
func (e *Encoder) AppendFloat64Always(fieldNum int32, v float64) {
	e.AppendFixed64Always(fieldNum, math.Float64bits(v))
}

// AppendBytesAlways appends a length-delimited bytes field even when empty.
func (e *Encoder) AppendBytesAlways(fieldNum int32, b []byte) {
	e.AppendTag(fieldNum, WireBytes)
	e.buf = AppendRawVarint(e.buf, uint64(len(b)))
	e.buf = append(e.buf, b...)
}

// AppendBytes appends a non-empty length-delimited bytes field.
func (e *Encoder) AppendBytes(fieldNum int32, b []byte) {
	if len(b) == 0 {
		return
	}
	e.AppendBytesAlways(fieldNum, b)
}

// AppendStringAlways appends a string field even when empty.
func (e *Encoder) AppendStringAlways(fieldNum int32, s string) {
	e.AppendTag(fieldNum, WireBytes)
	e.buf = AppendRawVarint(e.buf, uint64(len(s)))
	e.buf = append(e.buf, s...)
}

// AppendString appends a non-empty string field.
func (e *Encoder) AppendString(fieldNum int32, s string) {
	if s == "" {
		return
	}
	e.AppendStringAlways(fieldNum, s)
}

// AppendMessage marshals m and appends it as a length-delimited submessage.
// A nil concrete pointer (when passed as nil Message) is skipped.
func (e *Encoder) AppendMessage(fieldNum int32, m Message) error {
	if m == nil {
		return nil
	}
	b, err := m.MarshalPB()
	if err != nil {
		return fmt.Errorf("field %d: %w", fieldNum, err)
	}
	e.AppendBytesAlways(fieldNum, b)
	return nil
}

// AppendPackedInt32 appends a packed repeated int32/enum field.
func (e *Encoder) AppendPackedInt32(fieldNum int32, vals []int32) {
	if len(vals) == 0 {
		return
	}
	var p []byte
	for _, v := range vals {
		p = AppendRawVarint(p, uint64(int64(v)))
	}
	e.AppendBytesAlways(fieldNum, p)
}

// AppendPackedInt64 appends a packed repeated int64 field.
func (e *Encoder) AppendPackedInt64(fieldNum int32, vals []int64) {
	if len(vals) == 0 {
		return
	}
	var p []byte
	for _, v := range vals {
		p = AppendRawVarint(p, uint64(v))
	}
	e.AppendBytesAlways(fieldNum, p)
}

// AppendPackedUint32 appends a packed repeated uint32 field.
func (e *Encoder) AppendPackedUint32(fieldNum int32, vals []uint32) {
	if len(vals) == 0 {
		return
	}
	var p []byte
	for _, v := range vals {
		p = AppendRawVarint(p, uint64(v))
	}
	e.AppendBytesAlways(fieldNum, p)
}

// AppendPackedUint64 appends a packed repeated uint64 field.
func (e *Encoder) AppendPackedUint64(fieldNum int32, vals []uint64) {
	if len(vals) == 0 {
		return
	}
	var p []byte
	for _, v := range vals {
		p = AppendRawVarint(p, v)
	}
	e.AppendBytesAlways(fieldNum, p)
}

// AppendPackedSInt32 appends a packed repeated sint32 field.
func (e *Encoder) AppendPackedSInt32(fieldNum int32, vals []int32) {
	if len(vals) == 0 {
		return
	}
	var p []byte
	for _, v := range vals {
		p = AppendRawVarint(p, uint64(EncodeZigZag32(v)))
	}
	e.AppendBytesAlways(fieldNum, p)
}

// AppendPackedSInt64 appends a packed repeated sint64 field.
func (e *Encoder) AppendPackedSInt64(fieldNum int32, vals []int64) {
	if len(vals) == 0 {
		return
	}
	var p []byte
	for _, v := range vals {
		p = AppendRawVarint(p, EncodeZigZag64(v))
	}
	e.AppendBytesAlways(fieldNum, p)
}

// AppendPackedFixed32 appends a packed repeated fixed32 field.
func (e *Encoder) AppendPackedFixed32(fieldNum int32, vals []uint32) {
	if len(vals) == 0 {
		return
	}
	p := make([]byte, 0, len(vals)*4)
	for _, v := range vals {
		p = binary.LittleEndian.AppendUint32(p, v)
	}
	e.AppendBytesAlways(fieldNum, p)
}

// AppendPackedFixed64 appends a packed repeated fixed64 field.
func (e *Encoder) AppendPackedFixed64(fieldNum int32, vals []uint64) {
	if len(vals) == 0 {
		return
	}
	p := make([]byte, 0, len(vals)*8)
	for _, v := range vals {
		p = binary.LittleEndian.AppendUint64(p, v)
	}
	e.AppendBytesAlways(fieldNum, p)
}

// AppendPackedBool appends a packed repeated bool field.
func (e *Encoder) AppendPackedBool(fieldNum int32, vals []bool) {
	if len(vals) == 0 {
		return
	}
	p := make([]byte, len(vals))
	for i, v := range vals {
		if v {
			p[i] = 1
		}
	}
	e.AppendBytesAlways(fieldNum, p)
}

// AppendRaw appends already-encoded raw wire bytes (e.g., preserved unknown fields).
func (e *Encoder) AppendRaw(raw []byte) {
	if len(raw) == 0 {
		return
	}
	e.buf = append(e.buf, raw...)
}

// Decoder reads protobuf wire fields sequentially.
type Decoder struct {
	buf []byte
	pos int
}

// NewDecoder creates a Decoder over b.
func NewDecoder(b []byte) *Decoder {
	return &Decoder{buf: b}
}

// More reports whether unread bytes remain.
func (d *Decoder) More() bool {
	return d.pos < len(d.buf)
}

// Remaining returns the number of unread bytes.
func (d *Decoder) Remaining() int {
	return len(d.buf) - d.pos
}

// NextTag reads the next field tag and returns (fieldNumber, wireType).
func (d *Decoder) NextTag() (int32, WireType, error) {
	tag, err := d.ReadVarint()
	if err != nil {
		return 0, 0, err
	}
	wt := WireType(tag & 0x7)
	num := tag >> 3
	if num == 0 || num > (1<<29)-1 {
		return 0, 0, ErrInvalidFieldNum
	}
	if wt > WireFixed32 {
		return 0, 0, ErrInvalidWireType
	}
	return int32(num), wt, nil
}

// ReadVarint decodes a varint from the current position.
func (d *Decoder) ReadVarint() (uint64, error) {
	v, n, err := ConsumeVarint(d.buf[d.pos:])
	if err != nil {
		return 0, err
	}
	d.pos += n
	return v, nil
}

func (d *Decoder) ReadBool() (bool, error) {
	v, err := d.ReadVarint()
	if err != nil {
		return false, err
	}
	return v != 0, nil
}

func (d *Decoder) ReadInt32() (int32, error) {
	v, err := d.ReadVarint()
	if err != nil {
		return 0, err
	}
	return int32(v), nil
}

func (d *Decoder) ReadInt64() (int64, error) {
	v, err := d.ReadVarint()
	if err != nil {
		return 0, err
	}
	return int64(v), nil
}

func (d *Decoder) ReadUint32() (uint32, error) {
	v, err := d.ReadVarint()
	if err != nil {
		return 0, err
	}
	return uint32(v), nil
}

func (d *Decoder) ReadUint64() (uint64, error) {
	return d.ReadVarint()
}

func (d *Decoder) ReadSInt32() (int32, error) {
	v, err := d.ReadVarint()
	if err != nil {
		return 0, err
	}
	return DecodeZigZag32(uint32(v)), nil
}

func (d *Decoder) ReadSInt64() (int64, error) {
	v, err := d.ReadVarint()
	if err != nil {
		return 0, err
	}
	return DecodeZigZag64(v), nil
}

func (d *Decoder) ReadFixed32() (uint32, error) {
	if d.pos+4 > len(d.buf) {
		return 0, ErrTruncated
	}
	v := binary.LittleEndian.Uint32(d.buf[d.pos : d.pos+4])
	d.pos += 4
	return v, nil
}

func (d *Decoder) ReadSFixed32() (int32, error) {
	v, err := d.ReadFixed32()
	return int32(v), err
}

func (d *Decoder) ReadFloat32() (float32, error) {
	v, err := d.ReadFixed32()
	return math.Float32frombits(v), err
}

func (d *Decoder) ReadFixed64() (uint64, error) {
	if d.pos+8 > len(d.buf) {
		return 0, ErrTruncated
	}
	v := binary.LittleEndian.Uint64(d.buf[d.pos : d.pos+8])
	d.pos += 8
	return v, nil
}

func (d *Decoder) ReadSFixed64() (int64, error) {
	v, err := d.ReadFixed64()
	return int64(v), err
}

func (d *Decoder) ReadFloat64() (float64, error) {
	v, err := d.ReadFixed64()
	return math.Float64frombits(v), err
}

// ReadBytesSlice returns a sub-slice referencing the underlying buffer without copying.
func (d *Decoder) ReadBytesSlice() ([]byte, error) {
	n, err := d.ReadVarint()
	if err != nil {
		return nil, err
	}
	if n > uint64(len(d.buf)-d.pos) {
		return nil, ErrInvalidLength
	}
	s := d.buf[d.pos : d.pos+int(n)]
	d.pos += int(n)
	return s, nil
}

// ReadBytes returns an owned copy of the length-delimited bytes.
func (d *Decoder) ReadBytes() ([]byte, error) {
	s, err := d.ReadBytesSlice()
	if err != nil {
		return nil, err
	}
	cp := make([]byte, len(s))
	copy(cp, s)
	return cp, nil
}

// ReadString reads a length-delimited UTF-8 string.
func (d *Decoder) ReadString() (string, error) {
	s, err := d.ReadBytesSlice()
	if err != nil {
		return "", err
	}
	return string(s), nil
}

// ReadMessage reads a length-delimited submessage and unmarshals it into m.
func (d *Decoder) ReadMessage(m Message) error {
	s, err := d.ReadBytesSlice()
	if err != nil {
		return err
	}
	return m.UnmarshalPB(s)
}

// ReadPackedInt32 decodes either a packed (WireBytes) or unpacked (WireVarint) repeated int32/enum field.
func (d *Decoder) ReadPackedInt32(wt WireType) ([]int32, error) {
	if wt == WireVarint {
		v, err := d.ReadInt32()
		if err != nil {
			return nil, err
		}
		return []int32{v}, nil
	}
	if wt != WireBytes {
		return nil, ErrInvalidWireType
	}
	s, err := d.ReadBytesSlice()
	if err != nil {
		return nil, err
	}
	sub := NewDecoder(s)
	var out []int32
	for sub.More() {
		v, err := sub.ReadInt32()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ReadPackedInt64 decodes either a packed or unpacked repeated int64 field.
func (d *Decoder) ReadPackedInt64(wt WireType) ([]int64, error) {
	if wt == WireVarint {
		v, err := d.ReadInt64()
		if err != nil {
			return nil, err
		}
		return []int64{v}, nil
	}
	if wt != WireBytes {
		return nil, ErrInvalidWireType
	}
	s, err := d.ReadBytesSlice()
	if err != nil {
		return nil, err
	}
	sub := NewDecoder(s)
	var out []int64
	for sub.More() {
		v, err := sub.ReadInt64()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ReadPackedUint32 decodes either a packed or unpacked repeated uint32 field.
func (d *Decoder) ReadPackedUint32(wt WireType) ([]uint32, error) {
	if wt == WireVarint {
		v, err := d.ReadUint32()
		if err != nil {
			return nil, err
		}
		return []uint32{v}, nil
	}
	if wt != WireBytes {
		return nil, ErrInvalidWireType
	}
	s, err := d.ReadBytesSlice()
	if err != nil {
		return nil, err
	}
	sub := NewDecoder(s)
	var out []uint32
	for sub.More() {
		v, err := sub.ReadUint32()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ReadPackedUint64 decodes either a packed or unpacked repeated uint64 field.
func (d *Decoder) ReadPackedUint64(wt WireType) ([]uint64, error) {
	if wt == WireVarint {
		v, err := d.ReadUint64()
		if err != nil {
			return nil, err
		}
		return []uint64{v}, nil
	}
	if wt != WireBytes {
		return nil, ErrInvalidWireType
	}
	s, err := d.ReadBytesSlice()
	if err != nil {
		return nil, err
	}
	sub := NewDecoder(s)
	var out []uint64
	for sub.More() {
		v, err := sub.ReadUint64()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ReadPackedSInt32 decodes either a packed or unpacked repeated sint32 field.
func (d *Decoder) ReadPackedSInt32(wt WireType) ([]int32, error) {
	if wt == WireVarint {
		v, err := d.ReadSInt32()
		if err != nil {
			return nil, err
		}
		return []int32{v}, nil
	}
	if wt != WireBytes {
		return nil, ErrInvalidWireType
	}
	s, err := d.ReadBytesSlice()
	if err != nil {
		return nil, err
	}
	sub := NewDecoder(s)
	var out []int32
	for sub.More() {
		v, err := sub.ReadSInt32()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ReadPackedSInt64 decodes either a packed or unpacked repeated sint64 field.
func (d *Decoder) ReadPackedSInt64(wt WireType) ([]int64, error) {
	if wt == WireVarint {
		v, err := d.ReadSInt64()
		if err != nil {
			return nil, err
		}
		return []int64{v}, nil
	}
	if wt != WireBytes {
		return nil, ErrInvalidWireType
	}
	s, err := d.ReadBytesSlice()
	if err != nil {
		return nil, err
	}
	sub := NewDecoder(s)
	var out []int64
	for sub.More() {
		v, err := sub.ReadSInt64()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ReadPackedFixed32 decodes either a packed or unpacked repeated fixed32 field.
func (d *Decoder) ReadPackedFixed32(wt WireType) ([]uint32, error) {
	if wt == WireFixed32 {
		v, err := d.ReadFixed32()
		if err != nil {
			return nil, err
		}
		return []uint32{v}, nil
	}
	if wt != WireBytes {
		return nil, ErrInvalidWireType
	}
	s, err := d.ReadBytesSlice()
	if err != nil {
		return nil, err
	}
	if len(s)%4 != 0 {
		return nil, ErrTruncated
	}
	out := make([]uint32, len(s)/4)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(s[i*4 : i*4+4])
	}
	return out, nil
}

// ReadPackedFixed64 decodes either a packed or unpacked repeated fixed64 field.
func (d *Decoder) ReadPackedFixed64(wt WireType) ([]uint64, error) {
	if wt == WireFixed64 {
		v, err := d.ReadFixed64()
		if err != nil {
			return nil, err
		}
		return []uint64{v}, nil
	}
	if wt != WireBytes {
		return nil, ErrInvalidWireType
	}
	s, err := d.ReadBytesSlice()
	if err != nil {
		return nil, err
	}
	if len(s)%8 != 0 {
		return nil, ErrTruncated
	}
	out := make([]uint64, len(s)/8)
	for i := range out {
		out[i] = binary.LittleEndian.Uint64(s[i*8 : i*8+8])
	}
	return out, nil
}

// ReadPackedBool decodes either a packed or unpacked repeated bool field.
func (d *Decoder) ReadPackedBool(wt WireType) ([]bool, error) {
	if wt == WireVarint {
		v, err := d.ReadBool()
		if err != nil {
			return nil, err
		}
		return []bool{v}, nil
	}
	if wt != WireBytes {
		return nil, ErrInvalidWireType
	}
	s, err := d.ReadBytesSlice()
	if err != nil {
		return nil, err
	}
	sub := NewDecoder(s)
	var out []bool
	for sub.More() {
		v, err := sub.ReadBool()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// Skip advances past an unknown field and returns its full wire encoding (including tag).
func (d *Decoder) Skip(fieldNum int32, wt WireType) ([]byte, error) {
	return d.skipDepth(fieldNum, wt, 0)
}

func (d *Decoder) skipDepth(fieldNum int32, wt WireType, depth int) ([]byte, error) {
	if depth > maxGroupDepth {
		return nil, ErrGroupDepth
	}
	start := d.pos
	switch wt {
	case WireVarint:
		if _, err := d.ReadVarint(); err != nil {
			return nil, err
		}
	case WireFixed64:
		if _, err := d.ReadFixed64(); err != nil {
			return nil, err
		}
	case WireBytes:
		if _, err := d.ReadBytesSlice(); err != nil {
			return nil, err
		}
	case WireFixed32:
		if _, err := d.ReadFixed32(); err != nil {
			return nil, err
		}
	case WireStartGroup:
		for {
			if !d.More() {
				return nil, ErrUnexpectedEOF
			}
			fn, nwt, err := d.NextTag()
			if err != nil {
				return nil, err
			}
			if nwt == WireEndGroup {
				if fn != fieldNum {
					return nil, ErrUnexpectedEOF
				}
				break
			}
			if _, err := d.skipDepth(fn, nwt, depth+1); err != nil {
				return nil, err
			}
		}
	default:
		return nil, ErrInvalidWireType
	}
	var out []byte
	out = AppendRawVarint(out, (uint64(fieldNum)<<3)|uint64(wt))
	out = append(out, d.buf[start:d.pos]...)
	return out, nil
}
