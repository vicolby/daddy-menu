// Package changebar is the Keep/Undo bar: the card under the composer that names what a turn actually changed on disk and
// offers Keep and Undo. The shell owns it, and it is pure: the platform's mouse and the test driver both drive it through
// the same procs, and it draws through the draw list.
//
// The core's session_changes supplies live widget membership; turn_result supplies the final change list. Both derive
// from the change session's diff on disk, never agent prose. Notices report the core's answer to Keep or Undo, or local
// action and Quit refusals. This package hides row layout, button states, and wording. User-facing behavior is documented
// in ARCHITECTURE.md under Data flow.
package changebar

import "core:strings"
import "../composer"
import "../layout"
import wire "../wire"

// Labels of the buttons.
KEEP_LABEL :: "Keep"
UNDO_LABEL :: "Undo"

// MAX_LISTED_CHANGES is how many changes the bar lists, one row each, before it counts the rest.
MAX_LISTED_CHANGES :: 4

// DECIDE_FIRST says what the user must do before asking again or quitting, since both wait for the decision. The changes
// are already on disk, so it does not call them unsaved.
DECIDE_FIRST :: "Keep or Undo to ask again or quit."

// Phase is where the decision about a turn's changes stands.
Phase :: enum {
	// None is nothing to decide, and the bar takes no room.
	None,
	// Pending is changes on disk that can be kept or undone.
	Pending,
	// Acting is a Keep or an Undo that went to the core, which has not answered.
	Acting,
	// Closed is a decision made, or lost, with a row saying how it went and no buttons.
	Closed,
}

// Tone is what a row is about, and so the color of its dot.
Tone :: enum {
	// None has no dot: the row lists names under the row above.
	None,
	// Changed is changes on disk, or a decision that went through.
	Changed,
	// Running is an action the core has not answered.
	Running,
	// Failed is a turn that failed or an action that was refused or could not be done.
	Failed,
}

// Row is one line of the bar. The text is the bar's own copy. A detail is secondary text drawn after it, in a quieter
// color, such as the directory name of an extension the text names by its title. A row with a tone reports a state and
// is drawn quieter, unless it names a change: a change's name is always in the primary color, so the first row after a
// decision, which carries the dot, reads like the rows under it.
Row :: struct {
	text:   string,
	detail: string,
	tone:   Tone,
	change: bool,
}

// Mark is how a widget belongs to the open change session.
Mark :: enum {
	// New is a widget the session created, which Undo removes.
	New,
	// Edited is a widget the session changed, which Undo takes back to what it was.
	Edited,
}

// Widget_Mark is a widget of the open change session and how it belongs to it. The id aliases the bar and is valid until
// it next changes.
Widget_Mark :: struct {
	id:   string,
	mark: Mark,
}

// Change is one thing the open session changed, kept so the rows that follow a decision can say what happened to it.
@(private)
Change :: struct {
	surface: u8,
	kind:    u8,
	name:    string,
	title:   string,
	// before is the title the widget showed when the turn began, which an undone change is named by.
	before:  string,
}

// Button is one of the bar's two buttons.
Button :: enum {
	Keep,
	Undo,
}

// Host is what the bar asks of the shell around it.
Host :: struct {
	data:    rawptr,
	// send gives the core a Keep or an Undo, as wire.ACTION_KEEP or wire.ACTION_UNDO, and reports whether it went. A
	// false means no wire carried it.
	send:    proc(data: rawptr, action: u8) -> bool,
	// changed says that something the bar draws changed, so the window needs a frame.
	changed: proc(data: rawptr),
}

// Bar is made with init and released with destroy. It is used from the thread that owns the window.
Bar :: struct {
	host:     Host,
	m:        layout.Measurer,
	phase:    Phase,
	rows:     [dynamic]Row,
	// changes is what the open session changed, in the core's order.
	changes:  [dynamic]Change,
	unavailable: bool,
	// can_keep and can_undo are the buttons the core said are available.
	can_keep: bool,
	can_undo: bool,
	// notice is the row after the changes that tells how the last action went, or that one is under way. It is rows' last
	// row while set.
	notice:   bool,
	// acting is the action in flight while the bar is Acting.
	acting:   u8,
	// width is the popover width last drawn.
	width:    f32,
}

