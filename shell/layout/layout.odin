// Package layout positions every node of a decoded view tree for an available width.
// It is pure: text is measured through a Measurer, and every spacing and size comes from tokens.
//
// Box and column stack their children, box with no gap; a row places them side by side.
// Flow children of a stack take its full width. A row gives each child its preferred width, shares what is left among the
// children that grow (containers and progress), and when space runs short shrinks text, statuses, and containers before labels.
// Card headers keep enough width for their icon and optional time. This requirement propagates through containers,
// so the root can exceed the available width when the headers cannot fit.
// Text and status text wrap at spaces and break an unbroken word at a measurer-supplied boundary, so the node grows to
// the height of its lines; card titles, badge labels, and labels on text buttons stay on one line and end in an ellipsis when cut short.
// Table column behavior is documented in sdk/view/table.go; row spacing and separators in ARCHITECTURE.md's Rendering section.
// An image takes the box its props name and sits at the left of its slot; a slot narrower than the box shrinks it, keeping its
// proportions. In a row an image keeps its width and the text beside it shrinks first.
// Children of a leaf kind take no space and carry no runs.
package layout

import "core:math"
import "core:mem"
import "core:strings"
import abi "../abi"
import "../tokens"

// FIT_WINDOW is the first prefix length, in bytes, offered to Measurer.fit; it doubles while the whole window fits,
// so a line costs time in proportion to its own length, not to the rest of the text.
@(private)
FIT_WINDOW :: 256

@(private)
TIME_RIGHT_INSET :: tokens.ICON_BUTTON_INSET + tokens.ICON_BUTTON_SIZE + tokens.CARD_TIME_GAP

Rect :: struct {
	x, y, w, h: f32,
}

// Font_Metrics is the vertical extent of one text style. A line is ascent + descent + leading tall.
Font_Metrics :: struct {
	ascent:  f32,
	descent: f32,
	leading: f32,
}

// Measurer is text measurement as a dependency.
// width is the advance width of text set on one line in style.
// fit is the byte length of the longest prefix of text whose width is at most max_width.
// It must end on a UTF-8 code point boundary; shaping adapters preserve whole clusters.
// metrics is style's vertical extent.
Measurer :: struct {
	data:    rawptr,
	width:   proc(data: rawptr, text: string, style: tokens.Text_Style) -> f32,
	fit:     proc(data: rawptr, text: string, style: tokens.Text_Style, max_width: f32) -> int,
	metrics: proc(data: rawptr, style: tokens.Text_Style) -> Font_Metrics,
}

// Text_Run is one line of text to draw. text aliases the view tree's input except for .Icon runs,
// which reference static host glyphs from tokens and remain valid after the view tree's input is freed.
// When ellipsis is set, tokens.ELLIPSIS follows text, and width covers both.
// x and y are the top left of the line, and baseline is the y of its baseline.
Text_Run :: struct {
	node:     int,
	style:    tokens.Text_Style,
	text:     string,
	ellipsis: bool,
	x:        f32,
	y:        f32,
	baseline: f32,
	width:    f32,
}

// Node is where one view tree node sits, and its runs, runs[first_run:][:run_count].
// lead is the height of a status node's first line band, the strip its dot centers in; it is 0 for every other kind.
Node :: struct {
	rect:      Rect,
	first_run: int,
	run_count: int,
	lead:      f32,
}

// Tree is a laid-out view tree. nodes[i] is the view tree's nodes[i], and the root spans at least the available width.
// Runs are in pre-order. Tree is valid while the view tree's input is.
Tree :: struct {
	nodes: []Node,
	runs:  []Text_Run,
}

// destroy frees a laid-out tree. allocator is the one given to layout.
destroy :: proc(tree: Tree, allocator := context.allocator) {
	delete(tree.nodes, allocator)
	delete(tree.runs, allocator)
}

@(private)
Context :: struct {
	view:         abi.Tree,
	m:            Measurer,
	line_height:  [tokens.Text_Style]f32,
	ascent:       [tokens.Text_Style]f32,
	nodes:        []Node,
	runs:         [dynamic]Text_Run,
	first_child:  []int,
	next_sibling: []int,
	shown:        []bool,
	min:          []f32,
	required:     []f32,
	pref:         []f32,
	head:         []f32,
	// cell_x is the x of a table cell from its row's left edge, and cell_col its column's index.
	cell_x:       []f32,
	cell_col:     []int,
	// title_word is the width of the longest word of a text cell in a table's header row, and 0 for any other node.
	title_word:   []f32,
}

