// Package testdriver is a development and test entrypoint, compiled only into dev builds.
// It drives the popover in place of the platform layer, through the same show, hide, and visibility inputs, so it needs no window server.
// It paints with the recording painter, so a test reads what would have been drawn instead of looking at pixels.
// Every painted glyph run also goes through the glyph atlas, which lives as long as the driver and so survives the
// popover closing, so a test can count the glyphs rasterized across a close and reopen.
//
// The core's widget messages (widget list, tree, stopped, removed) reach the store as they do in the app: each command first
// applies whatever the supervisor has delivered, so a test polls tree-summary until the widgets it expects are there.
//
// Commands arrive one per line on stdin and each is answered on stdout.
// A command is answered "ok", except put-tree returns "ok stored" or "ok unchanged", and core-state returns "ok <state>".
// Failures return "error: <why>". A query is answered "ok <n>" followed by n lines.
// Pending frames are recorded before the reply is printed. A click is sent to the core as the app sends it, and also recorded locally.
//
//	open-popover, close-popover   open or close the popover, as a tray click would
//	put-tree <widget> <hex>       hand the retained store a widget's view tree, in place of the wire
//	host-state <widget> <state>   show loading or stopped in the widget's place until its next tree
//	remove <widget>               drop a widget, as the core's widget-removed message does
//	click <widget> <key>          press the node with key in the widget's painted tree, as a click at its center, and send it to the core
//	type <text>                   type text into the composer, as an input method's final text does: "ok", or "ok ignored" while a turn runs
//	compose <text>                set the composer's marked text, an input method's composition in progress
//	commit-compose, cancel-compose  commit or drop the composition
//	key <name>                    a key command: submit, delete-backward, delete-forward, delete-word-backward, delete-to-start,
//	                              move-left, move-right, move-word-left, move-word-right, move-home, move-end, select-left,
//	                              select-right, select-word-left, select-word-right, select-home, select-end, or select-all
//	submit                        press Enter in the composer: "ok sent", or "ok ignored" when it sends nothing
//	composer                      the composer's state, status, text, caret, selection and marked range, as one line
//	core-state                    the store's displayed state: connected, restarting, or down
//	tree-summary [widget]         one line per widget: nodes, root hash, size, pending, painted, and host state
//	tree-bytes <widget>           the retained tree as hex
//	redraw                        paint every widget in full; an incremental frame omits nodes that are still showing
//	draw-list                     the last draw list the recording painter was given
//	counters                      the store's, the painter's, the glyph atlas's, the inbox's, and the shell's host counters, one "name value" line each
//	keep                          ask the core to keep the last turn's changes, as the Keep button will
//	events                        the clicks and typed text that were accepted, in order
package testdriver

import "core:bufio"
import "core:encoding/hex"
import "core:fmt"
import "core:os"
import "core:strconv"
import "core:strings"
import "../atlas"
import "../composer"
import "../draw"
import "../hostcounters"
import "../input"
import "../layout"
import "../popover"
import "../kit"
import "../retained"
import "../session"
import "../textfield"

// SCALE is the backing scale of the driver's window.
SCALE :: 1

// Driver is the test driver's state: the popover it drives, the retained store it feeds, the painter that records,
// and the text engine glyph runs are placed with. It must not move after init, which the engine's atlas relies on.
Driver :: struct {
	text:         atlas.Text,
	text_ready:   bool,
	popover:      ^popover.Popover,
	inbox:        ^session.Inbox,
	store:        retained.Store,
	recording:    draw.Recording_Painter,
	measurer:     layout.Fixed_Measurer,
	events:       [dynamic]string,
	// composer is the popover's text field and turn status, shown in the store's top region.
	composer:     composer.Composer,
	// frame_wanted is the popover asking its window for a frame, which the driver paints once the command is done.
	frame_wanted: bool,
}

// init makes a driver of p. Text is measured at a fixed advance, so layouts are exact on every machine.
init :: proc(d: ^Driver, p: ^popover.Popover, inbox: ^session.Inbox) {
	d^ = Driver {
		popover  = p,
		inbox    = inbox,
		measurer = {advance = 7, metrics = {ascent = 10, descent = 3}},
	}
	retained.init(&d.store, layout.fixed_measurer(&d.measurer), 0)
	d.text_ready = atlas.text_init(&d.text)
	composer.init(&d.composer, composer.Host {
		data = d,
		send = proc(data: rawptr, text: string) -> bool {
			return popover.submit((^Driver)(data).popover, text)
		},
		changed = proc(data: rawptr) {
			d := (^Driver)(data)
			retained.top_changed(&d.store)
			if popover.is_visible(d.popover) {
				want_frame(d)
			}
		},
	})
	composer.set_measurer(&d.composer, layout.fixed_measurer(&d.measurer))
	retained.set_top(&d.store, retained.Top{data = &d.composer, height = composer_height, emit = composer.emit_region})
}

