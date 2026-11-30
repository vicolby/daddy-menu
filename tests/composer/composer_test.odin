package composer_test

import "core:strings"
import "core:testing"
import "../../shell/composer"
import "../../shell/textfield"
import wire "../../shell/wire"

// Rig is a composer whose host records what it is asked.
Rig :: struct {
	c:       composer.Composer,
	sent:    [dynamic]string,
	// connected is whether the next send reaches the core.
	connected: bool,
	changed: int,
	stops: int,
}

setup :: proc(r: ^Rig) {
	r.connected = true
	composer.init(&r.c, composer.Host {
		data = r,
		send = proc(data: rawptr, text: string) -> bool {
			r := (^Rig)(data)
			if r.connected {
				append(&r.sent, strings.clone(text))
			}
			return r.connected
		},
		stop = proc(data: rawptr) -> bool {
			r := (^Rig)(data)
			if r.connected {
				r.stops += 1
			}
			return r.connected
		},
		changed = proc(data: rawptr) {
			(^Rig)(data).changed += 1
		},
	})
}

teardown :: proc(r: ^Rig) {
	for text in r.sent {
		delete(text)
	}
	delete(r.sent)
	composer.destroy(&r.c)
}

type :: proc(r: ^Rig, text: string) {
	composer.insert_text(&r.c, text)
}

status_is :: proc(t: ^testing.T, r: ^Rig, text: string, tone: composer.Tone, loc := #caller_location) {
	got := composer.status(&r.c)
	testing.expect_value(t, got.text, text, loc)
	testing.expect_value(t, got.tone, tone, loc)
}

// accepted drives the core's first answer to a submit.
accepted :: proc(r: ^Rig) {
	composer.apply(&r.c, wire.Turn_Status{state = wire.TURN_ACCEPTED})
}

changed_result :: proc(names: ..string) -> wire.Turn_Result {
	entries := make([]wire.Change_Entry, len(names), context.temp_allocator)
	for name, i in names {
		entries[i] = {surface = wire.SURFACE_EXTENSION, name = name, kind = wire.CHANGE_CREATED}
	}
	return wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, changes = entries, can_keep = true, can_undo = true}
}

@(test)
a_new_composer_is_idle_and_empty :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	testing.expect_value(t, composer.state(&r.c), composer.State.Idle)
	status_is(t, &r, "", .None)
	testing.expect(t, !composer.can_submit(&r.c))
}

@(test)
text_typed_into_the_composer_is_what_a_submit_sends :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add a clock")
	testing.expect(t, composer.can_submit(&r.c))
	testing.expect(t, composer.submit(&r.c))
	testing.expect_value(t, len(r.sent), 1)
	testing.expect_value(t, r.sent[0], "add a clock")
}

@(test)
an_empty_or_blank_composer_submits_nothing :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	testing.expect(t, !composer.submit(&r.c))
	type(&r, "  \t ")
	testing.expect(t, !composer.can_submit(&r.c))
	testing.expect(t, !composer.submit(&r.c))
	testing.expect_value(t, len(r.sent), 0)
	testing.expect_value(t, composer.state(&r.c), composer.State.Idle)
}

@(test)
a_submit_preserves_the_text_it_sends :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "  add a clock \n")
	testing.expect(t, composer.submit(&r.c))
	testing.expect_value(t, r.sent[0], "  add a clock \n")
}

@(test)
text_still_being_composed_is_not_submitted :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add ")
	composer.set_marked_text(&r.c, "とけい", {len("とけい"), len("とけい")})
	testing.expect(t, !composer.can_submit(&r.c))
	testing.expect(t, !composer.submit(&r.c))
	testing.expect_value(t, len(r.sent), 0)
	composer.insert_text(&r.c, "時計")
	testing.expect(t, composer.submit(&r.c))
	testing.expect_value(t, r.sent[0], "add 時計")
}

@(test)
a_submit_shows_sending_until_the_core_answers :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add a clock")
	testing.expect(t, composer.submit(&r.c))
	testing.expect_value(t, composer.state(&r.c), composer.State.Sending)
	status_is(t, &r, "Sending…", .Running)
	testing.expect(t, !composer.can_submit(&r.c))
}

