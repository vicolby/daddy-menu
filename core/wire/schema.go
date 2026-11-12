// Package wire is the core side of the shell and core wire.
// This file is the only statement of the byte order, the frame maximum, and the message set.
package wire

import "github.com/vicolby/daddy-menu/core/codecgen"

// MaxFrameBytes is the largest legal frame length.
// The length counts the kind and the payload.
// A larger length is a protocol error and is not allocated.
const MaxFrameBytes uint32 = 16 << 20 // 16 MiB

// Frame kinds.
const (
	// KindHello is the frame both processes exchange when the wire opens.
	KindHello uint16 = 1
	// KindVisibility is the shell reporting that the popover became visible or hidden.
	KindVisibility uint16 = 2
)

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

// Visibility is the shell reporting that the popover became visible or hidden.
// The shell also sends it on every new wire, so a restarted core starts from the truth.
type Visibility struct {
	Visible bool
}

// Kind reports the visibility frame kind.
func (Visibility) Kind() uint16 { return KindVisibility }

// Schema is the wire contract the generator and the Go codec share.
func Schema() codecgen.Schema {
	return codecgen.Schema{
		Package: "wire",
		// Little is the only statement of the wire byte order.
		Order:         codecgen.Little,
		MaxFrameBytes: MaxFrameBytes,
		Consts: []codecgen.Const{
			{Name: "ProtocolMajor", Type: codecgen.U16, Value: uint64(ProtocolMajor)},
			{Name: "ProtocolMinor", Type: codecgen.U16, Value: uint64(ProtocolMinor)},
			{Name: "RoleShell", Type: codecgen.U8, Value: uint64(RoleShell)},
			{Name: "RoleCore", Type: codecgen.U8, Value: uint64(RoleCore)},
		},
		Messages: codecgen.Describe(Hello{}, Visibility{}),
	}
}
