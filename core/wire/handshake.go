package wire

import "fmt"

// Version is the protocol version both processes agreed on.
type Version struct {
	Major uint16
	Minor uint16
}

// String is the version as it appears in logs and errors.
func (v Version) String() string {
	return fmt.Sprintf("%d.%d", v.Major, v.Minor)
}

// RefusedError is a handshake one side refused.
type RefusedError struct {
	reason string
}

// Error reports why the handshake was refused.
func (e *RefusedError) Error() string { return e.reason }

// Negotiate applies one side of the handshake: local is this process's hello and peer is the one it received.
// The majors must match, and the negotiated minor is the lower of the two.
// An unexpected peer role or a major mismatch returns a *RefusedError.
func Negotiate(local, peer Hello) (Version, error) {
	if peer.Role != otherRole(local.Role) {
		return Version{}, &RefusedError{fmt.Sprintf("%s sent a hello with unexpected role %d", roleName(local.Role), peer.Role)}
	}
	if local.ProtocolMajor != peer.ProtocolMajor {
		return Version{}, &RefusedError{fmt.Sprintf(
			"protocol mismatch: %s speaks %d.%d, %s speaks %d.%d",
			roleName(local.Role), local.ProtocolMajor, local.ProtocolMinor,
			roleName(peer.Role), peer.ProtocolMajor, peer.ProtocolMinor,
		)}
	}
	return Version{Major: local.ProtocolMajor, Minor: min(local.ProtocolMinor, peer.ProtocolMinor)}, nil
}

func otherRole(role uint8) uint8 {
	if role == RoleShell {
		return RoleCore
	}
	return RoleShell
}

func roleName(role uint8) string {
	if role == RoleShell {
		return "shell"
	}
	return "core"
}
