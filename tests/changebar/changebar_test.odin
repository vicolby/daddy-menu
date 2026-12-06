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

entry :: proc(kind: u8, name: string, surface: u8 = wire.SURFACE_EXTENSION, title := "") -> wire.Change_Entry {
	return {surface = surface, name = name, title = title, kind = kind}
}

// titled is a change to an extension the core knows by a display title.
titled :: proc(kind: u8, name, title: string) -> wire.Change_Entry {
	return entry(kind, name, title = title)
}

// DECIDE_FIRST is the line that says what the user must do before asking again or quitting. The changes are already on
// disk, so it does not call them unsaved.
DECIDE_FIRST :: "Keep or Undo to ask again or quit."

// result is a turn result the core reports with the session open.
result :: proc(outcome: u8, changes: ..wire.Change_Entry) -> wire.Turn_Result {
	kept := make([]wire.Change_Entry, len(changes), context.temp_allocator)
	copy(kept, changes)
	return {outcome = outcome, changes = kept, can_keep = len(kept) > 0, can_undo = len(kept) > 0}
}

row_texts :: proc(r: ^Rig) -> string {
	texts := make([]string, len(changebar.lines(&r.b)), context.temp_allocator)
	for row, i in changebar.lines(&r.b) {
		texts[i] = row.text if row.detail == "" else strings.concatenate({row.text, " (", row.detail, ")"}, context.temp_allocator)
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
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created clock | Created weather | Updated starter | Removed layout | " + DECIDE_FIRST)
	testing.expect(t, changebar.enabled(&r.b, .Keep))
	testing.expect(t, changebar.enabled(&r.b, .Undo))
	testing.expect(t, changebar.height(&r.b) > 0)
}

@(test)
a_long_list_of_changes_is_counted_and_a_change_is_listed_once :: proc(t: ^testing.T) {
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
		entry(wire.CHANGE_CREATED, "f"),
	))
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created a | Created b | Created c | Created d | and 2 more | " + DECIDE_FIRST)
	// The same name changed two ways is two changes.
	changebar.apply(&r.b, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "a"), entry(wire.CHANGE_UPDATED, "a")))
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created a | Updated a | " + DECIDE_FIRST)
}

@(test)
a_change_is_named_by_the_display_title_with_the_slug_beside_it :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED,
		titled(wire.CHANGE_CREATED, "claudeusage", "Claude usage - Pro"),
		titled(wire.CHANGE_UPDATED, "starter", "Ask for a widget"),
		titled(wire.CHANGE_REMOVED, "clock", "Clock"),
	))
	testing.expect_value(
		t,
		row_texts(&r),
		"Changed on disk | Created Claude usage - Pro (claudeusage) | Updated Ask for a widget (starter) | Removed Clock (clock) | " + DECIDE_FIRST,
	)
	// The title is the row's text and the slug is its secondary text, so the slug is drawn quieter beside it.
	rows := changebar.lines(&r.b)
	testing.expect_value(t, rows[1].text, "Created Claude usage - Pro")
	testing.expect_value(t, rows[1].detail, "claudeusage")
}

@(test)
a_change_with_no_title_falls_back_to_its_slug_and_repeats_nothing :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED,
		entry(wire.CHANGE_CREATED, "claudeusage"),
		titled(wire.CHANGE_UPDATED, "starter", "starter"),
		entry(wire.CHANGE_UPDATED, "AGENTS.md", wire.SURFACE_INSTRUCTIONS),
		titled(wire.CHANGE_CREATED, "blank", " \n "),
	))
	testing.expect_value(
		t,
		row_texts(&r),
		"Changed on disk | Created claudeusage | Created blank | Updated starter | Updated AGENTS.md | " + DECIDE_FIRST,
	)
	for row in changebar.lines(&r.b)[1:5] {
		testing.expect_value(t, row.detail, "")
	}
}

@(test)
a_title_from_the_core_is_shown_on_one_line :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, titled(wire.CHANGE_CREATED, "clock", "Two\nline\x00 title")))
	testing.expect_value(t, changebar.lines(&r.b)[1].text, "Created Two line title")
}