// layout positions every node of tree, a tree abi.decode returned, using available_width and the header sizing rules above.
// A width that is negative or not finite is zero. An empty tree lays out to an empty tree.
// On error the returned tree is empty and owns nothing.
layout :: proc(tree: abi.Tree, available_width: f32, m: Measurer, allocator := context.allocator) -> (out: Tree, err: mem.Allocator_Error) {
	n := len(tree.nodes)
	if n == 0 {
		return
	}
	c := Context {
		view = tree,
		m    = m,
	}
	for style in tokens.Text_Style {
		metrics := m.metrics(m.data, style)
		c.ascent[style] = sane(metrics.ascent)
		c.line_height[style] = sane(metrics.ascent) + sane(metrics.descent) + sane(metrics.leading)
	}

	c.nodes = make([]Node, n, allocator) or_return
	defer if err != nil {
		delete(c.nodes, allocator)
	}
	c.runs = make([dynamic]Text_Run, 0, n, allocator) or_return
	defer if err != nil {
		delete(c.runs)
	}
	c.first_child = make([]int, n, allocator) or_return
	defer delete(c.first_child, allocator)
	c.next_sibling = make([]int, n, allocator) or_return
	defer delete(c.next_sibling, allocator)
	c.shown = make([]bool, n, allocator) or_return
	defer delete(c.shown, allocator)
	c.min = make([]f32, n, allocator) or_return
	defer delete(c.min, allocator)
	c.required = make([]f32, n, allocator) or_return
	defer delete(c.required, allocator)
	c.pref = make([]f32, n, allocator) or_return
	defer delete(c.pref, allocator)
	c.head = make([]f32, n, allocator) or_return
	defer delete(c.head, allocator)

	c.cell_x = make([]f32, n, allocator) or_return
	defer delete(c.cell_x, allocator)
	c.cell_col = make([]int, n, allocator) or_return
	defer delete(c.cell_col, allocator)
	c.title_word = make([]f32, n, allocator) or_return
	defer delete(c.title_word, allocator)

	link(&c, allocator) or_return
	for i := n - 1; i >= 0; i -= 1 {
		if c.shown[i] {
			intrinsic(&c, i)
		}
	}
	c.nodes[0].rect.w = max(sane(available_width), c.required[0])
	for i in 0 ..< n {
		if c.shown[i] {
			assign_widths(&c, i)
		}
	}
	for i in 0 ..< n {
		if c.shown[i] {
			leaf_content(&c, i) or_return
		}
	}
	for i := n - 1; i >= 0; i -= 1 {
		if c.shown[i] {
			container_height(&c, i)
		}
	}
	for i in 0 ..< n {
		position(&c, i)
	}

	// The slice in the tree loses the capacity, so destroy can only free an exact fit.
	shrink(&c.runs) or_return
	out = Tree {
		nodes = c.nodes,
		runs  = c.runs[:],
	}
	return
}

// link builds child lists and marks the nodes that take space: the root and every child of a shown container.
@(private)
link :: proc(c: ^Context, allocator: mem.Allocator) -> mem.Allocator_Error {
	last_child := make([]int, len(c.nodes), allocator) or_return
	defer delete(last_child, allocator)
	for i in 0 ..< len(c.nodes) {
		c.first_child[i] = -1
		c.next_sibling[i] = -1
		last_child[i] = -1
	}
	c.shown[0] = true
	for i in 1 ..< len(c.nodes) {
		parent := int(c.view.nodes[i].parent)
		if u64(c.view.nodes[i].parent) >= u64(i) {
			continue
		}
		if last_child[parent] < 0 {
			c.first_child[parent] = i
		} else {
			c.next_sibling[last_child[parent]] = i
		}
		last_child[parent] = i
		c.shown[i] = c.shown[parent] && is_container(c.view.nodes[parent].kind)
	}
	return nil
}

