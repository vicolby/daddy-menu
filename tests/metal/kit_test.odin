#+build darwin
package metal_test

import "core:bytes"
import "core:fmt"
import "core:os"
import "core:testing"
import abi "../../shell/abi"
import "../../shell/atlas"
import "../../shell/images"
import "../../shell/kit"
import "../../shell/layout"
import "../../shell/lineedit"
import "../../shell/metal"
import "../../shell/retained"
import "../../shell/session"
import "../../shell/wire"
import "../treegen"

// The kit's reference images: each node of kit.SURFACE, each host state, and each core banner, in light and dark, at 1x and 2x.
// A scene is the tree the node is drawn from, laid out with Core Text in a WIDTH wide popover and painted through the
// retained store and the Metal painter, as the shell paints it.
// The error card is not a scene built here. Its images are the widget_tree the core sends for a build failure.

// ERROR_CARD_FRAME is that widget_tree, written by the core's build-failure path.
ERROR_CARD_FRAME :: #load("testdata/kit-host-error.frame")

// KIT_PICTURE is the picture of the image scene: a blue ground, a yellow disc, and a red left edge, 64 by 48.
KIT_PICTURE :: #load("../images/testdata/kit-source.png")

// KIT_WIDTH and KIT_HEIGHT are the canvas of a scene, wide enough that a card's text is not cut off.
KIT_WIDTH :: f32(240)
KIT_HEIGHT :: f32(120)

// Scene is a tree, and what the user did to it before the image: interact, if set, acts on the painted store, as a click
// or a key does, and the image is the frame after.
Scene :: struct {
	name:     string,
	tree:     []byte,
	interact: proc(s: ^retained.Store, widget: string),
}

// focus_second_field gives the field with key 3 the keyboard, with the caret inside its text and part of it selected.
focus_second_field :: proc(s: ^retained.Store, widget: string) {
	retained.focus_field(s, widget, 3)
	e := retained.focused_edit(s)
	for _ in 0 ..< 2 {
		lineedit.run_command(e, .Move_Left)
	}
	for _ in 0 ..< 3 {
		lineedit.run_command(e, .Select_Left)
	}
}

open_first_select :: proc(s: ^retained.Store, widget: string) {
	retained.open_menu(s, widget, 2)
}

// field_specs is a column of an empty field with a placeholder and a field with a value. Their keys are 2 and 3.
field_specs :: proc() -> []treegen.Spec {
	@(static) specs := [?]treegen.Spec {
		{key = 1, kind = .Column, parent = -1},
		{key = 2, kind = .Field, parent = 0, placeholder = "Name", handler = 1, payload = {1}},
		{key = 3, kind = .Field, parent = 0, text = "Hello world", placeholder = "Name", handler = 2, payload = {1}},
	}
	return specs[:]
}

