#+build darwin
// Package metal is the Metal adapter of the draw-list seam: a draw.Painter that draws quads, with rounded corners,
// borders, and clip rectangles, and glyph runs, at the window's backing scale. Callers hand it draw lists and never see Metal.
//
// The painter keeps a canvas texture of the whole window, so a frame encodes only its damage: one scissored pass per
// damage rect, which clears the rect and redraws the quads and glyphs that touch it. A painter attached to a layer then presents
// the canvas from a display link that runs only while a frame waits, and draws nothing while the
// window is hidden.
//
// Glyph runs are drawn from the text engine the painter is given, which outlives it: the engine's atlas holds the CPU
// bitmaps and the painter only mirrors them into textures, so a painter made when the popover reopens uploads
// what the atlas already holds and rasterizes nothing. Without a text engine, glyph runs are skipped, as are paths.
//
// An image is drawn from a mipmapped texture the painter makes the first time it sees the image's id, from the bitmap
// the draw list carries, so a bitmap the shell keeps decoded is uploaded once. The textures are bounded by
// IMAGE_TEXTURE_BUDGET: a texture the frame does not use is dropped, least recently used first, when a new one needs the
// room, and a picture that would not fit beside the frame's other pictures is skipped and counted.
package metal

import "core:math"
import "core:slice"
import MTL "vendor:darwin/Metal"
import CA "vendor:darwin/QuartzCore"
import NS "core:sys/darwin/Foundation"
import "../atlas"
import "../draw"
import "../images"
import "../layout"

PIXEL_FORMAT :: MTL.PixelFormat.BGRA8Unorm

// IMAGE_TEXTURE_BUDGET is the most memory, in bytes, the painter keeps in image textures. The shell keeps at most
// images.MAX_BYTES of decoded bitmaps for a frame, and a mip chain adds a third to a bitmap, so the budget holds all of
// them with room for the pictures of the frame before.
IMAGE_TEXTURE_BUDGET :: images.MAX_BYTES + images.MAX_BYTES / 2

// Display_Link is the platform's frame clock. start asks for on_display_link on every display refresh until stop.
Display_Link :: struct {
	data:  rawptr,
	start: proc(data: rawptr),
	stop:  proc(data: rawptr),
}

// Counters is what the painter did, for tests.
Counters :: struct {
	// frames is draw lists encoded. passes is scissored passes, one per damage rect, and pixels is their total area.
	frames:       int,
	passes:       int,
	pixels:       int,
	// quads is quad draws, glyphs is glyph draws, and images is image draws. skipped is glyph runs without a text
	// engine, paths, and images left undrawn: a bitmap that does not match its size, or one that does not fit the
	// texture budget.
	quads:        int,
	glyphs:       int,
	images:       int,
	skipped:      int,
	// image_textures is the textures made for images, and image_evictions the ones dropped to stay in the budget.
	image_textures: int,
	image_evictions: int,
	// uploads is atlas regions copied into page textures, and page_textures is the textures made.
	uploads:      int,
	page_textures: int,
	// hidden is draw lists dropped because no window was visible.
	hidden:       int,
	presents:     int,
	link_starts:  int,
	link_stops:   int,
}

// Instance is one quad as the shader reads it, in backing pixels.
@(private)
Instance :: struct {
	rect:         [4]f32,
	clip:         [4]f32,
	fill:         [4]f32,
	border_color: [4]f32,
	radius:       f32,
	border:       f32,
	pad:          [2]f32,
}

// Glyph_Instance is one glyph as the shader reads it: its rect in backing pixels, its atlas rect, and the text color.
@(private)
Glyph_Instance :: struct {
	rect:  [4]f32,
	uv:    [4]f32,
	color: [4]f32,
}

// Image_Instance is one image as the shader reads it, in backing pixels: the box that shows it, the rect its bitmap is
// stretched over, the clip, and the radius of the box's corners.
@(private)
Image_Instance :: struct {
	box:    [4]f32,
	dest:   [4]f32,
	clip:   [4]f32,
	radius: f32,
	pad:    [3]f32,
}

// Image_Texture is the texture of one picture, and the frame that last drew it.
@(private)
Image_Texture :: struct {
	texture: ^MTL.Texture,
	bytes:   int,
	used:    u64,
}