// intrinsic sets the narrowest width a node takes before its labels are cut, and the width it takes unconstrained.
@(private)
intrinsic :: proc(c: ^Context, i: int) {
	kind := c.view.nodes[i].kind
	text := text_prop(c.view, i)
	switch kind {
	case .Text:
		style := text_style(c, i)
		c.min[i] = 0
		c.pref[i] = text_width(c, text, style)
		if cell, _ := table_cell(c, i); cell == i && style == .Title {
			rest := text
			for word in strings.fields_iterator(&rest) {
				c.title_word[i] = max(c.title_word[i], measure(c.m, word, .Title))
			}
		}
	case .Badge:
		c.pref[i] = label_width(c, text, .Label) + 2 * tokens.BADGE_PADDING_X
		c.min[i] = c.pref[i]
	case .Button:
		c.pref[i] = label_width(c, text, .Body) + 2 * tokens.BUTTON_PADDING_X
		c.min[i] = c.pref[i]
	case .Icon_Button:
		return
	case .Image:
		box, _ := image_box(c.view, i)
		c.pref[i] = box
		c.min[i] = box
	case .Field:
		c.min[i] = tokens.FIELD_MIN_WIDTH
		c.pref[i] = tokens.FIELD_MIN_WIDTH
	case .Select:
		// A select keeps room for its chevron and the start of its value, and asks for the whole value.
		chevron := text_width(c, tokens.ICON_GLYPH_CHEVRON, .Icon)
		c.min[i] = tokens.FIELD_MIN_WIDTH
		c.pref[i] = max(tokens.FIELD_MIN_WIDTH, text_width(c, text, .Body) + chevron + 3 * tokens.FIELD_PADDING_X)
	case .Status:
		c.pref[i] = tokens.STATUS_DOT
		c.min[i] = c.pref[i]
		if text != "" {
			c.pref[i] += tokens.STATUS_GAP + text_width(c, text, .Body)
			c.min[i] += tokens.STATUS_GAP
		}
	case .Progress:
		c.min[i] = tokens.PROGRESS_MIN_WIDTH
		c.pref[i] = tokens.PROGRESS_MIN_WIDTH
	case .Box, .Column, .Card:
		lo, hi: f32
		anchored := false
		for child := c.first_child[i]; child >= 0; child = c.next_sibling[child] {
			if is_anchored(c, child) {
				anchored = true
				continue
			}
			lo = max(lo, c.min[child])
			hi = max(hi, c.pref[child])
			c.required[i] = max(c.required[i], c.required[child])
		}
		if kind == .Card {
			title := label_width(c, text, .Title)
			time_w := time_width(c, i)
			lo += 2 * tokens.CARD_PADDING
			hi = max(hi, title) + 2 * tokens.CARD_PADDING
			if c.required[i] > 0 {
				c.required[i] += 2 * tokens.CARD_PADDING
			}
			if anchored {
				// The title stops short of the corner header, which keeps its inset from the right edge.
				// The time is never cut, so the card is at least as wide as the time, its gap to the button, and the padding.
				c.required[i] = max(c.required[i], 2 * tokens.ICON_BUTTON_INSET + tokens.ICON_BUTTON_SIZE)
				if time_w > 0 {
					c.required[i] = max(c.required[i], tokens.CARD_PADDING + time_w + TIME_RIGHT_INSET)
				}
				lo = max(lo, c.required[i])
				if title > 0 {
					hi = max(hi, tokens.CARD_PADDING + title + header_reserve(time_w))
				}
				hi = max(hi, lo)
			}
		}
		c.min[i] = lo
		c.pref[i] = hi
	case .Table:
		tm := table_metrics(c, i, math.F32_MAX)
		lo, hi, flex: f32
		for j in 0 ..< tm.count {
			col := abi.column_at(tm.columns, j)
			if col.width_kind == .Fixed {
				lo += col.width
				hi += max(col.width, header_floor(c, tm, j))
				continue
			}
			pref: f32
			for row := c.first_child[i]; row >= 0; row = c.next_sibling[row] {
				if cell := nth_child(c, row, j); cell >= 0 {
					pref = max(pref, c.pref[cell])
				}
			}
			// A column of weight w is flex_space * w / flex_total wide, so the flex space that fits this
			// column's content and keeps every column's share is content * flex_total / w.
			flex = max(flex, pref * tm.flex_total / col.width)
		}
		hi += flex
		if tm.count > 1 {
			lo += tm.gap * f32(tm.count - 1)
			hi += tm.gap * f32(tm.count - 1)
		}
		c.min[i] = lo
		c.pref[i] = hi
	case .Table_Row:
		return
	case .Row:
		lo, hi: f32
		count := 0
		for child := c.first_child[i]; child >= 0; child = c.next_sibling[child] {
			lo += c.min[child]
			hi += c.pref[child]
			c.required[i] += c.required[child]
			count += 1
		}
		if count > 1 {
			lo += tokens.GAP * f32(count - 1)
			hi += tokens.GAP * f32(count - 1)
			if c.required[i] > 0 {
				c.required[i] += tokens.GAP * f32(count - 1)
			}
		}
		c.min[i] = lo
		c.pref[i] = hi
	}
}

// assign_widths gives each child of a shown container its width.
@(private)
assign_widths :: proc(c: ^Context, i: int) {
	w := c.nodes[i].rect.w
	#partial switch c.view.nodes[i].kind {
	case .Box, .Column:
		for child := c.first_child[i]; child >= 0; child = c.next_sibling[child] {
			c.nodes[child].rect.w = w
		}
	case .Card:
		inner := max(0, w - 2 * tokens.CARD_PADDING)
		for child := c.first_child[i]; child >= 0; child = c.next_sibling[child] {
			c.nodes[child].rect.w = tokens.ICON_BUTTON_SIZE if is_anchored(c, child) else inner
		}
	case .Row:
		distribute(c, i, w)
	case .Table:
		assign_table(c, i, w)
	}
}

// Table_Metrics is how a table of width w divides into columns.
// A wrapping column's title is not broken inside a word while the table has room for every one: when the longest word of
// each such column's header fits, the column is at least as wide as that word, and floors is set. A fixed column is then the larger
// of its width and its floor, and all fixed columns scale by fixed_scale when they alone overflow. A flexible column takes
// unit points per unit of weight, or its floor when that is wider; the floored columns leave the rest to the others.
@(private)
Table_Metrics :: struct {
	columns:     []byte,
	count:       int,
	gap:         f32,
	header:      int,
	floors:      bool,
	fixed_scale: f32,
	unit:        f32,
	flex_total:  f32,
}

