#+build darwin
package metal

import "../draw"
import "../tokens"

Color :: tokens.Color

// Appearance is the system's light or dark mode, which every color follows.
Appearance :: tokens.Appearance

// fill_color resolves a role through the shell's one token source.
fill_color :: proc(fill: draw.Fill, appearance: Appearance) -> Color {
	return tokens.color(fill, appearance)
}
