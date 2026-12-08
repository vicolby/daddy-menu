package wire_test

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"reflect"
	"runtime"
	"testing"

	"github.com/vicolby/daddy-menu/core/wire"
)

//go:embed testdata/hello.bin
var helloGolden []byte

//go:embed testdata/truncated.bin
var truncatedGolden []byte

//go:embed testdata/oversized.bin
var oversizedGolden []byte

//go:embed testdata/unknown_kind.bin
var unknownKindGolden []byte

//go:embed testdata/malformed.bin
var malformedGolden []byte

//go:embed testdata/bad_hello.bin
var badHelloGolden []byte

//go:embed testdata/visibility.bin
var visibilityGolden []byte

//go:embed testdata/bad_visibility.bin
var badVisibilityGolden []byte

// specHello is version 1.0 from the shell: length 7, kind 1, major 1, minor 0, role 1.
var specHello = []byte{
	7, 0, 0, 0,
	1, 0,
	1, 0,
	0, 0,
	1,
}

func shellHello() wire.Hello {
	return wire.Hello{
		ProtocolMajor: wire.ProtocolMajor,
		ProtocolMinor: wire.ProtocolMinor,
		Role:          wire.RoleShell,
	}
}

func TestSchema(t *testing.T) {
	if wire.MaxFrameBytes != 16<<20 {
		t.Fatalf("frame max %d", wire.MaxFrameBytes)
	}
	s := wire.Schema()
	if s.MaxFrameBytes != wire.MaxFrameBytes {
		t.Fatalf("schema max %d", s.MaxFrameBytes)
	}
	if len(s.Messages) != 15 {
		t.Fatalf("messages %d", len(s.Messages))
	}
	m := s.Messages[0]
	if m.Name != "Hello" || m.Kind != wire.KindHello {
		t.Fatalf("message %+v", m)
	}
	if len(m.Fields) != 3 || m.Fields[0].Name != "ProtocolMajor" || m.Fields[1].Name != "ProtocolMinor" || m.Fields[2].Name != "Role" {
		t.Fatalf("fields %+v", m.Fields)
	}
	v := s.Messages[1]
	if v.Name != "Visibility" || v.Kind != wire.KindVisibility || len(v.Fields) != 1 || v.Fields[0].Name != "Visible" {
		t.Fatalf("message %+v", v)
	}
	if wire.KindHello != 1 || wire.KindVisibility != 2 || wire.RoleShell != 1 || wire.RoleCore != 2 || wire.ProtocolMajor != 1 || wire.ProtocolMinor != 0 {
		t.Fatal("schema constants")
	}
}

func TestGoldenHello(t *testing.T) {
	if !bytes.Equal(helloGolden, specHello) {
		t.Fatalf("fixture %x", helloGolden)
	}
	var buf bytes.Buffer
	if err := wire.Write(&buf, shellHello()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), specHello) {
		t.Fatalf("encoded %x", buf.Bytes())
	}
	msg, err := wire.Read(bytes.NewReader(helloGolden))
	if err != nil {
		t.Fatal(err)
	}
	hello, ok := msg.(wire.Hello)
	if !ok || hello != shellHello() {
		t.Fatalf("decoded %#v", msg)
	}
}

// specVisible is the popover becoming visible: length 3, kind 2, visible 1.
var specVisible = []byte{
	3, 0, 0, 0,
	2, 0,
	1,
}

func TestGoldenVisibility(t *testing.T) {
	if !bytes.Equal(visibilityGolden, specVisible) {
		t.Fatalf("fixture %x", visibilityGolden)
	}
	var buf bytes.Buffer
	if err := wire.Write(&buf, wire.Visibility{Visible: true}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), specVisible) {
		t.Fatalf("encoded %x", buf.Bytes())
	}
	for _, visible := range []bool{true, false} {
		buf.Reset()
		if err := wire.Write(&buf, wire.Visibility{Visible: visible}); err != nil {
			t.Fatal(err)
		}
		msg, err := wire.Read(&buf)
		if err != nil {
			t.Fatal(err)
		}
		if msg != (wire.Visibility{Visible: visible}) {
			t.Fatalf("decoded %#v", msg)
		}
	}
}

