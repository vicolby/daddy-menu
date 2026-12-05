package retained_test

import "core:testing"
import "../../shell/draw"
import "../../shell/layout"
import "../../shell/retained"

// A fake top region: a box of the given height whose one quad says what it was last asked to draw.
Top_Fake :: struct {
	height: f32,
	marker: draw.Fill,
	width:  f32,
	emits:  int,
}

top_region :: proc(top: ^Top_Fake) -> retained.Top {
	return retained.Top {
		data = top,
		height = proc(data: rawptr, _: f32) -> f32 {
			return (^Top_Fake)(data).height
		},
		emit = proc(data: rawptr, width: f32, list: ^draw.Draw_List) {
			top := (^Top_Fake)(data)
			top.emits += 1
			top.width = width
			append(&list.ops, draw.Quad{rect = {0, 0, width, top.height}, fill = top.marker})
		},
	}
}

quad_fills :: proc(list: draw.Draw_List) -> (out: [dynamic]draw.Fill) {
	for op in list.ops {
		if q, ok := op.(draw.Quad); ok {
			append(&out, q.fill)
		}
	}
	return
}

top_painted :: proc(t: ^testing.T, f: ^Fixture, top: ^Top_Fake) {
	retained.set_top(&f.store, top_region(top))
	testing.expect(t, paint(f))
}

@(test)
the_column_starts_below_the_top_region :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	top := Top_Fake{height = 40, marker = .Card}
	retained.set_top(&f.store, top_region(&top))
	put(t, &f, "a", column("one", "two"))
	testing.expect(t, paint(&f))
	hit, _ := retained.find(&f.store, "a", 1)
	testing.expect_value(t, hit.rect.y, 40)
	testing.expect_value(t, top.width, WIDTH)
	fills := quad_fills(f.rec.last.list)
	defer delete(fills)
	testing.expect(t, len(fills) > 0 && fills[0] == .Card)
}

@(test)
the_top_region_paints_with_no_widgets :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	top := Top_Fake{height = 40, marker = .Card}
	top_painted(t, &f, &top)
	testing.expect_value(t, len(f.rec.last.list.damage), 1)
	testing.expect_value(t, f.rec.last.list.damage[0], layout.Rect{0, 0, WIDTH, 40})
	testing.expect(t, !paint(&f))
}

@(test)
a_changed_top_region_damages_only_itself :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	top := Top_Fake{height = 40, marker = .Card}
	put(t, &f, "a", column("one", "two"))
	top_painted(t, &f, &top)

	top.marker = .Focus
	retained.top_changed(&f.store)
	testing.expect(t, retained.has_pending(&f.store))
	testing.expect(t, paint(&f))
	testing.expect_value(t, len(f.rec.last.list.damage), 1)
	testing.expect_value(t, f.rec.last.list.damage[0], layout.Rect{0, 0, WIDTH, 40})
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	testing.expect_value(t, len(texts), 0)
	fills := quad_fills(f.rec.last.list)
	defer delete(fills)
	testing.expect_value(t, len(fills), 1)
	testing.expect_value(t, fills[0], draw.Fill.Focus)
	testing.expect(t, !retained.has_pending(&f.store))
}

@(test)
a_top_region_that_changes_height_moves_the_widgets_below_it :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	top := Top_Fake{height = 40, marker = .Card}
	put(t, &f, "a", column("one", "two"))
	top_painted(t, &f, &top)

	top.height = 60
	retained.top_changed(&f.store)
	testing.expect(t, paint(&f))
	hit, _ := retained.find(&f.store, "a", 1)
	testing.expect_value(t, hit.rect.y, 60)
	damaged :: proc(list: draw.Draw_List, x, y: f32) -> bool {
		for r in list.damage {
			if x >= r.x && x < r.x + r.w && y >= r.y && y < r.y + r.h {
				return true
			}
		}
		return false
	}
	testing.expect(t, damaged(f.rec.last.list, 20, 45), "where the widget was")
	testing.expect(t, damaged(f.rec.last.list, 20, 65), "where the widget is")
	texts := glyph_texts(f.rec.last.list)
	defer delete(texts)
	testing.expect(t, len(texts) > 0)
}

@(test)
a_top_region_at_rest_asks_for_no_frame :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	top := Top_Fake{height = 40, marker = .Card}
	top_painted(t, &f, &top)
	testing.expect(t, !retained.has_pending(&f.store))
	emits := top.emits
	testing.expect(t, !paint(&f))
	testing.expect_value(t, top.emits, emits)
}

@(test)
a_top_region_changed_while_hidden_paints_when_the_window_returns :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	top := Top_Fake{height = 40, marker = .Card}
	top_painted(t, &f, &top)
	retained.set_visible(&f.store, false)
	top.marker = .Focus
	retained.top_changed(&f.store)
	testing.expect(t, !retained.has_pending(&f.store))
	testing.expect(t, !paint(&f))
	retained.set_visible(&f.store, true)
	testing.expect(t, paint(&f))
	fills := quad_fills(f.rec.last.list)
	defer delete(fills)
	testing.expect_value(t, fills[0], draw.Fill.Focus)
}

@(test)
a_new_width_gives_the_top_region_the_new_width :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	top := Top_Fake{height = 40, marker = .Card}
	top_painted(t, &f, &top)
	retained.set_width(&f.store, 300)
	testing.expect(t, paint(&f))
	testing.expect_value(t, top.width, 300)
}

@(test)
the_top_region_is_not_a_widget_and_takes_no_hits_from_one :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	top := Top_Fake{height = 40, marker = .Card}
	retained.set_top(&f.store, top_region(&top))
	put(t, &f, "a", column("one", "two"))
	testing.expect(t, paint(&f))
	_, in_top := retained.hit_test(&f.store, 20, 20)
	testing.expect(t, !in_top)
	hit, below := retained.hit_test(&f.store, 20, 45)
	testing.expect(t, below)
	testing.expect_value(t, hit.widget, "a")
	ids := retained.widgets(&f.store)
	defer delete(ids)
	testing.expect_value(t, len(ids), 1)
	testing.expect(t, retained.in_top(&f.store, 20, 20))
	testing.expect(t, !retained.in_top(&f.store, 20, 45))
}

@(test)
removing_the_top_region_gives_its_room_back :: proc(t: ^testing.T) {
	f: Fixture
	setup(&f)
	defer teardown(&f)
	top := Top_Fake{height = 40, marker = .Card}
	put(t, &f, "a", column("one", "two"))
	top_painted(t, &f, &top)
	retained.set_top(&f.store, {})
	testing.expect(t, paint(&f))
	hit, _ := retained.find(&f.store, "a", 1)
	testing.expect_value(t, hit.rect.y, 0)
}
