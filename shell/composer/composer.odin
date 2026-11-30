// Package composer is the popover's composer: the field where the user writes a request, and the status line that tells
// the truth about the turn it starts. The shell owns it, so the extensions never see a keystroke, and it is pure: the
// platform's text input and the test driver both drive it through the same procs, and it draws through the draw list.
//
// Its interface is the committed text, focus, submit, and stop. It hides the caret and selection (package textfield), the
// marked text of an input method, the key commands, and the turn's state from the core's answers.
//
// While a turn is in flight, including cancellation, the field cannot be edited and a submit does nothing, so the
// one turn the core allows at a time is also the one the composer allows. Turn progress and outcomes come from the
// core's reports; local submit and Quit notices describe shell state. The status line never says a turn changed
// something the core did not report.
package composer

import "core:strings"
import "core:unicode/utf8"
import "../layout"
import "../textfield"
import wire "../wire"

// PLACEHOLDER is what the empty field says.
PLACEHOLDER :: "Ask for a widget or a change"

// SENDING is the status from a submit until the core accepts or refuses it, and WORKING from acceptance until the agent
// reports an activity.
SENDING :: "Sending…"
WORKING :: "Working…"

// MAX_STATUS_BYTES bounds the status text, which is the core's or the agent's words, so it cannot grow the shell.
MAX_STATUS_BYTES :: 512

// MAX_LISTED_CHANGES is how many changed names the outcome lists before it counts the rest.
MAX_LISTED_CHANGES :: 3

// State is where the turn the composer started stands.
State :: enum {
	// Idle is no turn in flight. The field can be edited and a submit goes to the core.
	Idle,
	// Sending is a submit that has gone to the core, which has not said yet whether it began a turn.
	Sending,
	// Running is a turn the core accepted, which has not ended.
	Running,
	// Stopping stays locked until the core reports the agent has exited.
	Stopping,
}

// Tone is what the status line is about, and so the color of its dot.
Tone :: enum {
	// None is no status, an idle composer that has not run a turn.
	None,
	// Running is a turn in flight.
	Running,
	// Changed is a turn that changed the workspace on disk.
	Changed,
	// Nothing is a turn that ended and left the workspace as it found it.
	Nothing,
	// Not_Started is a submit that never became a turn.
	Not_Started,
	// Failed is a turn that did not finish.
	Failed,
	// Stopped is a turn the user canceled.
	Stopped,
}

// Status is the line under the field. The text aliases the composer and is valid until it next changes.
Status :: struct {
	text: string,
	tone: Tone,
}

// Host is what the composer asks of the shell around it.
Host :: struct {
	data:    rawptr,
	// send gives the core the text of a submit and reports whether it went. A false means no wire carried it.
	send:    proc(data: rawptr, text: string) -> bool,
	// stop asks the core to cancel the running turn.
	stop:    proc(data: rawptr) -> bool,
	// changed says that something the composer draws changed, so the window needs a frame.
	changed: proc(data: rawptr),
}

// Command is a key's meaning to a text field, which the platform maps its own key bindings to.
Command :: enum {
	Submit,
	Newline,
	Delete_Backward,
	Delete_Forward,
	Delete_Word_Backward,
	Delete_To_Start,
	Delete_Line_Start,
	Delete_Line_End,
	Delete_Paragraph_Start,
	Delete_Paragraph_End,
	Move_Line_Start,
	Move_Line_End,
	Move_Paragraph_Start,
	Move_Paragraph_End,
	Select_Line_Start,
	Select_Line_End,
	Select_Paragraph_Start,
	Select_Paragraph_End,
	Move_Left,
	Move_Right,
	Move_Up,
	Move_Down,
	Move_Word_Left,
	Move_Word_Right,
	Move_Home,
	Move_End,
	Select_Left,
	Select_Right,
	Select_Up,
	Select_Down,
	Select_Word_Left,
	Select_Word_Right,
	Select_Home,
	Select_End,
	Select_All,
}

