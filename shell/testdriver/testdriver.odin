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
// The dev core's snapshot is part of the counters reply. DM_CORE_COUNTERS names the socket the core serves it on, and the
// driver reads that socket directly. The socket is not the wire, so the read is not a wire message and is not counted as one.
// With the variable unset there is no core to ask and those counters are zero. A core that was asked and does not answer is
// an error: a zero would look like a core that did no work.
//
//	open-popover, close-popover   open or close the popover, as a tray click would
//	put-tree <widget> <hex>       hand the retained store a widget's view tree, in place of the wire
//	host-state <widget> <state>   show loading or stopped in the widget's place until its next tree
//	remove <widget>               drop a widget, as the core's widget-removed message does
//	click <widget> <key>          press the node with key in the widget's painted tree, as a click at its center, and send it to the core;
//	                              a click on a field gives it the keyboard, and a click on a select opens its list
//	pointer-down <widget> <key>, pointer-up <widget> <key>  send one pointer phase at a node center
//	pointer-leave, pointer-up-outside  drag or release outside every widget
//	type <text>                   type text into the focused field, else the composer, as an input method's final text does: "ok", or "ok ignored" while a turn runs. An open list ignores it
//	paste <quoted text>           paste escaped multiline text through the paste path of the focused field, else the composer. An open list ignores it
//	selector <name>               run the AppKit text command selector; cancelOperation: closes an open list
//	scroll-composer <points>      scroll the field without moving the caret
//	scroll <x> <y> <points>       wheel movement at a point of the popover: "ok moved" when a frame is due, else "ok"
//	click-composer <x> <y>        place the caret at a point in the visible field
//	compose <text>                set the marked text of the focused field, else the composer, an input method's composition in progress. An open list ignores it
//	commit-compose, cancel-compose  commit or drop the composition. An open list ignores them
//	key <name>                    a composer.Command name in lowercase with underscores replaced by hyphens, taken by an open list, else the focused field, else the composer
//	submit                        press Enter in the composer: "ok sent", or "ok ignored" when it sends nothing
//	composer                      the composer's state, status, text, caret, selection and marked range, as one line
//	field                         the focused field's widget, key, text, caret, selection and marked range, as one line, or "ok 0"
//	menu                          the open list of a select, one line per option, or "ok 0"
//	pick <index>                  click an option of the open list at its center, as the pointer does
//	core-state                    the store's displayed state: connected, restarting, or down
//	tree-summary [widget]         one line per widget: nodes, root hash, size, pending, painted, and host state
//	tree-bytes <widget>           the retained tree as hex
//	redraw                        paint every widget in full; an incremental frame omits nodes that are still showing
//	draw-list                     the last draw list the recording painter was given
//	counters                      the store's, the painter's, the glyph atlas's, the inbox's, and the shell's host counters,
//	                              plus the dev core's snapshot prefixed core_, one "name value" line each
//	keep                          ask the core to keep the last turn's changes, with no button pressed
//	changebar                     the Keep/Undo bar's phase, buttons (hidden, enabled, or disabled) and rows, as one line
//	press <keep|undo>             press a bar button at its center: "ok sent", "ok ignored" when disabled, error when hidden
//	press stop                    press the composer's Stop control at its center: "ok sent", or "ok ignored" if not sent
//	quit                          choose Quit, as the status item's menu and Cmd+Q do: "ok refused" while a turn or change is
//	                              unresolved, or "ok", after which the shell closes the wire and waits for the core to exit
//	events                        the clicks, typed text, field edits sent to the core and list choices that were accepted, in order
package testdriver

import "core:bufio"
import "core:c"
import "core:encoding/hex"
import "core:fmt"
import "core:os"
import "core:strconv"
import "core:strings"
import "core:sys/posix"
import "core:time"
import "../atlas"
import "../changebar"
import "../composer"
import "../draw"
import "../header"
import "../hostcounters"
import "../images"
import "../input"
import "../layout"
import "../popover"
import "../kit"
import "../retained"
import "../session"
import "../textfield"
import "../textroute"
import wire "../wire"

// SCALE is the backing scale of the driver's window.
SCALE :: 1

