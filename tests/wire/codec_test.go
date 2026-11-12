package wire_test

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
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
	if len(s.Messages) != 2 {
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