init :: proc(b: ^Bar, host: Host) {
	b^ = Bar {
		host = host,
	}
}

destroy :: proc(b: ^Bar) {
	clear_rows(b)
	clear_changes(b)
	delete(b.rows)
	delete(b.changes)
	b^ = {}
}

// set_measurer gives the bar the text measurement its layout and hit testing use.
set_measurer :: proc(b: ^Bar, m: layout.Measurer) {
	b.m = m
}

phase :: proc(b: ^Bar) -> Phase {
	return b.phase
}

quit_refused :: proc(b: ^Bar) {
	set_notice(b, .Failed, "Keep or Undo the changes before quitting")
	changed(b)
}

// lines are the rows the bar shows, which alias the bar and are valid until it next changes.
lines :: proc(b: ^Bar) -> []Row {
	return b.rows[:]
}

// widget_marks are the widgets of the open change session, including live membership before the final turn result.
// A removed extension is not a widget any more, and a layout or file is not one at all. The slice is in the temporary
// allocator.
widget_marks :: proc(b: ^Bar) -> []Widget_Mark {
	marks := make([dynamic]Widget_Mark, context.temp_allocator)
	for c in b.changes {
		if c.surface != wire.SURFACE_EXTENSION || c.name == "" {
			continue
		}
		switch c.kind {
		case wire.CHANGE_CREATED:
			append(&marks, Widget_Mark{c.name, .New})
		case wire.CHANGE_UPDATED:
			append(&marks, Widget_Mark{c.name, .Edited})
		}
	}
	return marks[:]
}

// shown is whether a button is drawn: the core said its action is available, and the bar is deciding.
shown :: proc(b: ^Bar, button: Button) -> bool {
	if b.phase != .Pending && b.phase != .Acting {
		return false
	}
	return b.can_keep if button == .Keep else b.can_undo
}

// enabled is whether a button takes a press, which it does while the bar waits on the user and not while the core is
// answering the last press.
enabled :: proc(b: ^Bar, button: Button) -> bool {
	return b.phase == .Pending && shown(b, button)
}

// press is the user pressing a button: it sends the action to the core and reports whether it went. A button that is not
// shown or not enabled does nothing. A press no wire carried leaves the bar as it was and says so, since the core never
// heard it.
press :: proc(b: ^Bar, button: Button) -> bool {
	if !enabled(b, button) {
		return false
	}
	action := wire.ACTION_KEEP if button == .Keep else wire.ACTION_UNDO
	if b.host.send == nil || !b.host.send(b.host.data, action) {
		set_notice(b, .Failed, "Not sent: the core is not connected")
		changed(b)
		return false
	}
	b.phase = .Acting
	b.acting = action
	set_notice(b, .Running, "Keeping the changes…" if action == wire.ACTION_KEEP else "Undoing the changes…")
	changed(b)
	return true
}

// is_message is whether apply handles msg.
is_message :: proc(msg: wire.Message) -> bool {
	#partial switch _ in msg {
	case wire.Turn_Status, wire.Turn_Result, wire.Change_Action_Result, wire.Session_Changes:
		return true
	}
	return false
}

// apply takes a message from the core and reports whether it changed what the bar shows.
// Live session membership is separate from the final result: it can mark widgets before the bar offers a decision.
// A turn that was refused or rejected began no change session, so what the bar holds stays what it was.
apply :: proc(b: ^Bar, msg: wire.Message) -> bool {
	switch m in msg {
	case wire.Turn_Status:
		if m.state != wire.TURN_ACCEPTED || (b.phase == .None && len(b.changes) == 0) {
			return false
		}
		clear_all(b)
		changed(b)
		return true
	case wire.Session_Changes:
		clear_changes(b)
		for entry in m.changes {
			remember(b, entry)
		}
		changed(b)
		return true
	case wire.Turn_Result:
		apply_result(b, m)
		changed(b)
		return true
	case wire.Change_Action_Result:
		apply_action(b, m)
		changed(b)
		return true
	case wire.Hello, wire.Visibility, wire.Turn_Submit, wire.Turn_Stop, wire.Keep, wire.Undo, wire.Widget_Tree, wire.Widget_Removed, wire.Widget_List, wire.Widget_Stopped, wire.Input:
	}
	return false
}