// Driver is the test driver's state: the popover it drives, the retained store it feeds, the painter that records,
// and the text engine glyph runs are placed with. It must not move after init, which the engine's atlas relies on.
Driver :: struct {
	text:         atlas.Text,
	text_ready:   bool,
	// pictures decodes the images of widgets, with the system decoder, so a draw list holds the real bitmaps.
	pictures:     images.Cache,
	popover:      ^popover.Popover,
	inbox:        ^session.Inbox,
	store:        retained.Store,
	recording:    draw.Recording_Painter,
	measurer:     layout.Fixed_Measurer,
	events:       [dynamic]string,
	// composer is the popover's text field and turn status, shown in the store's top region.
	composer:     composer.Composer,
	// bar is the Keep/Undo bar under the composer, and header the two as the store's top region.
	bar:          changebar.Bar,
	header:       header.Header,
	// frame_wanted is the popover asking its window for a frame, which the driver paints once the command is done.
	frame_wanted: bool,
	// quit_requested is the quit command, which ends run once its reply is printed.
	quit_requested: bool,
}

// init makes a driver of p. Text is measured at a fixed advance, so layouts are exact on every machine.
init :: proc(d: ^Driver, p: ^popover.Popover, inbox: ^session.Inbox) {
	d^ = Driver {
		popover  = p,
		inbox    = inbox,
		measurer = {advance = 7, metrics = {ascent = 10, descent = 3}},
	}
	retained.init(&d.store, layout.fixed_measurer(&d.measurer), 0)
	images.init(&d.pictures, images.imageio_decoder())
	retained.set_images(&d.store, &d.pictures)
	retained.set_sender(&d.store, retained.Sender {
		data = d,
		send = proc(data: rawptr, msg: wire.Input) {
			d := (^Driver)(data)
			popover.input(d.popover, msg)
			payload := hex.encode(msg.payload, context.temp_allocator)
			if msg.action == wire.INPUT_CHOICE {
				append(&d.events, fmt.aprintf("choose widget=%s handler=%d value=%q", msg.extension_id, msg.handler, string(msg.value)))
			} else {
				append(&d.events, fmt.aprintf("input widget=%s handler=%d payload=%s value=%q", msg.extension_id, msg.handler, string(payload), string(msg.value)))
			}
		},
		focus_changed = proc(data: rawptr, field: bool) {
			d := (^Driver)(data)
			composer.set_focused(&d.composer, d.store.visible && !field)
		},
	})
	d.text_ready = atlas.text_init(&d.text)
	composer.init(&d.composer, composer.Host {
		data = d,
		send = proc(data: rawptr, text: string) -> bool {
			return popover.submit((^Driver)(data).popover, text)
		},
		stop = proc(data: rawptr) -> bool {
			return popover.stop((^Driver)(data).popover)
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
	changebar.init(&d.bar, changebar.Host {
		data = d,
		send = proc(data: rawptr, action: u8) -> bool {
			d := (^Driver)(data)
			return popover.keep(d.popover) if action == wire.ACTION_KEEP else popover.undo(d.popover)
		},
		changed = proc(data: rawptr) {
			d := (^Driver)(data)
			retained.top_changed(&d.store)
			if popover.is_visible(d.popover) {
				want_frame(d)
			}
		},
	})
	changebar.set_measurer(&d.bar, layout.fixed_measurer(&d.measurer))
	d.header = header.Header{&d.composer, &d.bar}
	retained.set_top(&d.store, header.top(&d.header))
}

destroy :: proc(d: ^Driver) {
	if d.text_ready {
		atlas.text_destroy(&d.text)
	}
	retained.destroy(&d.store)
	images.destroy(&d.pictures)
	composer.destroy(&d.composer)
	changebar.destroy(&d.bar)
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
			width, height, _ := d.popover.window.size(d)
			retained.set_width(&d.store, f32(width))
			retained.set_height(&d.store, f32(height))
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
		if d.quit_requested {
			return nil
		}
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
	reply := dispatch(d, command, allocator)
	// An edit of a field or the opening of a list asks the store for a frame, as the app paints after such an edit.
	if popover.is_visible(d.popover) && retained.has_pending(&d.store) {
		want_frame(d)
	}
	return reply
}

dispatch :: proc(d: ^Driver, command: string, allocator := context.allocator) -> Reply {
	if session.drain(d.inbox, &d.store, &d.composer, &d.bar) && popover.is_visible(d.popover) {
		want_frame(d)
	}
	name, rest := split_word(command)
	if (name == "paste" || name == "selector" || name == "scroll-composer" || name == "scroll") && !popover.is_visible(d.popover) {
		return {err = "the popover is not visible"}
	}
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
	case "pointer-down", "pointer-up":
		return pointer_node(d, name, rest)
	case "pointer-leave":
		input.move(&d.store, -1, -1)
		if retained.has_pending(&d.store) {
			want_frame(d)
		}
		return {head = "ok"}
	case "pointer-up-outside":
		_, _ = input.up(&d.store, -1, -1)
		if retained.has_pending(&d.store) {
			want_frame(d)
		}
		return {head = "ok"}
	case "click":
		return click(d, rest, allocator)
	case "type":
		return type_text(d, rest, allocator)
	case "paste":
		text, allocated, ok := strconv.unquote_string(rest)
		if !ok {
			return {err = "usage: paste <quoted text>"}
		}
		defer if allocated {
			delete(text)
		}
		textroute.paste(route(d), text)
		return {head = "ok"}
	case "scroll-composer":
		delta, ok := strconv.parse_f32(rest)
		if !ok {
			return {err = "usage: scroll-composer <points>"}
		}
		composer.scroll_text(&d.composer, delta)
		return {head = "ok"}
	case "scroll":
		point_x, after_x := split_word(rest)
		point_y, points := split_word(after_x)
		x, x_ok := strconv.parse_f32(point_x)
		y, y_ok := strconv.parse_f32(point_y)
		delta, delta_ok := strconv.parse_f32(points)
		if !x_ok || !y_ok || !delta_ok {
			return {err = "usage: scroll <x> <y> <points>"}
		}
		if !header.scroll(&d.header, &d.store, x, y, delta) {
			return {head = "ok"}
		}
		want_frame(d)
		return {head = "ok moved"}
	case "click-composer":
		point_x, point_y := split_word(rest)
		x, x_ok := strconv.parse_f32(point_x)
		y, y_ok := strconv.parse_f32(point_y)
		if !x_ok || !y_ok || !popover.is_visible(d.popover) || !composer.in_field(&d.composer, x, y) {
			return {err = "click-composer needs a point in the visible field"}
		}
		// A click above the column ends what a field or a list of a widget was doing, as the app's mouse handler does.
		retained.blur_field(&d.store)
		retained.close_menu(&d.store)
		composer.click(&d.composer, x, y)
		return {head = "ok"}
	case "selector":
		if rest == "cancelOperation:" && textroute.cancel(route(d)) {
			return {head = "ok"}
		}
		command, ok := composer.command_for_selector(rest)
		if !ok {
			return {err = "unknown selector"}
		}
		textroute.command(route(d), command)
		return {head = "ok"}
	case "compose":
		return compose_text(d, rest)
	case "commit-compose", "cancel-compose":
		if !popover.is_visible(d.popover) {
			return {err = "the popover is not visible"}
		}
		if name == "commit-compose" {
			textroute.unmark(route(d))
		} else {
			textroute.cancel_marked(route(d))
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
	case "field":
		return field_line(d, allocator)
	case "menu":
		return menu_lines(d, allocator)
	case "pick":
		return pick_option(d, rest, allocator)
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
		return send_keep(d)
	case "changebar":
		return changebar_line(d, allocator)
	case "press":
		return press_button(d, rest, allocator)
	case "quit":
		d.quit_requested = session.request_quit(d.inbox, &d.store, &d.composer, &d.bar, d.popover)
		return {head = "ok" if d.quit_requested else "ok refused"}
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
	if retained.has_pending(&d.store) {
		want_frame(d)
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
	if retained.menu_open(&d.store) || retained.focused_edit(&d.store) != nil {
		textroute.insert(route(d), text, nil)
		return {head = "ok"}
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
	if retained.menu_open(&d.store) || retained.focused_edit(&d.store) != nil {
		textroute.mark(route(d), text, {len(text), len(text)}, nil)
		return {head = "ok"}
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
		if !retained.menu_open(&d.store) && retained.focused_edit(&d.store) == nil && command != .Submit && !composer.editable(&d.composer) && is_edit(command) {
			return {head = "ok ignored"}
		}
		textroute.command(route(d), command)
		return {head = "ok"}
	}
	return {err = fmt.aprintf("unknown key %q", name, allocator = allocator)}
}

// is_edit is whether command changes the text, which a turn in flight does not allow.
is_edit :: proc(command: composer.Command) -> bool {
	#partial switch command {
	case .Newline, .Delete_Backward, .Delete_Forward, .Delete_Word_Backward, .Delete_To_Start, .Delete_Line_Start, .Delete_Line_End, .Delete_Paragraph_Start, .Delete_Paragraph_End:
		return true
	}
	return false
}

// route is where the driver's text goes: the focused field of a widget, else the composer.
route :: proc(d: ^Driver) -> textroute.Route {
	return textroute.Route{&d.store, &d.composer}
}

// field_line is the focused field's state as one query line, and "ok 0" when no field has the keyboard.
field_line :: proc(d: ^Driver, allocator := context.allocator) -> Reply {
	info, focused := retained.field_info(&d.store)
	if !focused {
		return {head = "ok 0"}
	}
	marked := "none"
	if range, has := info.marked.?; has {
		marked = fmt.tprintf("%d,%d", range.start, range.end)
	}
	body := make([]string, 1, allocator)
	body[0] = fmt.aprintf(
		"widget=%s key=%d text=%q caret=%d selection=%d,%d marked=%s composer_focused=%t",
		info.widget,
		info.key,
		info.text,
		info.selection.end,
		info.selection.start,
		info.selection.end,
		marked,
		d.composer.focused,
		allocator = allocator,
	)
	return {head = "ok 1", body = body}
}

// menu_lines is the open list of options, one line per option, and "ok 0" when no list is open.
menu_lines :: proc(d: ^Driver, allocator := context.allocator) -> Reply {
	if !retained.menu_open(&d.store) {
		return {head = "ok 0"}
	}
	options := retained.menu_options(&d.store)
	selected := retained.menu_selected(&d.store)
	body := make([]string, len(options), allocator)
	for option, i in options {
		body[i] = fmt.aprintf("%d %q selected=%t", i, option, i == selected, allocator = allocator)
	}
	return {head = fmt.aprintf("ok %d", len(options), allocator = allocator), body = body}
}

// pick_option clicks option index of the open list at its center, as the pointer does.
pick_option :: proc(d: ^Driver, args: string, allocator := context.allocator) -> Reply {
	index, valid := strconv.parse_int(strings.trim_space(args))
	if !valid {
		return {err = "usage: pick <index>"}
	}
	if !popover.is_visible(d.popover) {
		return {err = "the popover is not visible"}
	}
	rect, shown := retained.menu_option_rect(&d.store, index)
	if !shown {
		return {err = fmt.aprintf("no option %d in an open list", index, allocator = allocator)}
	}
	if msg, sends := input.click(&d.store, rect.x + rect.w / 2, rect.y + rect.h / 2); sends {
		popover.input(d.popover, msg)
		append(&d.events, fmt.aprintf("choose widget=%s handler=%d value=%q", msg.extension_id, msg.handler, string(msg.value)))
	}
	return {head = "ok"}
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
			append(&lines, fmt.aprintf("glyphs %v %v %v %v ellipsis=%t %q fill=%v", o.x, o.baseline, o.width, o.style, o.ellipsis, o.text, o.fill, allocator = allocator))
		case draw.Path:
			append(&lines, fmt.aprintf("path points=%d closed=%t %v", len(o.points), o.closed, o.fill, allocator = allocator))
		case draw.Image:
			append(&lines, fmt.aprintf("image %v %v %v %v dest=%v,%v,%v,%v radius=%v bitmap=%dx%d id=%d", o.rect.x, o.rect.y, o.rect.w, o.rect.h, o.dest.x, o.dest.y, o.dest.w, o.dest.h, o.radius, o.width, o.height, o.id, allocator = allocator))
		}
	}
	return {head = fmt.aprintf("ok %d", len(lines), allocator = allocator), body = lines[:]}
}

// CORE_COUNTERS_ENV is the socket a dev core serves its snapshot on. The core reads the same variable.
CORE_COUNTERS_ENV :: "DM_CORE_COUNTERS"

// CORE_COUNTERS_TIMEOUT bounds a core that accepts that socket and never answers. A live core writes the snapshot
// and closes at once.
@(private = "file")
CORE_COUNTERS_TIMEOUT :: 2 * time.Second

// CORE_COUNTER_NAMES are the dev core's counters, in the order its snapshot writes them.
@(private = "file")
CORE_COUNTER_NAMES :: [4]string{"wire_messages", "wasm_calls", "wakeups", "rss_bytes"}

@(private = "file")
SO_NOSIGPIPE :: posix.Sock_Option(0x1022)

counters :: proc(d: ^Driver, allocator := context.allocator) -> Reply {
	core, core_ok := core_counters(allocator)
	if !core_ok {
		return {err = "the core is not serving counters"}
	}
	c := d.store.counters
	host := hostcounters.read()
	lines := make([]string, 19 + len(core), allocator)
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
	for line, i in core {
		lines[19 + i] = line
	}
	return {head = fmt.aprintf("ok %d", len(lines), allocator = allocator), body = lines}
}

// core_counters is the dev core's snapshot, each name prefixed with core_ so it does not collide with the shell's.
// The read goes to the counters socket, not the wire.
core_counters :: proc(allocator := context.allocator) -> (lines: [len(CORE_COUNTER_NAMES)]string, ok: bool) {
	values: [len(CORE_COUNTER_NAMES)]u64
	if path := os.get_env(CORE_COUNTERS_ENV, context.temp_allocator); path != "" {
		read, read_ok := read_core_values(path)
		if !read_ok {
			return
		}
		values = read
	}
	for name, i in CORE_COUNTER_NAMES {
		lines[i] = fmt.aprintf("core_%s %d", name, values[i], allocator = allocator)
	}
	return lines, true
}

// read_core_values dials path and parses the snapshot the dev core writes there.
read_core_values :: proc(path: string) -> (values: [len(CORE_COUNTER_NAMES)]u64, ok: bool) {
	addr: posix.sockaddr_un
	if len(path) >= len(addr.sun_path) {
		return
	}
	addr.sun_family = .UNIX
	copy(addr.sun_path[:], path)
	addr.sun_len = size_of(addr)

	fd := posix.socket(.UNIX, .STREAM)
	if fd == -1 {
		return
	}
	defer posix.close(fd)
	// A restarted core must not inherit this fd, and a dead peer must not raise SIGPIPE.
	posix.fcntl(fd, .SETFD, posix.FD_CLOEXEC)
	enabled: c.int = 1
	posix.setsockopt(fd, posix.SOL_SOCKET, SO_NOSIGPIPE, &enabled, size_of(enabled))
	tv := posix.timeval {
		tv_sec  = posix.time_t(CORE_COUNTERS_TIMEOUT / time.Second),
		tv_usec = posix.suseconds_t((CORE_COUNTERS_TIMEOUT % time.Second) / time.Microsecond),
	}
	posix.setsockopt(fd, posix.SOL_SOCKET, .RCVTIMEO, &tv, size_of(tv))
	if posix.connect(fd, (^posix.sockaddr)(&addr), size_of(addr)) != .OK {
		return
	}

	buf: [512]byte
	total := 0
	for total < len(buf) {
		got := posix.recv(fd, raw_data(buf[total:]), c.size_t(len(buf) - total), {})
		if got == -1 && posix.errno() == .EINTR {
			continue
		}
		if got < 0 {
			return
		}
		if got == 0 {
			return parse_core_counters(string(buf[:total]))
		}
		total += int(got)
	}
	return
}

// parse_core_counters requires exactly the core's counters, each once. Anything else is not that snapshot.
@(private = "file")
parse_core_counters :: proc(text: string) -> (values: [len(CORE_COUNTER_NAMES)]u64, ok: bool) {
	seen: [len(CORE_COUNTER_NAMES)]bool
	remaining := text
	for line in strings.split_lines_iterator(&remaining) {
		if line == "" {
			continue
		}
		name, rest := split_word(line)
		value, value_ok := strconv.parse_u64(rest)
		if !value_ok {
			return
		}
		found := false
		for expected, i in CORE_COUNTER_NAMES {
			if name != expected {
				continue
			}
			if seen[i] {
				return
			}
			seen[i] = true
			values[i] = value
			found = true
			break
		}
		if !found {
			return
		}
	}
	for was_seen in seen {
		if !was_seen {
			return
		}
	}
	return values, true
}

// send_keep asks the core to keep the change session of the last turn, with no button pressed. The answer to it
// arrives as a core message.
send_keep :: proc(d: ^Driver) -> Reply {
	if !popover.keep(d.popover) {
		return {err = "the core is not connected"}
	}
	return {head = "ok"}
}

// press_button presses Stop or a Keep/Undo button at its painted center.
press_button :: proc(d: ^Driver, args: string, allocator := context.allocator) -> Reply {
	name, _ := split_word(args)
	if name == "stop" {
		if !popover.is_visible(d.popover) {
			return {err = "the popover is not visible"}
		}
		r := composer.stop_rect(&d.composer)
		x, y := r.x + r.w / 2, r.y + r.h / 2
		if !retained.in_top(&d.store, x, y) {
			return {err = "Stop is not painted in the popover"}
		}
		sent := composer.press_stop(&d.composer, x, y)
		return {head = "ok sent" if sent else "ok ignored"}
	}
	button: changebar.Button
	switch name {
	case "keep":
		button = .Keep
	case "undo":
		button = .Undo
	case:
		return {err = "usage: press <keep|undo>"}
	}
	if !popover.is_visible(d.popover) {
		return {err = "the popover is not visible"}
	}
	if !changebar.shown(&d.bar, button) {
		return {err = fmt.aprintf("the bar does not show %s", name, allocator = allocator)}
	}
	rect := changebar.button_rect(&d.bar, header.bar_top(&d.header), button)
	x, y := rect.x + rect.w / 2, rect.y + rect.h / 2
	if !retained.in_top(&d.store, x, y) {
		return {err = fmt.aprintf("the %s button is not painted in the popover", name, allocator = allocator)}
	}
	if header.in_composer(&d.header, y) {
		return {err = fmt.aprintf("the %s button is under the composer", name, allocator = allocator)}
	}
	if !changebar.enabled(&d.bar, button) {
		_ = header.press_bar(&d.header, x, y)
		return {head = "ok ignored"}
	}
	if !header.press_bar(&d.header, x, y) {
		return {err = fmt.aprintf("no button under the %s button's center", name, allocator = allocator)}
	}
	if changebar.phase(&d.bar) != .Acting {
		return {err = "the core is not connected"}
	}
	append(&d.events, fmt.aprintf("press button=%s", name))
	return {head = "ok sent"}
}

// changebar_line is the Keep/Undo bar's state as one query line.
changebar_line :: proc(d: ^Driver, allocator := context.allocator) -> Reply {
	b := &d.bar
	spell :: proc(value: $T) -> string {
		out, _ := strings.replace_all(strings.to_lower(fmt.tprintf("%v", value), context.temp_allocator), "_", "-", context.temp_allocator)
		return out
	}
	state :: proc(b: ^changebar.Bar, button: changebar.Button) -> string {
		if !changebar.shown(b, button) {
			return "hidden"
		}
		return "enabled" if changebar.enabled(b, button) else "disabled"
	}
	rows := changebar.lines(b)
	texts := make([]string, len(rows), context.temp_allocator)
	for row, i in rows {
		texts[i] = row.text if row.detail == "" else fmt.tprintf("%s (%s)", row.text, row.detail)
	}
	tone := "none"
	if len(rows) > 0 {
		tone = spell(rows[0].tone)
	}
	body := make([]string, 1, allocator)
	body[0] = fmt.aprintf(
		"phase=%s tone=%s keep=%s undo=%s height=%v rows=%q",
		spell(changebar.phase(b)),
		tone,
		state(b, .Keep),
		state(b, .Undo),
		changebar.height(b),
		strings.join(texts, " | ", context.temp_allocator),
		allocator = allocator,
	)
	return {head = "ok 1", body = body}
}

// pointer_node uses the same pointer phases as the native window, including hit testing on release.
pointer_node :: proc(d: ^Driver, phase, args: string) -> Reply {
	widget, rest := split_word(args)
	key, valid := strconv.parse_u64(strings.trim_space(rest))
	if !valid || !popover.is_visible(d.popover) {
		return {err = "pointer needs a visible node"}
	}
	node, found := retained.find(&d.store, widget, key)
	if !found {
		return {err = "no painted node"}
	}
	x, y := node.rect.x + node.rect.w / 2, node.rect.y + node.rect.h / 2
	if phase == "pointer-down" {
		input.down(&d.store, x, y)
	} else {
		if msg, sends := input.up(&d.store, x, y); sends {
			popover.input(d.popover, msg)
		}
	}
	if retained.has_pending(&d.store) {
		want_frame(d)
	}
	return {head = "ok"}
}
