package wire_test

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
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
	if wire.Order() != binary.LittleEndian {
		t.Fatal("byte order")
	}
	s, err := wire.Schema()
	if err != nil {
		t.Fatal(err)
	}
	if s.MaxFrameBytes != wire.MaxFrameBytes {
		t.Fatalf("schema max %d", s.MaxFrameBytes)
	}
	if len(s.Messages) != 1 {
		t.Fatalf("messages %d", len(s.Messages))
	}
	m := s.Messages[0]
	if m.Name != "Hello" || m.Kind != wire.KindHello {
		t.Fatalf("message %+v", m)
	}
	if len(m.Fields) != 3 || m.Fields[0].Name != "ProtocolMajor" || m.Fields[1].Name != "ProtocolMinor" || m.Fields[2].Name != "Role" {
		t.Fatalf("fields %+v", m.Fields)
	}
	if wire.KindHello != 1 || wire.RoleShell != 1 || wire.RoleCore != 2 || wire.ProtocolMajor != 1 || wire.ProtocolMinor != 0 {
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
	if !errors.Is(err, io.EOF) || errors.Is(err, wire.ErrClosed) {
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
	var want [4]byte
	wire.Order().PutUint32(want[:], wire.MaxFrameBytes+1)
	if !bytes.Equal(oversizedGolden, want[:]) {
		t.Fatalf("fixture %x", oversizedGolden)
	}
	_, err := wire.Read(bytes.NewReader(oversizedGolden))
	requireProtocol(t, err, wire.ProtocolOversized)
	_, err = wire.Read(&pastReader{b: oversizedGolden})
	requireProtocol(t, err, wire.ProtocolOversized)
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
	var plain *wire.ProtocolError
	if errors.As(err, &plain) {
		t.Fatal("unknown kind lost its kind")
	}
}

func TestMalformedFrame(t *testing.T) {
	if !bytes.Equal(malformedGolden, []byte{0, 0, 0, 0}) {
		t.Fatalf("fixture %x", malformedGolden)
	}
	_, err := wire.Read(bytes.NewReader(malformedGolden))
	requireProtocol(t, err, wire.ProtocolMalformed)

	var short [4]byte
	wire.Order().PutUint32(short[:], 1)
	_, err = wire.Read(bytes.NewReader(short[:]))
	requireProtocol(t, err, wire.ProtocolMalformed)
}

func TestBadPayloadSize(t *testing.T) {
	want := frame(wire.KindHello, nil)
	if !bytes.Equal(badHelloGolden, want) {
		t.Fatalf("fixture %x want %x", badHelloGolden, want)
	}
	_, err := wire.Read(bytes.NewReader(badHelloGolden))
	requireProtocol(t, err, wire.ProtocolMalformed)

	_, err = wire.Read(bytes.NewReader(frame(wire.KindHello, []byte{1, 0, 0, 0, 1, 2})))
	requireProtocol(t, err, wire.ProtocolMalformed)
}

func TestCleanEOF(t *testing.T) {
	_, err := wire.Read(bytes.NewReader(nil))
	if !errors.Is(err, io.EOF) || errors.Is(err, wire.ErrClosed) {
		t.Fatalf("got %v", err)
	}
}

func TestFrameBoundary(t *testing.T) {
	var hdr [4]byte
	wire.Order().PutUint32(hdr[:], wire.MaxFrameBytes)
	_, err := wire.Read(bytes.NewReader(hdr[:]))
	if !errors.Is(err, wire.ErrClosed) {
		t.Fatalf("max length: %v", err)
	}
	var pe *wire.ProtocolError
	if errors.As(err, &pe) {
		t.Fatal("the maximum itself is not oversized")
	}

	wire.Order().PutUint32(hdr[:], ^uint32(0))
	_, err = wire.Read(bytes.NewReader(hdr[:]))
	requireProtocol(t, err, wire.ProtocolOversized)
}

func TestReadContinuesAfterConsumedFrame(t *testing.T) {
	stream := append(append([]byte{}, malformedGolden...), helloGolden...)
	r := bytes.NewReader(stream)
	_, err := wire.Read(r)
	requireProtocol(t, err, wire.ProtocolMalformed)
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
	if !errors.Is(err, io.EOF) {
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
	if err := wire.Write(&buf, nil); err == nil || errors.Is(err, wire.ErrProtocol) {
		t.Fatalf("nil: %v", err)
	}
	hello := shellHello()
	if err := wire.Write(&buf, &hello); err == nil || errors.Is(err, wire.ErrProtocol) {
		t.Fatalf("pointer: %v", err)
	}
	if err := wire.Write(&buf, 1); err == nil || errors.Is(err, wire.ErrProtocol) {
		t.Fatalf("int: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("wrote %d bytes", buf.Len())
	}
}

func requireProtocol(t *testing.T, err error, reason wire.ProtocolReason) {
	t.Helper()
	var pe *wire.ProtocolError
	if !errors.As(err, &pe) || pe.Reason != reason || !errors.Is(err, wire.ErrProtocol) {
		t.Fatalf("got %v", err)
	}
	if errors.Is(err, wire.ErrClosed) || errors.Is(err, io.EOF) {
		t.Fatalf("protocol error reported as closed: %v", err)
	}
}

func frame(kind uint16, payload []byte) []byte {
	n := 2 + len(payload)
	buf := make([]byte, 4+n)
	wire.Order().PutUint32(buf[:4], uint32(n))
	wire.Order().PutUint16(buf[4:6], kind)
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
