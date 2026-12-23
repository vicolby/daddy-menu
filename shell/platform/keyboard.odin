package platform

import "core:strings"
import "core:unicode/utf16"

foreign import carbon "system:Carbon.framework"
foreign import core_foundation "system:CoreFoundation.framework"

@(private = "file")
UC_KEY_ACTION_DOWN :: u16(0)
@(private = "file")
UC_KEY_TRANSLATE_NO_DEAD_KEYS :: u32(1)

@(private = "file")
@(default_calling_convention = "c")
foreign carbon {
	kTISPropertyUnicodeKeyLayoutData: rawptr
	TISCopyCurrentASCIICapableKeyboardLayoutInputSource :: proc() -> rawptr ---
	TISGetInputSourceProperty :: proc(source: rawptr, key: rawptr) -> rawptr ---
	LMGetKbdType :: proc() -> u8 ---
	UCKeyTranslate :: proc(layout: rawptr, key_code: u16, action: u16, modifiers: u32, keyboard_type: u32, options: u32, dead_key_state: ^u32, max_length: uint, length: ^uint, text: [^]u16) -> i32 ---
}

@(private = "file")
@(default_calling_convention = "c")
foreign core_foundation {
	CFDataGetBytePtr :: proc(data: rawptr) -> rawptr ---
	CFRelease :: proc(object: rawptr) ---
}

// shortcut_key is the key a command-key press names. A layout that types no Latin letters, such as Russian, gives the
// key's own character, so the key is read through the ASCII-capable layout the user last had, as AppKit does for menu
// key equivalents: Cmd+Q is the Q key whatever the layout types. The string is in the temporary allocator.
@(private)
shortcut_key :: proc(characters: string, key_code: u16) -> string {
	for i in 0 ..< len(characters) {
		if characters[i] >= 0x80 {
			if latin := ascii_layout_character(key_code); latin != "" {
				return latin
			}
			break
		}
	}
	return characters
}

// ascii_layout_character is what the key types without modifiers in the current ASCII-capable layout, or "" when that
// is not plain ASCII.
@(private = "file")
ascii_layout_character :: proc(key_code: u16) -> string {
	source := TISCopyCurrentASCIICapableKeyboardLayoutInputSource()
	if source == nil {
		return ""
	}
	defer CFRelease(source)
	data := TISGetInputSourceProperty(source, kTISPropertyUnicodeKeyLayoutData)
	if data == nil {
		return ""
	}
	dead_keys: u32
	units: [4]u16
	length: uint
	status := UCKeyTranslate(CFDataGetBytePtr(data), key_code, UC_KEY_ACTION_DOWN, 0, u32(LMGetKbdType()), UC_KEY_TRANSLATE_NO_DEAD_KEYS, &dead_keys, len(units), &length, raw_data(units[:]))
	if status != 0 || length == 0 {
		return ""
	}
	buffer: [16]u8
	n := utf16.decode_to_utf8(buffer[:], units[:length])
	for b in buffer[:n] {
		if b >= 0x80 {
			return ""
		}
	}
	return strings.clone(string(buffer[:n]), context.temp_allocator)
}
