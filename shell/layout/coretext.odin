#+build darwin
package layout

import CF "core:sys/darwin/CoreFoundation"
import "../tokens"

foreign import core_text "system:CoreText.framework"

// CF_Type is any Core Foundation or Core Text object.
CF_Type :: distinct rawptr

// The CTFontUIFontType values the text styles use.
@(private = "file")
UI_FONT_SYSTEM :: u32(2)
@(private = "file")
UI_FONT_EMPHASIZED_SYSTEM :: u32(3)

// Core Foundation comes from core:sys/darwin/CoreFoundation, not a second declaration here.
// The shell links the platform layer's use of the same framework, and two declarations of one symbol do not build together.
@(private = "file")
CFStringCreateWithBytes :: proc(bytes: string) -> CF_Type {
	return CF_Type(CF.StringCreateWithBytes(nil, raw_data(bytes), CF.Index(len(bytes)), CF.StringEncoding(CF.StringBuiltInEncodings.UTF8), false))
}

@(private = "file")
CFAttributedStringCreate :: proc(str: CF_Type, attributes: CF_Type) -> CF_Type {
	return CF_Type(CF.AttributedStringCreate(nil, CF.StringRef(str), CF.DictionaryRef(attributes)))
}

@(private = "file")
CFDictionaryCreate :: proc(key, value: rawptr) -> CF_Type {
	key, value := key, value
	return CF_Type(CF.DictionaryCreate(nil, &key, &value, 1, &CF.kTypeDictionaryKeyCallBacks, &CF.kTypeDictionaryValueCallBacks))
}

@(private = "file")
CFRelease :: proc(cf: CF_Type) {
	CF.Release(CF.TypeRef(cf))
}

@(private = "file", default_calling_convention = "c")
foreign core_text {
	kCTFontAttributeName: CF_Type
	CTFontCreateUIFontForLanguage :: proc(ui_type: u32, size: f64, language: CF_Type) -> CF_Type ---
	CTFontGetAscent :: proc(font: CF_Type) -> f64 ---
	CTFontGetDescent :: proc(font: CF_Type) -> f64 ---
	CTFontGetLeading :: proc(font: CF_Type) -> f64 ---
	CTLineCreateWithAttributedString :: proc(str: CF_Type) -> CF_Type ---
	CTLineGetTypographicBounds :: proc(line: CF_Type, ascent, descent, leading: ^f64) -> f64 ---
	CTTypesetterCreateWithAttributedString :: proc(str: CF_Type) -> CF_Type ---
	CTTypesetterSuggestClusterBreak :: proc(typesetter: CF_Type, start: int, width: f64) -> int ---
}

// Core_Text_Measurer measures text in the system font at each style's token size.
Core_Text_Measurer :: struct {
	fonts:      [tokens.Text_Style]CF_Type,
	attributes: [tokens.Text_Style]CF_Type,
}

// core_text_init creates c's fonts and attributes. On failure c owns nothing.
core_text_init :: proc(c: ^Core_Text_Measurer) -> bool {
	c^ = {}
	for style in tokens.Text_Style {
		ui_type := UI_FONT_EMPHASIZED_SYSTEM if tokens.TEXT_EMPHASIZED[style] else UI_FONT_SYSTEM
		font := CTFontCreateUIFontForLanguage(ui_type, f64(tokens.TEXT_SIZE[style]), nil)
		if font == nil {
			core_text_destroy(c)
			return false
		}
		c.fonts[style] = font
		attributes := CFDictionaryCreate(rawptr(kCTFontAttributeName), rawptr(font))
		if attributes == nil {
			core_text_destroy(c)
			return false
		}
		c.attributes[style] = attributes
	}
	return true
}

// core_text_destroy releases c's fonts and attributes.
core_text_destroy :: proc(c: ^Core_Text_Measurer) {
	for style in tokens.Text_Style {
		if c.attributes[style] != nil {
			CFRelease(c.attributes[style])
		}
		if c.fonts[style] != nil {
			CFRelease(c.fonts[style])
		}
	}
	c^ = {}
}

// core_text_measurer measures text with c, which core_text_init set up.
core_text_measurer :: proc(c: ^Core_Text_Measurer) -> Measurer {
	return Measurer {
		data = c,
		width = proc(data: rawptr, text: string, style: tokens.Text_Style) -> f32 {
			c := (^Core_Text_Measurer)(data)
			return core_text_width(c, text, style)
		},
		fit = proc(data: rawptr, text: string, style: tokens.Text_Style, max_width: f32) -> int {
			c := (^Core_Text_Measurer)(data)
			str := attributed(c, text, style)
			if str == nil {
				return 0
			}
			defer CFRelease(str)
			typesetter := CTTypesetterCreateWithAttributedString(str)
			if typesetter == nil {
				return 0
			}
			defer CFRelease(typesetter)
			n := utf16_to_byte_offset(text, CTTypesetterSuggestClusterBreak(typesetter, 0, f64(max_width)))
			// Core Text suggests at least one cluster even when it is wider than max_width.
			if n > 0 && core_text_width(c, text[:n], style) > max_width {
				return 0
			}
			return n
		},
		metrics = proc(data: rawptr, style: tokens.Text_Style) -> Font_Metrics {
			font := (^Core_Text_Measurer)(data).fonts[style]
			return Font_Metrics {
				ascent = f32(CTFontGetAscent(font)),
				descent = f32(CTFontGetDescent(font)),
				leading = f32(CTFontGetLeading(font)),
			}
		},
	}
}

@(private = "file")
core_text_width :: proc(c: ^Core_Text_Measurer, text: string, style: tokens.Text_Style) -> f32 {
	str := attributed(c, text, style)
	if str == nil {
		return 0
	}
	defer CFRelease(str)
	line := CTLineCreateWithAttributedString(str)
	if line == nil {
		return 0
	}
	defer CFRelease(line)
	return f32(CTLineGetTypographicBounds(line, nil, nil, nil))
}

// attributed is text set in style, or nil. The caller releases it.
@(private = "file")
attributed :: proc(c: ^Core_Text_Measurer, text: string, style: tokens.Text_Style) -> CF_Type {
	str := CFStringCreateWithBytes(text)
	if str == nil {
		return nil
	}
	defer CFRelease(str)
	return CFAttributedStringCreate(str, c.attributes[style])
}

// utf16_to_byte_offset is the byte offset in text of its first units UTF-16 code units.
@(private = "file")
utf16_to_byte_offset :: proc(text: string, units: int) -> int {
	seen := 0
	for r, i in text {
		if seen >= units {
			return i
		}
		seen += 1 if r < 0x10000 else 2
	}
	return len(text)
}