composer_height :: proc(data: rawptr) -> f32 {
	return composer.height((^composer.Composer)(data))
}

destroy :: proc(d: ^Driver) {
	if d.text_ready {
		atlas.text_destroy(&d.text)
	}
	retained.destroy(&d.store)
	composer.destroy(&d.composer)
	draw.destroy_recording(&d.recording)
	for event in d.events {
		delete(event)
	}
	delete(d.events)
}

// window is a popover window that has no pixels and does at once what it is asked.
window :: proc(d: ^Driver) -> popover.Window {
	return {
		data = d,
		show = proc(data: rawptr) {
			d := (^Driver)(data)
			width, _, _ := d.popover.window.size(d)
			retained.set_width(&d.store, f32(width))
			retained.set_visible(&d.store, true)
			composer.set_focused(&d.composer, true)
			popover.visibility_changed(d.popover, true)
		},
		hide = proc(data: rawptr) {
			d := (^Driver)(data)
			retained.set_visible(&d.store, false)
			composer.set_focused(&d.composer, false)
			popover.visibility_changed(d.popover, false)
		},
		size = proc(_: rawptr) -> (width, height, scale: f64) {
			return 360, 480, SCALE
		},
		request_frame = proc(data: rawptr) {
			want_frame((^Driver)(data))
		},
	}
}

// run answers commands until stdin closes.
run :: proc(d: ^Driver) -> bufio.Scanner_Error {
	scanner: bufio.Scanner
	bufio.scanner_init(&scanner, os.to_stream(os.stdin))
	scanner.max_token_size = max(int)
	defer bufio.scanner_destroy(&scanner)
	for bufio.scanner_scan(&scanner) {
		reply := execute(d, strings.trim_space(bufio.scanner_text(&scanner)), context.temp_allocator)
		paint_wanted(d)
		print(reply)
		free_all(context.temp_allocator)
	}
	return bufio.scanner_error(&scanner)
}

// want_frame is the driver asking for a frame, as the window's request_frame does: the one place a request is counted.
want_frame :: proc(d: ^Driver) {
	hostcounters.frame_requested()
	d.frame_wanted = true
}

// paint_wanted paints the frame the popover or a command asked for, if one is pending.
paint_wanted :: proc(d: ^Driver) {
	if d.frame_wanted {
		d.frame_wanted = false
		_ = retained.paint(&d.store, painter(d))
	}
}

// painter records each draw list and places its glyph runs in the atlas, as a window's painter would.
painter :: proc(d: ^Driver) -> draw.Painter {
	return draw.Painter {
		data = d,
		paint = proc(data: rawptr, list: draw.Draw_List) {
			d := (^Driver)(data)
			draw.record(&d.recording, list)
			if !d.text_ready {
				return
			}
			atlas.begin_frame(&d.text.atlas)
			placed := make([dynamic]atlas.Placed, context.temp_allocator)
			for op in list.ops {
				if run, ok := op.(draw.Glyph_Run); ok {
					clear(&placed)
					atlas.place_run(&d.text.atlas, &d.text.shaper, run, SCALE, &placed)
				}
			}
		},
	}
}

// Reply is the answer to one command: a head line, then body lines for a query.
Reply :: struct {
	head: string,
	body: []string,
	err:  string,
}

print :: proc(reply: Reply) {
	if reply.err != "" {
		fmt.printfln("error: %s", reply.err)
		return
	}
	fmt.println(reply.head)
	for line in reply.body {
		fmt.println(line)
	}
}

