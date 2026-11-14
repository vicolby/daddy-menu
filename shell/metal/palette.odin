#+build darwin
package metal

import "../draw"

Color :: [4]f32

CARD_COLOR :: Color{1, 1, 1, 0.6}
BADGE_COLOR :: Color{0.35, 0.4, 0.5, 0.18}
BUTTON_COLOR :: Color{0.1, 0.45, 0.95, 1}
PROGRESS_TRACK_COLOR :: Color{0.5, 0.5, 0.55, 0.25}
PROGRESS_FILL_COLOR :: Color{0.1, 0.45, 0.95, 1}
STATUS_OK_COLOR :: Color{0.2, 0.72, 0.35, 1}
STATUS_UNAVAILABLE_COLOR :: Color{0.55, 0.55, 0.58, 1}
STATUS_SIGN_IN_REQUIRED_COLOR :: Color{0.95, 0.6, 0.1, 1}
STATUS_STALE_COLOR :: Color{0.9, 0.75, 0.2, 1}

fill_color :: proc(fill: draw.Fill) -> Color {
	switch fill {
	case .Card:
		return CARD_COLOR
	case .Badge:
		return BADGE_COLOR
	case .Button:
		return BUTTON_COLOR
	case .Progress_Track:
		return PROGRESS_TRACK_COLOR
	case .Progress_Fill:
		return PROGRESS_FILL_COLOR
	case .Status_Ok:
		return STATUS_OK_COLOR
	case .Status_Unavailable:
		return STATUS_UNAVAILABLE_COLOR
	case .Status_Sign_In_Required:
		return STATUS_SIGN_IN_REQUIRED_COLOR
	case .Status_Stale:
		return STATUS_STALE_COLOR
	}
	return {}
}

// Appearance is the system's light or dark mode, which only the text color follows.
Appearance :: enum u8 {
	Light,
	Dark,
}

TEXT_LIGHT_COLOR :: Color{0, 0, 0, 0.88}
TEXT_DARK_COLOR :: Color{1, 1, 1, 0.92}

text_color :: proc(appearance: Appearance) -> Color {
	switch appearance {
	case .Light:
		return TEXT_LIGHT_COLOR
	case .Dark:
		return TEXT_DARK_COLOR
	}
	return {}
}
