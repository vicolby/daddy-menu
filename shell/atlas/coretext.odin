#+build darwin
package atlas

import "core:math"
import "core:strings"
import CF "core:sys/darwin/CoreFoundation"
import CG "core:sys/darwin/CoreGraphics"
import "../draw"
import "../layout"
import "../tokens"

foreign import core_text "system:CoreText.framework"
foreign import core_graphics "system:CoreGraphics.framework"
foreign import core_foundation "system:CoreFoundation.framework"

CF_Type :: layout.CF_Type

@(private)
CG_Point :: struct {
	x, y: f64,
}

@(private)
CG_Rect :: struct {
	x, y, w, h: f64,
}

// CTFontSymbolicTraits kCTFontTraitColorGlyphs, set on fonts such as Apple Color Emoji.
@(private)
TRAIT_COLOR_GLYPHS :: u32(1 << 13)

// kCGImageAlphaOnly, and kCGImageAlphaPremultipliedFirst with kCGBitmapByteOrder32Little, which is BGRA in memory.
@(private)
BITMAP_ALPHA_ONLY :: u32(7)
@(private)
BITMAP_BGRA_PREMULTIPLIED :: u32(2 | 2 << 12)

@(private, default_calling_convention = "c")
foreign core_foundation {
	CFArrayGetCount :: proc(array: CF_Type) -> int ---
	CFArrayGetValueAtIndex :: proc(array: CF_Type, index: int) -> CF_Type ---
	CFDictionaryGetValue :: proc(dict: CF_Type, key: rawptr) -> CF_Type ---
	CFEqual :: proc(a, b: CF_Type) -> b8 ---
	CFRetain :: proc(cf: CF_Type) -> CF_Type ---
	CFRelease :: proc(cf: CF_Type) ---
}

@(private, default_calling_convention = "c")
foreign core_text {
	kCTFontAttributeName: CF_Type
	CTFontGetSize :: proc(font: CF_Type) -> f64 ---
	CTFontCopyPostScriptName :: proc(font: CF_Type) -> CF_Type ---
	CTFontGetSymbolicTraits :: proc(font: CF_Type) -> u32 ---
	CTFontCreateCopyWithAttributes :: proc(font: CF_Type, size: f64, transform: rawptr, attributes: CF_Type) -> CF_Type ---
	CTFontGetBoundingRectsForGlyphs :: proc(font: CF_Type, orientation: u32, glyphs: [^]u16, rects: [^]CG_Rect, count: int) -> CG_Rect ---
	CTFontDrawGlyphs :: proc(font: CF_Type, glyphs: [^]u16, positions: [^]CG_Point, count: int, context_: CF_Type) ---
	CTLineCreateWithAttributedString :: proc(str: CF_Type) -> CF_Type ---
	CTLineGetGlyphRuns :: proc(line: CF_Type) -> CF_Type ---
	CTRunGetGlyphCount :: proc(run: CF_Type) -> int ---
	CTRunGetGlyphs :: proc(run: CF_Type, range: CF.Range, buffer: [^]u16) ---
	CTRunGetPositions :: proc(run: CF_Type, range: CF.Range, buffer: [^]CG_Point) ---
	CTRunGetAttributes :: proc(run: CF_Type) -> CF_Type ---
}

@(private, default_calling_convention = "c")
foreign core_graphics {
	CGColorSpaceCreateDeviceRGB :: proc() -> CF_Type ---
	CGColorSpaceRelease :: proc(space: CF_Type) ---
	CGBitmapContextCreate :: proc(data: rawptr, width, height, bits_per_component, bytes_per_row: int, space: CF_Type, info: u32) -> CF_Type ---
	CGContextRelease :: proc(c: CF_Type) ---
	CGContextTranslateCTM :: proc(c: CF_Type, tx, ty: f64) ---
	CGContextScaleCTM :: proc(c: CF_Type, sx, sy: f64) ---
}

// Quarters of a pixel a glyph's origin is quantized to; Key.subpixel is below this.
SUBPIXEL_STEPS :: 4

@(private)
Font :: struct {
	font:  CF_Type,
	name:  CF_Type,
	color: bool,
}

// Shaper turns text into glyphs with Core Text, in the system font of each text style and the fallback fonts Core Text
// picks for characters that font lacks. It is also what rasterizes them (see core_text_rasterizer).
// Shaper is not safe for use from two threads at once.
Shaper :: struct {
	styles: layout.Core_Text_Measurer,
	// fonts are the distinct fonts seen, by Key.font. A font is kept for as long as the shaper lives.
	fonts:  [dynamic]Font,
}

