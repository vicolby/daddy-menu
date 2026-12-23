package testdriver_test

import "core:strings"
import "core:sync"
import "core:testing"
import "../../shell/app"
import "../treegen"
import "../../shell/session"
import "../../shell/testdriver"
import wire "../../shell/wire"

// Composer_Rig is a driver whose link records what the shell sends the core, and can be cut.
Composer_Rig :: struct {
	a:         app.App,
	d:         testdriver.Driver,
	sent:      [dynamic]string,
	// actions is each Keep or Undo the shell sent the core, as wire.ACTION_KEEP or wire.ACTION_UNDO.
	actions:   [dynamic]u8,
	connected: bool,
}

composer_setup :: proc(r: ^Composer_Rig) {
	r.connected = true
	testdriver.init(&r.d, &r.a, {data = r, send = proc(data: rawptr, msg: wire.Message) -> bool {
			r := (^Composer_Rig)(data)
			if submit, ok := msg.(wire.Turn_Submit); ok {
				if !r.connected {
					return false
				}
				append(&r.sent, strings.clone(submit.text))
			}
			#partial switch _ in msg {
			case wire.Keep:
				append(&r.actions, wire.ACTION_KEEP)
			case wire.Undo:
				append(&r.actions, wire.ACTION_UNDO)
			}
			return true
		}})
}

composer_teardown :: proc(r: ^Composer_Rig) {
	for text in r.sent {
		delete(text)
	}
	delete(r.sent)
	delete(r.actions)
	testdriver.destroy(&r.d)
	session.destroy(&r.a.inbox)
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
	session.push(&r.a.inbox, msg)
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
a_turn_that_changed_things_leaves_the_composer_empty_and_the_bar_says_what_changed :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	say_to(&r, "type add a clock")
	say_to(&r, "submit")
	core_says(&r, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	core_says(&r, a_clock_was_created())
	testing.expect(t, strings.contains(field_line(t, &r), `tone=none status="" text=""`), field_line(t, &r))
	testing.expect(t, strings.contains(field_line(t, &r), "state=idle"))
	testing.expect(t, drawn_text(&r, "Created clock"))
	testing.expect(t, !drawn_text(&r, "Changed clock"))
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

// Closing the popover goes through the shell's own visibility routing, which drops a composition in progress, as the
// platform's input method does when the window closes.
@(test)
closing_the_popover_drops_the_composition :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	say_to(&r, "type add ")
	say_to(&r, "compose とけい")
	say_to(&r, "close-popover")
	say_to(&r, "open-popover")
	testing.expect(t, strings.contains(field_line(t, &r), `text="add " caret=4 selection=4,4 marked=none`))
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

// bar_line is the Keep/Undo bar query's one line.
bar_line :: proc(t: ^testing.T, r: ^Composer_Rig, loc := #caller_location) -> string {
	reply := say_to(r, "changebar")
	if !testing.expect_value(t, reply.head, "ok 1", loc) {
		return ""
	}
	return reply.body[0]
}

// a_clock_was_created is the core reporting a turn that created the clock extension with its session open.
a_clock_was_created :: proc() -> wire.Turn_Result {
	changes := make([]wire.Change_Entry, 1)
	changes[0] = {surface = wire.SURFACE_EXTENSION, name = strings.clone("clock"), kind = wire.CHANGE_CREATED}
	return wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, changes = changes, can_keep = true, can_undo = true}
}

@(test)
the_keep_undo_bar_shows_what_the_core_reported_and_is_drawn_with_its_buttons :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	testing.expect(t, strings.has_prefix(bar_line(t, &r), "phase=none tone=none keep=hidden undo=hidden height=0 "))
	say_to(&r, "type add a clock")
	say_to(&r, "submit")
	core_says(&r, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	core_says(&r, a_clock_was_created())
	line := bar_line(t, &r)
	testing.expect(t, strings.has_prefix(line, "phase=pending tone=changed keep=enabled undo=enabled height="), line)
	testing.expect(t, strings.has_suffix(line, `rows="Changed on disk | Created clock | Keep or Undo to ask again or quit."`), line)
	for text in ([?]string{"Changed on disk", "Created clock", "Keep", "Undo"}) {
		testing.expect(t, drawn_text(&r, text), text)
	}
}

@(test)
pressing_a_bar_button_sends_the_action_and_the_answer_ends_the_decision :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	testing.expect_value(t, say_to(&r, "press undo").err, "the bar does not show undo")
	core_says(&r, a_clock_was_created())
	testing.expect_value(t, say_to(&r, "press nope").err, "usage: press <keep|undo>")
	testing.expect_value(t, say_to(&r, "press undo").head, "ok sent")
	testing.expect_value(t, len(r.actions), 1)
	testing.expect_value(t, r.actions[0], wire.ACTION_UNDO)
	testing.expect(t, strings.has_prefix(bar_line(t, &r), "phase=acting tone=changed keep=disabled undo=disabled "))
	// The buttons are off until the core answers, and a press on one sends nothing.
	testing.expect_value(t, say_to(&r, "press undo").head, "ok ignored")
	testing.expect_value(t, say_to(&r, "press keep").head, "ok ignored")
	testing.expect_value(t, len(r.actions), 1)

	core_says(&r, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = true})
	line := bar_line(t, &r)
	testing.expect(t, strings.has_prefix(line, "phase=closed tone=changed keep=hidden undo=hidden "), line)
	testing.expect(t, strings.has_suffix(line, `rows="Removed clock"`), line)
	testing.expect(t, drawn_text(&r, "Removed clock"))
	testing.expect(t, !drawn_text(&r, "Keep"))
}

