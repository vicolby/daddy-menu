package abi_test

import (
	"bytes"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

// The numbers below restate the encoding by hand, so a schema edit that moves one fails here.
func TestEventEncoding(t *testing.T) {
	press := abi.Event{Kind: abi.EventPress, Handler: 0x01020304, Payload: []byte("ab")}
	want := []byte{2, 4, 3, 2, 1, 2, 0, 0, 0, 'a', 'b'}
	if got := abi.EncodeEvent(press); !bytes.Equal(got, want) {
		t.Fatalf("press %x want %x", got, want)
	}
	shown := []byte{1, 0, 0, 0, 0, 0, 0, 0, 0}
	if got := abi.EncodeEvent(abi.Event{Kind: abi.EventShown}); !bytes.Equal(got, shown) {
		t.Fatalf("shown %x want %x", got, shown)
	}
}

func TestEventRoundTrip(t *testing.T) {
	for _, in := range []abi.Event{
		{Kind: abi.EventShown},
		{Kind: abi.EventPress, Handler: 7},
		{Kind: abi.EventPress, Handler: 0xFFFFFFFF, Payload: []byte{0, 1, 2}},
	} {
		got, ok := view.DecodeEvent(abi.EncodeEvent(in))
		if !ok || got.Kind != in.Kind || got.Handler != in.Handler || !bytes.Equal(got.Payload, in.Payload) {
			t.Fatalf("got %+v %t want %+v", got, ok, in)
		}
	}
}

func TestEventRejectsMalformedInput(t *testing.T) {
	good := abi.EncodeEvent(abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("x")})
	for name, in := range map[string][]byte{
		"empty":         nil,
		"short header":  good[:8],
		"short payload": good[:len(good)-1],
		"trailing":      append(append([]byte{}, good...), 0),
		"zero kind":     append([]byte{0}, good[1:]...),
		"unknown kind":  append([]byte{99}, good[1:]...),
	} {
		if _, ok := abi.DecodeEvent(in); ok {
			t.Errorf("%s: decoded", name)
		}
	}
}
