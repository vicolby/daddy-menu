package codecgen

import (
	"bytes"
	"strconv"
	"text/template"
)

// EmitOdin renders the shell codec for s.
func EmitOdin(s Schema) ([]byte, error) {
	if err := s.Normalize(); err != nil {
		return nil, err
	}
	model := odinModelFrom(s)
	var buf bytes.Buffer
	if err := odinTmpl.Execute(&buf, model); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type odinModel struct {
	Package  string
	Order    string
	Max      string
	Consts   []odinConst
	Messages []odinMsg
}

type odinConst struct {
	Name  string
	Type  string
	Value string
}

type odinMsg struct {
	Name      string
	Snake     string
	KindConst string
	Size      int
	Fields    []odinField
}

type odinField struct {
	Name   string
	Type   string
	Offset int
	End    int
	U8     bool
}

func odinModelFrom(s Schema) odinModel {
	order := "Little"
	if s.Order == Big {
		order = "Big"
	}
	model := odinModel{
		Package: s.Package,
		Order:   order,
		Max:     strconv.FormatUint(uint64(s.MaxFrameBytes), 10),
	}
	for _, c := range s.Consts {
		model.Consts = append(model.Consts, odinConst{
			Name:  constName(c.Name),
			Type:  c.Type.odin(),
			Value: strconv.FormatUint(c.Value, 10),
		})
	}
	for _, m := range s.Messages {
		msg := odinMsg{
			Name:      m.Name,
			Snake:     snake(m.Name),
			KindConst: constName(m.kindName),
			Size:      m.size(),
		}
		off := 0
		for _, f := range m.Fields {
			sz := f.Type.size()
			msg.Fields = append(msg.Fields, odinField{
				Name:   snake(f.Name),
				Type:   f.Type.odin(),
				Offset: off,
				End:    off + sz,
				U8:     f.Type == U8,
			})
			off += sz
		}
		model.Messages = append(model.Messages, msg)
	}
	return model
}

var odinTmpl = template.Must(template.New("odin").Parse(odinSrc))

const odinSrc = `// Code generated, do not edit.

package {{.Package}}

import "core:encoding/endian"
import "core:io"

// BYTE_ORDER is the wire byte order.
BYTE_ORDER :: endian.Byte_Order.{{.Order}}

// MAX_FRAME_BYTES is the largest legal frame length.
// It counts the kind and the payload.
// A longer length is a protocol error and is not allocated.
MAX_FRAME_BYTES :: u32({{.Max}})
{{range .Consts}}{{.Name}} :: {{.Type}}({{.Value}})
{{end}}
{{range .Messages}}{{.Name}} :: struct {
{{range .Fields}}	{{.Name}}: {{.Type}},
{{end}}}
{{end}}
// Message is one typed frame payload.
Message :: union {
{{range .Messages}}	{{.Name}},
{{end}}}

// Error_Kind is the outcome of reading or writing one frame.
// .EOF means the connection closed before the next frame.
// .Closed means a short read or write: the connection closed mid-frame.
// .Protocol means the frame is oversized or malformed.
// .Unknown_Kind is a protocol error that carries the kind.
Error_Kind :: enum {
	None,
	EOF,
	Closed,
	Protocol,
	Unknown_Kind,
}

// Protocol_Reason distinguishes oversized and malformed frames.
Protocol_Reason :: enum {
	None,
	Oversized,
	Malformed,
}

// Error is the result of reading or writing one frame.
// On .Unknown_Kind, unknown_kind is the kind from the frame.
Error :: struct {
	kind: Error_Kind,
	reason: Protocol_Reason,
	unknown_kind: u16,
}

// read reads one typed message.
// Callers do not see frame lengths.
read :: proc(r: io.Reader) -> (msg: Message, err: Error) {
	hdr: [4]byte
	err.kind = read_frame_start(r, hdr[:])
	if err.kind != .None {
		return
	}
	frame_len, ok := endian.get_u32(hdr[:], BYTE_ORDER)
	if !ok || frame_len < 2 {
		err.kind = .Protocol
		err.reason = .Malformed
		return
	}
	if frame_len > MAX_FRAME_BYTES {
		err.kind = .Protocol
		err.reason = .Oversized
		return
	}
	body := make([]byte, int(frame_len))
	defer delete(body)
	err.kind = read_rest(r, body)
	if err.kind != .None {
		return
	}
	msg_kind, kind_ok := endian.get_u16(body[:2], BYTE_ORDER)
	if !kind_ok {
		err.kind = .Protocol
		err.reason = .Malformed
		return
	}
	payload := body[2:]
	switch msg_kind {
{{range .Messages}}	case {{.KindConst}}:
		msg, err = decode_{{.Snake}}(payload)
{{end}}	case:
		err.kind = .Unknown_Kind
		err.unknown_kind = msg_kind
	}
	return
}

// write writes one typed message.
// Callers do not see frame lengths.
write :: proc(w: io.Writer, msg: Message) -> (err: Error) {
	switch m in msg {
{{range .Messages}}	case {{.Name}}:
		return write_{{.Snake}}(w, m)
{{end}}	case:
		err.kind = .Protocol
		err.reason = .Malformed
		return
	}
}
{{range .Messages}}
@(private)
decode_{{.Snake}} :: proc(payload: []byte) -> (msg: Message, err: Error) {
	if len(payload) != {{.Size}} {
		err.kind = .Protocol
		err.reason = .Malformed
		return
	}
{{$name := .Name}}{{range $i, $f := .Fields}}{{if .U8}}	{{.Name}} := payload[{{.Offset}}]
{{else}}	{{.Name}}, ok_{{$i}} := endian.get_{{.Type}}(payload[{{.Offset}}:{{.End}}], BYTE_ORDER)
	if !ok_{{$i}} {
		err.kind = .Protocol
		err.reason = .Malformed
		return
	}
{{end}}{{end}}	msg = {{$name}}{
{{range .Fields}}		{{.Name}} = {{.Name}},
{{end}}	}
	return
}

@(private)
write_{{.Snake}} :: proc(w: io.Writer, m: {{.Name}}) -> (err: Error) {
	payload: [{{.Size}}]byte
{{range .Fields}}{{if .U8}}	payload[{{.Offset}}] = m.{{.Name}}
{{else}}	if !endian.put_{{.Type}}(payload[{{.Offset}}:{{.End}}], BYTE_ORDER, m.{{.Name}}) {
		err.kind = .Protocol
		err.reason = .Malformed
		return
	}
{{end}}{{end}}	return write_frame(w, {{.KindConst}}, payload[:])
}
{{end}}
@(private)
write_frame :: proc(w: io.Writer, kind: u16, payload: []byte) -> (err: Error) {
	n := u64(len(payload)) + 2
	if n > u64(MAX_FRAME_BYTES) {
		err.kind = .Protocol
		err.reason = .Oversized
		return
	}
	frame := make([]byte, 4 + len(payload) + 2)
	defer delete(frame)
	if !endian.put_u32(frame[0:4], BYTE_ORDER, u32(n)) {
		err.kind = .Protocol
		err.reason = .Malformed
		return
	}
	if !endian.put_u16(frame[4:6], BYTE_ORDER, kind) {
		err.kind = .Protocol
		err.reason = .Malformed
		return
	}
	copy(frame[6:], payload)
	err.kind = write_exact(w, frame)
	return
}

@(private)
read_frame_start :: proc(r: io.Reader, buf: []byte) -> Error_Kind {
	n, io_err := io.read_full(r, buf)
	if io_err == nil {
		return .None
	}
	if n == 0 && io_err == .EOF {
		return .EOF
	}
	return .Closed
}

@(private)
read_rest :: proc(r: io.Reader, buf: []byte) -> Error_Kind {
	if len(buf) == 0 {
		return .None
	}
	_, io_err := io.read_full(r, buf)
	if io_err == nil {
		return .None
	}
	return .Closed
}

@(private)
write_exact :: proc(w: io.Writer, buf: []byte) -> Error_Kind {
	if len(buf) == 0 {
		return .None
	}
	_, io_err := io.write_full(w, buf)
	if io_err == nil {
		return .None
	}
	return .Closed
}
`