@(test)
a_refused_undo_is_shown_beside_the_changes_and_can_be_pressed_again :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	core_says(&r, a_clock_was_created())
	testing.expect_value(t, say_to(&r, "press undo").head, "ok sent")
	core_says(&r, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = false, open = true, detail = strings.clone("HEAD moved")})
	line := bar_line(t, &r)
	testing.expect(t, strings.has_prefix(line, "phase=pending tone=changed keep=enabled undo=enabled "), line)
	testing.expect(t, strings.has_suffix(line, `rows="Changed on disk | Created clock | Keep or Undo to ask again or quit. | Undo failed: HEAD moved"`), line)
	testing.expect_value(t, say_to(&r, "press undo").head, "ok sent")
	testing.expect_value(t, len(r.actions), 2)
}

@(test)
a_turn_the_core_accepts_clears_the_bar :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	core_says(&r, a_clock_was_created())
	testing.expect(t, strings.has_prefix(bar_line(t, &r), "phase=pending"))
	core_says(&r, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	testing.expect(t, strings.has_prefix(bar_line(t, &r), "phase=none tone=none keep=hidden undo=hidden height=0 "))
}

@(test)
the_keep_command_sends_keep_without_a_button :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	testing.expect_value(t, say_to(&r, "keep").head, "ok")
	testing.expect_value(t, len(r.actions), 1)
	testing.expect_value(t, r.actions[0], wire.ACTION_KEEP)
}

@(test)
live_widgets_are_marked_while_the_composer_is_still_writing :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	say_to(&r, "open-popover")
	say_to(&r, "type add a clock")
	say_to(&r, "submit")
	core_says(&r, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	core_says(&r, wire.Turn_Status{state = wire.TURN_WORKING, detail = strings.clone("Writing files")})
	result := a_clock_was_created()
	core_says(&r, wire.Session_Changes{changes = result.changes})
	core_says(&r, wire.Widget_Tree{extension_id = strings.clone("clock"), tree = treegen.encode({{key = 42, kind = .Text, parent = -1, text = "hello"}})})
	testing.expect(t, strings.contains(field_line(t, &r), `state=running tone=running status="Writing files"`))
	testing.expect(t, drawn_text(&r, "New - not kept yet"))
	testing.expect(t, drawn_text(&r, "hello"))
	testing.expect(t, strings.contains(bar_line(t, &r), "phase=none"))
	core_says(&r, wire.Session_Changes{})
	say_to(&r, "redraw")
	testing.expect(t, !drawn_text(&r, "New - not kept yet"))
	result = a_clock_was_created()
	core_says(&r, wire.Session_Changes{changes = result.changes})
	say_to(&r, "redraw")
	testing.expect(t, drawn_text(&r, "New - not kept yet"))
	session.push_core_change(&r.a.inbox, .Down, "gone")
	say_to(&r, "redraw")
	testing.expect(t, !drawn_text(&r, "New - not kept yet"))
}