func TestVisibilityRejectsANonBooleanByte(t *testing.T) {
	if want := frame(wire.KindVisibility, []byte{2}); !bytes.Equal(badVisibilityGolden, want) {
		t.Fatalf("fixture %x want %x", badVisibilityGolden, want)
	}
	_, err := wire.Read(bytes.NewReader(badVisibilityGolden))
	requireProtocol(t, err)
}

func TestRoundTrip(t *testing.T) {
	in := wire.Hello{ProtocolMajor: 9, ProtocolMinor: 8, Role: wire.RoleCore}
	var buf bytes.Buffer
	if err := wire.Write(&buf, in); err != nil {
		t.Fatal(err)
	}
	msg, err := wire.Read(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if msg != in {
		t.Fatalf("got %#v", msg)
	}
	_, err = wire.Read(&buf)
	if !errors.Is(err, wire.ErrClosed) || errors.Is(err, io.EOF) {
		t.Fatalf("after frame: %v", err)
	}
}

func TestTruncatedFrame(t *testing.T) {
	if !bytes.Equal(truncatedGolden, specHello[:len(specHello)-1]) {
		t.Fatalf("fixture %x", truncatedGolden)
	}
	_, err := wire.Read(bytes.NewReader(truncatedGolden))
	if !errors.Is(err, wire.ErrClosed) || errors.Is(err, wire.ErrProtocol) || errors.Is(err, io.EOF) {
		t.Fatalf("got %v", err)
	}
}

func TestOversizedFrame(t *testing.T) {
	maxPlusOne := []byte{1, 0, 0, 1}
	if !bytes.Equal(oversizedGolden, maxPlusOne) {
		t.Fatalf("fixture %x", oversizedGolden)
	}
	_, err := wire.Read(bytes.NewReader(oversizedGolden))
	requireProtocol(t, err)
	_, err = wire.Read(&pastReader{b: oversizedGolden})
	requireProtocol(t, err)
}

func TestUnknownKind(t *testing.T) {
	payload := []byte{1, 0, 0, 0, 1}
	want := frame(99, payload)
	if !bytes.Equal(unknownKindGolden, want) {
		t.Fatalf("fixture %x want %x", unknownKindGolden, want)
	}
	_, err := wire.Read(bytes.NewReader(unknownKindGolden))
	var unk *wire.UnknownKindError
	if !errors.As(err, &unk) || unk.Kind != 99 {
		t.Fatalf("got %v", err)
	}
	if !errors.Is(err, wire.ErrProtocol) {
		t.Fatal("unknown kind is not a protocol error")
	}
}

func TestMalformedFrame(t *testing.T) {
	if !bytes.Equal(malformedGolden, []byte{0, 0, 0, 0}) {
		t.Fatalf("fixture %x", malformedGolden)
	}
	_, err := wire.Read(bytes.NewReader(malformedGolden))
	requireProtocol(t, err)

	_, err = wire.Read(bytes.NewReader([]byte{1, 0, 0, 0}))
	requireProtocol(t, err)
}

func TestBadPayloadSize(t *testing.T) {
	want := frame(wire.KindHello, nil)
	if !bytes.Equal(badHelloGolden, want) {
		t.Fatalf("fixture %x want %x", badHelloGolden, want)
	}
	_, err := wire.Read(bytes.NewReader(badHelloGolden))
	requireProtocol(t, err)

	_, err = wire.Read(bytes.NewReader(frame(wire.KindHello, []byte{1, 0, 0, 0, 1, 2})))
	requireProtocol(t, err)
}

func TestZeroByteClose(t *testing.T) {
	_, err := wire.Read(bytes.NewReader(nil))
	if !errors.Is(err, wire.ErrClosed) || errors.Is(err, wire.ErrProtocol) || errors.Is(err, io.EOF) {
		t.Fatalf("got %v", err)
	}
}

func TestReadClosedPipe(t *testing.T) {
	for _, stage := range []struct {
		name   string
		prefix []byte
	}{
		{name: "header"},
		{name: "body", prefix: helloGolden[:4]},
	} {
		for _, closeErr := range []error{nil, io.ErrClosedPipe} {
			t.Run(stage.name+"/"+fmt.Sprint(closeErr), func(t *testing.T) {
				r, w := io.Pipe()
				defer r.Close()
				defer w.Close()
				go func() {
					if len(stage.prefix) > 0 {
						_, _ = w.Write(stage.prefix)
					}
					_ = w.CloseWithError(closeErr)
				}()
				msg, err := wire.Read(r)
				if msg != nil || !errors.Is(err, wire.ErrClosed) {
					t.Fatalf("got %#v, %v", msg, err)
				}
			})
		}
	}
}

func TestWriteClosedPipe(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := wire.Write(w, shellHello()); !errors.Is(err, wire.ErrClosed) {
		t.Fatalf("got %v", err)
	}
}

func TestFrameBoundary(t *testing.T) {
	maxLength := []byte{0, 0, 0, 1}
	_, err := wire.Read(bytes.NewReader(maxLength))
	if !errors.Is(err, wire.ErrClosed) || errors.Is(err, wire.ErrProtocol) {
		t.Fatalf("max length: %v", err)
	}

	_, err = wire.Read(bytes.NewReader([]byte{0xff, 0xff, 0xff, 0xff}))
	requireProtocol(t, err)
}

func TestReadContinuesAfterConsumedFrame(t *testing.T) {
	stream := append(append([]byte{}, malformedGolden...), helloGolden...)
	r := bytes.NewReader(stream)
	_, err := wire.Read(r)
	requireProtocol(t, err)
	msg, err := wire.Read(r)
	if err != nil {
		t.Fatal(err)
	}
	if msg != shellHello() {
		t.Fatalf("got %#v", msg)
	}

	stream = append(append([]byte{}, unknownKindGolden...), helloGolden...)
	r = bytes.NewReader(stream)
	_, err = wire.Read(r)
	var unk *wire.UnknownKindError
	if !errors.As(err, &unk) || unk.Kind != 99 {
		t.Fatal(err)
	}
	msg, err = wire.Read(r)
	if err != nil || msg != shellHello() {
		t.Fatalf("got %#v %v", msg, err)
	}
}

func TestBackToBack(t *testing.T) {
	core := wire.Hello{ProtocolMajor: 4, ProtocolMinor: 5, Role: wire.RoleCore}
	var buf bytes.Buffer
	if err := wire.Write(&buf, shellHello()); err != nil {
		t.Fatal(err)
	}
	if err := wire.Write(&buf, core); err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(buf.Bytes())
	first, err := wire.Read(r)
	if err != nil || first != shellHello() {
		t.Fatalf("first %#v %v", first, err)
	}
	second, err := wire.Read(r)
	if err != nil || second != core {
		t.Fatalf("second %#v %v", second, err)
	}
	_, err = wire.Read(r)
	if !errors.Is(err, wire.ErrClosed) {
		t.Fatalf("end: %v", err)
	}

	partial := append(append([]byte{}, buf.Bytes()...), specHello[:3]...)
	r = bytes.NewReader(partial)
	if _, err = wire.Read(r); err != nil {
		t.Fatal(err)
	}
	if _, err = wire.Read(r); err != nil {
		t.Fatal(err)
	}
	_, err = wire.Read(r)
	if !errors.Is(err, wire.ErrClosed) {
		t.Fatalf("truncated tail: %v", err)
	}
}

func TestWriteRejectsNonMessage(t *testing.T) {
	var buf bytes.Buffer
	if err := wire.Write(&buf, nil); !errors.Is(err, wire.ErrProtocol) {
		t.Fatalf("nil: %v", err)
	}
	hello := shellHello()
	if err := wire.Write(&buf, &hello); !errors.Is(err, wire.ErrProtocol) {
		t.Fatalf("pointer: %v", err)
	}
	if err := wire.Write(&buf, 1); !errors.Is(err, wire.ErrProtocol) {
		t.Fatalf("int: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("wrote %d bytes", buf.Len())
	}
}

func requireProtocol(t *testing.T, err error) {
	t.Helper()
	var unk *wire.UnknownKindError
	if !errors.Is(err, wire.ErrProtocol) || errors.As(err, &unk) {
		t.Fatalf("got %v", err)
	}
	if errors.Is(err, wire.ErrClosed) || errors.Is(err, io.EOF) {
		t.Fatalf("protocol error reported as closed: %v", err)
	}
}

func frame(kind uint16, payload []byte) []byte {
	n := 2 + len(payload)
	buf := make([]byte, 4+n)
	binary.LittleEndian.PutUint32(buf[:4], uint32(n))
	binary.LittleEndian.PutUint16(buf[4:6], kind)
	copy(buf[6:], payload)
	return buf
}

// pastReader fails if Read is asked for a byte that is not in b.
type pastReader struct {
	b   []byte
	off int
}

func (r *pastReader) Read(p []byte) (int, error) {
	if r.off >= len(r.b) {
		return 0, errors.New("read past frame header")
	}
	n := copy(p, r.b[r.off:])
	r.off += n
	return n, nil
}

// specTurnSubmit is composer text "hi": length 8, kind 3, text length 2, then the bytes.
var specTurnSubmit = []byte{
	8, 0, 0, 0,
	3, 0,
	2, 0, 0, 0, 'h', 'i',
}

// specTurnResult is a changed outcome with one created extension "a" titled "A", both actions available, and no detail:
// length 29, kind 5, outcome 1, one change (surface 1, name length 1 and "a", title length 1 and "A", kind 1, before
// length 0), can keep 1, can undo 1, detail length 0.
var specTurnResult = []byte{
	29, 0, 0, 0,
	5, 0,
	1,
	1, 0, 0, 0,
	1, 1, 0, 0, 0, 'a', 1, 0, 0, 0, 'A', 1, 0, 0, 0, 0,
	1, 1,
	0, 0, 0, 0,
}

// specWidgetTree is the tree bytes 1, 2, 3 for extension "a": length 14, kind 9, id length 1 and "a", tree length 3 and the bytes.
var specWidgetTree = []byte{
	14, 0, 0, 0,
	9, 0,
	1, 0, 0, 0, 'a',
	3, 0, 0, 0, 1, 2, 3,
}

// specWidgetList is the extensions "a" and "bc": length 17, kind 11, two ids each with its length and bytes.
var specWidgetList = []byte{
	17, 0, 0, 0,
	11, 0,
	2, 0, 0, 0,
	1, 0, 0, 0, 'a',
	2, 0, 0, 0, 'b', 'c',
}

func TestGoldenWidgetMessages(t *testing.T) {
	for _, c := range []struct {
		name string
		msg  any
		want []byte
	}{
		{"widget tree", wire.WidgetTree{ExtensionID: "a", Tree: []byte{1, 2, 3}}, specWidgetTree},
		{"widget removed", wire.WidgetRemoved{ExtensionID: "a"}, frame(wire.KindWidgetRemoved, []byte{1, 0, 0, 0, 'a'})},
		{"widget stopped", wire.WidgetStopped{ExtensionID: "a"}, frame(wire.KindWidgetStopped, []byte{1, 0, 0, 0, 'a'})},
		{"widget list", wire.WidgetList{Widgets: []wire.WidgetEntry{{ExtensionID: "a"}, {ExtensionID: "bc"}}}, specWidgetList},
		{"empty widget list", wire.WidgetList{Widgets: []wire.WidgetEntry{}}, frame(wire.KindWidgetList, []byte{0, 0, 0, 0})},
		{"input", wire.Input{ExtensionID: "a", Handler: 0x01020304, Payload: []byte{9, 8}, Value: []byte{}}, frame(wire.KindInput, []byte{1, 0, 0, 0, 'a', 4, 3, 2, 1, 2, 0, 0, 0, 9, 8, 0, 0, 0, 0, 0})},
		{"input without payload", wire.Input{ExtensionID: "a", Payload: []byte{}, Value: []byte{}}, frame(wire.KindInput, []byte{1, 0, 0, 0, 'a', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})},
		{"text input", wire.Input{ExtensionID: "a", Handler: 1, Payload: []byte{7}, Action: wire.InputText, Value: []byte("hi")}, frame(wire.KindInput, []byte{1, 0, 0, 0, 'a', 1, 0, 0, 0, 1, 0, 0, 0, 7, 1, 2, 0, 0, 0, 'h', 'i'})},
		{"choice input", wire.Input{ExtensionID: "a", Handler: 1, Payload: []byte{}, Action: wire.InputChoice, Value: []byte("b")}, frame(wire.KindInput, []byte{1, 0, 0, 0, 'a', 1, 0, 0, 0, 0, 0, 0, 0, 2, 1, 0, 0, 0, 'b'})},
		{"empty tree", wire.WidgetTree{ExtensionID: "a", Tree: []byte{}}, frame(wire.KindWidgetTree, []byte{1, 0, 0, 0, 'a', 0, 0, 0, 0})},
	} {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := wire.Write(&buf, c.msg); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(buf.Bytes(), c.want) {
				t.Fatalf("encoded %x want %x", buf.Bytes(), c.want)
			}
			msg, err := wire.Read(bytes.NewReader(c.want))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(msg, c.msg) {
				t.Fatalf("decoded %#v", msg)
			}
		})
	}
}

