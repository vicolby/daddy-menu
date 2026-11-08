package codecgen

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"reflect"
)

// ErrClosed is a short read or write. The connection closed mid-frame.
var ErrClosed = errors.New("wire: connection closed")

// ErrProtocol is an oversized frame, a malformed frame, or an unknown kind.
var ErrProtocol = errors.New("wire: protocol error")

// ProtocolReason distinguishes oversized and malformed frames.
type ProtocolReason string

const (
	ProtocolOversized ProtocolReason = "oversized"
	ProtocolMalformed ProtocolReason = "malformed"
)

// ProtocolError is an oversized or malformed frame.
type ProtocolError struct {
	Reason ProtocolReason
}

func (e *ProtocolError) Error() string {
	return "wire: protocol error: " + string(e.Reason)
}

func (e *ProtocolError) Unwrap() error { return ErrProtocol }

// UnknownKindError is a protocol error that carries the frame kind.
type UnknownKindError struct {
	Kind uint16
}

func (e *UnknownKindError) Error() string {
	return fmt.Sprintf("wire: unknown kind %d", e.Kind)
}

func (e *UnknownKindError) Unwrap() error { return ErrProtocol }

// Prepared is a schema indexed for the frame codec.
type Prepared struct {
	schema Schema
	order  binary.ByteOrder
	byKind map[uint16]Message
	byType map[reflect.Type]Message
}

// Prepare indexes a schema. It rejects an invalid schema.
func Prepare(s Schema) (*Prepared, error) {
	if err := s.Normalize(); err != nil {
		return nil, err
	}
	p := &Prepared{
		schema: s,
		order:  s.binary(),
		byKind: make(map[uint16]Message, len(s.Messages)),
		byType: make(map[reflect.Type]Message, len(s.Messages)),
	}
	for _, m := range s.Messages {
		p.byKind[m.Kind] = m
		p.byType[m.goType] = m
	}
	return p, nil
}

// Order is the schema byte order.
func (p *Prepared) Order() binary.ByteOrder { return p.order }

func (s Schema) binary() binary.ByteOrder {
	if s.Order == Big {
		return binary.BigEndian
	}
	return binary.LittleEndian
}

// Read reads one typed message.
// A clean close before the next frame returns io.EOF.
// A short read returns ErrClosed.
// An oversized or malformed frame returns *ProtocolError.
// An unknown kind returns *UnknownKindError.
func Read(r io.Reader, p *Prepared) (any, error) {
	var hdr [4]byte
	if err := readFrameStart(r, hdr[:]); err != nil {
		return nil, err
	}
	n := p.order.Uint32(hdr[:])
	if n < 2 {
		return nil, &ProtocolError{Reason: ProtocolMalformed}
	}
	if n > p.schema.MaxFrameBytes {
		return nil, &ProtocolError{Reason: ProtocolOversized}
	}
	body := make([]byte, n)
	if err := readRest(r, body); err != nil {
		return nil, err
	}
	kind := p.order.Uint16(body[:2])
	payload := body[2:]
	msg, ok := p.byKind[kind]
	if !ok {
		return nil, &UnknownKindError{Kind: kind}
	}
	if len(payload) != msg.size() {
		return nil, &ProtocolError{Reason: ProtocolMalformed}
	}
	return decode(p.order, msg, payload)
}

// Write writes one typed message. msg is a schema value, not a pointer.
func Write(w io.Writer, p *Prepared, msg any) error {
	if msg == nil {
		return errors.New("wire: nil message")
	}
	t := reflect.TypeOf(msg)
	m, ok := p.byType[t]
	if !ok {
		return fmt.Errorf("wire: unknown message %s", t)
	}
	payload := encode(p.order, m, reflect.ValueOf(msg))
	n := uint64(len(payload)) + 2
	if n > uint64(p.schema.MaxFrameBytes) {
		return &ProtocolError{Reason: ProtocolOversized}
	}
	frame := make([]byte, 4+int(n))
	p.order.PutUint32(frame[:4], uint32(n))
	p.order.PutUint16(frame[4:6], m.Kind)
	copy(frame[6:], payload)
	return writeFull(w, frame)
}

func decode(order binary.ByteOrder, m Message, payload []byte) (any, error) {
	v := reflect.New(m.goType).Elem()
	off := 0
	for _, f := range m.Fields {
		sz := f.Type.size()
		setScalar(order, v.Field(f.index), f.Type, payload[off:off+sz])
		off += sz
	}
	return v.Interface(), nil
}

func encode(order binary.ByteOrder, m Message, v reflect.Value) []byte {
	payload := make([]byte, m.size())
	off := 0
	for _, f := range m.Fields {
		sz := f.Type.size()
		putScalar(order, payload[off:off+sz], v.Field(f.index), f.Type)
		off += sz
	}
	return payload
}

func putScalar(order binary.ByteOrder, dst []byte, v reflect.Value, sc Scalar) {
	switch sc {
	case U8:
		dst[0] = byte(v.Uint())
	case U16:
		order.PutUint16(dst, uint16(v.Uint()))
	case U32:
		order.PutUint32(dst, uint32(v.Uint()))
	case U64:
		order.PutUint64(dst, v.Uint())
	}
}

func setScalar(order binary.ByteOrder, dst reflect.Value, sc Scalar, src []byte) {
	var n uint64
	switch sc {
	case U8:
		n = uint64(src[0])
	case U16:
		n = uint64(order.Uint16(src))
	case U32:
		n = uint64(order.Uint32(src))
	case U64:
		n = order.Uint64(src)
	}
	dst.SetUint(n)
}

func readFrameStart(r io.Reader, buf []byte) error {
	n, err := io.ReadFull(r, buf)
	if err == nil {
		return nil
	}
	if n == 0 && errors.Is(err, io.EOF) {
		return io.EOF
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return ErrClosed
	}
	return err
}

func readRest(r io.Reader, buf []byte) error {
	if len(buf) == 0 {
		return nil
	}
	_, err := io.ReadFull(r, buf)
	if err == nil {
		return nil
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return ErrClosed
	}
	return err
}

func writeFull(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if n > 0 {
			p = p[n:]
		}
		if err != nil {
			if len(p) == 0 && errors.Is(err, io.ErrShortWrite) {
				return nil
			}
			if errors.Is(err, io.ErrShortWrite) || errors.Is(err, io.EOF) {
				return ErrClosed
			}
			return err
		}
		if n == 0 {
			return ErrClosed
		}
	}
	return nil
}