// Kind is what an Item draws.
@(private)
Kind :: enum u8 {
	Quad,
	Glyph,
	Image,
}

// Item is one draw of a frame, so text, shapes, and pictures interleave in paint order. page is the atlas page a glyph
// reads, and texture the texture an image samples.
@(private)
Item :: struct {
	kind:    Kind,
	index:   int,
	page:    atlas.Page_Id,
	texture: ^MTL.Texture,
}

// Bound is which instance buffer a pass has bound.
@(private)
Bound :: enum u8 {
	None,
	Quads,
	Glyphs,
	Images,
}

Painter :: struct {
	// text is the shared text engine, or nil when the painter draws no text. appearance picks every color.
	text:          ^atlas.Text,
	appearance:    Appearance,
	glyph_pipelines: [atlas.Page_Kind]^MTL.RenderPipelineState,
	// page_textures mirrors the atlas pages, in the same order.
	page_textures: [atlas.Page_Kind][dynamic]^MTL.Texture,
	// last is the newest command buffer, which must finish before a page texture is written.
	last:          ^MTL.CommandBuffer,
	glyph_instances: [dynamic]Glyph_Instance,
	image_instances: [dynamic]Image_Instance,
	// image_textures holds a texture for each picture drawn lately, by the id of the bytes it came from, and image_bytes
	// is their size in memory. frame counts the lists built, and fresh is the textures made for this one, whose smaller
	// levels are still to be filled in.
	image_textures: map[u64]Image_Texture,
	image_bytes:   int,
	frame:         u64,
	fresh:         [dynamic]^MTL.Texture,
	items:         [dynamic]Item,
	placed:        [dynamic]atlas.Placed,
	changes:       [dynamic]atlas.Change,

	device:        ^MTL.Device,
	queue:         ^MTL.CommandQueue,
	quad_pipeline: ^MTL.RenderPipelineState,
	clear_pipeline: ^MTL.RenderPipelineState,
	image_pipeline: ^MTL.RenderPipelineState,
	canvas:        ^MTL.Texture,
	// width and height are the canvas size in backing pixels.
	width, height: int,
	scale:         f32,
	counters:      Counters,

	layer:         ^CA.MetalLayer,
	link:          Display_Link,
	attached:      bool,
	visible:       bool,
	link_running:  bool,
	presenting:    bool,
	instances:     [dynamic]Instance,
}

// init makes a painter for a window of width by height points at scale backing pixels per point. It paints into its own
// canvas and has nothing attached, so it is always visible and presents nowhere; read_pixels reads the canvas back.
// text is the text engine to draw glyph runs with, kept by the caller until the painter is destroyed.
// It reports false when there is no Metal device or the shaders do not build.
init :: proc(p: ^Painter, width, height: f32, scale: f32, text: ^atlas.Text = nil) -> bool {
	p^ = Painter {
		device  = MTL.CreateSystemDefaultDevice(),
		visible = true,
		text    = text,
	}
	if p.device == nil {
		return false
	}
	p.queue = p.device->newCommandQueue()
	options := MTL.CompileOptions.alloc()->init()
	defer options->release()
	library, err := p.device->newLibraryWithSource(NS.AT(SHADER), options)
	if err != nil {
		destroy(p)
		return false
	}
	defer library->release()
	p.quad_pipeline = make_pipeline(p, library, NS.AT("quad_fragment"), true)
	p.clear_pipeline = make_pipeline(p, library, NS.AT("clear_fragment"), false)
	p.glyph_pipelines[.Coverage] = make_pipeline(p, library, NS.AT("glyph_coverage_fragment"), true, NS.AT("glyph_vertex"))
	p.glyph_pipelines[.Color] = make_pipeline(p, library, NS.AT("glyph_color_fragment"), true, NS.AT("glyph_vertex"))
	p.image_pipeline = make_pipeline(p, library, NS.AT("image_fragment"), true, NS.AT("image_vertex"))
	if p.queue == nil || p.quad_pipeline == nil || p.clear_pipeline == nil || p.image_pipeline == nil {
		destroy(p)
		return false
	}
	for pipeline in p.glyph_pipelines {
		if pipeline == nil {
			destroy(p)
			return false
		}
	}
	resize(p, width, height, scale)
	return p.canvas != nil
}