@(test)
the_running_state_and_status_text_show_while_a_turn_runs :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add a clock")
	_ = composer.submit(&r.c)
	accepted(&r)
	testing.expect_value(t, composer.state(&r.c), composer.State.Running)
	status_is(t, &r, "Working…", .Running)
	composer.apply(&r.c, wire.Turn_Status{state = wire.TURN_WORKING, detail = "Editing clock/view/main.go"})
	status_is(t, &r, "Editing clock/view/main.go", .Running)
	composer.apply(&r.c, wire.Turn_Status{state = wire.TURN_WORKING, detail = "Building"})
	status_is(t, &r, "Building", .Running)
	testing.expect_value(t, composer.state(&r.c), composer.State.Running)
}

@(test)
a_working_update_with_no_detail_keeps_what_the_status_said :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "x")
	_ = composer.submit(&r.c)
	accepted(&r)
	composer.apply(&r.c, wire.Turn_Status{state = wire.TURN_WORKING, detail = "Building"})
	composer.apply(&r.c, wire.Turn_Status{state = wire.TURN_WORKING})
	status_is(t, &r, "Building", .Running)
}

@(test)
a_second_submit_is_disabled_while_a_turn_runs :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "first")
	testing.expect(t, composer.submit(&r.c))
	testing.expect(t, !composer.submit(&r.c))
	accepted(&r)
	testing.expect(t, !composer.can_submit(&r.c))
	testing.expect(t, !composer.submit(&r.c))
	composer.apply(&r.c, wire.Turn_Status{state = wire.TURN_WORKING, detail = "Building"})
	testing.expect(t, !composer.submit(&r.c))
	testing.expect_value(t, len(r.sent), 1)
}

@(test)
the_text_cannot_be_edited_while_a_turn_runs :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "first")
	_ = composer.submit(&r.c)
	accepted(&r)
	type(&r, " more")
	composer.set_marked_text(&r.c, "x", {1, 1})
	composer.run_command(&r.c, .Delete_Backward)
	composer.run_command(&r.c, .Select_All)
	composer.run_command(&r.c, .Delete_Backward)
	testing.expect_value(t, textfield.display(&r.c.field), "first")
	testing.expect(t, !textfield.has_marked(&r.c.field))
}

@(test)
a_changed_outcome_names_what_changed_and_clears_the_composer :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add a clock")
	_ = composer.submit(&r.c)
	accepted(&r)
	composer.apply(&r.c, changed_result("clock"))
	testing.expect_value(t, composer.state(&r.c), composer.State.Idle)
	status_is(t, &r, "Changed clock", .Changed)
	testing.expect_value(t, textfield.display(&r.c.field), "")
}

@(test)
a_changed_outcome_lists_a_few_names_and_counts_the_rest :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "x")
	_ = composer.submit(&r.c)
	composer.apply(&r.c, changed_result("clock", "weather", "notes"))
	status_is(t, &r, "Changed clock, weather, notes", .Changed)

	type(&r, "y")
	_ = composer.submit(&r.c)
	composer.apply(&r.c, changed_result("a", "b", "c", "d", "e"))
	status_is(t, &r, "Changed a, b, c and 2 more", .Changed)
}

@(test)
a_name_changed_twice_is_listed_once :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "x")
	_ = composer.submit(&r.c)
	composer.apply(&r.c, changed_result("clock", "clock", "notes"))
	status_is(t, &r, "Changed clock, notes", .Changed)
}

@(test)
a_changed_outcome_with_no_listed_changes_still_says_changed :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "x")
	_ = composer.submit(&r.c)
	composer.apply(&r.c, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED})
	status_is(t, &r, "Changed the workspace", .Changed)
}

@(test)
a_turn_that_changed_nothing_says_so_and_keeps_the_text :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "do nothing")
	_ = composer.submit(&r.c)
	accepted(&r)
	composer.apply(&r.c, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING})
	testing.expect_value(t, composer.state(&r.c), composer.State.Idle)
	status_is(t, &r, "Changed nothing", .Nothing)
	testing.expect_value(t, textfield.display(&r.c.field), "do nothing")
	testing.expect(t, composer.can_submit(&r.c))
}

