package testdriver_test

import "core:strings"
import "core:testing"
import "../../shell/popover"
import wire "../../shell/wire"

@(test)
quit_waits_for_the_turn_and_for_an_unresolved_change :: proc(t: ^testing.T) {
	for action in ([2]u8{wire.ACTION_KEEP, wire.ACTION_UNDO}) {
		r: Composer_Rig
		composer_setup(&r)
		defer composer_teardown(&r)
		say_to(&r, "open-popover")
		say_to(&r, "type change a file")
		say_to(&r, "submit")
		for state in ([2]u8{wire.TURN_ACCEPTED, wire.TURN_WORKING}) {
			say_to(&r, "close-popover")
			testing.expect_value(t, say_to(&r, "quit").head, "ok refused")
			testing.expect(t, !r.d.quit_requested)
			testing.expect(t, popover.is_visible(&r.a.popover))
			testing.expect(t, drawn_text(&r, "Wait for the turn before quitting"))
			core_says(&r, wire.Turn_Status{state = state})
		}
		core_says(&r, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, can_keep = true, can_undo = true})
		say_to(&r, "close-popover")
		testing.expect_value(t, say_to(&r, "quit").head, "ok refused")
		testing.expect(t, !r.d.quit_requested)
		testing.expect(t, popover.is_visible(&r.a.popover))
		testing.expect(t, drawn_text(&r, "Keep or Undo the changes before quitting"))
		command := "press keep" if action == wire.ACTION_KEEP else "press undo"
		testing.expect_value(t, say_to(&r, command).head, "ok sent")
		testing.expect_value(t, say_to(&r, "quit").head, "ok refused")
		core_says(&r, wire.Change_Action_Result{action = action, open = true, detail = strings.clone("try again")})
		testing.expect_value(t, say_to(&r, "quit").head, "ok refused")
		testing.expect_value(t, say_to(&r, command).head, "ok sent")
		core_says(&r, wire.Change_Action_Result{action = action, ok = true})
		testing.expect_value(t, say_to(&r, "quit").head, "ok")
		testing.expect(t, r.d.quit_requested)
	}
}

@(test)
quit_is_allowed_without_changes_and_after_a_refused_or_empty_turn :: proc(t: ^testing.T) {
	r: Composer_Rig
	composer_setup(&r)
	defer composer_teardown(&r)
	testing.expect_value(t, say_to(&r, "quit").head, "ok")
	say_to(&r, "open-popover")
	say_to(&r, "type change nothing")
	say_to(&r, "submit")
	core_says(&r, wire.Turn_Status{state = wire.TURN_REFUSED})
	testing.expect_value(t, say_to(&r, "quit").head, "ok")
	say_to(&r, "submit")
	core_says(&r, wire.Turn_Status{state = wire.TURN_ACCEPTED})
	core_says(&r, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING})
	testing.expect_value(t, say_to(&r, "quit").head, "ok")
}