destroy :: proc(p: ^Painter) {
	if p.canvas != nil {
		p.canvas->release()
	}
	if p.quad_pipeline != nil {
		p.quad_pipeline->release()
	}
	if p.clear_pipeline != nil {
		p.clear_pipeline->release()
	}
	if p.image_pipeline != nil {
		p.image_pipeline->release()
	}
	for _, entry in p.image_textures {
		entry.texture->release()
	}
	delete(p.image_textures)
	delete(p.fresh)
	delete(p.image_instances)
	for pipeline in p.glyph_pipelines {
		if pipeline != nil {
			pipeline->release()
		}
	}
	for textures in p.page_textures {
		for texture in textures {
			texture->release()
		}
		delete(textures)
	}
	if p.last != nil {
		p.last->release()
	}
	if p.queue != nil {
		p.queue->release()
	}
	delete(p.instances)
	delete(p.glyph_instances)
	delete(p.items)
	delete(p.placed)
	delete(p.changes)
	p^ = {}
}

// painter is p as the draw-list seam's Painter.
painter :: proc(p: ^Painter) -> draw.Painter {
	return draw.Painter {
		data = p,
		paint = proc(data: rawptr, list: draw.Draw_List) {
			paint(cast(^Painter)data, list)
		},
	}
}

// resize gives the window a new size in points or a new backing scale. The canvas starts empty, so the caller repaints
// the whole window next.
resize :: proc(p: ^Painter, width, height: f32, scale: f32) {
	NS.scoped_autoreleasepool()
	if p.canvas != nil {
		p.canvas->release()
		p.canvas = nil
	}
	p.scale = scale
	p.width = max(int(math.ceil(width * scale)), 1)
	p.height = max(int(math.ceil(height * scale)), 1)
	descriptor := MTL.TextureDescriptor.texture2DDescriptorWithPixelFormat(PIXEL_FORMAT, NS.UInteger(p.width), NS.UInteger(p.height), false)
	descriptor->setUsage({.RenderTarget, .ShaderRead})
	descriptor->setStorageMode(.Shared if p.device->hasUnifiedMemory() else .Managed)
	p.canvas = p.device->newTextureWithDescriptor(descriptor)
	if p.canvas != nil {
		command := p.queue->commandBuffer()
		pass := MTL.RenderPassDescriptor.renderPassDescriptor()
		color := pass->colorAttachments()->object(0)
		color->setTexture(p.canvas)
		color->setLoadAction(.Clear)
		color->setClearColor({0, 0, 0, 0})
		color->setStoreAction(.Store)
		encoder := command->renderCommandEncoderWithDescriptor(pass)
		encoder->endEncoding()
		command->commit()
	}
	p.presenting = false
	stop_link(p)
	if p.attached {
		p.layer->setDrawableSize({NS.Float(p.width), NS.Float(p.height)})
	}
}

// set_appearance switches every color. The caller repaints the window, since the pixels already drawn keep the old ones.
set_appearance :: proc(p: ^Painter, appearance: Appearance) {
	p.appearance = appearance
}

// attach makes p present into layer, whose frames link clocks. The layer is shown only while visible.
// Every attached painter starts hidden.
attach :: proc(p: ^Painter, layer: ^CA.MetalLayer, link: Display_Link) {
	p.layer, p.link, p.attached, p.visible = layer, link, true, false
	layer->setDevice(p.device)
	layer->setPixelFormat(PIXEL_FORMAT)
	// The canvas is blitted into each drawable, which a framebuffer-only layer forbids.
	layer->setFramebufferOnly(false)
	layer->setOpaque(false)
	layer->setDrawableSize({NS.Float(p.width), NS.Float(p.height)})
}

// set_visible says whether any window is visible. A hidden painter draws nothing and its display link stops.
set_visible :: proc(p: ^Painter, visible: bool) {
	if !p.attached || p.visible == visible {
		return
	}
	p.visible = visible
	if !visible {
		p.presenting = false
		stop_link(p)
	}
}

// link_running is whether the display link is asking for frames.
is_link_running :: proc(p: ^Painter) -> bool {
	return p.link_running
}