@(test)
the_bar_says_to_keep_or_undo_before_asking_again_or_quitting :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	rows := changebar.lines(&r.b)
	testing.expect_value(t, rows[len(rows) - 1].text, DECIDE_FIRST)
	// The header says the changes are on disk, so no row may call them unsaved.
	testing.expect(t, !strings.contains(strings.to_lower(row_texts(&r), context.temp_allocator), "saved"), row_texts(&r))
	// It is one line, and it fits the bar, so it is not cut.
	testing.expect(t, f32(len(DECIDE_FIRST)) * 7 < WIDTH - 2 * tokens.POPOVER_INSET - 2 * tokens.FIELD_PADDING_X - tokens.STATUS_DOT - tokens.STATUS_GAP)
	// It stays while the core answers, and goes once the decision is made.
	testing.expect(t, changebar.press(&r.b, .Keep))
	testing.expect(t, strings.contains(row_texts(&r), DECIDE_FIRST))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_KEEP, ok = true})
	testing.expect(t, !strings.contains(row_texts(&r), DECIDE_FIRST))
}

@(test)
a_name_from_disk_is_shown_on_one_line :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "two\nlines\x00")))
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created two lines | " + DECIDE_FIRST)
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
	testing.expect_value(t, row_texts(&r), "Partial changes on disk | Created clock | " + DECIDE_FIRST)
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
	testing.expect_value(t, row_texts(&r), "The changes could not be read | " + DECIDE_FIRST)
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
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created clock | " + DECIDE_FIRST + " | Undoing the changes…")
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
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created clock | " + DECIDE_FIRST + " | Not sent: the core is not connected")
	r.connected = true
	testing.expect(t, changebar.press(&r.b, .Keep))
	// The notice is replaced, not stacked.
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created clock | " + DECIDE_FIRST + " | Keeping the changes…")
}

@(test)
a_kept_or_undone_turn_ends_the_decision_with_rows_that_say_what_happened :: proc(t: ^testing.T) {
	Case :: struct {
		action: u8,
		want:   string,
	}
	for c in ([?]Case {
			{wire.ACTION_KEEP, "Kept new Claude usage - Pro (claudeusage) | Kept changes to Ask for a widget (starter) | Kept removal of Clock (clock)"},
			{wire.ACTION_UNDO, "Removed Claude usage - Pro (claudeusage) | Reverted starter | Restored clock"},
		}) {
		r: Rig
		setup(&r)
		defer teardown(&r)
		changebar.apply(&r.b, result(wire.OUTCOME_CHANGED,
			titled(wire.CHANGE_CREATED, "claudeusage", "Claude usage - Pro"),
			titled(wire.CHANGE_UPDATED, "starter", "Ask for a widget"),
			titled(wire.CHANGE_REMOVED, "clock", "Clock"),
		))
		testing.expect(t, changebar.press(&r.b, .Keep if c.action == wire.ACTION_KEEP else .Undo))
		changebar.apply(&r.b, wire.Change_Action_Result{action = c.action, ok = true})
		testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.Closed)
		testing.expect_value(t, row_texts(&r), c.want)
		testing.expect_value(t, changebar.lines(&r.b)[0].tone, changebar.Tone.Changed)
		testing.expect_value(t, changebar.lines(&r.b)[1].tone, changebar.Tone.None)
		testing.expect(t, !changebar.shown(&r.b, .Keep))
		testing.expect(t, !changebar.shown(&r.b, .Undo))
	}
}

@(test)
an_undone_change_is_named_by_the_title_its_widget_had_before_the_turn :: proc(t: ^testing.T) {
	Case :: struct {
		action: u8,
		want:   string,
	}
	for c in ([?]Case {
			{wire.ACTION_KEEP, "Kept new Weather (weather) | Kept changes to Big clock (clock)"},
			// Undo brings back the widget the turn renamed, so the row names it as it shows again.
			{wire.ACTION_UNDO, "Removed Weather (weather) | Reverted Clock (clock)"},
		}) {
		r: Rig
		setup(&r)
		defer teardown(&r)
		renamed := titled(wire.CHANGE_UPDATED, "clock", "Big clock")
		renamed.before = "Clock"
		changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, renamed, titled(wire.CHANGE_CREATED, "weather", "Weather")))
		testing.expect_value(t, row_texts(&r), "Changed on disk | Created Weather (weather) | Updated Big clock (clock) | " + DECIDE_FIRST)
		testing.expect(t, changebar.press(&r.b, .Keep if c.action == wire.ACTION_KEEP else .Undo))
		changebar.apply(&r.b, wire.Change_Action_Result{action = c.action, ok = true})
		testing.expect_value(t, row_texts(&r), c.want)
	}
}

