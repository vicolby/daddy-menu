package retained_test

import "core:testing"
import abi "../../shell/abi"
import "../../shell/draw"
import "../../shell/retained"
import "../../shell/tokens"

// plans is a card holding a table: a header row and two rows, keys 3 to 10.
plans :: proc() -> []byte {
	return encode({
		{key = 1, kind = .Card, parent = -1, text = "Plans"},
		{key = 2, kind = .Table, parent = 0, columns = {
			{align = .Start, overflow = .Wrap, width_kind = .Flex, width = 1},
			{align = .End, overflow = .Wrap, width_kind = .Fixed, width = 80},
		}},
		{key = 3, kind = .Table_Row, parent = 1, header = true},
		{key = 4, kind = .Text, parent = 2, text = "Plan"},
		{key = 5, kind = .Text, parent = 2, text = "Qty"},
		{key = 6, kind = .Table_Row, parent = 1},
		{key = 7, kind = .Text, parent = 5, text = "Team"},
		{key = 8, kind = .Text, parent = 5, text = "12"},
		{key = 9, kind = .Table_Row, parent = 1},
		{key = 10, kind = .Text, parent = 8, text = "Solo"},
	})
}

@(test)
table_rows_are_separated_by_a_hairline_in_the_card_border_color :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "plans", plans())
	testing.expect(t, paint(&f))

	separators: [dynamic]draw.Quad
	defer delete(separators)
	for op in f.rec.last.list.ops {
		if q, ok := op.(draw.Quad); ok && q.fill == .Card_Border {
			append(&separators, q)
		}
	}
	testing.expect_value(t, len(separators), 2)
	for row in ([?]u64{6, 9}) {
		rect := rect_of(t, &f, "plans", row)
		found := false
		for q in separators {
			found ||= q.rect == {rect.x, rect.y, rect.w, tokens.TABLE_SEPARATOR}
		}
		testing.expectf(t, found, "no hairline on the top edge of row %d", row)
	}
	// The first row has no row above it, so nothing sits on its top edge.
	first := rect_of(t, &f, "plans", 3)
	for q in separators {
		testing.expect(t, q.rect.y != first.y, "the header row has a separator above it")
	}
}

@(test)
table_text_is_laid_out_in_its_columns_and_the_header_uses_the_title_style :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "plans", plans())
	testing.expect(t, paint(&f))

	table := rect_of(t, &f, "plans", 2)
	plan := glyph_of(t, &f, "Plan")
	qty := glyph_of(t, &f, "Qty")
	team := glyph_of(t, &f, "Team")
	testing.expect_value(t, plan.style, tokens.Text_Style.Title)
	testing.expect_value(t, team.style, tokens.Text_Style.Body)
	testing.expect_value(t, plan.x, table.x)
	testing.expect_value(t, team.x, table.x)
	// The fixed column is on the right and its text ends at the table's right edge.
	testing.expect(t, abs((qty.x + qty.width) - (table.x + table.w)) < 0.01, "Qty is not at the end of its column")
	testing.expect(t, qty.baseline == plan.baseline, "header cells share a baseline")
	testing.expect(t, team.baseline > plan.baseline, "rows stack downward")
}

@(test)
table_is_pure_display_and_takes_no_input :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	put(t, &f, "plans", plans())
	testing.expect(t, paint(&f))
	for key in ([?]u64{2, 3, 4, 6, 7}) {
		hit, found := retained.find(&f.store, "plans", key)
		testing.expectf(t, found, "node %d is not found", key)
		testing.expectf(t, hit.handler == nil, "node %d takes input", key)
	}
}

@(test)
table_text_updates_keep_alignment_truncation_and_header_style :: proc(t: ^testing.T) {
	for container in ([?]abi.Node_Kind{.Table_Row, .Box, .Row, .Column}) {
		for align in ([?]abi.Column_Align{.Start, .Center, .End}) {
			for header in ([?]bool{false, true}) {
				f: Fixture
				setup(&f)
				defer teardown(&f)
				for text in ([?]string{"12", "13", "abcdefghijk"}) {
					specs := make([dynamic]Spec, 0, 6)
					append(&specs,
						Spec{key = 1, kind = .Box, parent = -1},
						Spec{key = 2, kind = .Table, parent = 0, columns = {
							{align = align, overflow = .Truncate, width_kind = .Fixed, width = 60},
						}},
						Spec{key = 3, kind = .Table_Row, parent = 1, header = header},
					)
					defer delete(specs)
					parent := 2
					if container != .Table_Row {
						append(&specs, Spec{key = 4, kind = container, parent = parent})
						append(&specs, Spec{key = 6, kind = .Box, parent = 3})
						parent = 4
					}
					append(&specs, Spec{key = 5, kind = .Text, parent = parent, text = text})
					put(t, &f, "table", encode(specs[:]))
					testing.expect(t, paint(&f))

					label := "abcde" if text == "abcdefghijk" else text
					run := glyph_of(t, &f, label)
					testing.expect_value(t, run.style, tokens.Text_Style.Title if header else .Body)
					testing.expect_value(t, run.ellipsis, text == "abcdefghijk")
					table := rect_of(t, &f, "table", 2)
					free := 60 - run.width
					x := table.x
					if align == .Center {
						x += free / 2
					} else if align == .End {
						x += free
					}
					testing.expect_value(t, run.x, x)
					testing.expect_value(t, rect_of(t, &f, "table", 5).h, f32(10))
				}
			}
		}
	}
}

@(test)
table_badge_and_status_updates_recompute_width_and_offset :: proc(t: ^testing.T) {
	for kind in ([?]abi.Node_Kind{.Badge, .Status}) {
		for align in ([?]abi.Column_Align{.Start, .Center, .End}) {
			f: Fixture
			setup(&f)
			defer teardown(&f)
			for text in ([?]string{"a", "abc", "b"}) {
				put(t, &f, "table", encode({
					{key = 1, kind = .Box, parent = -1},
					{key = 2, kind = .Table, parent = 0, columns = {
						{align = align, overflow = .Wrap, width_kind = .Fixed, width = 100},
					}},
					{key = 3, kind = .Table_Row, parent = 1},
					{key = 4, kind = kind, parent = 2, text = text},
				}))
				testing.expect(t, paint(&f))
				cell := rect_of(t, &f, "table", 4)
				table := rect_of(t, &f, "table", 2)
				width := f32(len(text) * 10)
				width += 2 * tokens.BADGE_PADDING_X if kind == .Badge else tokens.STATUS_DOT + tokens.STATUS_GAP
				x := table.x
				if align == .Center {
					x += (100 - width) / 2
				} else if align == .End {
					x += 100 - width
				}
				testing.expect_value(t, cell.w, width)
				testing.expect_value(t, cell.x, x)
			}
		}
	}
}