@(private)
table_metrics :: proc(c: ^Context, table: int, w: f32) -> (m: Table_Metrics) {
	m.columns = columns_prop(c.view, table)
	m.count = len(m.columns) / abi.COLUMN_SIZE
	m.header = -1
	for row := c.first_child[table]; row >= 0; row = c.next_sibling[row] {
		if m.header < 0 && is_header_row(c.view, row) {
			m.header = row
		}
		cells := 0
		for cell := c.first_child[row]; cell >= 0; cell = c.next_sibling[cell] {
			cells += 1
		}
		m.count = max(m.count, cells)
	}
	if m.count == 0 {
		return
	}
	if m.count > 1 {
		m.gap = min(tokens.TABLE_COLUMN_GAP, w / f32(m.count - 1))
	}
	avail := max(0, w - m.gap * f32(m.count - 1))
	floored: f32
	for j in 0 ..< m.count {
		col := abi.column_at(m.columns, j)
		floor := header_floor(c, m, j)
		floored += max(col.width, floor) if col.width_kind == .Fixed else floor
	}
	m.floors = floored <= avail
	fixed: f32
	for j in 0 ..< m.count {
		col := abi.column_at(m.columns, j)
		if col.width_kind == .Fixed {
			fixed += max(col.width, column_floor(c, m, j))
		} else {
			m.flex_total += col.width
		}
	}
	m.fixed_scale = 1
	if fixed > avail {
		m.fixed_scale = avail / fixed
	}
	if m.flex_total <= 0 {
		return
	}
	// The unit only falls as more columns reach their floors, so this settles within one pass per column.
	space := max(0, avail - fixed * m.fixed_scale)
	m.unit = space / m.flex_total
	for _ in 0 ..< m.count {
		pinned, free: f32
		for j in 0 ..< m.count {
			col := abi.column_at(m.columns, j)
			if col.width_kind == .Fixed {
				continue
			}
			if floor := column_floor(c, m, j); floor > m.unit * col.width {
				pinned += floor
			} else {
				free += col.width
			}
		}
		unit := max(0, space - pinned) / free if free > 0 else 0
		if unit >= m.unit {
			break
		}
		m.unit = unit
	}
	return
}

@(private)
column_width :: proc(c: ^Context, m: Table_Metrics, j: int) -> f32 {
	col := abi.column_at(m.columns, j)
	floor := column_floor(c, m, j)
	if col.width_kind == .Fixed {
		return max(col.width, floor) * m.fixed_scale
	}
	return max(floor, m.unit * col.width)
}

// column_floor is the narrowest column j of a table may be, or 0 when the table cannot keep every header word whole.
@(private)
column_floor :: proc(c: ^Context, m: Table_Metrics, j: int) -> f32 {
	return header_floor(c, m, j) if m.floors else 0
}

// header_floor is the width of the longest word of the text in the header row's cell of wrapping column j, or 0 when
// there is no header row, that cell is not text, or the column truncates, which cuts a title as it cuts any label.
@(private)
header_floor :: proc(c: ^Context, m: Table_Metrics, j: int) -> f32 {
	if m.header < 0 || abi.column_at(m.columns, j).overflow != .Wrap {
		return 0
	}
	cell := nth_child(c, m.header, j)
	return c.title_word[cell] if cell >= 0 else 0
}

// assign_table gives each row of a table the table's width, and each cell its width and its x within the row.
// A badge or status takes its own width, or its column's when that is narrower, and sits where its column aligns it.
@(private)
assign_table :: proc(c: ^Context, table: int, w: f32) {
	tm := table_metrics(c, table, w)
	for row := c.first_child[table]; row >= 0; row = c.next_sibling[row] {
		c.nodes[row].rect.w = w
		x: f32
		j := 0
		for cell := c.first_child[row]; cell >= 0; cell = c.next_sibling[cell] {
			col_w := column_width(c, tm, j)
			width := col_w
			#partial switch c.view.nodes[cell].kind {
			case .Badge, .Status:
				width = min(col_w, c.pref[cell])
			}
			offset: f32
			#partial switch abi.column_at(tm.columns, j).align {
			case .Center:
				offset = (col_w - width) / 2
			case .End:
				offset = col_w - width
			}
			c.cell_x[cell] = x + offset
			c.cell_col[cell] = j
			c.nodes[cell].rect.w = width
			x += col_w + tm.gap
			j += 1
		}
	}
}

// distribute splits a row's width among its children.
@(private)
distribute :: proc(c: ^Context, row: int, w: f32) {
	count, growing := 0, 0
	sum_min, sum_pref, sum_required: f32
	for child := c.first_child[row]; child >= 0; child = c.next_sibling[child] {
		count += 1
		sum_min += c.min[child]
		sum_pref += c.pref[child]
		sum_required += c.required[child]
		if grows(c.view.nodes[child].kind) {
			growing += 1
		}
	}
	if count == 0 {
		return
	}
	avail := max(0, w - row_gap(w, count) * f32(count - 1))
	for child := c.first_child[row]; child >= 0; child = c.next_sibling[child] {
		lo, hi := c.min[child], c.pref[child]
		width: f32
		switch {
		case sum_pref <= avail:
			width = hi
			if growing > 0 && grows(c.view.nodes[child].kind) {
				width += (avail - sum_pref) / f32(growing)
			}
		case sum_min <= avail:
			width = lo + (hi - lo) * (avail - sum_min) / (sum_pref - sum_min)
		case:
			floor := c.required[child]
			width = floor + (lo - floor) * max(0, avail - sum_required) / (sum_min - sum_required)
		}
		c.nodes[child].rect.w = width
	}
}