@(test)
a_failed_turn_shows_the_sanitized_reason_and_keeps_the_text_for_a_retry :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add a clock")
	_ = composer.submit(&r.c)
	accepted(&r)
	composer.apply(&r.c, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = "the agent failed: Claude Code is not signed in"})
	testing.expect_value(t, composer.state(&r.c), composer.State.Idle)
	status_is(t, &r, "Failed: the agent failed: Claude Code is not signed in", .Failed)
	testing.expect_value(t, textfield.display(&r.c.field), "add a clock")
	testing.expect(t, composer.can_submit(&r.c))
}

@(test)
a_failed_turn_with_no_reason_still_says_it_failed :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "x")
	_ = composer.submit(&r.c)
	composer.apply(&r.c, wire.Turn_Result{outcome = wire.OUTCOME_FAILED})
	status_is(t, &r, "Failed", .Failed)
}

@(test)
a_failed_turn_reports_the_partial_changes_it_left :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "x")
	_ = composer.submit(&r.c)
	result := changed_result("clock")
	result.outcome = wire.OUTCOME_FAILED
	result.detail = "the agent failed"
	composer.apply(&r.c, result)
	status_is(t, &r, "Failed: the agent failed - partial changes: clock", .Failed)
}

@(test)
failure_text_is_one_clean_line :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "x")
	_ = composer.submit(&r.c)
	composer.apply(&r.c, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = "line one\nline two\x1b[31m red\t\x00end"})
	status_is(t, &r, "Failed: line one line two[31m red end", .Failed)
}

@(test)
status_text_is_bounded :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "x")
	_ = composer.submit(&r.c)
	accepted(&r)
	long, _ := strings.repeat("é", 5000, context.temp_allocator)
	composer.apply(&r.c, wire.Turn_Status{state = wire.TURN_WORKING, detail = long})
	got := composer.status(&r.c).text
	testing.expect(t, len(got) <= composer.MAX_STATUS_BYTES)
	testing.expect(t, len(got) > 0)
	for i := 0; i < len(got); i += 2 {
		testing.expect_value(t, got[i:i + 2], "é")
	}
}

@(test)
a_submit_the_core_rejects_says_it_did_not_start_and_keeps_the_text :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add a clock")
	_ = composer.submit(&r.c)
	composer.apply(&r.c, wire.Turn_Status{state = wire.TURN_REJECTED, detail = "keep or undo the last turn's changes first"})
	testing.expect_value(t, composer.state(&r.c), composer.State.Idle)
	status_is(t, &r, "Not started: keep or undo the last turn's changes first", .Not_Started)
	testing.expect_value(t, textfield.display(&r.c.field), "add a clock")
}

@(test)
a_submit_the_change_session_refuses_says_it_did_not_start :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add a clock")
	_ = composer.submit(&r.c)
	composer.apply(&r.c, wire.Turn_Status{state = wire.TURN_REFUSED, detail = "the workspace has uncommitted changes"})
	status_is(t, &r, "Not started: the workspace has uncommitted changes", .Not_Started)
	testing.expect_value(t, composer.state(&r.c), composer.State.Idle)
}

@(test)
a_submit_that_never_reached_the_core_says_so_and_stays_idle :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	r.connected = false
	type(&r, "add a clock")
	testing.expect(t, !composer.submit(&r.c))
	testing.expect_value(t, composer.state(&r.c), composer.State.Idle)
	status_is(t, &r, "Not started: the core is not connected", .Not_Started)
	testing.expect_value(t, textfield.display(&r.c.field), "add a clock")
	r.connected = true
	testing.expect(t, composer.submit(&r.c))
}

@(test)
a_new_submit_clears_the_last_outcome :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "a")
	_ = composer.submit(&r.c)
	composer.apply(&r.c, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING})
	status_is(t, &r, "Changed nothing", .Nothing)
	testing.expect(t, composer.submit(&r.c))
	status_is(t, &r, "Sending…", .Running)
}

