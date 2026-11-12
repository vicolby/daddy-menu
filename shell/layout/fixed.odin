package layout

import "core:unicode/utf8"
import "../tokens"

// Fixed_Measurer sets every code point at one advance in every style, so layouts are exact and platform-free.
Fixed_Measurer :: struct {
	advance: f32,
	metrics: Font_Metrics,
}

// fixed_measurer measures text with f.
fixed_measurer :: proc(f: ^Fixed_Measurer) -> Measurer {
	return Measurer {
		data = f,
		width = proc(data: rawptr, text: string, _: tokens.Text_Style) -> f32 {
			return f32(utf8.rune_count_in_string(text)) * (^Fixed_Measurer)(data).advance
		},
		fit = proc(data: rawptr, text: string, _: tokens.Text_Style, max_width: f32) -> int {
			f := (^Fixed_Measurer)(data)
			if f.advance <= 0 {
				return len(text)
			}
			room := max_width / f.advance
			count := 0
			for _, i in text {
				if f32(count + 1) > room {
					return i
				}
				count += 1
			}
			return len(text)
		},
		metrics = proc(data: rawptr, _: tokens.Text_Style) -> Font_Metrics {
			return (^Fixed_Measurer)(data).metrics
		},
	}
}
