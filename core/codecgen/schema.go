// Package codecgen is the shared generator for framed host contracts.
// A schema states a byte order, a maximum frame length, constants, and messages.
// The core wire schema is the first source. sdk/abi can feed the same emitter when it defines messages.
package codecgen

import (
	"errors"
	"fmt"
	"reflect"
	"unicode"
	"unicode/utf8"
)

// Order is a schema byte order. The zero value is unset.
type Order int

const (
	Little Order = iota + 1
	Big
)

// Scalar is a wire field type.
type Scalar int

const (
	U8 Scalar = iota + 1
	U16
	U32
	U64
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
	Name     string
	Kind     uint16
	Fields   []Field
	goType   reflect.Type
	kindName string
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

// Describe reads exported unsigned integer fields in source order.
// Each value must be a named struct with a value-receiver Kind method.
func Describe(values ...any) ([]Message, error) {
	out := make([]Message, 0, len(values))
	for _, val := range values {
		if val == nil {
			return nil, errors.New("codecgen: nil message")
		}
		t := reflect.TypeOf(val)
		if t.Kind() != reflect.Struct || t.Name() == "" {
			return nil, fmt.Errorf("codecgen: %T is not a named struct", val)
		}
		k, ok := val.(interface{ Kind() uint16 })
		if !ok {
			return nil, fmt.Errorf("codecgen: %s has no Kind method", t.Name())
		}
		msg := Message{Name: t.Name(), Kind: k.Kind(), goType: t}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.Anonymous {
				return nil, fmt.Errorf("codecgen: %s.%s is embedded", t.Name(), f.Name)
			}
			if f.PkgPath != "" {
				return nil, fmt.Errorf("codecgen: %s.%s is unexported", t.Name(), f.Name)
			}
			sc, err := scalarOf(f.Type)
			if err != nil {
				return nil, fmt.Errorf("codecgen: %s.%s: %w", t.Name(), f.Name, err)
			}
			msg.Fields = append(msg.Fields, Field{Name: f.Name, Type: sc, index: i})
		}
		if len(msg.Fields) == 0 {
			return nil, fmt.Errorf("codecgen: %s has no fields", t.Name())
		}
		out = append(out, msg)
	}
	return out, nil
}

// Normalize checks the schema and binds each message to its Kind constant.
func (s *Schema) Normalize() error {
	if !validPackage(s.Package) {
		return errors.New("codecgen: package name is empty or not an identifier")
	}
	if s.Order != Little && s.Order != Big {
		return errors.New("codecgen: byte order is unset")
	}
	if s.MaxFrameBytes < 2 {
		return errors.New("codecgen: max frame is shorter than a kind")
	}
	if len(s.Messages) == 0 {
		return errors.New("codecgen: schema has no messages")
	}
	consts := make(map[string]Const, len(s.Consts))
	for _, c := range s.Consts {
		if _, ok := consts[c.Name]; ok {
			return fmt.Errorf("codecgen: duplicate const %s", c.Name)
		}
		if !validIdent(c.Name) {
			return fmt.Errorf("codecgen: const name %s", c.Name)
		}
		if constName(c.Name) == "BYTE_ORDER" || constName(c.Name) == "MAX_FRAME_BYTES" {
			return fmt.Errorf("codecgen: const %s collides with the frame header", c.Name)
		}
		if !c.Type.valid() || !c.Type.fits(c.Value) {
			return fmt.Errorf("codecgen: const %s does not fit its type", c.Name)
		}
		consts[c.Name] = c
	}
	seenKind := make(map[uint16]string, len(s.Messages))
	seenName := make(map[string]bool, len(s.Messages))
	for i := range s.Messages {
		m := &s.Messages[i]
		if !validIdent(m.Name) {
			return fmt.Errorf("codecgen: message name %q", m.Name)
		}
		if seenName[m.Name] {
			return fmt.Errorf("codecgen: duplicate message %s", m.Name)
		}
		seenName[m.Name] = true
		if prev, ok := seenKind[m.Kind]; ok {
			return fmt.Errorf("codecgen: kind %d on %s and %s", m.Kind, prev, m.Name)
		}
		seenKind[m.Kind] = m.Name
		if m.goType == nil {
			return fmt.Errorf("codecgen: %s has no Go type", m.Name)
		}
		size := m.size()
		if size <= 0 {
			return fmt.Errorf("codecgen: %s has an empty payload", m.Name)
		}
		if uint64(size)+2 > uint64(s.MaxFrameBytes) {
			return fmt.Errorf("codecgen: %s exceeds the frame maximum", m.Name)
		}
		kindName := "Kind" + m.Name
		c, ok := consts[kindName]
		if !ok {
			return fmt.Errorf("codecgen: missing %s", kindName)
		}
		if c.Type != U16 || c.Value != uint64(m.Kind) {
			return fmt.Errorf("codecgen: %s does not match Kind()", kindName)
		}
		m.kindName = kindName
		for _, f := range m.Fields {
			if !validIdent(f.Name) || !f.Type.valid() {
				return fmt.Errorf("codecgen: bad field %s.%s", m.Name, f.Name)
			}
		}
	}
	return nil
}

func (m Message) size() int {
	n := 0
	for _, f := range m.Fields {
		n += f.Type.size()
	}
	return n
}

func scalarOf(t reflect.Type) (Scalar, error) {
	switch t.Kind() {
	case reflect.Uint8:
		return U8, nil
	case reflect.Uint16:
		return U16, nil
	case reflect.Uint32:
		return U32, nil
	case reflect.Uint64:
		return U64, nil
	default:
		return 0, fmt.Errorf("unsupported type %s", t)
	}
}

func (s Scalar) valid() bool {
	return s >= U8 && s <= U64
}

func (s Scalar) size() int {
	switch s {
	case U8:
		return 1
	case U16:
		return 2
	case U32:
		return 4
	case U64:
		return 8
	default:
		return 0
	}
}

func (s Scalar) odin() string {
	switch s {
	case U8:
		return "u8"
	case U16:
		return "u16"
	case U32:
		return "u32"
	case U64:
		return "u64"
	default:
		return ""
	}
}

func (s Scalar) fits(v uint64) bool {
	switch s {
	case U8:
		return v <= 0xff
	case U16:
		return v <= 0xffff
	case U32:
		return v <= 0xffffffff
	case U64:
		return true
	default:
		return false
	}
}

func validPackage(name string) bool {
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func validIdent(name string) bool {
	r, size := utf8.DecodeRuneInString(name)
	if size == 0 || !unicode.IsLetter(r) || !unicode.IsUpper(r) {
		return false
	}
	for _, r := range name[size:] {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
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