// Composer is made with init and released with destroy. It is used from the thread that owns the window.
Composer :: struct {
	host:        Host,
	field:       textfield.Field,
	m:           layout.Measurer,
	state:       State,
	status_text: string,
	tone:        Tone,
	// failure is the reason the last failed turn gave, kept so the status can still say the turn failed after an Undo
	// took its partial changes back.
	failure:     string,
	focused:     bool,
	// scroll is the vertical offset; manual_scroll lets wheel scrolling read text without moving the caret.
	scroll:      f32,
	manual_scroll: bool,
	// preferred_x retains the desired column across short visual lines.
	preferred_x: Maybe(f32),
	width:       f32,
	upstream:    bool,
}

init :: proc(c: ^Composer, host: Host) {
	c^ = Composer {
		host = host,
	}
	textfield.init(&c.field)
}

destroy :: proc(c: ^Composer) {
	textfield.destroy(&c.field)
	delete(c.status_text)
	delete(c.failure)
	c^ = {}
}

state :: proc(c: ^Composer) -> State {
	return c.state
}

// status is the line the composer shows under the field.
status :: proc(c: ^Composer) -> Status {
	return Status{c.status_text, c.tone}
}

quit_refused :: proc(c: ^Composer) {
	set_status(c, .Running, "Wait for the turn to finish before quitting")
	changed(c)
}

// editable is whether the text can change, which it cannot while a turn is in flight.
editable :: proc(c: ^Composer) -> bool {
	return c.state == .Idle
}

// can_submit is whether a submit would go to the core: no turn in flight, no composition in progress, and text to send.
can_submit :: proc(c: ^Composer) -> bool {
	return c.state == .Idle && !textfield.has_marked(&c.field) && len(strings.trim_space(textfield.display(&c.field))) > 0
}

// selected_text is the selection, for a copy. It aliases the composer.
selected_text :: proc(c: ^Composer) -> string {
	return textfield.selected_text(&c.field)
}

// set_focused is the window giving the field focus or taking it away. The caret and the focus ring show only while focused.
set_focused :: proc(c: ^Composer, focused: bool) {
	if c.focused == focused {
		return
	}
	c.focused = focused
	changed(c)
}

// submit sends the committed text to the core as a new turn, and reports whether it went.
// It does nothing while a turn is in flight, while text is being composed, or with nothing to send. Text that cannot
// reach the core leaves the composer idle and says so, and the text stays for another try.
submit :: proc(c: ^Composer) -> bool {
	if !can_submit(c) {
		return false
	}
	text := textfield.committed(&c.field)
	defer delete(text)
	if c.host.send == nil || !c.host.send(c.host.data, text) {
		set_status(c, .Not_Started, "Not started: the core is not connected")
		changed(c)
		return false
	}
	c.state = .Sending
	set_status(c, .Running, SENDING)
	changed(c)
	return true
}

// stop sends at most one cancellation request and keeps the composer locked until the result.
stop :: proc(c: ^Composer) -> bool {
	if c.state != .Sending && c.state != .Running {
		return false
	}
	if c.host.stop == nil || !c.host.stop(c.host.data) {
		return false
	}
	c.state = .Stopping
	set_status(c, .Running, "Stopping…")
	changed(c)
	return true
}

// insert_text commits text, as typing and pasting and an input method's final text do. replace, if given, is the byte
// range it replaces, and otherwise it replaces the composition or the selection.
insert_text :: proc(c: ^Composer, text: string, replace: Maybe(textfield.Range) = nil) {
	if !editable(c) {
		return
	}
	c.manual_scroll = false
	c.preferred_x = nil
	caret := textfield.caret(&c.field)
	textfield.insert(&c.field, text, replace)
	c.upstream = c.upstream && textfield.caret(&c.field) == caret
	changed(c)
}

