// Package tokens is the one source of the shell's design tokens.
// Layout and drawing read spacing, sizes, and text styles from here, never from literals.
package tokens

// Gap between the children of a row or column.
GAP :: f32(8)

// Card inset on every side, and the gap under its title.
CARD_PADDING :: f32(12)
CARD_TITLE_GAP :: f32(8)

// Badge inset around its label.
BADGE_PADDING_X :: f32(6)
BADGE_PADDING_Y :: f32(2)

// Button inset around its label.
BUTTON_PADDING_X :: f32(10)
BUTTON_PADDING_Y :: f32(4)

// Progress track height, and the narrowest track a row gives it before shrinking.
PROGRESS_HEIGHT :: f32(6)
PROGRESS_MIN_WIDTH :: f32(24)

// Status indicator diameter, and the gap between it and the label.
STATUS_DOT :: f32(8)
STATUS_GAP :: f32(6)

// Color is a straight (not premultiplied) sRGB color, each channel 0 to 1.
Color :: [4]f32

// Fill colors, one per draw.Fill role. A painter takes colors only from here, so a role looks the same on every backend.
CARD_COLOR :: Color{1, 1, 1, 0.6}
BADGE_COLOR :: Color{0.35, 0.4, 0.5, 0.18}
BUTTON_COLOR :: Color{0.1, 0.45, 0.95, 1}
PROGRESS_TRACK_COLOR :: Color{0.5, 0.5, 0.55, 0.25}
PROGRESS_FILL_COLOR :: Color{0.1, 0.45, 0.95, 1}
STATUS_OK_COLOR :: Color{0.2, 0.72, 0.35, 1}
STATUS_UNAVAILABLE_COLOR :: Color{0.55, 0.55, 0.58, 1}
STATUS_SIGN_IN_REQUIRED_COLOR :: Color{0.95, 0.6, 0.1, 1}
STATUS_STALE_COLOR :: Color{0.9, 0.75, 0.2, 1}

// ELLIPSIS ends a label cut short.
ELLIPSIS :: "…"

// Text_Style is one text style of the component kit.
Text_Style :: enum u8 {
	Body,
	Label,
	Title,
}

// TEXT_SIZE is each style's font size in points.
@(rodata)
TEXT_SIZE := [Text_Style]f32 {
	.Body  = 13,
	.Label = 11,
	.Title = 13,
}

// TEXT_EMPHASIZED marks the styles set in the emphasized system font.
@(rodata)
TEXT_EMPHASIZED := [Text_Style]bool {
	.Body  = false,
	.Label = false,
	.Title = true,
}
