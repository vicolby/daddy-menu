#+build darwin
package metal_test

import "base:intrinsics"
import "core:slice"
import NS "core:sys/darwin/Foundation"
import ObjC "core:sys/darwin/ObjectiveC"
import "core:testing"
import MTL "vendor:darwin/Metal"
import CA "vendor:darwin/QuartzCore"
import "../../shell/draw"
import "../../shell/layout"
import "../../shell/metal"

Drawable_Source :: struct {
	drawable: ^CA.MetalDrawable,
	requests: int,
}

scripted_next_drawable :: proc "c" (layer: ObjC.id, _: ObjC.SEL) -> ^CA.MetalDrawable {
	source_ptr: rawptr
	ObjC.object_getInstanceVariable(layer, "source", &source_ptr)
	source := (^Drawable_Source)(source_ptr)
	source.requests += 1
	return source.drawable
}

scripted_layer :: proc(source: ^Drawable_Source) -> ^CA.MetalLayer {
	cls := ObjC.objc_lookUpClass("DMTestMetalLayer")
	if cls == nil {
		cls = ObjC.objc_allocateClassPair(ObjC.objc_lookUpClass("CAMetalLayer"), "DMTestMetalLayer", 0)
		assert(bool(ObjC.class_addIvar(cls, "source", size_of(rawptr), 3, "^v")))
		assert(bool(ObjC.class_addMethod(cls, ObjC.sel_registerName("nextDrawable"), auto_cast scripted_next_drawable, "@@:")))
		ObjC.objc_registerClassPair(cls)
	}
	layer := intrinsics.objc_send(^CA.MetalLayer, (^NS.Object)(cls), "new")
	ObjC.object_setInstanceVariable(auto_cast layer, "source", source)
	return layer
}

@(test)
presentation_retries_and_copies_the_whole_canvas_to_each_drawable :: proc(t: ^testing.T) {
	NS.scoped_autoreleasepool()
	p, ok := make_painter(t, 2)
	if !ok {
		return
	}
	defer metal.destroy(&p)
	source: Drawable_Source
	layer := scripted_layer(&source)
	defer layer->release()
	link: Fake_Link
	metal.attach(&p, layer, fake_link(&link))
	metal.set_visible(&p, true)
	list: draw.Draw_List
	defer draw.destroy(&list)
	append(&list.damage, layout.Rect{0, 0, WIDTH, HEIGHT})
	append(&list.ops, draw.Quad{rect = {0, 0, WIDTH, HEIGHT}, fill = .Button})
	metal.paint(&p, list)
	metal.on_display_link(&p)
	metal.on_display_link(&p)
	testing.expect_value(t, source.requests, 2)
	testing.expect_value(t, link.starts, 1)
	testing.expect_value(t, link.stops, 0)
	testing.expect_value(t, p.counters.presents, 0)
	testing.expect(t, metal.is_link_running(&p))

	next := cast(proc "c" (^CA.MetalLayer, ObjC.SEL) -> ^CA.MetalDrawable)ObjC.class_getMethodImplementation(ObjC.objc_lookUpClass("CAMetalLayer"), ObjC.sel_registerName("nextDrawable"))
	first := next(layer, ObjC.sel_registerName("nextDrawable"))
	second := next(layer, ObjC.sel_registerName("nextDrawable"))
	if !testing.expect(t, first != nil && second != nil, "cannot acquire two Metal drawables") {
		return
	}
	testing.expect(t, first->texture() != second->texture())
	expected := make([]byte, p.width * p.height * 4)
	actual := make([]byte, len(expected))
	defer delete(expected)
	defer delete(actual)
	for drawable, i in ([2]^CA.MetalDrawable{first, second}) {
		if i == 1 {
			draw.clear(&list)
			append(&list.damage, layout.Rect{10, 10, 20, 20})
			append(&list.ops, draw.Quad{rect = {10, 10, 20, 20}, fill = .Status_Ok})
			metal.paint(&p, list)
		}
		testing.expect(t, metal.read_pixels(&p, expected))
		command := p.queue->commandBuffer()
		pass := MTL.RenderPassDescriptor.renderPassDescriptor()
		color := pass->colorAttachments()->object(0)
		color->setTexture(drawable->texture())
		color->setLoadAction(.Clear)
		color->setClearColor({1, 0, 0, 1})
		color->setStoreAction(.Store)
		encoder := command->renderCommandEncoderWithDescriptor(pass)
		encoder->endEncoding()
		command->commit()
		source.drawable = drawable
		metal.on_display_link(&p)
		testing.expect(t, !metal.is_link_running(&p))
		testing.expect_value(t, p.counters.presents, i + 1)
		testing.expect_value(t, link.stops, i + 1)
		command = p.queue->commandBuffer()
		blit := command->blitCommandEncoder()
		blit->copyFromTexture(drawable->texture(), 0, 0, {}, {NS.UInteger(p.width), NS.UInteger(p.height), 1}, p.canvas, 0, 0, {})
		blit->endEncoding()
		command->commit()
		testing.expect(t, metal.read_pixels(&p, actual))
		testing.expect(t, slice.equal(expected, actual), "drawable differs from the complete canvas")
	}
	requests := source.requests
	metal.on_display_link(&p)
	testing.expect_value(t, source.requests, requests)
	metal.paint(&p, list)
	metal.resize(&p, WIDTH / 2, HEIGHT / 2, 1)
	testing.expect(t, !metal.is_link_running(&p))
	metal.on_display_link(&p)
	testing.expect_value(t, source.requests, requests)
}
