package draw

import "core:strings"
import "../layout"

// Recorded is a draw list a Recording_Painter kept. Its strings and paths are its own.
Recorded :: struct {
	list:  Draw_List,
	texts: [dynamic]string,
	paths: [dynamic][]Point,
}

// Recording_Painter is the test adapter of the seam: it paints nothing and keeps the last draw list and counts.
Recording_Painter :: struct {
	last:   Recorded,
	frames: int,
	ops:    int,
}

recording_painter :: proc(r: ^Recording_Painter) -> Painter {
	return Painter {
		data = r,
		paint = proc(data: rawptr, list: Draw_List) {
			record((^Recording_Painter)(data), list)
		},
	}
}

// record keeps a deep copy of list as the last draw list.
record :: proc(r: ^Recording_Painter, list: Draw_List) {
	forget(&r.last)
	r.frames += 1
	r.ops += len(list.ops)
	r.last.list.damage = make([dynamic]layout.Rect, 0, len(list.damage))
	append(&r.last.list.damage, ..list.damage[:])
	r.last.list.ops = make([dynamic]Op, 0, len(list.ops))
	for op in list.ops {
		switch o in op {
		case Glyph_Run:
			dup := o
			dup.text = strings.clone(o.text)
			append(&r.last.texts, dup.text)
			append(&r.last.list.ops, dup)
		case Path:
			dup := o
			dup.points = make([]Point, len(o.points))
			for p, i in o.points {
				dup.points[i] = p
			}
			append(&r.last.paths, dup.points)
			append(&r.last.list.ops, dup)
		case Quad, Image:
			append(&r.last.list.ops, op)
		}
	}
}

forget :: proc(r: ^Recorded) {
	for s in r.texts {
		delete(s)
	}
	for p in r.paths {
		delete(p)
	}
	delete(r.texts)
	delete(r.paths)
	destroy(&r.list)
	r^ = {}
}

// destroy_recording frees everything the painter kept.
destroy_recording :: proc(r: ^Recording_Painter) {
	forget(&r.last)
}