// on_display_link is the display link's tick: it shows what the canvas holds in the layer, then stops the link, so a
// link runs only while a frame waits. Call it on the thread that owns the layer.
on_display_link :: proc(p: ^Painter) {
	if !p.attached || !p.visible || !p.presenting {
		p.presenting = false
		stop_link(p)
		return
	}
	if !present(p) {
		return
	}
	p.presenting = false
	stop_link(p)
}

@(private)
start_link :: proc(p: ^Painter) {
	if p.link_running {
		return
	}
	p.link_running = true
	p.counters.link_starts += 1
	p.link.start(p.link.data)
}

@(private)
stop_link :: proc(p: ^Painter) {
	if !p.link_running {
		return
	}
	p.link_running = false
	p.counters.link_stops += 1
	p.link.stop(p.link.data)
}

// paint encodes the damage of list into the canvas and, when attached, asks the display link to show it.
// Everything outside the damage keeps its pixels.
paint :: proc(p: ^Painter, list: draw.Draw_List) {
	if p.attached && !p.visible {
		p.counters.hidden += 1
		return
	}
	scissors := scissor_rects(p, list.damage[:])
	defer delete(scissors)
	if len(scissors) == 0 {
		return
	}
	NS.scoped_autoreleasepool()
	build_instances(p, list)
	sync_pages(p)

	command := p.queue->commandBuffer()
	if len(p.fresh) > 0 {
		// A texture's smaller levels are made from its first, on the GPU, before any pass samples it.
		blit := command->blitCommandEncoder()
		for texture in p.fresh {
			blit->generateMipmapsForTexture(texture)
		}
		blit->endEncoding()
	}
	pass := MTL.RenderPassDescriptor.renderPassDescriptor()
	color := pass->colorAttachments()->object(0)
	color->setTexture(p.canvas)
	color->setLoadAction(.Load)
	color->setStoreAction(.Store)
	encoder := command->renderCommandEncoderWithDescriptor(pass)
	viewport := [2]f32{f32(p.width), f32(p.height)}
	whole := Instance {
		rect = {0, 0, viewport.x, viewport.y},
		clip = {0, 0, viewport.x, viewport.y},
	}
	encoder->setVertexBytes(&viewport, size_of(viewport), 1)
	buffer, glyph_buffer, image_buffer: ^MTL.Buffer
	if len(p.instances) > 0 {
		buffer = p.device->newBufferWithBytes(slice.to_bytes(p.instances[:]), {})
	}
	if len(p.glyph_instances) > 0 {
		glyph_buffer = p.device->newBufferWithBytes(slice.to_bytes(p.glyph_instances[:]), {})
	}
	if len(p.image_instances) > 0 {
		image_buffer = p.device->newBufferWithBytes(slice.to_bytes(p.image_instances[:]), {})
	}
	// The command buffer keeps what it encoded alive until it completes.
	defer if buffer != nil {
		buffer->release()
	}
	defer if glyph_buffer != nil {
		glyph_buffer->release()
	}
	defer if image_buffer != nil {
		image_buffer->release()
	}
	for scissor in scissors {
		encoder->setScissorRect(scissor)
		p.counters.passes += 1
		p.counters.pixels += int(scissor.width * scissor.height)
		encoder->setRenderPipelineState(p.clear_pipeline)
		encoder->setVertexBytes(&whole, size_of(whole), 0)
		encoder->drawPrimitives(.TriangleStrip, 0, 4, 1)
		bound := Bound.None
		for item in p.items {
			switch item.kind {
			case .Glyph:
				g := p.glyph_instances[item.index]
				if !overlaps(g.rect, scissor) {
					continue
				}
				if bound != .Glyphs {
					encoder->setVertexBuffer(glyph_buffer, 0, 0)
					bound = .Glyphs
				}
				encoder->setRenderPipelineState(p.glyph_pipelines[item.page.kind])
				encoder->setFragmentTexture(p.page_textures[item.page.kind][item.page.index], 0)
				p.counters.glyphs += 1
				encoder->drawPrimitives(.TriangleStrip, 0, 4, 1, NS.UInteger(item.index))
			case .Image:
				if !touches_image(p.image_instances[item.index], scissor) {
					continue
				}
				if bound != .Images {
					encoder->setRenderPipelineState(p.image_pipeline)
					encoder->setVertexBuffer(image_buffer, 0, 0)
					encoder->setFragmentBuffer(image_buffer, 0, 0)
					bound = .Images
				}
				encoder->setFragmentTexture(item.texture, 0)
				p.counters.images += 1
				encoder->drawPrimitives(.TriangleStrip, 0, 4, 1, NS.UInteger(item.index))
			case .Quad:
				q := p.instances[item.index]
				if !touches(q, scissor) {
					continue
				}
				if bound != .Quads {
					encoder->setRenderPipelineState(p.quad_pipeline)
					encoder->setVertexBuffer(buffer, 0, 0)
					encoder->setFragmentBuffer(buffer, 0, 0)
					bound = .Quads
				}
				p.counters.quads += 1
				encoder->drawPrimitives(.TriangleStrip, 0, 4, 1, NS.UInteger(item.index))
			}
		}
	}
	encoder->endEncoding()
	command->commit()
	remember(p, command)
	clear(&p.fresh)
	p.counters.frames += 1

	if p.attached {
		p.presenting = true
		start_link(p)
	}
}

