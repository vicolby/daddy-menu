package changebar_test

import "core:strings"
import "core:testing"
import "../../shell/changebar"
import "../../shell/draw"
import "../../shell/layout"
import "../../shell/tokens"
import wire "../../shell/wire"

// The popover is 360 points wide; the fixed measurer sets every code point 7 wide and every line 13 tall.
WIDTH :: f32(360)

// Rig is a bar whose host records what it is asked to send, and can be cut.
Rig :: struct {
	b:         changebar.Bar,
	fixed:     layout.Fixed_Measurer,
	sent:      [dynamic]u8,
	changed:   int,
	connected: bool,
}

setup :: proc(r: ^Rig) {
	r.connected = true
	r.fixed = {advance = 7, metrics = {ascent = 10, descent = 3}}
	changebar.init(&r.b, changebar.Host {
		data = r,
		send = proc(data: rawptr, action: u8) -> bool {
			r := (^Rig)(data)
			if r.connected {
				append(&r.sent, action)
			}
			return r.connected
		},
		changed = proc(data: rawptr) {
			(^Rig)(data).changed += 1
		},
	})
	changebar.set_measurer(&r.b, layout.fixed_measurer(&r.fixed))
}

teardown :: proc(r: ^Rig) {
	delete(r.sent)
	changebar.destroy(&r.b)
}

entry :: proc(kind: u8, name: string, surface: u8 = wire.SURFACE_EXTENSION) -> wire.Change_Entry {
	return {surface = surface, name = name, kind = kind}
}

// result is a turn result the core reports with the session open.
result :: proc(outcome: u8, changes: ..wire.Change_Entry) -> wire.Turn_Result {
	kept := make([]wire.Change_Entry, len(changes), context.temp_allocator)
	copy(kept, changes)
	return {outcome = outcome, changes = kept, can_keep = len(kept) > 0, can_undo = len(kept) > 0}
}

row_texts :: proc(r: ^Rig) -> string {
	texts := make([]string, len(changebar.lines(&r.b)), context.temp_allocator)
	for row, i in changebar.lines(&r.b) {
		texts[i] = row.text
	}
	return strings.join(texts, " | ", context.temp_allocator)
}

@(test)
a_new_bar_has_nothing_to_say_and_takes_no_room :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.None)
	testing.expect_value(t, changebar.height(&r.b), 0)
	testing.expect(t, !changebar.shown(&r.b, .Keep))
	testing.expect(t, !changebar.shown(&r.b, .Undo))
	list: draw.Draw_List
	defer draw.destroy(&list)
	changebar.emit(&r.b, 60, WIDTH, &list)
	testing.expect_value(t, len(list.ops), 0)
}

@(test)
a_turn_that_changed_things_names_each_one_and_offers_keep_and_undo :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	testing.expect(t, changebar.apply(&r.b, result(wire.OUTCOME_CHANGED,
		entry(wire.CHANGE_CREATED, "clock"),
		entry(wire.CHANGE_CREATED, "weather"),
		entry(wire.CHANGE_UPDATED, "starter"),
		entry(wire.CHANGE_REMOVED, "layout", wire.SURFACE_LAYOUT),
	)))
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.Pending)
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created clock, weather | Updated starter | Removed layout")
	testing.expect(t, changebar.enabled(&r.b, .Keep))
	testing.expect(t, changebar.enabled(&r.b, .Undo))
	testing.expect(t, changebar.height(&r.b) > 0)
}

@(test)
a_long_list_of_names_is_counted_and_a_name_is_listed_once :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED,
		entry(wire.CHANGE_CREATED, "a"),
		entry(wire.CHANGE_CREATED, "b"),
		entry(wire.CHANGE_CREATED, "b"),
		entry(wire.CHANGE_CREATED, "c"),
		entry(wire.CHANGE_CREATED, "d"),
		entry(wire.CHANGE_CREATED, "e"),
	))
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created a, b, c and 2 more")
}

@(test)
a_name_from_disk_is_shown_on_one_line :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "two\nlines\x00")))
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created two lines")
}

@(test)
a_turn_that_changed_nothing_leaves_no_bar :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.Pending)
	// The next turn is accepted, which clears the old bar, and it changes nothing.
	changebar.apply(&r.b, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	changebar.apply(&r.b, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING})
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.None)
	testing.expect_value(t, changebar.height(&r.b), 0)
	testing.expect_value(t, len(changebar.lines(&r.b)), 0)
}

