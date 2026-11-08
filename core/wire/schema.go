// Package wire is the core side of the shell and core wire.
// This file is the only statement of the byte order, the frame maximum, and the message set.
package wire

import "github.com/vicolby/daddy-menu/core/codecgen"

// MaxFrameBytes is the largest legal frame length.
// The length counts the kind and the payload.
// A larger length is a protocol error and is not allocated.
const MaxFrameBytes uint32 = 16 << 20 // 16 MiB

// KindHello is the frame both processes exchange when the wire opens.
const KindHello uint16 = 1

// ProtocolMajor and ProtocolMinor are the protocol version this host speaks.
// A hello carries the peer's version. The codec does not negotiate.
const (
	ProtocolMajor uint16 = 1
	ProtocolMinor uint16 = 0
)

// RoleShell and RoleCore are the hello roles.
const (
	RoleShell uint8 = 1
	RoleCore  uint8 = 2
)

// Hello is the frame both processes exchange when the wire opens.
type Hello struct {
	ProtocolMajor uint16
	ProtocolMinor uint16
	Role          uint8
}

// Kind reports the hello frame kind.
func (Hello) Kind() uint16 { return KindHello }

// Schema is the wire contract the generator and the Go codec share.
func Schema() (codecgen.Schema, error) {
	msgs, err := codecgen.Describe(Hello{})
	if err != nil {
		return codecgen.Schema{}, err
	}
	s := codecgen.Schema{
		Package: "wire",
		// Little is the only statement of the wire byte order.
		Order:         codecgen.Little,
		MaxFrameBytes: MaxFrameBytes,
		Consts: []codecgen.Const{
			{Name: "KindHello", Type: codecgen.U16, Value: uint64(KindHello)},
			{Name: "ProtocolMajor", Type: codecgen.U16, Value: uint64(ProtocolMajor)},
			{Name: "ProtocolMinor", Type: codecgen.U16, Value: uint64(ProtocolMinor)},
			{Name: "RoleShell", Type: codecgen.U8, Value: uint64(RoleShell)},
			{Name: "RoleCore", Type: codecgen.U8, Value: uint64(RoleCore)},
		},
		Messages: msgs,
	}
	if err := s.Normalize(); err != nil {
		return codecgen.Schema{}, err
	}
	return s, nil
}