@(private)
bytes_of :: proc(v: ^$T) -> []byte {
	return ([^]byte)(v)[:size_of(T)]
}

// scissor_rects turns damage in points into pixel rects on the canvas, rounded outward and clamped, dropping empty ones.
@(private)
scissor_rects :: proc(p: ^Painter, damage: []layout.Rect) -> [dynamic]MTL.ScissorRect {
	out := make([dynamic]MTL.ScissorRect, 0, len(damage))
	for r in damage {
		x0 := clamp(int(math.floor(r.x * p.scale)), 0, p.width)
		y0 := clamp(int(math.floor(r.y * p.scale)), 0, p.height)
		x1 := clamp(int(math.ceil((r.x + r.w) * p.scale)), 0, p.width)
		y1 := clamp(int(math.ceil((r.y + r.h) * p.scale)), 0, p.height)
		if x1 > x0 && y1 > y0 {
			append(&out, MTL.ScissorRect{NS.UInteger(x0), NS.UInteger(y0), NS.UInteger(x1 - x0), NS.UInteger(y1 - y0)})
		}
	}
	return out
}

// build_instances fills p.instances with the quads of list and p.glyph_instances with its glyphs, and p.items with
// both in paint order. It counts what it skips.
@(private)
build_instances :: proc(p: ^Painter, list: draw.Draw_List) {
	clear(&p.instances)
	clear(&p.glyph_instances)
	clear(&p.image_instances)
	clear(&p.items)
	p.frame += 1
	if p.text != nil {
		atlas.begin_frame(&p.text.atlas)
	}
	for op in list.ops {
		switch o in op {
		case draw.Quad:
			add_quad(p, o)
		case draw.Glyph_Run:
			add_glyphs(p, o)
		case draw.Image:
			add_image(p, o)
		case draw.Path:
			p.counters.skipped += 1
		}
	}
}

@(private)
add_quad :: proc(p: ^Painter, quad: draw.Quad) {
	s := p.scale
	rect := quad.rect
	if rect.w <= 0 || rect.h <= 0 {
		return
	}
	clip := [4]f32{0, 0, f32(p.width), f32(p.height)}
	if c, clipped := quad.clip.?; clipped {
		clip = {c.x * s, c.y * s, c.w * s, c.h * s}
	}
	append(&p.items, Item{kind = .Quad, index = len(p.instances)})
	append(&p.instances, Instance {
		rect         = {rect.x * s, rect.y * s, rect.w * s, rect.h * s},
		clip         = clip,
		fill         = fill_color(quad.fill, p.appearance),
		border_color = fill_color(quad.border_fill, p.appearance),
		radius       = max(quad.radius, 0) * s,
		border       = max(quad.border, 0) * s,
	})
}