// execute runs one command. The caller must call paint_wanted before printing the reply.
execute :: proc(d: ^Driver, command: string, allocator := context.allocator) -> Reply {
	if session.drain(d.inbox, &d.store, &d.composer) && popover.is_visible(d.popover) {
		want_frame(d)
	}
	name, rest := split_word(command)
	switch name {
	case "host-state":
		return host_state(d, rest, allocator)
	case "remove":
		widget, _ := split_word(rest)
		if !retained.remove(&d.store, widget) {
			return {err = fmt.aprintf("no widget %q", widget, allocator = allocator)}
		}
		if popover.is_visible(d.popover) {
			want_frame(d)
		}
		return {head = "ok"}
	case "core-state":
		state := strings.to_lower(fmt.tprintf("%v", retained.core_state(&d.store)), context.temp_allocator)
		return {head = fmt.aprintf("ok %s", state, allocator = allocator)}
	case "open-popover":
		popover.open(d.popover)
		return {head = "ok"}
	case "close-popover":
		popover.close(d.popover)
		return {head = "ok"}
	case "put-tree":
		return put_tree(d, rest)
	case "click":
		return click(d, rest, allocator)
	case "type":
		return type_text(d, rest, allocator)
	case "compose":
		return compose_text(d, rest)
	case "commit-compose", "cancel-compose":
		if !popover.is_visible(d.popover) {
			return {err = "the popover is not visible"}
		}
		if name == "commit-compose" {
			composer.unmark_text(&d.composer)
		} else {
			composer.cancel_marked_text(&d.composer)
		}
		return {head = "ok"}
	case "key":
		return press_key(d, rest, allocator)
	case "submit":
		if !popover.is_visible(d.popover) {
			return {err = "the popover is not visible"}
		}
		return {head = "ok sent" if composer.submit(&d.composer) else "ok ignored"}
	case "composer":
		return composer_line(d, allocator)
	case "tree-summary":
		return tree_summary(d, rest, allocator)
	case "tree-bytes":
		return tree_bytes(d, rest, allocator)
	case "redraw":
		if !popover.is_visible(d.popover) {
			return {err = "the popover is not visible"}
		}
		retained.repaint(&d.store)
		want_frame(d)
		return {head = "ok"}
	case "draw-list":
		return draw_list(d, allocator)
	case "counters":
		return counters(d, allocator)
	case "keep":
		return keep(d)
	case "events":
		return {head = fmt.aprintf("ok %d", len(d.events), allocator = allocator), body = d.events[:]}
	}
	return {err = fmt.aprintf("unknown command %q", command, allocator = allocator)}
}

// split_word cuts s at its first run of spaces.
split_word :: proc(text: string) -> (word, rest: string) {
	s := strings.trim_left_space(text)
	end := strings.index_any(s, " \t")
	if end < 0 {
		return s, ""
	}
	return s[:end], strings.trim_left_space(s[end:])
}

host_state :: proc(d: ^Driver, args: string, allocator := context.allocator) -> Reply {
	widget, name := split_word(args)
	state: kit.Host_State
	switch name {
	case "loading":
		state = .Loading
	case "stopped":
		state = .Stopped_Responding
	case:
		return {err = "usage: host-state <widget> <loading|stopped>"}
	}
	if !retained.set_host_state(&d.store, widget, state) {
		return {err = fmt.aprintf("no widget %q", widget, allocator = allocator)}
	}
	if popover.is_visible(d.popover) {
		want_frame(d)
	}
	return {head = "ok"}
}

put_tree :: proc(d: ^Driver, args: string) -> Reply {
	widget, digits := split_word(args)
	if widget == "" || digits == "" {
		return {err = "usage: put-tree <widget> <hex>"}
	}
	data, ok := hex.decode(transmute([]byte)digits, context.temp_allocator)
	if !ok {
		return {err = "tree is not hex"}
	}
	result, err := retained.put(&d.store, widget, data)
	switch result {
	case .Stored:
		if popover.is_visible(d.popover) {
			want_frame(d)
		}
		return {head = "ok stored"}
	case .Unchanged:
		return {head = "ok unchanged"}
	case .Rejected:
		return {err = fmt.aprintf("tree rejected: %v", err.kind, allocator = context.temp_allocator)}
	}
	return {}
}

click :: proc(d: ^Driver, args: string, allocator := context.allocator) -> Reply {
	widget, rest := split_word(args)
	key, key_ok := strconv.parse_u64(strings.trim_space(rest))
	if widget == "" || !key_ok {
		return {err = "usage: click <widget> <key>"}
	}
	if !popover.is_visible(d.popover) {
		return {err = "the popover is not visible"}
	}
	node, found := retained.find(&d.store, widget, key)
	if !found {
		return {err = fmt.aprintf("no painted node with key %d in widget %q", key, widget, allocator = allocator)}
	}
	if node.rect.w <= 0 || node.rect.h <= 0 {
		return {err = fmt.aprintf("node %d of widget %q takes no space", key, widget, allocator = allocator)}
	}
	top, hit := retained.hit_test(&d.store, node.rect.x + node.rect.w / 2, node.rect.y + node.rect.h / 2)
	if !hit || top.widget != widget || top.key != key {
		return {err = fmt.aprintf("node %d of widget %q is covered by node %d of widget %q", key, widget, top.key, top.widget, allocator = allocator)}
	}
	handler, takes_input := node.handler.?
	if !takes_input {
		return {err = fmt.aprintf("node %d of widget %q does not take input", key, widget, allocator = allocator)}
	}
	msg, sends := input.click(&d.store, node.rect.x + node.rect.w / 2, node.rect.y + node.rect.h / 2)
	if sends {
		popover.input(d.popover, msg)
	}
	payload := hex.encode(node.payload, context.temp_allocator)
	append(&d.events, fmt.aprintf("click widget=%s key=%d handler=%d payload=%s", widget, key, handler, string(payload)))
	return {head = "ok"}
}

