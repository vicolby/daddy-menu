package abi_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

// The numbers below restate the encoding by hand, so a schema edit that moves one fails here.
const (
	kindField  = 14
	kindSelect = 15

	propPlaceholder = 15
	propSecret      = 16
	propOptions     = 17
)

func prop(t *testing.T, n abi.Node, id abi.PropID) (abi.Prop, bool) {
	t.Helper()
	for _, p := range n.Props {
		if p.ID == id {
			return p, true
		}
	}
	return abi.Prop{}, false
}

func TestFieldCarriesValuePlaceholderHandlerAndPayload(t *testing.T) {
	data := finish(t, view.Column(view.Field("hello", "Name", 5, []byte{1, 2})))
	n := decode(t, data).Nodes[1]
	if n.Kind != abi.KindField {
		t.Fatalf("kind %v", n.Kind)
	}
	if p, _ := prop(t, n, abi.PropText); p.Str != "hello" {
		t.Fatalf("value %q", p.Str)
	}
	if p, _ := prop(t, n, abi.PropPlaceholder); p.Str != "Name" {
		t.Fatalf("placeholder %q", p.Str)
	}
	if p, _ := prop(t, n, abi.PropHandler); p.U32 != 5 {
		t.Fatalf("handler %d", p.U32)
	}
	if p, _ := prop(t, n, abi.PropPayload); !bytes.Equal(p.Bytes, []byte{1, 2}) {
		t.Fatalf("payload %x", p.Bytes)
	}
	if _, ok := prop(t, n, abi.PropSecret); ok {
		t.Fatal("a plain field carries a secret prop")
	}
}

func TestSecretFieldIsMasked(t *testing.T) {
	n := decode(t, finish(t, view.Column(view.SecretField("", "Token", 5, nil)))).Nodes[1]
	if p, ok := prop(t, n, abi.PropSecret); !ok || p.U32 != 1 {
		t.Fatalf("secret %+v %t", p, ok)
	}
}

func TestSelectCarriesValueOptionsHandlerAndPayload(t *testing.T) {
	n := decode(t, finish(t, view.Column(view.Select("b", []string{"a", "b", "héllo"}, 9, []byte("p"))))).Nodes[1]
	if n.Kind != abi.KindSelect {
		t.Fatalf("kind %v", n.Kind)
	}
	if p, _ := prop(t, n, abi.PropText); p.Str != "b" {
		t.Fatalf("value %q", p.Str)
	}
	p, ok := prop(t, n, abi.PropOptions)
	if !ok {
		t.Fatal("no options")
	}
	want := []string{"a", "b", "héllo"}
	got, ok := abi.DecodeOptions(p.Bytes)
	if !ok || len(got) != len(want) {
		t.Fatalf("options %q %t", got, ok)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("options %q", got)
		}
	}
}

func TestFieldAndSelectHashCoverTheirProps(t *testing.T) {
	hash := func(n view.Node) uint64 { return decode(t, finish(t, view.Column(n))).Nodes[0].Hash }
	base := hash(view.Field("a", "p", 1, nil))
	for name, other := range map[string]view.Node{
		"value":       view.Field("b", "p", 1, nil),
		"placeholder": view.Field("a", "q", 1, nil),
		"handler":     view.Field("a", "p", 2, nil),
		"secret":      view.SecretField("a", "p", 1, nil),
	} {
		if hash(other) == base {
			t.Errorf("%s change left the hash alone", name)
		}
	}
	sel := hash(view.Select("a", []string{"a", "b"}, 1, nil))
	for name, other := range map[string]view.Node{
		"value":   view.Select("b", []string{"a", "b"}, 1, nil),
		"options": view.Select("a", []string{"a", "c"}, 1, nil),
	} {
		if hash(other) == sel {
			t.Errorf("%s change left the hash alone", name)
		}
	}
}

func TestFieldAndSelectWithoutHandlerOrPayloadAreRefused(t *testing.T) {
	handler := rawProp{id: propHandler, typ: typeU32, val: u32Value(1)}
	payload := rawProp{id: propPayload, typ: typeBytes, val: lenValue("")}
	for _, kind := range []uint8{kindField, kindSelect} {
		for name, props := range map[string][]rawProp{
			"none":    nil,
			"handler": {handler},
			"payload": {payload},
		} {
			data := rawTree(1, 2, root(), rawNode{key: 2, kind: kind, parent: 0, hash: 3, props: props})
			if got := outcome(data); got != "error missing_interactive_prop 0\n" {
				t.Errorf("kind %d %s: %q", kind, name, got)
			}
		}
	}
}

