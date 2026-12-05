#+build darwin
package metal_test

import "core:fmt"
import "core:os"
import "core:testing"
import "../../shell/atlas"
import "../../shell/changebar"
import "../../shell/composer"
import "../../shell/header"
import "../../shell/layout"
import "../../shell/metal"
import "../../shell/retained"
import "../../shell/wire"

// The Keep/Undo bar's reference images: the bar under the composer in each state a person sees, in light and dark, at 1x
// and 2x. Each is painted through the retained store's top region, the header, and the Metal painter, as the popover paints it.

BAR_SCENE_WIDTH :: f32(360)
BAR_SCENE_HEIGHT :: f32(180)

Bar_Scene :: struct {
	name:  string,
	// setup puts the bar in the state the scene shows.
	setup: proc(b: ^changebar.Bar),
}

created_clock :: proc() -> wire.Turn_Result {
	@(static) changes := [?]wire.Change_Entry{{surface = wire.SURFACE_EXTENSION, name = "clock", title = "Clock", kind = wire.CHANGE_CREATED}}
	return wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, changes = changes[:], can_keep = true, can_undo = true}
}

bar_scenes := [?]Bar_Scene {
	{"changebar-created", proc(b: ^changebar.Bar) {
			changebar.apply(b, created_clock())
		}},
	{"changebar-mixed", proc(b: ^changebar.Bar) {
			@(static) changes := [?]wire.Change_Entry {
				{surface = wire.SURFACE_EXTENSION, name = "clock", title = "Clock", kind = wire.CHANGE_CREATED},
				{surface = wire.SURFACE_EXTENSION, name = "weather", kind = wire.CHANGE_CREATED},
				{surface = wire.SURFACE_EXTENSION, name = "notes", kind = wire.CHANGE_UPDATED},
				{surface = wire.SURFACE_LAYOUT, name = "layout.toml", kind = wire.CHANGE_UPDATED},
				{surface = wire.SURFACE_EXTENSION, name = "starter", kind = wire.CHANGE_REMOVED},
			}
			changebar.apply(b, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, changes = changes[:], can_keep = true, can_undo = true})
		}},
	{"changebar-failed", proc(b: ^changebar.Bar) {
			result := created_clock()
			result.outcome = wire.OUTCOME_FAILED
			result.detail = "the agent failed"
			changebar.apply(b, result)
		}},
	{"changebar-unreadable", proc(b: ^changebar.Bar) {
			changebar.apply(b, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = "could not read the changes", can_keep = true, can_undo = true})
		}},
	{"changebar-acting", proc(b: ^changebar.Bar) {
			changebar.apply(b, created_clock())
			_ = changebar.press(b, .Undo)
		}},
	{"changebar-refused", proc(b: ^changebar.Bar) {
			changebar.apply(b, created_clock())
			_ = changebar.press(b, .Undo)
			changebar.apply(b, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = false, open = true, detail = "HEAD moved since the turn began"})
		}},
	{"changebar-kept", proc(b: ^changebar.Bar) {
			changebar.apply(b, created_clock())
			_ = changebar.press(b, .Keep)
			changebar.apply(b, wire.Change_Action_Result{action = wire.ACTION_KEEP, ok = true})
		}},
	{"changebar-undone", proc(b: ^changebar.Bar) {
			changebar.apply(b, created_clock())
			_ = changebar.press(b, .Undo)
			changebar.apply(b, wire.Change_Action_Result{action = wire.ACTION_UNDO, ok = true})
		}},
}

bar_reference_name :: proc(name: string, scale: int, appearance: metal.Appearance) -> string {
	return fmt.tprintf("%s@%dx-%s.png", name, scale, "light" if appearance == .Light else "dark")
}

@(test)
every_changebar_state_matches_its_reference :: proc(t: ^testing.T) {
	text: atlas.Text
	if !text_engine(t, &text) {
		return
	}
	defer atlas.text_destroy(&text)
	for scene in bar_scenes {
		for scale in 1 ..= 2 {
			for appearance in metal.Appearance {
				expect_bar_reference(t, &text, scene, scale, appearance)
			}
		}
	}
}

expect_bar_reference :: proc(t: ^testing.T, text: ^atlas.Text, scene: Bar_Scene, scale: int, appearance: metal.Appearance) {
	p: metal.Painter
	if !testing.expect(t, metal.init(&p, BAR_SCENE_WIDTH, BAR_SCENE_HEIGHT, f32(scale), text), "no Metal device, or the shaders do not build") {
		return
	}
	defer metal.destroy(&p)
	metal.set_appearance(&p, appearance)
	measurer := layout.core_text_measurer(&text.shaper.styles)
	store: retained.Store
	retained.init(&store, measurer, BAR_SCENE_WIDTH)
	defer retained.destroy(&store)
	retained.set_visible(&store, true)

	c: composer.Composer
	composer.init(&c, {data = &store, send = proc(_: rawptr, _: string) -> bool {
			return true
		}})
	defer composer.destroy(&c)
	composer.set_measurer(&c, measurer)
	b: changebar.Bar
	changebar.init(&b, {data = &store, send = proc(_: rawptr, _: u8) -> bool {
			return true
		}})
	defer changebar.destroy(&b)
	changebar.set_measurer(&b, measurer)
	h := header.Header{&c, &b}
	retained.set_top(&store, header.top(&h))
	scene.setup(&b)
	testing.expectf(t, retained.paint(&store, metal.painter(&p), f32(scale)), "%s: nothing painted", scene.name)

	pixels := make([]byte, p.width * p.height * 4)
	defer delete(pixels)
	testing.expect(t, metal.read_pixels(&p, pixels))
	compare_reference(t, bar_reference_name(scene.name, scale, appearance), pixels, p.width, p.height, TEXT_TOLERANCE, TEXT_OUTLIERS)
}

@(test)
every_changebar_state_has_a_reference_image_in_every_variant :: proc(t: ^testing.T) {
	for scene in bar_scenes {
		for scale in 1 ..= 2 {
			for appearance in metal.Appearance {
				name := bar_reference_name(scene.name, scale, appearance)
				testing.expectf(t, os.exists(fmt.tprintf("%s%s", REFERENCE_DIR, name)), "missing reference %s", name)
			}
		}
	}
}