// kit_scenes is the tree of every node, host state, and core banner. The tree is the caller's.
kit_scenes :: proc() -> (scenes: [dynamic]Scene) {
	Spec :: treegen.Spec
	for entry in kit.SURFACE {
		specs: []Spec
		switch entry.kind {
		case .Card:
			specs = {{key = 1, kind = .Card, parent = -1, text = "Card title"}, {key = 2, kind = .Text, parent = 0, text = "Body text"}}
		case .Badge:
			specs = {{key = 1, kind = .Column, parent = -1}, {key = 2, kind = .Badge, parent = 0, text = "Beta"}}
		case .Button:
			specs = {{key = 1, kind = .Column, parent = -1}, {key = 2, kind = .Button, parent = 0, text = "Run", handler = 1}}
		case .Progress:
			specs = {{key = 1, kind = .Column, parent = -1}, {key = 2, kind = .Progress, parent = 0, value = 0.6}}
		case .Status:
			specs = {
				{key = 1, kind = .Column, parent = -1},
				{key = 2, kind = .Status, parent = 0, state = u32(abi.Status_State.Ok), text = "Ok"},
				{key = 3, kind = .Status, parent = 0, state = u32(abi.Status_State.Unavailable), text = "Unavailable"},
				{key = 4, kind = .Status, parent = 0, state = u32(abi.Status_State.Sign_In_Required), text = "Sign in required"},
				{key = 5, kind = .Status, parent = 0, state = u32(abi.Status_State.Stale), text = "Stale"},
			}
		case .Icon_Button:
			specs = {
				{key = 1, kind = .Card, parent = -1, text = "Claude usage", time = "10:16"},
				{key = 2, kind = .Text, parent = 0, text = "Session 42% used"},
				{key = 3, kind = .Icon_Button, parent = 0, text = "Refresh", icon = u32(abi.Icon.Refresh), handler = 1},
			}
		case .Table:
			specs = {
				{key = 1, kind = .Card, parent = -1},
				{key = 2, kind = .Table, parent = 0, columns = {
					{align = .Start, overflow = .Truncate, width_kind = .Flex, width = 2},
					{align = .End, overflow = .Wrap, width_kind = .Fixed, width = 40},
					{align = .Center, overflow = .Wrap, width_kind = .Flex, width = 1},
				}},
				{key = 3, kind = .Table_Row, parent = 1, header = true},
				{key = 4, kind = .Text, parent = 2, text = "Plan"},
				{key = 5, kind = .Text, parent = 2, text = "Seats"},
				{key = 6, kind = .Text, parent = 2, text = "State"},
				{key = 7, kind = .Table_Row, parent = 1},
				{key = 8, kind = .Text, parent = 6, text = "Team workspace plan"},
				{key = 9, kind = .Text, parent = 6, text = "12"},
				{key = 10, kind = .Badge, parent = 6, text = "Active"},
				{key = 11, kind = .Table_Row, parent = 1},
				{key = 12, kind = .Text, parent = 10, text = "Solo"},
				{key = 13, kind = .Text, parent = 10, text = "1"},
				{key = 14, kind = .Status, parent = 10, state = u32(abi.Status_State.Stale), text = "Stale"},
			}
		case .Image:
			// One picture in each fit and mask, and one whose bytes are no picture, which draws its placeholder.
			specs = {
				{key = 1, kind = .Column, parent = -1},
				{key = 2, kind = .Row, parent = 0},
				{key = 3, kind = .Image, parent = 1, text = "Contained", image = KIT_PICTURE, fit = u32(abi.Image_Fit.Contain), mask = u32(abi.Image_Mask.None), width = 48, height = 48},
				{key = 4, kind = .Image, parent = 1, text = "Avatar", image = KIT_PICTURE, fit = u32(abi.Image_Fit.Cover), mask = u32(abi.Image_Mask.Circle), width = 48, height = 48},
				{key = 5, kind = .Image, parent = 1, text = "Stretched", image = KIT_PICTURE, fit = u32(abi.Image_Fit.Fill), mask = u32(abi.Image_Mask.Rounded), width = 48, height = 48},
				{key = 6, kind = .Image, parent = 1, text = "Broken", image = transmute([]byte)string("not a picture"), fit = u32(abi.Image_Fit.Cover), mask = u32(abi.Image_Mask.Rounded), width = 48, height = 48},
			}
		case .Field:
			specs = field_specs()
		case .Select:
			specs = {
				{key = 1, kind = .Column, parent = -1},
				{key = 2, kind = .Select, parent = 0, text = "Dark", options = {"Light", "Dark", "Auto"}, handler = 1, payload = {1}},
				{key = 3, kind = .Select, parent = 0, text = "A much longer choice than the select is wide enough to show", options = {"A much longer choice than the select is wide enough to show"}, handler = 2, payload = {1}},
			}
		case .Box, .Row, .Column, .Text, .Table_Row:
			unreachable()
		}
		append(&scenes, Scene{name = entry.name, tree = treegen.encode(specs)})
	}
	append(&scenes, Scene{name = "field-focused", tree = treegen.encode(field_specs()), interact = focus_second_field})
	append(&scenes, Scene{name = "select-open", tree = treegen.encode({
		{key = 1, kind = .Column, parent = -1},
		{key = 2, kind = .Select, parent = 0, text = "Dark", options = {"Light", "Dark", "Auto"}, handler = 1, payload = {1}},
	}), interact = open_first_select})
	append(&scenes, Scene{name = "select-over-control", tree = treegen.encode({
		{key = 1, kind = .Column, parent = -1},
		{key = 2, kind = .Select, parent = 0, text = "Dark", options = {"Light", "Dark", "Auto"}, handler = 1, payload = {1}},
		{key = 3, kind = .Field, parent = 0, text = "Underlying field", handler = 2, payload = {1}},
	}), interact = open_first_select})
	for state in kit.Host_State {
		append(&scenes, Scene{name = kit.HOST_STATE_NAMES[state], tree = kit.host_tree(state, "Widget")})
	}
	for banner in kit.Core_Banner {
		append(&scenes, Scene{name = kit.CORE_BANNER_NAMES[banner], tree = kit.banner_tree(banner, "the core stopped 8 times in a row")})
	}
	// A widget of the open change session carries its mark as a badge on its card.
	for label, name in ([?]string{kit.NOT_KEPT_NEW, kit.NOT_KEPT_EDITED}) {
		card := treegen.encode({{key = 1, kind = .Card, parent = -1, text = "Clock"}, {key = 2, kind = .Text, parent = 0, text = "12:00"}})
		defer delete(card)
		view, _ := abi.decode(card)
		defer abi.destroy(view)
		marked, _ := kit.marked_tree(view, label)
		append(&scenes, Scene{name = "not-kept-new" if name == 0 else "not-kept-edited", tree = marked})
	}
	return
}