func TestSecretMustBeAFlag(t *testing.T) {
	handler := rawProp{id: propHandler, typ: typeU32, val: u32Value(1)}
	payload := rawProp{id: propPayload, typ: typeBytes, val: lenValue("")}
	for _, v := range []uint32{0, 1} {
		data := rawTree(1, 2, root(), rawNode{key: 2, kind: kindField, parent: 0, hash: 3, props: []rawProp{handler, payload, {id: propSecret, typ: typeU32, val: u32Value(v)}}})
		if _, err := abi.Decode(data); err != nil {
			t.Errorf("secret %d: %v", v, err)
		}
	}
	data := rawTree(1, 2, root(), rawNode{key: 2, kind: kindField, parent: 0, hash: 3, props: []rawProp{handler, payload, {id: propSecret, typ: typeU32, val: u32Value(2)}}})
	if got := outcome(data); got != "error invalid_secret 0\n" {
		t.Fatalf("secret 2: %q", got)
	}
}

func options(parts ...[]byte) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(len(parts))), bytes.Join(parts, nil)...)
}

func option(s string) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(len(s))), s...)
}

func TestMalformedOptionsAreRefused(t *testing.T) {
	handler := rawProp{id: propHandler, typ: typeU32, val: u32Value(1)}
	payload := rawProp{id: propPayload, typ: typeBytes, val: lenValue("")}
	for name, list := range map[string][]byte{
		"no count":       {},
		"short count":    {1, 0},
		"missing entry":  options(option("a"))[:4+4],
		"count overruns": append(binary.LittleEndian.AppendUint32(nil, 2), option("a")...),
		"entry overruns": append(binary.LittleEndian.AppendUint32(nil, 1), 9, 0, 0, 0, 'a'),
		"invalid utf8":   options([]byte{1, 0, 0, 0, 0xff}),
		"trailing":       append(options(option("a")), 0),
	} {
		props := []rawProp{handler, payload, {id: propOptions, typ: typeBytes, val: append(u32Value(uint32(len(list))), list...)}}
		data := rawTree(1, 2, root(), rawNode{key: 2, kind: kindSelect, parent: 0, hash: 3, props: props})
		if got := outcome(data); got != "error invalid_options 0\n" {
			t.Errorf("%s: %q", name, got)
		}
	}
	empty := options()
	props := []rawProp{handler, payload, {id: propOptions, typ: typeBytes, val: append(u32Value(uint32(len(empty))), empty...)}}
	if _, err := abi.Decode(rawTree(1, 2, root(), rawNode{key: 2, kind: kindSelect, parent: 0, hash: 3, props: props})); err != nil {
		t.Errorf("empty list: %v", err)
	}
}

func TestInputAndChangeEventsCarryTheEditedValue(t *testing.T) {
	input := abi.Event{Kind: abi.EventInput, Handler: 0x01020304, Payload: []byte("ab"), Value: []byte("xyz")}
	want := []byte{3, 4, 3, 2, 1, 2, 0, 0, 0, 'a', 'b', 3, 0, 0, 0, 'x', 'y', 'z'}
	if got := abi.EncodeEvent(input); !bytes.Equal(got, want) {
		t.Fatalf("input %x want %x", got, want)
	}
	for _, in := range []abi.Event{
		input,
		{Kind: abi.EventChange, Handler: 7, Payload: nil, Value: []byte("héllo")},
		{Kind: abi.EventInput, Handler: 1, Value: []byte{}},
	} {
		got, ok := view.DecodeEvent(abi.EncodeEvent(in))
		if !ok || got.Kind != in.Kind || got.Handler != in.Handler || !bytes.Equal(got.Payload, in.Payload) || !bytes.Equal(got.Value, in.Value) {
			t.Fatalf("got %+v %t want %+v", got, ok, in)
		}
	}
	if abi.EventInput != view.EventInput || abi.EventChange != view.EventChange {
		t.Fatal("the SDK does not export the kinds")
	}
}

func TestInputEventRejectsMalformedValue(t *testing.T) {
	good := abi.EncodeEvent(abi.Event{Kind: abi.EventInput, Handler: 1, Payload: []byte("p"), Value: []byte("v")})
	for name, in := range map[string][]byte{
		"no value length": good[:len(good)-5],
		"short value":     good[:len(good)-1],
		"trailing":        append(append([]byte{}, good...), 0),
	} {
		if _, ok := abi.DecodeEvent(in); ok {
			t.Errorf("%s: decoded", name)
		}
	}
}

func TestPressEventHasNoValue(t *testing.T) {
	press := abi.EncodeEvent(abi.Event{Kind: abi.EventPress, Handler: 1, Payload: []byte("x"), Value: []byte("ignored")})
	got, ok := abi.DecodeEvent(press)
	if !ok || got.Value != nil {
		t.Fatalf("%+v %t", got, ok)
	}
}