// leaf_content lays out a shown node's own text and sets the height of a leaf, or of a card's header.
@(private)
leaf_content :: proc(c: ^Context, i: int) -> mem.Allocator_Error {
	node := &c.nodes[i]
	node.first_run = len(c.runs)
	w := node.rect.w
	text := text_prop(c.view, i)
	#partial switch c.view.nodes[i].kind {
	case .Text:
		style := text_style(c, i)
		col, in_cell := cell_column(c, i)
		if in_cell && col.overflow == .Truncate {
			label(c, i, text, style, 0, 0, w) or_return
			node.rect.h = c.line_height[style] if text != "" else 0
		} else {
			node.rect.h = wrap(c, i, text, w, 0, 0, style) or_return
		}
		if in_cell {
			align_runs(c, node.first_run, w, col.align)
		}
	case .Badge:
		lh := c.line_height[.Label]
		node.rect.h = lh + 2 * tokens.BADGE_PADDING_Y
		label(c, i, text, .Label, tokens.BADGE_PADDING_X, tokens.BADGE_PADDING_Y, w - 2 * tokens.BADGE_PADDING_X) or_return
	case .Button:
		lh := c.line_height[.Body]
		node.rect.h = lh + 2 * tokens.BUTTON_PADDING_Y
		label(c, i, text, .Body, tokens.BUTTON_PADDING_X, tokens.BUTTON_PADDING_Y, w - 2 * tokens.BUTTON_PADDING_X) or_return
	case .Icon_Button:
		node.rect.h = tokens.ICON_BUTTON_SIZE
		glyph := tokens.ICON_GLYPH_REFRESH
		gw := measure(c.m, glyph, .Icon)
		gy := (tokens.ICON_BUTTON_SIZE - c.line_height[.Icon]) / 2
		append(&c.runs, Text_Run {
			node     = i,
			style    = .Icon,
			text     = glyph,
			x        = max(0, (w - gw) / 2),
			y        = gy,
			baseline = gy + c.ascent[.Icon],
			width    = gw,
		}) or_return
	case .Field:
		node.rect.h = c.line_height[.Body] + 2 * tokens.FIELD_PADDING_Y
	case .Select:
		node.rect.h = c.line_height[.Body] + 2 * tokens.FIELD_PADDING_Y
		// The chevron sits at the right edge and the value takes what is left of the row, cut with an ellipsis.
		gw := measure(c.m, tokens.ICON_GLYPH_CHEVRON, .Icon)
		room := max(w - 3 * tokens.FIELD_PADDING_X - gw, 0)
		label(c, i, text, .Body, tokens.FIELD_PADDING_X, tokens.FIELD_PADDING_Y, room) or_return
		gy := (node.rect.h - c.line_height[.Icon]) / 2
		append(&c.runs, Text_Run {
			node     = i,
			style    = .Icon,
			text     = tokens.ICON_GLYPH_CHEVRON,
			x        = max(0, w - tokens.FIELD_PADDING_X - gw),
			y        = gy,
			baseline = gy + c.ascent[.Icon],
			width    = gw,
		}) or_return
	case .Status:
		lh := c.line_height[.Body]
		lead := max(tokens.STATUS_DOT, lh)
		inset := (lead - lh) / 2
		offset := tokens.STATUS_DOT + tokens.STATUS_GAP
		node.lead = lead
		col, in_cell := cell_column(c, i)
		lines: f32
		if in_cell && col.overflow == .Truncate {
			label(c, i, text, .Body, offset, inset, w - offset) or_return
			lines = lh if text != "" else 0
		} else {
			lines = wrap(c, i, text, w - offset, offset, inset) or_return
		}
		node.rect.h = max(lead, inset + lines)
	case .Progress:
		node.rect.h = tokens.PROGRESS_HEIGHT
	case .Image:
		// The box keeps its size and sits at the left of its slot. A slot narrower than the box shrinks it, keeping its proportions.
		box_w, box_h := image_box(c.view, i)
		node.rect.w = min(w, box_w)
		node.rect.h = box_h * node.rect.w / box_w if box_w > 0 else 0
	case .Card:
		anchored := has_anchored(c, i)
		time_w := time_width(c, i)
		if anchored {
			// The header band reaches below the anchored button and the time, so flow content never runs through it.
			c.head[i] = max(0, icon_top(c, i) + tokens.ICON_BUTTON_SIZE - tokens.CARD_PADDING - tokens.CARD_TITLE_GAP)
		}
		if text != "" {
			c.head[i] = max(c.head[i], c.line_height[.Title])
			room := w - 2 * tokens.CARD_PADDING
			if anchored {
				room = w - tokens.CARD_PADDING - header_reserve(time_w)
			}
			label(c, i, text, .Title, tokens.CARD_PADDING, tokens.CARD_PADDING, room) or_return
		}
		if time_w > 0 {
			// The time is centered on the icon button's box, immediately left of it, and is never cut.
			lh := c.line_height[.Label]
			y := icon_top(c, i) + (tokens.ICON_BUTTON_SIZE - lh) / 2
			x := w - TIME_RIGHT_INSET - time_w
			label(c, i, time_prop(c.view, i), .Label, x, y, time_w) or_return
		}
	}
	node.run_count = len(c.runs) - node.first_run
	return nil
}

