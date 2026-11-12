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
	Kind      uint16
	Size      int
	Fields    []odinField
}

type odinField struct {
	Name   string
	Type   string
	Offset int
	End    int
	U8     bool
	Bool   bool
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
	for _, m := range s.Messages {
		msg := odinMsg{
			Name:      m.Name,
			Snake:     snake(m.Name),
			KindConst: constName("Kind" + m.Name),
			Kind:      m.Kind,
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
				Bool:   f.Type == Bool,
			})
			off += sz
		}
		model.Messages = append(model.Messages, msg)
	}
	return model
}

//go:embed odin.tmpl
var odinSrc string

var odinTmpl = template.Must(template.New("odin").Parse(odinSrc))
