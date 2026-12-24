// Command view is one of the budget test's ten static widgets, so every run shows the same trees.
package main

import (
	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/render"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

func init() { render.Set(draw) }

func draw() view.Node {
	return view.Card("Погода",
		view.Row(view.Text("Москва"), view.Badge("−3 °C")),
		view.Text("Облачно, ветер 4 м/с, влажность 81% ☁️"),
		view.Text("Завтра: −5…−1 °C, снег 🌨"),
		view.Status(abi.StateOK, "Обновлено в 15:30"),
	)
}
