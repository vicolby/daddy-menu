package testdriver_test

import "core:strings"
import "core:sync"
import "core:testing"
import "../../shell/popover"
import "../../shell/session"
import "../../shell/testdriver"
import wire "../../shell/wire"

// Composer_Rig is a driver whose link records what the shell sends the core, and can be cut.
Composer_Rig :: struct {
	p:         popover.Popover,
	d:         testdriver.Driver,
	inbox:     session.Inbox,
	sent:      [dynamic]string,
	connected: bool,
}

composer_setup :: proc(r: ^Composer_Rig) {
	r.connected = true
	testdriver.init(&r.d, &r.p, &r.inbox)
	popover.init(&r.p, testdriver.window(&r.d), {data = r, send = proc(data: rawptr, msg: wire.Message) -> bool {
			r := (^Composer_Rig)(data)
			if submit, ok := msg.(wire.Turn_Submit); ok {
				if !r.connected {
					return false
				}
				append(&r.sent, strings.clone(submit.text))
			}
			return true
		}})
}

composer_teardown :: proc(r: ^Composer_Rig) {
	for text in r.sent {
		delete(text)
	}
	delete(r.sent)
	testdriver.destroy(&r.d)
	session.destroy(&r.inbox)
}

say_to :: proc(r: ^Composer_Rig, command: string) -> testdriver.Reply {
	sync.lock(&env_lock)
	defer sync.unlock(&env_lock)
	reply := testdriver.execute(&r.d, command, context.temp_allocator)
	testdriver.paint_wanted(&r.d)
	return reply
}

// field_line is the composer query's one line.
field_line :: proc(t: ^testing.T, r: ^Composer_Rig, loc := #caller_location) -> string {
	reply := say_to(r, "composer")
	if !testing.expect_value(t, reply.head, "ok 1", loc) {
		return ""
	}
	return reply.body[0]
}

expect_field :: proc(t: ^testing.T, r: ^Composer_Rig, want: string, loc := #caller_location) {
	testing.expect_value(t, field_line(t, r, loc), want, loc)
}

// push_to_core is the core answering, which reaches the driver through the inbox as it does in the app.
core_says :: proc(r: ^Composer_Rig, msg: wire.Message) {
	session.push(&r.inbox, msg)
}

drawn_text :: proc(r: ^Composer_Rig, text: string) -> bool {
	for line in say_to(r, "draw-list").body {
		if strings.has_prefix(line, "glyphs") && strings.contains(line, text) {
			return true
		}
	}
	return false
}

@(test)
typed_text_edits_the_composer_and_submit_sends_it :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	testing.expect_value(t, say_to(&r, "type hello").err, "the popover is not visible")
	say_to(&r, "open-popover")
	expect_field(t, &r, `state=idle tone=none status="" text="" caret=0 selection=0,0 marked=none can_submit=false`)
	testing.expect_value(t, say_to(&r, "type add a clock").head, "ok")
	expect_field(t, &r, `state=idle tone=none status="" text="add a clock" caret=11 selection=11,11 marked=none can_submit=true`)
	testing.expect(t, drawn_text(&r, "add a clock"))
	testing.expect_value(t, say_to(&r, "submit").head, "ok sent")
	testing.expect_value(t, len(r.sent), 1)
	testing.expect_value(t, r.sent[0], "add a clock")
	expect_field(t, &r, `state=sending tone=running status="Sending…" text="add a clock" caret=11 selection=11,11 marked=none can_submit=false`)
}

@(test)
the_running_state_and_status_text_are_drawn_while_a_turn_runs :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	say_to(&r, "type add a clock")
	say_to(&r, "submit")
	testing.expect(t, drawn_text(&r, "Sending…"))
	core_says(&r, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	testing.expect(t, strings.contains(field_line(t, &r), `state=running tone=running status="Working…"`))
	testing.expect(t, drawn_text(&r, "Working…"))
	core_says(&r, wire.Turn_Status{state = wire.TURN_WORKING, detail = strings.clone("Building")})
	testing.expect(t, strings.contains(field_line(t, &r), `status="Building"`))
	testing.expect(t, drawn_text(&r, "Building"))
}

@(test)
a_second_submit_and_more_typing_are_ignored_while_a_turn_runs :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	say_to(&r, "type first")
	say_to(&r, "submit")
	core_says(&r, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	testing.expect_value(t, say_to(&r, "submit").head, "ok ignored")
	testing.expect_value(t, say_to(&r, "type more").head, "ok ignored")
	testing.expect_value(t, say_to(&r, "key delete-backward").head, "ok ignored")
	testing.expect_value(t, len(r.sent), 1)
	testing.expect(t, strings.contains(field_line(t, &r), `text="first"`))
	events := say_to(&r, "events")
	testing.expect_value(t, events.head, "ok 1")
}