// add_glyphs places run in the atlas, which rasterizes what it has not seen, and adds one instance per glyph.
@(private)
add_glyphs :: proc(p: ^Painter, run: draw.Glyph_Run) {
	if p.text == nil {
		p.counters.skipped += 1
		return
	}
	clear(&p.placed)
	atlas.place_run(&p.text.atlas, &p.text.shaper, run, p.scale, &p.placed)
	color := fill_color(run.fill, p.appearance)
	for g in p.placed {
		rect := [4]f32{f32(g.x), f32(g.y), f32(g.slot.w), f32(g.slot.h)}
		uv := g.slot.uv
		if c, clipped := run.clip.?; clipped {
			// Ink outside the node is cropped, with the uv cropped in step.
			x0, y0 := max(rect[0], c.x * p.scale), max(rect[1], c.y * p.scale)
			x1, y1 := min(rect[0] + rect[2], (c.x + c.w) * p.scale), min(rect[1] + rect[3], (c.y + c.h) * p.scale)
			if x1 <= x0 || y1 <= y0 {
				continue
			}
			u0, u1 := (x0 - rect[0]) / rect[2], (x1 - rect[0]) / rect[2]
			v0, v1 := (y0 - rect[1]) / rect[3], (y1 - rect[1]) / rect[3]
			uv = {
				uv[0] + (uv[2] - uv[0]) * u0,
				uv[1] + (uv[3] - uv[1]) * v0,
				uv[0] + (uv[2] - uv[0]) * u1,
				uv[1] + (uv[3] - uv[1]) * v1,
			}
			rect = {x0, y0, x1 - x0, y1 - y0}
		}
		append(&p.items, Item{kind = .Glyph, index = len(p.glyph_instances), page = g.slot.page})
		append(&p.glyph_instances, Glyph_Instance{rect = rect, uv = uv, color = color})
	}
}

// add_image adds the draw of image, uploading its bitmap first when the painter has no texture for its id. An image
// whose bitmap is not width by height pixels, or that has no room in the texture budget, is skipped and counted.
@(private)
add_image :: proc(p: ^Painter, image: draw.Image) {
	s := p.scale
	if image.rect.w <= 0 || image.rect.h <= 0 || image.dest.w <= 0 || image.dest.h <= 0 {
		return
	}
	texture, ok := image_texture(p, image)
	if !ok {
		p.counters.skipped += 1
		return
	}
	clip := [4]f32{0, 0, f32(p.width), f32(p.height)}
	if c, clipped := image.clip.?; clipped {
		clip = {c.x * s, c.y * s, c.w * s, c.h * s}
	}
	append(&p.items, Item{kind = .Image, index = len(p.image_instances), texture = texture})
	append(&p.image_instances, Image_Instance {
		box    = {image.rect.x * s, image.rect.y * s, image.rect.w * s, image.rect.h * s},
		dest   = {image.dest.x * s, image.dest.y * s, image.dest.w * s, image.dest.h * s},
		clip   = clip,
		radius = max(image.radius, 0) * s,
	})
}

// image_texture is the texture of image's bitmap: the one the painter holds for its id, or a new one made and filled
// from the bitmap. A new texture first drops the textures the frame has not used, least recently used first, until it
// fits the budget, and is refused when it still does not.
@(private)
image_texture :: proc(p: ^Painter, image: draw.Image) -> (texture: ^MTL.Texture, ok: bool) {
	if image.width <= 0 || image.height <= 0 || len(image.pixels) != image.width * image.height * 4 {
		return nil, false
	}
	if held, found := &p.image_textures[image.id]; found {
		held.used = p.frame
		return held.texture, true
	}
	size := mip_chain_bytes(image.width, image.height)
	for p.image_bytes + size > IMAGE_TEXTURE_BUDGET {
		if !evict_image_texture(p) {
			return nil, false
		}
	}
	descriptor := MTL.TextureDescriptor.texture2DDescriptorWithPixelFormat(PIXEL_FORMAT, NS.UInteger(image.width), NS.UInteger(image.height), true)
	descriptor->setUsage({.ShaderRead})
	descriptor->setStorageMode(.Shared)
	texture = p.device->newTextureWithDescriptor(descriptor)
	if texture == nil {
		return nil, false
	}
	region := MTL.Region {
		size = {NS.UInteger(image.width), NS.UInteger(image.height), 1},
	}
	texture->replaceRegion(region, 0, raw_data(image.pixels), NS.UInteger(image.width * 4))
	p.image_textures[image.id] = Image_Texture{texture = texture, bytes = size, used = p.frame}
	p.image_bytes += size
	p.counters.image_textures += 1
	append(&p.fresh, texture)
	return texture, true
}

