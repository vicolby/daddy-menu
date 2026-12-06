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
	kCFBooleanTrue: CF_Type
	CFDataCreate :: proc(allocator: rawptr, bytes: [^]byte, length: int) -> CF_Type ---
	CFDictionaryCreate :: proc(allocator: rawptr, keys, values: [^]CF_Type, count: int, key_callbacks, value_callbacks: rawptr) -> CF_Type ---
	CFDictionaryGetValue :: proc(dictionary, key: CF_Type) -> CF_Type ---
	CFNumberCreate :: proc(allocator: rawptr, kind: int, value: rawptr) -> CF_Type ---
	CFNumberGetValue :: proc(number: CF_Type, kind: int, value: rawptr) -> b8 ---
	CFRelease :: proc(cf: CF_Type) ---
}

@(private, default_calling_convention = "c")
foreign image_io {
	kCGImagePropertyPixelWidth: CF_Type
	kCGImagePropertyPixelHeight: CF_Type
	kCGImagePropertyOrientation: CF_Type
	kCGImageSourceCreateThumbnailFromImageAlways: CF_Type
	kCGImageSourceCreateThumbnailWithTransform: CF_Type
	kCGImageSourceThumbnailMaxPixelSize: CF_Type
	CGImageSourceCreateWithData :: proc(data: CF_Type, options: CF_Type) -> CF_Type ---
	CGImageSourceCopyPropertiesAtIndex :: proc(source: CF_Type, index: int, options: CF_Type) -> CF_Type ---
	CGImageSourceCreateThumbnailAtIndex :: proc(source: CF_Type, index: int, options: CF_Type) -> CF_Type ---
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
	CGImageRelease :: proc(image: CF_Type) ---
}

// imageio_decoder is the Decoder of the shell: ImageIO reads the PNG or JPEG and Core Graphics draws it, in sRGB and
// premultiplied BGRA, at the stored size. It holds no state.
imageio_decoder :: proc() -> Decoder {
	return Decoder{probe = imageio_probe, decode = imageio_decode}
}

@(private)
open_source :: proc(encoded: []byte) -> CF_Type {
	data := CFDataCreate(nil, raw_data(encoded), len(encoded))
	if data == nil {
		return nil
	}
	defer CFRelease(data)
	return CGImageSourceCreateWithData(data, nil)
}

@(private)
image_property :: proc(properties, key: CF_Type) -> int {
	value := CFDictionaryGetValue(properties, key)
	result: i64
	if value == nil || !CFNumberGetValue(value, 4, &result) {
		return 0
	}
	return int(result)
}

@(private)
imageio_probe :: proc(_: rawptr, encoded: []byte) -> (width, height: int, failure: Failure) {
	source := open_source(encoded)
	if source == nil {
		return 0, 0, .Corrupt
	}
	defer CFRelease(source)
	properties := CGImageSourceCopyPropertiesAtIndex(source, 0, nil)
	if properties == nil {
		return 0, 0, .Corrupt
	}
	defer CFRelease(properties)
	w := image_property(properties, kCGImagePropertyPixelWidth)
	h := image_property(properties, kCGImagePropertyPixelHeight)
	if w < 1 || h < 1 {
		return 0, 0, .Corrupt
	}
	if w > MAX_SOURCE_SIDE || h > MAX_SOURCE_SIDE {
		return 0, 0, .Too_Large
	}
	orientation := image_property(properties, kCGImagePropertyOrientation)
	if orientation >= 5 && orientation <= 8 {
		w, h = h, w
	}
	width, height = stored_size(w, h)
	return
}

@(private)
imageio_decode :: proc(_: rawptr, encoded: []byte, width, height: int, pixels: []byte) -> bool {
	source := open_source(encoded)
	if source == nil {
		return false
	}
	defer CFRelease(source)
	longest := i64(max(width, height))
	limit := CFNumberCreate(nil, 4, &longest)
	if limit == nil {
		return false
	}
	defer CFRelease(limit)
	keys := [?]CF_Type{kCGImageSourceCreateThumbnailFromImageAlways, kCGImageSourceCreateThumbnailWithTransform, kCGImageSourceThumbnailMaxPixelSize}
	values := [?]CF_Type{kCFBooleanTrue, kCFBooleanTrue, limit}
	options := CFDictionaryCreate(nil, raw_data(keys[:]), raw_data(values[:]), len(keys), nil, nil)
	if options == nil {
		return false
	}
	defer CFRelease(options)
	image := CGImageSourceCreateThumbnailAtIndex(source, 0, options)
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