destroy_scenes :: proc(scenes: [dynamic]Scene) {
	for s in scenes {
		delete(s.tree)
	}
	delete(scenes)
}

// kit_reference_name is the file a scene's image is kept in.
kit_reference_name :: proc(name: string, scale: int, appearance: metal.Appearance) -> string {
	return fmt.tprintf("kit-%s@%dx-%s.png", name, scale, "light" if appearance == .Light else "dark")
}

// apply_core_error_card stores the core's build-failure widget_tree through session.apply.
apply_core_error_card :: proc(s: ^retained.Store) -> bool {
	r: bytes.Reader
	msg, err := wire.read(bytes.reader_init(&r, transmute([]byte)string(ERROR_CARD_FRAME)))
	if err.kind != .None {
		return false
	}
	defer wire.destroy(msg)
	m, is_tree := msg.(wire.Widget_Tree)
	if !is_tree || !session.apply(s, msg) {
		return false
	}
	got, ok := retained.get(s, m.extension_id)
	return ok && bytes.equal(got, m.tree)
}

@(test)
the_core_error_card_matches_its_reference :: proc(t: ^testing.T) {
	text: atlas.Text
	if !text_engine(t, &text) {
		return
	}
	defer atlas.text_destroy(&text)
	for scale in 1 ..= 2 {
		for appearance in metal.Appearance {
			expect_error_card_reference(t, &text, scale, appearance)
		}
	}
}

expect_error_card_reference :: proc(t: ^testing.T, text: ^atlas.Text, scale: int, appearance: metal.Appearance) {
	p: metal.Painter
	if !testing.expect(t, metal.init(&p, KIT_WIDTH, KIT_HEIGHT, f32(scale), text), "no Metal device, or the shaders do not build") {
		return
	}
	defer metal.destroy(&p)
	metal.set_appearance(&p, appearance)
	store: retained.Store
	retained.init(&store, layout.core_text_measurer(&text.shaper.styles), KIT_WIDTH)
	defer retained.destroy(&store)
	retained.set_visible(&store, true)
	if !testing.expect(t, apply_core_error_card(&store), "the core's error card was not stored") {
		return
	}
	sum, ok := retained.summary(&store, "Widget")
	testing.expect(t, ok)
	testing.expect_value(t, sum.host, nil)
	testing.expect(t, retained.paint(&store, metal.painter(&p), f32(scale)))

	pixels := make([]byte, p.width * p.height * 4)
	defer delete(pixels)
	testing.expect(t, metal.read_pixels(&p, pixels))
	compare_reference(t, kit_reference_name("host-error", scale, appearance), pixels, p.width, p.height, TEXT_TOLERANCE, TEXT_OUTLIERS)
}

