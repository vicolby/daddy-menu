package session_test

import "core:strings"
import "core:testing"
import "../../shell/composer"
import "../../shell/draw"
import "../../shell/layout"
import "../../shell/retained"
import "../../shell/session"
import "../../shell/wire"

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
		height = proc(data: rawptr) -> f32 {
			return composer.height((^composer.Composer)(data))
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