@(test)
successful_keep_and_undo_clear_failed_and_stopped_status_through_the_driver :: proc(t: ^testing.T) {
	for outcome in ([?]u8{wire.OUTCOME_FAILED, wire.OUTCOME_STOPPED}) {
		for action in ([?]u8{wire.ACTION_KEEP, wire.ACTION_UNDO}) {
			r: Composer_Rig
			composer_setup(&r)
			defer composer_teardown(&r)
			say_to(&r, "open-popover")
			say_to(&r, "type add a clock")
			say_to(&r, "submit")
			core_says(&r, wire.Turn_Status{state = wire.TURN_ACCEPTED})
			result := a_clock_was_created()
			result.outcome = outcome
			core_says(&r, result)
			say_to(&r, "redraw")
			status := "Failed" if outcome == wire.OUTCOME_FAILED else "Stopped"
			testing.expect(t, drawn_text(&r, status))
			testing.expect_value(t, say_to(&r, "press keep" if action == wire.ACTION_KEEP else "press undo").head, "ok sent")
			core_says(&r, wire.Change_Action_Result{action = action, open = true})
			say_to(&r, "redraw")
			testing.expect(t, drawn_text(&r, status))
			core_says(&r, wire.Change_Action_Result{action = action, ok = true})
			testing.expect(t, strings.contains(field_line(t, &r), `state=idle tone=none status=""`))
			testing.expect(t, !drawn_text(&r, status))
		}
	}
}

@(test)
known_live_marks_survive_an_unavailable_final_diff_until_the_decision :: proc(t: ^testing.T) {
	for outcome in ([?]u8{wire.OUTCOME_FAILED, wire.OUTCOME_STOPPED}) {
		for action in ([?]u8{wire.ACTION_KEEP, wire.ACTION_UNDO}) {
			r: Composer_Rig
			composer_setup(&r)
			defer composer_teardown(&r)
			say_to(&r, "open-popover")
			say_to(&r, "type add a clock")
			say_to(&r, "submit")
			core_says(&r, wire.Turn_Status{state = wire.TURN_ACCEPTED})
			result := a_clock_was_created()
			core_says(&r, wire.Session_Changes{changes = result.changes})
			core_says(&r, wire.Widget_Tree{extension_id = strings.clone("clock"), tree = treegen.encode({{key = 42, kind = .Text, parent = -1, text = "hello"}})})
			say_to(&r, "redraw")
			testing.expect(t, drawn_text(&r, "New - not kept yet"))
			core_says(&r, wire.Turn_Result{outcome = outcome, can_keep = true, can_undo = true, detail = strings.clone("could not read the changes: HEAD moved")})
			say_to(&r, "redraw")
			testing.expect(t, drawn_text(&r, "New - not kept yet"))
			testing.expect(t, drawn_text(&r, "The changes could not be read"))
			testing.expect(t, !drawn_text(&r, "Created clock"))
			testing.expect_value(t, say_to(&r, "press keep" if action == wire.ACTION_KEEP else "press undo").head, "ok sent")
			core_says(&r, wire.Change_Action_Result{action = action, open = true})
			say_to(&r, "redraw")
			testing.expect(t, drawn_text(&r, "New - not kept yet"))
			core_says(&r, wire.Change_Action_Result{action = action, ok = true})
			say_to(&r, "redraw")
			testing.expect(t, !drawn_text(&r, "New - not kept yet"))
			testing.expect(t, drawn_text(&r, "Kept the changes" if action == wire.ACTION_KEEP else "Undid the changes"))
		}
	}
}