type_text :: proc(d: ^Driver, text: string, allocator := context.allocator) -> Reply {
	if text == "" {
		return {err = "usage: type <text>"}
	}
	if !popover.is_visible(d.popover) {
		return {err = "the popover is not visible"}
	}
	if !composer.editable(&d.composer) {
		return {head = "ok ignored"}
	}
	composer.insert_text(&d.composer, text)
	append(&d.events, fmt.aprintf("type text=%q", text))
	return {head = "ok"}
}

compose_text :: proc(d: ^Driver, text: string) -> Reply {
	if text == "" {
		return {err = "usage: compose <text>"}
	}
	if !popover.is_visible(d.popover) {
		return {err = "the popover is not visible"}
	}
	if !composer.editable(&d.composer) {
		return {head = "ok ignored"}
	}
	composer.set_marked_text(&d.composer, text, {len(text), len(text)})
	return {head = "ok"}
}

// press_key runs the key command called name, as a platform key binding would.
press_key :: proc(d: ^Driver, args: string, allocator := context.allocator) -> Reply {
	name, _ := split_word(args)
	if name == "" {
		return {err = "usage: key <name>"}
	}
	if !popover.is_visible(d.popover) {
		return {err = "the popover is not visible"}
	}
	for command in composer.Command {
		spelled, _ := strings.replace_all(strings.to_lower(fmt.tprintf("%v", command), context.temp_allocator), "_", "-", context.temp_allocator)
		if spelled != name {
			continue
		}
		if command != .Submit && !composer.editable(&d.composer) && is_edit(command) {
			return {head = "ok ignored"}
		}
		composer.run_command(&d.composer, command)
		return {head = "ok"}
	}
	return {err = fmt.aprintf("unknown key %q", name, allocator = allocator)}
}

// is_edit is whether command changes the text, which a turn in flight does not allow.
is_edit :: proc(command: composer.Command) -> bool {
	#partial switch command {
	case .Delete_Backward, .Delete_Forward, .Delete_Word_Backward, .Delete_To_Start:
		return true
	}
	return false
}

// composer_line is the composer's state as one query line.
composer_line :: proc(d: ^Driver, allocator := context.allocator) -> Reply {
	c := &d.composer
	spell :: proc(value: $T) -> string {
		out, _ := strings.replace_all(strings.to_lower(fmt.tprintf("%v", value), context.temp_allocator), "_", "-", context.temp_allocator)
		return out
	}
	status := composer.status(c)
	selection := textfield.selection(&c.field)
	marked := "none"
	if range, has := c.field.marked.?; has {
		marked = fmt.tprintf("%d,%d", range.start, range.end)
	}
	body := make([]string, 1, allocator)
	body[0] = fmt.aprintf(
		"state=%s tone=%s status=%q text=%q caret=%d selection=%d,%d marked=%s can_submit=%t",
		spell(composer.state(c)),
		spell(status.tone),
		status.text,
		textfield.display(&c.field),
		textfield.caret(&c.field),
		selection.start,
		selection.end,
		marked,
		composer.can_submit(c),
		allocator = allocator,
	)
	return {head = "ok 1", body = body}
}

tree_summary :: proc(d: ^Driver, args: string, allocator := context.allocator) -> Reply {
	ids := retained.widgets(&d.store, allocator)
	if widget, _ := split_word(args); widget != "" {
		if _, found := retained.summary(&d.store, widget); !found {
			return {err = fmt.aprintf("no tree for widget %q", widget, allocator = allocator)}
		}
		ids = {widget}
	}
	lines := make([]string, len(ids), allocator)
	for id, i in ids {
		sum, _ := retained.summary(&d.store, id)
		lines[i] = fmt.aprintf(
			"widget=%s nodes=%d root_hash=%016x bytes=%d pending=%t painted=%t host=%v",
			id,
			sum.nodes,
			sum.root_hash,
			sum.bytes,
			sum.pending,
			sum.painted,
			sum.host,
			allocator = allocator,
		)
	}
	return {head = fmt.aprintf("ok %d", len(lines), allocator = allocator), body = lines}
}