func TestMalformedWidgetPayloads(t *testing.T) {
	for _, c := range []struct {
		name    string
		kind    uint16
		payload []byte
	}{
		{"tree longer than the frame", wire.KindWidgetTree, []byte{1, 0, 0, 0, 'a', 4, 0, 0, 0, 1, 2, 3}},
		{"tree with no length", wire.KindWidgetTree, []byte{1, 0, 0, 0, 'a'}},
		{"tree count past the frame", wire.KindWidgetTree, []byte{1, 0, 0, 0, 'a', 0xff, 0xff, 0xff, 0x7f}},
		{"id that is not utf-8", wire.KindWidgetTree, []byte{1, 0, 0, 0, 0xff, 0, 0, 0, 0}},
		{"trailing bytes", wire.KindWidgetTree, []byte{1, 0, 0, 0, 'a', 0, 0, 0, 0, 9}},
		{"removed id that is not utf-8", wire.KindWidgetRemoved, []byte{1, 0, 0, 0, 0xff}},
		{"stopped id that is not utf-8", wire.KindWidgetStopped, []byte{1, 0, 0, 0, 0xff}},
		{"input handler cut short", wire.KindInput, []byte{1, 0, 0, 0, 'a', 4, 3}},
		{"input payload longer than the frame", wire.KindInput, []byte{1, 0, 0, 0, 'a', 0, 0, 0, 0, 4, 0, 0, 0, 1}},
		{"input id that is not utf-8", wire.KindInput, []byte{1, 0, 0, 0, 0xff, 0, 0, 0, 0, 0, 0, 0, 0}},
		{"list count past the frame", wire.KindWidgetList, []byte{0xff, 0xff, 0xff, 0x7f}},
		{"list record cut short", wire.KindWidgetList, []byte{1, 0, 0, 0, 5, 0, 0, 0, 'a'}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := wire.Read(bytes.NewReader(frame(c.kind, c.payload)))
			requireProtocol(t, err)
		})
	}
}

