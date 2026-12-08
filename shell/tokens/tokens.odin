// Package tokens is the one source of the shell's design tokens.
// Layout and drawing read spacing, sizes, colors, and text styles from here, never from literals.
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

// Icon button: its square box, and the inset of that box from the right edge of the card it is anchored in, which is
// also the least inset from the card's top edge.
ICON_BUTTON_SIZE :: f32(24)
ICON_BUTTON_INSET :: f32(6)

// CARD_TIME_GAP is the space between a card's update time and the icon button it sits beside.
CARD_TIME_GAP :: f32(4)

// Table: the gap between columns, the inset above and below the cells of a row, and the thickness of the separator
// drawn on the top edge of every row but the first.
TABLE_COLUMN_GAP :: f32(8)
TABLE_ROW_PADDING_Y :: f32(5)
TABLE_SEPARATOR :: f32(1)

// ICON_GLYPH_REFRESH is the glyph of the refresh icon: a clockwise open circle arrow.
ICON_GLYPH_REFRESH :: "↻"

// Corner radii in points. A painter limits a radius to half the shorter side, so a large one makes a pill.
CARD_RADIUS :: f32(10)
BADGE_RADIUS :: f32(8)
BUTTON_RADIUS :: f32(6)
PROGRESS_RADIUS :: f32(3)
IMAGE_RADIUS :: f32(8)
STATUS_RADIUS :: STATUS_DOT / 2

// Card border width.
CARD_BORDER :: f32(1)

// POPOVER_INSET is the inset of the popover's regions from the window edge, and the gap under each of them: the
// composer's field, the Keep/Undo bar, and the column of widgets share one left and right edge.
POPOVER_INSET :: f32(8)

// The composer's field: the padding inside it, its corner radius, its border, the gap between it and the status row
// under it, the width of the caret, and the thickness of the line under marked text.
FIELD_PADDING_X :: f32(10)
FIELD_PADDING_Y :: f32(6)
FIELD_RADIUS :: f32(8)
FIELD_BORDER :: f32(1)
FIELD_STATUS_GAP :: f32(4)
CARET_WIDTH :: f32(1)
MARKED_UNDERLINE :: f32(1)

// A field or select a widget places: its width before a row gives it more, and the chevron at the right of a select.
FIELD_MIN_WIDTH :: f32(96)
ICON_GLYPH_CHEVRON :: "▾"

// A select's open list of options: the inset of its rows from its edge, the padding above and below a row's text, and
// the gap between the select and the list.
MENU_INSET :: f32(4)
MENU_ROW_PADDING_Y :: f32(4)
MENU_GAP :: f32(4)

// The Keep/Undo bar under the composer: the gap between its rows.
BAR_ROW_GAP :: f32(2)

// SCROLL_EDGE is the thickness of the hairline across the popover at the top of the column of widgets, drawn while the
// column is scrolled under the region above it, so the edge it is cut at reads as an edge.
SCROLL_EDGE :: f32(1)

// ELLIPSIS ends a label cut short.
ELLIPSIS :: "…"

// Text_Style is one text style of the component kit.
Text_Style :: enum u8 {
	Body,
	Label,
	Title,
	Icon,
}

// TEXT_SIZE is each style's font size in points.
@(rodata)
TEXT_SIZE := [Text_Style]f32 {
	.Body  = 13,
	.Label = 11,
	.Title = 13,
	.Icon  = 16,
}

// TEXT_EMPHASIZED marks the styles set in the emphasized system font.
@(rodata)
TEXT_EMPHASIZED := [Text_Style]bool {
	.Body  = false,
	.Label = false,
	.Title = true,
	.Icon  = false,
}

// Color is straight (not premultiplied) RGBA, each channel from 0 to 1.
Color :: [4]f32

// Appearance is the system's light or dark mode, which every color follows.
Appearance :: enum u8 {
	Light,
	Dark,
}

// Role names what a color is for. Draw lists carry roles, never values, so a painter resolves them through color.
// Text is the zero value, the color of body text.
Role :: enum u8 {
	Text,
	Text_Secondary,
	Text_On_Accent,
	Card,
	Card_Border,
	// Menu is the opaque surface under a select's open list, so the list hides what it covers and still reads as a card.
	Menu,
	Badge,
	Button,
	Button_Pressed,
	Progress_Track,
	Progress_Fill,
	Status_Ok,
	Status_Unavailable,
	Status_Sign_In_Required,
	Status_Stale,
	// Selection is the highlight behind selected text, Focus the ring of the focused field and the running turn's
	// dot, and Failure the dot of a turn that failed.
	Selection,
	Focus,
	Failure,
}

ACCENT :: Color{0.1, 0.45, 0.95, 1}

// COLORS is every color of the kit: the whole table, so a role added without a color does not compile.
@(rodata)
COLORS := [Appearance][Role]Color {
	.Light = {
		.Text                    = {0, 0, 0, 0.88},
		.Text_Secondary          = {0, 0, 0, 0.55},
		.Text_On_Accent          = {1, 1, 1, 1},
		.Card                    = {1, 1, 1, 0.6},
		.Card_Border             = {0, 0, 0, 0.08},
		.Menu                    = {0.96, 0.96, 0.97, 1},
		.Badge                   = {0.35, 0.4, 0.5, 0.18},
		.Button                  = ACCENT,
		.Button_Pressed          = {0.04, 0.27, 0.65, 1},
		.Progress_Track          = {0.5, 0.5, 0.55, 0.25},
		.Progress_Fill           = ACCENT,
		.Status_Ok               = {0.2, 0.72, 0.35, 1},
		.Status_Unavailable      = {0.55, 0.55, 0.58, 1},
		.Status_Sign_In_Required = {0.95, 0.6, 0.1, 1},
		.Status_Stale            = {0.9, 0.75, 0.2, 1},
		.Selection               = {0.1, 0.45, 0.95, 0.25},
		.Focus                   = ACCENT,
		.Failure                 = {0.85, 0.25, 0.25, 1},
	},
	.Dark = {
		.Text                    = {1, 1, 1, 0.92},
		.Text_Secondary          = {1, 1, 1, 0.6},
		.Text_On_Accent          = {1, 1, 1, 1},
		.Card                    = {1, 1, 1, 0.08},
		.Card_Border             = {1, 1, 1, 0.1},
		.Menu                    = {0.17, 0.17, 0.19, 1},
		.Badge                   = {0.6, 0.65, 0.8, 0.24},
		.Button                  = ACCENT,
		.Button_Pressed          = {0.04, 0.27, 0.65, 1},
		.Progress_Track          = {0.7, 0.7, 0.78, 0.26},
		.Progress_Fill           = ACCENT,
		.Status_Ok               = {0.3, 0.82, 0.45, 1},
		.Status_Unavailable      = {0.65, 0.65, 0.68, 1},
		.Status_Sign_In_Required = {1, 0.68, 0.2, 1},
		.Status_Stale            = {0.95, 0.82, 0.3, 1},
		.Selection               = {0.3, 0.55, 1, 0.4},
		.Focus                   = ACCENT,
		.Failure                 = {1, 0.4, 0.4, 1},
	},
}

// color is the value of role in appearance.
color :: proc(role: Role, appearance: Appearance) -> Color {
	return COLORS[appearance][role]
}
