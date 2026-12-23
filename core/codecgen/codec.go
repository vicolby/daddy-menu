package codecgen

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"reflect"
	"unicode/utf8"
)

// ErrClosed reports a short read or write, or any transport I/O failure.
var ErrClosed = errors.New("wire: connection closed")

// ErrProtocol is an oversized frame, a malformed frame, or an unknown kind.
var ErrProtocol = errors.New("wire: protocol error")

// UnknownKindError is a protocol error that carries the frame kind.
type UnknownKindError struct {
	Kind uint16
}

// Error reports the unknown frame kind.
func (e *UnknownKindError) Error() string {
	return fmt.Sprintf("wire: unknown kind %d", e.Kind)
}

// Unwrap returns ErrProtocol.
func (e *UnknownKindError) Unwrap() error { return ErrProtocol }

// Prepared is a schema indexed for the frame codec.
type Prepared struct {
	schema Schema
	order  binary.ByteOrder
	byKind map[uint16]Message
	byType map[reflect.Type]Message
}

// Prepare indexes a schema.
func Prepare(s Schema) *Prepared {
	p := &Prepared{
		schema: s,
		order:  s.Order.binary,
		byKind: make(map[uint16]Message, len(s.Messages)),
		byType: make(map[reflect.Type]Message, len(s.Messages)),
	}
	for _, m := range s.Messages {
		p.byKind[m.Kind] = m
		p.byType[m.goType] = m
	}
	return p
}

// Read reads one typed message.
// Transport failures, including a close before the next frame, return ErrClosed.
// An oversized or malformed frame returns ErrProtocol.
// An unknown kind returns *UnknownKindError.
func Read(r io.Reader, p *Prepared) (any, error) {
	var hdr [4]byte
	if err := readFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := p.order.Uint32(hdr[:])
	if n < 2 {
		return nil, ErrProtocol
	}
	if n > p.schema.MaxFrameBytes {
		return nil, ErrProtocol
	}
	body := make([]byte, n)
	if err := readFull(r, body); err != nil {
		return nil, err
	}
	kind := p.order.Uint16(body[:2])
	payload := body[2:]
	msg, ok := p.byKind[kind]
	if !ok {
		return nil, &UnknownKindError{Kind: kind}
	}
	return decode(p.order, msg, payload)
}

// Write writes one typed message. msg is a schema value, not a pointer.
// Any other value, or a message whose frame would pass the maximum, returns ErrProtocol.
func Write(w io.Writer, p *Prepared, msg any) error {
	m, ok := p.byType[reflect.TypeOf(msg)]
	if !ok {
		return ErrProtocol
	}
	payload := encode(p.order, m, reflect.ValueOf(msg))
	n := len(payload) + 2
	if uint64(n) > uint64(p.schema.MaxFrameBytes) {
		return ErrProtocol
	}
	frame := make([]byte, 4+n)
	p.order.PutUint32(frame[:4], uint32(n))
	p.order.PutUint16(frame[4:6], m.Kind)
	copy(frame[6:], payload)
	return writeFull(w, frame)
}

func decode(order binary.ByteOrder, m Message, payload []byte) (any, error) {
	v := reflect.New(m.goType).Elem()
	r := &cursor{order: order, buf: payload}
	if err := r.fields(m.Fields, v); err != nil {
		return nil, err
	}
	if len(r.buf) != 0 {
		return nil, ErrProtocol
	}
	return v.Interface(), nil
}

// cursor consumes a payload front to back. Every shortfall is a protocol error.
type cursor struct {
	order binary.ByteOrder
	buf   []byte
}

func (r *cursor) take(n uint64) ([]byte, error) {
	if n > uint64(len(r.buf)) {
		return nil, ErrProtocol
	}
	b := r.buf[:n]
	r.buf = r.buf[n:]
	return b, nil
}

func (r *cursor) fields(fields []Field, v reflect.Value) error {
	for _, f := range fields {
		dst := v.Field(f.index)
		switch f.Type {
		case U8:
			b, err := r.take(1)
			if err != nil {
				return err
			}
			dst.SetUint(uint64(b[0]))
		case U16:
			b, err := r.take(2)
			if err != nil {
				return err
			}
			dst.SetUint(uint64(r.order.Uint16(b)))
		case U32:
			b, err := r.take(4)
			if err != nil {
				return err
			}
			dst.SetUint(uint64(r.order.Uint32(b)))
		case Bool:
			b, err := r.take(1)
			if err != nil {
				return err
			}
			if b[0] > 1 {
				return ErrProtocol
			}
			dst.SetBool(b[0] == 1)
		case String:
			n, err := r.count()
			if err != nil {
				return err
			}
			b, err := r.take(n)
			if err != nil {
				return err
			}
			if !utf8.Valid(b) {
				return ErrProtocol
			}
			dst.SetString(string(b))
		case Bytes:
			n, err := r.count()
			if err != nil {
				return err
			}
			b, err := r.take(n)
			if err != nil {
				return err
			}
			dst.SetBytes(append([]byte{}, b...))
		case List:
			n, err := r.count()
			if err != nil {
				return err
			}
			if n > uint64(len(r.buf)/f.Record.minBytes()) {
				return ErrProtocol
			}
			list := reflect.MakeSlice(dst.Type(), int(n), int(n))
			for i := 0; i < int(n); i++ {
				if err := r.fields(f.Record.Fields, list.Index(i)); err != nil {
					return err
				}
			}
			dst.Set(list)
		}
	}
	return nil
}

func (r *cursor) count() (uint64, error) {
	b, err := r.take(4)
	if err != nil {
		return 0, err
	}
	return uint64(r.order.Uint32(b)), nil
}

func encode(order binary.ByteOrder, m Message, v reflect.Value) []byte {
	return appendFields(order, nil, m.Fields, v)
}

func appendFields(order binary.ByteOrder, dst []byte, fields []Field, v reflect.Value) []byte {
	for _, f := range fields {
		fv := v.Field(f.index)
		switch f.Type {
		case U8:
			dst = append(dst, byte(fv.Uint()))
		case U16:
			dst = appendUint16(order, dst, uint16(fv.Uint()))
		case U32:
			dst = appendUint32(order, dst, uint32(fv.Uint()))
		case Bool:
			b := byte(0)
			if fv.Bool() {
				b = 1
			}
			dst = append(dst, b)
		case String:
			dst = appendUint32(order, dst, uint32(fv.Len()))
			dst = append(dst, fv.String()...)
		case Bytes:
			dst = appendUint32(order, dst, uint32(fv.Len()))
			dst = append(dst, fv.Bytes()...)
		case List:
			dst = appendUint32(order, dst, uint32(fv.Len()))
			for i := 0; i < fv.Len(); i++ {
				dst = appendFields(order, dst, f.Record.Fields, fv.Index(i))
			}
		}
	}
	return dst
}

func appendUint16(order binary.ByteOrder, dst []byte, v uint16) []byte {
	var b [2]byte
	order.PutUint16(b[:], v)
	return append(dst, b[:]...)
}

func appendUint32(order binary.ByteOrder, dst []byte, v uint32) []byte {
	var b [4]byte
	order.PutUint32(b[:], v)
	return append(dst, b[:]...)
}

func readFull(r io.Reader, buf []byte) error {
	_, err := io.ReadFull(r, buf)
	if err == nil {
		return nil
	}
	return ErrClosed
}

func writeFull(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if n > 0 {
			p = p[n:]
		}
		if err != nil {
			return ErrClosed
		}
		if n == 0 {
			return ErrClosed
		}
	}
	return nil
}