@(test)
outcomes_show_truthfully :: proc(t: ^testing.T) {
	Case :: struct {
		result: wire.Turn_Result,
		want:   string,
		text:   string,
	}
	cases := [?]Case {
		{wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING}, `tone=nothing status="Changed nothing" text="add a clock"`, "Changed nothing"},
		{wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = "the agent failed"}, `tone=failed status="Failed: the agent failed" text="add a clock"`, "Failed: the agent failed"},
		{wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, changes = {{surface = wire.SURFACE_EXTENSION, name = "clock", kind = wire.CHANGE_CREATED}}}, `tone=changed status="Changed clock" text=""`, "Changed clock"},
	}
	for c in cases {
		r: Composer_Rig
		composer_setup(&r)
		defer composer_teardown(&r)
		say_to(&r, "open-popover")
		say_to(&r, "type add a clock")
		say_to(&r, "submit")
		core_says(&r, wire.Turn_Status{state = wire.TURN_ACCEPTED})
		result := c.result
		result.detail = strings.clone(result.detail)
		if len(result.changes) > 0 {
			changes := make([]wire.Change_Entry, len(result.changes))
			for entry, i in result.changes {
				changes[i] = entry
				changes[i].name = strings.clone(entry.name)
			}
			result.changes = changes
		}
		core_says(&r, result)
		testing.expect(t, strings.contains(field_line(t, &r), c.want), c.want)
		testing.expect(t, drawn_text(&r, c.text))
		testing.expect(t, strings.contains(field_line(t, &r), "state=idle"))
	}
}

@(test)
a_submit_the_core_refuses_says_it_did_not_start :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	say_to(&r, "type add a clock")
	say_to(&r, "submit")
	core_says(&r, wire.Turn_Status{state = wire.TURN_REJECTED, detail = strings.clone("keep or undo the last turn's changes first")})
	testing.expect(t, strings.contains(field_line(t, &r), `state=idle tone=not-started status="Not started: keep or undo the last turn's changes first" text="add a clock"`))
}

@(test)
a_submit_with_no_wire_says_the_core_is_not_connected :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	r.connected = false
	say_to(&r, "open-popover")
	say_to(&r, "type add a clock")
	testing.expect_value(t, say_to(&r, "submit").head, "ok ignored")
	testing.expect(t, strings.contains(field_line(t, &r), `state=idle tone=not-started status="Not started: the core is not connected"`))
}

@(test)
text_being_composed_is_marked_and_committed_by_the_driver :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	say_to(&r, "type add ")
	testing.expect_value(t, say_to(&r, "compose とけい").head, "ok")
	testing.expect(t, strings.contains(field_line(t, &r), `text="add とけい"`))
	testing.expect(t, strings.contains(field_line(t, &r), `marked=4,13 can_submit=false`))
	testing.expect_value(t, say_to(&r, "submit").head, "ok ignored")
	testing.expect_value(t, say_to(&r, "type 時計").head, "ok")
	testing.expect(t, strings.contains(field_line(t, &r), `text="add 時計" caret=10 selection=10,10 marked=none can_submit=true`))
	say_to(&r, "compose x")
	testing.expect_value(t, say_to(&r, "cancel-compose").head, "ok")
	testing.expect(t, strings.contains(field_line(t, &r), `text="add 時計"`))
	say_to(&r, "compose y")
	testing.expect_value(t, say_to(&r, "commit-compose").head, "ok")
	testing.expect(t, strings.contains(field_line(t, &r), `text="add 時計y" caret=11 selection=11,11 marked=none`))
}

@(test)
keys_edit_and_move_in_the_driver :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	say_to(&r, "type one two")
	testing.expect_value(t, say_to(&r, "key select-word-left").head, "ok")
	testing.expect(t, strings.contains(field_line(t, &r), `selection=4,7`))
	testing.expect_value(t, say_to(&r, "key delete-backward").head, "ok")
	testing.expect(t, strings.contains(field_line(t, &r), `text="one "`))
	testing.expect_value(t, say_to(&r, "key move-home").head, "ok")
	testing.expect(t, strings.contains(field_line(t, &r), `caret=0`))
	testing.expect_value(t, say_to(&r, "key dance").err, `unknown key "dance"`)
	testing.expect_value(t, say_to(&r, "key").err, "usage: key <name>")
}

@(test)
the_enter_key_submits_like_the_submit_command :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	say_to(&r, "type hi")
	testing.expect_value(t, say_to(&r, "key submit").head, "ok")
	testing.expect_value(t, len(r.sent), 1)
}

@(test)
a_closed_popover_has_no_composer_to_use :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	testing.expect_value(t, say_to(&r, "submit").err, "the popover is not visible")
	testing.expect_value(t, say_to(&r, "key move-home").err, "the popover is not visible")
	testing.expect_value(t, say_to(&r, "compose x").err, "the popover is not visible")
}

@(test)
a_turn_that_ends_while_the_popover_is_closed_is_taken_but_paints_nothing :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	say_to(&r, "type keep me")
	say_to(&r, "submit")
	say_to(&r, "close-popover")
	before := say_to(&r, "counters")
	core_says(&r, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING})
	testing.expect(t, strings.contains(field_line(t, &r), `state=idle tone=nothing status="Changed nothing" text="keep me"`))
	after := say_to(&r, "counters")
	testing.expect_value(t, after.body[8], before.body[8])
	say_to(&r, "open-popover")
	testing.expect(t, drawn_text(&r, "Changed nothing"))
}
