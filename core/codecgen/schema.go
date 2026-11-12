// Package codecgen generates the shell codecs from host contract schemas.
// A framed schema states a byte order, a maximum frame length, constants, and messages.
// The core wire schema is the framed source. The sdk/abi view tree has its own emitter, EmitViewTree.
package codecgen

import (
	"encoding/binary"
	"reflect"
)

// Order is a schema byte order.
type Order struct {
	binary binary.ByteOrder
	odin   string
}

// Little is the little-endian byte order.
var Little = Order{binary: binary.LittleEndian, odin: "Little"}

// Scalar is a wire field type.
type Scalar int

const (
	U8 Scalar = iota
	U16
	// Bool is one byte, 0 or 1. Any other byte is a protocol error.
	Bool
)

// Const is an integer constant the shell codec must see.
type Const struct {
	Name  string
	Type  Scalar
	Value uint64
}

// Field is one message field, in wire order.
type Field struct {
	Name  string
	Type  Scalar
	index int
}

// Message is one framed message. Kind comes from the Go value's Kind method.
type Message struct {
	Name   string
	Kind   uint16
	Fields []Field
	goType reflect.Type
}

// Schema is one framed contract.
// MaxFrameBytes counts the kind and the payload.
// A larger length is a protocol error and is not allocated.
type Schema struct {
	Package       string
	Order         Order
	MaxFrameBytes uint32
	Consts        []Const
	Messages      []Message
}

// Describe reads exported uint8, uint16, and bool fields in source order.
func Describe(values ...interface{ Kind() uint16 }) []Message {
	out := make([]Message, 0, len(values))
	for _, val := range values {
		t := reflect.TypeOf(val)
		msg := Message{Name: t.Name(), Kind: val.Kind(), goType: t}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			msg.Fields = append(msg.Fields, Field{Name: f.Name, Type: scalarOf(f.Type), index: i})
		}
		out = append(out, msg)
	}
	return out
}

func (m Message) size() int {
	n := 0
	for _, f := range m.Fields {
		n += f.Type.size()
	}
	return n
}

func scalarOf(t reflect.Type) Scalar {
	switch t.Kind() {
	case reflect.Uint8:
		return U8
	case reflect.Uint16:
		return U16
	case reflect.Bool:
		return Bool
	default:
		panic("codecgen: unsupported field type " + t.String())
	}
}

func (s Scalar) size() int {
	if s == U16 {
		return 2
	}
	return 1
}

func (s Scalar) odin() string {
	switch s {
	case U8:
		return "u8"
	case Bool:
		return "bool"
	}
	return "u16"
}

func snake(name string) string {
	var b []byte
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'A' && c <= 'Z' {
			if i > 0 {
				b = append(b, '_')
			}
			b = append(b, c-'A'+'a')
			continue
		}
		b = append(b, c)
	}
	return string(b)
}

func constName(name string) string {
	s := snake(name)
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	return string(b)
}
