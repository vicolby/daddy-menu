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
	// U8, U16, and U32 are unsigned integers of 1, 2, and 4 bytes in the schema's byte order.
	U8 Scalar = iota
	U16
	U32
	// Bool is one byte, 0 or 1. Any other byte is a protocol error.
	Bool
	// String is a u32 byte count and then that many bytes of valid UTF-8. Anything else is a protocol error.
	String
	// Bytes is a u32 byte count and then that many opaque bytes.
	Bytes
	// List is a u32 record count and then that many records, each its Record's fields in order.
	List
)

// Const is an integer constant the shell codec must see.
type Const struct {
	Name  string
	Type  Scalar
	Value uint64
}

// Field is one message field, in wire order.
// Record is set for a List field.
type Field struct {
	Name   string
	Type   Scalar
	Record *Record
	index  int
}

// Record is the element of a List field: at least one field, in wire order, with no nested lists.
type Record struct {
	Name   string
	Fields []Field
	goType reflect.Type
}

func (r Record) minBytes() int {
	n := 0
	for _, f := range r.Fields {
		switch f.Type {
		case U8, Bool:
			n++
		case U16:
			n += 2
		case U32, String, Bytes:
			n += 4
		}
	}
	return n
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

// Describe reads exported uint8, uint16, uint32, bool, and string fields in source order.
// A []byte is Bytes. A slice of structs of those types is a List.
func Describe(values ...interface{ Kind() uint16 }) []Message {
	out := make([]Message, 0, len(values))
	for _, val := range values {
		t := reflect.TypeOf(val)
		out = append(out, Message{Name: t.Name(), Kind: val.Kind(), Fields: describeFields(t, true), goType: t})
	}
	return out
}

func describeFields(t reflect.Type, lists bool) []Field {
	fields := make([]Field, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		field := Field{Name: f.Name, index: i}
		if f.Type == reflect.TypeOf([]byte(nil)) {
			field.Type = Bytes
		} else if f.Type.Kind() == reflect.Slice {
			if !lists || f.Type.Elem().Kind() != reflect.Struct || f.Type.Elem().NumField() == 0 {
				panic("codecgen: unsupported field type " + f.Type.String())
			}
			elem := f.Type.Elem()
			field.Type = List
			field.Record = &Record{Name: elem.Name(), Fields: describeFields(elem, false), goType: elem}
		} else {
			field.Type = scalarOf(f.Type)
		}
		fields = append(fields, field)
	}
	return fields
}

func scalarOf(t reflect.Type) Scalar {
	switch t.Kind() {
	case reflect.Uint8:
		return U8
	case reflect.Uint16:
		return U16
	case reflect.Uint32:
		return U32
	case reflect.Bool:
		return Bool
	case reflect.String:
		return String
	default:
		panic("codecgen: unsupported field type " + t.String())
	}
}

func (s Scalar) odin() string {
	switch s {
	case U8:
		return "u8"
	case U32:
		return "u32"
	case Bool:
		return "bool"
	case String:
		return "string"
	case Bytes:
		return "[]byte"
	}
	return "u16"
}

func (s Scalar) kind() string {
	switch s {
	case U8:
		return "u8"
	case U16:
		return "u16"
	case U32:
		return "u32"
	case Bool:
		return "bool"
	case String:
		return "string"
	case Bytes:
		return "bytes"
	}
	return "list"
}

// snake turns ExtensionID into extension_id: a capital starts a word after a lowercase letter or digit,
// and the last capital of a run starts one when a lowercase letter follows it.
func snake(name string) string {
	upper := func(c byte) bool { return c >= 'A' && c <= 'Z' }
	var b []byte
	for i := 0; i < len(name); i++ {
		c := name[i]
		if upper(c) {
			if i > 0 && (!upper(name[i-1]) || (i+1 < len(name) && !upper(name[i+1]) && name[i+1] != '_')) {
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