func TestGoldenTurnMessages(t *testing.T) {
	for _, c := range []struct {
		name string
		msg  any
		want []byte
	}{
		{"turn submit", wire.TurnSubmit{Text: "hi"}, specTurnSubmit},
		{"turn result", wire.TurnResult{
			Outcome: wire.OutcomeChanged,
			Changes: []wire.ChangeEntry{{Surface: wire.SurfaceExtension, Name: "a", Title: "A", Kind: wire.ChangeCreated}},
			CanKeep: true,
			CanUndo: true,
		}, specTurnResult},
		{"stop", wire.TurnStop{}, []byte{2, 0, 0, 0, 14, 0}},
		{"keep", wire.Keep{}, frame(wire.KindKeep, nil)},
		{"undo", wire.Undo{}, frame(wire.KindUndo, nil)},
	} {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := wire.Write(&buf, c.msg); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(buf.Bytes(), c.want) {
				t.Fatalf("encoded %x want %x", buf.Bytes(), c.want)
			}
			msg, err := wire.Read(bytes.NewReader(c.want))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(msg, c.msg) {
				t.Fatalf("decoded %#v", msg)
			}
		})
	}
}

func TestVariableLengthRoundTrip(t *testing.T) {
	for _, msg := range []any{
		wire.TurnStop{},
		wire.TurnSubmit{},
		wire.TurnSubmit{Text: "make a clock ☃ widget"},
		wire.TurnStatus{State: wire.TurnWorking, Detail: "editing main.go"},
		wire.TurnResult{Outcome: wire.OutcomeChangedNothing, Changes: []wire.ChangeEntry{}},
		wire.TurnResult{Changes: []wire.ChangeEntry{{}}},
		wire.TurnResult{Changes: []wire.ChangeEntry{{}, {}}},
		wire.TurnResult{
			Outcome: wire.OutcomeFailed,
			Changes: []wire.ChangeEntry{
				{Surface: wire.SurfaceExtension, Name: "clock", Title: "Clock ☃", Kind: wire.ChangeUpdated},
				{Surface: wire.SurfaceLayout, Name: "layout", Kind: wire.ChangeRemoved},
			},
			CanKeep: true,
			CanUndo: true,
			Detail:  "agent failed",
		},
		wire.ChangeActionResult{Action: wire.ActionUndo, Ok: false, Detail: "nothing to undo"},
		wire.ChangeActionResult{Action: wire.ActionKeep, Ok: false, Open: true, Detail: "HEAD moved"},
	} {
		var buf bytes.Buffer
		if err := wire.Write(&buf, msg); err != nil {
			t.Fatal(err)
		}
		got, err := wire.Read(&buf)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, msg) {
			t.Fatalf("got %#v want %#v", got, msg)
		}
		if buf.Len() != 0 {
			t.Fatalf("%d bytes left", buf.Len())
		}
	}
}

