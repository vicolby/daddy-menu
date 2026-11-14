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