// Shaped is one glyph of a shaped line: its font id and glyph id as a Key takes them, the font size in thousandths of a
// point, and its pen position in points from the start of the line, with y up from the baseline.
Shaped :: struct {
	font:  u32,
	glyph: u32,
	size:  u32,
	x, y:  f32,
}

// shaper_init makes a shaper. On failure it owns nothing.
shaper_init :: proc(s: ^Shaper) -> bool {
	s^ = {}
	return layout.core_text_init(&s.styles)
}

shaper_destroy :: proc(s: ^Shaper) {
	for font in s.fonts {
		CFRelease(font.font)
		CFRelease(font.name)
	}
	delete(s.fonts)
	layout.core_text_destroy(&s.styles)
	s^ = {}
}

// shape appends the glyphs of text set in style to out, left to right.
shape :: proc(s: ^Shaper, text: string, style: tokens.Text_Style, out: ^[dynamic]Shaped) {
	if text == "" {
		return
	}
	str := CF.StringCreateWithBytes(nil, raw_data(text), CF.Index(len(text)), CF.StringEncoding(CF.StringBuiltInEncodings.UTF8), false)
	if str == nil {
		return
	}
	defer CF.Release(CF.TypeRef(str))
	attributed := CF_Type(CF.AttributedStringCreate(nil, str, CF.DictionaryRef(s.styles.attributes[style])))
	if attributed == nil {
		return
	}
	defer CFRelease(attributed)
	line := CTLineCreateWithAttributedString(attributed)
	if line == nil {
		return
	}
	defer CFRelease(line)
	runs := CTLineGetGlyphRuns(line)
	for i in 0 ..< CFArrayGetCount(runs) {
		run := CFArrayGetValueAtIndex(runs, i)
		count := CTRunGetGlyphCount(run)
		if count == 0 {
			continue
		}
		glyphs := make([]u16, count)
		defer delete(glyphs)
		positions := make([]CG_Point, count)
		defer delete(positions)
		CTRunGetGlyphs(run, {}, raw_data(glyphs))
		CTRunGetPositions(run, {}, raw_data(positions))
		font := CFDictionaryGetValue(CTRunGetAttributes(run), rawptr(kCTFontAttributeName))
		if font == nil {
			continue
		}
		id := intern(s, font)
		size := u32(math.round(CTFontGetSize(font) * 1000))
		for glyph, j in glyphs {
			append(out, Shaped{font = id, glyph = u32(glyph), size = size, x = f32(positions[j].x), y = f32(positions[j].y)})
		}
	}
}

// intern is the id of font, which is the same for every font with its PostScript name.
@(private)
intern :: proc(s: ^Shaper, font: CF_Type) -> u32 {
	name := CTFontCopyPostScriptName(font)
	for known, i in s.fonts {
		if CFEqual(known.name, name) {
			CFRelease(name)
			return u32(i)
		}
	}
	append(&s.fonts, Font{font = CFRetain(font), name = name, color = CTFontGetSymbolicTraits(font) & TRAIT_COLOR_GLYPHS != 0})
	return u32(len(s.fonts) - 1)
}

// core_text_rasterizer is a Rasterizer that draws glyphs with Core Text, which s must outlive.
core_text_rasterizer :: proc(s: ^Shaper) -> Rasterizer {
	return Rasterizer{data = s, rasterize = rasterize}
}