// evict_image_texture drops the texture longest unused, and reports false when every texture was used by this frame.
@(private)
evict_image_texture :: proc(p: ^Painter) -> bool {
	oldest: u64
	found := false
	for id, entry in p.image_textures {
		if entry.used != p.frame && (!found || entry.used < p.image_textures[oldest].used) {
			oldest, found = id, true
		}
	}
	if !found {
		return false
	}
	entry := p.image_textures[oldest]
	entry.texture->release()
	p.image_bytes -= entry.bytes
	delete_key(&p.image_textures, oldest)
	p.counters.image_evictions += 1
	return true
}

// mip_chain_bytes is the memory of a width by height BGRA texture with every mip level.
@(private)
mip_chain_bytes :: proc(width, height: int) -> (bytes: int) {
	w, h := width, height
	for {
		bytes += w * h * 4
		if w == 1 && h == 1 {
			return
		}
		w, h = max(w / 2, 1), max(h / 2, 1)
	}
}

// remember keeps command as the one a page texture write must wait for.
@(private)
remember :: proc(p: ^Painter, command: ^MTL.CommandBuffer) {
	command->retain()
	if p.last != nil {
		p.last->release()
	}
	p.last = command
}

// sync_pages makes the page textures hold what the atlas pages hold. A page without a texture is uploaded whole, so a
// painter made after the popover closed gets the atlas as it was left. Changed regions are uploaded after that, once
// the GPU is done with the textures they overwrite.
@(private)
sync_pages :: proc(p: ^Painter) {
	if p.text == nil {
		return
	}
	a := &p.text.atlas
	size := atlas.page_size(a)
	clear(&p.changes)
	atlas.take_changes(a, &p.changes)
	for kind in atlas.Page_Kind {
		for index in len(p.page_textures[kind]) ..< atlas.page_count(a, kind) {
			format := MTL.PixelFormat.R8Unorm if kind == .Coverage else PIXEL_FORMAT
			descriptor := MTL.TextureDescriptor.texture2DDescriptorWithPixelFormat(format, NS.UInteger(size), NS.UInteger(size), false)
			descriptor->setUsage({.ShaderRead})
			// replaceRegion alone never reaches a discrete GPU, and the Odin binding has no didModifyRange.
			descriptor->setStorageMode(.Shared)
			texture := p.device->newTextureWithDescriptor(descriptor)
			append(&p.page_textures[kind], texture)
			p.counters.page_textures += 1
			whole := atlas.Change{page = {kind, index}, w = size, h = size}
			upload(p, whole)
		}
	}
	for change in p.changes {
		// A page that was just made is whole already.
		upload(p, change)
	}
}

@(private)
upload :: proc(p: ^Painter, change: atlas.Change) {
	a := &p.text.atlas
	kind, index := change.page.kind, change.page.index
	if index >= len(p.page_textures[kind]) {
		return
	}
	if p.last != nil {
		p.last->waitUntilCompleted()
	}
	size := atlas.page_size(a)
	bpp := atlas.BYTES_PER_PIXEL[kind]
	pixels := atlas.page_pixels(a, change.page)
	offset := (change.y * size + change.x) * bpp
	region := MTL.Region {
		origin = {NS.UInteger(change.x), NS.UInteger(change.y), 0},
		size   = {NS.UInteger(change.w), NS.UInteger(change.h), 1},
	}
	p.page_textures[kind][index]->replaceRegion(region, 0, raw_data(pixels[offset:]), NS.UInteger(size * bpp))
	p.counters.uploads += 1
}

// overlaps is whether a glyph's rect can change a pixel of scissor.
@(private)
overlaps :: proc(rect: [4]f32, scissor: MTL.ScissorRect) -> bool {
	return rect[0] < f32(scissor.x + scissor.width) && f32(scissor.x) < rect[0] + rect[2] &&
		rect[1] < f32(scissor.y + scissor.height) && f32(scissor.y) < rect[1] + rect[3]
}