// core_lost is the core restarting or going down. The turn it held cannot be kept or undone from here any more, and the
// bar says so rather than leave buttons that would do nothing.
core_lost :: proc(b: ^Bar) -> bool {
	if b.phase != .Pending && b.phase != .Acting && len(b.changes) == 0 {
		return false
	}
	close_with(b, .Failed, "The core restarted: these changes can no longer be kept or undone here")
	changed(b)
	return true
}

@(private)
apply_result :: proc(b: ^Bar, m: wire.Turn_Result) {
	unavailable := len(m.changes) == 0 && (m.can_keep || m.can_undo)
	known: [dynamic]Change
	if unavailable {
		known, b.changes = b.changes, nil
	}
	clear_all(b)
	if unavailable {
		b.changes = known
	}
	b.unavailable = unavailable
	failed := m.outcome == wire.OUTCOME_FAILED
	// A turn that changed nothing, and has nothing to decide, leaves no bar. One that failed but has changes on disk, or
	// whose diff could not be read, still has a session to decide about.
	if len(m.changes) == 0 && !m.can_keep && !m.can_undo {
		return
	}
	// The composer's status line says why a turn failed or stopped, so the header says only what is on disk.
	switch {
	case len(m.changes) == 0:
		add_row(b, .Failed if failed else .Changed, "The changes could not be read")
	case m.outcome == wire.OUTCOME_CHANGED:
		add_row(b, .Changed, "Changed on disk")
	case:
		add_row(b, .Failed if failed else .Changed, "Partial changes on disk")
	}
	for kind in ([3]u8{wire.CHANGE_CREATED, wire.CHANGE_UPDATED, wire.CHANGE_REMOVED}) {
		for entry in m.changes {
			if entry.kind == kind {
				remember(b, entry)
			}
		}
	}
	if !unavailable {
		add_change_rows(b, .Pending)
	}
	add_row(b, .None, DECIDE_FIRST)
	b.phase = .Pending
	b.can_keep = m.can_keep
	b.can_undo = m.can_undo
}

@(private)
apply_action :: proc(b: ^Bar, m: wire.Change_Action_Result) {
	name := "Keep" if m.action == wire.ACTION_KEEP else "Undo"
	if m.ok {
		decided(b, m.action)
		return
	}
	reason := one_line(m.detail)
	defer delete(reason)
	text: string
	if reason != "" {
		text = strings.concatenate({name, " failed: ", reason})
	} else {
		text = strings.concatenate({name, " failed"})
	}
	defer delete(text)
	if b.phase == .Acting || b.phase == .Pending {
		if m.open {
			// The session is still open: the refusal is shown beside the changes, with the buttons back.
			drop_notice(b)
			b.phase = .Pending
			set_notice(b, .Failed, text)
			return
		}
	}
	close_with(b, .Failed, text)
}

// close_with ends the decision with a single row that says how it went. Rows that listed changes are dropped, since
// nothing is left to decide about them.
@(private)
close_with :: proc(b: ^Bar, tone: Tone, text: string) {
	clear_all(b)
	b.phase = .Closed
	add_row(b, tone, text)
}

// decided ends the decision with one row for each change saying what the action did to it, or a plain row when the core
// never said what changed.
@(private)
decided :: proc(b: ^Bar, action: u8) {
	unavailable := b.unavailable
	changes := b.changes
	b.changes = nil
	clear_all(b)
	b.changes = changes
	b.phase = .Closed
	if unavailable || len(b.changes) == 0 {
		add_row(b, .Changed, "Kept the changes" if action == wire.ACTION_KEEP else "Undid the changes")
	} else {
		add_change_rows(b, .Kept if action == wire.ACTION_KEEP else .Undone)
	}
	// A decided bar has nothing left to mark, and its rows already say what happened.
	clear_changes(b)
}

@(private)
clear_all :: proc(b: ^Bar) {
	clear_rows(b)
	clear_changes(b)
	b.phase = .None
	b.unavailable = false
	b.can_keep, b.can_undo, b.notice, b.acting = false, false, false, 0
}