@(test)
typing_after_an_outcome_leaves_the_outcome_showing :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "a")
	_ = composer.submit(&r.c)
	composer.apply(&r.c, changed_result("clock"))
	type(&r, "b")
	status_is(t, &r, "Changed clock", .Changed)
}

@(test)
a_core_that_goes_away_mid_turn_fails_the_turn_truthfully :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add a clock")
	_ = composer.submit(&r.c)
	accepted(&r)
	composer.core_lost(&r.c)
	testing.expect_value(t, composer.state(&r.c), composer.State.Idle)
	status_is(t, &r, "Failed: the core stopped before the turn finished", .Failed)
	testing.expect_value(t, textfield.display(&r.c.field), "add a clock")
	testing.expect(t, composer.can_submit(&r.c))
}

@(test)
a_core_that_goes_away_while_idle_changes_nothing :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	composer.apply(&r.c, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING})
	composer.core_lost(&r.c)
	status_is(t, &r, "", .None)
	before := r.changed
	composer.core_lost(&r.c)
	testing.expect_value(t, r.changed, before)
}

@(test)
turn_messages_that_belong_to_no_turn_are_ignored :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	testing.expect(t, !composer.apply(&r.c, wire.Turn_Status{state = wire.TURN_WORKING, detail = "stray"}))
	testing.expect(t, !composer.apply(&r.c, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = "stray"}))
	testing.expect(t, !composer.apply(&r.c, wire.Visibility{visible = true}))
	status_is(t, &r, "", .None)
}

@(test)
every_change_a_person_can_see_asks_for_a_frame :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	changes := r.changed
	expect_more :: proc(t: ^testing.T, r: ^Rig, changes: ^int, what: string, loc := #caller_location) {
		testing.expectf(t, r.changed > changes^, "%s did not ask for a frame", what, loc = loc)
		changes^ = r.changed
	}
	type(&r, "abc")
	expect_more(t, &r, &changes, "typing")
	composer.run_command(&r.c, .Move_Left)
	expect_more(t, &r, &changes, "moving the caret")
	composer.set_focused(&r.c, true)
	expect_more(t, &r, &changes, "focus")
	_ = composer.submit(&r.c)
	expect_more(t, &r, &changes, "submit")
	accepted(&r)
	expect_more(t, &r, &changes, "the turn starting")
	composer.apply(&r.c, wire.Turn_Status{state = wire.TURN_WORKING, detail = "Building"})
	expect_more(t, &r, &changes, "a status update")
	composer.apply(&r.c, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING})
	expect_more(t, &r, &changes, "the outcome")
}

@(test)
focus_that_did_not_change_asks_for_nothing :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	composer.set_focused(&r.c, true)
	before := r.changed
	composer.set_focused(&r.c, true)
	testing.expect_value(t, r.changed, before)
}

// Commands, the keys of the text input protocol.

@(test)
enter_submits_through_the_submit_command :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add a clock")
	composer.run_command(&r.c, .Submit)
	testing.expect_value(t, len(r.sent), 1)
	composer.run_command(&r.c, .Submit)
	testing.expect_value(t, len(r.sent), 1)
}

@(test)
editing_commands_edit_the_text :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "one two")
	composer.run_command(&r.c, .Delete_Word_Backward)
	testing.expect_value(t, textfield.display(&r.c.field), "one ")
	composer.run_command(&r.c, .Move_Left)
	composer.run_command(&r.c, .Delete_Forward)
	testing.expect_value(t, textfield.display(&r.c.field), "one")
	composer.run_command(&r.c, .Delete_To_Start)
	testing.expect_value(t, textfield.display(&r.c.field), "")
}

@(test)
selection_commands_select :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "one two")
	composer.run_command(&r.c, .Move_Home)
	composer.run_command(&r.c, .Select_Word_Right)
	testing.expect_value(t, textfield.selected_text(&r.c.field), "one")
	composer.run_command(&r.c, .Select_End)
	testing.expect_value(t, textfield.selected_text(&r.c.field), "one two")
	composer.run_command(&r.c, .Move_Left)
	composer.run_command(&r.c, .Select_Left)
	testing.expect_value(t, textfield.selected_text(&r.c.field), "")
	composer.run_command(&r.c, .Select_All)
	testing.expect_value(t, textfield.selected_text(&r.c.field), "one two")
}

