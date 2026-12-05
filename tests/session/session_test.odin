package session_test

import "core:strings"
import "core:testing"
import "../../shell/changebar"
import "../../shell/composer"
import "../../shell/draw"
import "../../shell/kit"
import "../../shell/layout"
import "../../shell/retained"
import "../../shell/session"
import "../../shell/wire"
import "../treegen"

// Rig is a composer with a host that accepts every submit, a store, and the inbox between the wire and them.
Rig :: struct {
	c:     composer.Composer,
	store: retained.Store,
	inbox: session.Inbox,
	fixed: layout.Fixed_Measurer,
	sent:  int,
}

setup :: proc(r: ^Rig) {
	r.fixed = {advance = 7, metrics = {ascent = 10, descent = 3}}
	retained.init(&r.store, layout.fixed_measurer(&r.fixed), 360)
	composer.init(&r.c, {data = r, send = proc(data: rawptr, _: string) -> bool {
			(^Rig)(data).sent += 1
			return true
		}, changed = proc(data: rawptr) {
			retained.top_changed(&(^Rig)(data).store)
		}})
	composer.set_measurer(&r.c, layout.fixed_measurer(&r.fixed))
}

teardown :: proc(r: ^Rig) {
	composer.destroy(&r.c)
	retained.destroy(&r.store)
	session.destroy(&r.inbox)
}

started :: proc(r: ^Rig) {
	composer.insert_text(&r.c, "add a clock")
	_ = composer.submit(&r.c)
}

@(test)
turn_messages_are_core_messages_and_widget_messages_still_are :: proc(t: ^testing.T) {
	testing.expect(t, session.is_core_message(wire.Turn_Status{}))
	testing.expect(t, session.is_core_message(wire.Turn_Result{}))
	testing.expect(t, session.is_core_message(wire.Widget_Stopped{}))
	testing.expect(t, session.is_core_message(wire.Change_Action_Result{}))
	testing.expect(t, !session.is_core_message(wire.Visibility{}))
	testing.expect(t, !session.is_core_message(wire.Hello{}))
}

@(test)
drained_turn_messages_reach_the_composer :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	started(&r)
	session.push(&r.inbox, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	testing.expect(t, session.drain(&r.inbox, &r.store, &r.c))
	testing.expect_value(t, composer.state(&r.c), composer.State.Running)
	session.push(&r.inbox, wire.Turn_Status{state = wire.TURN_WORKING, detail = strings.clone("Building")})
	session.push(&r.inbox, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING})
	testing.expect(t, session.drain(&r.inbox, &r.store, &r.c))
	testing.expect_value(t, composer.state(&r.c), composer.State.Idle)
	testing.expect_value(t, composer.status(&r.c).text, "Changed nothing")
}

@(test)
a_turn_message_nobody_waits_for_changes_nothing :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	session.push(&r.inbox, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = strings.clone("stray")})
	testing.expect(t, !session.drain(&r.inbox, &r.store, &r.c))
	testing.expect_value(t, composer.status(&r.c).text, "")
}

@(test)
a_turn_message_with_no_composer_is_dropped_without_a_leak :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	session.push(&r.inbox, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = strings.clone("stray")})
	testing.expect(t, !session.drain(&r.inbox, &r.store))
}

@(test)
a_core_that_restarts_or_goes_down_ends_the_turn_in_flight :: proc(t: ^testing.T) {
	for state in ([?]retained.Core_State{.Restarting, .Down}) {
		r: Rig
		setup(&r)
		defer teardown(&r)
		started(&r)
		session.push(&r.inbox, wire.Turn_Status{state = wire.TURN_ACCEPTED})
		session.push_core_change(&r.inbox, state, "crashed")
		testing.expect(t, session.drain(&r.inbox, &r.store, &r.c))
		testing.expect_value(t, composer.state(&r.c), composer.State.Idle)
		testing.expect_value(t, composer.status(&r.c).tone, composer.Tone.Failed)
		testing.expect(t, composer.can_submit(&r.c))
	}
}

