#+build darwin
package images

foreign import image_io "system:ImageIO.framework"
foreign import core_graphics "system:CoreGraphics.framework"
foreign import core_foundation "system:CoreFoundation.framework"

@(private)
CF_Type :: rawptr

@(private)
CG_Rect :: struct {
	x, y, w, h: f64,
}

// kCGImageAlphaPremultipliedFirst with kCGBitmapByteOrder32Little, which is BGRA in memory.
@(private)
BITMAP_BGRA_PREMULTIPLIED :: u32(2 | 2 << 12)

// kCGInterpolationHigh.
@(private)
INTERPOLATION_HIGH :: i32(3)

// kCGImageStatusComplete.
@(private)
STATUS_COMPLETE :: i32(0)

@(private, default_calling_convention = "c")
foreign core_foundation {
	CFDataCreate :: proc(allocator: rawptr, bytes: [^]byte, length: int) -> CF_Type ---
	CFRelease :: proc(cf: CF_Type) ---
}

@(private, default_calling_convention = "c")
foreign image_io {
	CGImageSourceCreateWithData :: proc(data: CF_Type, options: CF_Type) -> CF_Type ---
	CGImageSourceCreateImageAtIndex :: proc(source: CF_Type, index: int, options: CF_Type) -> CF_Type ---
	CGImageSourceGetStatusAtIndex :: proc(source: CF_Type, index: int) -> i32 ---
}

@(private, default_calling_convention = "c")
foreign core_graphics {
	kCGColorSpaceSRGB: CF_Type
	CGColorSpaceCreateWithName :: proc(name: CF_Type) -> CF_Type ---
	CGColorSpaceRelease :: proc(space: CF_Type) ---
	CGBitmapContextCreate :: proc(data: rawptr, width, height, bits_per_component, bytes_per_row: int, space: CF_Type, info: u32) -> CF_Type ---
	CGContextRelease :: proc(c: CF_Type) ---
	CGContextSetInterpolationQuality :: proc(c: CF_Type, quality: i32) ---
	CGContextDrawImage :: proc(c: CF_Type, rect: CG_Rect, image: CF_Type) ---
	CGImageGetWidth :: proc(image: CF_Type) -> int ---
	CGImageGetHeight :: proc(image: CF_Type) -> int ---
	CGImageRelease :: proc(image: CF_Type) ---
}

// imageio_decoder is the Decoder of the shell: ImageIO reads the PNG or JPEG and Core Graphics draws it, in sRGB and
// premultiplied BGRA, at the stored size. It holds no state.
imageio_decoder :: proc() -> Decoder {
	return Decoder{probe = imageio_probe, decode = imageio_decode}
}

// open_image makes the first image of encoded. The caller releases it. It is nil for bytes ImageIO cannot read.
@(private)
open_image :: proc(encoded: []byte) -> (image: CF_Type, source: CF_Type) {
	data := CFDataCreate(nil, raw_data(encoded), len(encoded))
	if data == nil {
		return
	}
	defer CFRelease(data)
	source = CGImageSourceCreateWithData(data, nil)
	if source == nil {
		return
	}
	image = CGImageSourceCreateImageAtIndex(source, 0, nil)
	return
}

@(private)
imageio_probe :: proc(_: rawptr, encoded: []byte) -> (width, height: int, failure: Failure) {
	image, source := open_image(encoded)
	defer if source != nil {
		CFRelease(source)
	}
	if image == nil {
		return 0, 0, .Corrupt
	}
	defer CGImageRelease(image)
	w, h := CGImageGetWidth(image), CGImageGetHeight(image)
	if w < 1 || h < 1 {
		return 0, 0, .Corrupt
	}
	if w > MAX_SOURCE_SIDE || h > MAX_SOURCE_SIDE {
		return 0, 0, .Too_Large
	}
	width, height = stored_size(w, h)
	return
}

@(private)
imageio_decode :: proc(_: rawptr, encoded: []byte, width, height: int, pixels: []byte) -> bool {
	image, source := open_image(encoded)
	defer if source != nil {
		CFRelease(source)
	}
	if image == nil {
		return false
	}
	defer CGImageRelease(image)
	space := CGColorSpaceCreateWithName(kCGColorSpaceSRGB)
	if space == nil {
		return false
	}
	defer CGColorSpaceRelease(space)
	ctx := CGBitmapContextCreate(raw_data(pixels), width, height, 8, width * 4, space, BITMAP_BGRA_PREMULTIPLIED)
	if ctx == nil {
		return false
	}
	defer CGContextRelease(ctx)
	CGContextSetInterpolationQuality(ctx, INTERPOLATION_HIGH)
	CGContextDrawImage(ctx, CG_Rect{0, 0, f64(width), f64(height)}, image)
	// A PNG or JPEG cut short draws what it has, so the status says whether the whole image was read.
	return CGImageSourceGetStatusAtIndex(source, 0) == STATUS_COMPLETE
}