// paste_text commits text from the pasteboard. A pasteboard with no text, empty or holding only an image, pastes
// nothing: inserting an empty string would still delete the selection or end the composition. While a composition is
// in progress a paste is refused, as a cut is, so the marked range stays the one the input session holds.
paste_text :: proc(c: ^Composer, text: string) {
	if text == "" || textfield.has_marked(&c.field) {
		return
	}
	insert_text(c, text)
}

// set_marked_text is an input method's composition in progress. selected is the selection inside text, in bytes.
set_marked_text :: proc(c: ^Composer, text: string, selected: textfield.Range, replace: Maybe(textfield.Range) = nil) {
	if !editable(c) {
		return
	}
	c.manual_scroll = false
	c.preferred_x = nil
	caret := textfield.caret(&c.field)
	textfield.set_marked(&c.field, text, selected, replace)
	c.upstream = c.upstream && textfield.caret(&c.field) == caret
	changed(c)
}

// unmark_text commits the composition as it stands.
unmark_text :: proc(c: ^Composer) {
	if !textfield.has_marked(&c.field) {
		return
	}
	textfield.unmark(&c.field)
	changed(c)
}

// cancel_marked_text drops the composition.
cancel_marked_text :: proc(c: ^Composer) {
	if !textfield.has_marked(&c.field) {
		return
	}
	caret := textfield.caret(&c.field)
	textfield.cancel_marked(&c.field)
	c.upstream = c.upstream && textfield.caret(&c.field) == caret
	changed(c)
}

// run_command is a key command. Submit sends; the deletions edit and so wait while a turn is in flight; the moves and
// selections work at any time, so a request in flight can still be selected and copied.
run_command :: proc(c: ^Composer, command: Command) {
	c.manual_scroll = false
	if command != .Move_Up && command != .Move_Down && command != .Select_Up && command != .Select_Down {
		c.preferred_x = nil
	}
	f := &c.field
	switch command {
	case .Newline:
		insert_text(c, "\n")
		return
	case .Submit:
		_ = submit(c)
		return
	case .Delete_Backward, .Delete_Forward, .Delete_Word_Backward, .Delete_To_Start:
		if !editable(c) {
			return
		}
		caret := textfield.caret(f)
		#partial switch command {
		case .Delete_Backward:
			textfield.delete_backward(f)
		case .Delete_Forward:
			textfield.delete_forward(f)
		case .Delete_Word_Backward:
			textfield.delete_word_backward(f)
		case .Delete_To_Start:
			textfield.delete_to_start(f)
		}
		c.upstream = c.upstream && textfield.caret(f) == caret
	case .Move_Up, .Move_Down, .Select_Up, .Select_Down:
		move_vertical(c, -1 if command == .Move_Up || command == .Select_Up else 1, command == .Select_Up || command == .Select_Down)
	case .Move_Line_Start, .Select_Line_Start, .Delete_Line_Start:
		move_boundary(c, .Line_Start, command == .Select_Line_Start, command == .Delete_Line_Start)
	case .Move_Line_End, .Select_Line_End, .Delete_Line_End:
		move_boundary(c, .Line_End, command == .Select_Line_End, command == .Delete_Line_End)
	case .Move_Paragraph_Start, .Select_Paragraph_Start, .Delete_Paragraph_Start:
		move_boundary(c, .Paragraph_Start, command == .Select_Paragraph_Start, command == .Delete_Paragraph_Start)
	case .Move_Paragraph_End, .Select_Paragraph_End, .Delete_Paragraph_End:
		move_boundary(c, .Paragraph_End, command == .Select_Paragraph_End, command == .Delete_Paragraph_End)
	case .Move_Left:
		c.upstream = false
		textfield.move(f, .Left)
	case .Move_Right:
		c.upstream = false
		textfield.move(f, .Right)
	case .Move_Word_Left:
		c.upstream = false
		textfield.move(f, .Word_Left)
	case .Move_Word_Right:
		c.upstream = false
		textfield.move(f, .Word_Right)
	case .Move_Home:
		c.upstream = false
		textfield.move(f, .Home)
	case .Move_End:
		c.upstream = false
		textfield.move(f, .End)
	case .Select_Left:
		c.upstream = false
		textfield.move(f, .Left, extend = true)
	case .Select_Right:
		c.upstream = false
		textfield.move(f, .Right, extend = true)
	case .Select_Word_Left:
		c.upstream = false
		textfield.move(f, .Word_Left, extend = true)
	case .Select_Word_Right:
		c.upstream = false
		textfield.move(f, .Word_Right, extend = true)
	case .Select_Home:
		c.upstream = false
		textfield.move(f, .Home, extend = true)
	case .Select_End:
		c.upstream = false
		textfield.move(f, .End, extend = true)
	case .Select_All:
		c.upstream = false
		textfield.select_all(f)
	}
	changed(c)
}