@(test)
a_failed_turn_shows_its_partial_changes_and_keeps_both_buttons :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_FAILED, entry(wire.CHANGE_CREATED, "clock")))
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.Pending)
	testing.expect_value(t, row_texts(&r), "Failed - partial changes on disk | Created clock")
	testing.expect_value(t, changebar.lines(&r.b)[0].tone, changebar.Tone.Failed)
	testing.expect(t, changebar.enabled(&r.b, .Keep))
	testing.expect(t, changebar.enabled(&r.b, .Undo))
}

@(test)
a_failed_turn_whose_diff_could_not_be_read_still_offers_the_decision :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, can_keep = true, can_undo = true})
	testing.expect_value(t, row_texts(&r), "Failed - the changes could not be read")
	testing.expect(t, changebar.enabled(&r.b, .Undo))
}

@(test)
a_failed_turn_with_nothing_on_disk_leaves_no_bar :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = "the agent failed: agent words"})
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.None)
}

@(test)
the_bar_never_shows_what_the_agent_or_the_failure_said :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, wire.Turn_Status{state = wire.TURN_WORKING, detail = "I deleted everything"})
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.None)
	changebar.apply(&r.b, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, changes = {entry(wire.CHANGE_CREATED, "clock")}, can_keep = true, can_undo = true, detail = "I deleted everything"})
	testing.expect(t, !strings.contains(row_texts(&r), "deleted"))
}

@(test)
undo_is_offered_whenever_the_core_says_the_session_can_be_undone :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	// The core reports a session open. No state of the bar, and nothing a user can set, hides Undo.
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_UPDATED, "clock")))
	testing.expect(t, changebar.shown(&r.b, .Undo))
	// A refused Keep leaves the session open, and Undo with it.
	testing.expect(t, changebar.press(&r.b, .Keep))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_KEEP, ok = false, open = true, detail = "HEAD moved"})
	testing.expect(t, changebar.shown(&r.b, .Undo))
	testing.expect(t, changebar.enabled(&r.b, .Undo))
}

@(test)
pressing_a_button_sends_the_action_and_turns_the_buttons_off_until_the_core_answers :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	testing.expect(t, changebar.press(&r.b, .Undo))
	testing.expect_value(t, len(r.sent), 1)
	testing.expect_value(t, r.sent[0], wire.ACTION_UNDO)
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.Acting)
	testing.expect(t, changebar.shown(&r.b, .Undo))
	testing.expect(t, !changebar.enabled(&r.b, .Undo))
	testing.expect(t, !changebar.enabled(&r.b, .Keep))
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created clock | Undoing the changes…")
	// A second press while the core has not answered sends nothing.
	testing.expect(t, !changebar.press(&r.b, .Undo))
	testing.expect(t, !changebar.press(&r.b, .Keep))
	testing.expect_value(t, len(r.sent), 1)
}

@(test)
a_press_no_wire_carried_leaves_the_decision_open_and_says_so :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	r.connected = false
	testing.expect(t, !changebar.press(&r.b, .Keep))
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.Pending)
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created clock | Not sent: the core is not connected")
	r.connected = true
	testing.expect(t, changebar.press(&r.b, .Keep))
	// The notice is replaced, not stacked.
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created clock | Keeping the changes…")
}

@(test)
a_kept_or_undone_turn_ends_the_decision_with_what_happened :: proc(t: ^testing.T) {
	for action in ([?]u8{wire.ACTION_KEEP, wire.ACTION_UNDO}) {
		r: Rig
		setup(&r)
		defer teardown(&r)
		changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
		testing.expect(t, changebar.press(&r.b, .Keep if action == wire.ACTION_KEEP else .Undo))
		changebar.apply(&r.b, wire.Change_Action_Result{action = action, ok = true})
		testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.Closed)
		want := "Kept the changes" if action == wire.ACTION_KEEP else "Undid the changes"
		testing.expect_value(t, row_texts(&r), want)
		testing.expect_value(t, changebar.lines(&r.b)[0].tone, changebar.Tone.Changed)
		testing.expect(t, !changebar.shown(&r.b, .Keep))
		testing.expect(t, !changebar.shown(&r.b, .Undo))
	}
}

@(test)
a_refused_action_with_the_session_still_open_shows_the_refusal_beside_the_changes :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	testing.expect(t, changebar.press(&r.b, .Undo))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = false, open = true, detail = "cannot undo: HEAD moved"})
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.Pending)
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created clock | Undo failed: cannot undo: HEAD moved")
	testing.expect_value(t, changebar.lines(&r.b)[2].tone, changebar.Tone.Failed)
	// It can be tried again, and a second refusal replaces the first.
	testing.expect(t, changebar.press(&r.b, .Undo))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = false, open = true, detail = "still moved"})
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created clock | Undo failed: still moved")
}

