package main

import (
	"os"

	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {
	data, err := view.Finish(view.Text("ABI probe"))
	if err != nil {
		panic(err)
	}
	if _, err := os.Stdout.Write(data); err != nil {
		panic(err)
	}
}