// container_height sets a shown container's height from its children's.
@(private)
container_height :: proc(c: ^Context, i: int) {
	kind := c.view.nodes[i].kind
	if !is_container(kind) {
		return
	}
	h: f32
	count := 0
	for child := c.first_child[i]; child >= 0; child = c.next_sibling[child] {
		if is_anchored(c, child) {
			continue
		}
		ch := c.nodes[child].rect.h
		h = max(h, ch) if kind == .Row || kind == .Table_Row else h + ch
		count += 1
	}
	if kind != .Row && kind != .Table_Row && count > 1 {
		h += stack_gap(kind) * f32(count - 1)
	}
	if kind == .Table_Row {
		h += 2 * tokens.TABLE_ROW_PADDING_Y
	}
	if kind == .Card {
		if c.head[i] > 0 && count > 0 {
			h += tokens.CARD_TITLE_GAP
		}
		h += c.head[i] + 2 * tokens.CARD_PADDING
		if has_anchored(c, i) {
			h = max(h, icon_top(c, i) + tokens.ICON_BUTTON_SIZE + tokens.ICON_BUTTON_INSET)
		}
	}
	c.nodes[i].rect.h = h
}

// position places a node from its parent's origin and its earlier siblings, and moves its runs with it.
// A node that takes no space sits at its parent's origin.
@(private)
position :: proc(c: ^Context, i: int) {
	node := &c.nodes[i]
	if i > 0 && !c.shown[i] {
		node.rect.w = 0
		node.rect.h = 0
		if u64(c.view.nodes[i].parent) < u64(i) {
			parent := c.nodes[c.view.nodes[i].parent].rect
			node.rect.x = parent.x
			node.rect.y = parent.y
		}
		return
	}
	for &run in c.runs[node.first_run:][:node.run_count] {
		run.x += node.rect.x
		run.y += node.rect.y
		run.baseline += node.rect.y
	}
	kind := c.view.nodes[i].kind
	if !is_container(kind) {
		return
	}
	if kind == .Table_Row {
		for child := c.first_child[i]; child >= 0; child = c.next_sibling[child] {
			c.nodes[child].rect.x = node.rect.x + c.cell_x[child]
			c.nodes[child].rect.y = node.rect.y + tokens.TABLE_ROW_PADDING_Y
		}
		return
	}
	x, y := node.rect.x, node.rect.y
	if kind == .Card {
		x += tokens.CARD_PADDING
		y += tokens.CARD_PADDING + c.head[i]
		if c.head[i] > 0 {
			y += tokens.CARD_TITLE_GAP
		}
	}
	count := 0
	for child := c.first_child[i]; child >= 0; child = c.next_sibling[child] {
		if !is_anchored(c, child) {
			count += 1
		}
	}
	gap := row_gap(node.rect.w, count) if kind == .Row else stack_gap(kind)
	for child := c.first_child[i]; child >= 0; child = c.next_sibling[child] {
		r := &c.nodes[child].rect
		if is_anchored(c, child) {
			r.x = node.rect.x + node.rect.w - tokens.ICON_BUTTON_INSET - tokens.ICON_BUTTON_SIZE
			r.y = node.rect.y + icon_top(c, i)
			continue
		}
		r.x, r.y = x, y
		if kind == .Row {
			x += r.w + gap
		} else {
			y += r.h + gap
		}
	}
}

// wrap lays out text in lines no wider than width, with the first line's top left at (x, top), and returns their height.
// Each line feed starts a line. Text that cannot place one cluster in a line ends there.
@(private)
wrap :: proc(c: ^Context, node: int, text: string, width: f32, x := f32(0), top := f32(0), style := tokens.Text_Style.Body) -> (height: f32, err: mem.Allocator_Error) {
	if text == "" || width <= 0 {
		return
	}
	lh := c.line_height[style]
	lines := 0
	rest := text
	paragraphs: for {
		para, more := cut_line(&rest)
		s := para
		for first := true; ; first = false {
			if !first {
				s = strings.trim_left(s, " ")
				if s == "" {
					break
				}
			}
			line, next, ok := break_line(c.m, s, style, width)
			if !ok {
				break paragraphs
			}
			if line != "" {
				y := top + f32(lines) * lh
				append(&c.runs, Text_Run {
					node     = node,
					style    = style,
					text     = line,
					x        = x,
					width    = measure(c.m, line, style),
					y        = y,
					baseline = y + c.ascent[style],
				}) or_return
			}
			lines += 1
			if next == "" {
				break
			}
			s = next
		}
		if !more {
			break
		}
	}
	height = f32(lines) * lh
	return
}

// break_line splits s, one paragraph, at the last space that lets its first line fit in width, or mid-word when no
// space does. line has no trailing spaces, and next keeps the leading spaces a caller trims before the next line.
// ok is false when not even one cluster fits.
break_line :: proc(m: Measurer, s: string, style: tokens.Text_Style, width: f32) -> (line, next: string, ok: bool) {
	n := fit(m, s, style, width)
	if n == len(s) {
		line = s
	} else if cut := break_before(s[:n + 1]); cut > 0 {
		line, next = s[:cut], s[cut:]
	} else if n > 0 {
		line, next = s[:n], s[n:]
	} else {
		return
	}
	return strings.trim_right(line, " "), next, true
}

