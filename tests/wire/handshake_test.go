package wire_test

import (
	"errors"
	"testing"

	"github.com/vicolby/daddy-menu/core/wire"
)

func TestNegotiate(t *testing.T) {
	core := func(major, minor uint16) wire.Hello {
		return wire.Hello{ProtocolMajor: major, ProtocolMinor: minor, Role: wire.RoleCore}
	}
	shell := func(major, minor uint16) wire.Hello {
		return wire.Hello{ProtocolMajor: major, ProtocolMinor: minor, Role: wire.RoleShell}
	}
	tests := []struct {
		name        string
		local, peer wire.Hello
		want        wire.Version
		wantRefusal string
	}{
		{name: "same", local: core(1, 0), peer: shell(1, 0), want: wire.Version{Major: 1}},
		{name: "peer newer minor", local: core(1, 2), peer: shell(1, 5), want: wire.Version{Major: 1, Minor: 2}},
		{name: "peer older minor", local: shell(1, 5), peer: core(1, 2), want: wire.Version{Major: 1, Minor: 2}},
		{name: "major mismatch", local: core(1, 0), peer: shell(2, 3), wantRefusal: "protocol mismatch: core speaks 1.0, shell speaks 2.3"},
		{name: "same role", local: core(1, 0), peer: core(1, 0), wantRefusal: "core sent a hello with unexpected role 2"},
		{name: "unknown role", local: shell(1, 0), peer: wire.Hello{ProtocolMajor: 1, Role: 0}, wantRefusal: "shell sent a hello with unexpected role 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := wire.Negotiate(tt.local, tt.peer)
			if tt.wantRefusal == "" {
				if err != nil {
					t.Fatal(err)
				}
				if got != tt.want {
					t.Fatalf("version %v", got)
				}
				return
			}
			var refused *wire.RefusedError
			if !errors.As(err, &refused) {
				t.Fatalf("err %v", err)
			}
			if err.Error() != tt.wantRefusal {
				t.Fatalf("err %q", err)
			}
		})
	}
}

func TestVersionString(t *testing.T) {
	if got := (wire.Version{Major: 1, Minor: 2}).String(); got != "1.2" {
		t.Fatalf("got %q", got)
	}
}