@(test)
every_kit_node_and_host_state_matches_its_reference :: proc(t: ^testing.T) {
	text: atlas.Text
	if !text_engine(t, &text) {
		return
	}
	defer atlas.text_destroy(&text)
	scenes := kit_scenes()
	defer destroy_scenes(scenes)
	for scene in scenes {
		for scale in 1 ..= 2 {
			for appearance in metal.Appearance {
				expect_kit_reference(t, &text, scene, scale, appearance)
			}
		}
	}
}

expect_kit_reference :: proc(t: ^testing.T, text: ^atlas.Text, scene: Scene, scale: int, appearance: metal.Appearance) {
	p: metal.Painter
	if !testing.expect(t, metal.init(&p, KIT_WIDTH, KIT_HEIGHT, f32(scale), text), "no Metal device, or the shaders do not build") {
		return
	}
	defer metal.destroy(&p)
	metal.set_appearance(&p, appearance)
	store: retained.Store
	retained.init(&store, layout.core_text_measurer(&text.shaper.styles), KIT_WIDTH)
	defer retained.destroy(&store)
	pictures: images.Cache
	images.init(&pictures, images.imageio_decoder())
	defer images.destroy(&pictures)
	retained.set_images(&store, &pictures)
	retained.set_visible(&store, true)
	result, err := retained.put(&store, scene.name, scene.tree)
	if !testing.expectf(t, result == .Stored, "%s: tree rejected: %v", scene.name, err) {
		return
	}
	testing.expectf(t, retained.paint(&store, metal.painter(&p), f32(scale)), "%s: nothing painted", scene.name)
	if scene.interact != nil {
		scene.interact(&store, scene.name)
		testing.expectf(t, retained.paint(&store, metal.painter(&p), f32(scale)), "%s: the interaction painted nothing", scene.name)
	}

	pixels := make([]byte, p.width * p.height * 4)
	defer delete(pixels)
	testing.expect(t, metal.read_pixels(&p, pixels))
	compare_reference(t, kit_reference_name(scene.name, scale, appearance), pixels, p.width, p.height, TEXT_TOLERANCE, TEXT_OUTLIERS)
}

@(test)
every_kit_node_has_a_reference_image_in_every_variant :: proc(t: ^testing.T) {
	scenes := kit_scenes()
	defer destroy_scenes(scenes)
	// A reference-less node fails here, so adding one to kit.SURFACE needs its images first.
	for entry in kit.SURFACE {
		found := false
		for scene in scenes {
			found |= scene.name == entry.name
		}
		testing.expectf(t, found, "kit node %q has no scene", entry.name)
	}
	for scene in scenes {
		for scale in 1 ..= 2 {
			for appearance in metal.Appearance {
				name := kit_reference_name(scene.name, scale, appearance)
				testing.expectf(t, os.exists(fmt.tprintf("%s%s", REFERENCE_DIR, name)), "missing reference %s", name)
			}
		}
	}
}

@(test)
the_kit_surface_covers_every_node_kind :: proc(t: ^testing.T) {
	for kind in abi.Node_Kind {
		listed := false
		for entry in kit.SURFACE {
			listed |= entry.kind == kind
		}
		for structural in kit.STRUCTURAL {
			listed |= structural == kind
		}
		testing.expectf(t, listed, "node kind %v is in neither kit.SURFACE nor kit.STRUCTURAL", kind)
	}
}