// label lays out the first line of text as one run at (x, y), cut to width with an ellipsis.
@(private)
label :: proc(c: ^Context, node: int, text: string, style: tokens.Text_Style, x, y, width: f32) -> mem.Allocator_Error {
	rest := text
	line, more := cut_line(&rest)
	if line == "" && !more {
		return nil
	}
	run := Text_Run {
		node     = node,
		style    = style,
		x        = x,
		y        = y,
		baseline = y + c.ascent[style],
	}
	full := measure(c.m, line, style)
	if !more && full <= width {
		run.text, run.width = line, full
	} else {
		ellipsis := measure(c.m, tokens.ELLIPSIS, style)
		if !(ellipsis <= width) {
			return nil
		}
		run.text = strings.trim_right(line[:fit(c.m, line, style, width - ellipsis)], " ")
		run.ellipsis = true
		run.width = measure(c.m, run.text, style) + ellipsis
	}
	_, err := append(&c.runs, run)
	return err
}

// label_width is the width of a label set on one line, with its ellipsis when it has more lines.
@(private)
label_width :: proc(c: ^Context, text: string, style: tokens.Text_Style) -> f32 {
	rest := text
	line, more := cut_line(&rest)
	w := measure(c.m, line, style)
	if more {
		w += measure(c.m, tokens.ELLIPSIS, style)
	}
	return w
}

// text_width is the width of the widest line of text when nothing wraps.
@(private)
text_width :: proc(c: ^Context, text: string, style: tokens.Text_Style) -> f32 {
	w: f32
	rest := text
	for rest != "" {
		line, _ := cut_line(&rest)
		w = max(w, measure(c.m, strings.trim_right(line, " "), style))
	}
	return w
}

// cut_line takes the text before the first line feed from rest, without a trailing carriage return.
// more reports a line feed, so a line follows even when rest is now empty.
@(private)
cut_line :: proc(rest: ^string) -> (line: string, more: bool) {
	i := strings.index_byte(rest^, '\n')
	if i < 0 {
		line, rest^ = rest^, ""
	} else {
		line, rest^, more = rest[:i], rest[i + 1:], true
	}
	return strings.trim_suffix(line, "\r"), more
}

// break_before is the index of the last space in s that ends a non-empty line, or -1.
@(private)
break_before :: proc(s: string) -> int {
	i := strings.last_index_byte(s, ' ')
	if i <= 0 || strings.trim_right(s[:i], " ") == "" {
		return -1
	}
	return i
}

// fit asks the measurer for the longest prefix of text within max_width, offering a window that grows only while
// the whole of it fits. A result off the end of the window or off a code point boundary is pulled back.
@(private)
fit :: proc(m: Measurer, text: string, style: tokens.Text_Style, max_width: f32) -> int {
	if text == "" || !(max_width > 0) {
		return 0
	}
	window := FIT_WINDOW
	for {
		end := min(window, len(text))
		for end < len(text) && is_continuation(text[end]) {
			end += 1
		}
		n := clamp(m.fit(m.data, text[:end], style, max_width), 0, end)
		for n > 0 && n < end && is_continuation(text[n]) {
			n -= 1
		}
		if n < end || end == len(text) {
			return n
		}
		window = end * 2
	}
}

@(private)
measure :: proc(m: Measurer, text: string, style: tokens.Text_Style) -> f32 {
	if text == "" {
		return 0
	}
	return sane(m.width(m.data, text, style))
}

// sane is v when it is finite and not negative, and zero otherwise.
@(private)
sane :: proc(v: f32) -> f32 {
	return v if v >= 0 && v <= math.F32_MAX else 0
}

@(private)
is_continuation :: proc(b: byte) -> bool {
	return b & 0xC0 == 0x80
}

@(private)
is_container :: proc(kind: abi.Node_Kind) -> bool {
	#partial switch kind {
	case .Box, .Row, .Column, .Card, .Table, .Table_Row:
		return true
	}
	return false
}

// grows reports the kinds that take a share of a row's spare width.
@(private)
grows :: proc(kind: abi.Node_Kind) -> bool {
	return is_container(kind) || kind == .Progress || kind == .Field || kind == .Select
}

@(private)
stack_gap :: proc(kind: abi.Node_Kind) -> f32 {
	return 0 if kind == .Box || kind == .Table else tokens.GAP
}

// row_gap is the gap between a row's children, narrowed so the gaps alone never overflow the row.
@(private)
row_gap :: proc(w: f32, count: int) -> f32 {
	if count < 2 {
		return 0
	}
	return min(tokens.GAP, w / f32(count - 1))
}

// is_anchored reports an icon button that is a direct child of a card. It takes no room in the card's flow:
// the card puts it at its top right corner.
@(private)
is_anchored :: proc(c: ^Context, i: int) -> bool {
	if c.view.nodes[i].kind != .Icon_Button || !c.shown[i] || u64(c.view.nodes[i].parent) >= u64(i) {
		return false
	}
	return c.view.nodes[c.view.nodes[i].parent].kind == .Card
}