@(test)
a_failed_action_on_a_completed_session_closes_the_decision :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	testing.expect(t, changebar.press(&r.b, .Undo))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = false, open = false, detail = "discard snapshot: permission denied"})
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.Closed)
	testing.expect_value(t, row_texts(&r), "Undo failed: discard snapshot: permission denied")
	testing.expect_value(t, changebar.lines(&r.b)[0].tone, changebar.Tone.Failed)
	testing.expect(t, !changebar.shown(&r.b, .Undo))
}

@(test)
an_answer_the_bar_did_not_ask_for_is_still_reported :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_KEEP, ok = false, detail = "there are no changes to keep"})
	testing.expect_value(t, row_texts(&r), "Keep failed: there are no changes to keep")
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.Closed)
}

@(test)
a_turn_the_core_refuses_to_start_leaves_the_bar_as_it_was :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	for state in ([?]u8{wire.TURN_REJECTED, wire.TURN_REFUSED}) {
		testing.expect(t, !changebar.apply(&r.b, wire.Turn_Status{state = state, detail = "no"}))
	}
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.Pending)
	// A turn the core accepted clears it, since the last decision is over.
	testing.expect(t, changebar.apply(&r.b, wire.Turn_Status{state = wire.TURN_ACCEPTED}))
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.None)
}

@(test)
a_core_that_goes_away_ends_a_decision_it_can_no_longer_take :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	testing.expect(t, !changebar.core_lost(&r.b))
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	testing.expect(t, changebar.core_lost(&r.b))
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.Closed)
	testing.expect_value(t, len(changebar.lines(&r.b)), 1)
	testing.expect_value(t, changebar.lines(&r.b)[0].tone, changebar.Tone.Failed)
	testing.expect(t, !changebar.shown(&r.b, .Undo))
	// A bar already closed has nothing to lose.
	testing.expect(t, !changebar.core_lost(&r.b))
}

@(test)
the_bar_draws_its_rows_and_buttons_and_a_press_at_a_button_presses_it :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	list: draw.Draw_List
	defer draw.destroy(&list)
	top := f32(60)
	changebar.emit(&r.b, top, WIDTH, &list)

	texts: [dynamic]string
	defer delete(texts)
	for op in list.ops {
		if run, ok := op.(draw.Glyph_Run); ok {
			append(&texts, run.text)
		}
	}
	testing.expect_value(t, strings.join(texts[:], "|", context.temp_allocator), "Changed on disk|Created clock|Keep|Undo")

	keep, undo := changebar.button_rect(&r.b, top, .Keep), changebar.button_rect(&r.b, top, .Undo)
	testing.expect(t, keep.w > 0 && keep.h > 0 && undo.w > 0)
	// Keep is the primary, rightmost button, and the two do not overlap.
	testing.expect(t, undo.x + undo.w <= keep.x)
	testing.expect(t, keep.x + keep.w <= WIDTH - tokens.FIELD_INSET)
	// The bar is under its top edge, and its height covers its card and the gap below.
	testing.expect(t, keep.y >= top)
	testing.expect(t, keep.y + keep.h <= top + changebar.height(&r.b) - tokens.FIELD_INSET)

	testing.expect(t, !changebar.click(&r.b, top, keep.x - 1000, keep.y))
	testing.expect_value(t, len(r.sent), 0)
	testing.expect(t, changebar.click(&r.b, top, keep.x + keep.w / 2, keep.y + keep.h / 2))
	testing.expect_value(t, len(r.sent), 1)
	testing.expect_value(t, r.sent[0], wire.ACTION_KEEP)
	// Once the core has the press, the buttons stay on the bar, below the row that says the action is under way, and take
	// no more presses.
	undo = changebar.button_rect(&r.b, top, .Undo)
	testing.expect(t, changebar.click(&r.b, top, undo.x + undo.w / 2, undo.y + undo.h / 2))
	testing.expect_value(t, len(r.sent), 1)
}

@(test)
a_row_wider_than_the_bar_is_cut_with_an_ellipsis :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, strings.repeat("w", 100, context.temp_allocator))))
	list: draw.Draw_List
	defer draw.destroy(&list)
	changebar.emit(&r.b, 0, WIDTH, &list)
	cut := false
	for op in list.ops {
		if run, ok := op.(draw.Glyph_Run); ok && run.ellipsis {
			cut = true
			testing.expect(t, run.x + run.width <= WIDTH - tokens.FIELD_INSET)
		}
	}
	testing.expect(t, cut)
}

@(test)
the_bar_says_when_it_changes :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	before := r.changed
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	testing.expect(t, r.changed > before)
	before = r.changed
	testing.expect(t, !changebar.press(&r.b, .Keep) || r.changed > before)
}