@(test)
a_selection_can_be_cut_and_pasted_over :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "hello world")
	composer.run_command(&r.c, .Select_All)
	testing.expect_value(t, composer.selected_text(&r.c), "hello world")
	composer.run_command(&r.c, .Delete_Backward)
	composer.insert_text(&r.c, "pasted\ntext")
	testing.expect_value(t, textfield.display(&r.c.field), "pasted\ntext")
}

@(test)
an_undone_turns_changed_status_is_cleared_because_it_no_longer_holds :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add a clock")
	testing.expect(t, composer.submit(&r.c))
	accepted(&r)
	composer.apply(&r.c, changed_result("clock"))
	status_is(t, &r, "Changed clock", .Changed)
	// A refused Undo leaves the changes on disk, so the status still holds.
	testing.expect(t, !composer.apply(&r.c, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = false, open = true}))
	status_is(t, &r, "Changed clock", .Changed)
	// Keep does not change what the turn did.
	testing.expect(t, !composer.apply(&r.c, wire.Change_Action_Result{action = wire.ACTION_KEEP, ok = true}))
	status_is(t, &r, "Changed clock", .Changed)
	// Undo puts the workspace back, so the line that said it changed something goes, and the bar says what happened.
	testing.expect(t, composer.apply(&r.c, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = true}))
	status_is(t, &r, "", .None)
}

@(test)
an_undo_answer_while_a_turn_runs_leaves_the_running_status :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add a clock")
	testing.expect(t, composer.submit(&r.c))
	accepted(&r)
	testing.expect(t, !composer.apply(&r.c, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = true}))
	status_is(t, &r, "Working…", .Running)
}

@(test)
an_undone_failed_turn_still_says_it_failed_without_the_changes_it_took_back :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "add a clock")
	testing.expect(t, composer.submit(&r.c))
	accepted(&r)
	failed := changed_result("clock")
	failed.outcome = wire.OUTCOME_FAILED
	failed.detail = "the agent failed: boom"
	composer.apply(&r.c, failed)
	status_is(t, &r, "Failed: the agent failed: boom - partial changes: clock", .Failed)
	testing.expect(t, composer.apply(&r.c, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = true}))
	status_is(t, &r, "Failed: the agent failed: boom", .Failed)
}

@(test)
a_stop_waits_for_the_core_and_ignores_late_running_updates :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	testing.expect(t, !composer.stop(&r.c))
	type(&r, "build a clock")
	_ = composer.submit(&r.c)
	testing.expect(t, composer.stop(&r.c))
	testing.expect(t, !composer.stop(&r.c))
	testing.expect_value(t, r.stops, 1)
	testing.expect(t, !composer.editable(&r.c))
	accepted(&r)
	composer.apply(&r.c, wire.Turn_Status{state = wire.TURN_WORKING, detail = "late activity"})
	status_is(t, &r, "Stopping…", .Running)
	testing.expect_value(t, composer.state(&r.c), composer.State.Stopping)
	composer.apply(&r.c, wire.Turn_Result{outcome = wire.OUTCOME_STOPPED})
	status_is(t, &r, "Stopped", .Stopped)
	testing.expect(t, composer.editable(&r.c))
	testing.expect_value(t, textfield.display(&r.c.field), "build a clock")
}

@(test)
a_stop_that_cannot_reach_the_core_stays_retryable :: proc(t: ^testing.T) {
	r: Rig
	setup(&r)
	defer teardown(&r)
	type(&r, "build a clock")
	_ = composer.submit(&r.c)
	r.connected = false
	testing.expect(t, !composer.stop(&r.c))
	testing.expect_value(t, composer.state(&r.c), composer.State.Sending)
	r.connected = true
	testing.expect(t, composer.stop(&r.c))
	testing.expect_value(t, r.stops, 1)
	composer.core_lost(&r.c)
	testing.expect(t, composer.editable(&r.c))
	status_is(t, &r, "Failed: the core stopped before the turn finished", .Failed)
}
