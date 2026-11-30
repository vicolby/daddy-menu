#+build darwin
package metal_test

import "core:fmt"
import "core:os"
import "core:testing"
import "../../shell/atlas"
import "../../shell/composer"
import "../../shell/layout"
import "../../shell/metal"
import "../../shell/retained"
import "../../shell/wire"

// The composer's reference images: the field and the status line in each state a person sees, in light and dark, at 1x
// and 2x. Each is painted as the retained store's top region through the Metal painter. The popover paints this same
// composer draw from the header, with the Keep/Undo bar under it when the bar has something to say.

COMPOSER_WIDTH :: f32(360)
COMPOSER_HEIGHT :: f32(64)

Composer_Scene :: struct {
	name: string,
	// setup puts the composer in the state the scene shows.
	setup: proc(c: ^composer.Composer),
}

composer_scenes := [?]Composer_Scene {
	{"composer-empty", proc(c: ^composer.Composer) {}},
	{"composer-focused", proc(c: ^composer.Composer) {
			composer.set_focused(c, true)
			composer.insert_text(c, "Add a clock widget")
		}},
	{"composer-selection", proc(c: ^composer.Composer) {
			composer.set_focused(c, true)
			composer.insert_text(c, "Add a clock widget")
			composer.run_command(c, .Move_Left)
			for _ in 0 ..< 5 {
				composer.run_command(c, .Select_Left)
			}
		}},
	{"composer-marked", proc(c: ^composer.Composer) {
			composer.set_focused(c, true)
			composer.insert_text(c, "Add a ")
			composer.set_marked_text(c, "とけい", {len("とけい"), len("とけい")})
		}},
	{"composer-overflow", proc(c: ^composer.Composer) {
			composer.set_focused(c, true)
			composer.insert_text(c, "Add a clock widget that shows the time in Tokyo, Berlin and New York with a small label under each")
		}},
	{"composer-sending", proc(c: ^composer.Composer) {
			composer.insert_text(c, "Add a clock widget")
			_ = composer.submit(c)
		}},
	{"composer-running", proc(c: ^composer.Composer) {
			composer.insert_text(c, "Add a clock widget")
			_ = composer.submit(c)
			composer.apply(c, wire.Turn_Status{state = wire.TURN_ACCEPTED})
			composer.apply(c, wire.Turn_Status{state = wire.TURN_WORKING, detail = "Editing clock/view/main.go"})
		}},
	{"composer-stopping", proc(c: ^composer.Composer) {
			composer.insert_text(c, "Add a clock widget")
			_ = composer.submit(c)
			_ = composer.stop(c)
		}},
	{"composer-stopped", proc(c: ^composer.Composer) {
			composer.insert_text(c, "Add a clock widget")
			_ = composer.submit(c)
			composer.apply(c, wire.Turn_Result{outcome = wire.OUTCOME_STOPPED})
		}},
	{"composer-capped", proc(c: ^composer.Composer) {
			composer.set_focused(c, true)
			composer.insert_text(c, "Show several clocks:\nTokyo\nBerlin\nNew York\nLondon\nParis\nManila\nSydney")
		}},
	{"composer-changed", proc(c: ^composer.Composer) {
			composer.set_focused(c, true)
			composer.insert_text(c, "Add a clock widget")
			_ = composer.submit(c)
			changes := [?]wire.Change_Entry{{surface = wire.SURFACE_EXTENSION, name = "clock", kind = wire.CHANGE_CREATED}}
			composer.apply(c, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED, changes = changes[:]})
		}},
	{"composer-nothing", proc(c: ^composer.Composer) {
			composer.insert_text(c, "Add a clock widget")
			_ = composer.submit(c)
			composer.apply(c, wire.Turn_Result{outcome = wire.OUTCOME_CHANGED_NOTHING})
		}},
	{"composer-failed", proc(c: ^composer.Composer) {
			composer.insert_text(c, "Add a clock widget")
			_ = composer.submit(c)
			composer.apply(c, wire.Turn_Result{outcome = wire.OUTCOME_FAILED, detail = "the agent failed: Claude Code is not signed in"})
		}},
	{"composer-not-started", proc(c: ^composer.Composer) {
			composer.insert_text(c, "Add a clock widget")
			_ = composer.submit(c)
			composer.apply(c, wire.Turn_Status{state = wire.TURN_REJECTED, detail = "keep or undo the last turn's changes first"})
		}},
}

composer_reference_name :: proc(name: string, scale: int, appearance: metal.Appearance) -> string {
	return fmt.tprintf("%s@%dx-%s.png", name, scale, "light" if appearance == .Light else "dark")
}

@(test)
every_composer_state_matches_its_reference :: proc(t: ^testing.T) {
	text: atlas.Text
	if !text_engine(t, &text) {
		return
	}
	defer atlas.text_destroy(&text)
	for scene in composer_scenes {
		for scale in 1 ..= 2 {
			for appearance in metal.Appearance {
				expect_composer_reference(t, &text, scene, scale, appearance)
			}
		}
	}
}

expect_composer_reference :: proc(t: ^testing.T, text: ^atlas.Text, scene: Composer_Scene, scale: int, appearance: metal.Appearance) {
	measurer := layout.core_text_measurer(&text.shaper.styles)
	store: retained.Store
	retained.init(&store, measurer, COMPOSER_WIDTH)
	defer retained.destroy(&store)
	retained.set_visible(&store, true)

	c: composer.Composer
	composer.init(&c, {
		data = &store,
		send = proc(_: rawptr, _: string) -> bool { return true },
		stop = proc(_: rawptr) -> bool { return true },
	})
	defer composer.destroy(&c)
	composer.set_measurer(&c, measurer)
	retained.set_top(&store, {
		data = &c,
		height = proc(data: rawptr, width: f32) -> f32 {
			return composer.height((^composer.Composer)(data), width)
		},
		emit = composer.emit_region,
	})
	scene.setup(&c)
	p: metal.Painter
	if !testing.expect(t, metal.init(&p, COMPOSER_WIDTH, max(COMPOSER_HEIGHT, composer.height(&c, COMPOSER_WIDTH)), f32(scale), text), "no Metal device, or the shaders do not build") {
		return
	}
	defer metal.destroy(&p)
	metal.set_appearance(&p, appearance)

	testing.expectf(t, retained.paint(&store, metal.painter(&p), f32(scale)), "%s: nothing painted", scene.name)

	pixels := make([]byte, p.width * p.height * 4)
	defer delete(pixels)
	testing.expect(t, metal.read_pixels(&p, pixels))
	compare_reference(t, composer_reference_name(scene.name, scale, appearance), pixels, p.width, p.height, TEXT_TOLERANCE, TEXT_OUTLIERS)
}

@(test)
every_composer_state_has_a_reference_image_in_every_variant :: proc(t: ^testing.T) {
	for scene in composer_scenes {
		for scale in 1 ..= 2 {
			for appearance in metal.Appearance {
				name := composer_reference_name(scene.name, scale, appearance)
				testing.expectf(t, os.exists(fmt.tprintf("%s%s", REFERENCE_DIR, name)), "missing reference %s", name)
			}
		}
	}
}