@(test)
an_undone_change_whose_title_before_was_its_slug_repeats_nothing :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	renamed := titled(wire.CHANGE_UPDATED, "clock", "Big clock")
	renamed.before = "clock"
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, renamed))
	testing.expect(t, changebar.press(&r.b, .Undo))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = true})
	testing.expect_value(t, row_texts(&r), "Reverted clock")
}

@(test)
undo_names_existing_widgets_by_their_prior_title_or_slug :: proc(t: ^testing.T) {
	Case :: struct {
		kind:    u8,
		before:  string,
		pending: string,
		kept:    string,
		undone:  string,
	}
	for c in ([?]Case {
			{wire.CHANGE_CREATED, "", "Created Clock (clock)", "Kept new Clock (clock)", "Removed Clock (clock)"},
			{wire.CHANGE_CREATED, "clock", "Created Clock (clock)", "Kept new Clock (clock)", "Removed Clock (clock)"},
			{wire.CHANGE_CREATED, "Old clock", "Created Clock (clock)", "Kept new Clock (clock)", "Removed Clock (clock)"},
			{wire.CHANGE_UPDATED, "", "Updated Clock (clock)", "Kept changes to Clock (clock)", "Reverted clock"},
			{wire.CHANGE_UPDATED, "clock", "Updated Clock (clock)", "Kept changes to Clock (clock)", "Reverted clock"},
			{wire.CHANGE_UPDATED, "Old clock", "Updated Clock (clock)", "Kept changes to Clock (clock)", "Reverted Old clock (clock)"},
			{wire.CHANGE_REMOVED, "", "Removed Clock (clock)", "Kept removal of Clock (clock)", "Restored clock"},
			{wire.CHANGE_REMOVED, "clock", "Removed Clock (clock)", "Kept removal of Clock (clock)", "Restored clock"},
			{wire.CHANGE_REMOVED, "Old clock", "Removed Clock (clock)", "Kept removal of Clock (clock)", "Restored Old clock (clock)"},
		}) {
		for action in ([?]u8 {wire.ACTION_KEEP, wire.ACTION_UNDO}) {
			r: Rig
			setup(&r)
			defer teardown(&r)
			changed := titled(c.kind, "clock", "Clock")
			changed.before = c.before
			changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, changed))
			testing.expect_value(t, row_texts(&r), strings.concatenate({"Changed on disk | ", c.pending, " | ", DECIDE_FIRST}, context.temp_allocator))
			testing.expect(t, changebar.press(&r.b, .Keep if action == wire.ACTION_KEEP else .Undo))
			changebar.apply(&r.b, wire.Change_Action_Result{action = action, ok = true})
			testing.expect_value(t, row_texts(&r), c.kept if action == wire.ACTION_KEEP else c.undone)
		}
	}
}

@(test)
a_decided_row_falls_back_to_the_slug_and_a_turn_with_no_readable_diff_to_a_plain_row :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "claudeusage")))
	testing.expect(t, changebar.press(&r.b, .Undo))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = true})
	testing.expect_value(t, row_texts(&r), "Removed claudeusage")

	changebar.apply(&r.b, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	changebar.apply(&r.b, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, can_keep = true, can_undo = true})
	testing.expect(t, changebar.press(&r.b, .Keep))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_KEEP, ok = true})
	testing.expect_value(t, row_texts(&r), "Kept the changes")
	changebar.apply(&r.b, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	changebar.apply(&r.b, wire.Turn_Result{outcome = wire.OUTCOME_STOPPED, can_keep = true, can_undo = true})
	testing.expect(t, changebar.press(&r.b, .Undo))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = true})
	testing.expect_value(t, row_texts(&r), "Undid the changes")
}

@(test)
a_long_list_of_decided_changes_is_counted :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED,
		entry(wire.CHANGE_CREATED, "a"),
		entry(wire.CHANGE_CREATED, "b"),
		entry(wire.CHANGE_CREATED, "c"),
		entry(wire.CHANGE_CREATED, "d"),
		entry(wire.CHANGE_CREATED, "e"),
		entry(wire.CHANGE_CREATED, "f"),
	))
	testing.expect(t, changebar.press(&r.b, .Undo))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = true})
	testing.expect_value(t, row_texts(&r), "Removed a | Removed b | Removed c | Removed d | and 2 more")
}