@(test)
menu_pixels_occlude_the_control_beneath_in_both_appearances_and_scales :: proc(t: ^testing.T) {
	text: atlas.Text
	if !text_engine(t, &text) {
		return
	}
	defer atlas.text_destroy(&text)
	for scale in 1 ..= 2 {
		for appearance in metal.Appearance {
			p: metal.Painter
			if !testing.expect(t, metal.init(&p, KIT_WIDTH, KIT_HEIGHT, f32(scale), &text)) {
				return
			}
			defer metal.destroy(&p)
			metal.set_appearance(&p, appearance)
			store: retained.Store
			retained.init(&store, layout.core_text_measurer(&text.shaper.styles), KIT_WIDTH)
			defer retained.destroy(&store)
			retained.set_visible(&store, true)
			before := make([]byte, p.width * p.height * 4)
			after := make([]byte, len(before))
			defer delete(before)
			defer delete(after)
			for label, pass in ([?]string{"WWWWWWWWWWWW", ""}) {
				encoded := treegen.encode({
					{key = 1, kind = .Column, parent = -1},
					{key = 2, kind = .Select, parent = 0, text = "Dark", options = {"Light", "Dark", "Auto"}, handler = 1},
					{key = 3, kind = .Field, parent = 0, text = label, handler = 2},
				})
				result, _ := retained.put(&store, "form", encoded)
				delete(encoded)
				testing.expect_value(t, result, retained.Put_Result.Stored)
				testing.expect(t, retained.paint(&store, metal.painter(&p), f32(scale)))
				testing.expect(t, retained.open_menu(&store, "form", 2))
				testing.expect(t, retained.paint(&store, metal.painter(&p), f32(scale)))
				testing.expect(t, metal.read_pixels(&p, before if pass == 0 else after))
			}
			top, top_ok := retained.menu_option_rect(&store, 0)
			bottom, bottom_ok := retained.menu_option_rect(&store, 2)
			field, field_ok := retained.find(&store, "form", 3)
			testing.expect(t, top_ok && bottom_ok && field_ok)
			// The option rows are the list's interior. Their overlap with the control is where a translucent plate
			// would show that control's label.
			plate := layout.Rect{top.x, top.y, top.w, bottom.y + bottom.h - top.y}
			x0 := int(max(plate.x, field.rect.x) * f32(scale))
			y0 := int(max(plate.y, field.rect.y) * f32(scale))
			x1 := int(min(plate.x + plate.w, field.rect.x + field.rect.w) * f32(scale))
			y1 := int(min(plate.y + plate.h, field.rect.y + field.rect.h) * f32(scale))
			testing.expect(t, x1 - x0 > 4 && y1 - y0 > 4, "the open list does not cover the control under it")
			occluded := true
			opaque := true
			for y in y0 ..< y1 {
				for x in x0 ..< x1 {
					occluded = occluded && pixel(before, p.width, x, y) == pixel(after, p.width, x, y)
					opaque = opaque && pixel(after, p.width, x, y)[3] == 255
				}
			}
			testing.expect(t, occluded)
			testing.expect(t, opaque)
			// The plate between rows reads as a neutral card: the card fill over the opaque menu surface, worked by
			// hand from the token table as premultiplied BGRA. Light is white at 0.6 over (0.96, 0.96, 0.97); dark is
			// white at 0.08 over (0.17, 0.17, 0.19). An accent underlay leaves blue far above red.
			plain := pixel(after, p.width, int((bottom.x + bottom.w - 4) * f32(scale)), int((bottom.y + bottom.h / 2) * f32(scale)))
			expect_near(t, plain, [4]u8{252, 251, 251, 255} if appearance == .Light else [4]u8{65, 60, 60, 255})
			testing.expectf(t, abs(int(plain[0]) - int(plain[2])) <= 8, "the open list is tinted: %v", plain)
		}
	}
}