func TestMalformedVariableLengthPayloads(t *testing.T) {
	for _, c := range []struct {
		name    string
		kind    uint16
		payload []byte
	}{
		{"string longer than the frame", wire.KindTurnSubmit, []byte{3, 0, 0, 0, 'h', 'i'}},
		{"string with no length", wire.KindTurnSubmit, []byte{1, 0}},
		{"string that is not utf-8", wire.KindTurnSubmit, []byte{1, 0, 0, 0, 0xff}},
		{"trailing bytes", wire.KindTurnSubmit, []byte{0, 0, 0, 0, 'x'}},
		{"empty payload", wire.KindTurnStatus, nil},
		{"list count past the frame", wire.KindTurnResult, []byte{1, 0xff, 0xff, 0xff, 0x7f, 1, 1, 0, 0, 0}},
		{"list record cut short", wire.KindTurnResult, []byte{1, 1, 0, 0, 0, 1, 1, 0, 0, 0}},
		{"non-boolean can keep", wire.KindTurnResult, []byte{1, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0}},
		{"keep with a payload", wire.KindKeep, []byte{0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := wire.Read(bytes.NewReader(frame(c.kind, c.payload)))
			requireProtocol(t, err)
		})
	}
}

func TestWriteRefusesAFrameOverTheMaximum(t *testing.T) {
	var buf bytes.Buffer
	err := wire.Write(&buf, wire.TurnSubmit{Text: string(make([]byte, wire.MaxFrameBytes))})
	if !errors.Is(err, wire.ErrProtocol) {
		t.Fatalf("got %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("wrote %d bytes", buf.Len())
	}
}

func TestListCountIsBoundedBeforeAllocation(t *testing.T) {
	const remaining = 64 << 10
	for _, count := range []uint32{remaining/6 + 1, remaining, 0xffffffff} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			payload := make([]byte, 1+4+remaining)
			payload[0] = wire.OutcomeChanged
			binary.LittleEndian.PutUint32(payload[1:5], count)
			data := frame(wire.KindTurnResult, payload)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := wire.Read(bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			requireProtocol(t, err)
			if allocated := after.TotalAlloc - before.TotalAlloc; allocated > uint64(4*len(data)) {
				t.Fatalf("allocated %d bytes for a malformed %d-byte frame", allocated, len(data))
			}
		})
	}
}

func TestSessionChangesWireContract(t *testing.T) {
	want := []byte{21, 0, 0, 0, 15, 0, 1, 0, 0, 0, 1, 1, 0, 0, 0, 'a', 0, 0, 0, 0, 1, 0, 0, 0, 0}
	msg := wire.SessionChanges{Changes: []wire.ChangeEntry{{Surface: wire.SurfaceExtension, Name: "a", Kind: wire.ChangeCreated}}}
	var out bytes.Buffer
	if err := wire.Write(&out, msg); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("frame %v want %v", out.Bytes(), want)
	}
	got, err := wire.Read(bytes.NewReader(want))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, msg) {
		t.Fatalf("decoded %#v", got)
	}
}