@(test)
the_composer_draws_what_the_turn_messages_changed :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	retained.set_visible(&r.store, true)
	retained.set_top(&r.store, {
		data = &r.c,
		height = proc(data: rawptr, width: f32) -> f32 {
			return composer.height((^composer.Composer)(data), width)
		},
		emit = composer.emit_region,
	})
	rec: draw.Recording_Painter
	defer draw.destroy_recording(&rec)
	testing.expect(t, retained.paint(&r.store, draw.recording_painter(&rec)))
	started(&r)
	testing.expect(t, paint_has_status(t, &r, &rec, "Sending…"))
	session.push(&r.inbox, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING})
	testing.expect(t, session.drain(&r.inbox, &r.store, &r.c))
	testing.expect(t, paint_has_status(t, &r, &rec, "Changed nothing"))
	testing.expect(t, !retained.has_pending(&r.store))
}

paint_has_status :: proc(t: ^testing.T, r: ^Rig, rec: ^draw.Recording_Painter, text: string) -> bool {
	if !retained.paint(&r.store, draw.recording_painter(rec)) {
		return false
	}
	for op in rec.last.list.ops {
		if run, ok := op.(draw.Glyph_Run); ok && run.text == text {
			return true
		}
	}
	return false
}

// Bar_Rig is a Rig with the Keep/Undo bar beside the composer.
Bar_Rig :: struct {
	using rig: Rig,
	bar:       changebar.Bar,
	actions:   [dynamic]u8,
	painter:   draw.Recording_Painter,
}

bar_setup :: proc(r: ^Bar_Rig) {
	setup(&r.rig)
	changebar.init(&r.bar, {data = r, send = proc(data: rawptr, action: u8) -> bool {
			append(&(^Bar_Rig)(data).actions, action)
			return true
		}})
	changebar.set_measurer(&r.bar, layout.fixed_measurer(&r.fixed))
}

bar_teardown :: proc(r: ^Bar_Rig) {
	delete(r.actions)
	draw.destroy_recording(&r.painter)
	changebar.destroy(&r.bar)
	teardown(&r.rig)
}

@(test)
a_turn_result_reaches_the_composer_and_the_bar_and_an_action_answer_reaches_the_bar :: proc(t: ^testing.T) {
	r: Bar_Rig
	bar_setup(&r)
	defer bar_teardown(&r)
	started(&r)
	changes := make([]wire.Change_Entry, 1)
	changes[0] = {surface = wire.SURFACE_EXTENSION, name = strings.clone("clock"), kind = wire.CHANGE_CREATED}
	session.push(&r.inbox, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	session.push(&r.inbox, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, changes = changes, can_keep = true, can_undo = true})
	testing.expect(t, session.drain(&r.inbox, &r.store, &r.c, &r.bar))
	// The bar says what changed, so the composer has nothing stale to say about it.
	testing.expect_value(t, composer.status(&r.c).text, "")
	testing.expect_value(t, changebar.phase(&r.bar), changebar.Phase.Pending)
	testing.expect(t, changebar.press(&r.bar, .Undo))
	testing.expect_value(t, r.actions[0], wire.ACTION_UNDO)

	session.push(&r.inbox, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = true})
	testing.expect(t, session.drain(&r.inbox, &r.store, &r.c, &r.bar))
	testing.expect_value(t, changebar.phase(&r.bar), changebar.Phase.Closed)
	testing.expect_value(t, changebar.lines(&r.bar)[0].text, "Removed clock")
	testing.expect_value(t, composer.status(&r.c).text, "")
}

tree_of :: proc(title: string) -> []byte {
	return treegen.encode({{key = 1, kind = .Card, parent = -1, text = title}})
}

has_text :: proc(r: ^Bar_Rig, text: string) -> bool {
	retained.set_visible(&r.store, true)
	retained.repaint(&r.store)
	_ = retained.paint(&r.store, draw.recording_painter(&r.painter))
	for op in r.painter.last.list.ops {
		if run, ok := op.(draw.Glyph_Run); ok && run.text == text {
			return true
		}
	}
	return false
}