@(test)
widgets_from_the_open_change_session_are_marked_until_it_is_decided :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	testing.expect_value(t, len(changebar.widget_marks(&r.b)), 0)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED,
		entry(wire.CHANGE_CREATED, "clock"),
		entry(wire.CHANGE_UPDATED, "starter"),
		entry(wire.CHANGE_REMOVED, "weather"),
		entry(wire.CHANGE_CREATED, "notes", wire.SURFACE_RECIPES),
		entry(wire.CHANGE_CREATED, "layout", wire.SURFACE_LAYOUT),
	))
	marks := changebar.widget_marks(&r.b)
	// Only an extension that is still there is a widget the user is deciding about: not a removed one, not a file.
	testing.expect_value(t, len(marks), 2)
	testing.expect_value(t, marks[0], changebar.Widget_Mark{"clock", .New})
	testing.expect_value(t, marks[1], changebar.Widget_Mark{"starter", .Edited})

	// An action under way, and a refusal that leaves the session open, keep the marks.
	testing.expect(t, changebar.press(&r.b, .Keep))
	testing.expect_value(t, len(changebar.widget_marks(&r.b)), 2)
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_KEEP, ok = false, open = true, detail = "HEAD moved"})
	testing.expect_value(t, len(changebar.widget_marks(&r.b)), 2)

	// Keep ends them.
	testing.expect(t, changebar.press(&r.b, .Keep))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_KEEP, ok = true})
	testing.expect_value(t, len(changebar.widget_marks(&r.b)), 0)
}

@(test)
the_marks_end_with_every_way_the_session_stops_being_open :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	testing.expect(t, changebar.press(&r.b, .Undo))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = true})
	testing.expect_value(t, len(changebar.widget_marks(&r.b)), 0)

	changebar.apply(&r.b, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	testing.expect_value(t, len(changebar.widget_marks(&r.b)), 1)
	// The next accepted turn, a failed action on a completed session and a core that went away all end the decision.
	changebar.apply(&r.b, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	testing.expect_value(t, len(changebar.widget_marks(&r.b)), 0)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	testing.expect(t, changebar.press(&r.b, .Keep))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_KEEP, ok = false, open = false, detail = "gone"})
	testing.expect_value(t, len(changebar.widget_marks(&r.b)), 0)
	changebar.apply(&r.b, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, entry(wire.CHANGE_CREATED, "clock")))
	testing.expect(t, changebar.core_lost(&r.b))
	testing.expect_value(t, len(changebar.widget_marks(&r.b)), 0)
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
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created clock | " + DECIDE_FIRST + " | Undo failed: cannot undo: HEAD moved")
	testing.expect_value(t, changebar.lines(&r.b)[3].tone, changebar.Tone.Failed)
	// It can be tried again, and a second refusal replaces the first.
	testing.expect(t, changebar.press(&r.b, .Undo))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = false, open = true, detail = "still moved"})
	testing.expect_value(t, row_texts(&r), "Changed on disk | Created clock | " + DECIDE_FIRST + " | Undo failed: still moved")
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
	testing.expect_value(t, strings.join(texts[:], "|", context.temp_allocator), "Changed on disk|Created clock|" + DECIDE_FIRST + "|Keep|Undo")

	keep, undo := changebar.button_rect(&r.b, top, .Keep), changebar.button_rect(&r.b, top, .Undo)
	testing.expect(t, keep.w > 0 && keep.h > 0 && undo.w > 0)
	// Keep is the primary, rightmost button, and the two do not overlap.
	testing.expect(t, undo.x + undo.w <= keep.x)
	testing.expect(t, keep.x + keep.w <= WIDTH - tokens.POPOVER_INSET)
	// The bar is under its top edge, and its height covers its card and the gap below.
	testing.expect(t, keep.y >= top)
	testing.expect(t, keep.y + keep.h <= top + changebar.height(&r.b) - tokens.POPOVER_INSET)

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
the_slug_is_drawn_quieter_beside_the_title_and_the_title_gives_way_first :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, titled(wire.CHANGE_CREATED, "claudeusage", "Claude usage - Pro")))
	list: draw.Draw_List
	defer draw.destroy(&list)
	changebar.emit(&r.b, 0, WIDTH, &list)
	title, slug: draw.Glyph_Run
	found_title, found_slug := false, false
	for op in list.ops {
		if run, ok := op.(draw.Glyph_Run); ok {
			switch run.text {
			case "Created Claude usage - Pro":
				title, found_title = run, true
			case "claudeusage":
				slug, found_slug = run, true
			}
		}
	}
	testing.expect(t, found_title && found_slug)
	testing.expect_value(t, title.fill, draw.Fill.Text)
	testing.expect_value(t, slug.fill, draw.Fill.Text_Secondary)
	// The slug starts after the title, on the same baseline, and fits the bar.
	testing.expect(t, slug.x >= title.x + title.width)
	testing.expect_value(t, slug.baseline, title.baseline)
	testing.expect(t, slug.x + slug.width <= WIDTH - tokens.POPOVER_INSET)

	// A title too long for the bar is cut, and the slug is still drawn in full after it.
	changebar.apply(&r.b, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, titled(wire.CHANGE_CREATED, "claudeusage", strings.repeat("w", 100, context.temp_allocator))))
	draw.clear(&list)
	changebar.emit(&r.b, 0, WIDTH, &list)
	cut, whole := false, false
	for op in list.ops {
		if run, ok := op.(draw.Glyph_Run); ok {
			cut ||= run.ellipsis && run.x + run.width <= WIDTH - tokens.POPOVER_INSET
			whole ||= run.text == "claudeusage" && run.x + run.width <= WIDTH - tokens.POPOVER_INSET
		}
	}
	testing.expect(t, cut && whole)
}