// rasterize draws the glyph of key at its size and scale, its origin a quarter-pixel step right of a whole pixel as
// key.subpixel says, so the bitmap is made at the resolution it is shown at and never scaled.
@(private)
rasterize :: proc(data: rawptr, key: Key, allocator := context.allocator) -> (Bitmap, bool) {
	s := (^Shaper)(data)
	if int(key.font) >= len(s.fonts) || key.scale == 0 || key.size == 0 {
		return {}, false
	}
	entry := s.fonts[key.font]
	kind := Page_Kind.Color if entry.color else .Coverage
	font := CTFontCreateCopyWithAttributes(entry.font, f64(key.size) / 1000, nil, nil)
	if font == nil {
		return {}, false
	}
	defer CFRelease(font)

	scale := f64(key.scale) / 1000
	shift := f64(key.subpixel) / SUBPIXEL_STEPS
	glyph := u16(key.glyph)
	box: CG_Rect
	CTFontGetBoundingRectsForGlyphs(font, 0, &glyph, &box, 1)
	if box.w <= 0 || box.h <= 0 {
		return Bitmap{kind = kind}, true
	}
	// Pixels, with a pixel of margin for antialiasing; y is up from the baseline.
	x0 := int(math.floor(box.x * scale + shift)) - 1
	x1 := int(math.ceil((box.x + box.w) * scale + shift)) + 1
	y0 := int(math.floor(box.y * scale)) - 1
	y1 := int(math.ceil((box.y + box.h) * scale)) + 1
	width, height := x1 - x0, y1 - y0
	bpp := BYTES_PER_PIXEL[kind]
	pixels := make([]byte, width * height * bpp, allocator)

	space: CF_Type
	info := BITMAP_ALPHA_ONLY
	if kind == .Color {
		space = CGColorSpaceCreateDeviceRGB()
		if space == nil {
			return {}, false
		}
		info = BITMAP_BGRA_PREMULTIPLIED
	}
	// Released with the procedure, after the context that uses it has drawn.
	defer if space != nil {
		CGColorSpaceRelease(space)
	}
	ctx := CGBitmapContextCreate(raw_data(pixels), width, height, 8, width * bpp, space, info)
	if ctx == nil {
		return {}, false
	}
	defer CGContextRelease(ctx)
	CG.ContextSetShouldAntialias(CG.ContextRef(ctx), true)
	// Coverage is tinted later, so no LCD smoothing or dilation; position is ours, to a quarter pixel.
	CG.ContextSetAllowsFontSmoothing(CG.ContextRef(ctx), false)
	CG.ContextSetShouldSmoothFonts(CG.ContextRef(ctx), false)
	CG.ContextSetAllowsFontSubpixelPositioning(CG.ContextRef(ctx), true)
	CG.ContextSetShouldSubpixelPositionFonts(CG.ContextRef(ctx), true)
	CG.ContextSetAllowsFontSubpixelQuantization(CG.ContextRef(ctx), false)
	CG.ContextSetShouldSubpixelQuantizeFonts(CG.ContextRef(ctx), false)
	CGContextTranslateCTM(ctx, f64(-x0), f64(-y0))
	CGContextScaleCTM(ctx, scale, scale)
	position := CG_Point{shift / scale, 0}
	CTFontDrawGlyphs(font, &glyph, &position, 1, ctx)
	return Bitmap{kind = kind, width = width, height = height, left = x0, top = y1, pixels = pixels}, true
}

// Placed is one glyph of a run ready to draw: its slot, and where the slot's bitmap goes, in backing pixels from the
// window's top left corner.
Placed :: struct {
	slot: Slot,
	x, y: int,
}

// place_run appends the glyphs of run, set at scale backing pixels per point, to out, rasterizing the ones the atlas
// has not seen. Glyphs with no ink and glyphs the atlas has no room for this frame are left out.
// Call begin_frame once before the frame's runs.
place_run :: proc(a: ^Atlas, s: ^Shaper, run: draw.Glyph_Run, scale: f32, out: ^[dynamic]Placed) {
	text := run.text
	if run.ellipsis {
		text = strings.concatenate({text, tokens.ELLIPSIS})
	}
	defer if run.ellipsis {
		delete(text)
	}
	shaped := make([dynamic]Shaped)
	defer delete(shaped)
	shape(s, text, run.style, &shaped)
	scale_key := u32(math.round(scale * 1000))
	for g in shaped {
		x := f64(run.x + g.x) * f64(scale)
		whole := math.floor(x)
		key := Key {
			font     = g.font,
			glyph    = g.glyph,
			size     = g.size,
			scale    = scale_key,
			subpixel = u32(min((x - whole) * SUBPIXEL_STEPS, SUBPIXEL_STEPS - 1)),
		}
		found, ok := slot(a, key)
		if !ok || found.w == 0 {
			continue
		}
		baseline := int(math.round(f64(run.baseline - g.y) * f64(scale)))
		append(out, Placed{slot = found, x = int(whole) + found.left, y = baseline - found.top})
	}
}

// Text is the shell's text engine: the shaper and the atlas it fills. One lives for the whole process and every
// painter draws from it, which is why closing and reopening the popover rasterizes nothing it has drawn before.
// Its address is retained by its atlas, so it must not move after text_init.
Text :: struct {
	shaper: Shaper,
	atlas:  Atlas,
}

// text_init makes a text engine with the atlas bounded by LIMITS. On failure it owns nothing.
text_init :: proc(t: ^Text) -> bool {
	if !shaper_init(&t.shaper) {
		return false
	}
	init(&t.atlas, core_text_rasterizer(&t.shaper))
	return true
}

text_destroy :: proc(t: ^Text) {
	destroy(&t.atlas)
	shaper_destroy(&t.shaper)
}
