// Command tinygo proves the builder and the decoder compile under TinyGo.
package main

import (
	"github.com/vicolby/daddy-menu/sdk/abi"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {
	data, err := view.Finish(view.Column(
		view.Text("hello").Key("greeting"),
		view.Button("Go", 1, []byte{1}),
		view.Progress(0.5),
	))
	if err != nil {
		panic(err)
	}
	tree, err := abi.Decode(data)
	if err != nil {
		panic(err)
	}
	println(len(tree.Nodes))
}
