// Package testdriver is a development and test entrypoint, compiled only into dev builds.
// It drives the popover in place of the platform layer, through the same show, hide, and visibility inputs, so it needs no window server.
// Commands arrive one per line on stdin and each is answered on stdout with "ok" or "error: <why>".
package testdriver

import "core:bufio"
import "core:fmt"
import "core:os"
import "core:strings"
import "../popover"

// window is a popover window that has no pixels and does at once what it is asked.
window :: proc(p: ^popover.Popover) -> popover.Window {
	return {
		data = p,
		show = proc(data: rawptr) {
			popover.visibility_changed((^popover.Popover)(data), true)
		},
		hide = proc(data: rawptr) {
			popover.visibility_changed((^popover.Popover)(data), false)
		},
		size = proc(_: rawptr) -> (width, height, scale: f64) {
			return 360, 480, 1
		},
		request_frame = proc(_: rawptr) {},
	}
}

// run answers commands until stdin closes.
run :: proc(p: ^popover.Popover) {
	scanner: bufio.Scanner
	bufio.scanner_init(&scanner, os.to_stream(os.stdin))
	defer bufio.scanner_destroy(&scanner)
	for bufio.scanner_scan(&scanner) {
		switch command := strings.trim_space(bufio.scanner_text(&scanner)); command {
		case "open-popover":
			popover.open(p)
			fmt.println("ok")
		case "close-popover":
			popover.close(p)
			fmt.println("ok")
		case:
			fmt.printfln("error: unknown command %q", command)
		}
	}
}