// apply takes a turn message from the core and reports whether it changed what the composer shows.
// A message about a turn the composer did not start, such as an answer after the composer gave the turn up, is ignored,
// because the composer has nothing true to say about it. Any other message is not the composer's.
apply :: proc(c: ^Composer, msg: wire.Message) -> bool {
	switch m in msg {
	case wire.Turn_Status:
		return apply_status(c, m)
	case wire.Turn_Result:
		return apply_result(c, m)
	case wire.Change_Action_Result:
		return apply_action(c, m)
	case wire.Hello, wire.Visibility, wire.Turn_Submit, wire.Turn_Stop, wire.Keep, wire.Undo, wire.Widget_Tree, wire.Widget_Removed, wire.Widget_List, wire.Widget_Stopped, wire.Input:
	}
	return false
}

// is_turn_message is whether apply handles msg.
is_turn_message :: proc(msg: wire.Message) -> bool {
	#partial switch _ in msg {
	case wire.Turn_Status, wire.Turn_Result, wire.Change_Action_Result:
		return true
	}
	return false
}

// core_lost is the core restarting or going down, which ends the turn it was running without a result. The composer
// cannot say what that turn did, so it says only that the core stopped before it finished.
core_lost :: proc(c: ^Composer) {
	if c.state == .Idle {
		return
	}
	c.state = .Idle
	set_status(c, .Failed, "Failed: the core stopped before the turn finished")
	changed(c)
}

@(private)
apply_status :: proc(c: ^Composer, m: wire.Turn_Status) -> bool {
	if c.state == .Idle {
		return false
	}
	switch m.state {
	case wire.TURN_ACCEPTED:
		if c.state == .Stopping {
			return false
		}
		c.state = .Running
		set_status(c, .Running, WORKING)
	case wire.TURN_WORKING:
		if c.state == .Stopping {
			return false
		}
		c.state = .Running
		if m.detail != "" {
			set_status(c, .Running, m.detail)
		}
	case wire.TURN_REJECTED, wire.TURN_REFUSED:
		if c.state != .Sending && c.state != .Stopping {
			return false
		}
		c.state = .Idle
		set_status(c, .Not_Started, "Not started: ", m.detail)
	case:
		return false
	}
	changed(c)
	return true
}

// apply_action takes the answer to an Undo. The line that says what the last turn did stops being true once Undo has put
// the workspace back, so it goes, and the Keep/Undo bar says what happened instead. Nothing else about an answer to Keep
// or Undo is the composer's: a Keep does not change what the turn did, a refused action leaves it on disk, and a turn
// that is running has no outcome to take back.
@(private)
apply_action :: proc(c: ^Composer, m: wire.Change_Action_Result) -> bool {
	if c.state != .Idle || m.action != wire.ACTION_UNDO || !m.ok || c.tone == .None {
		return false
	}
	if c.tone == .Stopped {
		set_status(c, .Stopped, "Stopped")
	} else if c.tone == .Failed {
		reason := strings.concatenate({": ", c.failure}) if c.failure != "" else ""
		defer delete(reason)
		set_status(c, .Failed, "Failed", reason)
	} else {
		set_status(c, .None)
	}
	changed(c)
	return true
}