// Drawn is a run of text the bar is expected to draw, and its color.
Drawn :: struct {
	text: string,
	fill: draw.Fill,
}

// expect_drawn checks that the bar draws each run, in its color.
expect_drawn :: proc(t: ^testing.T, r: ^Rig, want: ..Drawn, loc := #caller_location) {
	list: draw.Draw_List
	defer draw.destroy(&list)
	changebar.emit(&r.b, 0, WIDTH, &list)
	for w in want {
		found := false
		for op in list.ops {
			if run, ok := op.(draw.Glyph_Run); ok && run.text == w.text {
				found = true
				testing.expectf(t, run.fill == w.fill, "%q is drawn in %v, want %v", w.text, run.fill, w.fill, loc = loc)
			}
		}
		testing.expectf(t, found, "%q is not drawn", w.text, loc = loc)
	}
}

// A row that names a change draws the name in the primary color and the slug quieter beside it, before and after the
// decision, so the first decided row, which carries the dot, reads like the rows under it. Only rows that report a state
// are quieter.
@(test)
a_row_that_names_a_change_keeps_the_primary_color_after_the_decision :: proc(t: ^testing.T) {
	Case :: struct {
		action:        u8,
		first, second: string,
	}
	for c in ([?]Case{{wire.ACTION_KEEP, "Kept new Moon", "Kept changes to Clock"}, {wire.ACTION_UNDO, "Removed Moon", "Reverted clock"}}) {
		r: Rig
		setup(&r)
		defer teardown(&r)
		changebar.apply(&r.b, result(wire.OUTCOME_CHANGED, titled(wire.CHANGE_CREATED, "moon", "Moon"), titled(wire.CHANGE_UPDATED, "clock", "Clock")))
		expect_drawn(t, &r, {"Changed on disk", .Text_Secondary}, {"Created Moon", .Text}, {"moon", .Text_Secondary})

		testing.expect(t, changebar.press(&r.b, .Keep if c.action == wire.ACTION_KEEP else .Undo))
		changebar.apply(&r.b, wire.Change_Action_Result{action = c.action, ok = true})
		testing.expect_value(t, changebar.lines(&r.b)[0].tone, changebar.Tone.Changed)
		expect_drawn(t, &r, {c.first, .Text}, {"moon", .Text_Secondary}, {c.second, .Text})
	}

	// A decision with no changes to name reports a state, so it stays quieter.
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, can_keep = true, can_undo = true})
	testing.expect(t, changebar.press(&r.b, .Keep))
	changebar.apply(&r.b, wire.Change_Action_Result{action = wire.ACTION_KEEP, ok = true})
	expect_drawn(t, &r, {"Kept the changes", .Text_Secondary})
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
			testing.expect(t, run.x + run.width <= WIDTH - tokens.POPOVER_INSET)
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

@(test)
a_known_empty_final_diff_clears_live_membership :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changebar.apply(&r.b, wire.Session_Changes{changes = {entry(wire.CHANGE_CREATED, "clock")}})
	testing.expect_value(t, len(changebar.widget_marks(&r.b)), 1)
	changebar.apply(&r.b, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING})
	testing.expect_value(t, len(changebar.widget_marks(&r.b)), 0)
	testing.expect_value(t, changebar.phase(&r.b), changebar.Phase.None)
}