@(test)
widgets_of_the_open_change_session_are_marked_until_it_is_decided :: proc(t: ^testing.T) {
	r: Bar_Rig
	bar_setup(&r)
	defer bar_teardown(&r)
	retained.set_width(&r.store, 400)
	started(&r)
	changes := make([]wire.Change_Entry, 2)
	changes[0] = {surface = wire.SURFACE_EXTENSION, name = strings.clone("clock"), kind = wire.CHANGE_CREATED}
	changes[1] = {surface = wire.SURFACE_EXTENSION, name = strings.clone("weather"), kind = wire.CHANGE_UPDATED}
	session.push(&r.inbox, wire.Widget_Tree{extension_id = strings.clone("clock"), tree = tree_of("Clock")})
	session.push(&r.inbox, wire.Widget_Tree{extension_id = strings.clone("weather"), tree = tree_of("Weather")})
	session.push(&r.inbox, wire.Widget_Tree{extension_id = strings.clone("notes"), tree = tree_of("Notes")})
	session.push(&r.inbox, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, changes = changes, can_keep = true, can_undo = true})
	testing.expect(t, session.drain(&r.inbox, &r.store, &r.c, &r.bar))
	testing.expect(t, has_text(&r, kit.NOT_KEPT_NEW))
	testing.expect(t, has_text(&r, kit.NOT_KEPT_EDITED))
	sum, _ := retained.summary(&r.store, "notes")
	testing.expect_value(t, sum.nodes, 1)

	// Keep clears the marks: the widgets are the user's now.
	session.push(&r.inbox, wire.Change_Action_Result{action = wire.ACTION_KEEP, ok = true})
	testing.expect(t, session.drain(&r.inbox, &r.store, &r.c, &r.bar))
	for id in ([?]string{"clock", "weather"}) {
		sum, _ = retained.summary(&r.store, id)
		testing.expect_value(t, sum.nodes, 1)
	}
}

@(test)
a_refused_decision_keeps_the_marks_and_a_core_that_goes_away_drops_them :: proc(t: ^testing.T) {
	r: Bar_Rig
	bar_setup(&r)
	defer bar_teardown(&r)
	started(&r)
	changes := make([]wire.Change_Entry, 1)
	changes[0] = {surface = wire.SURFACE_EXTENSION, name = strings.clone("clock"), kind = wire.CHANGE_CREATED}
	session.push(&r.inbox, wire.Widget_Tree{extension_id = strings.clone("clock"), tree = tree_of("Clock")})
	session.push(&r.inbox, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, changes = changes, can_keep = true, can_undo = true})
	_ = session.drain(&r.inbox, &r.store, &r.c, &r.bar)
	sum, _ := retained.summary(&r.store, "clock")
	testing.expect_value(t, sum.nodes, 3)

	testing.expect(t, changebar.press(&r.bar, .Keep))
	session.push(&r.inbox, wire.Change_Action_Result{action = wire.ACTION_KEEP, ok = false, open = true, detail = strings.clone("tree moved")})
	_ = session.drain(&r.inbox, &r.store, &r.c, &r.bar)
	sum, _ = retained.summary(&r.store, "clock")
	testing.expect_value(t, sum.nodes, 3)

	session.push_core_change(&r.inbox, .Down, "crashed")
	_ = session.drain(&r.inbox, &r.store, &r.c, &r.bar)
	sum, _ = retained.summary(&r.store, "clock")
	testing.expect_value(t, sum.nodes, 1)
}

@(test)
a_bar_message_with_no_bar_is_dropped_without_a_leak :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	session.push(&r.inbox, wire.Change_Action_Result{action = wire.ACTION_KEEP, detail = strings.clone("stray")})
	testing.expect(t, !session.drain(&r.inbox, &r.store, &r.c))
}

@(test)
a_core_that_restarts_or_goes_down_ends_the_decision_the_bar_held :: proc(t: ^testing.T) {
	for state in ([?]retained.Core_State{.Restarting, .Down}) {
		r: Bar_Rig
		bar_setup(&r)
		defer bar_teardown(&r)
		changes := make([]wire.Change_Entry, 1)
		changes[0] = {surface = wire.SURFACE_EXTENSION, name = strings.clone("clock"), kind = wire.CHANGE_CREATED}
		session.push(&r.inbox, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, changes = changes, can_keep = true, can_undo = true})
		session.push_core_change(&r.inbox, state, "crashed")
		testing.expect(t, session.drain(&r.inbox, &r.store, &r.c, &r.bar))
		testing.expect_value(t, changebar.phase(&r.bar), changebar.Phase.Closed)
		testing.expect(t, !changebar.shown(&r.bar, .Undo))
	}
}