// touches_image is whether an image, with its one pixel of edge, can change a pixel of scissor.
@(private)
touches_image :: proc(q: Image_Instance, scissor: MTL.ScissorRect) -> bool {
	x0, y0 := max(max(q.box[0], q.dest[0]) - 1, q.clip[0]), max(max(q.box[1], q.dest[1]) - 1, q.clip[1])
	x1 := min(min(q.box[0] + q.box[2], q.dest[0] + q.dest[2]) + 1, q.clip[0] + q.clip[2])
	y1 := min(min(q.box[1] + q.box[3], q.dest[1] + q.dest[3]) + 1, q.clip[1] + q.clip[3])
	return x0 < f32(scissor.x + scissor.width) && f32(scissor.x) < x1 && y0 < f32(scissor.y + scissor.height) && f32(scissor.y) < y1
}

// touches is whether a quad, with its one pixel of edge, can change a pixel of scissor.
@(private)
touches :: proc(q: Instance, scissor: MTL.ScissorRect) -> bool {
	x0, y0 := max(q.rect[0] - 1, q.clip[0]), max(q.rect[1] - 1, q.clip[1])
	x1, y1 := min(q.rect[0] + q.rect[2] + 1, q.clip[0] + q.clip[2]), min(q.rect[1] + q.rect[3] + 1, q.clip[1] + q.clip[3])
	return x0 < f32(scissor.x + scissor.width) && f32(scissor.x) < x1 && y0 < f32(scissor.y + scissor.height) && f32(scissor.y) < y1
}

@(private)
present :: proc(p: ^Painter) -> bool {
	NS.scoped_autoreleasepool()
	drawable := p.layer->nextDrawable()
	if drawable == nil {
		return false
	}
	command := p.queue->commandBuffer()
	blit := command->blitCommandEncoder()
	blit->copyFromTexture(p.canvas, 0, 0, {}, MTL.Size{NS.UInteger(p.width), NS.UInteger(p.height), 1}, drawable->texture(), 0, 0, {})
	blit->endEncoding()
	command->presentDrawable(drawable)
	command->commit()
	p.counters.presents += 1
	return true
}

// read_pixels copies the canvas, as premultiplied BGRA rows of width * 4 bytes, into out once the GPU has finished it.
// out must hold width * height * 4 bytes.
read_pixels :: proc(p: ^Painter, out: []byte) -> bool {
	if len(out) < p.width * p.height * 4 {
		return false
	}
	NS.scoped_autoreleasepool()
	command := p.queue->commandBuffer()
	if !p.device->hasUnifiedMemory() {
		blit := command->blitCommandEncoder()
		blit->synchronizeTexture(p.canvas, 0, 0)
		blit->endEncoding()
	}
	command->commit()
	command->waitUntilCompleted()
	p.canvas->getBytes(raw_data(out), NS.UInteger(p.width * 4), {size = {NS.UInteger(p.width), NS.UInteger(p.height), 1}}, 0)
	return true
}

@(private)
make_pipeline :: proc(p: ^Painter, library: ^MTL.Library, fragment: ^NS.String, blend: bool, vertex: ^NS.String = nil) -> ^MTL.RenderPipelineState {
	descriptor := MTL.RenderPipelineDescriptor.alloc()->init()
	defer descriptor->release()
	vertex_function := library->newFunctionWithName(vertex if vertex != nil else NS.AT("quad_vertex"))
	fragment_function := library->newFunctionWithName(fragment)
	defer vertex_function->release()
	defer fragment_function->release()
	descriptor->setVertexFunction(vertex_function)
	descriptor->setFragmentFunction(fragment_function)
	attachment := descriptor->colorAttachments()->object(0)
	attachment->setPixelFormat(PIXEL_FORMAT)
	if blend {
		// Premultiplied source over destination.
		attachment->setBlendingEnabled(true)
		attachment->setSourceRGBBlendFactor(.One)
		attachment->setSourceAlphaBlendFactor(.One)
		attachment->setDestinationRGBBlendFactor(.OneMinusSourceAlpha)
		attachment->setDestinationAlphaBlendFactor(.OneMinusSourceAlpha)
	}
	err: ^NS.Error
	return p.device->newRenderPipelineStateWithDescriptor_error(descriptor, &err)
}