@(private)
apply_result :: proc(c: ^Composer, m: wire.Turn_Result) -> bool {
	if c.state == .Idle {
		return false
	}
	c.state = .Idle
	names := change_names(m.changes)
	defer delete(names)
	switch m.outcome {
	case wire.OUTCOME_CHANGED:
		// The request is done, so the field is ready for the next.
		textfield.clear(&c.field)
		c.upstream = false
		c.preferred_x = nil
		c.scroll = 0
		if names == "" {
			set_status(c, .Changed, "Changed the workspace")
		} else {
			set_status(c, .Changed, "Changed ", names)
		}
	case wire.OUTCOME_STOPPED:
		partial := strings.concatenate({" - partial changes: ", names}) if names != "" else ""
		defer delete(partial)
		reason := strings.concatenate({": ", m.detail}) if m.detail != "" else ""
		defer delete(reason)
		set_status(c, .Stopped, "Stopped", reason, partial)
	case wire.OUTCOME_CHANGED_NOTHING:
		set_status(c, .Nothing, "Changed nothing")
	case:
		delete(c.failure)
		c.failure = one_line(m.detail)
		reason := strings.concatenate({": ", m.detail}) if m.detail != "" else ""
		defer delete(reason)
		partial := strings.concatenate({" - partial changes: ", names}) if names != "" else ""
		defer delete(partial)
		set_status(c, .Failed, "Failed", reason, partial)
	}
	changed(c)
	return true
}

// change_names lists what a turn changed, once each and in order, as "a, b, c and 2 more". The caller owns it.
@(private)
change_names :: proc(changes: []wire.Change_Entry) -> string {
	seen := make([dynamic]string)
	defer {
		for name in seen {
			delete(name)
		}
		delete(seen)
	}
	for entry in changes {
		name := one_line(entry.name)
		duplicate := name == ""
		for other in seen {
			duplicate ||= other == name
		}
		if duplicate {
			delete(name)
		} else {
			append(&seen, name)
		}
	}
	listed := seen[:min(len(seen), MAX_LISTED_CHANGES)]
	out := strings.join(listed, ", ")
	if len(seen) == len(listed) {
		return out
	}
	defer delete(out)
	more := strings.builder_make()
	defer strings.builder_destroy(&more)
	strings.write_string(&more, out)
	strings.write_string(&more, " and ")
	strings.write_int(&more, len(seen) - len(listed))
	strings.write_string(&more, " more")
	return strings.clone(strings.to_string(more))
}

// set_status makes the parts, joined, the status, cleaned to one line and cut to MAX_STATUS_BYTES.
@(private)
set_status :: proc(c: ^Composer, tone: Tone, parts: ..string) {
	joined := strings.concatenate(parts)
	defer delete(joined)
	clean := one_line(joined)
	delete(c.status_text)
	c.status_text = clean
	c.tone = tone
}

// one_line is text made safe to show on one line: a line break or tab becomes a space, other control characters are
// dropped, invalid UTF-8 becomes U+FFFD, the ends are trimmed, and a cut at MAX_STATUS_BYTES lands between characters.
// The caller owns it.
one_line :: proc(text: string) -> string {
	out := make([dynamic]u8, 0, min(len(text), MAX_STATUS_BYTES))
	defer delete(out)
	for i := 0; i < len(text); {
		r, width := utf8.decode_rune_in_string(text[i:])
		invalid := r == utf8.RUNE_ERROR && width == 1
		piece := text[i:i + width]
		i += width
		switch {
		case invalid:
			piece = "\uFFFD"
		case r == '\n', r == '\r', r == '\t', r == '\u2028', r == '\u2029':
			piece = " "
		case r < 0x20, r >= 0x7F && r < 0xA0:
			continue
		}
		if len(out) + len(piece) > MAX_STATUS_BYTES {
			break
		}
		append(&out, piece)
	}
	return strings.clone(strings.trim_space(string(out[:])))
}

@(private)
changed :: proc(c: ^Composer) {
	if c.host.changed != nil {
		c.host.changed(c.host.data)
	}
}