tree_bytes :: proc(d: ^Driver, args: string, allocator := context.allocator) -> Reply {
	widget, _ := split_word(args)
	data, found := retained.get(&d.store, widget)
	if !found {
		return {err = fmt.aprintf("no tree for widget %q", widget, allocator = allocator)}
	}
	body := make([]string, 1, allocator)
	body[0] = string(hex.encode(data, allocator))
	return {head = "ok 1", body = body}
}

draw_list :: proc(d: ^Driver, allocator := context.allocator) -> Reply {
	list := d.recording.last.list
	lines := make([dynamic]string, allocator)
	for r in list.damage {
		append(&lines, fmt.aprintf("damage %v %v %v %v", r.x, r.y, r.w, r.h, allocator = allocator))
	}
	for op in list.ops {
		switch o in op {
		case draw.Quad:
			append(&lines, fmt.aprintf("quad %v %v %v %v %v", o.rect.x, o.rect.y, o.rect.w, o.rect.h, o.fill, allocator = allocator))
		case draw.Glyph_Run:
			append(&lines, fmt.aprintf("glyphs %v %v %v %v ellipsis=%t %q", o.x, o.baseline, o.width, o.style, o.ellipsis, o.text, allocator = allocator))
		case draw.Path:
			append(&lines, fmt.aprintf("path points=%d closed=%t %v", len(o.points), o.closed, o.fill, allocator = allocator))
		case draw.Image:
			append(&lines, fmt.aprintf("image %v %v %v %v id=%d", o.rect.x, o.rect.y, o.rect.w, o.rect.h, o.id, allocator = allocator))
		}
	}
	return {head = fmt.aprintf("ok %d", len(lines), allocator = allocator), body = lines[:]}
}

counters :: proc(d: ^Driver, allocator := context.allocator) -> Reply {
	c := d.store.counters
	host := hostcounters.read()
	lines := make([]string, 19, allocator)
	lines[0] = fmt.aprintf("puts %d", c.puts, allocator = allocator)
	lines[1] = fmt.aprintf("unchanged %d", c.unchanged, allocator = allocator)
	lines[2] = fmt.aprintf("rejected %d", c.rejected, allocator = allocator)
	lines[3] = fmt.aprintf("full_layouts %d", c.full_layouts, allocator = allocator)
	lines[4] = fmt.aprintf("subtree_layouts %d", c.subtree_layouts, allocator = allocator)
	lines[5] = fmt.aprintf("nodes_laid_out %d", c.nodes_laid_out, allocator = allocator)
	lines[6] = fmt.aprintf("frames %d", c.frames, allocator = allocator)
	lines[7] = fmt.aprintf("ops %d", c.ops, allocator = allocator)
	lines[8] = fmt.aprintf("painted_frames %d", d.recording.frames, allocator = allocator)
	lines[9] = fmt.aprintf("painted_ops %d", d.recording.ops, allocator = allocator)
	lines[10] = fmt.aprintf("glyphs_rasterized %d", d.text.atlas.counters.rasterized, allocator = allocator)
	lines[11] = fmt.aprintf("glyph_hits %d", d.text.atlas.counters.hits, allocator = allocator)
	lines[12] = fmt.aprintf("atlas_bytes %d", atlas.bytes(&d.text.atlas), allocator = allocator)
	lines[13] = fmt.aprintf("core_messages %d", session.received(d.inbox), allocator = allocator)
	lines[14] = fmt.aprintf("frames_requested %d", host.frames_requested, allocator = allocator)
	lines[15] = fmt.aprintf("wire_sent %d", host.wire_sent, allocator = allocator)
	lines[16] = fmt.aprintf("wire_received %d", host.wire_received, allocator = allocator)
	lines[17] = fmt.aprintf("wakeups %d", host.wakeups, allocator = allocator)
	lines[18] = fmt.aprintf("rss_bytes %d", host.rss, allocator = allocator)
	return {head = fmt.aprintf("ok %d", len(lines), allocator = allocator), body = lines}
}

// keep asks the core to keep the change session of the last turn. The answer to it arrives as a core message.
keep :: proc(d: ^Driver) -> Reply {
	if !popover.keep(d.popover) {
		return {err = "the core is not connected"}
	}
	return {head = "ok"}
}