@(private)
clear_rows :: proc(b: ^Bar) {
	for row in b.rows {
		delete(row.text)
		delete(row.detail)
	}
	clear(&b.rows)
}

@(private)
clear_changes :: proc(b: ^Bar) {
	for c in b.changes {
		delete(c.name)
		delete(c.title)
		delete(c.before)
	}
	clear(&b.changes)
}

@(private)
add_row :: proc(b: ^Bar, tone: Tone, text: string, detail := "", change := false) {
	append(&b.rows, Row{text = one_line(text), detail = one_line(detail), tone = tone, change = change})
}

// remember keeps entry for the open session. A change listed twice, as the same name changed the same way, is kept once.
@(private)
remember :: proc(b: ^Bar, entry: wire.Change_Entry) {
	name := one_line(entry.name)
	if name == "" {
		delete(name)
		return
	}
	for c in b.changes {
		if c.kind == entry.kind && c.name == name {
			delete(name)
			return
		}
	}
	title := one_line(entry.title)
	// A title that is no more than the name says nothing the name does not, so the change is named by the name alone.
	if title == name {
		delete(title)
		title = ""
	}
	append(&b.changes, Change{surface = entry.surface, kind = entry.kind, name = name, title = title, before = one_line(entry.before)})
}

// Voice is what the rows say about the changes: they are on disk and undecided, or one of the two decisions was made.
@(private)
Voice :: enum {
	Pending,
	Kept,
	Undone,
}

// add_change_rows adds a row for each change the bar holds, up to MAX_LISTED_CHANGES, and one that counts the rest. An
// extension is named by its title, with its directory name as the row's detail, and by its directory name alone when
// there is no title. Undo brings back the widget as the turn began, so an undone change is named by the title it showed
// then, when the core knew one. After a decision the first row has the changed tone, since it is the one that says it
// went through.
@(private)
add_change_rows :: proc(b: ^Bar, voice: Voice) {
	for c, i in b.changes {
		if i >= MAX_LISTED_CHANGES {
			more := strings.builder_make()
			defer strings.builder_destroy(&more)
			strings.write_string(&more, "and ")
			strings.write_int(&more, len(b.changes) - MAX_LISTED_CHANGES)
			strings.write_string(&more, " more")
			add_row(b, .None, strings.to_string(more))
			break
		}
		name := c.title if c.title != "" else c.name
		if voice == .Undone && c.kind != wire.CHANGE_CREATED {
			name = c.before if c.before != "" else c.name
		}
		text := strings.concatenate({verb(c.kind, voice), name})
		defer delete(text)
		tone := Tone.Changed if voice != .Pending && i == 0 else Tone.None
		add_row(b, tone, text, c.name if name != c.name else "", change = true)
	}
}

// verb is the words that start the row for a change of kind, with the space that follows them.
@(private)
verb :: proc(kind: u8, voice: Voice) -> string {
	switch voice {
	case .Pending:
		switch kind {
		case wire.CHANGE_CREATED:
			return "Created "
		case wire.CHANGE_REMOVED:
			return "Removed "
		}
		return "Updated "
	case .Kept:
		switch kind {
		case wire.CHANGE_CREATED:
			return "Kept new "
		case wire.CHANGE_REMOVED:
			return "Kept removal of "
		}
		return "Kept changes to "
	case .Undone:
		switch kind {
		case wire.CHANGE_CREATED:
			return "Removed "
		case wire.CHANGE_REMOVED:
			return "Restored "
		}
		return "Reverted "
	}
	return ""
}

// set_notice makes text the row after the changes, replacing the one there.
@(private)
set_notice :: proc(b: ^Bar, tone: Tone, text: string) {
	drop_notice(b)
	add_row(b, tone, text)
	b.notice = true
}

@(private)
drop_notice :: proc(b: ^Bar) {
	if b.notice && len(b.rows) > 0 {
		row := pop(&b.rows)
		delete(row.text)
		delete(row.detail)
	}
	b.notice = false
}

@(private)
one_line :: proc(text: string) -> string {
	return composer.one_line(text)
}

@(private)
changed :: proc(b: ^Bar) {
	if b.host.changed != nil {
		b.host.changed(b.host.data)
	}
}
