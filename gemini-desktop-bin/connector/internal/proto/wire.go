// Package proto implements zero-dependency protobuf binary wire encoding,
// well-known types (google.protobuf.Struct, beyond.Struct), and Gemini Robin
// Connector RPC message serialization.
package proto

import (
	"encoding/binary"
	"errors"
	"math"
	"math/bits"
	"strings"
	"unicode/utf8"
)

// WireType represents the 3-bit protobuf wire type.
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
	ErrTruncated       = errors.New("proto: truncated wire data")
	ErrVarintOverflow  = errors.New("proto: varint overflow (>10 bytes)")
	ErrInvalidFieldNum = errors.New("proto: invalid field number")
	ErrInvalidWireType = errors.New("proto: invalid wire type")
	ErrInvalidLength   = errors.New("proto: negative or out-of-bounds length")
	ErrUnexpectedEOF   = errors.New("proto: unexpected EOF inside group or message")
	ErrGroupDepth      = errors.New("proto: group nesting depth exceeded")
)

const maxGroupDepth = 100

// Message is implemented by hand-written protobuf message structs.
type Message interface {
	MarshalPB() ([]byte, error)
	UnmarshalPB([]byte) error
}

// Marshal encodes m into protobuf wire bytes.
func Marshal(m Message) ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	return m.MarshalPB()
}

// Unmarshal clears/populates m from protobuf wire bytes.
func Unmarshal(b []byte, m Message) error {
	return m.UnmarshalPB(b)
}

// EncodeZigZag32 converts a signed int32 to unsigned sint32 wire representation.
func EncodeZigZag32(v int32) uint32 {
	return uint32((v << 1) ^ (v >> 31))
}

// DecodeZigZag32 converts an unsigned sint32 wire representation back to int32.
func DecodeZigZag32(v uint32) int32 {
	return int32((v >> 1) ^ -(v & 1))
}

// EncodeZigZag64 converts a signed int64 to unsigned sint64 wire representation.
func EncodeZigZag64(v int64) uint64 {
	return uint64((v << 1) ^ (v >> 63))
}

// DecodeZigZag64 converts an unsigned sint64 wire representation back to int64.
func DecodeZigZag64(v uint64) int64 {
	return int64((v >> 1) ^ -(v & 1))
}

// AppendRawVarint appends an unsigned base-128 varint to b.
func AppendRawVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

// SizeVarint returns the wire byte length of an unsigned varint.
func SizeVarint(v uint64) int {
	return int(9*uint32(bits.Len64(v))+64) / 64
}

// ConsumeVarint decodes a varint from b and returns (value, bytesRead, error).
func ConsumeVarint(b []byte) (uint64, int, error) {
	var v uint64
	for i := 0; i < len(b); i++ {
		if i == 10 {
			return 0, 0, ErrVarintOverflow
		}
		c := b[i]
		if i == 9 && c > 0x01 {
			return 0, 0, ErrVarintOverflow
		}
		v |= uint64(c&0x7f) << (7 * i)
		if c < 0x80 {
			return v, i + 1, nil
		}
	}
	return 0, 0, ErrTruncated
}

// Encoder accumulates protobuf wire bytes.
type Encoder struct {
	buf []byte
}

// NewEncoder creates an Encoder with optional initial capacity.
func NewEncoder(capHint ...int) *Encoder {
	c := 0
	if len(capHint) > 0 && capHint[0] > 0 {
		c = capHint[0]
	}
	return &Encoder{buf: make([]byte, 0, c)}
}

// Bytes returns the encoded protobuf payload.
func (e *Encoder) Bytes() []byte {
	return e.buf
}

func (e *Encoder) appendTag(fieldNum int32, wt WireType) {
	e.buf = AppendRawVarint(e.buf, (uint64(fieldNum)<<3)|uint64(wt))
}

func (e *Encoder) AppendBool(fieldNum int32, v bool) {
	if !v {
		return
	}
	e.AppendBoolAlways(fieldNum, v)
}

func (e *Encoder) AppendBoolAlways(fieldNum int32, v bool) {
	e.appendTag(fieldNum, WireVarint)
	if v {
		e.buf = append(e.buf, 1)
	} else {
		e.buf = append(e.buf, 0)
	}
}

func (e *Encoder) AppendInt32(fieldNum int32, v int32) {
	if v == 0 {
		return
	}
	e.AppendInt32Always(fieldNum, v)
}

func (e *Encoder) AppendInt32Always(fieldNum int32, v int32) {
	e.appendTag(fieldNum, WireVarint)
	e.buf = AppendRawVarint(e.buf, uint64(int64(v)))
}

func (e *Encoder) AppendInt64(fieldNum int32, v int64) {
	if v == 0 {
		return
	}
	e.AppendInt64Always(fieldNum, v)
}

func (e *Encoder) AppendInt64Always(fieldNum int32, v int64) {
	e.appendTag(fieldNum, WireVarint)
	e.buf = AppendRawVarint(e.buf, uint64(v))
}

func (e *Encoder) AppendUint32(fieldNum int32, v uint32) {
	if v == 0 {
		return
	}
	e.AppendUint32Always(fieldNum, v)
}

func (e *Encoder) AppendUint32Always(fieldNum int32, v uint32) {
	e.appendTag(fieldNum, WireVarint)
	e.buf = AppendRawVarint(e.buf, uint64(v))
}