// has_anchored reports a card with an anchored icon button.
@(private)
has_anchored :: proc(c: ^Context, card: int) -> bool {
	for child := c.first_child[card]; child >= 0; child = c.next_sibling[child] {
		if is_anchored(c, child) {
			return true
		}
	}
	return false
}

// icon_top is the distance from a card's top edge to its anchored icon button's box. A titled card centers the box on
// the title's line, so the title, the time centered on the box, and the icon read as one line; the box is never nearer
// the top edge than its inset.
@(private)
icon_top :: proc(c: ^Context, card: int) -> f32 {
	top := tokens.ICON_BUTTON_INSET
	if text_prop(c.view, card) != "" {
		top = max(top, tokens.CARD_PADDING + (c.line_height[.Title] - tokens.ICON_BUTTON_SIZE) / 2)
	}
	return top
}

// header_reserve is the width the corner header takes from the right edge of its card, with the gap before it: the
// anchored button and its optional time. The title is cut short of it.
@(private)
header_reserve :: proc(time_w: f32) -> f32 {
	if time_w > 0 {
		return TIME_RIGHT_INSET + time_w + tokens.GAP
	}
	return tokens.ICON_BUTTON_INSET + tokens.ICON_BUTTON_SIZE + tokens.GAP
}

// time_width is the width of a shown card's update time set on one line, or 0 when it has none.
@(private)
time_width :: proc(c: ^Context, card: int) -> f32 {
	if c.view.nodes[card].kind != .Card || !c.shown[card] {
		return 0
	}
	return label_width(c, time_prop(c.view, card), .Label)
}

// time_prop is a card's update time, or empty when it has none.
@(private)
time_prop :: proc(tree: abi.Tree, i: int) -> string {
	for prop in abi.node_props(tree, tree.nodes[i]) {
		if prop.id == .Time {
			if s, ok := prop.value.(string); ok {
				return s
			}
		}
	}
	return ""
}

// nth_child is the index of the n'th child of parent, or -1.
@(private)
nth_child :: proc(c: ^Context, parent, n: int) -> int {
	child := c.first_child[parent]
	for _ in 0 ..< n {
		if child < 0 {
			break
		}
		child = c.next_sibling[child]
	}
	return child
}

// columns_prop is a table's columns bytes, or empty when it has none.
@(private)
columns_prop :: proc(tree: abi.Tree, i: int) -> []byte {
	for prop in abi.node_props(tree, tree.nodes[i]) {
		if prop.id == .Columns {
			if b, ok := prop.value.([]byte); ok {
				return b
			}
		}
	}
	return nil
}

// is_header_row reports a table row with the header flag.
@(private)
is_header_row :: proc(tree: abi.Tree, i: int) -> bool {
	for prop in abi.node_props(tree, tree.nodes[i]) {
		if prop.id == .Header {
			if v, ok := prop.value.(u32); ok {
				return v == 1
			}
		}
	}
	return false
}

@(private)
table_cell :: proc(c: ^Context, i: int) -> (int, int) {
	if c.shown[i] {
		for cell := i; cell > 0; cell = int(c.view.nodes[cell].parent) {
			row := int(c.view.nodes[cell].parent)
			if c.view.nodes[row].kind == .Table_Row {
				return cell, row
			}
		}
	}
	return -1, -1
}

@(private)
cell_column :: proc(c: ^Context, i: int) -> (col: abi.Column, ok: bool) {
	cell, row := table_cell(c, i)
	if cell < 0 {
		return
	}
	table := int(c.view.nodes[row].parent)
	return abi.column_at(columns_prop(c.view, table), c.cell_col[cell]), true
}

// text_style is the style of a text node: the title style in the header row of a table, the body style elsewhere.
@(private)
text_style :: proc(c: ^Context, i: int) -> tokens.Text_Style {
	_, row := table_cell(c, i)
	if row >= 0 && is_header_row(c.view, row) {
		return .Title
	}
	return .Body
}

// align_runs moves the runs from first on within a cell of width w to its column's alignment.
@(private)
align_runs :: proc(c: ^Context, first: int, w: f32, align: abi.Column_Align) {
	if align == .Start {
		return
	}
	for &run in c.runs[first:] {
		free := max(0, w - run.width)
		run.x += free / 2 if align == .Center else free
	}
}

// image_box is the width and height of an image node's box, in points. A tree the decoder accepted has both at least one.
@(private)
image_box :: proc(tree: abi.Tree, i: int) -> (width, height: f32) {
	for prop in abi.node_props(tree, tree.nodes[i]) {
		if v, ok := prop.value.(u32); ok {
			#partial switch prop.id {
			case .Width:
				width = f32(v)
			case .Height:
				height = f32(v)
			}
		}
	}
	return
}

// text_prop is a node's text, or empty when it has none.
@(private)
text_prop :: proc(tree: abi.Tree, i: int) -> string {
	for prop in abi.node_props(tree, tree.nodes[i]) {
		if prop.id == .Text {
			if s, ok := prop.value.(string); ok {
				return s
			}
		}
	}
	return ""
}
