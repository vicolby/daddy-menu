package view

import (
	"github.com/vicolby/daddy-menu/sdk/abi"
)

// TableColumn describes one column of a Table: how it takes width, where it places its cells' content,
// and what it does with a cell that is too wide. Make one with Flex or Fixed and refine it with its methods.
type TableColumn struct{ abi.Column }

// Flex is a column that shares the width the fixed columns leave over, in proportion to weight: a column of weight 2 is
// twice as wide as one of weight 1. weight must be above zero. The column starts its cells' content at the left and wraps text.
func Flex(weight float32) TableColumn {
	return TableColumn{abi.Column{Align: abi.AlignStart, Overflow: abi.OverflowWrap, WidthKind: abi.WidthFlex, Width: weight}}
}

// Fixed is a column points wide. It narrows, together with the other fixed columns, only when the table is narrower than
// they are. points must be above zero. The column starts its cells' content at the left and wraps text.
func Fixed(points float32) TableColumn {
	return TableColumn{abi.Column{Align: abi.AlignStart, Overflow: abi.OverflowWrap, WidthKind: abi.WidthFixed, Width: points}}
}

// AlignStart places the content of text, badge, and status cells at the column's left edge. It is the default.
func (c TableColumn) AlignStart() TableColumn { c.Align = abi.AlignStart; return c }

// AlignCenter centers the content of text, badge, and status cells in the column.
func (c TableColumn) AlignCenter() TableColumn { c.Align = abi.AlignCenter; return c }

// AlignEnd places the content of text, badge, and status cells at the column's right edge, which suits numbers.
func (c TableColumn) AlignEnd() TableColumn { c.Align = abi.AlignEnd; return c }

// Wrap breaks a text or status label that is wider than the column over several lines. It is the default.
func (c TableColumn) Wrap() TableColumn { c.Overflow = abi.OverflowWrap; return c }

// Truncate keeps the first line of a text or status label that is wider than the column and ends it in an ellipsis.
func (c TableColumn) Truncate() TableColumn { c.Overflow = abi.OverflowTruncate; return c }

// Table shows rows and columns: columns names the columns from the left, and each of rows is a TableRow or TableHeader.
// A table is display only, so it takes no input. Its first row may be a header.
// A row with more cells than there are columns gives the extra columns the default: a flexible column of weight 1.
// An empty columns list gives every column the default.
// Text nodes in a header, including inside cell containers, use the emphasized style; other labels keep their usual styles.
// A wrapping column is never narrower than the longest word of its header's text, so a column title does not break
// inside a word: a fixed column widens to it and a flexible one takes it before sharing. A table too narrow for every
// such word keeps the widths its columns ask for. A truncating column cuts its title as it cuts any label.
// Column overflow applies to text and status labels inside cell containers too. Rows are told apart by a thin line between them.
func Table(columns []TableColumn, rows ...Node) Node {
	n := Node{kind: abi.KindTable, children: rows}
	if len(columns) > 0 {
		blob := make([]byte, 0, len(columns)*abi.ColumnSize)
		for _, c := range columns {
			blob = abi.AppendColumn(blob, c.Column)
		}
		n.props = appendBlob(nil, abi.PropColumns, abi.TypeBytes, blob)
		n.propCount = 1
	}
	return n
}

// TableRow is one row of a Table. Each of cells is one cell, from the left.
// Cells and their descendants must follow abi.KindTableRow's display-only restrictions; the encoded tree is refused otherwise.
func TableRow(cells ...Node) Node { return Node{kind: abi.KindTableRow, children: cells} }

// TableHeader is a TableRow drawn as a header: its text is emphasized. Put it first in a Table.
func TableHeader(cells ...Node) Node {
	n := TableRow(cells...)
	n.props = appendU32(nil, abi.PropHeader, 1)
	n.propCount = 1
	return n
}