func (e *Encoder) AppendUint64(fieldNum int32, v uint64) {
	if v == 0 {
		return
	}
	e.AppendUint64Always(fieldNum, v)
}

func (e *Encoder) AppendUint64Always(fieldNum int32, v uint64) {
	e.appendTag(fieldNum, WireVarint)
	e.buf = AppendRawVarint(e.buf, v)
}

func (e *Encoder) AppendSInt32(fieldNum int32, v int32) {
	if v == 0 {
		return
	}
	e.AppendSInt32Always(fieldNum, v)
}

func (e *Encoder) AppendSInt32Always(fieldNum int32, v int32) {
	e.appendTag(fieldNum, WireVarint)
	e.buf = AppendRawVarint(e.buf, uint64(EncodeZigZag32(v)))
}

func (e *Encoder) AppendSInt64(fieldNum int32, v int64) {
	if v == 0 {
		return
	}
	e.AppendSInt64Always(fieldNum, v)
}

func (e *Encoder) AppendSInt64Always(fieldNum int32, v int64) {
	e.appendTag(fieldNum, WireVarint)
	e.buf = AppendRawVarint(e.buf, EncodeZigZag64(v))
}

func (e *Encoder) AppendFixed32(fieldNum int32, v uint32) {
	if v == 0 {
		return
	}
	e.AppendFixed32Always(fieldNum, v)
}

func (e *Encoder) AppendFixed32Always(fieldNum int32, v uint32) {
	e.appendTag(fieldNum, WireFixed32)
	e.buf = binary.LittleEndian.AppendUint32(e.buf, v)
}

func (e *Encoder) AppendFixed64(fieldNum int32, v uint64) {
	if v == 0 {
		return
	}
	e.AppendFixed64Always(fieldNum, v)
}

func (e *Encoder) AppendFixed64Always(fieldNum int32, v uint64) {
	e.appendTag(fieldNum, WireFixed64)
	e.buf = binary.LittleEndian.AppendUint64(e.buf, v)
}

func (e *Encoder) AppendFloat32(fieldNum int32, v float32) {
	if v == 0 {
		return
	}
	e.AppendFloat32Always(fieldNum, v)
}

func (e *Encoder) AppendFloat32Always(fieldNum int32, v float32) {
	e.appendTag(fieldNum, WireFixed32)
	e.buf = binary.LittleEndian.AppendUint32(e.buf, math.Float32bits(v))
}

func (e *Encoder) AppendFloat64(fieldNum int32, v float64) {
	if v == 0 {
		return
	}
	e.AppendFloat64Always(fieldNum, v)
}

func (e *Encoder) AppendFloat64Always(fieldNum int32, v float64) {
	e.appendTag(fieldNum, WireFixed64)
	e.buf = binary.LittleEndian.AppendUint64(e.buf, math.Float64bits(v))
}

func (e *Encoder) AppendBytes(fieldNum int32, v []byte) {
	if len(v) == 0 {
		return
	}
	e.AppendBytesAlways(fieldNum, v)
}

func (e *Encoder) AppendBytesAlways(fieldNum int32, v []byte) {
	e.appendTag(fieldNum, WireBytes)
	e.buf = AppendRawVarint(e.buf, uint64(len(v)))
	e.buf = append(e.buf, v...)
}

func (e *Encoder) AppendString(fieldNum int32, v string) {
	if v == "" {
		return
	}
	e.AppendStringAlways(fieldNum, v)
}

func (e *Encoder) AppendStringAlways(fieldNum int32, v string) {
	if !utf8.ValidString(v) {
		v = strings.ToValidUTF8(v, "\uFFFD")
	}
	e.appendTag(fieldNum, WireBytes)
	e.buf = AppendRawVarint(e.buf, uint64(len(v)))
	e.buf = append(e.buf, v...)
}

func (e *Encoder) AppendMessage(fieldNum int32, m Message) error {
	if m == nil {
		return nil
	}
	b, err := m.MarshalPB()
	if err != nil {
		return err
	}
	e.AppendBytesAlways(fieldNum, b)
	return nil
}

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

func (d *Decoder) More() bool {
	return d.pos < len(d.buf)
}

func (d *Decoder) Remaining() int {
	return len(d.buf) - d.pos
}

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

func (d *Decoder) ReadFixed32() (uint32, error) {
	if d.pos+4 > len(d.buf) {
		return 0, ErrTruncated
	}
	v := binary.LittleEndian.Uint32(d.buf[d.pos : d.pos+4])
	d.pos += 4
	return v, nil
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

func (d *Decoder) ReadFloat64() (float64, error) {
	v, err := d.ReadFixed64()
	return math.Float64frombits(v), err
}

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

func (d *Decoder) ReadBytes() ([]byte, error) {
	s, err := d.ReadBytesSlice()
	if err != nil {
		return nil, err
	}
	cp := make([]byte, len(s))
	copy(cp, s)
	return cp, nil
}

func (d *Decoder) ReadString() (string, error) {
	s, err := d.ReadBytesSlice()
	if err != nil {
		return "", err
	}
	return string(s), nil
}

func (d *Decoder) ReadMessage(m Message) error {
	s, err := d.ReadBytesSlice()
	if err != nil {
		return err
	}
	return m.UnmarshalPB(s)
}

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
