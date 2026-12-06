package codecgen

import (
	"bytes"
	_ "embed"
	"fmt"
	"text/template"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// maxPropID is the highest prop id the decoders' 64-bit seen mask can hold.
const maxPropID = 63

// EmitViewTree renders the shell's view tree decoder for s.
func EmitViewTree(s abi.Schema) ([]byte, error) {
	if err := checkViewTree(s); err != nil {
		return nil, err
	}
	model := viewTreeModel{
		Major:      s.Major,
		Minor:      s.Minor,
		RootParent: s.RootParent,
		TreeSize:   s.Tree.Size,
		NodeSize:   s.Node.Size,
		PropSize:   s.Prop.Size,
		TreeFields: viewFields(s.Tree),
		NodeFields: viewFields(s.Node),
		PropFields: viewFields(s.Prop),
		PropTypes:  viewMembers(s.PropTypes),
		States:     viewMembers(s.States),
		Icons:      viewMembers(s.Icons),
		ColumnSize: s.ColumnSize,
		Aligns:     viewMembers(s.Aligns),
		Overflows:  viewMembers(s.Overflows),
		WidthKinds: viewMembers(s.WidthKinds),
		Fits:       viewMembers(s.Fits),
		Masks:      viewMembers(s.Masks),
		Errors:     viewMembers(s.Errors),

		ImageMaxBytes: s.ImageMaxBytes,
		ImageMaxSide:  s.ImageMaxSide,
	}
	for _, k := range s.Kinds {
		model.Kinds = append(model.Kinds, viewKind{Name: adaCase(k.Name), Value: uint8(k.Value), Interactive: k.Interactive})
	}
	for _, p := range s.Props {
		model.Props = append(model.Props, viewProp{Name: adaCase(p.Name), ID: uint16(p.ID), Type: propTypeName(s, p.Type)})
	}
	var buf bytes.Buffer
	if err := viewTreeTmpl.Execute(&buf, model); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func checkViewTree(s abi.Schema) error {
	for _, r := range []abi.Record{s.Tree, s.Node, s.Prop} {
		off := 0
		for _, f := range r.Fields {
			if f.Offset != off {
				return fmt.Errorf("codecgen: field %s at offset %d, want %d", f.Name, f.Offset, off)
			}
			off += f.Type.Size()
		}
		if off != r.Size {
			return fmt.Errorf("codecgen: record size %d, fields end at %d", r.Size, off)
		}
	}
	for _, p := range s.Props {
		if p.ID > maxPropID {
			return fmt.Errorf("codecgen: prop %s id %d is above %d", p.Name, p.ID, maxPropID)
		}
	}
	return nil
}

type viewTreeModel struct {
	Major      uint16
	Minor      uint16
	RootParent uint32
	TreeSize   int
	NodeSize   int
	PropSize   int
	TreeFields []viewField
	NodeFields []viewField
	PropFields []viewField
	Kinds      []viewKind
	PropTypes  []viewMember
	Props      []viewProp
	States     []viewMember
	Icons      []viewMember
	ColumnSize int
	Aligns     []viewMember
	Overflows  []viewMember
	WidthKinds []viewMember
	Fits       []viewMember
	Masks      []viewMember
	Errors     []viewMember

	ImageMaxBytes uint32
	ImageMaxSide  uint32
}

type viewField struct {
	Name   string
	Type   string
	Offset int
	End    int
	U8     bool
}

type viewKind struct {
	Name        string
	Value       uint8
	Interactive bool
}

type viewProp struct {
	Name string
	ID   uint16
	Type string
}

type viewMember struct {
	Name  string
	Value uint64
}

func viewFields(r abi.Record) []viewField {
	out := make([]viewField, 0, len(r.Fields))
	for _, f := range r.Fields {
		out = append(out, viewField{
			Name:   snake(f.Name),
			Type:   scalarName(f.Type),
			Offset: f.Offset,
			End:    f.Offset + f.Type.Size(),
			U8:     f.Type == abi.U8,
		})
	}
	return out
}

func viewMembers(ms []abi.Member) []viewMember {
	out := make([]viewMember, 0, len(ms))
	for _, m := range ms {
		out = append(out, viewMember{Name: adaCase(m.Name), Value: m.Value})
	}
	return out
}

func scalarName(s abi.Scalar) string {
	return fmt.Sprintf("u%d", s.Size()*8)
}

func propTypeName(s abi.Schema, t abi.PropType) string {
	for _, m := range s.PropTypes {
		if m.Value == uint64(t) {
			return adaCase(m.Name)
		}
	}
	panic(fmt.Sprintf("codecgen: prop type %d is not in the schema", t))
}

// adaCase turns UnknownMajor into Unknown_Major, the Odin enum member style.
func adaCase(name string) string {
	var b []byte
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'A' && c <= 'Z' && i > 0 {
			b = append(b, '_')
		}
		b = append(b, c)
	}
	return string(b)
}

//go:embed viewtree.tmpl
var viewTreeSrc string

var viewTreeTmpl = template.Must(template.New("viewtree").Parse(viewTreeSrc))
