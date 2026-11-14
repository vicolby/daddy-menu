package codecgen

import (
	"bytes"
	_ "embed"
	"strconv"
	"text/template"
)

// EmitOdin renders the shell codec for s.
func EmitOdin(s Schema) ([]byte, error) {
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
	Records  []odinRecord
	Messages []odinMsg
}

type odinConst struct {
	Name  string
	Type  string
	Value string
}

// odinRecord is a List element type, emitted once however many messages use it.
type odinRecord struct {
	Name      string
	Snake     string
	Allocates bool
	Fields    []odinField
}

type odinMsg struct {
	Name      string
	Snake     string
	KindConst string
	Kind      uint16
	Allocates bool
	Fields    []odinField
}

// odinField is one field. Kind is u8, u16, bool, string, bytes, or list.
// A list field's Record names its element type and RecordSnake its destroy proc suffix.
type odinField struct {
	Name           string
	Type           string
	Kind           string
	Record         string
	RecordSnake    string
	RecordAllocate bool
	RecordMinBytes int
}

func odinModelFrom(s Schema) odinModel {
	model := odinModel{
		Package: s.Package,
		Order:   s.Order.odin,
		Max:     strconv.FormatUint(uint64(s.MaxFrameBytes), 10),
	}
	for _, c := range s.Consts {
		model.Consts = append(model.Consts, odinConst{
			Name:  constName(c.Name),
			Type:  c.Type.odin(),
			Value: strconv.FormatUint(c.Value, 10),
		})
	}
	seen := map[string]bool{}
	for _, m := range s.Messages {
		msg := odinMsg{
			Name:      adaCase(m.Name),
			Snake:     snake(m.Name),
			KindConst: constName("Kind" + m.Name),
			Kind:      m.Kind,
			Fields:    odinFields(m.Fields),
		}
		msg.Allocates = allocates(msg.Fields)
		for _, f := range m.Fields {
			if f.Type == List && !seen[f.Record.Name] {
				seen[f.Record.Name] = true
				fields := odinFields(f.Record.Fields)
				model.Records = append(model.Records, odinRecord{
					Name:      adaCase(f.Record.Name),
					Snake:     snake(f.Record.Name),
					Allocates: allocates(fields),
					Fields:    fields,
				})
			}
		}
		model.Messages = append(model.Messages, msg)
	}
	return model
}

func odinFields(fields []Field) []odinField {
	out := make([]odinField, 0, len(fields))
	for _, f := range fields {
		of := odinField{Name: snake(f.Name), Type: f.Type.odin(), Kind: f.Type.kind()}
		if f.Type == List {
			of.Record = adaCase(f.Record.Name)
			of.RecordSnake = snake(f.Record.Name)
			of.RecordAllocate = allocates(odinFields(f.Record.Fields))
			of.RecordMinBytes = f.Record.minBytes()
			of.Type = "[]" + of.Record
		}
		out = append(out, of)
	}
	return out
}

// allocates reports whether decoding fields allocates, so the decoded value needs a destroy.
func allocates(fields []odinField) bool {
	for _, f := range fields {
		if f.Kind == "string" || f.Kind == "bytes" || f.Kind == "list" {
			return true
		}
	}
	return false
}

//go:embed odin.tmpl
var odinSrc string

var odinTmpl = template.Must(template.New("odin").Parse(odinSrc))
